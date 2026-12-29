package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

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
		// The release a chat sends as it exits waits for nobody; every other command says how long.
		fields, wake := 3, any(float64(wakeSeconds))
		if op["type"] == "release" && payload["timeout"] == lease.ExitTimeoutSeconds {
			fields, wake = 2, nil
		}
		if len(payload) != fields || payload["timeout"] == nil || payload["wake"] != wake || len(cmd) != 2 || cmd["type"] != lease.ScopedProtocol ||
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
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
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
	for _, want := range []string{"list_pages", "take_snapshot", "claim", "close_session", "evaluate_script", "lighthouse_audit"} {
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
	if !strings.Contains(stc.Text, `1_1 link "Learn more"`) ||
		!strings.Contains(stc.Text, `1_2 button "Continue"`) {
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
			Name:      "cdp",
			Arguments: map[string]any{"method": method},
		})
		if err != nil {
			t.Fatalf("cdp(%q) transport error: %v", method, err)
		}
		if !res.IsError {
			t.Fatalf("cdp(%q) succeeded, want refusal error", method)
		}
		tc, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("cdp(%q) content = %T, want TextContent", method, res.Content[0])
		}
		if !strings.Contains(tc.Text, "not allowed") || !strings.Contains(tc.Text, method) {
			t.Fatalf("cdp(%q) error = %q, want refusal naming method", method, tc.Text)
		}
	}
	mu.Lock()
	gotBlocked := len(cmds)
	mu.Unlock()
	if gotBlocked != 0 {
		t.Fatalf("blocked cdp calls reached bridge: %+v", cmds)
	}

	// Allowlisted method succeeds and forwards to the bridge.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "cdp",
		Arguments: map[string]any{"method": "Page.reload", "params": map[string]any{"ignoreCache": true}},
	})
	if err != nil {
		t.Fatalf("cdp(Page.reload) transport error: %v", err)
	}
	if res.IsError {
		t.Fatalf("cdp(Page.reload) returned error: %+v", res.Content)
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

func TestToolSchemasAndDataToolErrors(t *testing.T) {
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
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
		"cdp":                   {"method", "params"},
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
	statusRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "status"})
	if err != nil {
		t.Fatalf("status call failed: %v", err)
	}
	if statusRes.IsError {
		t.Fatalf("status returned error: %+v", statusRes.Content)
	}
	if statusRes.StructuredContent == nil {
		t.Fatalf("status returned nil StructuredContent")
	}

	// Refused tool returns IsError without structured payload.
	domErrRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dom",
		Arguments: map[string]any{"action": "read", "tab_id": 101},
	})
	if err != nil {
		t.Fatalf("dom call failed: %v", err)
	}
	if !domErrRes.IsError {
		t.Fatalf("dom should return IsError under scoped protocol")
	}
	if domErrRes.StructuredContent != nil {
		t.Fatalf("dom error returned non-nil StructuredContent: %#v", domErrRes.StructuredContent)
	}

	// addDataTool error (both refused method and bridge error) must return IsError without structured payload.
	for _, method := range []string{"Runtime.fail", "Page.reload"} {
		cdpErrRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "cdp",
			Arguments: map[string]any{"method": method},
		})
		if err != nil {
			t.Fatalf("cdp(%s) call failed: %v", method, err)
		}
		if !cdpErrRes.IsError {
			t.Fatalf("cdp(%s) should return IsError", method)
		}
		if cdpErrRes.StructuredContent != nil {
			t.Fatalf("cdp(%s) error returned non-nil StructuredContent: %#v", method, cdpErrRes.StructuredContent)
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

	out := callToolText(t, cs, "detach", nil)
	if out != "detached" {
		t.Fatalf("detach = %q, want %q", out, "detached")
	}
	if detachCalls != 1 {
		t.Fatalf("detachCalls = %d, want 1", detachCalls)
	}
	if s.attachedTab != nil || s.current != nil || len(s.uids) != 0 {
		t.Fatalf("state not cleared after detach: attachedTab=%v current=%v uids=%v", s.attachedTab, s.current, s.uids)
	}

	// Re-attach and verify bridge failure propagates as IsError while retaining selection.
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	failDetach = true
	errRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "detach"})
	if err != nil {
		t.Fatalf("detach error call failed: %v", err)
	}
	if !errRes.IsError {
		t.Fatalf("expected detach to return IsError on bridge failure")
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

var fakePNGBytes = append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("fake-png-bytes")...)

