package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run serves the MCP server over stdio until the client disconnects.
// No banner: anything extra on stdout pollutes JSON-RPC for CLI clients.
func Run(ctx context.Context) error {
	return runWithTransport(ctx, New(), &mcp.StdioTransport{})
}

func runWithTransport(ctx context.Context, s *Server, transport mcp.Transport) error {
	defer lease.RunExit()
	defer s.closeOnExit()
	srv := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{Instructions: instructions})
	s.register(srv)
	return srv.Run(ctx, transport)
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// addTextTool registers a locked string-producing tool handler.
func addTextTool[In any](srv *mcp.Server, s *Server, name, description string, fn func(In) (string, error)) {
	srv.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: compactSchema[In]()},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, err := decodeArgs[In](req)
			if err != nil {
				return errorResult(err), nil
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := fn(in)
			if err != nil {
				return errorResult(err), nil
			}
			return textResult(out), nil
		})
}

// addDataTool registers a locked structured-data tool handler.
func addDataTool[In, Out any](srv *mcp.Server, s *Server, name, description string, fn func(In) (Out, error)) {
	srv.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: compactSchema[In]()},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, err := decodeArgs[In](req)
			if err != nil {
				return errorResult(err), nil
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := fn(in)
			if err != nil {
				return errorResult(err), nil
			}
			raw, err := json.Marshal(out)
			if err != nil {
				return errorResult(err), nil
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: string(raw)}},
				StructuredContent: json.RawMessage(raw),
			}, nil
		})
}

// addResultTool registers a locked handler that builds its own CallToolResult.
func addResultTool[In any](srv *mcp.Server, s *Server, name, description string, fn func(In) (*mcp.CallToolResult, any, error)) {
	srv.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: compactSchema[In]()},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, err := decodeArgs[In](req)
			if err != nil {
				return errorResult(err), nil
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			res, _, err := fn(in)
			if err != nil {
				return errorResult(err), nil
			}
			if res == nil {
				res = &mcp.CallToolResult{}
			}
			return res, nil
		})
}

func errorResult(err error) *mcp.CallToolResult {
	res := &mcp.CallToolResult{}
	res.SetError(err)
	return res
}

func allToolsEnabled() bool {
	return os.Getenv("HANDCIUM_ALL_TOOLS") == "1"
}

// addRefusalTool registers a tool that always refuses; hidden unless opted in.
func addRefusalTool[In any](srv *mcp.Server, name, description string) {
	if !allToolsEnabled() {
		return
	}
	srv.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: compactSchema[In]()},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return errorResult(errUnscopedTool), nil
		})
}

// compactSchema derives a minimal object schema from In json/jsonschema tags.
// Nullable pointer fields are emitted as their plain type; handlers unmarshal
// with encoding/json, which accepts explicit null for them.
func compactSchema[In any]() map[string]any {
	return typeSchema(reflect.TypeOf((*In)(nil)).Elem())
}

func typeSchema(t reflect.Type) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		out := map[string]any{"type": "array"}
		if t.Elem().Kind() != reflect.Interface {
			out["items"] = typeSchema(t.Elem())
		}
		return out
	case reflect.Map:
		return map[string]any{"type": "object"}
	case reflect.Struct:
		props := map[string]any{}
		var required []string
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			prop := typeSchema(f.Type)
			if desc := f.Tag.Get("jsonschema"); desc != "" {
				prop["description"] = desc
			}
			props[name] = prop
			if !strings.Contains(opts, "omitempty") {
				required = append(required, name)
			}
		}
		out := map[string]any{"type": "object"}
		if len(props) > 0 {
			out["properties"] = props
		}
		if len(required) > 0 {
			out["required"] = required
		}
		return out
	}
	return map[string]any{}
}

func decodeArgs[In any](req *mcp.CallToolRequest) (In, error) {
	var in In
	var raw json.RawMessage
	if req != nil && req.Params != nil {
		raw = req.Params.Arguments
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	var present map[string]json.RawMessage
	if err := json.Unmarshal(raw, &present); err != nil {
		return in, fmt.Errorf("validating arguments: %v", err)
	}
	t := reflect.TypeOf((*In)(nil)).Elem()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || strings.Contains(opts, "omitempty") {
			continue
		}
		if _, ok := present[name]; !ok {
			return in, fmt.Errorf("validating arguments: missing required property %q", name)
		}
	}
	// A mistyped option must be refused, never quietly ignored.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, fmt.Errorf("validating arguments: %v", err)
	}
	return in, nil
}

