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

// fakeBridge answers /health and the list_tabs command the way the real
// bridge does, so tool tests need no Dia.
func fakeBridge(t *testing.T) *httptest.Server {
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
