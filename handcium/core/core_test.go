package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/handcium/hands"
)

// Scratch dirs for every file-backed var; restored after each test.

func scratch(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldLog, oldState := PacingLogPath, PacingStatePath
	oldRec := RecoveriesDir
	oldReq, oldHere := RequestsDir, HereDir
	oldLanes := LanesStatePath
	oldGame := GameDir
	oldOpen := OpenConversationFunc
	PacingLogPath = filepath.Join(dir, "pacing.jsonl")
	PacingStatePath = filepath.Join(dir, "pacing.json")
	RecoveriesDir = filepath.Join(dir, "recoveries")
	RequestsDir = filepath.Join(dir, "requests")
	HereDir = dir
	LanesStatePath = filepath.Join(dir, "state.json")
	GameDir = filepath.Join(dir, "game")
	OpenConversationFunc = nil
	t.Cleanup(func() {
		PacingLogPath, PacingStatePath = oldLog, oldState
		RecoveriesDir = oldRec
		RequestsDir, HereDir = oldReq, oldHere
		LanesStatePath = oldLanes
		GameDir = oldGame
		OpenConversationFunc = oldOpen
	})
	if err := os.MkdirAll(RequestsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(GameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPacingCountsAndCooldown(t *testing.T) {
	scratch(t)
	counts := Record("turn", "")
	if counts["hour"] != 1 || counts["day"] != 1 {
		t.Fatalf("counts after one record: %v", counts)
	}
	if counts["warn"] != nil {
		t.Fatalf("warn after one request: %v", counts["warn"])
	}
	// A claude record does not inflate the chatgpt pot (and vice versa).
	// No-site counts include every line, as Python's _recent(None) does.
	Record("turn", "claude")
	if got := Counts("chatgpt")["hour"]; got != 1 {
		t.Fatalf("chatgpt hour = %v want 1", got)
	}
	if got := Counts("")["hour"]; got != 2 {
		t.Fatalf("all-sites hour = %v want 2", got)
	}
	if got := Counts("claude")["hour"]; got != 1 {
		t.Fatalf("claude hour = %v want 1", got)
	}

	until, hit := NoteLimit("You have reached your usage limit. Try again in 2 hours.", "")
	if !hit {
		t.Fatal("limit text must hit")
	}
	now := float64(nowFunc().UnixNano()) / 1e9
	if until-now < 7100 || until-now > 7300 {
		t.Fatalf("cooldown wait = %v want ~7200", until-now)
	}
	if _, hit := NoteLimit("all quiet here", ""); hit {
		t.Fatal("quiet text must not start a cooldown")
	}
	blocked := Blocked("")
	if !strings.Contains(blocked, "being throttled") || !strings.Contains(blocked, "minute(s)") {
		t.Fatalf("blocked = %q", blocked)
	}
	// The chatgpt cooldown never refuses a claude turn.
	if got := Blocked("claude"); got != "" {
		t.Fatalf("claude blocked by chatgpt cooldown: %q", got)
	}
	// Site wording comes from the site table.
	if pats := PatternsFor("mistral"); len(pats) == 0 || pats[0] != `out of (?:messages|credits)` {
		t.Fatalf("mistral patterns = %v", pats)
	}
}

func TestPacingMinutes(t *testing.T) {
	scratch(t)
	until, hit := NoteLimit("rate limit — try again in 30 minutes", "")
	if !hit {
		t.Fatal("minutes text must hit")
	}
	now := float64(nowFunc().UnixNano()) / 1e9
	if until-now < 1700 || until-now > 1900 {
		t.Fatalf("wait = %v want ~1800", until-now)
	}
}

func TestStuckLifecycle(t *testing.T) {
	scratch(t)
	if got := Row("sess1")["status"]; got != "none" {
		t.Fatalf("fresh row = %v", got)
	}
	data := Note("sess1", "reload", true, "")
	if data["attempts"] != 1 || data["status"] != "recovering" {
		t.Fatalf("after note: %v", data)
	}
	Note("sess1", "cdp reload", false, "froze")
	data = GiveUp("sess1", "tab gone")
	if data["status"] != "stuck" || data["attempts"] != 2 {
		t.Fatalf("give up: %v", data)
	}
	text := Text(Row("sess1"))
	if !strings.HasPrefix(text, "STOPPED") || !strings.Contains(text, "reload") ||
		!strings.Contains(text, "tab gone") || !strings.Contains(text, "failed") {
		t.Fatalf("text = %q", text)
	}
	// Clear keeps a stuck row as done, with its reason still readable.
	Clear("sess1")
	data = Row("sess1")
	if data["status"] != "done" {
		t.Fatalf("after clear = %v want done kept", data["status"])
	}
	if Text(map[string]any{"status": "none"}) != "No recovery was needed." {
		t.Fatal("none text wrong")
	}
	// A non-stuck row is removed; the session name is sanitised.
	Note("a/b c", "reload", true, "")
	Clear("a/b c")
	if got := Row("a/b c")["status"]; got != "none" {
		t.Fatalf("cleared row = %v want none (file removed)", got)
	}
}

func TestCommands(t *testing.T) {
	name, rest, ok := Parse("  /Plan  do x ")
	if !ok || name != "/plan" || rest != "do x" {
		t.Fatalf("parse = %q %q %v", name, rest, ok)
	}
	if _, _, ok := Parse("hello"); ok {
		t.Fatal("plain text must not parse as a command")
	}
	if _, _, ok := Parse("/"); ok {
		t.Fatal("bare slash must not parse")
	}

	switched := ""
	got := HandleSlash("/read", HandleOptions{SwitchMode: func(m string) { switched = m }})
	if got == nil || switched != "read" || !strings.Contains(got.Reply, "Read only") {
		t.Fatalf("/read: %+v switched=%q", got, switched)
	}
	got = HandleSlash("/read later", HandleOptions{})
	if got == nil || !strings.Contains(got.Reply, "takes no arguments") {
		t.Fatalf("/read with args: %+v", got)
	}
	got = HandleSlash("/plan write the thing", HandleOptions{})
	if got == nil || !strings.HasPrefix(got.Prompt, "Produce a plan") ||
		!strings.HasSuffix(got.Prompt, "write the thing") {
		t.Fatalf("/plan: %+v", got)
	}
	got = HandleSlash("/plan", HandleOptions{})
	if got == nil || !strings.Contains(got.Reply, "tell me what to plan") {
		t.Fatalf("/plan empty: %+v", got)
	}
	goal := "ship it"
	got = HandleSlash("/goal", HandleOptions{GoalText: goal})
	if got == nil || !strings.Contains(got.Reply, "ship it") {
		t.Fatalf("/goal show: %+v", got)
	}
	set := "unset"
	got = HandleSlash("/goal clear", HandleOptions{GoalText: goal,
		SetGoal: func(g string) { set = g }})
	if got == nil || set != "" || !strings.Contains(got.Reply, "goal cleared") {
		t.Fatalf("/goal clear: %+v set=%q", got, set)
	}
	got = HandleSlash("/status", HandleOptions{
		StatusText: func() string { return "_(mode build)_" }, GoalText: "ship it"})
	if got == nil || !strings.Contains(got.Reply, "goal: ship it") {
		t.Fatalf("/status with goal: %+v", got)
	}
	got = HandleSlash("/help", HandleOptions{})
	if got == nil || !strings.Contains(got.Reply, "/plan") || !strings.Contains(got.Reply, "/compact") {
		t.Fatalf("/help: %+v", got)
	}
	got = HandleSlash("/compact", HandleOptions{})
	if got == nil || got.Action != "compact" {
		t.Fatalf("/compact: %+v", got)
	}
	// Unknown commands pass through to the brain untouched.
	if got := HandleSlash("/frobnicate x", HandleOptions{}); got != nil {
		t.Fatalf("unknown command handled locally: %+v", got)
	}
	if len(Available()) != 7 {
		t.Fatalf("available = %d want 7", len(Available()))
	}
}

func TestNativeRoutingAndFallback(t *testing.T) {
	calls := []string{}
	fake := func(method string, params map[string]any, limit time.Duration) (any, error) {
		calls = append(calls, method)
		switch method {
		case FSRead:
			return map[string]any{"content": "one\ntwo\nthree\n"}, nil
		case FSWrite:
			return map[string]any{"result": map[string]any{}}, nil
		case TermCreate:
			return map[string]any{"terminalId": "t1"}, nil
		case TermWait:
			return map[string]any{"exitCode": 0}, nil
		case TermOutput:
			return map[string]any{"output": "done\n", "truncated": false}, nil
		case TermRelease:
			return map[string]any{}, nil
		}
		return nil, nil
	}
	caps := map[string]any{
		"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
		"terminal": true,
	}
	workdir := t.TempDir()
	realWorkdir, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		realWorkdir = workdir
	}
	n := NewNative(fake, caps, "s1", workdir, nil)
	got := n.ReadFile("a.txt", 2, 1)
	if got == nil || got["content"] != "two" || got["total_lines"] != 3 || got["path"] != filepath.Join(realWorkdir, "a.txt") {
		t.Fatalf("read routed: %v", got)
	}
	got = n.WriteFile("b.txt", "hello")
	if got == nil || got["ok"] != true || got["bytes"] != 5 {
		t.Fatalf("write routed: %v", got)
	}
	// Python counts str(content) bytes; Go counts bytes of the string.
	got = n.RunCommand("echo tea", 5)
	if got == nil || got["ok"] != true || got["stdout"] != "done\n" || got["routed"] != "client terminal" {
		t.Fatalf("run routed: %v", got)
	}
	if n.Routed != 3 || n.FellBack != 0 {
		t.Fatalf("routed=%d fell=%d", n.Routed, n.FellBack)
	}
	if !strings.Contains(n.Summary(), "3 call(s) through the client") {
		t.Fatalf("summary = %q", n.Summary())
	}
	// Unknown tool passes through.
	if v := n.Call("search", map[string]any{}); v != nil {
		t.Fatalf("search must not route: %v", v)
	}

	// A client that cannot serve fs: nil, and no calls made.
	blind := NewNative(fake, map[string]any{}, "s1", workdir, nil)
	calls = nil
	if v := blind.ReadFile("a.txt", 1, 10); v != nil {
		t.Fatalf("blind read = %v want nil fallback", v)
	}
	if len(calls) != 0 {
		t.Fatalf("blind client was called: %v", calls)
	}
	// A client that errors: fell back, counted.
	broken := NewNative(func(string, map[string]any, time.Duration) (any, error) {
		return nil, errFake
	}, caps, "s1", workdir, nil)
	if v := broken.ReadFile("a.txt", 1, 10); v != nil || broken.FellBack != 1 {
		t.Fatalf("broken read = %v fell=%d", v, broken.FellBack)
	}
}

func decodeJSONPayload(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("json.Unmarshal(%q): %v", raw, err)
	}
	return v
}

func TestNativeJSONHandlingBugs(t *testing.T) {
	caps := map[string]any{
		"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
		"terminal": true,
	}
	workdir := t.TempDir()

	t.Run("readFile out-of-range startLine does not panic", func(t *testing.T) {
		n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
			return decodeJSONPayload(t, `{"content": "one\ntwo\nthree\n"}`), nil
		}, caps, "s1", workdir, nil)

		got := n.ReadFile("a.txt", 10, 5)
		if got == nil {
			t.Fatalf("expected routed result, got nil")
		}
		if got["ok"] != true || got["content"] != "" || got["lines"] != 0 || got["total_lines"] != 3 {
			t.Fatalf("out-of-range read = %v, want ok=true content=\"\" lines=0 total_lines=3", got)
		}
	})

	t.Run("readFile null content falls back instead of returning <nil>", func(t *testing.T) {
		n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
			return decodeJSONPayload(t, `{"content": null}`), nil
		}, caps, "s1", workdir, nil)

		got := n.ReadFile("a.txt", 1, 10)
		if got != nil {
			t.Fatalf("expected nil fallback for null content, got %v", got)
		}
		if n.FellBack != 1 || n.Routed != 0 {
			t.Fatalf("routed=%d fell=%d, want 0/1", n.Routed, n.FellBack)
		}
	})

	t.Run("writeFile null result succeeds without fallback", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{name: "envelope result null", raw: `{"result": null}`},
			{name: "unwrapped null", raw: `null`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
					return decodeJSONPayload(t, tc.raw), nil
				}, caps, "s1", workdir, nil)

				got := n.WriteFile("b.txt", "hello")
				if got == nil || got["ok"] != true || got["bytes"] != 5 {
					t.Fatalf("writeFile(%s) = %v, want ok=true bytes=5", tc.name, got)
				}
				if n.Routed != 1 || n.FellBack != 0 {
					t.Fatalf("routed=%d fell=%d, want 1/0", n.Routed, n.FellBack)
				}
			})
		}
	})

	t.Run("runCommand float64(0) exitCode reports ok=true", func(t *testing.T) {
		n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
			switch method {
			case TermCreate:
				return decodeJSONPayload(t, `{"terminalId": "t1"}`), nil
			case TermWait:
				return decodeJSONPayload(t, `{"exitCode": 0}`), nil
			case TermOutput:
				return decodeJSONPayload(t, `{"output": "ok\n", "truncated": false}`), nil
			case TermRelease:
				return decodeJSONPayload(t, `null`), nil
			}
			return nil, nil
		}, caps, "s1", workdir, nil)

		got := n.RunCommand("echo ok", 5)
		if got == nil || got["ok"] != true {
			t.Fatalf("runCommand float64(0) = %v, want ok=true", got)
		}
	})

	t.Run("intArg invalid string returns fallback and trims valid numeric strings", func(t *testing.T) {
		if got := intArg(map[string]any{"start_line": "abc"}, "start_line", 42); got != 42 {
			t.Fatalf("intArg invalid string = %d, want fallback 42", got)
		}
		if got := intArg(map[string]any{"start_line": ""}, "start_line", 42); got != 42 {
			t.Fatalf("intArg empty string = %d, want fallback 42", got)
		}
		if got := intArg(map[string]any{"start_line": " 12 "}, "start_line", 42); got != 12 {
			t.Fatalf("intArg padded string = %d, want 12", got)
		}
		if got := intArg(map[string]any{"start_line": int64(7)}, "start_line", 42); got != 7 {
			t.Fatalf("intArg int64 = %d, want 7", got)
		}
	})
}

