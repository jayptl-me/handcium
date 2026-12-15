package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
	if !strings.Contains(string(gotSnap), `uid=1_1 button "Upload"`) {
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

	// 5. upload_file MCP tool is refused under the scoped browser protocol.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "upload_file",
		Arguments: map[string]any{"pageId": 1, "uid": "1_1", "filePath": "upload.txt"},
	})
	if err != nil || !res.IsError {
		t.Fatalf("upload_file tool should refuse under scoped protocol: res=%+v err=%v", res, err)
	}
}

func TestDomActionRefusedByScopedProtocol(t *testing.T) {
	s := New()
	if _, err := s.call(map[string]any{"type": "dom_click", "tabId": 42}, 1); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("dom_click err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}
