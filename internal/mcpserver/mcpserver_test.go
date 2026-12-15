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

// A legacy path or an outer targeting field is a test failure, even when
// the tool itself reports an error.
func newScopedFixture(t *testing.T, reply func(http.ResponseWriter, map[string]any)) *Server {
	t.Helper()
	s := New()
	serveScoped(t, reply, s)
	return s
}

func serveScoped(t *testing.T, reply func(http.ResponseWriter, map[string]any), clients ...*Server) {
	t.Helper()
	t.Setenv("DIA_BRIDGE_TOKEN", "mcp-fixture")
	t.Setenv("DIA_WAKE", "0")
	owners := map[string]bool{}
	for _, s := range clients {
		if !lease.ValidOwner(s.owner) || owners[s.owner] {
			t.Fatal("each client needs a distinct live owner")
		}
		owners[s.owner] = true
	}
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			_ = json.NewEncoder(w).Encode(map[string]any{"last_poll_seconds_ago": 0})
			return
		}
		if r.Method != http.MethodPost || r.URL.RequestURI() != lease.ScopedPath || r.Header.Get("x-bridge-token") != "mcp-fixture" {
			t.Errorf("unexpected bridge request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		cmd, _ := payload["cmd"].(map[string]any)
		op, _ := cmd["command"].(map[string]any)
		if len(payload) != 2 || payload["timeout"] == nil || len(cmd) != 2 || cmd["type"] != lease.ScopedProtocol ||
			!owners[strAny(op["agent"])] {
			t.Errorf("unexpected wire envelope: %v", payload)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reply(w, op)
	}))
	t.Cleanup(bridge.Close)
	for _, s := range clients {
		s.bridgeURL = bridge.URL
		s.spawnBridge = func() { t.Error("unexpected bridge spawn") }
	}
}

func scopedSuccess(w http.ResponseWriter, result any) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "012345abcdef", "lease": 1, "scopedProtocol": lease.ScopedProtocol, "ok": true, "result": result,
	})
}

func connectTestClient(t *testing.T, s *Server) *mcp.ClientSession {
	t.Helper()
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
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestToolsListAndListPages(t *testing.T) {
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		if op["type"] != "list_tabs" && (op["tabId"] != float64(101) || op["requireOwner"] != true) {
			t.Errorf("missing exact owner check: %v", op)
		}
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{map[string]any{
				"tabId": 101, "windowId": 17, "ours": true, "ownerVerified": true,
				"title": "Example", "url": "https://example.com",
			}})
		case "attach", "activate_tab":
			scopedSuccess(w, map[string]any{"tabId": 101, "ownerVerified": true})
		case "snapshot":
			// The extension's ref is the backend id; no backendNodeId field.
			scopedSuccess(w, map[string]any{
				"tabId": 101, "ownerVerified": true, "snapshotId": "012345abcdef", "count": 2,
				"elements": []any{
					map[string]any{"ref": "e22", "role": "link", "name": "Learn more"},
					map[string]any{"ref": "e5", "role": "button", "name": "Continue"},
				},
			})
		default:
			t.Errorf("unexpected command: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	ctx := context.Background()
	cs := connectTestClient(t, s)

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
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{map[string]any{
				"tabId": 101, "windowId": 17, "ours": true, "ownerVerified": true,
				"title": "Example", "url": "https://example.com",
			}})
		case "attach", "activate_tab":
			scopedSuccess(w, map[string]any{"tabId": 101, "ownerVerified": true})
		case "status":
			scopedSuccess(w, map[string]any{"scopedProtocol": lease.ScopedProtocol, "scopedBrowserCommands": true})
		case "cdp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "012345abcdef", "lease": 1, "scopedProtocol": lease.ScopedProtocol, "ok": false, "error": "cdp boom",
			})
		default:
			t.Errorf("unexpected command: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	cs := connectTestClient(t, s)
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

	// Refused tool returns IsError without structured payload.
	domErrRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dia_dom",
		Arguments: map[string]any{"action": "read", "tab_id": 101},
	})
	if err != nil {
		t.Fatalf("dia_dom call failed: %v", err)
	}
	if !domErrRes.IsError {
		t.Fatalf("dia_dom should return IsError under scoped protocol")
	}
	if domErrRes.StructuredContent != nil {
		t.Fatalf("dia_dom error returned non-nil StructuredContent: %#v", domErrRes.StructuredContent)
	}

	// addDataTool error (both refused method and bridge error) must return IsError without structured payload.
	for _, method := range []string{"Runtime.fail", "Page.reload"} {
		cdpErrRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_cdp",
			Arguments: map[string]any{"method": method},
		})
		if err != nil {
			t.Fatalf("dia_cdp(%s) call failed: %v", method, err)
		}
		if !cdpErrRes.IsError {
			t.Fatalf("dia_cdp(%s) should return IsError", method)
		}
		if cdpErrRes.StructuredContent != nil {
			t.Fatalf("dia_cdp(%s) error returned non-nil StructuredContent: %#v", method, cdpErrRes.StructuredContent)
		}
	}
}