func (s *Server) snapshotSuffix(pageID int64, include bool) (string, error) {
	if !include {
		return "", nil
	}
	return s.snapshotTextWithOptions(pageID, snapshotOptions{ChangesOnly: true})
}

func (s *Server) register(srv *mcp.Server) {
	// --- pages ---
	addTextTool(srv, s, "list_pages", "List session tabs as `pageId: title (url)`. Pass pageId to other tools.",
		func(_ struct{}) (string, error) { return s.pagesText() })

	addTextTool(srv, s, "new_page", "Open URL in new tab, switch to it.", s.newPage)

	addTextTool(srv, s, "close_page", "Close page.",
		func(in pageIDIn) (string, error) { return s.closePage(in.PageID) })

	addTextTool(srv, s, "select_page", "Make page current.",
		func(in selectPageIn) (string, error) {
			if _, err := s.usePage(&in.PageID); err != nil {
				return "", err
			}
			return fmt.Sprintf("selected page %d", in.PageID), nil
		})

	addTextTool(srv, s, "navigate_page", "Navigate, back/forward or reload.", s.navigate)

	addTextTool(srv, s, "take_snapshot", "List page elements. Rows with an id are actionable: pass it as uid. Uids go stale after an action or navigation; includeSnapshot on that action returns what changed. pageId defaults to the selected page.",
		func(in snapshotIn) (string, error) {
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return "", err
			}
			text, err := s.snapshotTextWithOptions(pid, snapshotOptions{
				Verbose:     in.Verbose,
				Query:       in.Query,
				MaxChars:    in.MaxChars,
				ChangesOnly: in.ChangesOnly,
			})
			if err != nil {
				return "", err
			}
			if ptrStr(in.FilePath) != "" {
				savedPath, err := s.writeConfinedFile(*in.FilePath, []byte(text))
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("snapshot saved to %s (%d chars)", savedPath, len(text)), nil
			}
			return text, nil
		})

	addTextTool(srv, s, "click", "Click fresh snapshot element.", s.click)

	addTextTool(srv, s, "fill", "Fill one non-sensitive text/search field from fresh snapshot. Values never echoed.",
		func(in fillIn) (string, error) {
			return s.fill(in.PageID, in.UID, in.Value, in.IncludeSnapshot)
		})

	addTextTool(srv, s, "fill_form", "Fill 1-32 non-sensitive text/search fields on one page from fresh snapshot. Sensitive refused; values never echoed.", s.fillForm)

	addTextTool(srv, s, "hover", "Hover fresh snapshot element.", s.hover)

	addTextTool(srv, s, "drag", "Drag one fresh snapshot element onto another.", s.drag)

	addTextTool(srv, s, "press_key", "Press a key or combo, e.g. Control+A.",
		func(in pressKeyIn) (string, error) {
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return "", err
			}
			if err := s.pressKey(in.Key); err != nil {
				return "", err
			}
			suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("pressed %s%s", in.Key, nl2(suf)), nil
		})

	addTextTool(srv, s, "type_text", "Type text into the focused element.",
		func(in typeTextIn) (string, error) {
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return "", err
			}
			if _, err := s.cdp("Input.insertText", map[string]any{"text": in.Text}, 0); err != nil {
				return "", err
			}
			if ptrStr(in.SubmitKey) != "" {
				if err := s.pressKey(*in.SubmitKey); err != nil {
					return "", err
				}
			}
			suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("typed %d characters%s", len(in.Text), nl2(suf)), nil
		})

	addTextTool(srv, s, "evaluate_script", "Run a JS function in the page, return its value.", s.evaluate)

	addResultTool(srv, s, "take_screenshot", "Screenshot page or element.", s.screenshot)

	s.registerRest(srv)
}

