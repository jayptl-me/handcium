package hands

import (
	"context"
	"encoding/json"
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

func initTempGitRepo(t *testing.T) (context.Context, string) {
	t.Helper()
	ctx, dir := testCtx(t)
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("line1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "a.txt")
	runGit("commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ctx, dir
}

func TestGitToolsNoShellAndPathValidation(t *testing.T) {
	ctx, dir := initTempGitRepo(t)
	marker := filepath.Join(dir, "shell-executed.txt")

	cases := []struct {
		name string
		path string
	}{
		{name: "semicolon command injection", path: "; touch " + marker},
		{name: "command substitution injection", path: "$(touch " + marker + ")"},
		{name: "semicolon id", path: "; id"},
		{name: "subshell id", path: "$(id)"},
		{name: "backtick injection", path: "`id`"},
		{name: "pipe injection", path: "a.txt | cat /etc/passwd"},
		{name: "relative outside path", path: "../outside.txt"},
		{name: "absolute outside path", path: "/etc/passwd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := GitDiff(ctx, tc.path, false)
			if res["ok"] != false {
				t.Fatalf("GitDiff(%q) = %v, want ok=false", tc.path, res)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("GitDiff(%q) executed shell command and created %s", tc.path, marker)
			}
		})
	}

	// Valid git operations still work without /bin/sh.
	diffRes := GitDiff(ctx, "a.txt", false)
	if diffRes["ok"] != true || !strings.Contains(diffRes["output"].(string), "+line2") {
		t.Fatalf("valid GitDiff(a.txt) = %v", diffRes)
	}
	allDiff := GitDiff(ctx, "", false)
	if allDiff["ok"] != true || !strings.Contains(allDiff["output"].(string), "+line2") {
		t.Fatalf("valid GitDiff('') = %v", allDiff)
	}
	statusRes := GitStatus(ctx)
	if statusRes["ok"] != true || !strings.Contains(statusRes["output"].(string), "a.txt") {
		t.Fatalf("GitStatus = %v", statusRes)
	}
	logRes := GitLog(ctx, 5)
	if logRes["ok"] != true || !strings.Contains(logRes["output"].(string), "initial") {
		t.Fatalf("GitLog = %v", logRes)
	}
}

func TestAddDropRelatedFolder(t *testing.T) {
	base := t.TempDir()
	proj := filepath.Join(base, "proj")
	sub := filepath.Join(proj, "sub")
	sibling := filepath.Join(base, "sibling")
	for _, d := range []string{proj, sub, sibling} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sibling, "note.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(base, "state.json"))
	t.Setenv("HANDCIUM_RELATED_PATH", filepath.Join(base, "related.json"))
	ctx := WithContext(context.Background(), proj, "sess-rel")

	// Reject /, ancestors, project itself, subdir of project, blank, missing.
	rejectCases := []struct {
		name string
		ctx  context.Context
		path string
	}{
		{name: "root slash", ctx: ctx, path: "/"},
		{name: "direct parent ancestor", ctx: ctx, path: base},
		{name: "project itself", ctx: ctx, path: proj},
		{name: "subdir of project", ctx: ctx, path: sub},
		{name: "empty path", ctx: ctx, path: "  "},
		{name: "nonexistent path", ctx: ctx, path: filepath.Join(base, "does-not-exist")},
		{name: "empty session", ctx: WithContext(context.Background(), proj, ""), path: sibling},
	}
	for _, tc := range rejectCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			res := AddRelatedFolder(tc.ctx, tc.path, "testing")
			if res["ok"] != false {
				t.Fatalf("AddRelatedFolder(%q) = %v, want ok=false", tc.path, res)
			}
		})
	}

	// Accept valid sibling folder, list it, read from it, and drop it.
	addRes := AddRelatedFolder(ctx, sibling, "need reference")
	if addRes["ok"] != true {
		t.Fatalf("AddRelatedFolder(sibling) = %v, want ok=true", addRes)
	}
	relRes := Related(ctx)
	if relRes["ok"] != true {
		t.Fatalf("Related = %v", relRes)
	}
	folders, _ := relRes["folders"].([]string)
	if len(folders) != 1 {
		t.Fatalf("Related folders = %v, want 1 folder", folders)
	}
	if _, err := ResolveRead(ctx, filepath.Join(sibling, "note.txt")); err != nil {
		t.Fatalf("ResolveRead inside related folder failed: %v", err)
	}
	// Idempotent re-add.
	dupRes := AddRelatedFolder(ctx, sibling, "again")
	if dupRes["ok"] != true || dupRes["already"] != true {
		t.Fatalf("duplicate AddRelatedFolder = %v", dupRes)
	}
	dropRes := DropRelatedFolder(ctx, sibling)
	if dropRes["ok"] != true {
		t.Fatalf("DropRelatedFolder(sibling) = %v", dropRes)
	}
	if got := RelatedFolders(ctx); len(got) != 0 {
		t.Fatalf("RelatedFolders after drop = %v, want empty", got)
	}
	if badDrop := DropRelatedFolder(ctx, sibling); badDrop["ok"] != false {
		t.Fatalf("dropping non-member folder = %v, want ok=false", badDrop)
	}

	// Persistence failure must return ok=false.
	t.Run("persistence_failure", func(t *testing.T) {
		blockerDir := filepath.Join(base, "related-is-a-dir")
		if err := os.MkdirAll(blockerDir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HANDCIUM_RELATED_PATH", blockerDir)
		res := AddRelatedFolder(ctx, sibling, "should fail save")
		if res["ok"] != false {
			t.Fatalf("AddRelatedFolder with unwritable related path = %v, want ok=false", res)
		}
	})
}

