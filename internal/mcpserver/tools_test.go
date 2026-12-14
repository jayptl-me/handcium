package mcpserver

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPageLifecycleTools(t *testing.T) {
	t.Run("list_pages empty and populated", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs()
		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)

		empty := callToolText(t, cs, "list_pages", nil)
		if !strings.Contains(empty, "(none)") {
			t.Fatalf("empty list_pages = %q, want (none)", empty)
		}

		mb.setTabs(
			map[string]any{"tabId": 101, "title": "", "url": "https://one.test"},
			map[string]any{"tabId": 202, "title": "Two", "url": "https://two.test"},
		)
		out := callToolText(t, cs, "list_pages", nil)
		if !strings.Contains(out, "1: (no title) (https://one.test)") ||
			!strings.Contains(out, "2: Two (https://two.test)") {
			t.Fatalf("list_pages = %q", out)
		}
	})

	t.Run("new_page select_page close_page", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs(map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"})
		mb.onCmd("create_tab", func(cmd map[string]any) map[string]any {
			mb.setTabs(
				map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"},
				map[string]any{"tabId": 202, "title": "Created", "url": strAny(cmd["url"])},
			)
			return map[string]any{"ok": true, "result": map[string]any{"tabId": 202}}
		})
		mb.onCmd("close_tab", func(cmd map[string]any) map[string]any {
			mb.setTabs(map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"})
			return map[string]any{"ok": true, "result": nil}
		})

		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)

		// new_page
		out := callToolText(t, cs, "new_page", map[string]any{"url": "https://created.test"})
		if !strings.Contains(out, "2: Created (https://created.test) [selected]") {
			t.Fatalf("new_page output = %q", out)
		}

		// select_page
		sel := callToolText(t, cs, "select_page", map[string]any{"pageId": 1})
		if sel != "selected page 1" {
			t.Fatalf("select_page = %q, want 'selected page 1'", sel)
		}
		if errText := callToolError(t, cs, "select_page", map[string]any{"pageId": 99}); !strings.Contains(errText, "unknown pageId 99") {
			t.Fatalf("select_page(99) err = %q, want unknown pageId 99", errText)
		}

		// close_page
		closed := callToolText(t, cs, "close_page", map[string]any{"pageId": 2})
		if strings.Contains(closed, "Created") || !strings.Contains(closed, "1: First") {
			t.Fatalf("close_page output = %q", closed)
		}
		closeCmds := mb.cmdsOfType("close_tab")
		if len(closeCmds) != 1 || intVal(closeCmds[0]["tabId"]) != 202 {
			t.Fatalf("close_tab commands = %v, want tabId=202", closeCmds)
		}
		if errText := callToolError(t, cs, "close_page", map[string]any{"pageId": 99}); !strings.Contains(errText, "unknown pageId 99") {
			t.Fatalf("close_page(99) err = %q, want unknown pageId 99", errText)
		}
	})

	t.Run("close_page cleans per-page uids, netIDs, consoleIDs, and current", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs(
			map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"},
			map[string]any{"tabId": 202, "title": "Second", "url": "https://second.test"},
		)
		mb.onCmd("close_tab", func(cmd map[string]any) map[string]any {
			mb.setTabs(map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"})
			return map[string]any{"ok": true, "result": nil}
		})

		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)
		_ = callToolText(t, cs, "list_pages", nil)

		// Select page 2 while attachedTab points to tab 101 (different tab).
		cur := int64(2)
		att := int64(101)
		s.current = &cur
		s.attachedTab = &att
		s.uids["1_1"] = 11
		s.uids["2_1"] = 21
		s.uids["2_2"] = 22
		s.netIDs[1] = []string{"req-1"}
		s.netIDs[2] = []string{"req-2"}
		s.consoleIDs[1] = []map[string]any{{"text": "c1"}}
		s.consoleIDs[2] = []map[string]any{{"text": "c2"}}

		_ = callToolText(t, cs, "close_page", map[string]any{"pageId": 2})

		if s.current != nil {
			t.Fatalf("s.current = %v, want nil after closing current page", *s.current)
		}
		if s.attachedTab == nil || *s.attachedTab != 101 {
			t.Fatalf("s.attachedTab = %v, want 101 preserved", s.attachedTab)
		}
		if _, has := s.uids["2_1"]; has {
			t.Fatalf("s.uids[2_1] was not deleted")
		}
		if _, has := s.uids["2_2"]; has {
			t.Fatalf("s.uids[2_2] was not deleted")
		}
		if s.uids["1_1"] != 11 {
			t.Fatalf("s.uids[1_1] = %v, want 11 preserved", s.uids["1_1"])
		}
		if _, has := s.netIDs[2]; has {
			t.Fatalf("s.netIDs[2] was not deleted")
		}
		if len(s.netIDs[1]) != 1 {
			t.Fatalf("s.netIDs[1] was unexpectedly modified: %v", s.netIDs[1])
		}
		if _, has := s.consoleIDs[2]; has {
			t.Fatalf("s.consoleIDs[2] was not deleted")
		}
		if len(s.consoleIDs[1]) != 1 {
			t.Fatalf("s.consoleIDs[1] was unexpectedly modified: %v", s.consoleIDs[1])
		}
	})
}

