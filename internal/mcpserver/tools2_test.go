package mcpserver

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bridgeCall struct {
	Cmd     map[string]any `json:"cmd"`
	Timeout float64        `json:"timeout"`
}

type handlerBridge struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []bridgeCall
}

func newHandlerBridge(t *testing.T, handler func(cmd map[string]any, timeout float64) map[string]any) *handlerBridge {
	t.Helper()
	mb := &handlerBridge{}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"pollers": 1, "last_poll_seconds_ago": 1})
	})
	handle := func(w http.ResponseWriter, r *http.Request) {
		var payload bridgeCall
		_ = json.NewDecoder(r.Body).Decode(&payload)
		payload.Cmd = unwrapScopedCmd(payload.Cmd)
		mb.mu.Lock()
		mb.calls = append(mb.calls, payload)
		mb.mu.Unlock()

		var resp map[string]any
		if handler != nil {
			resp = handler(payload.Cmd, payload.Timeout)
		}
		if resp == nil {
			switch payload.Cmd["type"] {
			case "list_tabs":
				resp = map[string]any{
					"ok": true,
					"result": []any{
						map[string]any{"tabId": 101, "windowId": 10, "title": "Example", "url": "https://example.com"},
					},
				}
			default:
				resp = map[string]any{"ok": true, "result": map[string]any{}}
			}
		}
		scopedReply(w, payload.Cmd, resp)
	}
	mux.HandleFunc(lease.ScopedPath, handle)
	mb.server = httptest.NewServer(mux)
	t.Cleanup(mb.server.Close)
	return mb
}

func (mb *handlerBridge) recordedCalls() []bridgeCall {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	out := make([]bridgeCall, len(mb.calls))
	copy(out, mb.calls)
	return out
}

func newHandlerTestServer(t *testing.T, mb *handlerBridge) *Server {
	t.Helper()
	if os.Getenv("DIA_BRIDGE_TOKEN") == "" {
		t.Setenv("DIA_BRIDGE_TOKEN", "test-token")
	}
	if os.Getenv("DIA_WAKE") == "" {
		t.Setenv("DIA_WAKE", "0")
	}
	s := New()
	s.bridgeURL = mb.server.URL
	s.spawnBridge = func() {}
	return s
}

func newTestClientSession(t *testing.T, s *Server) *mcp.ClientSession {
	t.Helper()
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

func toolText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatalf("empty tool result content")
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("tool result content is %T, want *mcp.TextContent", res.Content[0])
	}
	return tc.Text
}

func int64Ptr(v int64) *int64       { return &v }
func float64Ptr(v float64) *float64 { return &v }
func strPtrVal(v string) *string    { return &v }

func refusedByScoped(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}

func TestListNetworkRefusedByScopedProtocol(t *testing.T) {
	// Network history belongs to the whole worker, not to this session,
	// so the scoped protocol refuses it before dispatch (the MCP tool
	// registration refuses it too). Pagination of a pooled log is
	// unreachable under scoped isolation.
	mb := newHandlerBridge(t, nil)
	s := newHandlerTestServer(t, mb)

	for _, in := range []netListIn{
		{PageSize: -5, PageIdx: 0},
		{PageSize: 1, PageIdx: -3},
		{PageSize: 10, PageIdx: 5},
		{Types: []string{"FETCH"}},
		{Types: []string{"image"}},
		{},
	} {
		_, err := s.listNetwork(in)
		refusedByScoped(t, err)
	}
	for _, c := range mb.recordedCalls() {
		if c.Cmd["type"] == "network" {
			t.Fatalf("network command dispatched: %v", c.Cmd)
		}
	}
}

func TestGetNetworkRefusedByScopedProtocol(t *testing.T) {
	// Response bodies are not session-scoped; getNetwork first needs
	// listNetwork, which the scoped protocol refuses.
	mb := newHandlerBridge(t, nil)
	s := newHandlerTestServer(t, mb)

	_, err := s.getNetwork(netGetIn{})
	refusedByScoped(t, err)
	_, err = s.getNetwork(netGetIn{ReqID: int64Ptr(1)})
	refusedByScoped(t, err)
	for _, c := range mb.recordedCalls() {
		if c.Cmd["type"] == "network" || c.Cmd["type"] == "body" {
			t.Fatalf("unscoped command dispatched: %v", c.Cmd)
		}
	}
}

