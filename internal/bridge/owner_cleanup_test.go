package bridge

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
)

func (f *fixture) scopedAck(t *testing.T, cmd map[string]any) (int, map[string]any) {
	t.Helper()
	return f.post(t, "/ack", map[string]any{
		"id": cmd["id"], "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol,
	})
}

func TestScopedRouteNeverDowngrades(t *testing.T) {
	f := newFixture(t, time.Second, time.Second)
	f.srv.anonPollAt = time.Now() // an older extension, polling without a worker id
	release := map[string]any{"type": "release", "agent": "one"}
	envelope := lease.ScopedCommand(release)
	body := map[string]any{"cmd": envelope, "timeout": 0.1}
	if code, _, _ := f.postErr(lease.ScopedPath, body, ""); code != http.StatusForbidden {
		t.Fatal("scoped commands require the existing token")
	}
	if code, _ := f.post(t, lease.ScopedPath+"/extra", body); code != http.StatusNotFound {
		t.Fatal("accepted an inexact scoped route")
	}
	for _, cmd := range []map[string]any{
		release, envelope, {"type": "attach", "agent": "one", "tabId": 4, "requireOwner": true},
		{"type": "handcium.scoped.v2", "tabId": 4}, {"type": "status", "command": release},
		{"type": "detach"}, {"type": "tidy_windows"}, {"type": "close_tab"}, {"type": "close_window"},
		{"type": "batch", "cmds": []any{map[string]any{"type": "batch", "cmds": []any{release}}}},
	} {
		code, got := f.post(t, "/request", map[string]any{"cmd": cmd, "timeout": 0.1})
		if code != http.StatusConflict || got["code"] != "ERR_SCOPED_CAPABILITY" {
			t.Fatal("legacy route accepted a scoped operation")
		}
	}
	for _, cmd := range []map[string]any{
		release, {"type": lease.ScopedProtocol, "command": release, "tabId": 1},
		lease.ScopedCommand(map[string]any{"type": "attach", "agent": "recovered"}),
		lease.ScopedCommand(map[string]any{"type": "release", "agent": "one", "id": "mine"}),
		lease.ScopedCommand(map[string]any{"type": "release", "agent": "one", "lease": 1}),
	} {
		if code, _ := f.post(t, lease.ScopedPath, map[string]any{"cmd": cmd, "timeout": 0.1}); code != http.StatusBadRequest {
			t.Fatal("invalid scoped envelope was dispatched")
		}
	}
	if len(f.srv.QueueSnapshot()) != 0 || len(f.srv.LeasesSnapshot()) != 0 {
		t.Fatal("refusal must not enqueue work or renew a lease")
	}
	if _, got := f.post(t, lease.ScopedPath, body); got["code"] != "ERR_SCOPED_CAPABILITY" ||
		got["started"] != false || got["withdrawn"] != true || len(f.srv.QueueSnapshot()) != 0 {
		t.Fatal("without a compatible worker the request must be withdrawn")
	}
}