func TestFilterAndPaginate(t *testing.T) {
	// Empty input returns empty window and total 0.
	if w, start, total := filterAndPaginate(nil, "type", nil, 0, 0); len(w) != 0 || start != 0 || total != 0 {
		t.Fatalf("empty = (%v, %d, %d), want (nil, 0, 0)", w, start, total)
	}

	types := []string{"Document", "XHR", "fetch", "Script"}
	records := make([]map[string]any, 0, 25)
	for i := 1; i <= 25; i++ {
		records = append(records, map[string]any{
			"type": types[(i-1)%len(types)],
			"url":  fmt.Sprintf("https://example.com/%d", i),
		})
	}

	// Default pageSize (0 or negative -> 20): page 0 shows 1-20 of 25.
	w0, s0, tot0 := filterAndPaginate(records, "type", nil, 0, 0)
	if tot0 != 25 || s0 != 0 || len(w0) != 20 || w0[0].idx != 1 || w0[19].idx != 20 {
		t.Fatalf("page0 = (len=%d, start=%d, total=%d)", len(w0), s0, tot0)
	}
	wNegSize, _, _ := filterAndPaginate(records, "type", nil, -5, 0)
	if len(wNegSize) != 20 {
		t.Fatalf("negative pageSize len = %d, want 20", len(wNegSize))
	}

	// Page 1 shows 21-25 of 25.
	w1, s1, tot1 := filterAndPaginate(records, "type", nil, 0, 1)
	if tot1 != 25 || s1 != 20 || len(w1) != 5 || w1[0].idx != 21 || w1[4].idx != 25 {
		t.Fatalf("page1 = (len=%d, start=%d, total=%d)", len(w1), s1, tot1)
	}

	// Case-insensitive filtering preserves original 1-based idx.
	wXHR, sXHR, totXHR := filterAndPaginate(records, "type", []string{"xhr"}, 0, 0)
	if totXHR != 6 || sXHR != 0 || len(wXHR) != 6 || wXHR[0].idx != 2 || wXHR[1].idx != 6 {
		t.Fatalf("xhr filter = (len=%d, start=%d, total=%d, first=%v)", len(wXHR), sXHR, totXHR, wXHR)
	}

	// Filter matching nothing returns total 0.
	if wNone, _, totNone := filterAndPaginate(records, "type", []string{"websocket"}, 0, 0); len(wNone) != 0 || totNone != 0 {
		t.Fatalf("unmatched filter = (len=%d, total=%d), want (0, 0)", len(wNone), totNone)
	}

	// Negative pageIdx clamps to 0.
	wNeg, sNeg, _ := filterAndPaginate(records, "type", nil, 2, -3)
	if sNeg != 0 || len(wNeg) != 2 || wNeg[0].idx != 1 {
		t.Fatalf("negative pageIdx = (len=%d, start=%d)", len(wNeg), sNeg)
	}

	// Out-of-range pageIdx returns empty window with total preserved.
	wOOR, _, totOOR := filterAndPaginate(records, "type", nil, 10, 5)
	if len(wOOR) != 0 || totOOR != 25 {
		t.Fatalf("out-of-range pageIdx = (len=%d, total=%d), want (0, 25)", len(wOOR), totOOR)
	}
}

func TestDiaDetach(t *testing.T) {
	detachCalls := 0
	failDetach := false
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{map[string]any{
				"tabId": 101, "windowId": 17, "ours": true, "ownerVerified": true,
				"title": "Example", "url": "https://example.com",
			}})
		case "attach", "activate_tab":
			scopedSuccess(w, map[string]any{"tabId": 101, "ownerVerified": true})
		case "snapshot":
			scopedSuccess(w, map[string]any{
				"tabId": 101, "ownerVerified": true, "snapshotId": "012345abcdef", "count": 1,
				"elements": []any{map[string]any{"ref": "e22", "role": "link", "name": "Learn more"}},
			})
		case "detach":
			detachCalls++
			if failDetach {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": "012345abcdef", "lease": 1, "scopedProtocol": lease.ScopedProtocol, "ok": false, "error": "detach failed",
				})
				return
			}
			scopedSuccess(w, map[string]any{"detached": []any{101}, "failedToDetach": []any{}})
		default:
			t.Errorf("unexpected command: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	cs := connectTestClient(t, s)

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

	// Re-attach and verify bridge failure propagates as IsError while retaining selection.
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	failDetach = true
	errRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "dia_detach"})
	if err != nil {
		t.Fatalf("dia_detach error call failed: %v", err)
	}
	if !errRes.IsError {
		t.Fatalf("expected dia_detach to return IsError on bridge failure")
	}
	if s.attachedTab == nil || *s.attachedTab != 101 {
		t.Fatalf("failed detach must retain attachedTab=101, got %v", s.attachedTab)
	}
}

func TestDomActionRefusedByScopedProtocol(t *testing.T) {
	s := New()
	if _, err := s.call(map[string]any{"type": "dom_click", "tabId": 42}, 1); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("dom_click err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}
