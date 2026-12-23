package bridge

import (
	"net/url"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
)

type reply struct {
	code int
	body map[string]any
}

// pollOnce long-polls as a scoped worker and returns what it was handed. After
// a 204 the worker is between polls: alive, but with nothing parked.
func pollOnce(f *fixture, worker, profile string) (int, map[string]any) {
	return f.get("/cmd?ack=1&scoped=1&worker="+url.QueryEscape(worker)+"&profile="+url.QueryEscape(profile), testToken)
}

func mustBeIdle(t *testing.T, f *fixture, worker, profile string) {
	t.Helper()
	if code, cmd := pollOnce(f, worker, profile); code != 204 {
		t.Fatalf("idle poll of %s = %d %v, want 204", worker, code, cmd)
	}
}

func requestAsync(f *fixture, agent string, extra map[string]any) chan reply {
	ch := make(chan reply, 1)
	go func() {
		code, body := f.postErr2(lease.ScopedPath, scopedRequest(agent, extra))
		ch <- reply{code, body}
	}()
	return ch
}

func wantRefusal(t *testing.T, f *fixture, agent string, extra map[string]any, want string) {
	t.Helper()
	code, res := f.post(t, lease.ScopedPath, scopedRequest(agent, extra))
	if code != 409 || res["code"] != want {
		t.Fatalf("request = %d %v, want 409 %s", code, res, want)
	}
}

func TestNamedProfileBetweenPollsStillGetsItsCommand(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	mustBeIdle(t, f, "worker-a", "Personal")
	mustBeIdle(t, f, "worker-b", "Professional")

	got := requestAsync(f, "agent-a", map[string]any{"targetProfile": "Personal"})
	wb := startTestWorker(t, f, "worker-b", "Professional")
	time.Sleep(150 * time.Millisecond)
	wa := startTestWorker(t, f, "worker-a", "Personal")
	if r := <-got; r.code != 200 || r.body["ok"] != true {
		t.Fatalf("named request = %d %v", r.code, r.body)
	}
	if wa.count() != 1 || wb.count() != 0 {
		t.Fatalf("Personal got %d and Professional %d, want 1 and 0", wa.count(), wb.count())
	}
}

func TestUnnamedCallIsRefusedWhileOneProfileIsBetweenPolls(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	mustBeIdle(t, f, "worker-a", "Personal")
	wb := startTestWorker(t, f, "worker-b", "Professional")
	time.Sleep(100 * time.Millisecond)

	wantRefusal(t, f, "agent-new", nil, "ERR_TARGET_REQUIRED")
	if wb.count() != 0 {
		t.Fatalf("Professional took an unnamed command: %d", wb.count())
	}
}

func TestProfileGoneLongerThanGraceIsRefused(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.cfg.WorkerGrace = 700 * time.Millisecond
	mustBeIdle(t, f, "worker-a", "Personal")
	wb := startTestWorker(t, f, "worker-b", "Professional")
	time.Sleep(800 * time.Millisecond)

	wantRefusal(t, f, "agent-a", map[string]any{"targetProfile": "Personal"}, "ERR_TARGET_UNAVAILABLE")
	wantRefusal(t, f, "agent-a", map[string]any{"targetWorker": "worker-a"}, "ERR_TARGET_UNAVAILABLE")
	// One profile is left, so an unnamed call from a fresh session is safe again.
	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-new", nil))
	if code != 200 || res["ok"] != true || wb.count() != 1 {
		t.Fatalf("sole-profile request = %d %v seen=%d", code, res, wb.count())
	}
}

func TestProfileBusyLongerThanGraceStaysConnected(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 200*time.Millisecond)
	f.srv.cfg.WorkerGrace = 700 * time.Millisecond
	startTestWorker(t, f, "worker-b", "Professional")

	mustBeIdle(t, f, "worker-a", "Personal")
	first := requestAsync(f, "agent-a", map[string]any{"targetProfile": "Personal"})
	code, cmd := pollOnce(f, "worker-a", "Personal")
	if code != 200 {
		t.Fatalf("poll = %d %v", code, cmd)
	}
	receipt := map[string]any{"id": cmd["id"], "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol}
	if code, body := f.postErr2("/ack", receipt); code != 200 {
		t.Fatalf("ack = %d %v", code, body)
	}
	time.Sleep(900 * time.Millisecond) // the command outlives the grace

	wantRefusal(t, f, "agent-new", nil, "ERR_TARGET_REQUIRED")
	second := requestAsync(f, "agent-c", map[string]any{"targetProfile": "Personal"})
	time.Sleep(50 * time.Millisecond)
	receipt["ok"], receipt["result"] = true, map[string]any{}
	if code, body := f.postErr2("/result", receipt); code != 200 {
		t.Fatalf("result = %d %v", code, body)
	}
	if r := <-first; r.code != 200 || r.body["ok"] != true {
		t.Fatalf("first = %d %v", r.code, r.body)
	}
	// The gap between the result and the next poll counts from the result.
	wantRefusal(t, f, "agent-new", nil, "ERR_TARGET_REQUIRED")
	startTestWorker(t, f, "worker-a", "Personal")
	if r := <-second; r.code != 200 || r.body["ok"] != true {
		t.Fatalf("queued behind a busy profile = %d %v", r.code, r.body)
	}
}

func TestPinnedSessionNeverMovesToAnotherProfile(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.mu.Lock()
	f.srv.agentPin["agent-pin"] = "worker-a" // routed there before Personal closed
	f.srv.mu.Unlock()
	wb := startTestWorker(t, f, "worker-b", "Professional")
	waitWorkers(t, f, 1)

	wantRefusal(t, f, "agent-pin", nil, "ERR_TARGET_UNAVAILABLE")
	if wb.count() != 0 {
		t.Fatalf("Professional took a Personal session's command: %d", wb.count())
	}
	// Naming a profile is an explicit move and is still allowed.
	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-pin", map[string]any{"targetProfile": "Professional"}))
	if code != 200 || res["ok"] != true {
		t.Fatalf("explicit move = %d %v", code, res)
	}
}

func TestIdleReleaseGoesToTheSessionsOwnProfile(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.mu.Lock()
	f.srv.agentPin["agent-idle"] = "worker-a"
	f.srv.leases["agent-idle"] = float64(time.Now().Add(-time.Hour).Unix())
	f.srv.mu.Unlock()
	if gone := f.srv.Sweep(); len(gone) != 1 {
		t.Fatalf("swept %v, want one session", gone)
	}
	mustBeIdle(t, f, "worker-b", "Professional") // must not be offered the release
	if code, cmd := pollOnce(f, "worker-a", "Personal"); code != 200 {
		t.Fatalf("own profile = %d %v, want the release", code, cmd)
	}
}