func newConfinedFileTestClient(t *testing.T, fileRoot string) (*Server, *mcp.ClientSession) {
	t.Helper()
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{
				map[string]any{
					"tabId": 101, "windowId": 17, "ours": true, "ownerVerified": true,
					"title": "Example", "url": "https://example.com",
				},
			})
		case "attach", "activate_tab":
			scopedSuccess(w, map[string]any{"tabId": 101, "ownerVerified": true})
		case "snapshot":
			scopedSuccess(w, map[string]any{
				"tabId": 101, "ownerVerified": true, "snapshotId": "012345abcdef", "count": 1,
				"elements": []any{
					map[string]any{"ref": "e22", "role": "button", "name": "Upload"},
				},
			})
		case "eval":
			scopedSuccess(w, map[string]any{
				"tabId": 101, "ownerVerified": true,
				"value": map[string]any{"title": "Example"},
			})
		case "screenshot":
			scopedSuccess(w, map[string]any{
				"tabId": 101, "ownerVerified": true,
				"base64": base64.StdEncoding.EncodeToString(fakePNGBytes),
				"format": "png",
			})
		default:
			t.Errorf("unexpected command: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	s.fileRoot = fileRoot
	return s, connectTestClient(t, s)
}

func TestFileRootConfig(t *testing.T) {
	t.Run("default when unset", func(t *testing.T) {
		t.Setenv("DIA_FILE_ROOT", "")
		s := New()
		want := filepath.Join(os.TempDir(), "handcium-mcp")
		if s.fileRoot != want {
			t.Fatalf("fileRoot = %q, want %q", s.fileRoot, want)
		}
	})

	t.Run("reads DIA_FILE_ROOT and creates dir on demand with 0700", func(t *testing.T) {
		customRoot := filepath.Join(t.TempDir(), "custom-root")
		t.Setenv("DIA_FILE_ROOT", customRoot)
		s := New()
		if s.fileRoot != customRoot {
			t.Fatalf("fileRoot = %q, want %q", s.fileRoot, customRoot)
		}
		_, canon, err := s.ensureFileRoot()
		if err != nil {
			t.Fatalf("ensureFileRoot() error = %v", err)
		}
		info, err := os.Stat(canon)
		if err != nil {
			t.Fatalf("stat created root: %v", err)
		}
		if !info.IsDir() {
			t.Fatalf("expected directory at %q", canon)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Fatalf("root permissions = %o, want 0700", info.Mode().Perm())
		}
	})

	t.Run("fails when DIA_FILE_ROOT is not a directory", func(t *testing.T) {
		nonDir := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(nonDir, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DIA_FILE_ROOT", nonDir)
		s := New()
		if _, _, err := s.ensureFileRoot(); err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Fatalf("ensureFileRoot() error = %v, want non-directory error", err)
		}
	})
}

