package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeBridge answers /health and the list_tabs command the way the real
// bridge does, so tool tests need no Dia.
func fakeBridge(t *testing.T) *httptest.Server {
	t.Helper()
	return fakeBridgeWith(t, nil)
}

func fakeBridgeWith(t *testing.T, custom func(cmd map[string]any) (res any, errMsg string, handled bool)) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"pollers": 1})
	})
	mux.HandleFunc("/request", func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Cmd map[string]any `json:"cmd"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if custom != nil {
			if res, errMsg, handled := custom(payload.Cmd); handled {
				if errMsg != "" {
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": errMsg})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": res})
				return
			}
		}
		if payload.Cmd["type"] == "snapshot" {
			// The real extension returns ref ("e<backendNodeId>") rows with
			// no backendNodeId field; the parser must read the ref.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"count": 2,
					"elements": []any{
						map[string]any{"ref": "e22", "role": "link", "name": "Learn more"},
						map[string]any{"ref": "e5", "role": "button", "name": "Continue"},
					},
				},
			})
			return
		}
		if payload.Cmd["type"] == "list_tabs" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": []any{
					map[string]any{"tabId": 101, "title": "Example", "url": "https://example.com"},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": nil})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func connectTestClient(t *testing.T, bridge *httptest.Server) (*Server, *mcp.ClientSession) {
	t.Helper()
	s := New()
	s.bridgeURL = bridge.URL
	s.spawnBridge = func() {}
	srv := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{Instructions: instructions})
	s.register(srv)

	ctx := context.Background()
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, t1, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return s, cs
}

func TestToolsListAndListPages(t *testing.T) {
	bridge := fakeBridge(t)
	s := New()
	s.bridgeURL = bridge.URL
	s.spawnBridge = func() {}

	if serverName != "handcium" {
		t.Fatalf("serverName = %q, want %q (rename regression guard)", serverName, "handcium")
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{Instructions: instructions})
	s.register(srv)

	ctx := context.Background()
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, t1, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	listed, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"list_pages", "take_snapshot", "dia_claim", "dia_close_session", "evaluate_script", "lighthouse_audit"} {
		if !names[want] {
			t.Fatalf("tool %q missing from tools/list (%d tools)", want, len(listed.Tools))
		}
	}
	if len(listed.Tools) != 39 {
		t.Fatalf("tools/list count = %d, want 39 (the Python surface)", len(listed.Tools))
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_pages"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("list_pages returned tool error: %+v", res.Content)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("list_pages content is %T, want TextContent", res.Content[0])
	}
	if !strings.Contains(tc.Text, "1: Example (https://example.com)") {
		t.Fatalf("list_pages = %q", tc.Text)
	}

	snap, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "take_snapshot",
		Arguments: map[string]any{"pageId": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.IsError {
		t.Fatalf("take_snapshot returned tool error: %+v", snap.Content)
	}
	stc, ok := snap.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("take_snapshot content is %T, want TextContent", snap.Content[0])
	}
	if !strings.Contains(stc.Text, `uid=1_1 link "Learn more"`) ||
		!strings.Contains(stc.Text, `uid=1_2 button "Continue"`) {
		t.Fatalf("take_snapshot = %q", stc.Text)
	}
	if s.uids["1_1"] != 22 || s.uids["1_2"] != 5 {
		t.Fatalf("uid registry = %v, want ref backend ids 22 and 5", s.uids)
	}
}

func TestToolSchemasAndDataToolErrors(t *testing.T) {
	bridge := fakeBridgeWith(t, func(cmd map[string]any) (any, string, bool) {
		switch cmd["type"] {
		case "status":
			return map[string]any{"connected": true}, "", true
		case "cdp":
			if cmd["method"] == "Runtime.fail" {
				return nil, "cdp boom", true
			}
			return map[string]any{"ok": true}, "", true
		}
		return nil, "", false
	})
	_, cs := connectTestClient(t, bridge)
	ctx := context.Background()

	listed, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 39 {
		t.Fatalf("tools/list count = %d, want 39", len(listed.Tools))
	}

	byName := map[string]*mcp.Tool{}
	for _, tool := range listed.Tools {
		if tool.Description == "" {
			t.Errorf("tool %q has empty description", tool.Name)
		}
		if tool.InputSchema == nil {
			t.Errorf("tool %q has nil InputSchema", tool.Name)
		}
		if tool.OutputSchema != nil {
			t.Errorf("tool %q has non-nil OutputSchema %v, want nil (output type must stay any)", tool.Name, tool.OutputSchema)
		}
		byName[tool.Name] = tool
	}

	// Verify representative input schemas preserve expected properties.
	wantProps := map[string][]string{
		"new_page":              {"url", "timeout"},
		"list_network_requests": {"pageId", "pageSize", "pageIdx", "types"},
		"list_console_messages": {"pageId", "pageSize", "pageIdx", "types"},
		"evaluate_script":       {"pageId", "function", "args", "filePath"},
		"dia_cdp":               {"method", "params"},
	}
	for toolName, props := range wantProps {
		tool, ok := byName[toolName]
		if !ok {
			t.Fatalf("missing tool %q", toolName)
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %q: %v", toolName, err)
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("unmarshal schema for %q: %v", toolName, err)
		}
		propMap, _ := schema["properties"].(map[string]any)
		for _, p := range props {
			if _, has := propMap[p]; !has {
				t.Errorf("tool %q schema missing property %q (got %v)", toolName, p, propMap)
			}
		}
	}

	// addDataTool success returns structured content.
	statusRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "dia_status"})
	if err != nil {
		t.Fatalf("dia_status call failed: %v", err)
	}
	if statusRes.IsError {
		t.Fatalf("dia_status returned error: %+v", statusRes.Content)
	}
	if statusRes.StructuredContent == nil {
		t.Fatalf("dia_status returned nil StructuredContent")
	}

	// addDataTool error must return IsError without structured payload.
	domErrRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dia_dom",
		Arguments: map[string]any{"action": "invalid_action", "tab_id": 101},
	})
	if err != nil {
		t.Fatalf("dia_dom call failed: %v", err)
	}
	if !domErrRes.IsError {
		t.Fatalf("dia_dom with invalid action should return IsError")
	}
	if domErrRes.StructuredContent != nil {
		t.Fatalf("dia_dom error returned non-nil StructuredContent: %#v", domErrRes.StructuredContent)
	}

	cdpErrRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dia_cdp",
		Arguments: map[string]any{"method": "Runtime.fail"},
	})
	if err != nil {
		t.Fatalf("dia_cdp call failed: %v", err)
	}
	if !cdpErrRes.IsError {
		t.Fatalf("dia_cdp bridge error should return IsError")
	}
	if cdpErrRes.StructuredContent != nil {
		t.Fatalf("dia_cdp error returned non-nil StructuredContent: %#v", cdpErrRes.StructuredContent)
	}
}

func TestListNetworkFilteringAndPagination(t *testing.T) {
	var requests []any
	bridge := fakeBridgeWith(t, func(cmd map[string]any) (any, string, bool) {
		if cmd["type"] == "network" {
			return map[string]any{"requests": requests}, "", true
		}
		return nil, "", false
	})
	_, cs := connectTestClient(t, bridge)

	// Empty list preserves empty message.
	empty := callToolText(t, cs, "list_network_requests", map[string]any{"pageId": 1})
	if empty != "## Network requests\n(none captured yet; reload the page after attaching)" {
		t.Fatalf("empty list_network_requests = %q", empty)
	}

	// Populate 25 requests with mixed resource types.
	types := []string{"Document", "XHR", "fetch", "Script"}
	for i := 1; i <= 25; i++ {
		requests = append(requests, map[string]any{
			"requestId": fmt.Sprintf("r-%d", i),
			"method":    "GET",
			"url":       fmt.Sprintf("https://example.com/%d", i),
			"type":      types[(i-1)%len(types)],
			"status":    200,
			"bytes":     100 + i,
		})
	}

	// Default pageSize (0 -> 20): page 0 shows 1-20 of 25.
	page0 := callToolText(t, cs, "list_network_requests", map[string]any{"pageId": 1})
	lines0 := strings.Split(page0, "\n")
	if lines0[0] != "## Network requests (showing 1-20 of 25)" {
		t.Fatalf("page0 header = %q", lines0[0])
	}
	if len(lines0) != 21 {
		t.Fatalf("page0 line count = %d, want 21", len(lines0))
	}

	// Default pageSize (0 -> 20): page 1 shows 21-25 of 25.
	page1 := callToolText(t, cs, "list_network_requests", map[string]any{"pageId": 1, "pageIdx": 1})
	lines1 := strings.Split(page1, "\n")
	if lines1[0] != "## Network requests (showing 21-25 of 25)" {
		t.Fatalf("page1 header = %q", lines1[0])
	}
	if len(lines1) != 6 {
		t.Fatalf("page1 line count = %d, want 6", len(lines1))
	}

	// Case-insensitive type filter preserves original 1-based reqid.
	xhr := callToolText(t, cs, "list_network_requests", map[string]any{
		"pageId": 1,
		"types":  []string{"xhr"},
	})
	if !strings.HasPrefix(xhr, "## Network requests (showing 1-6 of 6)\n") {
		t.Fatalf("xhr header unexpected: %q", xhr)
	}
	if !strings.Contains(xhr, "reqid=2 GET https://example.com/2") ||
		!strings.Contains(xhr, "reqid=6 GET https://example.com/6") {
		t.Fatalf("xhr rows did not preserve 1-based reqid: %q", xhr)
	}

	// Filter matching nothing returns empty message.
	none := callToolText(t, cs, "list_network_requests", map[string]any{
		"pageId": 1,
		"types":  []string{"websocket"},
	})
	if none != "## Network requests\n(none captured yet; reload the page after attaching)" {
		t.Fatalf("unmatched filter = %q", none)
	}

	// Negative pageIdx clamps to 0.
	neg := callToolText(t, cs, "list_network_requests", map[string]any{
		"pageId":   1,
		"pageSize": 2,
		"pageIdx":  -3,
	})
	if !strings.HasPrefix(neg, "## Network requests (showing 1-2 of 25)\nreqid=1 ") {
		t.Fatalf("negative pageIdx = %q", neg)
	}

	// Out-of-range pageIdx prints showing 0 of N.
	oor := callToolText(t, cs, "list_network_requests", map[string]any{
		"pageId":   1,
		"pageSize": 10,
		"pageIdx":  5,
	})
	if oor != "## Network requests (showing 0 of 25)" {
		t.Fatalf("out-of-range pageIdx = %q", oor)
	}
}

func TestListConsoleFilteringAndPagination(t *testing.T) {
	var entries []any
	bridge := fakeBridgeWith(t, func(cmd map[string]any) (any, string, bool) {
		if cmd["type"] == "console" {
			return map[string]any{"entries": entries}, "", true
		}
		return nil, "", false
	})
	_, cs := connectTestClient(t, bridge)

	// Empty list preserves empty message.
	empty := callToolText(t, cs, "list_console_messages", map[string]any{"pageId": 1})
	if empty != "## Console messages\n(none)" {
		t.Fatalf("empty list_console_messages = %q", empty)
	}

	levels := []string{"info", "Warning", "ERROR"}
	for i := 1; i <= 25; i++ {
		entries = append(entries, map[string]any{
			"level": levels[(i-1)%len(levels)],
			"text":  fmt.Sprintf("msg %d", i),
		})
	}

	// Default pageSize (0 -> 20): page 0 shows 1-20 of 25.
	page0 := callToolText(t, cs, "list_console_messages", map[string]any{"pageId": 1})
	lines0 := strings.Split(page0, "\n")
	if lines0[0] != "## Console messages (showing 1-20 of 25)" {
		t.Fatalf("page0 header = %q", lines0[0])
	}
	if len(lines0) != 21 {
		t.Fatalf("page0 line count = %d, want 21", len(lines0))
	}

	// Case-insensitive level filter preserves original 1-based msgid.
	errs := callToolText(t, cs, "list_console_messages", map[string]any{
		"pageId": 1,
		"types":  []string{"error"},
	})
	if !strings.HasPrefix(errs, "## Console messages (showing 1-8 of 8)\n") {
		t.Fatalf("error filter header unexpected: %q", errs)
	}
	if !strings.Contains(errs, "msgid=3 [ERROR] msg 3") ||
		!strings.Contains(errs, "msgid=6 [ERROR] msg 6") {
		t.Fatalf("error rows did not preserve 1-based msgid: %q", errs)
	}

	// Filter matching nothing returns empty message.
	none := callToolText(t, cs, "list_console_messages", map[string]any{
		"pageId": 1,
		"types":  []string{"debug"},
	})
	if none != "## Console messages\n(none)" {
		t.Fatalf("unmatched filter = %q", none)
	}

	// Negative pageIdx clamps to 0.
	neg := callToolText(t, cs, "list_console_messages", map[string]any{
		"pageId":   1,
		"pageSize": 3,
		"pageIdx":  -1,
	})
	if !strings.HasPrefix(neg, "## Console messages (showing 1-3 of 25)\nmsgid=1 ") {
		t.Fatalf("negative pageIdx = %q", neg)
	}

	// Out-of-range pageIdx prints showing 0 of N.
	oor := callToolText(t, cs, "list_console_messages", map[string]any{
		"pageId":   1,
		"pageSize": 10,
		"pageIdx":  4,
	})
	if oor != "## Console messages (showing 0 of 25)" {
		t.Fatalf("out-of-range pageIdx = %q", oor)
	}
}

func TestDiaDetach(t *testing.T) {
	detachCalls := 0
	failDetach := false
	bridge := fakeBridgeWith(t, func(cmd map[string]any) (any, string, bool) {
		if cmd["type"] == "detach" {
			detachCalls++
			if failDetach {
				return nil, "detach failed", true
			}
			return map[string]any{"ok": true}, "", true
		}
		return nil, "", false
	})
	s, cs := connectTestClient(t, bridge)

	// Populate state via take_snapshot.
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	if s.attachedTab == nil || s.current == nil || len(s.uids) == 0 {
		t.Fatalf("expected attachedTab, current, and uids to be populated before detach")
	}

	out := callToolText(t, cs, "dia_detach", nil)
	if out != "detached" {
		t.Fatalf("dia_detach = %q, want %q", out, "detached")
	}
	if detachCalls != 1 {
		t.Fatalf("detachCalls = %d, want 1", detachCalls)
	}
	if s.attachedTab != nil || s.current != nil || len(s.uids) != 0 {
		t.Fatalf("state not cleared after dia_detach: attachedTab=%v current=%v uids=%v", s.attachedTab, s.current, s.uids)
	}

	failDetach = true
	errRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "dia_detach"})
	if err != nil {
		t.Fatalf("dia_detach error call failed: %v", err)
	}
	if !errRes.IsError {
		t.Fatalf("expected dia_detach to return IsError on bridge failure")
	}
}

func TestEvaluateScriptOnElement(t *testing.T) {
	var callFnParams map[string]any
	var callFnResult map[string]any
	bridge := fakeBridgeWith(t, func(cmd map[string]any) (any, string, bool) {
		if cmd["type"] != "cdp" {
			return nil, "", false
		}
		params, _ := cmd["params"].(map[string]any)
		switch cmd["method"] {
		case "DOM.getDocument":
			return map[string]any{"result": map[string]any{}}, "", true
		case "DOM.resolveNode":
			if intVal(params["backendNodeId"]) != 22 {
				return nil, fmt.Sprintf("unexpected backendNodeId %v", params["backendNodeId"]), true
			}
			return map[string]any{"result": map[string]any{"object": map[string]any{"objectId": "obj-22"}}}, "", true
		case "Runtime.callFunctionOn":
			callFnParams = params
			return map[string]any{"result": callFnResult}, "", true
		}
		return nil, "", false
	})
	s, cs := connectTestClient(t, bridge)

	// Populate uid 1_1 -> backendNodeId 22.
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	pageID := int64(1)
	uidArg := []any{map[string]any{"uid": "1_1"}}

	// Happy path: element function returns value.
	callFnResult = map[string]any{"result": map[string]any{"value": "Learn more"}}
	out, err := s.evaluate(evaluateIn{
		PageID:   &pageID,
		Function: "(el) => el.textContent",
		Args:     uidArg,
	})
	if err != nil {
		t.Fatalf("evaluate failed: %v", err)
	}
	if callFnParams["objectId"] != "obj-22" {
		t.Fatalf("Runtime.callFunctionOn objectId = %v, want obj-22", callFnParams["objectId"])
	}
	if callFnParams["functionDeclaration"] != "function(){ return ((el) => el.textContent)(this); }" {
		t.Fatalf("Runtime.callFunctionOn functionDeclaration = %v", callFnParams["functionDeclaration"])
	}
	if _, hasArgs := callFnParams["arguments"]; hasArgs {
		t.Fatalf("Runtime.callFunctionOn unexpectedly sent arguments: %v", callFnParams["arguments"])
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal evaluate_script output %q: %v", out, err)
	}
	if intVal(parsed["pageId"]) != 1 || parsed["result"] != "Learn more" {
		t.Fatalf("evaluate_script result = %v", parsed)
	}

	// Exception with exception.description.
	callFnResult = map[string]any{
		"exceptionDetails": map[string]any{
			"text":      "Uncaught",
			"exception": map[string]any{"description": "TypeError: boom"},
		},
	}
	_, err = s.evaluate(evaluateIn{
		PageID:   &pageID,
		Function: "(el) => el.nope()",
		Args:     uidArg,
	})
	if err == nil || !strings.Contains(err.Error(), "TypeError: boom") {
		t.Fatalf("expected TypeError: boom error, got %v", err)
	}

	// Exception with empty description falls back to exceptionDetails.text via callOnElement.
	callFnResult = map[string]any{
		"exceptionDetails": map[string]any{
			"text":      "Uncaught syntax error",
			"exception": map[string]any{},
		},
	}
	_, err = s.evaluate(evaluateIn{
		PageID:   &pageID,
		Function: "(el) => el",
		Args:     uidArg,
	})
	if err == nil || !strings.Contains(err.Error(), "Uncaught syntax error") {
		t.Fatalf("expected fallback text error, got %v", err)
	}
}

func TestDomActionStripsReservedKeysAndStampsAgent(t *testing.T) {
	var gotCmd map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"pollers": 1})
	})
	mux.HandleFunc("/request", func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Cmd map[string]any `json:"cmd"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotCmd = payload.Cmd
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"done": true}})
	})
	bridge := httptest.NewServer(mux)
	defer bridge.Close()

	s := New()
	s.bridgeURL = bridge.URL
	s.spawnBridge = func() {}

	_, err := s.domAction(domIn{
		Action: "click",
		TabID:  42,
		Args: map[string]any{
			"selector":         "#submit",
			"agent":            "spoofed-agent",
			"force":            true,
			"type":             "release",
			"tabId":            999,
			"includeRecovered": true,
		},
	})
	if err != nil {
		t.Fatalf("domAction returned error: %v", err)
	}
	if gotCmd == nil {
		t.Fatal("bridge did not receive command")
	}
	if gotCmd["type"] != "dom_click" {
		t.Fatalf("cmd.type = %v, want dom_click", gotCmd["type"])
	}
	if gotCmd["tabId"] != float64(42) {
		t.Fatalf("cmd.tabId = %v, want 42", gotCmd["tabId"])
	}
	if gotCmd["agent"] != lease.AgentID {
		t.Fatalf("cmd.agent = %v, want %q", gotCmd["agent"], lease.AgentID)
	}
	if _, hasForce := gotCmd["force"]; hasForce {
		t.Fatalf("cmd.force must be stripped, got %v", gotCmd)
	}
	if _, hasRecovered := gotCmd["includeRecovered"]; hasRecovered {
		t.Fatalf("cmd.includeRecovered must be stripped, got %v", gotCmd)
	}
	if gotCmd["selector"] != "#submit" {
		t.Fatalf("cmd.selector = %v, want #submit", gotCmd["selector"])
	}
}
