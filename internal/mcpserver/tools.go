package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run serves the MCP server over stdio until the client disconnects.
// No banner: anything extra on stdout pollutes JSON-RPC for CLI clients.
func Run(ctx context.Context) error {
	s := New()
	defer s.closeOnExit()
	srv := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{Instructions: instructions})
	s.register(srv)
	return srv.Run(ctx, &mcp.StdioTransport{})
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// textTool adapts a locked string-producing handler.
func (s *Server) textTool(fn func() (string, error)) func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out, err := fn()
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	}
}

func (s *Server) snapshotSuffix(pageID int64, include bool) (string, error) {
	if !include {
		return "", nil
	}
	return s.snapshotText(pageID)
}

func (s *Server) register(srv *mcp.Server) {
	// --- pages ---
	mcp.AddTool(srv, &mcp.Tool{Name: "list_pages", Description: "List only tabs verified as owned by this MCP session.\n\nEach line is `pageId: title (url)`. Pass the pageId to the other tools."},
		s.textTool(func() (string, error) { return s.pagesText() }))

	mcp.AddTool(srv, &mcp.Tool{Name: "new_page", Description: "Open a URL in a new tab and switch to it."},
		func(_ context.Context, _ *mcp.CallToolRequest, in newPageIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.newPage(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "close_page", Description: "Close a page."},
		func(_ context.Context, _ *mcp.CallToolRequest, in pageIDIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.closePage(in.PageID)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "select_page", Description: "Make a page the current one for later calls."},
		func(_ context.Context, _ *mcp.CallToolRequest, in selectPageIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, err := s.usePage(&in.PageID); err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("selected page %d", in.PageID)), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "navigate_page", Description: "Navigate, go back, go forward, or reload a page."},
		func(_ context.Context, _ *mcp.CallToolRequest, in navigateIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.navigate(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "take_snapshot", Description: "Capture this page as a list of elements. Use its fresh uids for click, hover, fill, fill_form or take_screenshot. Refresh after an action or navigation."},
		func(_ context.Context, _ *mcp.CallToolRequest, in snapshotIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return nil, nil, err
			}
			text, err := s.snapshotText(pid)
			if err != nil {
				return nil, nil, err
			}
			if ptrStr(in.FilePath) != "" {
				if err := os.WriteFile(*in.FilePath, []byte(text), 0o644); err != nil {
					return nil, nil, err
				}
				return textResult(fmt.Sprintf("snapshot saved to %s (%d chars)", *in.FilePath, len(text))), nil, nil
			}
			return textResult(text), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "click", Description: "Click an element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in clickIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.click(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "fill", Description: "Fill one non-sensitive visible text/search input or textarea from a fresh snapshot."},
		func(_ context.Context, _ *mcp.CallToolRequest, in fillIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.fill(in.PageID, in.UID, in.Value, in.IncludeSnapshot)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "fill_form", Description: "Fill 1–32 non-sensitive visible text/search fields on one page, from a fresh snapshot. Values are never echoed."},
		func(_ context.Context, _ *mcp.CallToolRequest, in fillFormIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.fillForm(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "hover", Description: "Dispatch a hover on a visible element from a fresh snapshot."},
		func(_ context.Context, _ *mcp.CallToolRequest, in hoverIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.hover(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "drag", Description: "Unavailable: a canceled drag cannot guarantee mouse-button release."}, refuseGlobal[dragIn])

	mcp.AddTool(srv, &mcp.Tool{Name: "press_key", Description: "Press a key or a combination like Control+A."},
		func(_ context.Context, _ *mcp.CallToolRequest, in pressKeyIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return nil, nil, err
			}
			if err := s.pressKey(in.Key); err != nil {
				return nil, nil, err
			}
			suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
			if err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("pressed %s%s", in.Key, nl2(suf))), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "type_text", Description: "Type text into the focused element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in typeTextIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return nil, nil, err
			}
			if _, err := s.cdp("Input.insertText", map[string]any{"text": in.Text}, 0); err != nil {
				return nil, nil, err
			}
			if ptrStr(in.SubmitKey) != "" {
				if err := s.pressKey(*in.SubmitKey); err != nil {
					return nil, nil, err
				}
			}
			suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
			if err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("typed %d characters%s", len(in.Text), nl2(suf))), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "evaluate_script", Description: "Run a JavaScript function in the page and return its value."},
		func(_ context.Context, _ *mcp.CallToolRequest, in evaluateIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.evaluate(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "take_screenshot", Description: "Take a screenshot of a page or of one element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in screenshotIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.screenshot(in)
		})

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
	URL     string  `json:"url" jsonschema:"Address to open"`
	Timeout float64 `json:"timeout,omitempty" jsonschema:"Seconds to wait for the tab to appear"`
}

type pageIDIn struct {
	PageID int64 `json:"pageId" jsonschema:"Page to close, from list_pages"`
}

type selectPageIn struct {
	PageID       int64 `json:"pageId" jsonschema:"Page to select"`
	BringToFront *bool `json:"bringToFront,omitempty" jsonschema:"Show the tab in Dia"`
}

type navigateIn struct {
	PageID             *int64  `json:"pageId,omitempty" jsonschema:"Page to act on. Defaults to the selected page"`
	Type               string  `json:"type,omitempty" jsonschema:"What to do: url, back, forward or reload"`
	URL                *string `json:"url,omitempty" jsonschema:"Target URL, required when type is url"`
	IgnoreCache        bool    `json:"ignoreCache,omitempty" jsonschema:"Reload without the HTTP cache"`
	HandleBeforeUnload string  `json:"handleBeforeUnload,omitempty" jsonschema:"How to answer an unload dialog"`
}