func TestListConsoleRefusedByScopedProtocol(t *testing.T) {
	// Console history belongs to the whole worker, not to this session,
	// so the scoped protocol refuses it before dispatch.
	mb := newHandlerBridge(t, nil)
	s := newHandlerTestServer(t, mb)

	for _, in := range []consoleListIn{
		{PageSize: -5, PageIdx: 0},
		{PageSize: 1, PageIdx: -2},
		{PageSize: 10, PageIdx: 5},
		{Types: []string{"ERROR"}},
		{Types: []string{"debug"}},
		{},
	} {
		_, err := s.listConsole(in)
		refusedByScoped(t, err)
	}
	for _, c := range mb.recordedCalls() {
		if c.Cmd["type"] == "console" {
			t.Fatalf("console command dispatched: %v", c.Cmd)
		}
	}
}

func TestGetConsoleRefusedByScopedProtocol(t *testing.T) {
	// getConsole first needs listConsole, which the scoped protocol refuses.
	mb := newHandlerBridge(t, nil)
	s := newHandlerTestServer(t, mb)

	_, err := s.getConsole(consoleGetIn{})
	refusedByScoped(t, err)
	_, err = s.getConsole(consoleGetIn{MsgID: 2})
	refusedByScoped(t, err)
	for _, c := range mb.recordedCalls() {
		if c.Cmd["type"] == "console" {
			t.Fatalf("console command dispatched: %v", c.Cmd)
		}
	}
}