func TestScopedPollerProofAndFencing(t *testing.T) {
	f := newFixture(t, 5*time.Second, time.Second)
	cid := f.srv.Enqueue(lease.ScopedCommand(map[string]any{
		"type": "attach", "agent": "one", "requireOwner": true, "tabId": 42,
	}))
	for _, path := range []string{"/cmd", "/cmd?ack=1", "/cmd?scoped=1", "/cmd?ack=1&scoped=10"} {
		other := f.srv.Enqueue(map[string]any{"type": "status"})
		code, raw := f.get(path, testToken)
		if code != http.StatusOK || raw["id"] != other || raw["command"] != nil {
			t.Fatal("legacy poll must skip scoped commands without blocking unrelated work")
		}
		if raw["lease"] != nil {
			f.ack(other, raw["lease"])
		}
		f.post(t, "/result", map[string]any{"id": other, "ok": true})
	}
	const poll = "/cmd?ack=1&scoped=1"
	code, first := f.get(poll, testToken)
	if code != http.StatusOK || len(first) != 4 || first["id"] != cid || first["type"] != lease.ScopedProtocol ||
		first["lease"] == nil || first["command"] == nil {
		t.Fatal("scoped envelope must not expose a top-level agent or target")
	}
	if code, _ := f.ack(cid, first["lease"]); code != http.StatusConflict {
		t.Fatal("legacy ACK was allowed to start scoped work")
	}
	if _, requeued := f.srv.requeueOne(cid, time.Now().Add(10*time.Second)); !requeued {
		t.Fatal("unacknowledged command should be available to a new lease")
	}
	_, current := f.get(poll, testToken)
	if current["id"] != cid || current["lease"] == first["lease"] {
		t.Fatal("redelivery must carry a fresh lease")
	}
	if code, _ := f.scopedAck(t, first); code != http.StatusConflict {
		t.Fatal("stale scoped ACK accepted")
	}
	result := map[string]any{
		"id": cid, "lease": current["lease"], "scopedProtocol": lease.ScopedProtocol,
		"ok": true, "result": map[string]any{"tabId": 42, "ownerVerified": true},
	}
	if code, _ := f.post(t, "/result", result); code != http.StatusConflict {
		t.Fatal("unacknowledged result accepted")
	}
	code, reply := f.scopedAck(t, current)
	if code != http.StatusOK || reply["ok"] != true || reply["id"] != cid || reply["lease"] != current["lease"] ||
		reply["scopedProtocol"] != lease.ScopedProtocol {
		t.Fatal("scoped ACK lacks identity proof")
	}
	for _, bad := range []map[string]any{
		{"id": cid, "lease": first["lease"], "ok": true, "result": result["result"], "scopedProtocol": lease.ScopedProtocol},
		{"id": cid, "lease": current["lease"], "ok": true, "result": result["result"]},
		{"id": cid, "ok": true, "result": result["result"], "scopedProtocol": lease.ScopedProtocol},
		{"id": cid, "lease": current["lease"], "ok": true, "scopedProtocol": lease.ScopedProtocol},
		{"id": cid, "lease": current["lease"], "ok": true, "scopedProtocol": lease.ScopedProtocol,
			"result": result["result"], "error": "contradictory receipt"},
	} {
		if code, _ := f.post(t, "/result", bad); code != http.StatusConflict {
			t.Fatal("stale or unversioned result was accepted")
		}
	}
	if code, _ := f.post(t, "/result", result); code != http.StatusOK {
		t.Fatal("valid result refused")
	}
	if code, _ := f.post(t, "/result", result); code != http.StatusConflict {
		t.Fatal("duplicate result accepted")
	}
	if got := f.srv.WaitResult(cid, time.Second); got["ok"] != true || got["scopedProtocol"] != lease.ScopedProtocol {
		t.Fatal("confirmed result was lost")
	}
}