type snapshotIn struct {
	PageID   *int64  `json:"pageId,omitempty" jsonschema:"Page to snapshot. Defaults to the selected page"`
	Verbose  bool    `json:"verbose,omitempty" jsonschema:"Include every element, not just named ones"`
	FilePath *string `json:"filePath,omitempty" jsonschema:"Also write the snapshot here"`
}

type clickIn struct {
	PageID          *int64 `json:"pageId,omitempty" jsonschema:"Page holding the element"`
	UID             string `json:"uid,omitempty" jsonschema:"Element uid from take_snapshot"`
	DblClick        bool   `json:"dblClick,omitempty" jsonschema:"Double click instead of single"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type fillIn struct {
	PageID          *int64 `json:"pageId,omitempty" jsonschema:"Page holding the element"`
	UID             string `json:"uid,omitempty" jsonschema:"Element uid from take_snapshot"`
	Value           string `json:"value,omitempty" jsonschema:"Text to enter"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type formElement struct {
	UID   string `json:"uid"`
	Value string `json:"value"`
}

type fillFormIn struct {
	PageID          *int64        `json:"pageId,omitempty" jsonschema:"Page holding the elements"`
	Elements        []formElement `json:"elements,omitempty" jsonschema:"List of objects with uid and value"`
	IncludeSnapshot bool          `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type hoverIn struct {
	PageID          *int64 `json:"pageId,omitempty" jsonschema:"Page holding the element"`
	UID             string `json:"uid,omitempty" jsonschema:"Element uid from take_snapshot"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type dragIn struct {
	PageID          *int64 `json:"pageId,omitempty" jsonschema:"Page holding the elements"`
	FromUID         string `json:"fromUid,omitempty" jsonschema:"Element to drag"`
	ToUID           string `json:"toUid,omitempty" jsonschema:"Element to drop on"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type pressKeyIn struct {
	PageID          *int64 `json:"pageId,omitempty" jsonschema:"Page to send the key to"`
	Key             string `json:"key,omitempty" jsonschema:"Key name, optionally with modifiers"`
	IncludeSnapshot bool   `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type typeTextIn struct {
	PageID          *int64  `json:"pageId,omitempty" jsonschema:"Page to type into"`
	Text            string  `json:"text,omitempty" jsonschema:"Text to insert"`
	SubmitKey       *string `json:"submitKey,omitempty" jsonschema:"Key to press afterwards, for example Enter"`
	IncludeSnapshot bool    `json:"includeSnapshot,omitempty" jsonschema:"Append a fresh snapshot to the result"`
}

type evaluateIn struct {
	PageID   *int64  `json:"pageId,omitempty" jsonschema:"Page to evaluate in"`
	Function string  `json:"function,omitempty" jsonschema:"Function to call, for example () => document.title"`
	Args     []any   `json:"args,omitempty" jsonschema:"Arguments as plain JSON values"`
	FilePath *string `json:"filePath,omitempty" jsonschema:"Write the JSON result here instead of returning it"`
}

type screenshotIn struct {
	PageID   *int64  `json:"pageId,omitempty" jsonschema:"Page to capture"`
	Format   string  `json:"format,omitempty" jsonschema:"Image format: png, jpeg or webp"`
	Quality  *int64  `json:"quality,omitempty" jsonschema:"Compression quality for jpeg and webp"`
	UID      *string `json:"uid,omitempty" jsonschema:"Capture only this element"`
	FullPage bool    `json:"fullPage,omitempty" jsonschema:"Capture the whole scrollable page"`
	FilePath *string `json:"filePath,omitempty" jsonschema:"Save the image here instead of returning it inline"`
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
		return "", fmt.Errorf("unknown pageId %d", pageID)
	}
	if _, err := s.call(map[string]any{"type": "close_tab", "tabId": tabID}, 20); err != nil {
		return "", err
	}
	if s.attachedTab != nil && *s.attachedTab == tabID {
		s.attachedTab = nil
		s.current = nil
	}
	delete(s.tabToPage, tabID)
	delete(s.pages, pageID)
	s.forgetSnapshot(pageID)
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
	s.forgetSnapshot(pid)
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

func (s *Server) evaluate(in evaluateIn) (string, error) {
	if in.Function == "" {
		return "", errors.New("function is required")
	}
	args := make([]any, 0, len(in.Args))
	for _, v := range in.Args {
		if m, ok := v.(map[string]any); ok {
			if _, has := m["uid"]; has {
				return "", errUnscopedTool
			}
		}
		args = append(args, v)
	}
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	var value any
	plain := make([]any, len(args))
	for i, a := range args {
		if m, ok := a.(map[string]any); ok {
			plain[i] = m["value"]
		} else {
			plain[i] = a
		}
	}
	plainJSON, _ := json.Marshal(plain)
	expr := fmt.Sprintf("(%s)(...%s)", in.Function, plainJSON)
	resAny, err := s.call(map[string]any{"type": "eval", "expression": expr, "awaitPromise": true}, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	value = res["value"]
	if ptrStr(in.FilePath) != "" {
		b, _ := json.MarshalIndent(value, "", "  ")
		if err := os.WriteFile(*in.FilePath, b, 0o644); err != nil {
			return "", err
		}
		return fmt.Sprintf("result saved to %s", *in.FilePath), nil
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
		if err := os.WriteFile(*in.FilePath, raw, 0o644); err != nil {
			return nil, nil, err
		}
		return textResult(fmt.Sprintf("screenshot saved to %s (%d bytes)", *in.FilePath, len(raw))), nil, nil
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