func TestGateSafeModeBypassRegression(t *testing.T) {
	withMode(t, "safe")
	ctx, _ := testCtx(t)

	blockedCases := []struct {
		name string
		cmd  string
	}{
		{name: "double quoted absolute path", cmd: `cat "/etc/passwd"`},
		{name: "single quoted absolute path", cmd: `cat '/etc/passwd'`},
		{name: "backslash escaped absolute path", cmd: `cat /et\c/passwd`},
		{name: "quoted traversal path", cmd: `cat "../secret.txt"`},
		{name: "flag equals outside path", cmd: `grep --file=/etc/passwd foo a.txt`},
		{name: "short flag attached outside path", cmd: `grep -f/etc/passwd a.txt`},
		{name: "git diff outside absolute path", cmd: `git diff /etc/passwd`},
		{name: "git diff quoted outside path", cmd: `git diff "/etc/passwd"`},
		{name: "git log outside path", cmd: `git log -- /etc/hosts`},
		{name: "git diff flag outside path", cmd: `git diff --src-prefix=/etc/`},
		{name: "unclosed double quote", cmd: `cat "a.txt`},
		{name: "unclosed single quote", cmd: `cat 'a.txt`},
		{name: "input redirect outside", cmd: `cat < /etc/passwd`},
		{name: "variable expansion", cmd: `cat $HOME/secret`},
		{name: "double quoted variable expansion", cmd: `cat "$HOME/secret"`},
		{name: "quoted deny verb", cmd: `"rm" a.txt`},
	}
	for _, tc := range blockedCases {
		t.Run("block_"+tc.name, func(t *testing.T) {
			if why := Gate(ctx, tc.cmd); why == "" {
				t.Fatalf("Gate(%q) = \"\", want refusal", tc.cmd)
			}
		})
	}

	allowedCases := []struct {
		name string
		cmd  string
	}{
		{name: "ls flags", cmd: `ls -la`},
		{name: "cat relative file", cmd: `cat a.txt`},
		{name: "cat quoted relative file", cmd: `cat "sub/a.txt"`},
		{name: "git status", cmd: `git status --short --branch`},
		{name: "git diff relative", cmd: `git diff -- a.txt`},
		{name: "git log", cmd: `git log --oneline -n 5`},
		{name: "grep literal pattern", cmd: `grep -n "hello world" a.txt`},
	}
	for _, tc := range allowedCases {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if why := Gate(ctx, tc.cmd); why != "" {
				t.Fatalf("Gate(%q) = %q, want allowed", tc.cmd, why)
			}
		})
	}
}

