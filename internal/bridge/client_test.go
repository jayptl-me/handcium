package bridge

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

var (
	neverStarted = map[string]any{"ok": false, "error": "timeout waiting for extension",
		"started": false, "withdrawn": true}
	maybeRan = map[string]any{"ok": false, "error": "timeout waiting for extension",
		"started": true, "withdrawn": false}
	okAnswer = map[string]any{"ok": true, "result": map[string]any{"value": float64(1)}}
)

func runCall(t *testing.T, answers []map[string]any) (map[string]any, []map[string]any) {
	t.Helper()
	var calls []map[string]any
	post := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
		raw, _ := json.Marshal(payload)
		var copy map[string]any
		_ = json.Unmarshal(raw, &copy)
		calls = append(calls, copy)
		i := len(calls) - 1
		if i >= len(answers) {
			i = len(answers) - 1
		}
		return answers[i]
	}
	return Call(post, map[string]any{"type": "status"}, time.Second), calls
}

func TestNeverStartedIsSentAgain(t *testing.T) {
	res, calls := runCall(t, []map[string]any{neverStarted, okAnswer})
	if !sysutil.StrictBool(res["ok"]) || len(calls) != 2 {
		t.Fatalf("res=%v calls=%d", res, len(calls))
	}
	a, _ := json.Marshal(calls[0]["cmd"])
	b, _ := json.Marshal(calls[1]["cmd"])
	if string(a) != string(b) {
		t.Fatalf("second send is different work: %s vs %s", a, b)
	}
}

func TestMaybeRanIsNeverSentAgain(t *testing.T) {
	res, calls := runCall(t, []map[string]any{maybeRan, okAnswer})
	if sysutil.StrictBool(res["ok"]) || len(calls) != 1 {
		t.Fatalf("res=%v calls=%d, a command that may have run must not be re-sent", res, len(calls))
	}
}

func TestSuccessIsSentOnce(t *testing.T) {
	res, calls := runCall(t, []map[string]any{okAnswer})
	if !sysutil.StrictBool(res["ok"]) || len(calls) != 1 {
		t.Fatalf("res=%v calls=%d", res, len(calls))
	}
}

func TestTwoTimeoutsIsTwoSendsNotALoop(t *testing.T) {
	res, calls := runCall(t, []map[string]any{neverStarted, neverStarted})
	if sysutil.StrictBool(res["ok"]) || len(calls) != 2 {
		t.Fatalf("res=%v calls=%d, the retry is one, never a loop", res, len(calls))
	}
}

func TestNamedCallCannotFallBackOrReportPartialCleanupAsSuccess(t *testing.T) {
	calls := 0
	post := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
		calls++
		env, _ := payload["cmd"].(map[string]any)
		cmd, _ := env["command"].(map[string]any)
		if path != lease.ScopedPath || len(env) != 2 || env["type"] != lease.ScopedProtocol || cmd["agent"] != "one" {
			t.Fatal("named call escaped the scoped wire")
		}
		if calls == 1 {
			return neverStarted
		}
		return map[string]any{
			"ok": true, "scopedProtocol": lease.ScopedProtocol, "id": "test", "lease": 1,
			"result": map[string]any{
				"closed": []any{}, "detached": []any{}, "failedToDetach": []any{4}, "failedToClose": []any{},
			},
		}
	}
	if res := Call(post, map[string]any{"type": "release"}, time.Second); res["ok"] != false || calls != 0 {
		t.Fatal("anonymous cleanup reached the bridge")
	}
	if res := Call(post, map[string]any{"type": "status", "agent": "one"}, time.Second); res["ok"] != false || calls != 1 {
		t.Fatal("incompatible receipt replayed or reported as success")
	}
	if res := Call(post, map[string]any{"type": "release", "agent": "one"}, time.Second); res["ok"] != false ||
		res["result"] == nil || calls != 2 {
		t.Fatal("partial cleanup was retried, lost or reported as success")
	}
}
