package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jayptl-me/handcium/internal/lease"
)

const testToken = "test-token"

type fixture struct {
	srv    *Server
	ts     *httptest.Server
	port   string
	client *http.Client
	seenMu sync.Mutex
	seen   []string
}

func newFixture(t *testing.T, ackWait, queueWait time.Duration) *fixture {
	t.Helper()
	s, err := New(Config{Token: testToken, AckWait: ackWait, QueueWait: queueWait,
		Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.Config.ConnContext = s.ConnContext
	ts.Start()
	t.Cleanup(func() { ts.Close(); s.Close() })
	return &fixture{srv: s, ts: ts, port: ts.Listener.Addr().String(),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}}}
}

func (f *fixture) url(path string) string { return f.ts.URL + path }

func (f *fixture) post(t *testing.T, path string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	code, m, err := f.postErr(path, payload, testToken)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return code, m
}

func (f *fixture) postErr(path string, payload map[string]any, token string) (int, map[string]any, error) {
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, f.url(path), bytes.NewReader(body))
	req.Header.Set("content-type", "application/json")
	if token != "" {
		req.Header.Set("x-bridge-token", token)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	if m == nil {
		m = map[string]any{}
	}
	return resp.StatusCode, m, nil
}

func (f *fixture) get(path, token string) (int, map[string]any) {
	req, _ := http.NewRequest(http.MethodGet, f.url(path), nil)
	if token != "" {
		req.Header.Set("x-bridge-token", token)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, map[string]any{"error": err.Error()}
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	if m == nil {
		m = map[string]any{}
	}
	return resp.StatusCode, m
}

func (f *fixture) ack(cid string, lease any) (int, map[string]any) {
	return f.postErr2("/ack", map[string]any{"id": cid, "lease": lease})
}

func (f *fixture) postErr2(path string, payload map[string]any) (int, map[string]any) {
	code, m, _ := f.postErr(path, payload, testToken)
	return code, m
}

func (f *fixture) rawPoll(path string) net.Conn {
	conn, err := net.Dial("tcp", f.port)
	if err != nil {
		return nil
	}
	_, _ = conn.Write([]byte("GET " + path + " HTTP/1.1\r\nHost: 127.0.0.1\r\n" +
		"x-bridge-token: " + testToken + "\r\n\r\n"))
	return conn
}

func readResponse(t *testing.T, conn net.Conn) (int, map[string]any) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "GET"})
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

// livePoller mirrors the Python helper: poll once, confirm when asked,
// answer with the command's own type.
func (f *fixture) livePoller(ack bool, delay time.Duration) {
	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		path := "/cmd"
		if ack {
			path = "/cmd?ack=1"
		}
		code, cmd := f.get(path, testToken)
		if code != 200 {
			return
		}
		id, _ := cmd["id"].(string)
		f.seenMu.Lock()
		f.seen = append(f.seen, id)
		f.seenMu.Unlock()
		if ack {
			_, r := f.ack(id, cmd["lease"])
			if !truthy(r["ok"]) {
				return // the bridge took it back: never run it
			}
		}
		f.postErr2("/result", map[string]any{"id": id, "ok": true, "result": cmd["type"]})
	}()
}

func TestClosedPollerNeverTakesTheCommand(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	dead := f.rawPoll("/cmd")
	time.Sleep(200 * time.Millisecond)
	dead.Close() // FIN sent, handler still parked
	time.Sleep(100 * time.Millisecond)
	f.livePoller(false, 300*time.Millisecond)
	_, res := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "status"}, "timeout": 4.0})
	if !truthy(res["ok"]) || res["result"] != "status" {
		t.Fatalf("res = %v", res)
	}
}

func TestUnconfirmedCommandIsRequeuedToALivePoller(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	silent := f.rawPoll("/cmd?ack=1")
	defer silent.Close()
	time.Sleep(200 * time.Millisecond)
	f.livePoller(true, 300*time.Millisecond)
	_, res := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "list_tabs"}, "timeout": 5.0})
	if !truthy(res["ok"]) || res["result"] != "list_tabs" {
		t.Fatalf("res = %v", res)
	}
}

