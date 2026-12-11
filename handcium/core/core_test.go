package core

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Scratch dirs for every file-backed var; restored after each test.

func scratch(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldLog, oldState := PacingLogPath, PacingStatePath
	oldRec := RecoveriesDir
	PacingLogPath = filepath.Join(dir, "pacing.jsonl")
	PacingStatePath = filepath.Join(dir, "pacing.json")
	RecoveriesDir = filepath.Join(dir, "recoveries")
	t.Cleanup(func() {
		PacingLogPath, PacingStatePath = oldLog, oldState
		RecoveriesDir = oldRec
	})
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
	n := NewNative(fake, caps, "s1", "/work", nil)
	got := n.ReadFile("a.txt", 2, 1)
	if got == nil || got["content"] != "two" || got["total_lines"] != 3 || got["path"] != "/work/a.txt" {
		t.Fatalf("read routed: %v", got)
	}
	got = n.WriteFile("b.txt", "hello")
	if got == nil || got["ok"] != true || got["bytes"] != 5 {
		t.Fatalf("write routed: %v", got)
	}
	// Python counts str(content) bytes; Go counts bytes of the string.
	got = n.RunCommand("make tea", 5)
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
	blind := NewNative(fake, map[string]any{}, "s1", "/work", nil)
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
	}, caps, "s1", "/work", nil)
	if v := broken.ReadFile("a.txt", 1, 10); v != nil || broken.FellBack != 1 {
		t.Fatalf("broken read = %v fell=%d", v, broken.FellBack)
	}
}

var errFake = &fakeError{"refused"}

type fakeError struct{ s string }

func (e *fakeError) Error() string { return e.s }
