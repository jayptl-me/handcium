package hands

import (
	"context"
	"os"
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

func TestGateBypassesSafeAndTrusted(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
	}{
		// Env prefixes & dangerous env overrides
		{"env prefix rm", `X=1 rm file`},
		{"PATH override", `PATH=/tmp ls`},
		{"IFS override", `IFS=/ ls`},
		{"LD_PRELOAD override", `LD_PRELOAD=/tmp/evil.so ls`},
		{"DYLD_INSERT_LIBRARIES override", `DYLD_INSERT_LIBRARIES=/tmp/evil.dylib ls`},
		{"ENV override", `ENV=/tmp/rc ls`},
		{"BASH_ENV override", `BASH_ENV=/tmp/rc ls`},
		{"export PATH", `export PATH=/tmp`},

		// Shell & command wrappers
		{"env wrapper", `env rm file`},
		{"command wrapper", `command rm file`},
		{"builtin wrapper", `builtin echo hi`},
		{"exec wrapper", `exec rm file`},
		{"eval wrapper", `eval "rm file"`},
		{"nohup wrapper", `nohup rm file`},
		{"nice wrapper", `nice rm file`},
		{"time wrapper", `time rm file`},
		{"xargs wrapper", `ls | xargs rm`},
		{"sh -c", `sh -c "rm file"`},
		{"bash -c", `bash -c "rm file"`},
		{"zsh -c", `zsh -c "rm file"`},
		{"dash -c", `dash -c "rm file"`},
		{"fish -c", `fish -c "rm file"`},

		// Inline code interpreters
		{"python", `python -c "import os"`},
		{"python3", `python3 -c "import os"`},
		{"node", `node -e "process.exit(1)"`},
		{"bun", `bun -e "console.log(1)"`},
		{"perl", `perl -e "system('id')"`},
		{"ruby", `ruby -e "system('id')"`},
		{"php", `php -r "system('id');"`},
		{"awk", `awk '{print}' a.txt`},
		{"sed", `sed -i 's/a/b/' a.txt`},

		// Quoted & escaped verbs and paths
		{"double quoted verb", `"rm" file`},
		{"single quoted verb", `'rm' file`},
		{"backslash escaped verb", `r\m file`},
		{"absolute path verb", `/bin/rm file`},
		{"double quoted abs path", `cat "/etc/passwd"`},
		{"single quoted abs path", `cat '/etc/passwd'`},
		{"tilde path", `cat ~/secret.txt`},
		{"quoted tilde path", `cat "~/secret.txt"`},
		{"quoted parent path", `cat "../outside.txt"`},

		// Global git flags & path flags
		{"git -C push", `git -C /tmp push`},
		{"git -C outside log", `git -C /etc log`},
		{"git -C attached outside", `git -C/etc log`},
		{"git --git-dir= outside", `git --git-dir=/etc/.git status`},
		{"git --git-dir space outside", `git --git-dir /etc/.git status`},
		{"git --work-tree= outside", `git --work-tree=/etc status`},
		{"git -c exec", `git -c core.pager=sh log`},
		{"git config write", `git config user.name evil`},

		// Dangerous flags on allowlisted verbs
		{"rg --pre", `rg --pre sh foo`},
		{"rg --pre=", `rg --pre=sh foo`},
		{"rg --pre-glob", `rg --pre-glob '*.txt' foo`},
		{"rg --pre-glob=", `rg --pre-glob=*.txt foo`},
		{"find -exec", `find . -exec sh {} \;`},
		{"find -execdir", `find . -execdir sh {} \;`},
		{"find -delete", `find . -delete`},
		{"find -ok", `find . -ok rm {} \;`},
		{"curl -o after url", `curl https://example.com -o /tmp/out`},

		// Dynamic & unparseable shell syntax
		{"cmd subst dollar", `echo $(id)`},
		{"cmd subst backtick", "echo `id`"},
		{"proc subst", `cat <(ls)`},
		{"subshell", `(ls)`},
		{"func def", `f() { ls; }; f`},
		{"var expansion", `cat $HOME/.ssh/id_rsa`},
		{"unterminated quote", `echo "unterminated`},
	}

	for _, mode := range []string{"safe", "trusted"} {
		t.Run(mode, func(t *testing.T) {
			withMode(t, mode)
			ctx, _ := testCtx(t)
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if why := Gate(ctx, tc.cmd); why == "" {
						t.Fatalf("Gate(%q) in %s mode = allowed, want refused", tc.cmd, mode)
					}
				})
			}
		})
	}
}

