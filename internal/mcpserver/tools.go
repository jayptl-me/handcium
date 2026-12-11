package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run serves the MCP server over stdio until the client disconnects.
// No banner: anything extra on stdout pollutes JSON-RPC for CLI clients.
func Run(ctx context.Context) error {
	s := New()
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
	mcp.AddTool(srv, &mcp.Tool{Name: "list_pages", Description: "List the open pages in Dia.\n\nEach line is `pageId: title (url)`. Pass the pageId to the other tools."},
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

	mcp.AddTool(srv, &mcp.Tool{Name: "take_snapshot", Description: "Capture the page as a list of elements with uids.\n\nUse the returned uids with click, fill, hover, upload_file and get_css_styles."},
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
				savedPath, err := s.writeConfinedFile(*in.FilePath, []byte(text))
				if err != nil {
					return nil, nil, err
				}
				return textResult(fmt.Sprintf("snapshot saved to %s (%d chars)", savedPath, len(text))), nil, nil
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

	mcp.AddTool(srv, &mcp.Tool{Name: "fill", Description: "Type into an input, textarea, or contenteditable element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in fillIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.fill(in.PageID, in.UID, in.Value, in.IncludeSnapshot)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "fill_form", Description: "Fill several fields in one call."},
		func(_ context.Context, _ *mcp.CallToolRequest, in fillFormIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.fillForm(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "hover", Description: "Move the mouse over an element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in hoverIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return nil, nil, err
			}
			backend, err := s.uidNode(in.UID)
			if err != nil {
				return nil, nil, err
			}
			b, err := s.elemBox(backend)
			if err != nil {
				return nil, nil, err
			}
			if err := s.mouse("mouseMoved", b.X, b.Y, "", 0); err != nil {
				return nil, nil, err
			}
			suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
			if err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("hovered uid=%s%s", in.UID, nl2(suf))), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "drag", Description: "Drag one element onto another."},
		func(_ context.Context, _ *mcp.CallToolRequest, in dragIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.drag(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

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
	FilePath *string `json:"filePath,omitempty" jsonschema:"Path inside the server file root (DIA_FILE_ROOT) to write the snapshot to (must not already exist)"`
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
	PageID   *int64            `json:"pageId,omitempty" jsonschema:"Page to evaluate in"`
	Function string            `json:"function,omitempty" jsonschema:"Function to call, for example () => document.title"`
	Args     []json.RawMessage `json:"args,omitempty" jsonschema:"Arguments, either plain values or objects with a uid key"`
	FilePath *string           `json:"filePath,omitempty" jsonschema:"Path inside the server file root (DIA_FILE_ROOT) to write the JSON result to instead of returning it (must not already exist)"`
}

type screenshotIn struct {
	PageID   *int64  `json:"pageId,omitempty" jsonschema:"Page to capture"`
	Format   string  `json:"format,omitempty" jsonschema:"Image format: png, jpeg or webp"`
	Quality  *int64  `json:"quality,omitempty" jsonschema:"Compression quality for jpeg and webp"`
	UID      *string `json:"uid,omitempty" jsonschema:"Capture only this element"`
	FullPage bool    `json:"fullPage,omitempty" jsonschema:"Capture the whole scrollable page"`
	FilePath *string `json:"filePath,omitempty" jsonschema:"Path inside the server file root (DIA_FILE_ROOT) to save the image to instead of returning it inline (must not already exist)"`
}

func (s *Server) newPage(in newPageIn) (string, error) {
	timeout := in.Timeout
	if timeout == 0 {
		timeout = 15
	}
	createdAny, err := s.call(map[string]any{"type": "create_tab", "url": in.URL, "active": false}, timeout)
	if err != nil {
		return "", err
	}
	s.attachedTab = nil
	created, _ := createdAny.(map[string]any)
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
	_, _ = s.call(map[string]any{"type": "activate_tab", "tabId": tabID, "focus": false}, 15)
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
	delete(s.activated, tabID)
	return s.pagesText()
}

func (s *Server) navigate(in navigateIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	for k := range s.uids {
		if strings.HasPrefix(k, fmt.Sprintf("%d_", pid)) {
			delete(s.uids, k)
		}
	}
	typ := in.Type
	if typ == "" {
		typ = "url"
	}
	switch typ {
	case "url":
		if ptrStr(in.URL) == "" {
			return "", errors.New("url is required when type is url")
		}
		resAny, err := s.call(map[string]any{"type": "navigate", "url": *in.URL}, 90)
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
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	backend, err := s.uidNode(in.UID)
	if err != nil {
		return "", err
	}
	fn := "function(times){ this.scrollIntoView({block:'center'}); " +
		"for (let i=0;i<times;i++) this.click(); return (this.innerText||this.value||'').slice(0,80); }"
	times := 1
	if in.DblClick {
		times = 2
	}
	label, err := s.callOnElement(backend, fn, []any{times})
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("clicked uid=%s (%s)", in.UID, strAny(label))
	suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
	if err != nil {
		return "", err
	}
	return out + nl2(suf), nil
}

const fillFn = `function(v){
  this.focus();
  if (this.isContentEditable) {
    this.textContent = v;
    this.dispatchEvent(new InputEvent('input', {bubbles: true, data: v}));
  } else {
    const proto = this.tagName === 'TEXTAREA'
      ? window.HTMLTextAreaElement.prototype
      : window.HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
    setter.call(this, v);
    this.dispatchEvent(new Event('input', {bubbles: true}));
    this.dispatchEvent(new Event('change', {bubbles: true}));
  }
  return this.value !== undefined ? this.value : this.textContent;
}`

func (s *Server) fill(pageID *int64, uid, value string, includeSnapshot bool) (string, error) {
	pid, err := s.usePage(pageID)
	if err != nil {
		return "", err
	}
	backend, err := s.uidNode(uid)
	if err != nil {
		return "", err
	}
	result, err := s.callOnElement(backend, fillFn, []any{value})
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("filled uid=%s with %s", uid, goRepr(result))
	suf, err := s.snapshotSuffix(pid, includeSnapshot)
	if err != nil {
		return "", err
	}
	return out + nl2(suf), nil
}

func (s *Server) fillForm(in fillFormIn) (string, error) {
	if len(in.Elements) == 0 {
		return "", errors.New(`elements is required, for example [{"uid": "1_3", "value": "hi"}]`)
	}
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	done := []string{}
	for _, item := range in.Elements {
		if item.UID == "" {
			return "", errors.New("every element needs a uid")
		}
		line, err := s.fill(&pid, item.UID, item.Value, false)
		if err != nil {
			return "", err
		}
		done = append(done, line)
	}
	out := strings.Join(done, "\n")
	suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
	if err != nil {
		return "", err
	}
	return out + nl2(suf), nil
}

func (s *Server) drag(in dragIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	fromBackend, err := s.uidNode(in.FromUID)
	if err != nil {
		return "", err
	}
	toBackend, err := s.uidNode(in.ToUID)
	if err != nil {
		return "", err
	}
	start, err := s.elemBox(fromBackend)
	if err != nil {
		return "", err
	}
	end, err := s.elemBox(toBackend)
	if err != nil {
		return "", err
	}
	if err := s.mouse("mouseMoved", start.X, start.Y, "", 0); err != nil {
		return "", err
	}
	if err := s.mouse("mousePressed", start.X, start.Y, "", 0); err != nil {
		return "", err
	}
	for step := 1; step <= 5; step++ {
		x := start.X + (end.X-start.X)*float64(step)/5
		y := start.Y + (end.Y-start.Y)*float64(step)/5
		if err := s.mouse("mouseMoved", x, y, "", 0); err != nil {
			return "", err
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := s.mouse("mouseReleased", end.X, end.Y, "", 0); err != nil {
		return "", err
	}
	out := fmt.Sprintf("dragged uid=%s to uid=%s", in.FromUID, in.ToUID)
	suf, err := s.snapshotSuffix(pid, in.IncludeSnapshot)
	if err != nil {
		return "", err
	}
	return out + nl2(suf), nil
}

func (s *Server) evaluate(in evaluateIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	if in.Function == "" {
		return "", errors.New("function is required")
	}
	args := make([]any, 0, len(in.Args))
	for _, raw := range in.Args {
		var v any
		_ = json.Unmarshal(raw, &v)
		args = append(args, v)
	}
	var value any
	var uidArg map[string]any
	for _, a := range args {
		if m, ok := a.(map[string]any); ok {
			if _, has := m["uid"]; has {
				uidArg = m
				break
			}
		}
	}
	if uidArg != nil {
		backend, err := s.uidNode(strAny(uidArg["uid"]))
		if err != nil {
			return "", err
		}
		objectID, err := s.resolveObject(backend)
		if err != nil {
			return "", err
		}
		res, err := s.cdp("Runtime.callFunctionOn", map[string]any{
			"objectId":            objectID,
			"functionDeclaration": fmt.Sprintf("function(){ return (%s)(this); }", in.Function),
			"returnByValue":       true,
			"awaitPromise":        true,
		}, 0)
		if err != nil {
			return "", err
		}
		if detail, has := res["exceptionDetails"]; has && detail != nil {
			dm, _ := detail.(map[string]any)
			exc, _ := dm["exception"].(map[string]any)
			return "", errors.New(strAny(exc["description"]))
		}
		result, _ := res["result"].(map[string]any)
		value = result["value"]
	} else {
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
	}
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
	if _, err := s.usePage(in.PageID); err != nil {
		return nil, nil, err
	}
	params := map[string]any{"format": format}
	if in.Quality != nil && format != "png" {
		params["quality"] = *in.Quality
	}
	if ptrStr(in.UID) != "" {
		backend, err := s.uidNode(*in.UID)
		if err != nil {
			return nil, nil, err
		}
		b, err := s.elemBox(backend)
		if err != nil {
			return nil, nil, err
		}
		params["clip"] = map[string]any{"x": b.X, "y": b.Y, "width": b.Width, "height": b.Height, "scale": 1}
	} else if in.FullPage {
		resAny, err := s.call(map[string]any{"type": "eval", "expression": "({w: document.documentElement.scrollWidth, h: document.documentElement.scrollHeight})"}, 0)
		if err != nil {
			return nil, nil, err
		}
		res, _ := resAny.(map[string]any)
		size, _ := res["value"].(map[string]any)
		if size != nil && truthy(size["w"]) || size != nil && intVal(size["w"]) != 0 {
			params["clip"] = map[string]any{"x": 0, "y": 0, "width": size["w"], "height": size["h"], "scale": 1}
		}
	}
	res, err := s.cdp("Page.captureScreenshot", params, 90)
	if err != nil {
		return nil, nil, err
	}
	data := strAny(res["data"])
	if data == "" {
		return nil, nil, errors.New("the browser returned no image data")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		raw = []byte(data)
	}
	if ptrStr(in.FilePath) != "" {
		savedPath, err := s.writeConfinedFile(*in.FilePath, raw)
		if err != nil {
			return nil, nil, err
		}
		return textResult(fmt.Sprintf("screenshot saved to %s (%d bytes)", savedPath, len(raw))), nil, nil
	}
	mime := "image/" + format
	if format == "jpeg" {
		mime = "image/jpeg"
	}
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