func TestDiaDomRefusedByScopedProtocol(t *testing.T) {
	s := New()
	if _, err := s.call(map[string]any{"type": "dom_read", "tabId": 101}, 1); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("dom_read err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}

func TestClaimReleaseAndDetach(t *testing.T) {
	t.Run("claim existing tabId", func(t *testing.T) {
		mb := newHandlerBridge(t, nil)
		s := newHandlerTestServer(t, mb)

		out, err := s.claim(claimIn{TabID: int64Ptr(101)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if intVal(out["tabId"]) != 101 || intVal(out["windowId"]) != 10 {
			t.Fatalf("unexpected claim output: %+v", out)
		}
		if s.attachedTab == nil || *s.attachedTab != 101 {
			t.Fatalf("attachedTab = %v, want 101", s.attachedTab)
		}
	})

	t.Run("claim new tab with URL and release with shared window then removed", func(t *testing.T) {
		releaseResp := map[string]any{
			"closed":        []any{202},
			"unattributed":  []any{303},
			"windowRemoved": false,
			"why":           "shared",
			"sharedWith":    []any{404},
		}
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			switch cmd["type"] {
			case "ensure_window":
				return map[string]any{"ok": true, "result": map[string]any{"windowId": 55}}
			case "claim":
				return map[string]any{"ok": true, "result": map[string]any{"tabId": 202, "windowId": 55}}
			case "release":
				return map[string]any{"ok": true, "result": releaseResp}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)

		claimed, err := s.claim(claimIn{URL: strPtrVal("https://example.org")})
		if err != nil {
			t.Fatalf("unexpected claim error: %v", err)
		}
		if intVal(claimed["tabId"]) != 202 || intVal(claimed["windowId"]) != 55 {
			t.Fatalf("unexpected claim result: %+v", claimed)
		}
		if s.window == nil || *s.window != 55 {
			t.Fatalf("s.window = %v, want 55", s.window)
		}

		// Recovered tabs lack a verified owner, so release(true) is
		// refused and must not touch the leased window.
		if _, err := s.release(true); err == nil || !strings.Contains(err.Error(), "release refused") {
			t.Fatalf("release(true) err = %v, want release refused", err)
		}
		if s.window == nil || *s.window != 55 {
			t.Fatalf("refused release moved s.window = %v, want 55", s.window)
		}

		// Shared window -> s.window is preserved.
		rel, err := s.release(false)
		if err != nil {
			t.Fatalf("unexpected release error: %v", err)
		}
		if rel["why"] != "shared" || len(rel["sharedWith"].([]int64)) != 1 || len(rel["unattributed"].([]int64)) != 1 {
			t.Fatalf("unexpected release result: %+v", rel)
		}
		if s.window == nil || *s.window != 55 {
			t.Fatalf("expected s.window to stay 55 while shared, got %v", s.window)
		}

		// Now windowRemoved: true -> s.window cleared.
		releaseResp = map[string]any{"closed": []any{}, "windowRemoved": true}
		rel, err = s.release(false)
		if err != nil {
			t.Fatalf("unexpected second release error: %v", err)
		}
		if !truthy(rel["windowRemoved"]) || s.window != nil {
			t.Fatalf("expected window removed and s.window nil, got rel=%+v window=%v", rel, s.window)
		}
	})

	t.Run("claim returns error when extension returns no tabId", func(t *testing.T) {
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			switch cmd["type"] {
			case "ensure_window":
				return map[string]any{"ok": true, "result": map[string]any{"windowId": 55}}
			case "claim":
				return map[string]any{"ok": true, "result": map[string]any{}}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)
		if _, err := s.claim(claimIn{}); err == nil {
			t.Fatalf("expected error when extension opens no tab")
		}
	})

	t.Run("callDetachLocked clears state and propagates error", func(t *testing.T) {
		failDetach := false
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			if cmd["type"] == "detach" && failDetach {
				return map[string]any{"ok": false, "error": "detach failed"}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)
		s.attachedTab = int64Ptr(101)
		s.current = int64Ptr(1)
		s.uids["1_1"] = 42

		msg, err := s.callDetachLocked()
		if err != nil || msg != "detached" {
			t.Fatalf("callDetachLocked = (%q, %v), want (detached, nil)", msg, err)
		}
		if s.attachedTab != nil || s.current != nil || len(s.uids) != 0 {
			t.Fatalf("expected state cleared after detach")
		}

		// A failed detach retains the selection for a later retry;
		// a detached server has nothing to detach.
		failDetach = true
		s.attachedTab = int64Ptr(101)
		if _, err := s.callDetachLocked(); err == nil {
			t.Fatalf("expected detach error")
		}
		if s.attachedTab == nil || *s.attachedTab != 101 {
			t.Fatalf("failed detach must retain selection, got %v", s.attachedTab)
		}
	})

	t.Run("dia_detach preserves state on bridge error and clears on success", func(t *testing.T) {
		failDetach := true
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			if cmd["type"] == "detach" && failDetach {
				return map[string]any{"ok": false, "error": "detach failed"}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)
		cs := newTestClientSession(t, s)
		s.attachedTab = int64Ptr(101)
		s.current = int64Ptr(1)
		s.uids["1_1"] = 42

		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "dia_detach"})
		if err == nil && !res.IsError {
			t.Fatalf("expected dia_detach error")
		}
		if s.attachedTab == nil || *s.attachedTab != 101 || s.current == nil || *s.current != 1 || s.uids["1_1"] != 42 {
			t.Fatalf("expected state preserved on dia_detach error, got attached=%v current=%v uids=%v", s.attachedTab, s.current, s.uids)
		}

		failDetach = false
		res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "dia_detach"})
		if err != nil || res.IsError {
			t.Fatalf("dia_detach failed: err=%v res=%+v", err, res)
		}
		if s.attachedTab != nil || s.current != nil || len(s.uids) != 0 {
			t.Fatalf("expected state cleared after dia_detach success, got attached=%v current=%v uids=%v", s.attachedTab, s.current, s.uids)
		}
	})

	t.Run("release preserves state on bridge error", func(t *testing.T) {
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			if cmd["type"] == "release" {
				return map[string]any{"ok": false, "error": "release failed"}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)
		s.attachedTab = int64Ptr(202)
		s.current = int64Ptr(2)
		s.window = int64Ptr(55)
		s.uids["2_1"] = 99

		if _, err := s.release(false); err == nil {
			t.Fatalf("expected release error")
		}
		if s.attachedTab == nil || *s.attachedTab != 202 || s.current == nil || *s.current != 2 || s.window == nil || *s.window != 55 || s.uids["2_1"] != 99 {
			t.Fatalf("expected state preserved on release error, got attached=%v current=%v window=%v uids=%v", s.attachedTab, s.current, s.window, s.uids)
		}
	})
}