func TestNavigatePageTool(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)

	// Populate snapshot uids so we can verify navigate clears them.
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	if len(s.uids) == 0 {
		t.Fatalf("expected uids after take_snapshot")
	}

	// type: url (and default empty type)
	out := callToolText(t, cs, "navigate_page", map[string]any{
		"pageId": 1,
		"url":    "https://dest.test",
	})
	if out != "navigated page 1 (url)" {
		t.Fatalf("navigate url = %q", out)
	}
	if len(s.uids) != 0 {
		t.Fatalf("uids not cleared after navigate: %v", s.uids)
	}
	navCmds := mb.cmdsOfType("navigate")
	if len(navCmds) != 1 || strAny(navCmds[0]["url"]) != "https://dest.test" {
		t.Fatalf("navigate cmds = %v", navCmds)
	}

	// Missing url
	if errText := callToolError(t, cs, "navigate_page", map[string]any{"pageId": 1, "type": "url"}); !strings.Contains(errText, "url is required") {
		t.Fatalf("missing url err = %q", errText)
	}

	// Navigation errorText
	mb.onCmd("navigate", func(cmd map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"errorText": "net::ERR_NAME_NOT_RESOLVED"}}
	})
	if errText := callToolError(t, cs, "navigate_page", map[string]any{
		"pageId": 1,
		"type":   "url",
		"url":    "https://bad.invalid",
	}); !strings.Contains(errText, "net::ERR_NAME_NOT_RESOLVED") {
		t.Fatalf("navigate errorText err = %q", errText)
	}

	// reload with ignoreCache
	out = callToolText(t, cs, "navigate_page", map[string]any{
		"pageId":      1,
		"type":        "reload",
		"ignoreCache": true,
	})
	if out != "navigated page 1 (reload)" {
		t.Fatalf("reload = %q", out)
	}
	reloads := mb.cdpCalls("Page.reload")
	if len(reloads) != 1 || !truthy(reloads[0]["ignoreCache"]) {
		t.Fatalf("Page.reload calls = %v, want ignoreCache=true", reloads)
	}

	// back and forward
	out = callToolText(t, cs, "navigate_page", map[string]any{"pageId": 1, "type": "back"})
	if out != "navigated page 1 (back)" {
		t.Fatalf("back = %q", out)
	}
	out = callToolText(t, cs, "navigate_page", map[string]any{"pageId": 1, "type": "forward"})
	if out != "navigated page 1 (forward)" {
		t.Fatalf("forward = %q", out)
	}
	evalCmds := mb.cmdsOfType("eval")
	if len(evalCmds) != 2 ||
		strAny(evalCmds[0]["expression"]) != "history.back(); true" ||
		strAny(evalCmds[1]["expression"]) != "history.forward(); true" {
		t.Fatalf("back/forward eval cmds = %v", evalCmds)
	}

	// invalid type
	if errText := callToolError(t, cs, "navigate_page", map[string]any{"pageId": 1, "type": "warp"}); !strings.Contains(errText, "unknown navigation type warp") {
		t.Fatalf("invalid type err = %q", errText)
	}
}

func TestTakeSnapshotFilePath(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)

	dest := filepath.Join(t.TempDir(), "snap.txt")
	out := callToolText(t, cs, "take_snapshot", map[string]any{
		"pageId":   1,
		"filePath": dest,
	})
	if !strings.Contains(out, "snapshot saved to "+dest) {
		t.Fatalf("take_snapshot filePath = %q", out)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read snapshot file: %v", err)
	}
	if !strings.Contains(string(raw), `uid=1_1 link "Learn more"`) {
		t.Fatalf("snapshot file content = %q", string(raw))
	}
}