func TestNativeCapabilitiesSummaryAndEdgeCases(t *testing.T) {
	// Capabilities extraction
	if got := Capabilities(nil); len(got) != 0 {
		t.Fatalf("Capabilities(nil) = %v, want empty map", got)
	}
	if got := Capabilities(map[string]any{"other": true}); len(got) != 0 {
		t.Fatalf("Capabilities(missing) = %v, want empty map", got)
	}
	if got := Capabilities(map[string]any{"clientCapabilities": "not-a-map"}); len(got) != 0 {
		t.Fatalf("Capabilities(non-map) = %v, want empty map", got)
	}
	wantCaps := map[string]any{"terminal": true, "fs": map[string]any{"readTextFile": true}}
	if got := Capabilities(map[string]any{"clientCapabilities": wantCaps}); got["terminal"] != true {
		t.Fatalf("Capabilities(valid) = %v, want terminal=true", got)
	}

	caps := map[string]any{
		"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
		"terminal": true,
	}
	workdir := t.TempDir()

	// Empty Summary and unknown Can family
	fresh := NewNative(nil, nil, "s1", workdir, nil)
	if fresh.Summary() != "" {
		t.Fatalf("fresh Summary() = %q, want empty", fresh.Summary())
	}
	if fresh.Can("unknown") {
		t.Fatal("Can(unknown) must be false")
	}

	// ask with nil Request logs and falls back for read, write, and runCommand
	var logs []string
	nilReq := NewNative(nil, caps, "s1", workdir, func(msg string) { logs = append(logs, msg) })
	if got := nilReq.ReadFile("a.txt", 1, 10); got != nil {
		t.Fatalf("nil Request ReadFile = %v, want nil", got)
	}
	if got := nilReq.WriteFile("a.txt", "hi"); got != nil {
		t.Fatalf("nil Request WriteFile = %v, want nil", got)
	}
	if got := nilReq.RunCommand("echo hi", 5); got != nil {
		t.Fatalf("nil Request RunCommand = %v, want nil", got)
	}
	if nilReq.FellBack != 3 || len(logs) != 3 {
		t.Fatalf("nil Request fell=%d logs=%v, want 3/3", nilReq.FellBack, logs)
	}
	if !strings.Contains(nilReq.Summary(), "0 call(s) through the client, 3 fell back") {
		t.Fatalf("nilReq Summary = %q", nilReq.Summary())
	}

	// ask with JSON-RPC error object falls back
	rpcErr := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
		return decodeJSONPayload(t, `{"error": {"code": -32000, "message": "denied"}}`), nil
	}, caps, "s1", workdir, nil)
	if got := rpcErr.WriteFile("a.txt", "hi"); got != nil || rpcErr.FellBack != 1 {
		t.Fatalf("rpc error WriteFile = %v fell=%d, want nil/1", got, rpcErr.FellBack)
	}
	if got := rpcErr.ReadFile("a.txt", 1, 5); got != nil || rpcErr.FellBack != 2 {
		t.Fatalf("rpc error ReadFile = %v fell=%d, want nil/2", got, rpcErr.FellBack)
	}

	// readFile edge cases: empty file, negative startLine, non-string content, non-map payload
	t.Run("readFile empty file and negative startLine", func(t *testing.T) {
		n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
			return decodeJSONPayload(t, `{"content": ""}`), nil
		}, caps, "s1", workdir, nil)
		got := n.ReadFile("empty.txt", -5, 10)
		if got == nil || got["ok"] != true || got["content"] != "" || got["lines"] != 0 || got["total_lines"] != 0 || got["start_line"] != 1 {
			t.Fatalf("empty file read = %v", got)
		}
	})

	t.Run("readFile non-string content and non-map payload fall back", func(t *testing.T) {
		for _, raw := range []string{`{"content": 123}`, `"plain-string"`} {
			n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
				return decodeJSONPayload(t, raw), nil
			}, caps, "s1", workdir, nil)
			if got := n.ReadFile("a.txt", 1, 10); got != nil || n.FellBack != 1 {
				t.Fatalf("readFile(%s) = %v fell=%d, want nil/1", raw, got, n.FellBack)
			}
		}
	})

	// runCommand edge cases: non-zero exitCode, nil exitCode, int64(0), non-map TermOutput
	t.Run("runCommand exit codes and non-map output", func(t *testing.T) {
		cases := []struct {
			name     string
			waitResp any
			wantOK   bool
		}{
			{name: "float64 non-zero", waitResp: decodeJSONPayload(t, `{"exitCode": 2}`), wantOK: false},
			{name: "nil exitCode", waitResp: decodeJSONPayload(t, `{"exitCode": null}`), wantOK: false},
			{name: "int64 zero", waitResp: map[string]any{"exitCode": int64(0)}, wantOK: true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
					switch method {
					case TermCreate:
						return decodeJSONPayload(t, `{"terminalId": "t1"}`), nil
					case TermWait:
						return tc.waitResp, nil
					case TermOutput:
						return decodeJSONPayload(t, `{"output": "out", "truncated": true}`), nil
					case TermRelease:
						return decodeJSONPayload(t, `null`), nil
					}
					return nil, nil
				}, caps, "s1", workdir, nil)
				got := n.RunCommand("echo hi", 5)
				if got == nil || got["ok"] != tc.wantOK || got["truncated"] != true {
					t.Fatalf("runCommand(%s) = %v, want ok=%v", tc.name, got, tc.wantOK)
				}
			})
		}

		// Non-map TermOutput falls back
		n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
			switch method {
			case TermCreate:
				return decodeJSONPayload(t, `{"terminalId": "t1"}`), nil
			case TermWait:
				return decodeJSONPayload(t, `{"exitCode": 0}`), nil
			case TermOutput:
				return decodeJSONPayload(t, `"not-a-map"`), nil
			case TermRelease:
				return decodeJSONPayload(t, `null`), nil
			}
			return nil, nil
		}, caps, "s1", workdir, nil)
		if got := n.RunCommand("echo hi", 5); got != nil || n.FellBack != 1 {
			t.Fatalf("non-map TermOutput = %v fell=%d, want nil/1", got, n.FellBack)
		}
	})

	// CallContext routing for read_file, write_file, run_command, nil args, unknown tool
	t.Run("CallContext routes all tools and handles nil args", func(t *testing.T) {
		n := NewNative(func(method string, params map[string]any, limit time.Duration) (any, error) {
			switch method {
			case FSRead:
				return decodeJSONPayload(t, `{"content": "l1\nl2\nl3\n"}`), nil
			case FSWrite:
				return decodeJSONPayload(t, `{"result": null}`), nil
			case TermCreate:
				return decodeJSONPayload(t, `{"terminalId": "t1"}`), nil
			case TermWait:
				return decodeJSONPayload(t, `{"exitCode": 0}`), nil
			case TermOutput:
				return decodeJSONPayload(t, `{"output": "ok\n", "truncated": false}`), nil
			case TermRelease:
				return decodeJSONPayload(t, `null`), nil
			}
			return nil, nil
		}, caps, "s1", workdir, nil)
		hctx := hands.WithContext(context.Background(), workdir, "s1")

		gotRead := n.CallContext(hctx, "read_file", map[string]any{
			"path": "a.txt", "start_line": " 2 ", "max_lines": "bad",
		})
		if gotRead == nil || gotRead["ok"] != true || gotRead["content"] != "l2\nl3" || gotRead["start_line"] != 2 {
			t.Fatalf("CallContext read_file = %v", gotRead)
		}
		gotWrite := n.CallContext(hctx, "write_file", map[string]any{"path": "b.txt", "content": "abc"})
		if gotWrite == nil || gotWrite["ok"] != true || gotWrite["bytes"] != 3 {
			t.Fatalf("CallContext write_file = %v", gotWrite)
		}
		gotRun := n.CallContext(hctx, "run_command", map[string]any{"command": "echo ok", "timeout_s": float64(15)})
		if gotRun == nil || gotRun["ok"] != true || gotRun["stdout"] != "ok\n" {
			t.Fatalf("CallContext run_command = %v", gotRun)
		}
		if got := n.CallContext(hctx, "unknown_tool", nil); got != nil {
			t.Fatalf("CallContext unknown = %v, want nil", got)
		}
		// Nil arguments map does not panic and applies defaults
		gotNilArgs := n.CallContext(hctx, "read_file", nil)
		if gotNilArgs == nil || gotNilArgs["ok"] != true || gotNilArgs["start_line"] != 1 {
			t.Fatalf("CallContext nil args read_file = %v, want ok=true start_line=1", gotNilArgs)
		}
	})
}

