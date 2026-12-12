package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// recordedRequest captures a single POST /request received by mockBridge.
type recordedRequest struct {
	Cmd     map[string]any
	Timeout float64
	Token   string
}

// mockBridge is a programmable httptest.Server emulating the local bridge for
// offline tests of internal/mcpserver.
type mockBridge struct {
	*httptest.Server

	mu            sync.Mutex
	healthStatus  int
	healthBody    map[string]any
	healthHandler func(w http.ResponseWriter, r *http.Request)

	requestHandler func(w http.ResponseWriter, r *http.Request, rec recordedRequest)
	cmdHandlers    map[string]func(cmd map[string]any) map[string]any
	cdpHandlers    map[string]func(params map[string]any) map[string]any

	tabs     []map[string]any
	elements []map[string]any
	reqs     []recordedRequest
}

func newMockBridge(t *testing.T) *mockBridge {
	t.Helper()
	mb := &mockBridge{
		healthStatus: http.StatusOK,
		healthBody: map[string]any{
			"pollers":               1,
			"last_poll_seconds_ago": 1.0,
		},
		cmdHandlers: map[string]func(cmd map[string]any) map[string]any{},
		cdpHandlers: map[string]func(params map[string]any) map[string]any{},
		tabs: []map[string]any{
			{"tabId": 101, "title": "Example", "url": "https://example.com"},
		},
		elements: []map[string]any{
			{"ref": "e22", "role": "link", "name": "Learn more"},
			{"ref": "e5", "role": "button", "name": "Continue"},
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", mb.handleHealth)
	mux.HandleFunc("/request", mb.handleRequest)

	mb.Server = httptest.NewServer(mux)
	t.Cleanup(mb.Close)
	return mb
}

func (mb *mockBridge) handleHealth(w http.ResponseWriter, r *http.Request) {
	mb.mu.Lock()
	custom := mb.healthHandler
	status := mb.healthStatus
	body := cloneMap(mb.healthBody)
	mb.mu.Unlock()

	if custom != nil {
		custom(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (mb *mockBridge) handleRequest(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Cmd     map[string]any `json:"cmd"`
		Timeout float64        `json:"timeout"`
	}
	_ = json.NewDecoder(r.Body).Decode(&payload)

	rec := recordedRequest{
		Cmd:     payload.Cmd,
		Timeout: payload.Timeout,
		Token:   r.Header.Get("x-bridge-token"),
	}

	mb.mu.Lock()
	mb.reqs = append(mb.reqs, rec)
	reqOverride := mb.requestHandler
	cmdType := strAny(payload.Cmd["type"])
	cmdFn := mb.cmdHandlers[cmdType]
	var cdpFn func(params map[string]any) map[string]any
	if cmdType == "cdp" {
		cdpFn = mb.cdpHandlers[strAny(payload.Cmd["method"])]
	}
	tabs := make([]any, len(mb.tabs))
	for i, tab := range mb.tabs {
		tabs[i] = cloneMap(tab)
	}
	elems := make([]any, len(mb.elements))
	for i, el := range mb.elements {
		elems[i] = cloneMap(el)
	}
	mb.mu.Unlock()

	if reqOverride != nil {
		reqOverride(w, r, rec)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	if cmdType == "cdp" && cdpFn != nil {
		params, _ := payload.Cmd["params"].(map[string]any)
		resp := cdpFn(params)
		if resp == nil {
			resp = map[string]any{"ok": true, "result": map[string]any{}}
		}
		_ = json.NewEncoder(w).Encode(resp)
		return
	}
	if cmdFn != nil {
		resp := cmdFn(payload.Cmd)
		if resp == nil {
			resp = map[string]any{"ok": true, "result": nil}
		}
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	switch cmdType {
	case "list_tabs":
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": tabs})
	case "snapshot":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"count":    len(elems),
				"elements": elems,
			},
		})
	case "cdp":
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{}})
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": nil})
	}
}

func (mb *mockBridge) setHealth(status int, body map[string]any) {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.healthStatus = status
	mb.healthBody = body
}

func (mb *mockBridge) setTabs(tabs ...map[string]any) {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.tabs = tabs
}

func (mb *mockBridge) setElements(elems ...map[string]any) {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.elements = elems
}

func (mb *mockBridge) onCmd(cmdType string, fn func(cmd map[string]any) map[string]any) {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.cmdHandlers[cmdType] = fn
}

func (mb *mockBridge) onCDP(method string, fn func(params map[string]any) map[string]any) {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.cdpHandlers[method] = fn
}

func (mb *mockBridge) onRequest(fn func(w http.ResponseWriter, r *http.Request, rec recordedRequest)) {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.requestHandler = fn
}

func (mb *mockBridge) requests() []recordedRequest {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	out := make([]recordedRequest, len(mb.reqs))
	copy(out, mb.reqs)
	return out
}

func (mb *mockBridge) cmdsOfType(cmdType string) []map[string]any {
	reqs := mb.requests()
	var out []map[string]any
	for _, r := range reqs {
		if strAny(r.Cmd["type"]) == cmdType {
			out = append(out, r.Cmd)
		}
	}
	return out
}

func (mb *mockBridge) cdpCalls(method string) []map[string]any {
	reqs := mb.requests()
	var out []map[string]any
	for _, r := range reqs {
		if strAny(r.Cmd["type"]) == "cdp" && strAny(r.Cmd["method"]) == method {
			params, _ := r.Cmd["params"].(map[string]any)
			out = append(out, params)
		}
	}
	return out
}

func (mb *mockBridge) resetRequests() {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	mb.reqs = nil
}

func cdpOK(payload map[string]any) map[string]any {
	return map[string]any{
		"ok":     true,
		"result": map[string]any{"result": payload},
	}
}

func newTestServer(t *testing.T, mb *mockBridge) *Server {
	t.Helper()
	s := New()
	s.bridgeURL = mb.URL
	s.fileRoot = t.TempDir()
	s.spawnBridge = func() {}
	return s
}

func newTestMCPClient(t *testing.T, s *Server) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: serverVersion},
		&mcp.ServerOptions{Instructions: instructions})
	s.register(srv)

	ctx := context.Background()
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, t1, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callToolText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) transport error: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("CallTool(%s) returned tool error: %+v", name, res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatalf("CallTool(%s) returned empty content", name)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("CallTool(%s) content is %T, want *mcp.TextContent", name, res.Content[0])
	}
	return tc.Text
}

func callToolError(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("CallTool(%s) succeeded unexpectedly: %+v", name, res.Content)
	}
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return ""
}
