package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// serveFixture runs the bridge the way `handcium bridge serve` does.
func serveFixture(t *testing.T, cfg Config) (*fixture, context.CancelFunc, chan error) {
	t.Helper()
	cfg.Token, cfg.Out = testToken, io.Discard
	if cfg.Addr == "" {
		cfg.Addr = freeAddr(t)
	}
	if cfg.QueueWait == 0 {
		cfg.QueueWait = 100 * time.Millisecond
	}
	if cfg.AckWait == 0 {
		cfg.AckWait = 300 * time.Millisecond
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{srv: s, ts: &httptest.Server{URL: "http://" + cfg.Addr}, port: cfg.Addr,
		client: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.ServeContext(ctx) }()
	t.Cleanup(cancel)
	for i := 0; ; i++ {
		if code, _ := f.get("/health", testToken); code == 200 {
			return f, cancel, done
		}
		if i > 200 {
			t.Fatal("bridge did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func mustStop(t *testing.T, done chan error, within time.Duration) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bridge stopped with %v, want a clean stop", err)
		}
	case <-time.After(within):
		t.Fatal("the bridge is still running")
	}
}

func mustStillRun(t *testing.T, done chan error, d time.Duration) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("the bridge stopped too early (%v)", err)
	case <-time.After(d):
	}
}

func wantSentence(t *testing.T, body map[string]any, words ...string) {
	t.Helper()
	said, _ := body["error"].(string)
	for _, w := range words {
		if !strings.Contains(said, w) {
			t.Fatalf("error = %q, want it to say %q", said, w)
		}
	}
}

// mustPoll polls until a command arrives.
func mustPoll(t *testing.T, f *fixture, worker, profile string) map[string]any {
	t.Helper()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); {
		if code, cmd := pollOnce(f, worker, profile); code == 200 {
			return cmd
		}
	}
	t.Fatal("no command arrived")
	return nil
}

func releasesOf(w *testWorker) (agents []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.seen {
		if op, _ := s.cmd["command"].(map[string]any); op["type"] == "release" {
			agents = append(agents, asString(op["agent"]))
		}
	}
	return agents
}

// ---- 1. stops itself ----

func TestIdleBridgeStopsWhileTheBrowserKeepsPolling(t *testing.T) {
	f, _, done := serveFixture(t, Config{IdleStop: 700 * time.Millisecond})
	startTestWorker(t, f, "worker-a", "Personal")
	mustStillRun(t, done, 400*time.Millisecond)
	mustStop(t, done, 4*time.Second)
}

func TestOpenLeaseKeepsTheBridgeUpUntilItsTabsAreHandedBack(t *testing.T) {
	f, _, done := serveFixture(t, Config{IdleStop: 300 * time.Millisecond, SweepEvery: 50 * time.Millisecond,
		WakeWait: time.Millisecond})
	w := startTestWorker(t, f, "worker-a", "Personal")
	waitWorkers(t, f, 1)
	if code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", nil)); code != 200 {
		t.Fatalf("call = %d %v", code, res)
	}
	mustStillRun(t, done, 1200*time.Millisecond)
	f.srv.TouchLease("agent-a", time.Now().Add(-11*time.Minute))
	// Touching never moves a lease back, so age it by hand.
	f.srv.mu.Lock()
	f.srv.leases["agent-a"] = float64(time.Now().Add(-11 * time.Minute).Unix())
	f.srv.mu.Unlock()
	mustStop(t, done, 4*time.Second)
	if got := releasesOf(w); len(got) != 1 || got[0] != "agent-a" {
		t.Fatalf("releases before the stop = %v, want agent-a's", got)
	}
}

