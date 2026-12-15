package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestDomActionRefusedByScopedProtocol(t *testing.T) {
	s := New()
	if _, err := s.call(map[string]any{"type": "dom_click", "tabId": 42}, 1); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("dom_click err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}
