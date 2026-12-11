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