func TestGateSafeModeValidAndSafeOnlyRefusals(t *testing.T) {
	withMode(t, "safe")
	ctx, _ := testCtx(t)

	valid := []string{
		`ls -la`,
		`git status`,
		`git log -n 5`,
		`git diff HEAD~1`,
		`git -C sub status`,
		`rg pattern src/`,
		`cat "src/main.go"`,
		`ls | head -n 5`,
	}
	for _, cmd := range valid {
		if why := Gate(ctx, cmd); why != "" {
			t.Fatalf("Gate(%q) in safe mode = %q, want allowed", cmd, why)
		}
	}

	safeRefused := []string{
		`sort -o out.txt in.txt`,
		`git branch -D main`,
		`git remote add origin https://example.com/repo.git`,
		`echo hi > out.txt`,
		`> out.txt`,
		`FOO=1`,
	}
	for _, cmd := range safeRefused {
		if why := Gate(ctx, cmd); why == "" {
			t.Fatalf("Gate(%q) in safe mode = allowed, want refused", cmd)
		}
	}
}

func TestMacBuildWhyAST(t *testing.T) {
	blocked := []struct {
		name string
		cmd  string
		want string
	}{
		{"env prefix go test", `FOO=1 go test ./...`, "go test"},
		{"env wrapper cargo build", `env cargo build`, "cargo build"},
		{"env wrapper with flags and cargo toolchain", `env FOO=1 cargo +nightly --offline build`, "cargo build"},
		{"nohup go build", `nohup go build ./...`, "go build"},
		{"time npm global flag", `time npm --prefix app run build`, "npm run"},
		{"npm boolean flag", `npm --silent test`, "npm test"},
		{"yarn --cwd", `yarn --cwd app build`, "yarn build"},
		{"pnpm -C", `pnpm -C app install`, "pnpm install"},
		{"bun --cwd", `bun --cwd app test`, "bun test"},
		{"pip --no-cache-dir", `pip --no-cache-dir install requests`, "pip install"},
		{"pip3 -q", `pip3 -q install requests`, "pip3 install"},
		{"chained cargo -C", `echo ok && cargo -C crate check`, "cargo check"},
		{"subshell", `(go test ./...)`, ""},
		{"cmd subst", `echo $(go test ./...)`, ""},
		{"func def", `f() { go test ./...; }; f`, ""},
		{"dynamic verb", `$CMD test ./...`, ""},
		{"dynamic subcmd", `go $SUB`, ""},
		{"syntax error", `echo "unterminated`, ""},
	}

	allowed := []string{
		`ls -la`,
		`git -C . status`,
		`echo hello`,
		`echo $HOME`,
	}

	for _, mode := range []string{"safe", "trusted", "dangerous"} {
		t.Run(mode, func(t *testing.T) {
			withMode(t, mode)
			for _, tc := range blocked {
				t.Run(tc.name, func(t *testing.T) {
					got := MacBuildWhy(tc.cmd)
					if got == "" {
						t.Fatalf("MacBuildWhy(%q) = %q, want non-empty", tc.cmd, got)
					}
					if tc.want != "" && got != tc.want {
						t.Fatalf("MacBuildWhy(%q) = %q, want %q", tc.cmd, got, tc.want)
					}
				})
			}
			for _, cmd := range allowed {
				if got := MacBuildWhy(cmd); got != "" {
					t.Fatalf("MacBuildWhy(%q) = %q, want empty", cmd, got)
				}
			}
		})
	}
}

