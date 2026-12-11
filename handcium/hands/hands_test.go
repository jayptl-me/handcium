package hands

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
}

func TestGitToolsDirectArgv(t *testing.T) {
	ctx, dir := testCtx(t)

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init")
	runGit("config", "user.name", "Test User")
	runGit("config", "user.email", "test@example.com")

	normalFile := "hello.txt"
	spaceFile := "dir with space/my file.txt"
	metaFile := "literal;echo_hi$(id).txt"

	if err := os.WriteFile(filepath.Join(dir, normalFile), []byte("line1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "dir with space"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, spaceFile), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaFile), []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", ".")
	runGit("-c", "commit.gpgsign=false", "commit", "-m", "initial commit")

	// Modify all three files.
	if err := os.WriteFile(filepath.Join(dir, normalFile), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, spaceFile), []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaFile), []byte("before\nafter\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Normal path diff.
	res := GitDiff(ctx, normalFile, false)
	if res["ok"] != true {
		t.Fatalf("GitDiff normal path failed: %v", res)
	}
	out, _ := res["output"].(string)
	if !strings.Contains(out, "+line2") || strings.Contains(out, "+beta") {
		t.Fatalf("unexpected normal diff output: %q", out)
	}

	// Path with spaces diff.
	res = GitDiff(ctx, spaceFile, false)
	if res["ok"] != true {
		t.Fatalf("GitDiff space path failed: %v", res)
	}
	out, _ = res["output"].(string)
	if !strings.Contains(out, "+beta") || strings.Contains(out, "+line2") {
		t.Fatalf("unexpected space path diff output: %q", out)
	}

	// Literal filename containing shell metacharacters.
	res = GitDiff(ctx, metaFile, false)
	if res["ok"] != true {
		t.Fatalf("GitDiff meta filename failed: %v", res)
	}
	out, _ = res["output"].(string)
	if !strings.Contains(out, "+after") {
		t.Fatalf("unexpected meta filename diff output: %q", out)
	}

	// Staged changes diff.
	runGit("add", normalFile)
	res = GitDiff(ctx, normalFile, true)
	if res["ok"] != true {
		t.Fatalf("GitDiff staged failed: %v", res)
	}
	out, _ = res["output"].(string)
	if !strings.Contains(out, "+line2") {
		t.Fatalf("unexpected staged diff output: %q", out)
	}
	// Unstaged diff for normalFile should now be empty.
	res = GitDiff(ctx, normalFile, false)
	if res["ok"] != true || strings.TrimSpace(res["output"].(string)) != "" {
		t.Fatalf("expected empty unstaged diff for staged file, got: %v", res)
	}

	// Shell injection attempts must not execute commands.
	marker1 := filepath.Join(dir, "pwned1")
	marker2 := filepath.Join(dir, "pwned2")
	marker3 := filepath.Join(dir, "pwned3")
	injections := []string{
		normalFile + "; touch " + marker1,
		"$(touch " + marker2 + ")",
		"`touch " + marker3 + "`",
		"--output=" + marker1,
	}
	for _, payload := range injections {
		_ = GitDiff(ctx, payload, false)
	}
	for _, marker := range []string{marker1, marker2, marker3} {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("shell injection executed: marker %s was created", marker)
		}
	}

	// GitStatus and GitLog direct argv checks.
	st := GitStatus(ctx)
	if st["ok"] != true || !strings.Contains(st["output"].(string), normalFile) {
		t.Fatalf("GitStatus = %v", st)
	}
	lg := GitLog(ctx, 5)
	if lg["ok"] != true || !strings.Contains(lg["output"].(string), "initial commit") {
		t.Fatalf("GitLog = %v", lg)
	}
}