func TestNativeConfinementGates(t *testing.T) {
	oldMode := hands.Mode
	hands.Mode = "safe"
	t.Cleanup(func() { hands.Mode = oldMode })

	workdir := t.TempDir()
	outsideDir := t.TempDir()
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(workdir, "state.json"))
	t.Setenv("HANDCIUM_RELATED_PATH", filepath.Join(workdir, "related.json"))

	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(workdir, "escape.txt")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}

	calls := []string{}
	var lastParams map[string]any
	fake := func(method string, params map[string]any, limit time.Duration) (any, error) {
		calls = append(calls, method)
		lastParams = params
		switch method {
		case FSRead:
			return map[string]any{"content": "ok\n"}, nil
		case FSWrite:
			return map[string]any{"result": map[string]any{}}, nil
		case TermCreate:
			return map[string]any{"terminalId": "t1"}, nil
		case TermWait:
			return map[string]any{"exitCode": 0}, nil
		case TermOutput:
			return map[string]any{"output": "ok\n", "truncated": false}, nil
		case TermRelease:
			return map[string]any{}, nil
		}
		return nil, nil
	}
	caps := map[string]any{
		"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
		"terminal": true,
	}
	n := NewNative(fake, caps, "s-confine", workdir, nil)

	// Outside reads (relative, absolute, symlink) must fail closed without invoking client.
	for _, p := range []string{"../secret.txt", outsideFile, "escape.txt"} {
		res := n.ReadFile(p, 1, 10)
		if res == nil || res["ok"] != false {
			t.Fatalf("ReadFile(%q) must refuse, got %v", p, res)
		}
	}
	// Outside writes (relative, absolute, symlink) must fail closed without invoking client.
	for _, p := range []string{"../pwn.txt", outsideFile, "escape.txt"} {
		res := n.WriteFile(p, "bad")
		if res == nil || res["ok"] != false {
			t.Fatalf("WriteFile(%q) must refuse, got %v", p, res)
		}
	}
	// Mac build commands and mode-blocked commands must fail closed without invoking client.
	for _, cmd := range []string{"go test ./...", "make all", "rm -rf .", "cat " + outsideFile} {
		res := n.RunCommand(cmd, 5)
		if res == nil || res["ok"] != false || res["blocked"] != true {
			t.Fatalf("RunCommand(%q) must refuse, got %v", cmd, res)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("client request hook was called for refused operations: %v", calls)
	}

	// Approved related folder: readable via CallContext, still not writable.
	hctx := hands.WithContext(context.Background(), workdir, "s-confine")
	if addRes := hands.AddRelatedFolder(hctx, outsideDir, "compare"); addRes["ok"] != true {
		t.Fatalf("AddRelatedFolder = %v", addRes)
	}
	readRes := n.CallContext(hctx, "read_file", map[string]any{"path": outsideFile})
	if readRes == nil || readRes["ok"] != true {
		t.Fatalf("approved related read failed: %v", readRes)
	}
	realOutsideFile, _ := filepath.EvalSymlinks(outsideFile)
	if lastParams["path"] != realOutsideFile {
		t.Fatalf("forwarded path = %v, want canonical %q", lastParams["path"], realOutsideFile)
	}
	calls = nil
	writeRes := n.CallContext(hctx, "write_file", map[string]any{"path": outsideFile, "content": "nope"})
	if writeRes == nil || writeRes["ok"] != false {
		t.Fatalf("related folder write must refuse: %v", writeRes)
	}
	if len(calls) != 0 {
		t.Fatalf("client request hook was called for related-folder write: %v", calls)
	}
}