func TestWaitFor(t *testing.T) {
	t.Run("empty text returns error", func(t *testing.T) {
		mb := newHandlerBridge(t, nil)
		s := newHandlerTestServer(t, mb)
		if _, err := s.waitFor(waitIn{}); err == nil {
			t.Fatalf("expected error for empty text")
		}
	})

	t.Run("finds text after polling", func(t *testing.T) {
		evalCount := 0
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			if cmd["type"] == "eval" {
				evalCount++
				if evalCount >= 2 {
					return map[string]any{"ok": true, "result": map[string]any{"value": "Checkout"}}
				}
				return map[string]any{"ok": true, "result": map[string]any{"value": nil}}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)

		out, err := s.waitFor(waitIn{Text: []string{"Checkout"}, Timeout: 2000})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != `found "Checkout" on page 1` {
			t.Fatalf("got %q", out)
		}
	})

	t.Run("timeout returns formatted error", func(t *testing.T) {
		mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
			if cmd["type"] == "eval" {
				return map[string]any{"ok": true, "result": map[string]any{"value": nil}}
			}
			return nil
		})
		s := newHandlerTestServer(t, mb)

		_, err := s.waitFor(waitIn{Text: []string{"Never"}, Timeout: 50.5})
		if err == nil || !strings.Contains(err.Error(), "within 50.5 ms") {
			t.Fatalf("got err=%v, want timeout error with 50.5 ms", err)
		}
	})
}

