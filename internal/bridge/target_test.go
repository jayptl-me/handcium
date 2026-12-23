package bridge

import (
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
)

type workerSeen struct {
	worker string
	cmd    map[string]any
}

// testWorker long-polls like the extension's scoped worker, answering every
// command it receives with a full ACK + scoped result receipt.
type testWorker struct {
	stop chan struct{}
	wg   sync.WaitGroup
	mu   sync.Mutex
	seen []workerSeen
}

func (w *testWorker) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.seen)
}

func startTestWorker(t *testing.T, f *fixture, worker, profile string) *testWorker {
	t.Helper()
	w := &testWorker{stop: make(chan struct{})}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		path := "/cmd?ack=1&scoped=1&worker=" + url.QueryEscape(worker)
		if profile != "" {
			path += "&profile=" + url.QueryEscape(profile)
		}
		for {
			select {
			case <-w.stop:
				return
			default:
			}
			code, cmd := f.get(path, testToken)
			if code != 200 {
				continue
			}
			cid, _ := cmd["id"].(string)
			w.mu.Lock()
			w.seen = append(w.seen, workerSeen{worker: worker, cmd: cmd})
			w.mu.Unlock()
			ackCode, _ := f.postErr2("/ack", map[string]any{
				"id": cid, "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol,
			})
			if ackCode != 200 {
				continue
			}
			f.postErr2("/result", map[string]any{
				"id": cid, "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol,
				"ok": true, "result": map[string]any{"type": cmd["type"]},
			})
		}
	}()
	t.Cleanup(func() {
		close(w.stop)
		w.wg.Wait()
	})
	return w
}

func waitWorkers(t *testing.T, f *fixture, want int) []any {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, h := f.get("/health", testToken)
		arr, _ := h["workers"].([]any)
		if len(arr) == want {
			return arr
		}
		if time.Now().After(deadline) {
			t.Fatalf("workers = %v, want %d connected", h["workers"], want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func scopedRequest(agent string, extra map[string]any) map[string]any {
	op := map[string]any{"type": "status", "agent": agent, "requireOwner": true}
	for k, v := range extra {
		op[k] = v
	}
	return map[string]any{"cmd": lease.ScopedCommand(op), "timeout": 2}
}

func TestHealthWorkersArrayTracksConnectedWorkersOnly(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 150*time.Millisecond)
	startTestWorker(t, f, "worker-a", "Personal")
	startTestWorker(t, f, "", "") // legacy poller: never listed as a worker
	arr := waitWorkers(t, f, 1)
	row, _ := arr[0].(map[string]any)
	if row["workerId"] != "worker-a" || row["profile"] != "Personal" {
		t.Fatalf("worker row = %v", row)
	}
	if _, ok := row["lastPollAt"].(float64); !ok {
		t.Fatalf("worker lastPollAt missing: %v", row)
	}
	if _, ok := row["inflight"].(float64); !ok {
		t.Fatalf("worker inflight missing: %v", row)
	}
	code, h := f.get("/health", testToken)
	if code != 200 || h["ok"] != true {
		t.Fatalf("health = %d %v", code, h)
	}
	if _, ok := h["pollers"].(float64); !ok {
		t.Fatalf("backwards-compatible pollers count missing: %v", h)
	}
}

func TestTargetedDispatchMatchesWorkerAndProfileCaseInsensitively(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 150*time.Millisecond)
	wa := startTestWorker(t, f, "worker-a", "Personal")
	wb := startTestWorker(t, f, "worker-b", "Work")
	waitWorkers(t, f, 2)

	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{
		"targetWorker":  "worker-a",
		"targetProfile": "personal",
	}))
	if code != 200 || res["ok"] != true {
		t.Fatalf("targeted request = %d %v", code, res)
	}
	if wa.count() != 1 {
		t.Fatalf("worker-a received %d commands, want 1", wa.count())
	}
	if wb.count() != 0 {
		t.Fatalf("worker-b received %d commands, want 0", wb.count())
	}
}