var errFake = &fakeError{"refused"}

type fakeError struct{ s string }

func (e *fakeError) Error() string { return e.s }

func TestBuildGuard(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "background.js")
	if err := os.WriteFile(good, []byte("const BUILD = '2026-12-09-test';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := BuildOnDisk(good); got != "2026-12-09-test" {
		t.Fatalf("on disk = %q", got)
	}
	ok, detail := BuildCheck("2026-12-09-test", "", good)
	if !ok || detail != "2026-12-09-test" {
		t.Fatalf("match: %v %q", ok, detail)
	}
	ok, detail = BuildCheck("2026-12-03-stale", "", good)
	if ok || !strings.Contains(detail, "reload the extension") {
		t.Fatalf("stale: %v %q", ok, detail)
	}
	ok, detail = BuildCheck("", "", good)
	if ok || !strings.Contains(detail, "answered no build") {
		t.Fatalf("empty live: %v %q", ok, detail)
	}
	ok, _ = BuildCheck("2026-12-09-test", "2026-12-09-named", good)
	if ok {
		t.Fatal("named mismatch must fail")
	}
	if got := BuildOnDisk(filepath.Join(dir, "missing.js")); got != "" {
		t.Fatalf("missing file = %q want empty", got)
	}
	ok, detail = BuildCheck("anything", "", filepath.Join(dir, "missing.js"))
	if ok || !strings.Contains(detail, "nothing can be proved") {
		t.Fatalf("unreadable: %v %q", ok, detail)
	}
}