func TestClickFillFillFormHoverDragPressKeyTypeText(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCDP("DOM.resolveNode", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{
			"object": map[string]any{"objectId": "obj-" + strAny(intVal(params["backendNodeId"]))},
		})
	})
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		args, _ := params["arguments"].([]any)
		if len(args) == 1 {
			val := args[0].(map[string]any)["value"]
			return cdpOK(map[string]any{"result": map[string]any{"value": val}})
		}
		return cdpOK(map[string]any{"result": map[string]any{"value": "ok"}})
	})
	mb.onCDP("DOM.getBoxModel", func(params map[string]any) map[string]any {
		if intVal(params["backendNodeId"]) == 22 {
			return cdpOK(map[string]any{
				"model": map[string]any{"content": []any{10.0, 20.0, 50.0, 20.0, 50.0, 40.0, 10.0, 40.0}},
			})
		}
		return cdpOK(map[string]any{
			"model": map[string]any{"content": []any{100.0, 200.0, 140.0, 200.0, 140.0, 220.0, 100.0, 220.0}},
		})
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// click single
	mb.resetRequests()
	out := callToolText(t, cs, "click", map[string]any{"pageId": 1, "uid": "1_1"})
	if !strings.Contains(out, "clicked uid=1_1 (1)") {
		t.Fatalf("single click = %q", out)
	}

	// click double + includeSnapshot
	out = callToolText(t, cs, "click", map[string]any{
		"pageId":          1,
		"uid":             "1_2",
		"dblClick":        true,
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "clicked uid=1_2 (2)") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("double click with snapshot = %q", out)
	}

	// fill + includeSnapshot
	out = callToolText(t, cs, "fill", map[string]any{
		"pageId":          1,
		"uid":             "1_1",
		"value":           "hello 'world'",
		"includeSnapshot": true,
	})
	if !strings.Contains(out, `filled uid=1_1 with 'hello \'world\''`) || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("fill = %q", out)
	}

	// fill_form success + error branches
	if errText := callToolError(t, cs, "fill_form", map[string]any{"pageId": 1}); !strings.Contains(errText, "elements is required") {
		t.Fatalf("fill_form empty err = %q", errText)
	}
	if errText := callToolError(t, cs, "fill_form", map[string]any{
		"pageId":   1,
		"elements": []any{map[string]any{"uid": "", "value": "x"}},
	}); !strings.Contains(errText, "every element needs a uid") {
		t.Fatalf("fill_form missing uid err = %q", errText)
	}
	out = callToolText(t, cs, "fill_form", map[string]any{
		"pageId": 1,
		"elements": []any{
			map[string]any{"uid": "1_1", "value": "alice"},
			map[string]any{"uid": "1_2", "value": "bob"},
		},
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "filled uid=1_1 with 'alice'") ||
		!strings.Contains(out, "filled uid=1_2 with 'bob'") ||
		!strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("fill_form = %q", out)
	}

	// hover with includeSnapshot
	out = callToolText(t, cs, "hover", map[string]any{
		"pageId":          1,
		"uid":             "1_1",
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "hovered uid=1_1") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("hover = %q", out)
	}

	// drag with includeSnapshot
	out = callToolText(t, cs, "drag", map[string]any{
		"pageId":          1,
		"fromUid":         "1_1",
		"toUid":           "1_2",
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "dragged uid=1_1 to uid=1_2") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("drag = %q", out)
	}

	// press_key with includeSnapshot
	mb.resetRequests()
	out = callToolText(t, cs, "press_key", map[string]any{
		"pageId":          1,
		"key":             "Control+A",
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "pressed Control+A") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("press_key = %q", out)
	}
	if len(mb.cdpCalls("Input.dispatchKeyEvent")) != 2 {
		t.Fatalf("press_key key events = %d, want 2", len(mb.cdpCalls("Input.dispatchKeyEvent")))
	}

	// type_text without submitKey
	mb.resetRequests()
	out = callToolText(t, cs, "type_text", map[string]any{
		"pageId": 1,
		"text":   "hello",
	})
	if out != "typed 5 characters" {
		t.Fatalf("type_text = %q, want 'typed 5 characters'", out)
	}
	insertCalls := mb.cdpCalls("Input.insertText")
	if len(insertCalls) != 1 || strAny(insertCalls[0]["text"]) != "hello" {
		t.Fatalf("Input.insertText calls = %v", insertCalls)
	}
	if len(mb.cdpCalls("Input.dispatchKeyEvent")) != 0 {
		t.Fatalf("unexpected key events without submitKey")
	}

	// type_text with submitKey + includeSnapshot
	mb.resetRequests()
	out = callToolText(t, cs, "type_text", map[string]any{
		"pageId":          1,
		"text":            "go",
		"submitKey":       "Enter",
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "typed 2 characters") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("type_text submitKey = %q", out)
	}
	if len(mb.cdpCalls("Input.dispatchKeyEvent")) != 2 {
		t.Fatalf("submitKey key events = %d, want 2", len(mb.cdpCalls("Input.dispatchKeyEvent")))
	}

	// goRepr edge cases (nil and non-string scalar)
	if got := goRepr(nil); got != "None" {
		t.Fatalf("goRepr(nil) = %q, want None", got)
	}
	if got := goRepr(42); got != "42" {
		t.Fatalf("goRepr(42) = %q, want 42", got)
	}
}

