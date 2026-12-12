package loop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayptl-me/handcium/handcium/hands"
	"github.com/jayptl-me/handcium/handcium/turn"
)

type fakeConv struct {
	replies []string
	bodies  []string
}

func (f *fakeConv) Ask(_ context.Context, text string, _ float64, progress func(string), _ func() bool) (turn.Result, error) {
	f.bodies = append(f.bodies, text)
	reply := ""
	if len(f.replies) > 0 {
		reply = f.replies[0]
		f.replies = f.replies[1:]
	}
	if progress != nil {
		progress(reply)
	}
	return turn.Result{Outcome: "completed", Text: reply, Source: "record", Seconds: 1}, nil
}

func testCtx(t *testing.T) (context.Context, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(dir, "state.json"))
	return hands.WithContext(context.Background(), dir, "sess-test"), dir
}

func TestParseVariants(t *testing.T) {
	cases := []struct {
		reply string
		name  string
		path  string
	}{
		{`TOOL {"name": "read_file", "arguments": {"path": "a.txt"}}`, "read_file", "a.txt"},
		{"```\nTOOL {\"name\": \"list_dir\", \"arguments\": {\"path\": \".\"}}\n```", "list_dir", "."},
		{`<escape>TOOL {"name": "git_log", "arguments": {"limit": 3}}</escape>`, "git_log", ""},
		{`Sure thing. TOOL {"name": "read_file", "arguments": {"path": "b.txt"}}`, "read_file", "b.txt"},
		{`TOOL {"tool": "read_file", "args": {"path": "c.txt"}}`, "read_file", "c.txt"},
	}
	for _, tc := range cases {
		call := Parse(tc.reply)
		if call == nil || call.Name != tc.name {
			t.Fatalf("Parse(%q) = %+v, want %s", tc.reply, call, tc.name)
		}
		if p, _ := call.Arguments["path"].(string); tc.path != "" && p != tc.path {
			t.Fatalf("Parse(%q) path = %q, want %q", tc.reply, p, tc.path)
		}
	}
	if Parse("just an answer") != nil {
		t.Fatal("plain answer must not parse as a call")
	}
	if !LooksLikeCall("TOOL") || LooksLikeCall("Hello there") {
		t.Fatal("LooksLikeCall wrong")
	}
}

