package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestDiaCDPAllowlist(t *testing.T) {
	var mu sync.Mutex
	var cmds []map[string]any
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		mu.Lock()
		cmds = append(cmds, op)
		mu.Unlock()
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{
				map[string]any{"tabId": 101, "title": "Example", "url": "https://example.com", "ours": true, "ownerVerified": true},
			})
		case "attach", "activate_tab":
			scopedSuccess(w, map[string]any{"tabId": 101, "ownerVerified": true})
		case "cdp":
			scopedSuccess(w, map[string]any{"result": map[string]any{"reloaded": true}})
		default:
			scopedSuccess(w, map[string]any{})
		}
	})
	cs := connectTestClient(t, s)
	ctx := context.Background()

	blocked := []string{
		"Storage.getCookies",
		"Network.clearBrowserCookies",
		"Network.getAllCookies",
		"DOM.setFileInputFiles",
		"Browser.getVersion",
		"Target.createTarget",
		"Fetch.enable",
		"",
	}
	for _, method := range blocked {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_cdp",
			Arguments: map[string]any{"method": method},
		})
		if err != nil {
			t.Fatalf("dia_cdp(%q) transport error: %v", method, err)
		}
		if !res.IsError {
			t.Fatalf("dia_cdp(%q) succeeded, want refusal error", method)
		}
		tc, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("dia_cdp(%q) content = %T, want TextContent", method, res.Content[0])
		}
		if !strings.Contains(tc.Text, "not allowed") || !strings.Contains(tc.Text, method) {
			t.Fatalf("dia_cdp(%q) error = %q, want refusal naming method", method, tc.Text)
		}
	}
	mu.Lock()
	gotBlocked := len(cmds)
	mu.Unlock()
	if gotBlocked != 0 {
		t.Fatalf("blocked dia_cdp calls reached bridge: %+v", cmds)
	}

	// Allowlisted method succeeds and forwards to the bridge.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dia_cdp",
		Arguments: map[string]any{"method": "Page.reload", "params": map[string]any{"ignoreCache": true}},
	})
	if err != nil {
		t.Fatalf("dia_cdp(Page.reload) transport error: %v", err)
	}
	if res.IsError {
		t.Fatalf("dia_cdp(Page.reload) returned error: %+v", res.Content)
	}
	var sawReload bool
	mu.Lock()
	for _, cmd := range cmds {
		if cmd["type"] == "cdp" && cmd["method"] == "Page.reload" {
			sawReload = true
		}
	}
	mu.Unlock()
	if !sawReload {
		t.Fatalf("expected bridge to receive cdp Page.reload, got %+v", cmds)
	}
}

func TestDomActionRefusedByScopedProtocol(t *testing.T) {
	s := New()
	if _, err := s.call(map[string]any{"type": "dom_click", "tabId": 42}, 1); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("dom_click err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}
