package mcpserver

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayptl-me/handcium/internal/sysutil"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPageLifecycleTools(t *testing.T) {
	t.Run("list_pages empty and populated", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs()
		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)

		empty := callToolText(t, cs, "list_pages", nil)
		if !strings.Contains(empty, "(none; open one with new_page)") {
			t.Fatalf("empty list_pages = %q, want the new_page next step", empty)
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
		mb.onCmd("claim", func(cmd map[string]any) map[string]any {
			mb.setTabs(
				map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"},
				map[string]any{"tabId": 202, "title": "Created", "url": strAny(cmd["url"])},
			)
			return map[string]any{"ok": true, "result": map[string]any{"tabId": 202}}
		})
		mb.onCmd("close_tab", func(cmd map[string]any) map[string]any {
			mb.setTabs(map[string]any{"tabId": 101, "title": "First", "url": "https://first.test"})
			// Empty result map: scopedReply enriches it with the confirmed
			// closed tabId the merged call() post-check demands.
			return map[string]any{"ok": true, "result": map[string]any{}}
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
		if errText := callToolError(t, cs, "close_page", map[string]any{"pageId": 99}); !strings.Contains(errText, "unknown pageId 99") ||
			!strings.Contains(errText, "Call list_pages") {
			t.Fatalf("close_page(99) err = %q, want unknown pageId 99 with the list_pages next step", errText)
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
			return map[string]any{"ok": true, "result": map[string]any{}}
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
	if len(reloads) != 1 || !sysutil.StrictBool(reloads[0]["ignoreCache"]) {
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

	dest := filepath.Join(s.fileRoot, "snap.txt")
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
	// Scoped worker commands replace the legacy DOM/Runtime CDP paths:
	// each action is bound to a fresh snapshot and consumes it.
	mb.onCmd("uid_click", func(cmd map[string]any) map[string]any {
		clicks := 1
		if cmd["dblClick"] == true {
			clicks = 2
		}
		return map[string]any{"ok": true, "result": map[string]any{"clicked": true, "clicks": clicks}}
	})
	mb.onCmd("uid_fill", func(cmd map[string]any) map[string]any {
		fields, _ := cmd["fields"].([]any)
		filled := make([]any, 0, len(fields))
		for _, f := range fields {
			if field, ok := f.(map[string]any); ok {
				filled = append(filled, field["backendNodeId"])
			}
		}
		return map[string]any{"ok": true, "result": map[string]any{"filled": filled}}
	})
	mb.onCmd("uid_hover", func(cmd map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"hovered": true}}
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	uidForBackend := func(backend int64) string {
		for uid, b := range s.uids {
			if b == backend {
				return uid
			}
		}
		t.Fatalf("no uid for backend %d in %v", backend, s.uids)
		return ""
	}
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// click single (consumes the snapshot)
	mb.resetRequests()
	uid := uidForBackend(22)
	out := callToolText(t, cs, "click", map[string]any{"pageId": 1, "uid": uid})
	if !strings.Contains(out, "clicked uid="+uid+" (1)") {
		t.Fatalf("single click = %q", out)
	}
	if clicks := mb.cmdsOfType("uid_click"); len(clicks) != 1 || intVal(clicks[0]["backendNodeId"]) != 22 ||
		strAny(clicks[0]["snapshotId"]) == "" {
		t.Fatalf("uid_click commands = %v, want backend 22 bound to a snapshot", clicks)
	}

	// click double + includeSnapshot, from a fresh snapshot
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	uid = uidForBackend(5)
	out = callToolText(t, cs, "click", map[string]any{
		"pageId":          1,
		"uid":             uid,
		"dblClick":        true,
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "clicked uid="+uid+" (2)") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("double click with snapshot = %q", out)
	}

	// fill + includeSnapshot, from the snapshot the double click left;
	// the value is never echoed back.
	uid = uidForBackend(22)
	out = callToolText(t, cs, "fill", map[string]any{
		"pageId":          1,
		"uid":             uid,
		"value":           "hello 'world'",
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "filled 1 field(s) on page 1") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("fill = %q", out)
	}
	if strings.Contains(out, "hello") || strings.Contains(out, "world") {
		t.Fatalf("fill echoed its value: %q", out)
	}

	// fill_form success + error branches
	if errText := callToolError(t, cs, "fill_form", map[string]any{"pageId": 1}); !strings.Contains(errText, "fill requires between 1 and 32 fields") {
		t.Fatalf("fill_form empty err = %q", errText)
	}
	if errText := callToolError(t, cs, "fill_form", map[string]any{
		"pageId":   1,
		"elements": []any{map[string]any{"uid": "", "value": "x"}},
	}); !strings.Contains(errText, "unknown or expired uid") {
		t.Fatalf("fill_form missing uid err = %q", errText)
	}
	out = callToolText(t, cs, "fill_form", map[string]any{
		"pageId": 1,
		"elements": []any{
			map[string]any{"uid": uidForBackend(22), "value": "alice"},
			map[string]any{"uid": uidForBackend(5), "value": "bob"},
		},
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "filled 2 field(s) on page 1") || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("fill_form = %q", out)
	}
	if strings.Contains(out, "alice") || strings.Contains(out, "bob") {
		t.Fatalf("fill_form echoed its values: %q", out)
	}

	// hover with includeSnapshot, from the snapshot fill_form left
	uid = uidForBackend(22)
	out = callToolText(t, cs, "hover", map[string]any{
		"pageId":          1,
		"uid":             uid,
		"includeSnapshot": true,
	})
	if !strings.Contains(out, "hover dispatched to uid="+uid) || !strings.Contains(out, "## Latest page snapshot") {
		t.Fatalf("hover = %q", out)
	}

	// drag is refused: a canceled drag cannot guarantee mouse release.
	if errText := callToolError(t, cs, "drag", map[string]any{
		"pageId":          1,
		"fromUid":         uidForBackend(22),
		"toUid":           uidForBackend(5),
		"includeSnapshot": true,
	}); !strings.Contains(errText, "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("drag err = %q, want ERR_SCOPED_CAPABILITY", errText)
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

	// uid arg is refused before dispatch (unscoped CDP path).
	if errText := callToolError(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(el) => el.textContent",
		"args":     []any{map[string]any{"uid": "1_1"}},
	}); !strings.Contains(errText, "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("uid evaluate_script err = %q, want ERR_SCOPED_CAPABILITY", errText)
	}

	// filePath with plain args
	dest := filepath.Join(s.fileRoot, "eval.json")
	out = callToolText(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(a) => a + 1",
		"args":     []any{41},
		"filePath": dest,
	})
	if out != "result saved to "+dest {
		t.Fatalf("filePath evaluate_script = %q", out)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read eval file: %v", err)
	}
	// The result file is MarshalIndent output, so compare the parsed
	// value rather than a compact-JSON substring.
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("unmarshal eval file %q: %v", string(raw), err)
	}
	if intVal(saved["sum"]) != 3 {
		t.Fatalf("eval file content = %q, want sum 3", string(raw))
	}
}

func TestTakeScreenshotTool(t *testing.T) {
	mb := newMockBridge(t)
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("fake-png-payload")...)
	jpegBytes := append([]byte{0xff, 0xd8, 0xff}, []byte("fake-jpeg-payload")...)
	mb.onCmd("screenshot", func(cmd map[string]any) map[string]any {
		data := pngBytes
		format := strAny(cmd["format"])
		if format == "" {
			format = "png"
		}
		if format == "jpeg" {
			data = jpegBytes
		}
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"base64": base64.StdEncoding.EncodeToString(data),
				"format": format,
			},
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
	if ic.MIMEType != "image/png" || string(ic.Data) != string(pngBytes) {
		t.Fatalf("ImageContent = (%q, %q), want (image/png, %q)", ic.MIMEType, ic.Data, pngBytes)
	}

	// 2. fullPage + jpeg + quality -> one scoped screenshot command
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
	shots := mb.cmdsOfType("screenshot")
	if len(shots) != 1 {
		t.Fatalf("screenshot calls = %d, want 1", len(shots))
	}
	if strAny(shots[0]["format"]) != "jpeg" || intVal(shots[0]["quality"]) != 80 || shots[0]["fullPage"] != true {
		t.Fatalf("screenshot cmd = %v, want format=jpeg quality=80 fullPage=true", shots[0])
	}

	// 3. uid + filePath -> verified element identity on the command
	mb.resetRequests()
	dest := filepath.Join(s.fileRoot, "elem.png")
	out := callToolText(t, cs, "take_screenshot", map[string]any{
		"pageId":   1,
		"uid":      "1_1",
		"filePath": dest,
	})
	if !strings.Contains(out, "screenshot saved to "+dest) {
		t.Fatalf("filePath screenshot = %q", out)
	}
	gotBytes, err := os.ReadFile(dest)
	if err != nil || string(gotBytes) != string(pngBytes) {
		t.Fatalf("saved screenshot = (%q, %v), want %q", string(gotBytes), err, string(pngBytes))
	}
	shots = mb.cmdsOfType("screenshot")
	if len(shots) != 1 || intVal(shots[0]["backendNodeId"]) != 22 || strAny(shots[0]["snapshotId"]) == "" {
		t.Fatalf("uid screenshot cmd = %v, want backendNodeId=22 with snapshotId", shots)
	}

	// 4. empty image data error
	mb.onCmd("screenshot", func(cmd map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"base64": "",
				"format": "png",
			},
		}
	})
	if errText := callToolError(t, cs, "take_screenshot", map[string]any{"pageId": 1}); !strings.Contains(errText, "unconfirmed or oversized screenshot") {
		t.Fatalf("empty image data err = %q", errText)
	}

	// 5. invalid base64 image data error
	mb.onCmd("screenshot", func(cmd map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"base64": "!!!not-valid-base64!!!",
				"format": "png",
			},
		}
	})
	if errText := callToolError(t, cs, "take_screenshot", map[string]any{"pageId": 1}); !strings.Contains(errText, "invalid screenshot data") {
		t.Fatalf("invalid base64 err = %q, want invalid screenshot data", errText)
	}
}
func TestValidateWebURLAndNavigationSchemeGuards(t *testing.T) {
	disallowed := []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"data:text/html,<h1>hi</h1>",
		"chrome://settings/",
		"chrome-extension://abcdefghijklmnop/shell.html",
		"about:blank",
		"about:srcdoc",
		"ftp://example.com/file.txt",
		"http://",
		"https:///no-host",
		"http://:8080/path",
		"not a url",
		"",
		"   ",
	}

	t.Run("validateWebURL accepts http and https with host", func(t *testing.T) {
		for _, raw := range []string{
			"http://127.0.0.1:9777/health",
			"https://example.com/path?q=1#top",
			"  HTTPS://EXAMPLE.COM/  ",
		} {
			got, err := validateWebURL(raw)
			if err != nil {
				t.Fatalf("validateWebURL(%q) unexpected error: %v", raw, err)
			}
			if got == "" {
				t.Fatalf("validateWebURL(%q) returned empty string", raw)
			}
		}
	})

	t.Run("new_page rejects disallowed schemes before calling bridge", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)

		for _, bad := range disallowed {
			mb.resetRequests()
			errText := callToolError(t, cs, "new_page", map[string]any{"url": bad})
			if errText == "" {
				t.Fatalf("new_page(%q) expected error, got none", bad)
			}
			if reqs := mb.requests(); len(reqs) != 0 {
				t.Fatalf("new_page(%q) sent %d bridge requests, want 0: %+v", bad, len(reqs), reqs)
			}
		}
	})

	t.Run("navigate_page rejects disallowed schemes before calling bridge", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)

		for _, bad := range disallowed {
			mb.resetRequests()
			errText := callToolError(t, cs, "navigate_page", map[string]any{
				"pageId": 1,
				"type":   "url",
				"url":    bad,
			})
			if errText == "" {
				t.Fatalf("navigate_page(%q) expected error, got none", bad)
			}
			if reqs := mb.requests(); len(reqs) != 0 {
				t.Fatalf("navigate_page(%q) sent %d bridge requests, want 0: %+v", bad, len(reqs), reqs)
			}
		}
	})
}