func TestParseAllTwo(t *testing.T) {
	reply := "TOOL {\"name\": \"read_file\", \"arguments\": {\"path\": \"a\"}}\nTOOL {\"name\": \"read_file\", \"arguments\": {\"path\": \"b\"}}"
	calls := ParseAll(reply)
	if len(calls) != 2 || calls[0].Arguments["path"] != "a" || calls[1].Arguments["path"] != "b" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestBareDone(t *testing.T) {
	if got := Bare("DONE\n\nHello there"); got != "Hello there" {
		t.Fatalf("Bare = %q", got)
	}
	if got := Bare("DONE"); got != "DONE" {
		t.Fatalf("whole-reply DONE must stay an answer, got %q", got)
	}
	if got := Answer("  plain answer  "); got != "plain answer" {
		t.Fatalf("Answer = %q", got)
	}
}

func TestAnswerGuardSuppressesTool(t *testing.T) {
	var shown []string
	g := NewAnswerGuard(func(s string) { shown = append(shown, s) })
	g.Feed("TO")
	g.Feed(`TOOL {"name": "read_file", "arguments": {}}`)
	if len(shown) != 0 {
		t.Fatalf("tool call leaked to sink: %v", shown)
	}
	g2 := NewAnswerGuard(func(s string) { shown = append(shown, s) })
	g2.Feed("Hello")
	g2.Feed("Hello world")
	if len(shown) == 0 || !strings.Contains(shown[len(shown)-1], "Hello world") {
		t.Fatalf("answer not streamed: %v", shown)
	}
}

func TestRunReadThenAnswer(t *testing.T) {
	ctx, dir := testCtx(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello hands\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	conv := &fakeConv{replies: []string{
		`TOOL {"name": "read_file", "arguments": {"path": "a.txt"}}`,
		"Final answer.",
	}}
	sink := []string{}
	res, err := Run(ctx, conv, "read a.txt", Options{
		Protocol: true,
		Progress: func(s string) { sink = append(sink, s) },
		Emit:     func(map[string]any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Text != "Final answer." {
		t.Fatalf("res = %+v", res)
	}
	if len(res.Used) != 1 || res.Used[0] != "read_file" {
		t.Fatalf("used = %v", res.Used)
	}
	if len(conv.bodies) != 2 || !strings.Contains(conv.bodies[1], "RESULT") || !strings.Contains(conv.bodies[1], "hello hands") {
		t.Fatalf("second body = %q", conv.bodies)
	}
	for _, s := range sink {
		if strings.Contains(s, "TOOL") {
			t.Fatalf("raw tool call streamed: %q", s)
		}
	}
}

func TestRunWritePermissionDenied(t *testing.T) {
	ctx, dir := testCtx(t)
	conv := &fakeConv{replies: []string{
		`TOOL {"name": "write_file", "arguments": {"path": "new.txt", "content": "x"}}`,
		"I could not write it.",
	}}
	asked := 0
	res, err := Run(ctx, conv, "write new.txt", Options{
		Protocol: true,
		RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
			asked++
			if kind != "edit" || name != "write_file" {
				t.Fatalf("permission kind/name = %s/%s", kind, name)
			}
			return Permission{Allowed: false}
		},
		Emit: func(map[string]any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("asked = %d", asked)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("denied write must not create the file")
	}
	if res.Text != "I could not write it." {
		t.Fatalf("res = %+v", res)
	}
	if len(conv.bodies) > 1 && !strings.Contains(conv.bodies[1], "the user said no") {
		t.Fatalf("refusal not fed back: %q", conv.bodies[1])
	}
}

func TestRunAskT3EndsTurn(t *testing.T) {
	ctx, _ := testCtx(t)
	conv := &fakeConv{replies: []string{
		`TOOL {"name": "ask_t3", "arguments": {"what": "sync to mini-arm"}}`,
	}}
	res, err := Run(ctx, conv, "needs the box", Options{Protocol: true, Emit: func(map[string]any) {}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "asking" || !strings.HasPrefix(res.Text, "ASKING T3: sync to mini-arm") {
		t.Fatalf("res = %+v", res)
	}
}

func TestRunCorrectionOnce(t *testing.T) {
	ctx, _ := testCtx(t)
	conv := &fakeConv{replies: []string{"TOOL", "recovered answer"}}
	res, err := Run(ctx, conv, "hi", Options{Protocol: true, Emit: func(map[string]any) {}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "recovered answer" {
		t.Fatalf("res = %+v", res)
	}
	if len(conv.bodies) != 2 || !strings.HasPrefix(conv.bodies[1], "RESULT") {
		t.Fatalf("correction body = %q", conv.bodies)
	}
}

func TestObservationRedactsBeforeTruncation(t *testing.T) {
	key := "AIza" + strings.Repeat("Ab1", 14)
	// Place the key so it straddles ObservationLimit: cutting first would leak half the key,
	// while redacting first replaces it with the shorter marker before truncation.
	prefix := strings.Repeat("x", ObservationLimit-60)
	obs := Observation(map[string]any{
		"ok":     true,
		"output": prefix + " " + key + " " + strings.Repeat("z", 40),
	})
	if strings.Contains(obs, "AIza") || strings.Contains(obs, "Ab1Ab1") {
		t.Fatalf("Observation leaked secret before truncation")
	}
	if !strings.Contains(obs, "<redacted: google-api-key>") {
		t.Fatalf("Observation missing redaction marker")
	}
	if !strings.Contains(obs, "[cut at ") {
		t.Fatalf("Observation should still truncate past ObservationLimit")
	}

	// Short observation with URL credentials and API token.
	shortObs := Observation(map[string]any{
		"ok":   true,
		"text": "db=postgres://alice:s3cr3tP4ssW0rd@db.example.com/app key=sk-ant-" + strings.Repeat("Ab1-", 8),
	})
	if strings.Contains(shortObs, "s3cr3tP4ssW0rd") || strings.Contains(shortObs, "sk-ant-") {
		t.Fatalf("Observation leaked secret: %q", shortObs)
	}
	if !strings.Contains(shortObs, "<redacted: url-credentials>") || !strings.Contains(shortObs, "<redacted: anthropic-key>") {
		t.Fatalf("Observation missing expected markers: %q", shortObs)
	}
}

func TestObservationManyRedactsBeforeTruncation(t *testing.T) {
	key := "AIza" + strings.Repeat("Ab1", 14)
	prefix := strings.Repeat("y", ObservationLimit-120)
	obs := ObservationMany([]Pair{
		{Name: "read_file", Result: map[string]any{"ok": true, "text": prefix + " " + key + " " + strings.Repeat("z", 80)}},
		{Name: "run_command", Result: map[string]any{"ok": true, "output": "ghp_" + strings.Repeat("aB1", 10)}},
	})
	if strings.Contains(obs, "AIza") || strings.Contains(obs, "ghp_") {
		t.Fatalf("ObservationMany leaked secret")
	}
	if !strings.Contains(obs, "<redacted: google-api-key>") {
		t.Fatalf("ObservationMany missing redaction marker before cut")
	}
	if !strings.Contains(obs, "[cut at ") {
		t.Fatalf("ObservationMany should still truncate past ObservationLimit")
	}

	shortObs := ObservationMany([]Pair{
		{Name: "a", Result: map[string]any{"text": "ghp_" + strings.Repeat("aB1", 10)}},
		{Name: "b", Result: map[string]any{"text": "secret wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}},
	})
	if strings.Contains(shortObs, "ghp_") || strings.Contains(shortObs, "wJalrXUtnFEMI") {
		t.Fatalf("ObservationMany leaked secret: %q", shortObs)
	}
	if !strings.Contains(shortObs, "<redacted: github-token>") || !strings.Contains(shortObs, "<redacted: long-token>") {
		t.Fatalf("ObservationMany missing markers: %q", shortObs)
	}
}

func TestRunAddRelatedFolderRequiresPermission(t *testing.T) {
	ctx, _ := testCtx(t)
	sibling := t.TempDir()
	callLine := `TOOL {"name": "add_related_folder", "arguments": {"path": "` + sibling + `", "why": "compare"}}`

	// Denied by RequestPermission: must ask and leave RelatedFolders empty.
	conv := &fakeConv{replies: []string{callLine, "Refused."}}
	asked := 0
	res, err := Run(ctx, conv, "compare sibling", Options{
		Protocol: true,
		RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
			asked++
			if name != "add_related_folder" {
				t.Fatalf("permission name = %q, want add_related_folder", name)
			}
			if kind == "read" {
				t.Fatalf("add_related_folder kind must not be read, got %q", kind)
			}
			return Permission{Allowed: false}
		},
		Emit: func(map[string]any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("asked = %d, want 1", asked)
	}
	if got := hands.RelatedFolders(ctx); len(got) != 0 {
		t.Fatalf("denied add_related_folder modified related folders: %v", got)
	}
	if res.Text != "Refused." {
		t.Fatalf("res = %+v", res)
	}
	if len(conv.bodies) < 2 || !strings.Contains(conv.bodies[1], "the user said no") {
		t.Fatalf("refusal not fed back: %v", conv.bodies)
	}

	// Nil RequestPermission: must fail closed and not add the folder.
	convNil := &fakeConv{replies: []string{callLine, "Blocked."}}
	if _, err := Run(ctx, convNil, "compare sibling", Options{
		Protocol: true,
		Emit:     func(map[string]any) {},
	}); err != nil {
		t.Fatal(err)
	}
	if got := hands.RelatedFolders(ctx); len(got) != 0 {
		t.Fatalf("nil RequestPermission must not add related folder: %v", got)
	}

	// Approved by RequestPermission: must add the folder.
	convOK := &fakeConv{replies: []string{callLine, "Added."}}
	askedOK := 0
	if _, err := Run(ctx, convOK, "compare sibling", Options{
		Protocol: true,
		RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
			askedOK++
			return Permission{Allowed: true}
		},
		Emit: func(map[string]any) {},
	}); err != nil {
		t.Fatal(err)
	}
	if askedOK != 1 {
		t.Fatalf("askedOK = %d, want 1", askedOK)
	}
	if got := hands.RelatedFolders(ctx); len(got) != 1 {
		t.Fatalf("approved add_related_folder did not add folder: %v", got)
	}
}

type recordingRouter struct {
	calls []struct {
		name string
		args map[string]any
	}
}

func (r *recordingRouter) CallTool(_ context.Context, name string, args map[string]any) map[string]any {
	r.calls = append(r.calls, struct {
		name string
		args map[string]any
	}{name: name, args: args})
	return map[string]any{"ok": true, "routed": "fake-acp"}
}

func TestDoToolRouterConfinementGates(t *testing.T) {
	oldMode := hands.Mode
	hands.Mode = "safe"
	t.Cleanup(func() { hands.Mode = oldMode })

	ctx, dir := testCtx(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link.txt")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}

	router := &recordingRouter{}

	// Refused calls must return explicit ok=false without invoking router.
	refusedCases := []struct {
		name string
		args map[string]any
	}{
		{"read_file", map[string]any{"path": "../outside.txt"}},
		{"read_file", map[string]any{"path": outsideFile}},
		{"read_file", map[string]any{"path": "link.txt"}},
		{"write_file", map[string]any{"path": "../pwn.txt", "content": "x"}},
		{"write_file", map[string]any{"path": outsideFile, "content": "x"}},
		{"write_file", map[string]any{"path": "link.txt", "content": "x"}},
		{"run_command", map[string]any{"command": "go test ./..."}},
		{"run_command", map[string]any{"command": "rm -rf ."}},
		{"run_command", map[string]any{"command": "cat " + outsideFile}},
	}
	for _, tc := range refusedCases {
		res := doTool(ctx, router, tc.name, tc.args, nil, nil)
		if res == nil || res["ok"] != false {
			t.Fatalf("doTool(%s, %v) must refuse, got %v", tc.name, tc.args, res)
		}
	}
	if len(router.calls) != 0 {
		t.Fatalf("router was invoked for refused calls: %+v", router.calls)
	}

	// Valid in-workspace calls must route with canonical resolved paths.
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		realDir = dir
	}
	if res := doTool(ctx, router, "read_file", map[string]any{"path": "sub/../a.txt"}, nil, nil); res["ok"] != true {
		t.Fatalf("valid read_file failed: %v", res)
	}
	if res := doTool(ctx, router, "write_file", map[string]any{"path": "sub/../b.txt", "content": "ok"}, nil, nil); res["ok"] != true {
		t.Fatalf("valid write_file failed: %v", res)
	}
	if res := doTool(ctx, router, "run_command", map[string]any{"command": "ls -la"}, nil, nil); res["ok"] != true {
		t.Fatalf("valid run_command failed: %v", res)
	}
	if len(router.calls) != 3 {
		t.Fatalf("router calls = %d, want 3", len(router.calls))
	}
	if got := router.calls[0].args["path"]; got != filepath.Join(realDir, "a.txt") {
		t.Fatalf("routed read path = %v, want %q", got, filepath.Join(realDir, "a.txt"))
	}
	if got := router.calls[1].args["path"]; got != filepath.Join(realDir, "b.txt") {
		t.Fatalf("routed write path = %v, want %q", got, filepath.Join(realDir, "b.txt"))
	}
}