func TestStatusPieces(t *testing.T) {
	dir := scratch(t)
	// ago rendering
	if Ago(30) != "30s ago" || Ago(300) != "5m ago" || Ago(7200) != "2.0h ago" {
		t.Fatalf("ago: %q %q %q", Ago(30), Ago(300), Ago(7200))
	}
	// answered-by-content mapping
	ledger := "| 2026-12-01 10:00 | outgoing-a.md | 42 chars | sha256 abc | answers req-1.json |\nnoise\n"
	if err := os.WriteFile(filepath.Join(RequestsDir, "OUTGOING.md"), []byte(ledger), 0o644); err != nil {
		t.Fatal(err)
	}
	rows := AnsweredRequests()
	if rows["req-1.json"] != "outgoing-a.md" {
		t.Fatalf("answered = %v", rows)
	}
	// verdict branches
	if got := StatusVerdict(10, 100, 50, "outgoing-a.md", true); !strings.HasPrefix(got, "WORKING — it has written since our reply") {
		t.Fatalf("working-after-reply = %q", got)
	}
	if got := StatusVerdict(5000, 100, 50, "outgoing-a.md", true); !strings.HasPrefix(got, "WAITING ON IT") {
		t.Fatalf("waiting-on-it = %q", got)
	}
	if got := StatusVerdict(5000, 5000, 5000, "", true); !strings.HasPrefix(got, "IDLE") {
		t.Fatalf("idle = %q", got)
	}
	if got := StatusVerdict(10, 100, 5000, "", true); !strings.HasPrefix(got, "WORKING — it has written since its last request") {
		t.Fatalf("working = %q", got)
	}
	if got := StatusVerdict(100, 10, 5000, "", true); !strings.HasPrefix(got, "WAITING ON US") {
		t.Fatalf("waiting-on-us = %q", got)
	}
	// report runs against the scratch dirs without panicking
	_ = dir
	report := StatusReport(false)
	if !strings.Contains(report, "IDLE") && !strings.Contains(report, "WORKING") &&
		!strings.Contains(report, "WAITING") {
		t.Fatalf("report = %q", report)
	}
}