func TestNonConfirmingPollerIsNeverReplayed(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	silent := f.rawPoll("/cmd") // old extension: no ack=1
	defer silent.Close()
	time.Sleep(200 * time.Millisecond)
	f.livePoller(false, 300*time.Millisecond)
	_, res := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "click"}, "timeout": 2.0})
	if truthy(res["ok"]) {
		t.Fatalf("res = %v, want failure", res)
	}
	f.seenMu.Lock()
	defer f.seenMu.Unlock()
	if len(f.seen) != 0 {
		t.Fatalf("command reached a second poller: %v", f.seen)
	}
}

func TestTimedOutCommandThatNeverStartedIsWithdrawn(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	_, res := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "click"}, "timeout": 0.6})
	if truthy(res["ok"]) || res["started"] != false || res["withdrawn"] != true {
		t.Fatalf("res = %v", res)
	}
	if n := len(f.srv.QueueSnapshot()); n != 0 {
		t.Fatalf("queue len = %d, want 0", n)
	}
}

func TestLateAckAfterRequeueIsRejected(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	go f.postErr2("/request", map[string]any{
		"cmd": map[string]any{"type": "click"}, "timeout": 4.0})
	a := f.rawPoll("/cmd?ack=1")
	defer a.Close()
	_, cmdA := readResponse(t, a)
	time.Sleep(1200 * time.Millisecond) // past AckWait and a requeue tick
	b := f.rawPoll("/cmd?ack=1")
	defer b.Close()
	_, cmdB := readResponse(t, b)
	if cmdA["id"] != cmdB["id"] {
		t.Fatalf("ids differ: %v vs %v", cmdA["id"], cmdB["id"])
	}
	if cmdA["lease"] == cmdB["lease"] {
		t.Fatalf("leases must differ, both %v", cmdA["lease"])
	}
	if _, late := f.ack(asString(cmdA["id"]), cmdA["lease"]); truthy(late["ok"]) {
		t.Fatal("late ack for an old lease must be refused")
	}
	if _, okResp := f.ack(asString(cmdB["id"]), cmdB["lease"]); !truthy(okResp["ok"]) {
		t.Fatalf("live lease ack refused: %v", okResp)
	}
	f.postErr2("/result", map[string]any{"id": cmdB["id"], "ok": true})
}

func TestTimeoutWhileUnackedRejectsTheLateAck(t *testing.T) {
	f := newFixture(t, 5*time.Second, 3*time.Second) // caller's deadline comes first
	done := make(chan map[string]any, 1)
	go func() {
		_, res := f.postErr2("/request", map[string]any{
			"cmd": map[string]any{"type": "click"}, "timeout": 0.3})
		done <- res
	}()
	s := f.rawPoll("/cmd?ack=1")
	defer s.Close()
	_, cmd := readResponse(t, s)
	select {
	case out := <-done:
		if out["started"] != false || out["withdrawn"] != true {
			t.Fatalf("out = %v", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request never timed out")
	}
	if _, late := f.ack(asString(cmd["id"]), cmd["lease"]); truthy(late["ok"]) {
		t.Fatal("withdrawn means it must never run")
	}
}

func TestCallerChosenIDIgnored(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	f.post(t, "/result", map[string]any{"id": "x", "ok": true, "result": "stale"})
	f.livePoller(true, 200*time.Millisecond)
	_, res := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "status", "id": "x"}, "timeout": 4.0})
	if res["result"] != "status" {
		t.Fatalf("res = %v", res)
	}
	if res["id"] == "x" {
		t.Fatalf("caller-chosen id survived: %v", res)
	}
}

func TestAckWithoutIDIsRefused(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	code, m := f.post(t, "/ack", map[string]any{})
	if code != 400 || truthy(m["ok"]) {
		t.Fatalf("code=%d res=%v", code, m)
	}
}

