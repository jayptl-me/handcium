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

type fakeLanes struct {
	spawned []string
}

func (f *fakeLanes) Spawn(_ context.Context, task, _ string) map[string]any {
	f.spawned = append(f.spawned, task)
	return map[string]any{"ok": true, "lane": "lane-1"}
}
func (f *fakeLanes) Lanes(context.Context) map[string]any                    { return map[string]any{"ok": true} }
func (f *fakeLanes) LaneRead(context.Context, string) map[string]any         { return map[string]any{"ok": true} }
func (f *fakeLanes) LaneWait(context.Context, string, float64) map[string]any { return map[string]any{"ok": true} }

func TestTunnelGrantParityForAllGatedTools(t *testing.T) {
	wantGrants := map[string]string{
		"write_file":          "write",
		"edit_file":           "write",
		"run_command":         "run",
		"box":                 "run",
		"ask_t3":              "write",
		"notify_phone":        "run",
		"add_related_folder":  "write",
		"drop_related_folder": "write",
		"step_for_you":        "write",
		"step_done":           "write",
		"spawn_lane":          "run",
	}
	if len(TunnelAsks) != len(wantGrants) {
		t.Fatalf("len(TunnelAsks) = %d, want %d", len(TunnelAsks), len(wantGrants))
	}
	for tool, want := range wantGrants {
		if got := TunnelAsks[tool]; got != want {
			t.Fatalf("TunnelAsks[%q] = %q, want %q", tool, got, want)
		}
	}

	ctx, _ := testCtx(t)
	sibling := t.TempDir()
	if res := AddRelatedFolder(ctx, sibling, "compare"); res["ok"] != true {
		t.Fatalf("seed related folder failed: %v", res)
	}

	origNotify := NotifySend
	origLanes := LanesImpl
	origSent := phoneSent.Load()
	phoneSent.Store(0)
	t.Cleanup(func() {
		NotifySend = origNotify
		LanesImpl = origLanes
		phoneSent.Store(origSent)
	})
	notifyCalls := 0
	NotifySend = func(text string) map[string]any {
		notifyCalls++
		return map[string]any{"ok": true, "sent": true}
	}
	lanes := &fakeLanes{}
	LanesImpl = lanes

	cases := []struct {
		name      string
		need      string
		wrongFlag string
		rightFlag string
		args      map[string]any
	}{
		{"ask_t3", "write", "--run", "--write", map[string]any{"what": "sync box", "detail": "run import"}},
		{"step_for_you", "write", "--run", "--write", map[string]any{"command": "echo hi", "expect": "hi"}},
		{"drop_related_folder", "write", "--run", "--write", map[string]any{"path": sibling}},
		{"notify_phone", "run", "--write", "--run", map[string]any{"text": "hello"}},
		{"spawn_lane", "run", "--write", "--run", map[string]any{"task": "check build"}},
	}

	// 1. Without any grant: every one of the 5 tools must be refused.
	for _, tc := range cases {
		res, err := CallTool(ctx, tc.name, tc.args, true)
		if err != nil || res["ok"] != false || res["needs_human"] != true {
			t.Fatalf("tunnel %s without grant = %v err %v", tc.name, res, err)
		}
	}
	if notifyCalls != 0 || len(lanes.spawned) != 0 {
		t.Fatalf("refused tunnel calls had side effects: notify=%d lanes=%v", notifyCalls, lanes.spawned)
	}

	// 2. With only the wrong grant: still refused.
	for _, tc := range cases {
		if code := AllowMain(ctx, []string{"--minutes", "15", tc.wrongFlag}); code != 0 {
			t.Fatalf("AllowMain(%s) = %d", tc.wrongFlag, code)
		}
		res, err := CallTool(ctx, tc.name, tc.args, true)
		if err != nil || res["ok"] != false || res["needs_human"] != true {
			t.Fatalf("tunnel %s with wrong grant (%s) = %v err %v", tc.name, tc.wrongFlag, res, err)
		}
	}

	// 3. With the required grant: each tool succeeds.
	for _, tc := range cases {
		if code := AllowMain(ctx, []string{"--minutes", "15", tc.rightFlag}); code != 0 {
			t.Fatalf("AllowMain(%s) = %d", tc.rightFlag, code)
		}
		res, err := CallTool(ctx, tc.name, tc.args, true)
		if err != nil || res["ok"] != true {
			t.Fatalf("tunnel %s with %s grant = %v err %v", tc.name, tc.need, res, err)
		}
	}
	if notifyCalls == 0 {
		t.Fatal("notify_phone did not invoke NotifySend when granted")
	}
	if len(lanes.spawned) != 1 || lanes.spawned[0] != "check build" {
		t.Fatalf("spawn_lane calls = %v, want [check build]", lanes.spawned)
	}
}