func TestTargetRefusals(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 150*time.Millisecond)
	wa := startTestWorker(t, f, "worker-a", "personal")
	waitWorkers(t, f, 1)

	if code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{
		"targetWorker": "ghost",
	})); code != 409 || res["code"] != "ERR_TARGET_UNAVAILABLE" {
		t.Fatalf("unavailable worker = %d %v", code, res)
	}
	if code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{
		"targetWorker": "worker-a", "targetProfile": "work",
	})); code != 409 || res["code"] != "ERR_TARGET_MISMATCH" {
		t.Fatalf("profile mismatch = %d %v", code, res)
	}
	if code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{
		"targetProfile": "work",
	})); code != 409 || res["code"] != "ERR_TARGET_UNAVAILABLE" {
		t.Fatalf("unavailable profile = %d %v", code, res)
	}

	wb := startTestWorker(t, f, "worker-b", "work")
	wc := startTestWorker(t, f, "worker-c", "Work")
	waitWorkers(t, f, 3)
	if code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{
		"targetProfile": "work",
	})); code != 409 || res["code"] != "ERR_TARGET_AMBIGUOUS" {
		t.Fatalf("ambiguous profile = %d %v", code, res)
	}
	if wa.count()+wb.count()+wc.count() != 0 {
		t.Fatalf("refused commands were dispatched: a=%d b=%d c=%d", wa.count(), wb.count(), wc.count())
	}
}

func TestUntargetedScopedRoutingAndAgentPin(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 150*time.Millisecond)
	wa := startTestWorker(t, f, "worker-a", "personal")
	waitWorkers(t, f, 1)

	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-pin", nil))
	if code != 200 || res["ok"] != true || wa.count() != 1 {
		t.Fatalf("single-worker untargeted = %d %v wa=%d", code, res, wa.count())
	}

	wb := startTestWorker(t, f, "worker-b", "work")
	waitWorkers(t, f, 2)

	// The agent is pinned to worker-a, so a second untargeted call still goes
	// to worker-a even though two workers are connected.
	code, res = f.post(t, lease.ScopedPath, scopedRequest("agent-pin", nil))
	if code != 200 || res["ok"] != true || wa.count() != 2 || wb.count() != 0 {
		t.Fatalf("pinned untargeted = %d %v wa=%d wb=%d", code, res, wa.count(), wb.count())
	}
	// A fresh agent with two workers connected is refused, never stolen.
	waitWorkers(t, f, 2)
	code, res = f.post(t, lease.ScopedPath, scopedRequest("agent-new", nil))
	if code != 409 || res["code"] != "ERR_TARGET_REQUIRED" {
		t.Fatalf("ambiguous untargeted = %d %v", code, res)
	}
	if wb.count() != 0 {
		t.Fatalf("worker-b stole a command: %d", wb.count())
	}
}

func TestLegacyPollerCompatibility(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 150*time.Millisecond)
	legacy := startTestWorker(t, f, "", "")
	for i := 0; i < 200; i++ { // until it has polled once
		if _, h := f.get("/health", testToken); h["pollers"] == float64(1) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)

	// No worker identity: the legacy poller still receives untargeted scoped
	// commands exactly as before.
	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-legacy", nil))
	if code != 200 || res["ok"] != true || legacy.count() != 1 {
		t.Fatalf("legacy untargeted = %d %v seen=%d", code, res, legacy.count())
	}
	// A targeted command is never handed to a legacy poller.
	code, res = f.post(t, lease.ScopedPath, scopedRequest("agent-legacy", map[string]any{
		"targetWorker": "worker-x",
	}))
	if code != 409 || res["code"] != "ERR_TARGET_UNAVAILABLE" {
		t.Fatalf("targeted with only legacy poller = %d %v", code, res)
	}
	if legacy.count() != 1 {
		t.Fatalf("legacy poller received targeted command: seen=%d", legacy.count())
	}
}