// This exercises the actual HTTP bridge with a synthetic poller, not Dia.
// Finish A and release it while B is outstanding, then use B again. No
// assertion here assumes actual simultaneous rendering or separate profiles.
func TestScopedOwnersOverlapAndOnlyExitingLeaseEnds(t *testing.T) {
	f := newFixture(t, 3*time.Second, time.Second)
	f.srv.anonPollAt = time.Now() // an older extension, polling without a worker id
	start := func(owner, kind string, tab int) <-chan map[string]any {
		op := map[string]any{"type": kind, "agent": owner}
		if kind == "eval" {
			op["requireOwner"], op["tabId"], op["expression"] = true, tab, "1"
		}
		done := make(chan map[string]any, 1)
		go func() {
			_, reply := f.postErr2(lease.ScopedPath, map[string]any{"cmd": lease.ScopedCommand(op), "timeout": 5})
			done <- reply
		}()
		return done
	}
	take := func(owner, kind string, tab int) map[string]any {
		t.Helper()
		code, cmd := f.get("/cmd?ack=1&scoped=1", testToken)
		op, _ := cmd["command"].(map[string]any)
		if code != http.StatusOK || op["agent"] != owner || op["type"] != kind ||
			(tab != 0 && (op["tabId"] != float64(tab) || op["requireOwner"] != true)) ||
			(tab == 0 && op["tabId"] != nil) {
			t.Fatal("overlapping commands lost their own agent or tab")
		}
		if code, _ := f.scopedAck(t, cmd); code != http.StatusOK {
			t.Fatal("overlap ACK refused")
		}
		return cmd
	}
	finish := func(cmd map[string]any, done <-chan map[string]any, result map[string]any) {
		t.Helper()
		if code, _ := f.post(t, "/result", map[string]any{
			"id": cmd["id"], "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol,
			"ok": true, "result": result,
		}); code != http.StatusOK {
			t.Fatal("overlap result refused")
		}
		select {
		case reply := <-done:
			got, _ := reply["result"].(map[string]any)
			if reply["ok"] != true || reply["id"] != cmd["id"] || reply["lease"] != cmd["lease"] ||
				reply["scopedProtocol"] != lease.ScopedProtocol || got["value"] != result["value"] {
				t.Fatal("reply reached the wrong caller")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("an unrelated owner blocked this reply")
		}
	}
	a := start("one", "eval", 11)
	aCmd := take("one", "eval", 11)
	b := start("two", "eval", 22)
	bCmd := take("two", "eval", 22)
	if _, health := f.get("/health", testToken); health["inflight"] != float64(2) {
		t.Fatal("bridge serialized independent requests")
	}
	finish(aCmd, a, map[string]any{"value": "first"})
	exit := start("one", "release", 0)
	finish(take("one", "release", 0), exit, map[string]any{
		"closed": []int{11}, "detached": []int{11}, "failedToDetach": []int{}, "failedToClose": []int{},
	})
	if leases := f.srv.LeasesSnapshot(); len(leases) != 1 || leases["two"] == 0 {
		t.Fatal("release renewed A or removed B")
	}
	f.srv.TouchLease("two", time.Now().Add(-11*time.Minute))
	if len(f.srv.Sweep()) != 0 {
		t.Fatal("active B expired while awaiting its result")
	}
	finish(bCmd, b, map[string]any{"value": "second"})
	next := start("two", "eval", 22)
	finish(take("two", "eval", 22), next, map[string]any{"value": "second again"})
}

func TestScopedStartedTimeoutNeverReplays(t *testing.T) {
	f := newFixture(t, 3*time.Second, time.Second)
	f.srv.anonPollAt = time.Now() // an older extension, polling without a worker id
	done := make(chan map[string]any, 1)
	go func() {
		_, res := f.postErr2(lease.ScopedPath, map[string]any{
			"cmd": lease.ScopedCommand(map[string]any{"type": "release", "agent": "one"}), "timeout": 1,
		})
		done <- res
	}()
	_, cmd := f.get("/cmd?ack=1&scoped=1", testToken)
	if code, _ := f.scopedAck(t, cmd); code != http.StatusOK {
		t.Fatal("could not acknowledge the release")
	}
	select {
	case got := <-done:
		if got["code"] != "ERR_SCOPED_UNCONFIRMED" || got["started"] != true || got["withdrawn"] != false ||
			len(f.srv.QueueSnapshot()) != 0 {
			t.Fatal("missing receipt must not imply the command never started")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scoped command exceeded its deadline")
	}
}

func TestActiveOwnerNotSweptAndResumeCancelsOnlyItsIdleRelease(t *testing.T) {
	f := newFixture(t, 5*time.Second, time.Second)
	old := time.Now().Add(-11 * time.Minute)
	if !f.srv.beginRequest("one") {
		t.Fatal("first request refused")
	}
	f.srv.TouchLease("one", old)
	f.srv.TouchLease("two", old)
	if gone := f.srv.Sweep(); len(gone) != 1 || gone[0] != "two" {
		t.Fatal("sweep included an active owner")
	}
	f.srv.endRequest("one", false)
	if gone := f.srv.Sweep(); len(gone) != 0 {
		t.Fatal("idle timeout must run from request completion")
	}
	f.srv.TouchLease("one", old)
	f.srv.Sweep()
	explicit := f.srv.Enqueue(lease.ScopedCommand(map[string]any{"type": "release", "agent": "one"}))
	if !f.srv.beginRequest("one") {
		t.Fatal("resume before dispatch should cancel automatic cleanup")
	}
	defer f.srv.endRequest("one", false)
	q := f.srv.QueueSnapshot()
	if len(q) != 2 || q[0]["command"].(map[string]any)["agent"] != "two" || q[1]["id"] != explicit {
		t.Fatal("resume must not cancel explicit releases or touch other owners")
	}
}

func TestResumeRacesCleanupAck(t *testing.T) {
	f := newFixture(t, 5*time.Second, time.Second)
	f.srv.anonPollAt = time.Now() // an older extension, polling without a worker id
	poll := func() map[string]any {
		f.srv.TouchLease("one", time.Now().Add(-11*time.Minute))
		f.srv.Sweep()
		code, cmd := f.get("/cmd?ack=1&scoped=1", testToken)
		op, _ := cmd["command"].(map[string]any)
		if code != http.StatusOK || cmd["type"] != lease.ScopedProtocol || op["type"] != "release" || op["agent"] != "one" {
			t.Fatal("expected one idle release")
		}
		return cmd
	}
	before := poll()
	if !f.srv.beginRequest("one") {
		t.Fatal("resume before acknowledgement refused")
	}
	if code, _ := f.scopedAck(t, before); code != http.StatusConflict {
		t.Fatal("canceled release was allowed to start")
	}
	f.srv.endRequest("one", false)
	after := poll()
	if code, _ := f.scopedAck(t, after); code != http.StatusOK {
		t.Fatal("release did not start")
	}
	code, reply := f.post(t, lease.ScopedPath, map[string]any{
		"cmd": lease.ScopedCommand(map[string]any{"type": "attach", "agent": "one", "requireOwner": true, "tabId": 7}), "timeout": 0.1,
	})
	if code != http.StatusConflict || reply["ok"] != false || len(f.srv.QueueSnapshot()) != 0 {
		t.Fatal("resumed work must not race cleanup already started")
	}
	if code, _ := f.post(t, "/result", map[string]any{
		"id": after["id"], "lease": after["lease"], "ok": true, "scopedProtocol": lease.ScopedProtocol,
		"result": map[string]any{"closed": []int{}, "detached": []int{}, "failedToDetach": []int{}, "failedToClose": []int{}},
	}); code != http.StatusOK {
		t.Fatal("scoped release did not finish")
	}
	if !f.srv.beginRequest("one") {
		t.Fatal("completed cleanup should not block the owner")
	}
	f.srv.endRequest("one", false)
}

func TestLostReleaseResultUnblocksAfterCallWait(t *testing.T) {
	s, err := New(Config{
		Token: testToken, AckWait: 50 * time.Millisecond,
		QueueWait: time.Second, CallWait: 80 * time.Millisecond, Out: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.Config.ConnContext = s.ConnContext
	ts.Start()
	t.Cleanup(func() { ts.Close(); s.Close() })
	f := &fixture{
		srv: s, ts: ts, port: ts.Listener.Addr().String(),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}},
	}

	s.TouchLease("one", time.Now().Add(-11*time.Minute))
	if gone := s.Sweep(); len(gone) != 1 || gone[0] != "one" {
		t.Fatalf("sweep=%v, want [one]", gone)
	}
	code, cmd := f.get("/cmd?ack=1&scoped=1", testToken)
	if code != http.StatusOK {
		t.Fatalf("poll code=%d", code)
	}
	if code, _ := f.scopedAck(t, cmd); code != http.StatusOK {
		t.Fatalf("ack code=%d", code)
	}
	if s.beginRequest("one") {
		t.Fatal("resumed work preempted active ACKed release before CallWait")
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if s.beginRequest("one") {
			s.endRequest("one", false)
			if _, health := f.get("/health", testToken); health["inflight"] != float64(0) {
				t.Fatalf("stale release remained inflight: %v", health)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("owner remained wedged after ACKed release exceeded CallWait without a result")
}