func TestConfinedFileWrites(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "existing.txt")
	if err := os.WriteFile(outsideFile, []byte("do-not-touch"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, cs := newConfinedFileTestClient(t, root)
	ctx := context.Background()

	// 1. Valid take_snapshot write via relative path (creates root on demand).
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "take_snapshot",
		Arguments: map[string]any{"pageId": 1, "filePath": "snap.txt"},
	})
	if err != nil || res.IsError {
		t.Fatalf("take_snapshot valid write failed: err=%v, res=%+v", err, res)
	}
	snapPath := filepath.Join(root, "snap.txt")
	gotSnap, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("read written snapshot: %v", err)
	}
	if !strings.Contains(string(gotSnap), `1_1 button "Upload"`) {
		t.Fatalf("written snapshot = %q", string(gotSnap))
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(snapPath)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("snapshot file mode = %o, want 0600", info.Mode().Perm())
		}
	}

	// 2. Valid evaluate_script write via nested relative path.
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "evaluate_script",
		Arguments: map[string]any{
			"pageId":   1,
			"function": "() => ({title: document.title})",
			"filePath": "nested/eval.json",
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("evaluate_script valid write failed: err=%v, res=%+v", err, res)
	}
	evalPath := filepath.Join(root, "nested", "eval.json")
	gotEval, err := os.ReadFile(evalPath)
	if err != nil {
		t.Fatalf("read written eval: %v", err)
	}
	if !strings.Contains(string(gotEval), `"title": "Example"`) {
		t.Fatalf("written eval = %q", string(gotEval))
	}

	// 3. Valid take_screenshot write via absolute path inside fileRoot.
	shotPath := filepath.Join(root, "shot.png")
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "take_screenshot",
		Arguments: map[string]any{
			"pageId":   1,
			"filePath": shotPath,
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("take_screenshot valid write failed: err=%v, res=%+v", err, res)
	}
	gotShot, err := os.ReadFile(shotPath)
	if err != nil {
		t.Fatalf("read written screenshot: %v", err)
	}
	if string(gotShot) != string(fakePNGBytes) {
		t.Fatalf("written screenshot = %q, want %q", string(gotShot), string(fakePNGBytes))
	}

	// 4. Inline screenshot when filePath is omitted remains unchanged.
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "take_screenshot",
		Arguments: map[string]any{"pageId": 1},
	})
	if err != nil || res.IsError {
		t.Fatalf("inline take_screenshot failed: err=%v, res=%+v", err, res)
	}
	if _, ok := res.Content[0].(*mcp.ImageContent); !ok {
		t.Fatalf("inline take_screenshot content = %T, want *mcp.ImageContent", res.Content[0])
	}

	// Prepare symlinks inside root pointing outside root.
	symlinkFile := filepath.Join(root, "escape-link.txt")
	if err := os.Symlink(outsideFile, symlinkFile); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	danglingOutside := filepath.Join(root, "dangling-link.txt")
	if err := os.Symlink(filepath.Join(outside, "new-outside.txt"), danglingOutside); err != nil {
		t.Fatal(err)
	}
	symlinkDir := filepath.Join(root, "escape-dir")
	if err := os.Symlink(outside, symlinkDir); err != nil {
		t.Fatal(err)
	}

	rejectCases := []struct {
		name     string
		tool     string
		filePath string
	}{
		{"relative dotdot traversal", "take_snapshot", "../outside/pwn.txt"},
		{"nested dotdot traversal", "evaluate_script", "nested/../../outside/pwn.txt"},
		{"absolute dotdot traversal", "take_screenshot", filepath.Join(root, "..", "outside", "pwn.txt")},
		{"absolute path outside root", "take_snapshot", filepath.Join(outside, "abs-pwn.txt")},
		{"existing file overwrite", "take_snapshot", "snap.txt"},
		{"existing symlink to outside file", "take_snapshot", "escape-link.txt"},
		{"dangling symlink to outside file", "evaluate_script", "dangling-link.txt"},
		{"write through symlinked directory", "take_screenshot", "escape-dir/via-link.png"},
		{"root directory via dot", "take_snapshot", "."},
		{"root directory via abs path", "take_snapshot", root},
		{"existing subdirectory", "take_snapshot", "nested"},
		{"trailing slash directory", "take_snapshot", "nested/"},
	}

	for _, tc := range rejectCases {
		t.Run("reject "+tc.name, func(t *testing.T) {
			args := map[string]any{"pageId": 1, "filePath": tc.filePath}
			if tc.tool == "evaluate_script" {
				args["function"] = "() => 1"
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{
				Name:      tc.tool,
				Arguments: args,
			})
			if err == nil && (res == nil || !res.IsError) {
				t.Fatalf("%s(%q) unexpectedly succeeded: %+v", tc.tool, tc.filePath, res)
			}
		})
	}

	// Verify existing outside file and original snapshot were untouched.
	if b, err := os.ReadFile(outsideFile); err != nil || string(b) != "do-not-touch" {
		t.Fatalf("outsideFile was modified: err=%v, content=%q", err, string(b))
	}
	if _, err := os.Stat(filepath.Join(outside, "new-outside.txt")); !os.IsNotExist(err) {
		t.Fatalf("dangling symlink target was created outside root")
	}
	if _, err := os.Stat(filepath.Join(outside, "via-link.png")); !os.IsNotExist(err) {
		t.Fatalf("file was created through symlinked directory outside root")
	}
}