func TestInBuildFolderAndAutoOK(t *testing.T) {
	base := t.TempDir()
	buildDir := filepath.Join(base, "Projects", "Games", "zombie-city")
	if err := os.MkdirAll(filepath.Join(buildDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(base, "state.json"))
	buildCtx := WithContext(context.Background(), buildDir, "sess-build")
	otherCtx := WithContext(context.Background(), base, "sess-other")

	if !InBuildFolder(buildCtx, "src/main.gd") {
		t.Fatal("src/main.gd inside build folder must be in build folder")
	}
	if InBuildFolder(buildCtx, "../outside.txt") {
		t.Fatal("traversal outside build folder must not be in build folder")
	}
	if InBuildFolder(otherCtx, "other.txt") {
		t.Fatal("unrelated folder must not be in build folder")
	}
	if !InBuildFolder(otherCtx, "Projects/Games/zombie-city/src/main.gd") {
		t.Fatal("nested build folder path from parent must be in build folder")
	}

	// Write auto-approval inside vs outside build folder.
	if !AutoOK(buildCtx, "write_file", "edit", map[string]any{"path": "src/main.gd"}) {
		t.Fatal("write_file inside build folder should be AutoOK")
	}
	if AutoOK(buildCtx, "write_file", "edit", map[string]any{"path": "../escape.txt"}) {
		t.Fatal("write_file outside build folder must not be AutoOK")
	}
	if AutoOK(otherCtx, "write_file", "edit", map[string]any{"path": "outside.txt"}) {
		t.Fatal("write_file in non-build folder must not be AutoOK")
	}

	// commandStaysHere / AutoOK for run_command.
	rejectCmds := []struct {
		name string
		cmd  string
	}{
		{name: "outside path in words[0]", cmd: `/bin/cat a.txt`},
		{name: "traversal in words[0]", cmd: `../evil.sh`},
		{name: "tilde in words[0]", cmd: `~/evil.sh`},
		{name: "quoted absolute arg", cmd: `cat "/etc/passwd"`},
		{name: "single quoted absolute arg", cmd: `cat '/etc/passwd'`},
		{name: "quoted traversal arg", cmd: `cat "../secret"`},
		{name: "output redirect", cmd: `echo hi > /tmp/out.txt`},
		{name: "relative output redirect", cmd: `echo hi > out.txt`},
		{name: "input redirect", cmd: `cat < /etc/passwd`},
		{name: "flag equals outside path", cmd: `grep --file=/etc/passwd foo`},
		{name: "short flag attached outside path", cmd: `grep -f/etc/passwd foo`},
		{name: "var expansion", cmd: `cat $HOME/secret`},
		{name: "double quoted var expansion", cmd: `cat "$HOME/secret"`},
		{name: "command substitution", cmd: `echo $(cat /etc/passwd)`},
		{name: "backtick substitution", cmd: "echo `id`"},
		{name: "unclosed quote", cmd: `cat "a.txt`},
	}
	for _, tc := range rejectCmds {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if commandStaysHere(buildCtx, tc.cmd) {
				t.Fatalf("commandStaysHere(%q) = true, want false", tc.cmd)
			}
			if AutoOK(buildCtx, "run_command", "execute", map[string]any{"command": tc.cmd}) {
				t.Fatalf("AutoOK(%q) = true, want false", tc.cmd)
			}
		})
	}

	allowCmds := []string{
		`ls -la`,
		`cat src/main.gd`,
		`cat "src/main.gd"`,
		`./build.sh --release`,
	}
	for _, cmd := range allowCmds {
		if !AutoOK(buildCtx, "run_command", "execute", map[string]any{"command": cmd}) {
			t.Fatalf("AutoOK(%q) = false, want true", cmd)
		}
	}
}

