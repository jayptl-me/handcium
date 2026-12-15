package loop

import (
	"context"
	"errors"
	"fmt"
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

type scriptedReply struct {
	res turn.Result
	err error
}

type scriptedConv struct {
	turns  []scriptedReply
	bodies []string
}

func (s *scriptedConv) Ask(_ context.Context, text string, _ float64, progress func(string), _ func() bool) (turn.Result, error) {
	s.bodies = append(s.bodies, text)
	if len(s.turns) == 0 {
		return turn.Result{Outcome: "completed"}, nil
	}
	next := s.turns[0]
	s.turns = s.turns[1:]
	if progress != nil && next.err == nil && next.res.Outcome == "completed" {
		progress(next.res.Text)
	}
	return next.res, next.err
}

func TestParseUnicodeCaseLengthChange(t *testing.T) {
	// U+0250 'ɐ' is 2 bytes in UTF-8; strings.ToUpper("ɐ") is U+2C6F 'Ɐ' (3 bytes).
	// Previously, findTool applied the uppercased byte offset to the original string,
	// causing callAt to panic on slice bounds or skip a valid tool call.
	panicInput := strings.Repeat("ɐ", 6) + "TOOL"
	if got := Parse(panicInput); got != nil {
		t.Fatalf("Parse(%q) = %+v, want nil", panicInput, got)
	}
	if got := ParseAll(panicInput); len(got) != 0 {
		t.Fatalf("ParseAll(%q) = %+v, want empty", panicInput, got)
	}

	expandingInput := strings.Repeat("ɐ", 6) + `tool {"name": "read_file", "arguments": {"path": "a.txt"}}`
	call := Parse(expandingInput)
	if call == nil || call.Name != "read_file" || call.Arguments["path"] != "a.txt" {
		t.Fatalf("Parse(expanding UTF-8) = %+v, want read_file(a.txt)", call)
	}
	calls := ParseAll(expandingInput)
	if len(calls) != 1 || calls[0].Name != "read_file" || calls[0].Arguments["path"] != "a.txt" {
		t.Fatalf("ParseAll(expanding UTF-8) = %+v, want 1 read_file(a.txt)", calls)
	}

	// U+0131 'ı' is 2 bytes in UTF-8; strings.ToUpper("ı") is 'I' (1 byte).
	shrinkingInput := strings.Repeat("ı", 6) + `Tool {"name": "list_dir", "arguments": {"path": "."}}`
	call = Parse(shrinkingInput)
	if call == nil || call.Name != "list_dir" || call.Arguments["path"] != "." {
		t.Fatalf("Parse(shrinking UTF-8) = %+v, want list_dir(.)", call)
	}

	// Direct callAt bounds guard check.
	if c, end, ok := callAt("TOOL", 2); ok || c != nil || end != 0 {
		t.Fatalf("callAt out of bounds = (%+v, %d, %v), want (nil, 0, false)", c, end, ok)
	}
	if c, end, ok := callAt("TOOL", -1); ok || c != nil || end != 0 {
		t.Fatalf("callAt negative = (%+v, %d, %v), want (nil, 0, false)", c, end, ok)
	}
}

func TestRunMaxStepsPreservesMetadata(t *testing.T) {
	ctx, dir := testCtx(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Case 1: final Ask after exhausting steps completes -> Outcome "max_steps" keeps Source and Limit.
	convDone := &scriptedConv{turns: []scriptedReply{
		{res: turn.Result{Outcome: "completed", Text: `TOOL {"name": "read_file", "arguments": {"path": "a.txt"}}`, Source: "dom", Seconds: 1}},
		{res: turn.Result{Outcome: "completed", Text: "DONE\n\npartial summary", Source: "record", Seconds: 2, Limit: true}},
	}}
	res, err := Run(ctx, convDone, "read a.txt", Options{Steps: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "max_steps" || res.Text != "partial summary" || res.Source != "record" || !res.Limit || res.Steps != 1 {
		t.Fatalf("max_steps completed result = %+v, want outcome=max_steps text='partial summary' source=record limit=true steps=1", res)
	}

	// Case 2: final Ask after exhausting steps does not complete -> preserves Text, Source, and Limit.
	convErr := &scriptedConv{turns: []scriptedReply{
		{res: turn.Result{Outcome: "completed", Text: `TOOL {"name": "read_file", "arguments": {"path": "a.txt"}}`, Source: "dom", Seconds: 1}},
		{res: turn.Result{Outcome: "timeout", Text: "partial timeout text", Source: "page", Seconds: 3, Limit: true}},
	}}
	res, err = Run(ctx, convErr, "read a.txt", Options{Steps: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "timeout" || res.Text != "partial timeout text" || res.Source != "page" || !res.Limit || res.Steps != 1 {
		t.Fatalf("max_steps non-completed result = %+v, want outcome=timeout text='partial timeout text' source=page limit=true steps=1", res)
	}
}

func TestPlanEntriesNilAndCap(t *testing.T) {
	// nil items in []any must be skipped instead of formatted as "<nil>".
	entries := PlanEntries(map[string]any{
		"steps": []any{
			nil,
			map[string]any{"step": "first", "status": "in_progress"},
			nil,
			map[string]any{"content": "second", "status": "bogus"},
			"third",
			"",
		},
	})
	if len(entries) != 3 {
		t.Fatalf("len(entries) = %d, want 3: %+v", len(entries), entries)
	}
	if entries[0].Content != "first" || entries[0].Status != "in_progress" {
		t.Fatalf("entries[0] = %+v", entries[0])
	}
	if entries[1].Content != "second" || entries[1].Status != "pending" {
		t.Fatalf("entries[1] = %+v", entries[1])
	}
	if entries[2].Content != "third" || entries[2].Status != "pending" {
		t.Fatalf("entries[2] = %+v", entries[2])
	}

	// String plans must also be capped at 20 non-empty entries, ignoring blank lines.
	var lines []string
	lines = append(lines, "", "   ", "- ")
	for i := 1; i <= 25; i++ {
		lines = append(lines, "- item "+strings.Repeat("x", i))
	}
	strEntries := PlanEntries(map[string]any{"plan": strings.Join(lines, "\n")})
	if len(strEntries) != 20 {
		t.Fatalf("len(strEntries) = %d, want 20", len(strEntries))
	}
	if strEntries[0].Content != "item x" || strEntries[19].Content != "item "+strings.Repeat("x", 20) {
		t.Fatalf("strEntries bounds = (%+v, %+v)", strEntries[0], strEntries[19])
	}
}

type customLoopErr struct{ msg string }

func (e *customLoopErr) Error() string { return e.msg }

type funcRouter struct {
	fn func(ctx context.Context, name string, args map[string]any) map[string]any
}

func (f funcRouter) CallTool(ctx context.Context, name string, args map[string]any) map[string]any {
	return f.fn(ctx, name, args)
}

func TestHelpersCoverage(t *testing.T) {
	// sortedToolNames
	names := sortedToolNames()
	if len(names) != len(Tools) {
		t.Fatalf("len(sortedToolNames()) = %d, want %d", len(names), len(Tools))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("sortedToolNames not sorted at %d: %v", i, names)
		}
	}

	// KnownTool
	extra := []ExtraTool{{Name: "t3_sync", Params: []string{"b", "a"}}}
	if !KnownTool("read_file", nil) {
		t.Fatal("KnownTool must recognize built-in tool")
	}
	if !KnownTool("t3_sync", extra) {
		t.Fatal("KnownTool must recognize extra connector tool")
	}
	if KnownTool("nonexistent_tool", extra) {
		t.Fatal("KnownTool must reject unknown tool")
	}

	// ConnectorNote
	if got := ConnectorNote(nil); got != "" {
		t.Fatalf("ConnectorNote(nil) = %q, want empty", got)
	}
	if got := ConnectorNote([]ExtraTool{{Name: ""}}); got != "" {
		t.Fatalf("ConnectorNote(blank) = %q, want empty", got)
	}
	note := ConnectorNote([]ExtraTool{
		{Name: ""},
		{Name: "t3_sync", Params: []string{"z", "a"}},
		{Name: "t3_ping"},
	})
	if !strings.Contains(note, "t3_sync(a, z), t3_ping()") {
		t.Fatalf("ConnectorNote = %q, want sorted params and skipped blank name", note)
	}

	// ObservationMany (normal and truncated)
	obs := ObservationMany([]Pair{
		{Name: "read_file", Result: map[string]any{"ok": true, "text": "hello"}},
		{Name: "list_dir", Result: map[string]any{"ok": true, "entries": []string{"a.txt"}}},
	})
	if !strings.HasPrefix(obs, "RESULTS (2 tool calls, in order)\n") || !strings.Contains(obs, `"call": "read_file"`) {
		t.Fatalf("ObservationMany = %q", obs)
	}
	bigObs := ObservationMany([]Pair{
		{Name: "read_file", Result: map[string]any{"ok": true, "text": strings.Repeat("a", ObservationLimit+500)}},
	})
	if !strings.Contains(bigObs, fmt.Sprintf("[cut at %d characters; ask for less]", ObservationLimit)) {
		t.Fatalf("ObservationMany did not truncate large payload: len=%d", len(bigObs))
	}

	// errTypeName
	if got := errTypeName(errors.New("boom")); got != "Error" {
		t.Fatalf("errTypeName(errors.New) = %q, want Error", got)
	}
	if got := errTypeName(&customLoopErr{msg: "bad"}); got != "customLoopErr" {
		t.Fatalf("errTypeName(*customLoopErr) = %q, want customLoopErr", got)
	}

	// entriesToAny
	rawEntries := entriesToAny([]PlanEntry{
		{Content: "step 1", Priority: "medium", Status: "completed"},
	})
	if len(rawEntries) != 1 {
		t.Fatalf("len(entriesToAny) = %d, want 1", len(rawEntries))
	}
	m, ok := rawEntries[0].(map[string]any)
	if !ok || m["content"] != "step 1" || m["priority"] != "medium" || m["status"] != "completed" {
		t.Fatalf("entriesToAny[0] = %#v", rawEntries[0])
	}

	// nilIfAbsent
	if got := nilIfAbsent("abc", false); got != nil {
		t.Fatalf("nilIfAbsent(false) = %#v, want nil", got)
	}
	if got := nilIfAbsent("abc", true); got != "abc" {
		t.Fatalf("nilIfAbsent(true) = %#v, want abc", got)
	}

	// TitleFor, AskingText, RefusalNote
	if got := TitleFor("read_file", map[string]any{"path": "a.txt"}); got != "Read a.txt" {
		t.Fatalf("TitleFor = %q", got)
	}
	if got := TitleFor("read_file", map[string]any{}); got != "read_file" {
		t.Fatalf("TitleFor missing arg = %q, want read_file", got)
	}
	if got := TitleFor("custom_tool", map[string]any{}); got != "custom_tool" {
		t.Fatalf("TitleFor unknown = %q, want custom_tool", got)
	}
	if got := AskingText(map[string]any{}); !strings.Contains(got, "(no detail given)") {
		t.Fatalf("AskingText empty = %q", got)
	}
	if got := RefusalNote("read-only mode"); got != "read-only mode" {
		t.Fatalf("RefusalNote custom = %q", got)
	}
	if got := RefusalNote(""); got != "the user said no to this one" {
		t.Fatalf("RefusalNote default = %q", got)
	}
}

func TestOldTextOf(t *testing.T) {
	ctx, dir := testCtx(t)

	// Missing file returns ("", false).
	if text, ok := OldTextOf(ctx, "missing.txt"); ok || text != "" {
		t.Fatalf("OldTextOf(missing) = (%q, %v), want (\"\", false)", text, ok)
	}

	// Outside workspace returns ("", false).
	if text, ok := OldTextOf(ctx, "../outside.txt"); ok || text != "" {
		t.Fatalf("OldTextOf(outside) = (%q, %v), want (\"\", false)", text, ok)
	}

	// Existing file returns full text.
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, ok := OldTextOf(ctx, "small.txt"); !ok || text != "hello" {
		t.Fatalf("OldTextOf(small.txt) = (%q, %v), want (\"hello\", true)", text, ok)
	}

	// File exceeding 60,000 runes is truncated at 60,000 runes.
	big := strings.Repeat("é", 60_050)
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	text, ok := OldTextOf(ctx, "big.txt")
	if !ok || len([]rune(text)) != 60_000 {
		t.Fatalf("OldTextOf(big.txt) ok=%v runes=%d, want true and 60000", ok, len([]rune(text)))
	}
}

func TestDoToolPaths(t *testing.T) {
	ctx, _ := testCtx(t)

	// Panic recovery in router.
	panickingRouter := funcRouter{fn: func(context.Context, string, map[string]any) map[string]any {
		panic("router exploded")
	}}
	res := doTool(ctx, panickingRouter, "list_dir", map[string]any{"path": "."}, nil, nil)
	if res["ok"] != false || !strings.Contains(fmt.Sprint(res["error"]), "router exploded") {
		t.Fatalf("doTool panic recovery = %+v", res)
	}

	// Router returning nil falls through to extraCall.
	nilRouter := funcRouter{fn: func(context.Context, string, map[string]any) map[string]any { return nil }}
	extra := []ExtraTool{{Name: "t3_sync"}}
	res = doTool(ctx, nilRouter, "t3_sync", map[string]any{"x": 1}, extra, func(name string, args map[string]any) (string, error) {
		return "synced", nil
	})
	if res["ok"] != true || res["server"] != "t3" || res["text"] != "synced" {
		t.Fatalf("doTool extraCall ok = %+v", res)
	}

	// extraCall returning error formats errTypeName.
	res = doTool(ctx, nil, "t3_sync", map[string]any{}, extra, func(name string, args map[string]any) (string, error) {
		return "", &customLoopErr{msg: "connector down"}
	})
	if res["ok"] != false || res["tool"] != "t3_sync" || res["error"] != "customLoopErr: connector down" {
		t.Fatalf("doTool extraCall err = %+v", res)
	}

	// hands.CallTool unknown tool returns error map.
	res = doTool(ctx, nil, "no_such_hands_tool", map[string]any{}, nil, nil)
	if res["ok"] != false {
		t.Fatalf("doTool unknown hands tool = %+v", res)
	}
}

func TestRunErrorAndEdgePaths(t *testing.T) {
	// 1. Cancelled before first step via context.
	ctx, dir := testCtx(t)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	conv := &scriptedConv{}
	res, err := Run(cctx, conv, "hi", Options{})
	if err != nil || res.Outcome != "cancelled" || res.Steps != 0 {
		t.Fatalf("cancelled Run = (%+v, %v)", res, err)
	}

	// 2. conv.Ask returns error in main loop.
	askErr := errors.New("bridge disconnected")
	convErr := &scriptedConv{turns: []scriptedReply{{err: askErr}}}
	if _, err := Run(ctx, convErr, "hi", Options{}); !errors.Is(err, askErr) {
		t.Fatalf("Run main loop Ask error = %v, want %v", err, askErr)
	}

	// 3. Non-completed outcome in main loop passes through Text, Source, Limit.
	convTimeout := &scriptedConv{turns: []scriptedReply{
		{res: turn.Result{Outcome: "timeout", Text: "halfway", Source: "dom", Seconds: 5, Limit: true}},
	}}
	res, err = Run(ctx, convTimeout, "hi", Options{})
	if err != nil || res.Outcome != "timeout" || res.Text != "halfway" || res.Source != "dom" || !res.Limit {
		t.Fatalf("Run non-completed passthrough = (%+v, %v)", res, err)
	}

	// 4. conv.Ask error on max_steps final ask.
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	finalErr := errors.New("final ask failed")
	convFinalErr := &scriptedConv{turns: []scriptedReply{
		{res: turn.Result{Outcome: "completed", Text: `TOOL {"name": "read_file", "arguments": {"path": "f.txt"}}`}},
		{err: finalErr},
	}}
	if _, err := Run(ctx, convFinalErr, "hi", Options{Steps: 1}); !errors.Is(err, finalErr) {
		t.Fatalf("Run max_steps final Ask error = %v, want %v", err, finalErr)
	}

	// 5. ShouldStop triggers before max_steps final ask.
	stops := 0
	convStopBeforeFinal := &scriptedConv{turns: []scriptedReply{
		{res: turn.Result{Outcome: "completed", Text: `TOOL {"name": "read_file", "arguments": {"path": "f.txt"}}`}},
	}}
	res, err = Run(ctx, convStopBeforeFinal, "hi", Options{
		Steps: 1,
		ShouldStop: func() bool {
			stops++
			return stops > 1
		},
	})
	if err != nil || res.Outcome != "cancelled" || res.Steps != 1 {
		t.Fatalf("Run cancelled before final ask = (%+v, %v)", res, err)
	}

	// 6. Unknown tool, update_plan, approved write_file with diff, and MaxCallsPerRound cap.
	var updates []map[string]any
	manyCalls := strings.Join([]string{
		`TOOL {"name": "unknown_tool", "arguments": {}}`,
		`TOOL {"name": "update_plan", "arguments": {"steps": [{"step": "write f.txt", "status": "in_progress"}]}}`,
		`TOOL {"name": "write_file", "arguments": {"path": "f.txt", "content": "v2\n"}}`,
		`TOOL {"name": "read_file", "arguments": {"path": "f.txt"}}`,
		`TOOL {"name": "read_file", "arguments": {"path": "f.txt"}}`,
		`TOOL {"name": "read_file", "arguments": {"path": "f.txt"}}`,
		`TOOL {"name": "read_file", "arguments": {"path": "f.txt"}}`,
	}, "\n")
	convBatch := &scriptedConv{turns: []scriptedReply{
		{res: turn.Result{Outcome: "completed", Text: manyCalls, Source: "record"}},
		{res: turn.Result{Outcome: "completed", Text: "all done", Source: "record"}},
	}}
	res, err = Run(ctx, convBatch, "batch", Options{
		Emit: func(u map[string]any) { updates = append(updates, u) },
		RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
			return Permission{Allowed: true}
		},
	})
	if err != nil || res.Outcome != "completed" || res.Text != "all done" {
		t.Fatalf("Run batch = (%+v, %v)", res, err)
	}
	if len(convBatch.bodies) != 2 || !strings.Contains(convBatch.bodies[1], "RESULTS (7 tool calls, in order)") ||
		!strings.Contains(convBatch.bodies[1], "1 further calls in that message were not run") ||
		!strings.Contains(convBatch.bodies[1], "no such tool: unknown_tool") {
		t.Fatalf("batch observation = %q", convBatch.bodies)
	}
	sawPlan := false
	sawDiff := false
	for _, u := range updates {
		if u["sessionUpdate"] == "plan" {
			sawPlan = true
		}
		if content, ok := u["content"].([]any); ok && len(content) == 1 {
			if m, ok := content[0].(map[string]any); ok && m["type"] == "diff" && m["oldText"] == "v1\n" && m["newText"] == "v2\n" {
				sawDiff = true
			}
		}
	}
	if !sawPlan {
		t.Fatal("update_plan did not emit plan update")
	}
	if !sawDiff {
		t.Fatal("write_file did not emit diff content update")
	}
}