func TestStalePollerIsClosedOnTimeout(t *testing.T) {
	f := newFixture(t, 3*time.Second, 300*time.Millisecond)
	stale := f.rawPoll("/cmd")
	defer stale.Close()
	_, out := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "status"}, "timeout": 1.0})
	if truthy(out["ok"]) || out["error"] != "timeout waiting for extension" {
		t.Fatalf("out = %v", out)
	}
	f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "status"}, "timeout": 0.6})
	_ = stale.SetReadDeadline(time.Now().Add(3 * time.Second))
	closed := false
	buf := make([]byte, 4096)
	for {
		n, err := stale.Read(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				break // still open: deadline, not EOF
			}
			closed = true
			break
		}
		_ = n
	}
	if !closed {
		t.Fatal("the stale poller was never closed; the bridge will keep feeding it commands")
	}
}

func TestFreshPollerStillGetsWork(t *testing.T) {
	f := newFixture(t, 3*time.Second, 300*time.Millisecond)
	stale := f.rawPoll("/cmd")
	defer stale.Close()
	f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "status"}, "timeout": 1.0})
	fresh := f.rawPoll("/cmd")
	defer fresh.Close()
	go f.postErr2("/request", map[string]any{
		"cmd": map[string]any{"type": "ping"}, "timeout": 5.0})
	code, cmd := readResponse(t, fresh)
	if code != 200 {
		t.Fatalf("a live poller was refused work, code %d", code)
	}
	f.postErr2("/result", map[string]any{"id": cmd["id"], "ok": true})
}

func TestSweepReleasesOnlyTheQuietAgent(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	now := time.Now()
	f.srv.TouchLease("live", now.Add(-time.Second))
	f.srv.TouchLease("idle", now.Add(-11*time.Minute))
	f.srv.TouchLease("", now) // an empty agent is not a lease
	if _, ok := f.srv.LeasesSnapshot()[""]; ok {
		t.Fatal("empty agent recorded as a lease")
	}
	gone := f.srv.Sweep()
	if len(gone) != 1 || gone[0] != "idle" {
		t.Fatalf("swept = %v, want [idle]", gone)
	}
	if _, ok := f.srv.LeasesSnapshot()["live"]; !ok {
		t.Fatal("the live lease was swept")
	}
	var queued []map[string]any
	for _, envelope := range f.srv.QueueSnapshot() {
		if envelope["type"] != lease.ScopedProtocol || envelope["agent"] != nil {
			t.Fatal("idle release leaked into legacy wire format")
		}
		c, _ := envelope["command"].(map[string]any)
		if c["agent"] == "idle" {
			queued = append(queued, c)
		}
		if c["agent"] == "live" {
			t.Fatalf("nothing may be queued for the live agent: %v", c)
		}
	}
	if len(queued) != 1 || queued[0]["type"] != "release" {
		t.Fatalf("queued for idle = %v", queued)
	}
	if !strings.Contains(asString(queued[0]["why"]), "expired") {
		t.Fatalf("why = %v", queued[0]["why"])
	}
	before := len(f.srv.QueueSnapshot())
	f.srv.Sweep()
	if got := len(f.srv.QueueSnapshot()); got != before {
		t.Fatal("a swept lease is not swept twice")
	}
}

func TestLeaseBoundaryIsStrict(t *testing.T) {
	// 9m59s survives, 10m01s is swept (bridgecommand.ExpiredLeases, via Sweep above).
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	now := time.Now()
	f.srv.TouchLease("a", now.Add(-9*time.Minute-59*time.Second))
	if gone := f.srv.Sweep(); len(gone) != 0 {
		t.Fatalf("9m59s swept: %v", gone)
	}
	f.srv.TouchLease("a", now.Add(-10*time.Minute-time.Second))
	if gone := f.srv.Sweep(); len(gone) != 1 || gone[0] != "a" {
		t.Fatalf("10m01s not swept: %v", gone)
	}
}