func TestStopFinishesWhatRunsRefusesNewWorkAndHandsTabsBack(t *testing.T) {
	f, cancel, done := serveFixture(t, Config{WakeWait: time.Millisecond, DrainWait: 3 * time.Second})
	running := requestAsync(f, "agent-a", map[string]any{"targetProfile": "Personal"})
	mustPoll := func() map[string]any { return mustPoll(t, f, "worker-a", "Personal") }
	first := <-running // the profile was not there yet and the start window is over
	if first.code != 409 {
		t.Fatalf("before any profile = %d %v", first.code, first.body)
	}
	mustBeIdle(t, f, "worker-a", "Personal")
	running = requestAsync(f, "agent-a", map[string]any{"targetProfile": "Personal"})
	cmd := mustPoll()
	receipt := map[string]any{"id": cmd["id"], "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol}
	if code, body := f.postErr2("/ack", receipt); code != 200 {
		t.Fatalf("ack = %d %v", code, body)
	}
	cancel()
	time.Sleep(100 * time.Millisecond)
	code, res := f.postErr2(lease.ScopedPath, scopedRequest("agent-b", map[string]any{"targetProfile": "Personal"}))
	if code != http.StatusServiceUnavailable || res["code"] != "ERR_BRIDGE_STOPPING" {
		t.Fatalf("new work while stopping = %d %v", code, res)
	}
	code, res = f.postErr2("/request", map[string]any{"cmd": map[string]any{"type": "status"}, "timeout": 1})
	if code != http.StatusServiceUnavailable || res["code"] != "ERR_BRIDGE_STOPPING" {
		t.Fatalf("new unscoped work while stopping = %d %v", code, res)
	}
	receipt["ok"], receipt["result"] = true, map[string]any{}
	if code, body := f.postErr2("/result", receipt); code != 200 {
		t.Fatalf("result = %d %v", code, body)
	}
	if r := <-running; r.code != 200 || r.body["ok"] != true {
		t.Fatalf("the running command = %d %v, want it finished", r.code, r.body)
	}
	op, _ := mustPoll()["command"].(map[string]any)
	if op["type"] != "release" || op["agent"] != "agent-a" {
		t.Fatalf("last command = %v, want agent-a's release", op)
	}
	mustStop(t, done, 6*time.Second)
}

func TestStopFailsAnUnfinishedCommandClearly(t *testing.T) {
	f, cancel, done := serveFixture(t, Config{WakeWait: time.Millisecond, DrainWait: 300 * time.Millisecond})
	mustBeIdle(t, f, "worker-a", "Personal")
	body := scopedRequest("agent-a", map[string]any{"targetProfile": "Personal"})
	body["timeout"] = 30
	got := make(chan reply, 1)
	go func() {
		code, res := f.postErr2(lease.ScopedPath, body)
		got <- reply{code, res}
	}()
	cmd := mustPoll(t, f, "worker-a", "Personal")
	if code, res := f.postErr2("/ack", map[string]any{
		"id": cmd["id"], "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol}); code != 200 {
		t.Fatalf("ack = %d %v", code, res)
	}
	cancel()
	select {
	case r := <-got:
		if r.body["code"] != "ERR_SCOPED_UNCONFIRMED" {
			t.Fatalf("unfinished command = %d %v, want ERR_SCOPED_UNCONFIRMED", r.code, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the caller was left hanging")
	}
	mustStop(t, done, 5*time.Second)
}

func TestStopDoesNotWaitForABrowserThatIsGone(t *testing.T) {
	for name, worker := range map[string]string{"a profile": "worker-a", "an older extension": ""} {
		t.Run(name, func(t *testing.T) {
			f, cancel, done := serveFixture(t, Config{WakeWait: time.Millisecond})
			mustBeIdle(t, f, worker, "Personal")
			f.srv.mu.Lock()
			f.srv.leases["agent-a"] = float64(time.Now().Unix())
			if worker != "" {
				f.srv.agentPin["agent-a"] = worker
			}
			f.srv.mu.Unlock()
			cancel()
			mustStop(t, done, 2500*time.Millisecond)
		})
	}
}

// ---- 2. two starts, one bridge ----

func TestTwoStartsLeaveOneBridge(t *testing.T) {
	addr := freeAddr(t)
	type end struct{ err error }
	ends := make(chan end, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < 2; i++ {
		s, err := New(Config{Token: testToken, Addr: addr, Out: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		go func() { ends <- end{s.ServeContext(ctx)} }()
	}
	select {
	case <-ends:
	case <-time.After(5 * time.Second):
		t.Fatal("two bridges are running")
	}
	select {
	case <-ends:
		t.Fatal("no bridge is left")
	case <-time.After(300 * time.Millisecond):
	}
}

// ---- 3. fresh start ----

func TestNamedCallWaitsForItsProfileAfterAStart(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.cfg.WakeWait = 8 * time.Second
	f.srv.startedAt = time.Now()
	wb := startTestWorker(t, f, "worker-b", "Professional")
	body := scopedRequest("agent-a", map[string]any{"targetProfile": "Personal"})
	body["timeout"], body["wake"] = 0.5, 8 // the wait is not taken out of the command's own time
	got := make(chan reply, 1)
	go func() {
		code, res := f.postErr2(lease.ScopedPath, body)
		got <- reply{code, res}
	}()
	time.Sleep(3500 * time.Millisecond)
	startTestWorker(t, f, "worker-a", "Personal")
	if r := <-got; r.code != 200 || r.body["ok"] != true {
		t.Fatalf("named call after a start = %d %v", r.code, r.body)
	}
	if wb.count() != 0 {
		t.Fatal("Professional took Personal's command")
	}
}

func TestNamedCallSaysWhatToDoWhenItsProfileNeverComes(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.cfg.WakeWait = 500 * time.Millisecond
	f.srv.startedAt = time.Now()
	wb := startTestWorker(t, f, "worker-b", "Professional")
	began := time.Now()
	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{"targetProfile": "Personal"}))
	if code != 409 || res["code"] != "ERR_TARGET_UNAVAILABLE" || time.Since(began) < 300*time.Millisecond {
		t.Fatalf("after %s = %d %v", time.Since(began), code, res)
	}
	wantSentence(t, res, "Personal", "Open")
	if wb.count() != 0 {
		t.Fatal("Professional took Personal's command")
	}
}

func TestCommandOfACallerWhoLeftNeverRuns(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.cfg.WakeWait = 5 * time.Second
	f.srv.startedAt = time.Now()
	caller := &http.Client{Transport: &http.Transport{}, Timeout: 300 * time.Millisecond}
	body, _ := json.Marshal(scopedRequest("agent-a", map[string]any{"targetProfile": "Personal"}))
	req, _ := http.NewRequest(http.MethodPost, f.url(lease.ScopedPath), bytes.NewReader(body))
	req.Header.Set("x-bridge-token", testToken)
	if _, err := caller.Do(req); err == nil {
		t.Fatal("answered before the profile connected")
	}
	time.Sleep(300 * time.Millisecond)
	wa := startTestWorker(t, f, "worker-a", "Personal")
	time.Sleep(500 * time.Millisecond)
	if wa.count() != 0 {
		t.Fatal("a command ran after its caller had left")
	}
}

func TestUnnamedCallWithNoProfileIsRefusedNotQueued(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	got := requestAsync(f, "agent-a", nil)
	time.Sleep(200 * time.Millisecond)
	wb := startTestWorker(t, f, "worker-b", "Professional")
	r := <-got
	if r.code != 409 || r.body["code"] != "ERR_TARGET_UNAVAILABLE" {
		t.Fatalf("unnamed with no profile = %d %v", r.code, r.body)
	}
	wantSentence(t, r.body, "Open")
	time.Sleep(150 * time.Millisecond)
	if wb.count() != 0 {
		t.Fatal("the first profile to answer got the unnamed command")
	}
}

func TestFreshBridgeNeverGivesAnUnnamedCallToTheFirstProfile(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 100*time.Millisecond)
	f.srv.cfg.WakeWait = 8 * time.Second
	f.srv.startedAt = time.Now()
	wa := startTestWorker(t, f, "worker-a", "Personal")
	unnamed := make(chan reply, 1)
	go func() {
		body := scopedRequest("agent-new", nil)
		body["wake"] = 8
		code, res := f.postErr2(lease.ScopedPath, body)
		unnamed <- reply{code, res}
	}()
	time.Sleep(3500 * time.Millisecond)
	startTestWorker(t, f, "worker-b", "Professional")
	if r := <-unnamed; r.code != 409 || r.body["code"] != "ERR_TARGET_REQUIRED" {
		t.Fatalf("unnamed right after a start = %d %v", r.code, r.body)
	}
	if wa.count() != 0 {
		t.Fatalf("Personal took a command it was never named for: %d", wa.count())
	}
}

func TestSoleProfileServesUnnamedCallsOnceTheStartWindowIsOver(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 100*time.Millisecond)
	f.srv.cfg.WakeWait = 600 * time.Millisecond
	f.srv.startedAt = time.Now()
	startTestWorker(t, f, "worker-a", "Personal")
	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-new", nil))
	if code != 200 || res["ok"] != true {
		t.Fatalf("sole profile = %d %v", code, res)
	}
}

func TestReplyNamesTheProfileThatRanIt(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 100*time.Millisecond)
	startTestWorker(t, f, "worker-a", "Personal")
	waitWorkers(t, f, 1)
	if _, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", nil)); res["profile"] != "Personal" {
		t.Fatalf("reply = %v, want profile Personal", res)
	}
}

// ---- 4. same profile, new worker id ----

func TestNewWorkerIDTakesOverOnceTheOldOneMissesItsPoll(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	f.srv.cfg.PollGap = 400 * time.Millisecond
	wb := startTestWorker(t, f, "worker-b", "Professional")
	mustBeIdle(t, f, "old-a", "Personal")
	f.srv.mu.Lock()
	f.srv.agentPin["agent-pin"] = "old-a"
	f.srv.mu.Unlock()
	queued := requestAsync(f, "agent-q", map[string]any{"targetProfile": "Personal"}) // routed to old-a
	time.Sleep(50 * time.Millisecond)
	wa := startTestWorker(t, f, "new-a", "Personal")

	began := time.Now()
	code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-a", map[string]any{"targetProfile": "personal"}))
	if code != 200 || res["ok"] != true || time.Since(began) > 1500*time.Millisecond {
		t.Fatalf("named call after %s = %d %v", time.Since(began), code, res)
	}
	if r := <-queued; r.code != 200 || r.body["ok"] != true {
		t.Fatalf("a command queued for the old id = %d %v", r.code, r.body)
	}
	if code, res := f.post(t, lease.ScopedPath, scopedRequest("agent-pin", nil)); code != 200 || res["ok"] != true {
		t.Fatalf("pinned session = %d %v", code, res)
	}
	arr := waitWorkers(t, f, 2)
	for _, row := range arr {
		if row.(map[string]any)["workerId"] == "old-a" {
			t.Fatal("two live workers for one profile")
		}
	}
	if wa.count() != 3 || wb.count() != 0 {
		t.Fatalf("Personal got %d and Professional %d, want 3 and 0", wa.count(), wb.count())
	}
}

func TestBusyWorkerIsNotTakenOver(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 200*time.Millisecond)
	f.srv.cfg.PollGap = 200 * time.Millisecond
	mustBeIdle(t, f, "old-a", "Personal")
	first := requestAsync(f, "agent-a", map[string]any{"targetProfile": "Personal"})
	cmd := mustPoll(t, f, "old-a", "Personal")
	receipt := map[string]any{"id": cmd["id"], "lease": cmd["lease"], "scopedProtocol": lease.ScopedProtocol}
	if code, body := f.postErr2("/ack", receipt); code != 200 {
		t.Fatalf("ack = %d %v", code, body)
	}
	wn := startTestWorker(t, f, "new-a", "Personal")
	time.Sleep(500 * time.Millisecond)
	wantRefusal(t, f, "agent-c", map[string]any{"targetProfile": "Personal"}, "ERR_TARGET_AMBIGUOUS")
	if wn.count() != 0 {
		t.Fatal("a command ran beside a busy worker of the same profile")
	}
	receipt["ok"], receipt["result"] = true, map[string]any{}
	f.postErr2("/result", receipt)
	if r := <-first; r.body["ok"] != true {
		t.Fatalf("first = %v", r.body)
	}
}