func TestSayArchivesAndRefuses(t *testing.T) {
	dir := scratch(t)
	if err := os.WriteFile(filepath.Join(RequestsDir, "req-1.json"), []byte(`{"what":"help"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	msgPath := filepath.Join(dir, "encounter.md")
	if err := os.WriteFile(msgPath, []byte("the answer is 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if code := SayMain([]string{msgPath, "--answers", "req-1.json"}, &out); code != 0 {
		t.Fatalf("say code=%d out=%q", code, out.String())
	}
	if !strings.Contains(out.String(), "ARCHIVED, not delivered") {
		t.Fatalf("say out = %q", out.String())
	}
	dst := filepath.Join(RequestsDir, "outgoing-encounter.md")
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("archive missing: %v", err)
	}
	ledger, _ := os.ReadFile(filepath.Join(RequestsDir, "OUTGOING.md"))
	if !strings.Contains(string(ledger), "answers req-1.json") ||
		!strings.Contains(string(ledger), "outgoing-encounter.md") {
		t.Fatalf("ledger = %q", ledger)
	}
	// Refusals: no --answers, unknown request, missing file.
	out.Reset()
	if code := SayMain([]string{msgPath}, &out); code != 1 || !strings.Contains(out.String(), "REFUSED no --answers") {
		t.Fatalf("no-answers refusal: code=%d out=%q", code, out.String())
	}
	out.Reset()
	if code := SayMain([]string{msgPath, "--answers", "ghost.json"}, &out); code != 1 {
		t.Fatalf("ghost refusal: code=%d out=%q", code, out.String())
	}
	if got := NewestRequestName(); got != "req-1.json" {
		t.Fatalf("newest request name = %q", got)
	}
}

func TestNotifyScrubAndDryRun(t *testing.T) {
	secretShape := "1234567890:" + strings.Repeat("A", 35)
	if got := Scrub("link https://api.telegram.org/bot" + secretShape + "/sendMessage end"); strings.Contains(got, secretShape) {
		t.Fatalf("scrub leaked: %q", got)
	}
	t.Setenv("TELEGRAM_BOT_TOKEN", "111:222")
	t.Setenv("TELEGRAM_HOME_CHANNEL", "424242")
	t.Setenv("TELEGRAM_HOME_CHANNEL_THREAD_ID", "")
	if ready := Ready(); !ready.OK || !ready.HasToken || !ready.HasChat {
		t.Fatalf("ready = %+v", ready)
	}
	res := Send("  done: green  ", SendOptions{DryRun: true})
	if !res.OK || res.Sent || !res.DryRun || res.WouldSend != "done: green" || res.Chat != "424242" {
		t.Fatalf("dry run = %+v", res)
	}
	if res.Error != "" {
		t.Fatalf("dry run error = %q", res.Error)
	}
	res = Send("   ", SendOptions{DryRun: true})
	if res.OK || !strings.Contains(res.Error, "nothing to say") {
		t.Fatalf("empty send = %+v", res)
	}
	if got := Link("@somebot"); got != "https://t.me/somebot" {
		t.Fatalf("link = %q", got)
	}
}

type fakeConv struct{ answer string }

func (f *fakeConv) Ask(text string, limitS float64) (map[string]any, error) {
	return map[string]any{"text": f.answer, "outcome": "record", "source": "page"}, nil
}
func (f *fakeConv) Close() error { return nil }
func (f *fakeConv) TabID() any   { return 42 }

func TestLaneLifecycle(t *testing.T) {
	scratch(t)
	OpenConversationFunc = func(siteID, sessionID string) (Conversation, error) {
		if siteID != "chatgpt" {
			t.Fatalf("opener site = %q", siteID)
		}
		if !strings.HasPrefix(sessionID, "lane_") {
			t.Fatalf("opener session = %q", sessionID)
		}
		return &fakeConv{answer: "the answer is 7\nsecond line"}, nil
	}
	if got := Spawn("   ", "", ""); got["ok"] != false {
		t.Fatalf("empty spawn = %v", got)
	}
	started := Spawn("what is seven?", "", "math")
	if started["ok"] != true {
		t.Fatalf("spawn = %v", started)
	}
	laneID, _ := started["lane"].(string)
	waited := LaneWait(laneID, 10)
	if waited["ok"] != true || waited["status"] != "done" {
		t.Fatalf("wait = %v", waited)
	}
	read := LaneRead(laneID)
	if read["ok"] != true || !strings.Contains(read["answer"].(string), "the answer is 7") {
		t.Fatalf("read = %v", read)
	}
	list := LanesList()
	if list["running"] != 0 || list["cap"] != MaxLanes {
		t.Fatalf("list = %v", list)
	}
	lanes, _ := list["lanes"].([]map[string]any)
	if len(lanes) != 1 || lanes[0]["line"] != "the answer is 7" {
		t.Fatalf("list lanes = %v", list["lanes"])
	}
	if got := LaneRead("lane_nope"); got["ok"] != false {
		t.Fatalf("missing lane read = %v", got)
	}
}