func TestWrongTokenBodyCarriesTheRepair(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	code, m, err := f.postErr("/request", map[string]any{
		"cmd": map[string]any{"type": "status"}}, "wrong-token")
	if err != nil {
		t.Fatal(err)
	}
	said := asString(m["error"])
	if code != 403 || !strings.Contains(said, "hold different tokens") ||
		!strings.Contains(said, "tools/rotate-token.py --apply") || !strings.Contains(said, "Reload") {
		t.Fatalf("code=%d error=%q", code, said)
	}
	if strings.Contains(said, testToken) || strings.Contains(said, "wrong-token") {
		t.Fatalf("token leaked into refusal: %q", said)
	}
}

func TestRefusedPollsCountedOnlyWithHeader(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	if code, _ := f.get("/cmd", "bad-token"); code != 403 {
		t.Fatalf("bad token code = %d", code)
	}
	if code, _ := f.get("/cmd", ""); code != 403 {
		t.Fatalf("no token code = %d", code)
	}
	_, health := f.get("/health", "")
	if health["refused_polls"] != float64(1) {
		t.Fatalf("refused_polls = %v, want 1 (only header-carrying polls count)", health["refused_polls"])
	}
	if health["refused_since_poll"] != true {
		t.Fatalf("refused_since_poll = %v", health["refused_since_poll"])
	}
	if health["last_poll_seconds_ago"] != nil {
		t.Fatalf("last_poll_seconds_ago = %v, want null", health["last_poll_seconds_ago"])
	}
}

func TestHealthShape(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	code, h := f.get("/health", "")
	if code != 200 || h["ok"] != true || h["queued"] != float64(0) || h["pollers"] != float64(0) {
		t.Fatalf("health = %v", h)
	}
	for _, key := range []string{"polls", "last_poll_seconds_ago", "inflight",
		"inflight_oldest_seconds", "leases", "leased_oldest_seconds",
		"refused_polls", "last_refused_seconds_ago", "refused_since_poll"} {
		if _, ok := h[key]; !ok {
			t.Fatalf("health missing %s: %v", key, h)
		}
	}
}

func TestNotFoundAndPreflightRefused(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	if code, m := f.get("/nope", testToken); code != 404 || m["error"] != "not found" {
		t.Fatalf("GET /nope = %d %v", code, m)
	}
	req, _ := http.NewRequest(http.MethodOptions, f.url("/cmd"), nil)
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("OPTIONS = %d, want 501", resp.StatusCode)
	}
}

