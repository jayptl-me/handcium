package hands

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testCtx(t *testing.T) (context.Context, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(dir, "state.json"))
	t.Setenv("HANDCIUM_ALLOW_PATH", filepath.Join(dir, "allow.json"))
	return WithContext(context.Background(), dir, "sess-test"), dir
}

func withMode(t *testing.T, mode string) {
	t.Helper()
	old := Mode
	Mode = mode
	t.Cleanup(func() { Mode = old })
}

func TestGateSafeMode(t *testing.T) {
	withMode(t, "safe")
	ctx, _ := testCtx(t)
	if why := Gate(ctx, "ls -la"); why != "" {
		t.Fatalf("ls must pass safe gate: %s", why)
	}
	if why := Gate(ctx, "rm file.txt"); !strings.Contains(why, "refused") {
		t.Fatalf("rm must be refused: %q", why)
	}
	if why := Gate(ctx, "cat a.txt > out.txt"); why == "" {
		t.Fatal("redirect must be refused in safe mode")
	}
	if why := Gate(ctx, "git push origin main"); !strings.Contains(why, "refused") {
		t.Fatalf("git push must be refused: %q", why)
	}
	if why := Gate(ctx, "awk '{print}' a.txt"); why == "" {
		t.Fatal("awk is not a read-only verb")
	}
}

func TestMacBuildBlockedEveryMode(t *testing.T) {
	ctx, _ := testCtx(t)
	for _, mode := range []string{"safe", "trusted", "dangerous"} {
		Mode = mode
		if why := MacBuildWhy("go test ./..."); why != "go test" {
			t.Fatalf("mode %s: MacBuildWhy = %q", mode, why)
		}
		res := RunCommand(ctx, "go test ./...", 5)
		if res["ok"] != false || res["compute"] != true {
			t.Fatalf("mode %s: run_command = %v", mode, res)
		}
	}
	Mode = "safe"
}

func TestResolveOutside(t *testing.T) {
	ctx, _ := testCtx(t)
	if _, err := Resolve(ctx, "../outside.txt"); err == nil {
		t.Fatal("outside path must be refused")
	} else if _, ok := err.(*OutsideFolder); !ok {
		t.Fatalf("err type %T, want *OutsideFolder", err)
	}
	if _, err := ResolveRead(ctx, "/etc/hosts"); err == nil {
		t.Fatal("unrelated absolute read must be refused")
	}
}

func TestReadWriteEdit(t *testing.T) {
	ctx, dir := testCtx(t)
	if _, err := WriteFile(ctx, "sub/a.txt", "one\ntwo\nthree\n"); err != nil {
		t.Fatal(err)
	}
	res := ReadFile(ctx, "sub/a.txt", 2, 1)
	if res["ok"] != true || res["shown"] != "2-2" || !strings.Contains(res["text"].(string), "2\t") {
		t.Fatalf("read = %v", res)
	}
	out, err := EditFile(ctx, "sub/a.txt", "two", "TWO")
	if err != nil || out["ok"] != true || out["occurrences"] != float64(1) && out["occurrences"] != 1 {
		t.Fatalf("edit = %v err %v", out, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "sub", "a.txt"))
	if !strings.Contains(string(data), "TWO") {
		t.Fatalf("file = %q", data)
	}
	missing := ReadFile(ctx, "nope.txt", 1, 10)
	if missing["ok"] != false {
		t.Fatalf("missing read = %v", missing)
	}
}

func TestStepForYouNeverRuns(t *testing.T) {
	ctx, dir := testCtx(t)
	marker := filepath.Join(dir, "should-not-exist.txt")
	res, err := StepForYou(ctx, "touch "+marker, "", "the file appears", "needs hands")
	if err != nil {
		t.Fatal(err)
	}
	if res["ok"] != true || res["ran"] != false {
		t.Fatalf("step = %v", res)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("step_for_you must never execute its command")
	}
	steps := WaitingSteps()
	if steps["count"] != 1 {
		t.Fatalf("waiting = %v", steps)
	}
	id, _ := res["id"].(string)
	done := StepDone(id, "saw it", false)
	if done["ok"] != true {
		t.Fatalf("step_done = %v", done)
	}
	if WaitingSteps()["count"] != 0 {
		t.Fatal("done step must leave the waiting list")
	}
}