func TestConfinedUploadFile(t *testing.T) {
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(root, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}

	insideFile := filepath.Join(root, "upload.txt")
	if err := os.WriteFile(insideFile, []byte("upload-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonInsideFile, err := filepath.EvalSymlinks(insideFile)
	if err != nil {
		t.Fatal(err)
	}

	s, cs := newConfinedFileTestClient(t, root)
	ctx := context.Background()

	// 1. Valid upload resolution via relative path.
	got, err := s.resolveUploadFile("upload.txt")
	if err != nil {
		t.Fatalf("resolveUploadFile relative path failed: %v", err)
	}
	if got != canonInsideFile {
		t.Fatalf("resolveUploadFile = %q, want %q", got, canonInsideFile)
	}

	// 2. Valid upload resolution via absolute path inside fileRoot.
	got, err = s.resolveUploadFile(insideFile)
	if err != nil {
		t.Fatalf("resolveUploadFile absolute path inside root failed: %v", err)
	}
	if got != canonInsideFile {
		t.Fatalf("resolveUploadFile = %q, want %q", got, canonInsideFile)
	}

	// Prepare symlinks for upload tests.
	escapeLink := filepath.Join(root, "escape.txt")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	internalLink := filepath.Join(root, "internal-link.txt")
	if err := os.Symlink(insideFile, internalLink); err != nil {
		t.Fatal(err)
	}

	// 3. Symlink staying inside fileRoot resolves to canonical path.
	got, err = s.resolveUploadFile("internal-link.txt")
	if err != nil {
		t.Fatalf("resolveUploadFile internal symlink failed: %v", err)
	}
	if got != canonInsideFile {
		t.Fatalf("resolveUploadFile = %q, want %q", got, canonInsideFile)
	}

	// 4. Rejections.
	rejectCases := []struct {
		name     string
		filePath string
	}{
		{"empty path", ""},
		{"missing file", "does-not-exist.txt"},
		{"dotdot traversal", "../outside/secret.txt"},
		{"absolute path outside root", outsideFile},
		{"symlink pointing outside root", "escape.txt"},
		{"subdirectory", "subdir"},
		{"root directory", root},
	}

	for _, tc := range rejectCases {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if resolved, err := s.resolveUploadFile(tc.filePath); err == nil {
				t.Fatalf("resolveUploadFile(%q) unexpectedly succeeded: %q", tc.filePath, resolved)
			}
		})
	}

	// 5. A good file still needs an element from a fresh snapshot.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "upload_file",
		Arguments: map[string]any{"pageId": 1, "uid": "1_1", "filePath": "upload.txt"},
	})
	if err != nil || !res.IsError {
		t.Fatalf("upload_file accepted an unknown element: res=%+v err=%v", res, err)
	}
}

func withMCPExecAndCwd(t *testing.T, exe, cwd string) {
	t.Helper()
	oldExe, oldCwd := osExecutable, osGetwd
	osExecutable = func() (string, error) { return exe, nil }
	osGetwd = func() (string, error) { return cwd, nil }
	t.Cleanup(func() {
		osExecutable = oldExe
		osGetwd = oldCwd
	})
}

