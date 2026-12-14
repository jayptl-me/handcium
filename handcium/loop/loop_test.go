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
	asked := 0
	res, err := Run(ctx, conv, "needs the box", Options{
		Protocol: true,
		RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
			asked++
			if name != "ask_t3" || kind != "other" {
				t.Fatalf("permission name/kind = %s/%s", name, kind)
			}
			return Permission{Allowed: true}
		},
		Emit: func(map[string]any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("asked = %d, want 1", asked)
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

func TestRunGatedToolsRequirePermission(t *testing.T) {
	if got := Tools["drop_related_folder"].Kind; got != "other" {
		t.Fatalf("drop_related_folder kind = %q, want other", got)
	}

	ctx, dir := testCtx(t)
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sibling := t.TempDir()

	gatedCalls := []struct {
		name string
		line string
	}{
		{"ask_t3", `TOOL {"name": "ask_t3", "arguments": {"what": "sync"}}`},
		{"notify_phone", `TOOL {"name": "notify_phone", "arguments": {"text": "ping"}}`},
		{"step_for_you", `TOOL {"name": "step_for_you", "arguments": {"command": "echo hi", "expect": "hi"}}`},
		{"step_done", `TOOL {"name": "step_done", "arguments": {"step_id": "20261211-060000-abcdef", "result": "ok"}}`},
		{"spawn_lane", `TOOL {"name": "spawn_lane", "arguments": {"task": "check logs"}}`},
		{"add_related_folder", `TOOL {"name": "add_related_folder", "arguments": {"path": "` + sibling + `", "why": "read"}}`},
		{"drop_related_folder", `TOOL {"name": "drop_related_folder", "arguments": {"path": "` + sibling + `"}}`},
		{"ext_mcp_tool", `TOOL {"name": "ext_mcp_tool", "arguments": {"action": "run"}}`},
	}

	extra := []ExtraTool{{Name: "ext_mcp_tool", Params: []string{"action"}}}
	for _, tc := range gatedCalls {
		t.Run(tc.name, func(t *testing.T) {
			extraCalled := false
			asked := 0
			conv := &fakeConv{replies: []string{tc.line, "Done."}}
			res, err := Run(ctx, conv, "run "+tc.name, Options{
				Protocol: true,
				Extra:    extra,
				ExtraCall: func(name string, args map[string]any) (string, error) {
					extraCalled = true
					return "ran", nil
				},
				RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
					asked++
					if name != tc.name {
						t.Fatalf("permission name = %q, want %q", name, tc.name)
					}
					return Permission{Allowed: false}
				},
				Emit: func(map[string]any) {},
			})
			if err != nil {
				t.Fatal(err)
			}
			if asked != 1 {
				t.Fatalf("%s: asked = %d, want 1", tc.name, asked)
			}
			if extraCalled {
				t.Fatalf("%s: denied external tool must not execute", tc.name)
			}
			if res.Outcome != "completed" || res.Text != "Done." {
				t.Fatalf("%s: res = %+v", tc.name, res)
			}
			if len(conv.bodies) < 2 || !strings.Contains(conv.bodies[1], "the user said no") {
				t.Fatalf("%s: refusal not fed back: %v", tc.name, conv.bodies)
			}
		})
	}

	// Pure read tools and update_plan must bypass RequestPermission.
	t.Run("read_and_update_plan_bypass_permission", func(t *testing.T) {
		asked := 0
		conv := &fakeConv{replies: []string{
			`TOOL {"name": "read_file", "arguments": {"path": "note.txt"}}`,
			`TOOL {"name": "update_plan", "arguments": {"steps": [{"step": "check", "status": "completed"}]}}`,
			"All good.",
		}}
		res, err := Run(ctx, conv, "read and plan", Options{
			Protocol: true,
			RequestPermission: func(callID, title, kind string, args map[string]any, name string) Permission {
				asked++
				return Permission{Allowed: false}
			},
			Emit: func(map[string]any) {},
		})
		if err != nil {
			t.Fatal(err)
		}
		if asked != 0 {
			t.Fatalf("read_file/update_plan triggered RequestPermission %d times, want 0", asked)
		}
		if res.Text != "All good." {
			t.Fatalf("res = %+v", res)
		}
	})
}

func TestRunNilRequestPermissionDeniesGatedTools(t *testing.T) {
	ctx, dir := testCtx(t)
	sibling := t.TempDir()

	gatedCalls := []struct {
		name string
		line string
	}{
		{"write_file", `TOOL {"name": "write_file", "arguments": {"path": "blocked.txt", "content": "nope"}}`},
		{"edit_file", `TOOL {"name": "edit_file", "arguments": {"path": "blocked.txt", "old": "a", "new": "b"}}`},
		{"run_command", `TOOL {"name": "run_command", "arguments": {"command": "echo hi"}}`},
		{"box", `TOOL {"name": "box", "arguments": {"name": "b", "command": "ls"}}`},
		{"ask_t3", `TOOL {"name": "ask_t3", "arguments": {"what": "sync"}}`},
		{"notify_phone", `TOOL {"name": "notify_phone", "arguments": {"text": "ping"}}`},
		{"step_for_you", `TOOL {"name": "step_for_you", "arguments": {"command": "echo hi", "expect": "hi"}}`},
		{"step_done", `TOOL {"name": "step_done", "arguments": {"step_id": "20261211-060000-abcdef", "result": "ok"}}`},
		{"spawn_lane", `TOOL {"name": "spawn_lane", "arguments": {"task": "side"}}`},
		{"add_related_folder", `TOOL {"name": "add_related_folder", "arguments": {"path": "` + sibling + `", "why": "read"}}`},
		{"drop_related_folder", `TOOL {"name": "drop_related_folder", "arguments": {"path": "` + sibling + `"}}`},
		{"ext_mcp_tool", `TOOL {"name": "ext_mcp_tool", "arguments": {"action": "run"}}`},
	}

	extra := []ExtraTool{{Name: "ext_mcp_tool", Params: []string{"action"}}}
	for _, tc := range gatedCalls {
		t.Run(tc.name, func(t *testing.T) {
			extraCalled := false
			conv := &fakeConv{replies: []string{tc.line, "Blocked."}}
			res, err := Run(ctx, conv, "try "+tc.name, Options{
				Protocol: true,
				Extra:    extra,
				ExtraCall: func(name string, args map[string]any) (string, error) {
					extraCalled = true
					return "should not run", nil
				},
				// RequestPermission intentionally nil: must fail closed.
				Emit: func(map[string]any) {},
			})
			if err != nil {
				t.Fatal(err)
			}
			if extraCalled {
				t.Fatalf("%s: nil RequestPermission must not invoke external tool", tc.name)
			}
			if res.Outcome != "completed" || res.Text != "Blocked." {
				t.Fatalf("%s: res = %+v", tc.name, res)
			}
			if len(conv.bodies) < 2 || !strings.Contains(conv.bodies[1], "the user said no") {
				t.Fatalf("%s: nil RequestPermission refusal not fed back: %v", tc.name, conv.bodies)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal("blocked.txt must not be created when RequestPermission is nil")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "requests")); len(entries) != 0 {
		t.Fatalf("ask_t3 must not write requests when RequestPermission is nil: %v", entries)
	}
}