func TestEvaluateScriptTool(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("eval", func(cmd map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"value": map[string]any{"expr": cmd["expression"], "sum": 3}},
		}
	})
	mb.onCDP("DOM.resolveNode", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"object": map[string]any{"objectId": "obj-22"}})
	})
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"result": map[string]any{"value": "Learn more"}})
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// Empty function error
	if errText := callToolError(t, cs, "evaluate_script", map[string]any{"pageId": 1}); !strings.Contains(errText, "function is required") {
		t.Fatalf("empty function err = %q", errText)
	}

	// Plain args (scalar + {value: ...} object)
	out := callToolText(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(a, b) => a + b",
		"args":     []any{1, map[string]any{"value": 2}},
	})
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal evaluate_script output %q: %v", out, err)
	}
	if intVal(parsed["pageId"]) != 1 {
		t.Fatalf("pageId = %v, want 1", parsed["pageId"])
	}
	evalCmds := mb.cmdsOfType("eval")
	if len(evalCmds) != 1 || strAny(evalCmds[0]["expression"]) != "((a, b) => a + b)(...[1,2])" {
		t.Fatalf("eval expression = %v", evalCmds)
	}

	// Plain JSON objects are preserved intact (only single-key {"value": ...} is unwrapped)
	mb.resetRequests()
	_ = callToolText(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(a, b, c) => [a, b, c]",
		"args": []any{
			map[string]any{"foo": "bar"},
			map[string]any{"value": 1, "extra": 2},
			map[string]any{"value": 3},
		},
	})
	evalCmds = mb.cmdsOfType("eval")
	if len(evalCmds) != 1 || strAny(evalCmds[0]["expression"]) != `((a, b, c) => [a, b, c])(...[{"foo":"bar"},{"extra":2,"value":1},3])` {
		t.Fatalf("plain object eval expression = %v", evalCmds)
	}

	// uid arg with extra args forwards all arguments in order
	mb.resetRequests()
	out = callToolText(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(prefix, el, opts) => prefix + el.textContent + opts.suffix",
		"args": []any{
			"pre:",
			map[string]any{"uid": "1_1"},
			map[string]any{"suffix": "!"},
		},
	})
	if !strings.Contains(out, `"result":"Learn more"`) {
		t.Fatalf("multi-arg uid evaluate_script = %q", out)
	}
	fnCalls := mb.cdpCalls("Runtime.callFunctionOn")
	if len(fnCalls) != 1 {
		t.Fatalf("Runtime.callFunctionOn calls = %d, want 1", len(fnCalls))
	}
	decl := strAny(fnCalls[0]["functionDeclaration"])
	if !strings.Contains(decl, "splice(1, 0, this)") {
		t.Fatalf("functionDeclaration = %q, want splice(1, 0, this)", decl)
	}
	callArgs, _ := fnCalls[0]["arguments"].([]any)
	if len(callArgs) != 2 {
		t.Fatalf("Runtime.callFunctionOn arguments = %v, want 2 extra args", callArgs)
	}
	arg0, _ := callArgs[0].(map[string]any)
	arg1, _ := callArgs[1].(map[string]any)
	arg1Val, _ := arg1["value"].(map[string]any)
	if strAny(arg0["value"]) != "pre:" || strAny(arg1Val["suffix"]) != "!" {
		t.Fatalf("Runtime.callFunctionOn arguments = %v, want [pre:, {suffix:!}]", callArgs)
	}

	// uid arg
	out = callToolText(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(el) => el.textContent",
		"args":     []any{map[string]any{"uid": "1_1"}},
	})
	if !strings.Contains(out, `"result":"Learn more"`) {
		t.Fatalf("uid evaluate_script = %q", out)
	}

	// filePath
	dest := filepath.Join(t.TempDir(), "eval.json")
	out = callToolText(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(el) => el.textContent",
		"args":     []any{map[string]any{"uid": "1_1"}},
		"filePath": dest,
	})
	if out != "result saved to "+dest {
		t.Fatalf("filePath evaluate_script = %q", out)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read eval file: %v", err)
	}
	if strings.TrimSpace(string(raw)) != `"Learn more"` {
		t.Fatalf("eval file content = %q", string(raw))
	}
}