func TestEmulate(t *testing.T) {
	t.Run("all valid emulation options are refused before dispatch", func(t *testing.T) {
		// Device/network overrides are not session-scoped; the first
		// CDP override is outside the scoped allowlist.
		mb := newHandlerBridge(t, nil)
		s := newHandlerTestServer(t, mb)

		_, err := s.emulate(emulateIn{
			NetworkConditions:    strPtrVal("Slow 3G"),
			CPUThrottlingRate:    float64Ptr(4),
			Geolocation:          strPtrVal("37.7749, -122.4194"),
			UserAgent:            strPtrVal("CustomUA/1.0"),
			ExtraHTTPHeaders:     map[string]string{"X-Test": "1"},
			ColorScheme:          strPtrVal("dark"),
			ForcedColors:         strPtrVal("active"),
			PrefersContrast:      strPtrVal("more"),
			PrefersReducedMotion: strPtrVal("reduce"),
			Viewport:             strPtrVal("390x844"),
		})
		refusedByScoped(t, err)
		for _, c := range mb.recordedCalls() {
			if c.Cmd["type"] == "cdp" {
				t.Fatalf("emulation CDP dispatched: %v", c.Cmd)
			}
		}
	})

	t.Run("empty emulate reports nothing", func(t *testing.T) {
		mb := newHandlerBridge(t, nil)
		s := newHandlerTestServer(t, mb)

		out, err := s.emulate(emulateIn{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "emulated on page 1: nothing" {
			t.Fatalf("got %q", out)
		}
	})

	t.Run("invalid networkConditions and viewport", func(t *testing.T) {
		mb := newHandlerBridge(t, nil)
		s := newHandlerTestServer(t, mb)

		if _, err := s.emulate(emulateIn{NetworkConditions: strPtrVal("Dialup")}); err == nil {
			t.Fatalf("expected error for unknown networkConditions")
		}
		if _, err := s.emulate(emulateIn{Viewport: strPtrVal("bad")}); err == nil {
			t.Fatalf("expected error for malformed viewport")
		}
		if _, err := s.emulate(emulateIn{Geolocation: strPtrVal("37.7749")}); err == nil {
			t.Fatalf("expected error for geolocation without comma")
		}
	})
}

func TestEmulateRejectsNonFiniteGeolocation(t *testing.T) {
	cases := []string{"NaN,0", "0,NaN", "Inf,0", "-Inf,0", "0,+Inf", "0,-Inf"}
	for _, geo := range cases {
		t.Run(geo, func(t *testing.T) {
			mb := newHandlerBridge(t, nil)
			s := newHandlerTestServer(t, mb)
			_, err := s.emulate(emulateIn{Geolocation: strPtrVal(geo)})
			// The NaN/Inf validation itself must reject it; the scoped
			// CDP refusal alone would also error, but would let a
			// deleted validation pass.
			if err == nil || !strings.Contains(err.Error(), "geolocation must be") {
				t.Fatalf("emulate(%q) err = %v, want geolocation validation error", geo, err)
			}
			for _, c := range mb.recordedCalls() {
				if c.Cmd["type"] == "cdp" && c.Cmd["method"] == "Emulation.setGeolocationOverride" {
					t.Fatalf("emulate(%q) unexpectedly dispatched CDP geolocation override", geo)
				}
			}
		})
	}
}

func TestBridgeMarshalErrorSendsNoRequest(t *testing.T) {
	mb := newHandlerBridge(t, nil)
	s := newHandlerTestServer(t, mb)
	tab := int64(101)
	s.attachedTab = &tab

	// An allowed CDP method on the attached tab passes scopedCommand, so
	// JSON marshaling the NaN param is the step that must fail.
	_, err := s.bridge(map[string]any{
		"type":   "cdp",
		"method": "Page.reload",
		"params": map[string]any{"x": math.NaN()},
	}, 5)
	if err == nil || !strings.Contains(err.Error(), "NaN") {
		t.Fatalf("bridge with NaN payload err = %v, want marshal error naming NaN", err)
	}
	if got := len(mb.recordedCalls()); got != 0 {
		t.Fatalf("recorded %d scoped calls on marshal error, want 0", got)
	}
}

func TestCSSStylesRefusedByScopedProtocol(t *testing.T) {
	// Stylesheet inspection rides DOM/CSS CDP outside the scoped
	// allowlist; ensureDOM refuses before any dispatch.
	mb := newHandlerBridge(t, nil)
	s := newHandlerTestServer(t, mb)
	s.uids["1_1"] = 42

	t.Run("unknown uid", func(t *testing.T) {
		if _, err := s.cssStyles(cssIn{UID: "missing"}); err == nil {
			t.Fatalf("expected error for unknown uid")
		}
	})

	t.Run("known uid is refused by the scoped protocol", func(t *testing.T) {
		_, err := s.cssStyles(cssIn{UID: "1_1"})
		refusedByScoped(t, err)
		for _, c := range mb.recordedCalls() {
			if c.Cmd["type"] == "cdp" {
				t.Fatalf("CSS/DOM CDP dispatched: %v", c.Cmd)
			}
		}
	})
}

func TestRegisteredTools2MCPHandlers(t *testing.T) {
	mb := newHandlerBridge(t, func(cmd map[string]any, _ float64) map[string]any {
		switch cmd["type"] {
		case "status":
			return map[string]any{"ok": true, "result": map[string]any{"attached": true}}
		case "ensure_window":
			return map[string]any{"ok": true, "result": map[string]any{"windowId": 10}}
		case "claim":
			return map[string]any{"ok": true, "result": map[string]any{"tabId": 101, "windowId": 10}}
		case "release":
			return map[string]any{"ok": true, "result": map[string]any{"closed": []any{101}, "windowRemoved": true}}
		case "cdp":
			return map[string]any{"ok": true, "result": map[string]any{"frameId": "F1"}}
		}
		return nil
	})
	s := newHandlerTestServer(t, mb)
	s.uids["1_1"] = 77
	cs := newTestClientSession(t, s)
	ctx := context.Background()

	t.Run("handle_dialog", func(t *testing.T) {
		// Dialogs are not session-scoped, so the tool refuses outright.
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "handle_dialog",
			Arguments: map[string]any{"action": "dismiss", "promptText": "hello"},
		})
		if err != nil || !res.IsError {
			t.Fatalf("handle_dialog should refuse: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}
	})

	t.Run("resize_page", func(t *testing.T) {
		// Scoped viewport restoration is not supported.
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "resize_page",
			Arguments: map[string]any{},
		})
		if err != nil || !res.IsError {
			t.Fatalf("resize_page should refuse: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}
	})

	t.Run("upload_file", func(t *testing.T) {
		// The scoped protocol grants no local file access, so every
		// upload_file call refuses before uid or path handling.
		for _, args := range []map[string]any{
			{"uid": "1_1", "filePath": ""},
			{"uid": "1_1", "filePath": filepath.Join(t.TempDir(), "missing.txt")},
		} {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "upload_file", Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			if !res.IsError {
				t.Fatalf("expected scoped refusal for args %v", args)
			}
			if got := toolText(t, res); !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
				t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
			}
		}

		// Even an existing file is refused.
		tmpFile := filepath.Join(t.TempDir(), "sample.txt")
		if err := os.WriteFile(tmpFile, []byte("hi"), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "upload_file",
			Arguments: map[string]any{"uid": "1_1", "filePath": tmpFile},
		})
		if err != nil || !res.IsError {
			t.Fatalf("upload_file should refuse: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}
	})

	t.Run("dia_status", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "dia_status"})
		if err != nil || res.IsError {
			t.Fatalf("dia_status failed: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, `"attached_tab"`) || !strings.Contains(got, `"bridge"`) {
			t.Fatalf("unexpected dia_status output: %q", got)
		}
	})

	t.Run("dia_cdp", func(t *testing.T) {
		// Methods outside the scoped allowlist refuse before dispatch.
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_cdp",
			Arguments: map[string]any{"method": "Page.getFrameTree"},
		})
		if err != nil || !res.IsError {
			t.Fatalf("dia_cdp should refuse Page.getFrameTree: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}

		// An allowed method reaches the bridge.
		res, err = cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_cdp",
			Arguments: map[string]any{"method": "Page.reload"},
		})
		if err != nil || res.IsError {
			t.Fatalf("dia_cdp Page.reload failed: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, `"frameId"`) {
			t.Fatalf("unexpected dia_cdp output: %q", got)
		}
	})

	t.Run("dia_dom_claim_release_detach_close_session", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_dom",
			Arguments: map[string]any{"action": "read", "tab_id": 101},
		})
		if err != nil || !res.IsError {
			t.Fatalf("dia_dom should refuse under scoped protocol: res=%+v err=%v", res, err)
		}

		res, err = cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_claim",
			Arguments: map[string]any{"url": "https://example.com"},
		})
		if err != nil || res.IsError {
			t.Fatalf("dia_claim failed: res=%+v err=%v", res, err)
		}

		// Detach first: a completed release clears the selection, so
		// detaching afterwards would report "no tab attached".
		res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "dia_detach"})
		if err != nil || res.IsError {
			t.Fatalf("dia_detach failed: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); got != "detached" {
			t.Fatalf("dia_detach = %q, want detached", got)
		}

		res, err = cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "dia_release",
			Arguments: map[string]any{},
		})
		if err != nil || res.IsError {
			t.Fatalf("dia_release failed: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, `"windowRemoved":true`) {
			t.Fatalf("dia_release = %q, want windowRemoved receipt", got)
		}

		res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "dia_close_session"})
		if err != nil || res.IsError {
			t.Fatalf("dia_close_session failed: res=%+v err=%v", res, err)
		}
		if got := toolText(t, res); !strings.Contains(got, `"closed"`) {
			t.Fatalf("dia_close_session = %q, want cleanup receipt", got)
		}
	})

	t.Run("unsupported tools and helper", func(t *testing.T) {
		direct := unsupported("lighthouse_audit", "Needs own browser.", "npx lighthouse")
		if direct == nil || !strings.Contains(direct.Error(), "lighthouse_audit is not available when driving Dia.") {
			t.Fatalf("unexpected unsupported() error: %v", direct)
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "lighthouse_audit"})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("expected lighthouse_audit to return tool error")
		}
		if got := toolText(t, res); !strings.Contains(got, "lighthouse_audit is not available when driving Dia.") {
			t.Fatalf("unexpected unsupported tool output: %q", got)
		}
	})
}