func TestServeAlreadyRunningIsQuiet(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	var out bytes.Buffer
	again, err := New(Config{Token: testToken, Addr: "127.0.0.1:0",
		BaseURL: f.ts.URL, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if err := again.Serve(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "already running") {
		t.Fatalf("out = %q", out.String())
	}
}

func TestMissingTokenFailsClosed(t *testing.T) {
	path := t.TempDir() + "/.bridge-token"
	if _, err := New(Config{TokenPath: path}); err == nil {
		t.Fatal("missing token must refuse to start")
	} else if !strings.Contains(err.Error(), "tools/rotate-token.py --apply") {
		t.Fatalf("err = %v", err)
	}
}

func TestWalkUpForSkipsDirectories(t *testing.T) {
	t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")
	root := t.TempDir()
	realTok := filepath.Join(root, ".bridge-token")
	if err := os.WriteFile(realTok, []byte("root-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(root, "sub", "nested")
	if err := os.MkdirAll(filepath.Join(child, ".bridge-token"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(child)
	got := DefaultTokenPath()
	wantEval, _ := filepath.EvalSymlinks(realTok)
	gotEval, _ := filepath.EvalSymlinks(got)
	if gotEval != wantEval {
		t.Fatalf("DefaultTokenPath = %q, want %q (must skip directory named .bridge-token)", got, realTok)
	}
}

func TestDefaultTokenPathAndLoadToken(t *testing.T) {
	t.Run("LoadToken trims whitespace and fails closed on missing or empty", func(t *testing.T) {
		dir := t.TempDir()
		valid := filepath.Join(dir, ".bridge-token")
		if err := os.WriteFile(valid, []byte("  abc-123 \n"), 0o600); err != nil {
			t.Fatal(err)
		}
		tok, err := LoadToken(valid)
		if err != nil || tok != "abc-123" {
			t.Fatalf("LoadToken valid = (%q, %v)", tok, err)
		}

		empty := filepath.Join(dir, "empty-token")
		if err := os.WriteFile(empty, []byte("  \n\t "), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadToken(empty); err == nil {
			t.Fatal("LoadToken on whitespace-only file must fail")
		}
		if _, err := LoadToken(filepath.Join(dir, "nonexistent")); err == nil {
			t.Fatal("LoadToken on missing file must fail")
		}
	})

	t.Run("DefaultTokenPath respects DIA_BRIDGE_TOKEN_PATH", func(t *testing.T) {
		custom := filepath.Join(t.TempDir(), "custom-token")
		t.Setenv("DIA_BRIDGE_TOKEN_PATH", custom)
		if got := DefaultTokenPath(); got != custom {
			t.Fatalf("DefaultTokenPath = %q, want %q", got, custom)
		}
	})

	t.Run("DefaultTokenPath walks up from cwd", func(t *testing.T) {
		t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")
		root := t.TempDir()
		tokFile := filepath.Join(root, ".bridge-token")
		if err := os.WriteFile(tokFile, []byte("tok"), 0o600); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(root, "a", "b")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(sub)
		got := DefaultTokenPath()
		// Compare via EvalSymlinks in case /tmp is a symlink on some systems.
		wantEval, _ := filepath.EvalSymlinks(tokFile)
		gotEval, _ := filepath.EvalSymlinks(got)
		if gotEval != wantEval {
			t.Fatalf("DefaultTokenPath = %q (eval %q), want %q", got, gotEval, wantEval)
		}
	})

	t.Run("DefaultTokenPath falls back to cwd/.bridge-token when absent", func(t *testing.T) {
		t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")
		dir := t.TempDir()
		t.Chdir(dir)
		got := DefaultTokenPath()
		if filepath.Base(got) != ".bridge-token" {
			t.Fatalf("DefaultTokenPath = %q, want base .bridge-token", got)
		}
	})
}

func TestReportAndEventsCapAndUTF8Log(t *testing.T) {
	var logBuf bytes.Buffer
	s, err := New(Config{
		Token:     testToken,
		AckWait:   500 * time.Millisecond,
		QueueWait: 2 * time.Second,
		Out:       &logBuf,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.Config.ConnContext = s.ConnContext
	ts.Start()
	t.Cleanup(func() { ts.Close(); s.Close() })
	f := &fixture{srv: s, ts: ts, port: ts.Listener.Addr().String(),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}}}

	// Unauthenticated GET /events and POST /report are refused.
	if code, _ := f.get("/events", ""); code != http.StatusForbidden {
		t.Fatalf("GET /events without token = %d, want 403", code)
	}
	if code, _, err := f.postErr("/report", map[string]any{"n": 0}, "wrong"); err != nil || code != http.StatusForbidden {
		t.Fatalf("POST /report bad token = %d err=%v, want 403", code, err)
	}

	// Send 65 events; s.events must stay capped at the latest 50.
	for i := 1; i <= 65; i++ {
		code, m := f.post(t, "/report", map[string]any{"seq": i})
		if code != http.StatusOK || !truthy(m["ok"]) {
			t.Fatalf("POST /report %d: code=%d m=%v", i, code, m)
		}
	}

	s.mu.Lock()
	internalLen := len(s.events)
	s.mu.Unlock()
	if internalLen != 50 {
		t.Fatalf("internal s.events len = %d, want 50 (capped)", internalLen)
	}

	code, evResp := f.get("/events", testToken)
	if code != http.StatusOK {
		t.Fatalf("GET /events code = %d", code)
	}
	evs, ok := evResp["events"].([]any)
	if !ok || len(evs) != 50 {
		t.Fatalf("GET /events len = %d (ok=%v), want 50", len(evs), ok)
	}
	first := evs[0].(map[string]any)["seq"].(float64)
	last := evs[49].(map[string]any)["seq"].(float64)
	if first != 16 || last != 65 {
		t.Fatalf("events range = [%v..%v], want [16..65]", first, last)
	}

	// Multi-byte UTF-8 payload crossing the 200-byte preview boundary must stay valid UTF-8.
	logBuf.Reset()
	longMsg := strings.Repeat("a", 190) + strings.Repeat("😀", 10)
	f.post(t, "/report", map[string]any{"msg": longMsg})
	line := strings.TrimSpace(logBuf.String())
	if !strings.HasPrefix(line, "[event] ") {
		t.Fatalf("log line = %q, want [event] prefix", line)
	}
	preview := strings.TrimPrefix(line, "[event] ")
	if len(preview) > 200 || !utf8.ValidString(preview) {
		t.Fatalf("log preview len=%d valid=%v preview=%q", len(preview), utf8.ValidString(preview), preview)
	}
}

func TestReportCallsOnEventCallback(t *testing.T) {
	var got map[string]any
	s, err := New(Config{
		Token: testToken,
		Out:   io.Discard,
		OnEvent: func(payload map[string]any) {
			got = payload
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); s.Close() })
	f := &fixture{srv: s, ts: ts, port: ts.Listener.Addr().String(),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}}}

	code, m := f.post(t, "/report", map[string]any{"kind": "attached"})
	if code != http.StatusOK || !truthy(m["ok"]) {
		t.Fatalf("code=%d m=%v", code, m)
	}
	if got["kind"] != "attached" {
		t.Fatalf("OnEvent payload = %v", got)
	}
}

func TestRequestNegativeTimeoutFallsBackToCallWait(t *testing.T) {
	s, err := New(Config{
		Token:     testToken,
		AckWait:   500 * time.Millisecond,
		QueueWait: 2 * time.Second,
		CallWait:  2 * time.Second,
		Out:       io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.Config.ConnContext = s.ConnContext
	ts.Start()
	t.Cleanup(func() { ts.Close(); s.Close() })
	f := &fixture{srv: s, ts: ts, port: ts.Listener.Addr().String(),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}}}

	// Poller answers after 150ms; negative timeout must fall back to CallWait (2s), not time out immediately.
	f.livePoller(true, 150*time.Millisecond)
	code, res := f.post(t, "/request", map[string]any{
		"cmd":     map[string]any{"type": "status"},
		"timeout": -5.0,
	})
	if code != http.StatusOK || !truthy(res["ok"]) || res["result"] != "status" {
		t.Fatalf("negative timeout should fall back to CallWait: code=%d res=%v", code, res)
	}
}

func TestRequestReloadRefusedWhenInflight(t *testing.T) {
	f := newFixture(t, 2*time.Second, 2*time.Second)

	// Put one command inflight by letting a poller take it without posting a result yet.
	go f.postErr2("/request", map[string]any{
		"cmd": map[string]any{"type": "status"}, "timeout": 3.0,
	})
	poller := f.rawPoll("/cmd")
	defer poller.Close()
	_, taken := readResponse(t, poller)

	// Reload without force must be refused with 409 Conflict.
	code, m := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "reload_extension"}, "timeout": 1.0,
	})
	if code != http.StatusConflict || truthy(m["ok"]) || !strings.Contains(asString(m["error"]), "inflight") {
		t.Fatalf("reload without force: code=%d res=%v, want 409 conflict", code, m)
	}

	// Reload with force:true is allowed (not 409).
	f.livePoller(false, 50*time.Millisecond)
	code2, m2 := f.post(t, "/request", map[string]any{
		"cmd": map[string]any{"type": "reload_extension", "force": true}, "timeout": 2.0,
	})
	if code2 != http.StatusOK || !truthy(m2["ok"]) {
		t.Fatalf("reload with force: code=%d res=%v", code2, m2)
	}

	// Finish the original inflight command cleanly.
	f.postErr2("/result", map[string]any{"id": taken["id"], "ok": true})
}

func TestResultTTLEviction(t *testing.T) {
	s, err := New(Config{
		Token:     testToken,
		ResultTTL: 40 * time.Millisecond,
		Out:       io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); s.Close() })
	f := &fixture{srv: s, ts: ts, port: ts.Listener.Addr().String(),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}}}

	oldID := s.Enqueue(map[string]any{"type": "status"})
	f.get("/cmd?timeout=1", testToken)
	code, _ := f.post(t, "/result", map[string]any{"id": oldID, "ok": true})
	if code != http.StatusOK {
		t.Fatalf("POST /result for oldID: status=%d, want 200", code)
	}
	time.Sleep(60 * time.Millisecond)
	newID := s.Enqueue(map[string]any{"type": "status"})
	f.get("/cmd?timeout=1", testToken)
	code, _ = f.post(t, "/result", map[string]any{"id": newID, "ok": true})
	if code != http.StatusOK {
		t.Fatalf("POST /result for newID: status=%d, want 200", code)
	}

	s.mu.Lock()
	_, oldStillPresent := s.results[oldID]
	_, oldAtPresent := s.resultAt[oldID]
	_, newPresent := s.results[newID]
	s.mu.Unlock()

	if oldStillPresent || oldAtPresent {
		t.Fatalf("expired result %s was not evicted (results=%v resultAt=%v)", oldID, oldStillPresent, oldAtPresent)
	}
	if !newPresent {
		t.Fatalf("fresh result %s missing", newID)
	}
}