func TestTakeScreenshotTool(t *testing.T) {
	mb := newMockBridge(t)
	imgBytes := []byte("fake-image-payload")
	mb.onCDP("Page.captureScreenshot", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"data": base64.StdEncoding.EncodeToString(imgBytes)})
	})
	mb.onCDP("DOM.getBoxModel", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{
			"model": map[string]any{"content": []any{5.0, 15.0, 55.0, 15.0, 55.0, 35.0, 5.0, 35.0}},
		})
	})
	mb.onCmd("eval", func(cmd map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"value": map[string]any{"w": 1280, "h": 2400}},
		}
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// 1. Viewport default png -> ImageContent
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "take_screenshot",
		Arguments: map[string]any{"pageId": 1},
	})
	if err != nil || res.IsError {
		t.Fatalf("viewport screenshot failed: err=%v res=%+v", err, res)
	}
	ic, ok := res.Content[0].(*mcp.ImageContent)
	if !ok {
		t.Fatalf("content type = %T, want *mcp.ImageContent", res.Content[0])
	}
	if ic.MIMEType != "image/png" || string(ic.Data) != string(imgBytes) {
		t.Fatalf("ImageContent = (%q, %q), want (image/png, %q)", ic.MIMEType, string(ic.Data), string(imgBytes))
	}

	// 2. fullPage + jpeg + quality
	mb.resetRequests()
	res, err = cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "take_screenshot",
		Arguments: map[string]any{
			"pageId":   1,
			"fullPage": true,
			"format":   "jpeg",
			"quality":  80,
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("fullPage jpeg screenshot failed: err=%v res=%+v", err, res)
	}
	ic = res.Content[0].(*mcp.ImageContent)
	if ic.MIMEType != "image/jpeg" {
		t.Fatalf("MIMEType = %q, want image/jpeg", ic.MIMEType)
	}
	shots := mb.cdpCalls("Page.captureScreenshot")
	if len(shots) != 1 {
		t.Fatalf("captureScreenshot calls = %d, want 1", len(shots))
	}
	if strAny(shots[0]["format"]) != "jpeg" || intVal(shots[0]["quality"]) != 80 {
		t.Fatalf("captureScreenshot params = %v, want format=jpeg quality=80", shots[0])
	}
	clip, _ := shots[0]["clip"].(map[string]any)
	if intVal(clip["x"]) != 0 || intVal(clip["y"]) != 0 || intVal(clip["width"]) != 1280 || intVal(clip["height"]) != 2400 {
		t.Fatalf("fullPage clip = %v, want 0,0,1280,2400", clip)
	}

	// 3. uid + filePath
	mb.resetRequests()
	dest := filepath.Join(t.TempDir(), "elem.png")
	out := callToolText(t, cs, "take_screenshot", map[string]any{
		"pageId":   1,
		"uid":      "1_1",
		"filePath": dest,
	})
	if !strings.Contains(out, "screenshot saved to "+dest) {
		t.Fatalf("filePath screenshot = %q", out)
	}
	gotBytes, err := os.ReadFile(dest)
	if err != nil || string(gotBytes) != string(imgBytes) {
		t.Fatalf("saved screenshot = (%q, %v), want %q", string(gotBytes), err, string(imgBytes))
	}
	shots = mb.cdpCalls("Page.captureScreenshot")
	clip, _ = shots[0]["clip"].(map[string]any)
	if x, _ := numVal(clip["x"]); x != 5 {
		t.Fatalf("uid clip.x = %v, want 5", clip["x"])
	}
	if y, _ := numVal(clip["y"]); y != 15 {
		t.Fatalf("uid clip.y = %v, want 15", clip["y"])
	}

	// 4. empty image data error
	mb.onCDP("Page.captureScreenshot", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"data": ""})
	})
	if errText := callToolError(t, cs, "take_screenshot", map[string]any{"pageId": 1}); !strings.Contains(errText, "no image data") {
		t.Fatalf("empty image data err = %q", errText)
	}

	// 5. invalid base64 image data error
	mb.onCDP("Page.captureScreenshot", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"data": "!!!not-valid-base64!!!"})
	})
	if errText := callToolError(t, cs, "take_screenshot", map[string]any{"pageId": 1}); !strings.Contains(errText, "base64") {
		t.Fatalf("invalid base64 err = %q, want base64 decode error", errText)
	}
}