func nl2(suf string) string {
	if suf == "" {
		return ""
	}
	return "\n\n" + suf
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

type newPageIn struct {
	URL     string  `json:"url" jsonschema:"URL to open"`
	Timeout float64 `json:"timeout,omitempty" jsonschema:"Seconds to wait"`
}

type pageIDIn struct {
	PageID int64 `json:"pageId" jsonschema:"Page id from list_pages"`
}

type selectPageIn struct {
	PageID       int64 `json:"pageId"`
	BringToFront *bool `json:"bringToFront,omitempty" jsonschema:"Show tab in browser"`
}

type navigateIn struct {
	PageID             *int64  `json:"pageId,omitempty"`
	Type               string  `json:"type,omitempty" jsonschema:"url, back, forward or reload"`
	URL                *string `json:"url,omitempty" jsonschema:"URL when type=url"`
	IgnoreCache        bool    `json:"ignoreCache,omitempty" jsonschema:"Reload without HTTP cache"`
	HandleBeforeUnload string  `json:"handleBeforeUnload,omitempty" jsonschema:"Unload dialog"`
}

type snapshotIn struct {
	PageID      *int64  `json:"pageId,omitempty" jsonschema:"Page to snapshot. Defaults to the selected page"`
	Verbose     bool    `json:"verbose,omitempty" jsonschema:"Every element, long form"`
	Query       string  `json:"query,omitempty" jsonschema:"Only rows with this text"`
	MaxChars    int     `json:"maxChars,omitempty" jsonschema:"Cut to this size"`
	ChangesOnly bool    `json:"changesOnly,omitempty" jsonschema:"Only rows changed since the last one"`
	FilePath    *string `json:"filePath,omitempty" jsonschema:"Save path (must not exist)"`
}

type clickIn struct {
	PageID          *int64 `json:"pageId,omitempty"`
	UID             string `json:"uid,omitempty"`
	DblClick        bool   `json:"dblClick,omitempty"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty"`
}

type fillIn struct {
	PageID          *int64 `json:"pageId,omitempty"`
	UID             string `json:"uid,omitempty"`
	Value           string `json:"value,omitempty"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty"`
}

type formElement struct {
	UID   string `json:"uid"`
	Value string `json:"value"`
}

type fillFormIn struct {
	PageID          *int64        `json:"pageId,omitempty"`
	Elements        []formElement `json:"elements,omitempty" jsonschema:"Objects {uid, value}"`
	IncludeSnapshot bool          `json:"includeSnapshot,omitempty"`
}

type hoverIn struct {
	PageID          *int64 `json:"pageId,omitempty"`
	UID             string `json:"uid,omitempty"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty"`
}

type dragIn struct {
	PageID          *int64 `json:"pageId,omitempty"`
	FromUID         string `json:"fromUid,omitempty"`
	ToUID           string `json:"toUid,omitempty"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty"`
}

type pressKeyIn struct {
	PageID          *int64 `json:"pageId,omitempty"`
	Key             string `json:"key,omitempty" jsonschema:"e.g. Control+A"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty"`
}

type typeTextIn struct {
	PageID          *int64  `json:"pageId,omitempty"`
	Text            string  `json:"text,omitempty"`
	SubmitKey       *string `json:"submitKey,omitempty" jsonschema:"Submit key, e.g. Enter"`
	IncludeSnapshot bool    `json:"includeSnapshot,omitempty"`
}

type evaluateIn struct {
	PageID   *int64  `json:"pageId,omitempty"`
	Function string  `json:"function,omitempty" jsonschema:"e.g. () => 1"`
	Args     []any   `json:"args,omitempty" jsonschema:"Values, or {uid} for an element"`
	FilePath *string `json:"filePath,omitempty" jsonschema:"Path for result (must not exist)"`
}

type screenshotIn struct {
	PageID   *int64  `json:"pageId,omitempty"`
	Format   string  `json:"format,omitempty" jsonschema:"png/jpeg/webp"`
	Quality  *int64  `json:"quality,omitempty" jsonschema:"0-100 for jpeg/webp"`
	UID      *string `json:"uid,omitempty"`
	FullPage bool    `json:"fullPage,omitempty" jsonschema:"Full scrollable page"`
	FilePath *string `json:"filePath,omitempty" jsonschema:"Save path (must not exist)"`
}

func validateWebURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("url is not a valid URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("url is not a valid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("only http and https URLs are allowed (got %q)", u.Scheme)
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("url must include a host")
	}
	return u.String(), nil
}

func (s *Server) newPage(in newPageIn) (string, error) {
	cleanURL, err := validateWebURL(in.URL)
	if err != nil {
		return "", err
	}
	timeout := in.Timeout
	if timeout == 0 {
		timeout = 15
	}
	// Never use the legacy create_tab path, even when the claim failed.
	created, err := s.claim(claimIn{URL: &cleanURL})
	if err != nil {
		return "", err
	}
	tabID := intVal(created["tabId"])
	text, err := s.showNewTab(tabID, timeout)
	if err == nil {
		return text, nil
	}
	// The tab is already open: close it, or name it, rather than strand it.
	if _, closeErr := s.call(map[string]any{"type": "close_tab", "tabId": tabID}, 20); closeErr != nil {
		return "", fmt.Errorf("%w; tab %d may still be open, call close_session to close it", err, tabID)
	}
	s.attachedTab, s.current = nil, nil
	return "", err
}