// ---- 5. memory ----

func TestLongGoneWorkersAndTheirReleasesAreForgotten(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	mustBeIdle(t, f, "gone", "Personal")
	startTestWorker(t, f, "worker-b", "Professional")
	f.srv.mu.Lock()
	f.srv.agentPin["agent-idle"] = "gone"
	f.srv.leases["agent-idle"] = float64(time.Now().Add(-time.Hour).Unix())
	f.srv.mu.Unlock()
	f.srv.Sweep()

	f.srv.forget(time.Now().Add(time.Minute))
	f.srv.mu.Lock()
	kept := f.srv.workers["gone"] != nil && len(f.srv.queue) == 1
	f.srv.mu.Unlock()
	if !kept {
		t.Fatal("a profile that may come back was forgotten")
	}
	f.srv.forget(time.Now().Add(ForgetAfter + time.Minute))
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	if f.srv.workers["gone"] != nil || len(f.srv.queue)+len(f.srv.expiring)+len(f.srv.routeByCID) != 0 {
		t.Fatalf("still held: workers=%v queue=%d expiring=%d routes=%d",
			f.srv.workers, len(f.srv.queue), len(f.srv.expiring), len(f.srv.routeByCID))
	}
	// The pin outlives its worker: the session must not slide to the other profile.
	if f.srv.agentPin["agent-idle"] != "gone" {
		t.Fatal("a recent session lost its profile")
	}
}

func TestPinsAreForgottenADayAfterLastUse(t *testing.T) {
	f := newFixture(t, 300*time.Millisecond, 50*time.Millisecond)
	startTestWorker(t, f, "worker-a", "Personal")
	waitWorkers(t, f, 1)
	f.post(t, lease.ScopedPath, scopedRequest("agent-a", nil))
	f.srv.forget(time.Now().Add(PinTTL + time.Hour))
	f.srv.mu.Lock()
	open := f.srv.agentPin["agent-a"]
	delete(f.srv.leases, "agent-a")
	f.srv.mu.Unlock()
	if open != "worker-a" {
		t.Fatal("a session with an open lease lost its pin")
	}
	f.srv.forget(time.Now().Add(PinTTL + time.Hour))
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	if len(f.srv.agentPin) != 0 {
		t.Fatalf("pins = %v", f.srv.agentPin)
	}
}