func TestRunCommandJobSplit(t *testing.T) {
	withMode(t, "trusted")
	ctx, _ := testCtx(t)
	res := RunCommand(ctx, "sleep 2; echo hi-done", 1)
	jobID, _ := res["job"].(string)
	if res["ok"] != true || jobID == "" {
		t.Fatalf("want job shape, got %v", res)
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		out := JobOutput(jobID, 10)
		if out["running"] == false {
			if !strings.Contains(out["output"].(string), "hi-done") {
				t.Fatalf("job output = %v", out)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("job never finished")
}

func TestBoxGateAndUnknown(t *testing.T) {
	ctx, _ := testCtx(t)
	if why := BoxGate("rm -rf /tmp/x"); why == "" {
		t.Fatal("rm must be refused on a box")
	}
	if why := BoxGate("ls ~/work"); why != "" {
		t.Fatalf("ls must pass box gate: %s", why)
	}
	res := Box(ctx, "nowhere", "ls", "sh")
	if res["ok"] != false || res["boxes"] == nil {
		t.Fatalf("unknown box = %v", res)
	}
}

func TestAskT3(t *testing.T) {
	ctx, dir := testCtx(t)
	if res := func() map[string]any { r, _ := AskT3(ctx, "", ""); return r }(); res["ok"] != false {
		t.Fatalf("blank ask = %v", res)
	}
	res, err := AskT3(ctx, "sync to mini-arm", "run the import")
	if err != nil || res["ok"] != true {
		t.Fatalf("ask = %v err %v", res, err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "requests"))
	if len(entries) != 1 {
		t.Fatalf("requests dir = %v", entries)
	}
}

func TestTunnelGrantRefuses(t *testing.T) {
	ctx, _ := testCtx(t)
	res, err := CallTool(ctx, "write_file", map[string]any{"path": "x.txt", "content": "y"}, true)
	if err != nil || res["ok"] != false || res["needs_human"] != true {
		t.Fatalf("tunnel write without grant = %v err %v", res, err)
	}
	sibling := t.TempDir()
	res, err = CallTool(ctx, "add_related_folder", map[string]any{"path": sibling, "why": "read"}, true)
	if err != nil || res["ok"] != false || res["needs_human"] != true {
		t.Fatalf("tunnel add_related_folder without grant = %v err %v", res, err)
	}
	if got := RelatedFolders(ctx); len(got) != 0 {
		t.Fatalf("refused tunnel add_related_folder added folder: %v", got)
	}
	res, err = CallTool(ctx, "step_done", map[string]any{"step_id": "20261211-060000-abcdef", "result": "ok"}, true)
	if err != nil || res["ok"] != false || res["needs_human"] != true {
		t.Fatalf("tunnel step_done without grant = %v err %v", res, err)
	}
}

func TestAutoOKNeverApprovesAddRelatedFolder(t *testing.T) {
	ctx, dir := testCtx(t)
	buildDir := filepath.Join(dir, "Projects", "Games", "zombie-city")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"read", "edit", "execute", "other"} {
		if AutoOK(ctx, "add_related_folder", kind, map[string]any{"path": buildDir}) {
			t.Fatalf("AutoOK must never approve add_related_folder (kind=%s)", kind)
		}
	}
}

func TestStepDoneRejectsTraversalAndSymlinks(t *testing.T) {
	_, dir := testCtx(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "victim.json")
	orig := `{"status":"waiting","secret":"keep"}`
	if err := os.WriteFile(outsideFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stepsDir(), 0o755); err != nil {
		t.Fatal(err)
	}

	// Relative traversal to outsideFile (without .json suffix).
	rel, err := filepath.Rel(stepsDir(), strings.TrimSuffix(outsideFile, ".json"))
	if err != nil {
		t.Fatal(err)
	}
	// Symlink inside stepsDir with a valid stepID name pointing to outsideFile.
	validID := "20261211-061500-abcdef"
	linkPath := filepath.Join(stepsDir(), validID+".json")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}

	// Also put a json file directly in dir (parent of stepsDir) for simple "../" test.
	parentFile := filepath.Join(dir, "state-victim.json")
	if err := os.WriteFile(parentFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	badIDs := []string{
		"../state-victim",
		rel,
		strings.TrimSuffix(outsideFile, ".json"),
		"/etc/passwd",
		"20261211-061500-ABCDEF", // uppercase hex
		"20261211-061500-abcde",  // too short
		"20261211-061500-abcdefg",
		"not-a-step-id",
		validID, // symlink pointing outside stepsDir
	}
	for _, id := range badIDs {
		res := StepDone(id, "pwned", false)
		if res["ok"] != false {
			t.Fatalf("StepDone(%q) must fail, got %v", id, res)
		}
	}

	// Verify neither outside file nor parent file was modified.
	for _, p := range []string{outsideFile, parentFile} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != orig {
			t.Fatalf("%s was modified: %q", p, string(data))
		}
	}
}

func TestWorkingDirFailsClosedWithoutBinding(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	if err := os.WriteFile(statePath, []byte(`{"hands":{"cwd":"`+dir+`","sessionId":"legacy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HANDCIUM_STATE_PATH", statePath)
	SetWorkingDir("")
	SetSession("")

	if wd, err := WorkingDir(context.Background()); err == nil {
		t.Fatalf("WorkingDir(unbound) = %q, want error (must not read state.json)", wd)
	}
}

func TestRelatedFoldersRejectEmptySession(t *testing.T) {
	dir := t.TempDir()
	sibling := t.TempDir()
	relPath := filepath.Join(dir, "related.json")
	t.Setenv("HANDCIUM_RELATED_PATH", relPath)
	SetWorkingDir("")
	SetSession("")

	// Context has a directory but empty session ID.
	ctxNoSess := WithContext(context.Background(), dir, "")
	res := AddRelatedFolder(ctxNoSess, sibling, "spec")
	if res["ok"] != false {
		t.Fatalf("AddRelatedFolder with empty session = %v, want ok=false", res)
	}
	if _, err := os.Stat(relPath); !os.IsNotExist(err) {
		t.Fatalf("related.json must not be created on empty session")
	}

	res = DropRelatedFolder(ctxNoSess, sibling)
	if res["ok"] != false {
		t.Fatalf("DropRelatedFolder with empty session = %v, want ok=false", res)
	}
	if _, err := os.Stat(relPath); !os.IsNotExist(err) {
		t.Fatalf("related.json must remain absent after DropRelatedFolder with empty session")
	}

	// Bound session A can add sibling; session B cannot read inside sibling.
	ctxA := WithContext(context.Background(), dir, "sess-A")
	ctxB := WithContext(context.Background(), dir, "sess-B")
	if err := os.WriteFile(filepath.Join(sibling, "spec.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if addRes := AddRelatedFolder(ctxA, sibling, "spec"); addRes["ok"] != true {
		t.Fatalf("AddRelatedFolder(sess-A) = %v, want ok=true", addRes)
	}
	if _, err := ResolveRead(ctxA, filepath.Join(sibling, "spec.txt")); err != nil {
		t.Fatalf("ResolveRead(sess-A, sibling) err = %v, want nil", err)
	}
	if _, err := ResolveRead(ctxB, filepath.Join(sibling, "spec.txt")); err == nil {
		t.Fatal("ResolveRead(sess-B, sibling) must be refused")
	}
}

func TestAllowMainAndGrantsSessionAndDirScoped(t *testing.T) {
	repoA := t.TempDir()
	repoB := t.TempDir()
	allowPath := filepath.Join(t.TempDir(), "state", "allow.json")
	t.Setenv("HANDCIUM_ALLOW_PATH", allowPath)
	t.Setenv("HANDCIUM_SESSION_ID", "")
	t.Setenv("HANDCIUM_CWD", "")

	// Missing session/cwd fails with exit code 2.
	if code := AllowMain(context.Background(), []string{"--write"}); code != 2 {
		t.Fatalf("AllowMain(missing session/cwd) = %d, want 2", code)
	}

	// Seed an expired grant and a valid grant for another session.
	if err := os.MkdirAll(filepath.Dir(allowPath), 0o700); err != nil {
		t.Fatal(err)
	}
	seed := map[string]allowGrant{
		"expired-sess": {CWD: repoA, Expires: float64(time.Now().Add(-10 * time.Minute).Unix()), Allow: []string{"write"}},
		"other-sess":   {CWD: repoB, Expires: float64(time.Now().Add(10 * time.Minute).Unix()), Allow: []string{"run"}},
	}
	seedBytes, _ := json.Marshal(seed)
	if err := os.WriteFile(allowPath, seedBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Grant write to sess-A in repoA.
	if code := AllowMain(context.Background(), []string{"--session", "sess-A", "--cwd", repoA, "--minutes", "15", "--write"}); code != 0 {
		t.Fatalf("AllowMain(sess-A) = %d, want 0", code)
	}

	// Check file mode is 0o600 and expired entry was pruned while other-sess was preserved.
	st, err := os.Stat(allowPath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("allow.json perm = %o, want 0600", st.Mode().Perm())
	}
	table := readAllowTable(allowPath)
	if _, ok := table["expired-sess"]; ok {
		t.Fatal("expired-sess should have been pruned")
	}
	if _, ok := table["other-sess"]; !ok {
		t.Fatal("other-sess valid grant should have been preserved")
	}

	ctxAInA := WithContext(context.Background(), repoA, "sess-A")
	ctxBInA := WithContext(context.Background(), repoA, "sess-B")
	ctxAInB := WithContext(context.Background(), repoB, "sess-A")
	ctxEmptySess := WithContext(context.Background(), repoA, "")

	// Session A in repoA can write_file via tunnel.
	res, err := CallTool(ctxAInA, "write_file", map[string]any{"path": "ok.txt", "content": "from-A"}, true)
	if err != nil || res["ok"] != true {
		t.Fatalf("sess-A write_file in repoA = %v err %v, want ok=true", res, err)
	}

	// Session B in repoA is denied even for the same directory, and refusal message has exact command.
	res, err = CallTool(ctxBInA, "write_file", map[string]any{"path": "nope.txt", "content": "from-B"}, true)
	if err != nil || res["ok"] != false || res["needs_human"] != true {
		t.Fatalf("sess-B write_file in repoA = %v err %v, want refused", res, err)
	}
	errMsg, _ := res["error"].(string)
	wantCmd := "handcium hands allow --session sess-B --cwd "
	if !strings.Contains(errMsg, wantCmd) || !strings.Contains(errMsg, "--minutes 15 --write") {
		t.Fatalf("refusal message = %q, want %q and --minutes 15 --write", errMsg, wantCmd)
	}

	// Session A in repoB is denied (cwd mismatch).
	if grants := AllowGrants(ctxAInB); grants != nil {
		t.Fatalf("AllowGrants(sess-A in repoB) = %v, want nil", grants)
	}

	// Empty session fails closed.
	if grants := AllowGrants(ctxEmptySess); grants != nil {
		t.Fatalf("AllowGrants(empty session) = %v, want nil", grants)
	}
}

func TestConcurrentBoundMCPServersIsolateDirectories(t *testing.T) {
	withMode(t, "safe")
	dirA := t.TempDir()
	dirB := t.TempDir()
	allowPath := filepath.Join(t.TempDir(), "allow.json")
	t.Setenv("HANDCIUM_ALLOW_PATH", allowPath)
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(t.TempDir(), "state.json"))

	if err := os.WriteFile(filepath.Join(dirA, "id.txt"), []byte("project-A"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "id.txt"), []byte("project-B"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Grant run to both sessions for their respective dirs so we can also test run_command/Gate.
	if code := AllowMain(context.Background(), []string{"--session", "sess-A", "--cwd", dirA, "--run"}); code != 0 {
		t.Fatalf("AllowMain(sess-A) = %d", code)
	}
	if code := AllowMain(context.Background(), []string{"--session", "sess-B", "--cwd", dirB, "--run"}); code != 0 {
		t.Fatalf("AllowMain(sess-B) = %d", code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	startClient := func(sessionID, cwd string) *mcp.ClientSession {
		t.Helper()
		srv, err := NewServer(ServerConfig{SessionID: sessionID, CWD: cwd})
		if err != nil {
			t.Fatalf("NewServer(%s): %v", sessionID, err)
		}
		t1, t2 := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(ctx, t1, nil); err != nil {
			t.Fatalf("srv.Connect(%s): %v", sessionID, err)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
		cs, err := client.Connect(ctx, t2, nil)
		if err != nil {
			t.Fatalf("client.Connect(%s): %v", sessionID, err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}

	clientA := startClient("sess-A", dirA)
	clientB := startClient("sess-B", dirB)

	realA, _ := realPath(dirA)
	realB, _ := realPath(dirB)

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			res, err := clientA.CallTool(ctx, &mcp.CallToolParams{
				Name:      "read_file",
				Arguments: map[string]any{"path": "id.txt"},
			})
			if err != nil || res.IsError {
				t.Errorf("clientA read_file err=%v isError=%v", err, res != nil && res.IsError)
				return
			}
			txt := res.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(txt, "project-A") || strings.Contains(txt, "project-B") {
				t.Errorf("clientA read_file got %q, want project-A", txt)
			}
			// Cross-directory read must be refused.
			cross, err := clientA.CallTool(ctx, &mcp.CallToolParams{
				Name:      "read_file",
				Arguments: map[string]any{"path": filepath.Join(dirB, "id.txt")},
			})
			if err != nil || !cross.IsError {
				t.Errorf("clientA cross-dir read must fail: err=%v res=%+v", err, cross)
			}
			// run_command must execute in dirA.
			runRes, err := clientA.CallTool(ctx, &mcp.CallToolParams{
				Name:      "run_command",
				Arguments: map[string]any{"command": "pwd"},
			})
			if err != nil || runRes.IsError {
				t.Errorf("clientA pwd err=%v isError=%v", err, runRes != nil && runRes.IsError)
				return
			}
			if !strings.Contains(runRes.Content[0].(*mcp.TextContent).Text, realA) {
				t.Errorf("clientA pwd = %q, want %s", runRes.Content[0].(*mcp.TextContent).Text, realA)
			}
		}()
		go func() {
			defer wg.Done()
			res, err := clientB.CallTool(ctx, &mcp.CallToolParams{
				Name:      "read_file",
				Arguments: map[string]any{"path": "id.txt"},
			})
			if err != nil || res.IsError {
				t.Errorf("clientB read_file err=%v isError=%v", err, res != nil && res.IsError)
				return
			}
			txt := res.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(txt, "project-B") || strings.Contains(txt, "project-A") {
				t.Errorf("clientB read_file got %q, want project-B", txt)
			}
			// Gate must reject command referencing dirA from session B.
			runRes, err := clientB.CallTool(ctx, &mcp.CallToolParams{
				Name:      "run_command",
				Arguments: map[string]any{"command": "cat " + filepath.Join(realA, "id.txt")},
			})
			if err != nil || !runRes.IsError {
				t.Errorf("clientB cross-dir cat must be refused by Gate: err=%v res=%+v", err, runRes)
			}
			// run_command must execute in dirB.
			pwdRes, err := clientB.CallTool(ctx, &mcp.CallToolParams{
				Name:      "run_command",
				Arguments: map[string]any{"command": "pwd"},
			})
			if err != nil || pwdRes.IsError {
				t.Errorf("clientB pwd err=%v isError=%v", err, pwdRes != nil && pwdRes.IsError)
				return
			}
			if !strings.Contains(pwdRes.Content[0].(*mcp.TextContent).Text, realB) {
				t.Errorf("clientB pwd = %q, want %s", pwdRes.Content[0].(*mcp.TextContent).Text, realB)
			}
		}()
	}
	wg.Wait()
}