func TestServerConfigAndHTTPServer(t *testing.T) {
	s, err := New(Config{Token: testToken, Addr: "127.0.0.1:0", Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cfg := s.Config()
	if cfg.Token != testToken || cfg.Addr != "127.0.0.1:0" || cfg.CallWait != CallWait {
		t.Fatalf("Config() = %+v", cfg)
	}

	hs := s.HTTPServer()
	if hs.Addr != "127.0.0.1:0" || hs.Handler == nil || hs.ConnContext == nil {
		t.Fatalf("HTTPServer() = %+v", hs)
	}
}

func TestServeContextBindAndCancellation(t *testing.T) {
	t.Run("binds and shuts down cleanly on context cancel", func(t *testing.T) {
		var out bytes.Buffer
		// Point BaseURL at a port that is not serving /health so alreadyServing() returns false.
		s, err := New(Config{
			Token:   testToken,
			Addr:    "127.0.0.1:0",
			BaseURL: "http://127.0.0.1:1",
			Out:     &out,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- s.ServeContext(ctx)
		}()
		time.Sleep(80 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("ServeContext returned err=%v, want nil on cancel", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ServeContext did not exit after cancel")
		}
		if !strings.Contains(out.String(), "bridge on ") {
			t.Fatalf("out = %q", out.String())
		}
	})

	t.Run("bind failure returns error and logs message", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()

		var out bytes.Buffer
		s, err := New(Config{
			Token:   testToken,
			Addr:    ln.Addr().String(),
			BaseURL: "http://127.0.0.1:1",
			Out:     &out,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ServeContext(context.Background()); err == nil {
			t.Fatal("ServeContext on occupied port must return error")
		}
		if !strings.Contains(out.String(), "could not bind") {
			t.Fatalf("out = %q, want 'could not bind'", out.String())
		}
	})
}

func TestPackageServe(t *testing.T) {
	dir := t.TempDir()
	tokPath := filepath.Join(dir, ".bridge-token")
	if err := os.WriteFile(tokPath, []byte("pkg-serve-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIA_BRIDGE_TOKEN_PATH", tokPath)

	if err := Serve(context.Background(), []string{"help"}); err != nil {
		t.Fatalf("Serve(help) = %v, want nil", err)
	}
	if err := Serve(context.Background(), []string{"not-a-mode"}); err == nil || !strings.Contains(err.Error(), "exited with code 2") {
		t.Fatalf("Serve(not-a-mode) = %v, want exit code 2 error", err)
	}

	t.Setenv("DIA_BRIDGE_TOKEN_PATH", filepath.Join(dir, "missing-token"))
	if err := Serve(context.Background(), nil); err == nil {
		t.Fatal("Serve(nil) with missing token must fail closed")
	}
}