// showNewTab waits for the claimed tab to be listed, then selects it.
func (s *Server) showNewTab(tabID int64, timeout float64) (string, error) {
	deadline := time.Now().Add(time.Duration(maxF([]float64{2, timeout}) * float64(time.Second)))
	var pageID int64
	found := false
	for time.Now().Before(deadline) {
		if _, err := s.refreshPages(); err != nil {
			return "", err
		}
		if pid, has := s.tabToPage[tabID]; has {
			pageID, found = pid, true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !found {
		return "", errors.New("the new tab did not show up; call list_pages")
	}
	// usePage validates activation once, without focusing the window.
	if _, err := s.usePage(&pageID); err != nil {
		return "", err
	}
	return s.pagesText()
}

func (s *Server) closePage(pageID int64) (string, error) {
	pages, err := s.refreshPages()
	if err != nil {
		return "", err
	}
	tabID, has := pages[pageID]
	if !has {
		return "", fmt.Errorf("unknown pageId %d: that page is closed or was never opened. "+
			"Call list_pages for the current ids", pageID)
	}
	if _, err := s.call(map[string]any{"type": "close_tab", "tabId": tabID}, 20); err != nil {
		return "", err
	}
	if s.attachedTab != nil && *s.attachedTab == tabID {
		s.attachedTab = nil
	}
	if s.current != nil && *s.current == pageID {
		s.current = nil
	}
	prefix := fmt.Sprintf("%d_", pageID)
	for k := range s.uids {
		if strings.HasPrefix(k, prefix) {
			delete(s.uids, k)
		}
	}
	delete(s.netIDs, pageID)
	delete(s.consoleIDs, pageID)
	delete(s.tabToPage, tabID)
	delete(s.pages, pageID)
	s.forgetPage(pageID)
	delete(s.activated, tabID)
	return s.pagesText()
}

func (s *Server) navigate(in navigateIn) (string, error) {
	typ := in.Type
	if typ == "" {
		typ = "url"
	}
	var cleanURL string
	if typ == "url" {
		if ptrStr(in.URL) == "" {
			return "", errors.New("url is required when type is url")
		}
		var err error
		cleanURL, err = validateWebURL(*in.URL)
		if err != nil {
			return "", err
		}
	}
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	s.forgetPage(pid)
	switch typ {
	case "url":
		resAny, err := s.call(map[string]any{"type": "navigate", "url": cleanURL}, 90)
		if err != nil {
			return "", err
		}
		res, _ := resAny.(map[string]any)
		if strAny(res["errorText"]) != "" {
			return "", fmt.Errorf("navigation failed: %s", res["errorText"])
		}
	case "reload":
		if _, err := s.cdp("Page.reload", map[string]any{"ignoreCache": in.IgnoreCache}, 90); err != nil {
			return "", err
		}
	case "back", "forward":
		expr := "history.back(); true"
		if typ == "forward" {
			expr = "history.forward(); true"
		}
		if _, err := s.call(map[string]any{"type": "eval", "expression": expr}, 0); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("unknown navigation type %s", typ)
	}
	return fmt.Sprintf("navigated page %d (%s)", pid, typ), nil
}

func (s *Server) click(in clickIn) (string, error) {
	pid, backend, err := s.useUIDPage(in.PageID, in.UID)
	if err != nil {
		return "", err
	}
	res, err := s.call(map[string]any{
		"type": "uid_click", "tabId": s.pages[pid], "backendNodeId": backend,
		"snapshotId": s.snapshots[pid], "dblClick": in.DblClick,
	}, 30)
	// A lost reply could still mean a click occurred. Never retry from that UID.
	s.forgetSnapshot(pid)
	if err != nil {
		return "", err
	}
	fields, _ := res.(map[string]any)
	if d, _ := fields["dialog"].(map[string]any); d != nil && fields["clicked"] == true {
		// The page is frozen until the dialog is answered, so there is no snapshot to add.
		return fmt.Sprintf("clicked uid=%s; the page opened a dialog (%v: %q). Answer it with handle_dialog", in.UID, d["type"], strAny(d["message"])), nil
	}
	clicks := 1
	if in.DblClick {
		clicks = 2
	}
	if fields["clicked"] != true || fields["clicks"] != float64(clicks) {
		return "", errors.New("click outcome unconfirmed; do not replay")
	}
	out := fmt.Sprintf("clicked uid=%s (%d)", in.UID, clicks)
	suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
	if err != nil {
		return "", err
	}
	return out + nl2(suf), nil
}

type scopedFillField struct {
	BackendNodeID int64  `json:"backendNodeId"`
	Value         string `json:"value"`
}

func (s *Server) fill(pageID *int64, uid, value string, includeSnapshot bool) (string, error) {
	return s.fillForm(fillFormIn{
		PageID: pageID, Elements: []formElement{{UID: uid, Value: value}}, IncludeSnapshot: includeSnapshot,
	})
}

// Validate every field before targeting the page. The worker checks actual
// element types and sensitivity immediately before applying the fixed setter.
func (s *Server) fillForm(in fillFormIn) (string, error) {
	if len(in.Elements) == 0 || len(in.Elements) > 32 {
		return "", errors.New("fill requires between 1 and 32 fields")
	}
	fields := make([]scopedFillField, 0, len(in.Elements))
	seen := map[int64]bool{}
	total := 0
	var page int64
	for _, item := range in.Elements {
		pid, node, err := s.lookupUIDPage(in.PageID, item.UID)
		if err != nil {
			return "", err
		}
		total += len(item.Value)
		if len(item.Value) > 4096 || total > 32768 || seen[node] || (page != 0 && page != pid) {
			return "", errors.New("use distinct fields on one page (4096 bytes each, 32768 bytes total)")
		}
		page, seen[node] = pid, true
		fields = append(fields, scopedFillField{BackendNodeID: node, Value: item.Value})
	}
	if _, err := s.usePage(&page); err != nil {
		return "", err
	}
	res, err := s.call(map[string]any{
		"type": "uid_fill", "tabId": s.pages[page], "snapshotId": s.snapshots[page], "fields": fields,
	}, 30)
	s.forgetSnapshot(page)
	// Neither a failed worker nor a normal result should echo user values.
	if err != nil {
		return "", errors.New("fill not confirmed; inspect the page before trying again")
	}
	result, _ := res.(map[string]any)
	filled, err := receiptIDs(result, "filled")
	if err != nil || len(filled) != len(fields) {
		return "", errors.New("incomplete fill receipt; inspect the page before trying again")
	}
	for i, id := range filled {
		if id != fields[i].BackendNodeID {
			return "", errors.New("unconfirmed fill target; inspect the page before trying again")
		}
	}
	suffix, err := s.snapshotSuffix(page, in.IncludeSnapshot)
	if err != nil {
		return "", fmt.Errorf("fill confirmed, but refresh failed: %w", err)
	}
	return fmt.Sprintf("filled %d field(s) on page %d%s", len(filled), page, nl2(suffix)), nil
}

func (s *Server) hover(in hoverIn) (string, error) {
	page, node, err := s.useUIDPage(in.PageID, in.UID)
	if err != nil {
		return "", err
	}
	res, err := s.call(map[string]any{
		"type": "uid_hover", "tabId": s.pages[page], "backendNodeId": node, "snapshotId": s.snapshots[page],
	}, 30)
	s.forgetSnapshot(page)
	if err != nil {
		return "", err
	}
	result, _ := res.(map[string]any)
	if result["hovered"] != true {
		return "", errors.New("hover dispatch unconfirmed")
	}
	suffix, err := s.snapshotSuffix(page, in.IncludeSnapshot)
	if err != nil {
		return "", fmt.Errorf("hover dispatched, but refresh failed: %w", err)
	}
	return "hover dispatched to uid=" + in.UID + nl2(suffix), nil
}

func (s *Server) drag(in dragIn) (string, error) {
	page, from, err := s.useUIDPage(in.PageID, in.FromUID)
	if err != nil {
		return "", err
	}
	if _, to, err := s.lookupUIDPage(&page, in.ToUID); err != nil {
		return "", err
	} else if to == from {
		return "", errors.New("fromUid and toUid are the same element")
	} else {
		res, err := s.call(map[string]any{
			"type": "uid_drag", "tabId": s.pages[page], "backendNodeId": from, "toNodeId": to, "snapshotId": s.snapshots[page],
		}, 30)
		s.forgetSnapshot(page)
		if err != nil {
			return "", err
		}
		if result, _ := res.(map[string]any); result["dragged"] != true {
			return "", errors.New("drag unconfirmed; inspect the page before trying again")
		}
	}
	suffix, err := s.snapshotSuffix(page, in.IncludeSnapshot)
	if err != nil {
		return "", fmt.Errorf("dragged, but refresh failed: %w", err)
	}
	return "dragged uid=" + in.FromUID + " to uid=" + in.ToUID + nl2(suffix), nil
}

func unwrapEvalArg(a any) any {
	if m, ok := a.(map[string]any); ok && len(m) == 1 {
		if v, has := m["value"]; has {
			return v
		}
	}
	return a
}

func (s *Server) evaluate(in evaluateIn) (string, error) {
	if in.Function == "" {
		return "", errors.New("function is required")
	}
	args := make([]any, len(in.Args))
	elements := make([]any, len(in.Args))
	var page *int64
	for i, v := range in.Args {
		args[i] = unwrapEvalArg(v)
		elements[i] = map[string]any{"value": args[i]}
		m, _ := v.(map[string]any)
		uid, has := m["uid"].(string)
		if !has {
			continue
		}
		if page == nil {
			page = in.PageID
		}
		found, node, err := s.lookupUIDPage(page, uid)
		if err != nil {
			return "", err
		}
		page = &found
		elements[i] = map[string]any{"node": node}
	}
	if page == nil {
		page = in.PageID
	}
	pid, err := s.usePage(page)
	if err != nil {
		return "", err
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	cmd := map[string]any{"type": "eval", "expression": fmt.Sprintf("(%s)(...%s)", in.Function, argsJSON), "awaitPromise": true}
	for _, e := range elements {
		if _, has := e.(map[string]any)["node"]; has {
			cmd = map[string]any{"type": "uid_eval", "tabId": s.pages[pid], "snapshotId": s.snapshots[pid],
				"expression": in.Function, "args": elements}
			break
		}
	}
	resAny, err := s.call(cmd, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	value := res["value"]
	if ptrStr(in.FilePath) != "" {
		b, _ := json.MarshalIndent(value, "", "  ")
		savedPath, err := s.writeConfinedFile(*in.FilePath, b)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("result saved to %s", savedPath), nil
	}
	out, _ := json.Marshal(map[string]any{"pageId": pid, "result": value})
	text := string(out)
	if r := []rune(text); len(r) > 12000 {
		text = string(r[:12000])
	}
	return text, nil
}

func (s *Server) screenshot(in screenshotIn) (*mcp.CallToolResult, any, error) {
	format := in.Format
	if format == "" {
		format = "png"
	}
	if format != "png" && format != "jpeg" && format != "webp" {
		return nil, nil, errors.New("screenshot format must be png, jpeg or webp")
	}
	cmd := map[string]any{"type": "screenshot", "format": format}
	if in.Quality != nil && format != "png" {
		if *in.Quality < 0 || *in.Quality > 100 {
			return nil, nil, errors.New("screenshot quality must be 0 to 100")
		}
		cmd["quality"] = *in.Quality
	}
	if in.UID != nil {
		if in.FullPage {
			return nil, nil, errors.New("choose a uid or fullPage, not both")
		}
		pid, backend, err := s.useUIDPage(in.PageID, *in.UID)
		if err != nil {
			return nil, nil, err
		}
		cmd["tabId"], cmd["backendNodeId"], cmd["snapshotId"] = s.pages[pid], backend, s.snapshots[pid]
	} else {
		pid, err := s.usePage(in.PageID)
		if err != nil {
			return nil, nil, err
		}
		cmd["tabId"], cmd["fullPage"] = s.pages[pid], in.FullPage
	}
	res, err := s.call(cmd, 90)
	if err != nil {
		return nil, nil, err
	}
	fields, _ := res.(map[string]any)
	data, _ := fields["base64"].(string)
	if fields["format"] != format || len(data) == 0 || len(data) > (4<<20)-4096 {
		return nil, nil, errors.New("unconfirmed or oversized screenshot")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || http.DetectContentType(raw) != "image/"+format {
		return nil, nil, errors.New("invalid screenshot data")
	}
	if ptrStr(in.FilePath) != "" {
		savedPath, err := s.writeConfinedFile(*in.FilePath, raw)
		if err != nil {
			return nil, nil, err
		}
		return textResult(fmt.Sprintf("screenshot saved to %s (%d bytes)", savedPath, len(raw))), nil, nil
	}
	mime := "image/" + format
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{Data: raw, MIMEType: mime},
	}}, nil, nil
}

// goRepr formats a value like Python repr for the common scalar cases.
func goRepr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return "'" + strings.ReplaceAll(t, "'", "\\'") + "'"
	default:
		return fmt.Sprint(t)
	}
}