func TestAutoOKBuildFolder(t *testing.T) {
	base := t.TempDir()
	buildDir := filepath.Join(base, "Projects", "Games", "zombie-city")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(base, "state.json"))
	t.Setenv("HANDCIUM_ALLOW_PATH", filepath.Join(base, "allow.json"))
	ctx := WithContext(context.Background(), buildDir, "sess-build")

	if !InBuildFolder(ctx, buildDir) {
		t.Fatalf("expected %s to be recognized as a build folder", buildDir)
	}

	refused := []struct {
		name string
		cmd  string
	}{
		{"quoted /etc/passwd", `cat "/etc/passwd"`},
		{"single quoted /etc/passwd", `cat '/etc/passwd'`},
		{"var expansion", `cat $HOME/.ssh/id_rsa`},
		{"redirection outside", `echo x > /tmp/out`},
		{"redirection local", `echo x > out.txt`},
		{"cd outside", `cd /tmp && ls`},
		{"cd local", `cd sub && ls`},
		{"git -C outside", `git -C /tmp status`},
		{"git --git-dir= outside", `git --git-dir=/tmp/.git status`},
		{"quoted parent dir", `cat "../outside"`},
		{"quoted tilde", `cat "~/secret"`},
		{"cmd subst", `echo $(pwd)`},
		{"subshell", `(ls)`},
		{"dangerous env", `PATH=/tmp ls`},
		{"syntax error", `echo "unterminated`},
	}
	for _, tc := range refused {
		t.Run("refuse_"+tc.name, func(t *testing.T) {
			if AutoOK(ctx, "run_command", "execute", map[string]any{"command": tc.cmd}) {
				t.Fatalf("AutoOK(%q) = true, want false", tc.cmd)
			}
		})
	}

	allowed := []string{
		`ls -la`,
		`cat "src/main.go"`,
		`rg pattern src/`,
		`git status`,
	}
	for _, cmd := range allowed {
		t.Run("allow_"+cmd, func(t *testing.T) {
			if !AutoOK(ctx, "run_command", "execute", map[string]any{"command": cmd}) {
				t.Fatalf("AutoOK(%q) = false, want true", cmd)
			}
		})
	}
}

func TestBoxGateAST(t *testing.T) {
	allowed := []string{
		`uname -sr; nproc; df -h / | tail -1`,
		`ls ~/work`,
		`git status`,
		`git -C repo log -n 5`,
		`mkdir -p build && ls build`,
	}
	for _, cmd := range allowed {
		t.Run("allow_"+cmd, func(t *testing.T) {
			if why := BoxGate(cmd); why != "" {
				t.Fatalf("BoxGate(%q) = %q, want allowed", cmd, why)
			}
		})
	}

	refused := []struct {
		name string
		cmd  string
	}{
		{"env prefix", `FOO=1 ls`},
		{"PATH override", `PATH=/tmp ls`},
		{"env wrapper", `env ls`},
		{"sh wrapper", `sh -c "ls"`},
		{"bash wrapper", `bash -c "ls"`},
		{"var expansion", `echo $HOME`},
		{"cmd subst", `echo $(id)`},
		{"backticks", "echo `id`"},
		{"output redir", `echo x > out.txt`},
		{"input redir", `cat < in.txt`},
		{"subshell", `(ls)`},
		{"func def", `f() { ls; }; f`},
		{"python3 interpreter", `python3 -c "import os"`},
		{"node interpreter", `node -e "console.log(1)"`},
		{"bun interpreter", `bun -e "console.log(1)"`},
		{"git -C push", `git -C /tmp push`},
		{"git -c exec", `git -c core.pager=sh log`},
		{"find -exec", `find . -exec sh {} \;`},
		{"find -delete", `find . -delete`},
		{"tar --to-command", `tar --to-command=sh -xf a.tar`},
		{"syntax error", `echo "unterminated`},
	}
	for _, tc := range refused {
		t.Run("refuse_"+tc.name, func(t *testing.T) {
			if why := BoxGate(tc.cmd); why == "" {
				t.Fatalf("BoxGate(%q) = allowed, want refused", tc.cmd)
			}
		})
	}
}