func TestStepDoneTraversalRejected(t *testing.T) {
	_, dir := testCtx(t)
	stateFile := filepath.Join(dir, "state.json")
	allowFile := filepath.Join(dir, "allow.json")
	origState := `{"hands":{"cwd":"/tmp/original"}}`
	origAllow := `{"cwd":"/tmp/original","expires":9999999999,"allow":["write"]}`
	if err := os.WriteFile(stateFile, []byte(origState), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(allowFile, []byte(origAllow), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stepsDir(), 0o755); err != nil {
		t.Fatal(err)
	}

	badIDs := []string{
		"../state",
		"../allow",
		`..\state`,
		"a/b",
		`a\b`,
		"..",
		".hidden",
		"step..1",
		"step id with spaces",
		"",
	}
	for _, id := range badIDs {
		t.Run("bad_id_"+id, func(t *testing.T) {
			res := StepDone(id, "tampered", false)
			if res["ok"] != false {
				t.Fatalf("StepDone(%q) = %v, want ok=false", id, res)
			}
		})
	}

	// Verify state.json and allow.json were not modified.
	gotState, err := os.ReadFile(stateFile)
	if err != nil || string(gotState) != origState {
		t.Fatalf("state.json was modified: got %q, want %q (err=%v)", string(gotState), origState, err)
	}
	gotAllow, err := os.ReadFile(allowFile)
	if err != nil || string(gotAllow) != origAllow {
		t.Fatalf("allow.json was modified: got %q, want %q (err=%v)", string(gotAllow), origAllow, err)
	}
}

func TestAllowGrantsAndAllowMain(t *testing.T) {
	ctx, dir := testCtx(t)
	t.Chdir(dir)

	// Empty or whitespace cwd in allow.json must return nil even when process cwd == session root.
	for _, badCWD := range []string{"", "   ", "\t"} {
		payload, _ := json.Marshal(map[string]any{
			"cwd":     badCWD,
			"expires": float64(time.Now().Add(10 * time.Minute).Unix()),
			"allow":   []string{"write", "run"},
		})
		if err := os.WriteFile(AllowPath(), payload, 0o600); err != nil {
			t.Fatal(err)
		}
		if grants := AllowGrants(ctx); grants != nil {
			t.Fatalf("AllowGrants with cwd=%q returned %v, want nil", badCWD, grants)
		}
	}

	// Expired grant must return nil.
	expiredPayload, _ := json.Marshal(map[string]any{
		"cwd":     dir,
		"expires": float64(time.Now().Add(-10 * time.Minute).Unix()),
		"allow":   []string{"write"},
	})
	if err := os.WriteFile(AllowPath(), expiredPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if grants := AllowGrants(ctx); grants != nil {
		t.Fatalf("AllowGrants with expired grant returned %v, want nil", grants)
	}

	// AllowMain succeeds on valid path and AllowGrants reads it back.
	if code := AllowMain(ctx, []string{"--minutes", "5", "--write"}); code != 0 {
		t.Fatalf("AllowMain valid = %d, want 0", code)
	}
	grants := AllowGrants(ctx)
	if !grants["write"] || grants["run"] {
		t.Fatalf("AllowGrants after AllowMain --write = %v", grants)
	}

	// AllowMain must return non-zero when writing allow.json fails.
	blockerDir := filepath.Join(dir, "allow-dir-blocker")
	if err := os.MkdirAll(blockerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HANDCIUM_ALLOW_PATH", blockerDir)
	if code := AllowMain(ctx, []string{"--minutes", "5", "--write"}); code == 0 {
		t.Fatalf("AllowMain with unwritable allow path returned 0, want non-zero")
	}
}

func TestWorkingDirFallbacks(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")
	t.Setenv("HANDCIUM_STATE_PATH", stateFile)
	SetWorkingDir("")
	t.Cleanup(func() { SetWorkingDir("") })

	// Missing state.json returns an error.
	if _, err := WorkingDir(context.Background()); err == nil {
		t.Fatal("WorkingDir with missing state.json should fail")
	}
	// Invalid JSON returns an error.
	if err := os.WriteFile(stateFile, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WorkingDir(context.Background()); err == nil {
		t.Fatal("WorkingDir with bad JSON should fail")
	}
	// Valid state.json returns canonical dir.
	payload, _ := json.Marshal(map[string]any{"hands": map[string]any{"cwd": dir}})
	if err := os.WriteFile(stateFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := WorkingDir(context.Background())
	if err != nil {
		t.Fatalf("WorkingDir from state.json failed: %v", err)
	}
	want, _ := realPath(dir)
	if got != want {
		t.Fatalf("WorkingDir = %q, want %q", got, want)
	}
	// SetWorkingDir overrides state.json.
	other := t.TempDir()
	SetWorkingDir(other)
	got, err = WorkingDir(context.Background())
	wantOther, _ := realPath(other)
	if err != nil || got != wantOther {
		t.Fatalf("WorkingDir after SetWorkingDir = %q, %v; want %q", got, err, wantOther)
	}
}