func TestBridgeTokenPriorityAndModuleCheck(t *testing.T) {
	t.Setenv("DIA_BRIDGE_TOKEN", "")
	t.Setenv("DIA_BRIDGE_TOKEN_FILE", "")

	t.Run("env overrides win", func(t *testing.T) {
		tokFile := filepath.Join(t.TempDir(), "custom-token")
		if err := os.WriteFile(tokFile, []byte("from-file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DIA_BRIDGE_TOKEN_FILE", tokFile)
		if got := bridgeToken(); got != "from-file" {
			t.Fatalf("bridgeToken() = %q, want from-file", got)
		}
		t.Setenv("DIA_BRIDGE_TOKEN", "from-env")
		if got := bridgeToken(); got != "from-env" {
			t.Fatalf("bridgeToken() = %q, want from-env", got)
		}
	})

	t.Run("executable-relative token wins over cwd token", func(t *testing.T) {
		exeRoot := t.TempDir()
		if err := os.WriteFile(filepath.Join(exeRoot, ".bridge-token"), []byte("exe-tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(exeRoot, "bin", "handcium")
		if err := os.MkdirAll(filepath.Dir(exePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		cwdRoot := t.TempDir()
		if err := os.WriteFile(filepath.Join(cwdRoot, "go.mod"), []byte("module github.com/jayptl-me/handcium\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwdRoot, ".bridge-token"), []byte("cwd-tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		withMCPExecAndCwd(t, exePath, cwdRoot)
		if got := bridgeToken(); got != "exe-tok" {
			t.Fatalf("bridgeToken() = %q, want exe-tok", got)
		}
	})

	t.Run("planted token in untrusted cwd or go repo is ignored", func(t *testing.T) {
		exeDir := t.TempDir()
		exePath := filepath.Join(exeDir, "handcium")
		if err := os.WriteFile(exePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		untrusted := t.TempDir()
		if err := os.WriteFile(filepath.Join(untrusted, "go.mod"), []byte("module example.com/other\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(untrusted, ".bridge-token"), []byte("evil-tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		withMCPExecAndCwd(t, exePath, untrusted)
		if got := bridgeToken(); got != "" {
			t.Fatalf("bridgeToken() = %q, want empty string for untrusted cwd", got)
		}
	})

	t.Run("verified handcium checkout cwd fallback works", func(t *testing.T) {
		goRunDir := t.TempDir()
		exePath := filepath.Join(goRunDir, "handcium")
		if err := os.WriteFile(exePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		checkout := t.TempDir()
		if err := os.WriteFile(filepath.Join(checkout, "go.mod"), []byte("module github.com/jayptl-me/handcium\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout, ".bridge-token"), []byte("verified-cwd-tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		withMCPExecAndCwd(t, exePath, checkout)
		if got := bridgeToken(); got != "verified-cwd-tok" {
			t.Fatalf("bridgeToken() = %q, want verified-cwd-tok", got)
		}
	})

	t.Run("symlinked executable resolves to target checkout token", func(t *testing.T) {
		checkout := t.TempDir()
		if err := os.WriteFile(filepath.Join(checkout, ".bridge-token"), []byte("symlink-tok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		realExe := filepath.Join(checkout, "handcium")
		if err := os.WriteFile(realExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		linkDir := t.TempDir()
		linkExe := filepath.Join(linkDir, "handcium")
		if err := os.Symlink(realExe, linkExe); err != nil {
			t.Fatal(err)
		}

		untrusted := t.TempDir()
		if err := os.WriteFile(filepath.Join(untrusted, ".bridge-token"), []byte("planted\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		withMCPExecAndCwd(t, linkExe, untrusted)
		if got := bridgeToken(); got != "symlink-tok" {
			t.Fatalf("bridgeToken() = %q, want symlink-tok", got)
		}
	})
}

// recordedRequest captures a single scoped POST received by mockBridge.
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
	mux.HandleFunc(lease.ScopedPath, mb.handleRequest)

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
	payload.Cmd = unwrapScopedCmd(payload.Cmd)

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

	var resp map[string]any
	switch {
	case cmdType == "cdp" && cdpFn != nil:
		params, _ := payload.Cmd["params"].(map[string]any)
		resp = cdpFn(params)
		if resp == nil {
			resp = map[string]any{"ok": true, "result": map[string]any{}}
		}
	case cmdFn != nil:
		resp = cmdFn(payload.Cmd)
		if resp == nil {
			resp = map[string]any{"ok": true, "result": map[string]any{}}
		}
	default:
		switch cmdType {
		case "list_tabs":
			resp = map[string]any{"ok": true, "result": tabs}
		case "snapshot":
			resp = map[string]any{
				"ok": true,
				"result": map[string]any{
					"count":    len(elems),
					"elements": elems,
				},
			}
		case "cdp":
			resp = map[string]any{"ok": true, "result": map[string]any{}}
		default:
			resp = map[string]any{"ok": true, "result": map[string]any{}}
		}
	}
	scopedReply(w, payload.Cmd, resp)
}

// scopedReply wraps a legacy plain-protocol reply in the scoped receipt
// envelope the merged server requires, enriching the result with the
// confirmations its post-checks demand (set only when the handler left
// them unset, so handlers can still simulate unconfirmed replies).
func scopedReply(w http.ResponseWriter, cmd, resp map[string]any) {
	out := map[string]any{
		"id":             scopedReceiptID,
		"lease":          1,
		"scopedProtocol": lease.ScopedProtocol,
	}
	if ok, _ := resp["ok"].(bool); ok {
		out["ok"] = true
		out["result"] = enrichScopedResult(cmd, resp["result"])
	} else {
		out["ok"] = false
		if v, has := resp["error"]; has {
			out["error"] = v
		}
		if v, has := resp["result"]; has {
			out["result"] = v
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

const scopedReceiptID = "012345abcdef"

func unwrapScopedCmd(cmd map[string]any) map[string]any {
	if cmd["type"] == lease.ScopedProtocol {
		if inner, ok := cmd["command"].(map[string]any); ok {
			return inner
		}
	}
	return cmd
}

func enrichScopedResult(cmd map[string]any, result any) any {
	setIfMissing := func(m map[string]any, key string, v any) {
		if _, has := m[key]; !has {
			m[key] = v
		}
	}
	switch strAny(cmd["type"]) {
	case "list_tabs":
		switch tabs := result.(type) {
		case []any:
			for _, t := range tabs {
				if m, ok := t.(map[string]any); ok {
					setIfMissing(m, "ours", true)
					setIfMissing(m, "ownerVerified", true)
				}
			}
		case []map[string]any:
			for _, m := range tabs {
				setIfMissing(m, "ours", true)
				setIfMissing(m, "ownerVerified", true)
			}
		}
		return result
	}
	m, ok := result.(map[string]any)
	if !ok {
		if cmd["type"] == "claim" || cmd["type"] == "ensure_window" || cmd["type"] == "release" {
			m = map[string]any{}
		} else {
			return result
		}
	}
	switch strAny(cmd["type"]) {
	case "status":
		m["scopedProtocol"] = lease.ScopedProtocol
		m["scopedBrowserCommands"] = true
		setIfMissing(m, "build", "test")
	case "attach":
		setIfMissing(m, "tabId", cmd["tabId"])
		setIfMissing(m, "ownerVerified", true)
	case "activate_tab":
		setIfMissing(m, "tabId", cmd["tabId"])
	case "snapshot":
		setIfMissing(m, "tabId", cmd["tabId"])
		setIfMissing(m, "ownerVerified", true)
		setIfMissing(m, "snapshotId", scopedReceiptID)
	case "screenshot", "uid_click", "uid_hover", "uid_fill", "uid_drag", "uid_eval", "upload_file",
		"network", "body", "console", "dialog":
		setIfMissing(m, "tabId", cmd["tabId"])
		setIfMissing(m, "ownerVerified", true)
		if v, has := cmd["snapshotId"]; has {
			setIfMissing(m, "snapshotId", v)
		}
		if v, has := cmd["backendNodeId"]; has {
			setIfMissing(m, "backendNodeId", v)
		}
	case "close_tab":
		setIfMissing(m, "closed", cmd["tabId"])
	case "detach":
		setIfMissing(m, "detached", []any{cmd["tabId"]})
		setIfMissing(m, "failedToDetach", []any{})
	case "ensure_window":
		setIfMissing(m, "windowId", 10)
	case "claim":
		// Only enrich a claim the handler actually opened: inventing a
		// tabId here would mask the unconfirmed-claim refusal.
		if _, has := m["tabId"]; has {
			setIfMissing(m, "windowId", cmd["windowId"])
			setIfMissing(m, "ours", true)
			setIfMissing(m, "ownerVerified", true)
		}
	case "release":
		for _, f := range []string{"closed", "detached", "failedToClose", "failedToDetach", "unattributed"} {
			setIfMissing(m, f, []any{})
		}
		if _, has := cmd["windowId"]; has {
			setIfMissing(m, "windowRemoved", true)
		}
	}
	return m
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
	if os.Getenv("DIA_BRIDGE_TOKEN") == "" {
		t.Setenv("DIA_BRIDGE_TOKEN", "test-token")
	}
	if os.Getenv("DIA_WAKE") == "" {
		t.Setenv("DIA_WAKE", "0")
	}
	s := New()
	s.bridgeURL = mb.URL
	s.fileRoot = realTempDir(t)
	s.spawnBridge = func() {}
	s.startWait = 300 * time.Millisecond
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

// realTempDir is t.TempDir without links or short names. macOS and Windows hand
// out a second name for the same folder, and the code under test returns the real one.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
