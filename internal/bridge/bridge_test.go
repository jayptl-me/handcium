package bridge

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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
	_, health := f.get("/health", testToken)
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
	code, h := f.get("/health", testToken)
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

func TestHTTPServerSetsReadHeaderTimeout(t *testing.T) {
	s, err := New(Config{Token: testToken, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hs := s.HTTPServer()
	if hs.ReadHeaderTimeout <= 0 {
		t.Fatalf("ReadHeaderTimeout = %v, want > 0", hs.ReadHeaderTimeout)
	}
}

func TestHealthRequiresAuth(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	if code, _ := f.get("/health", ""); code != http.StatusForbidden {
		t.Fatalf("GET /health without token = %d, want 403", code)
	}
	if code, _ := f.get("/health", "wrong-token"); code != http.StatusForbidden {
		t.Fatalf("GET /health with wrong token = %d, want 403", code)
	}
	if code, h := f.get("/health", testToken); code != http.StatusOK || h["ok"] != true {
		t.Fatalf("GET /health with token = %d %v, want 200 ok:true", code, h)
	}
}

func TestHostHeaderValidation(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	h := f.srv.Handler()

	for _, badHost := range []string{
		"",
		"evil.example",
		"evil.example:9777",
		"127.0.0.1.evil.example",
		"localhost.evil.example:9777",
		"127.0.0.1:notaport",
		"x",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9777/cmd", nil)
		req.Host = badHost
		req.Header.Set("x-bridge-token", "wrong-token")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Host %q: code = %d, want 403", badHost, rec.Code)
		}
	}

	// Refused invalid-Host /cmd requests must not poison refused_polls.
	_, health := f.get("/health", testToken)
	if health["refused_polls"] != float64(0) {
		t.Fatalf("refused_polls = %v, want 0 after invalid Host rejections", health["refused_polls"])
	}

	for _, goodHost := range []string{
		"127.0.0.1",
		"127.0.0.1:9777",
		"localhost",
		"LOCALHOST:9777",
		"[::1]",
		"[::1]:9777",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9777/health", nil)
		req.Host = goodHost
		req.Header.Set("x-bridge-token", testToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Host %q: code = %d, want 200", goodHost, rec.Code)
		}
	}
}

func TestOriginHeaderValidation(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	h := f.srv.Handler()

	for _, badOrigin := range []string{
		"https://evil.example",
		"http://127.0.0.1:9777",
		"http://localhost:9777",
		"null",
		"chrome-extension://",
		"chrome-extension://abc/evil",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9777/cmd", nil)
		req.Host = "127.0.0.1:9777"
		req.Header.Set("Origin", badOrigin)
		req.Header.Set("x-bridge-token", "wrong-token")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Origin %q: code = %d, want 403", badOrigin, rec.Code)
		}
	}

	// Refused untrusted-Origin /cmd requests must not poison refused_polls.
	_, health := f.get("/health", testToken)
	if health["refused_polls"] != float64(0) {
		t.Fatalf("refused_polls = %v, want 0 after untrusted Origin rejections", health["refused_polls"])
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9777/health", nil)
	req.Host = "127.0.0.1:9777"
	req.Header.Set("Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop")
	req.Header.Set("x-bridge-token", testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("chrome-extension Origin: code = %d, want 200", rec.Code)
	}
}

type trackingBody struct {
	data []byte
	read bool
}

func (b *trackingBody) Read(p []byte) (int, error) {
	b.read = true
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}

func (b *trackingBody) Close() error { return nil }

func TestPostUnknownOrUnauthedDoesNotReadBody(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	h := f.srv.Handler()

	// Unknown POST path without auth -> 404 without reading body.
	body1 := &trackingBody{data: []byte(`{"huge":"payload"}`)}
	req1 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9777/unknown", body1)
	req1.Host = "127.0.0.1:9777"
	req1.ContentLength = int64(len(body1.data))
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusNotFound {
		t.Fatalf("POST /unknown: code = %d, want 404", rec1.Code)
	}
	if body1.read {
		t.Fatal("POST /unknown read request body before rejecting unknown path")
	}

	// Known POST path without auth -> 403 without reading body.
	body2 := &trackingBody{data: []byte(`{"cmd":{"type":"status"}}`)}
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9777/request", body2)
	req2.Host = "127.0.0.1:9777"
	req2.ContentLength = int64(len(body2.data))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("POST /request unauthed: code = %d, want 403", rec2.Code)
	}
	if body2.read {
		t.Fatal("POST /request read request body before verifying authentication")
	}
}

func hmacRequest(method, rawURL, pathAndQuery string, body []byte, token, nonce, ts string) *http.Request {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, _ := http.NewRequest(method, rawURL, rdr)
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}
	req.Header.Set(HeaderBridgeNonce, nonce)
	req.Header.Set(HeaderBridgeTimestamp, ts)
	req.Header.Set(HeaderBridgeSig, ComputeRequestSig(token, method, pathAndQuery, ts, nonce))
	return req
}

func TestHMACMutualAuthRoundTrip(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 500*time.Millisecond)
	ts := func() string { return strings.TrimSpace(time.Now().Format("2006")) }
	_ = ts

	// Fixed cross-language test vector (mirrored in tests/bridge_auth.test.ts).
	wantReqSig := ComputeRequestSig("vector-secret", "GET", "/cmd?ack=1", "1700000000", "0123456789abcdef0123456789abcdef")
	if len(wantReqSig) != 64 {
		t.Fatalf("unexpected sig length: %q", wantReqSig)
	}

	// Empty poll -> 204 with valid X-Bridge-Sig over empty body.
	nonce204 := "11111111111111111111111111111111"
	nowStr := func() string { return strings.TrimSpace(asString(time.Now().Unix())) }
	resp204, err := f.client.Do(hmacRequest(http.MethodGet, f.url("/cmd?ack=1"), "/cmd?ack=1", nil, testToken, nonce204, nowStr()))
	if err != nil {
		t.Fatal(err)
	}
	raw204, _ := io.ReadAll(resp204.Body)
	resp204.Body.Close()
	if resp204.StatusCode != http.StatusNoContent {
		t.Fatalf("empty poll status = %d, want 204", resp204.StatusCode)
	}
	if got := resp204.Header.Get(HeaderBridgeSig); got != ComputeResponseSig(testToken, nonce204, raw204) {
		t.Fatalf("204 X-Bridge-Sig = %q, want %q", got, ComputeResponseSig(testToken, nonce204, raw204))
	}

	// Full round-trip: caller POST /request, extension polls /cmd?ack=1, /ack, /result via HMAC.
	done := make(chan map[string]any, 1)
	go func() {
		_, res := f.postErr2("/request", map[string]any{
			"cmd": map[string]any{"type": "status"}, "timeout": 4.0,
		})
		done <- res
	}()

	nonceCmd := "22222222222222222222222222222222"
	respCmd, err := f.client.Do(hmacRequest(http.MethodGet, f.url("/cmd?ack=1"), "/cmd?ack=1", nil, testToken, nonceCmd, nowStr()))
	if err != nil {
		t.Fatal(err)
	}
	rawCmd, _ := io.ReadAll(respCmd.Body)
	respCmd.Body.Close()
	if respCmd.StatusCode != http.StatusOK {
		t.Fatalf("/cmd status = %d, want 200", respCmd.StatusCode)
	}
	if got := respCmd.Header.Get(HeaderBridgeSig); got != ComputeResponseSig(testToken, nonceCmd, rawCmd) {
		t.Fatalf("/cmd X-Bridge-Sig mismatch: got %q", got)
	}
	var cmd map[string]any
	if err := json.Unmarshal(rawCmd, &cmd); err != nil {
		t.Fatal(err)
	}

	// POST /ack via HMAC
	nonceAck := "33333333333333333333333333333333"
	ackBody, _ := json.Marshal(map[string]any{"id": cmd["id"], "lease": cmd["lease"]})
	respAck, err := f.client.Do(hmacRequest(http.MethodPost, f.url("/ack"), "/ack", ackBody, testToken, nonceAck, nowStr()))
	if err != nil {
		t.Fatal(err)
	}
	rawAck, _ := io.ReadAll(respAck.Body)
	respAck.Body.Close()
	if respAck.StatusCode != http.StatusOK {
		t.Fatalf("/ack status = %d, want 200", respAck.StatusCode)
	}
	if got := respAck.Header.Get(HeaderBridgeSig); got != ComputeResponseSig(testToken, nonceAck, rawAck) {
		t.Fatalf("/ack X-Bridge-Sig mismatch: got %q", got)
	}

	// POST /result via HMAC
	nonceRes := "44444444444444444444444444444444"
	resBody, _ := json.Marshal(map[string]any{"id": cmd["id"], "ok": true, "result": "hmac-ok"})
	respRes, err := f.client.Do(hmacRequest(http.MethodPost, f.url("/result"), "/result", resBody, testToken, nonceRes, nowStr()))
	if err != nil {
		t.Fatal(err)
	}
	rawRes, _ := io.ReadAll(respRes.Body)
	respRes.Body.Close()
	if respRes.StatusCode != http.StatusOK {
		t.Fatalf("/result status = %d, want 200", respRes.StatusCode)
	}
	if got := respRes.Header.Get(HeaderBridgeSig); got != ComputeResponseSig(testToken, nonceRes, rawRes) {
		t.Fatalf("/result X-Bridge-Sig mismatch: got %q", got)
	}

	out := <-done
	if !truthy(out["ok"]) || out["result"] != "hmac-ok" {
		t.Fatalf("round-trip result = %v", out)
	}
}

func TestHMACRejectsReplayExpiredAndBadSig(t *testing.T) {
	f := newFixture(t, 500*time.Millisecond, 3*time.Second)
	nowStr := asString(time.Now().Unix())

	// First use of nonce succeeds on /health.
	nonce := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	resp1, err := f.client.Do(hmacRequest(http.MethodGet, f.url("/health"), "/health", nil, testToken, nonce, nowStr))
	if err != nil {
		t.Fatal(err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("first HMAC /health = %d, want 200", resp1.StatusCode)
	}

	// Replaying the exact same nonce must be rejected with 403 and no X-Bridge-Sig.
	resp2, err := f.client.Do(hmacRequest(http.MethodGet, f.url("/health"), "/health", nil, testToken, nonce, nowStr))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("replayed nonce status = %d, want 403", resp2.StatusCode)
	}
	if sig := resp2.Header.Get(HeaderBridgeSig); sig != "" {
		t.Fatalf("403 must not carry X-Bridge-Sig, got %q", sig)
	}

	// Expired timestamp (> 60s old) must be rejected with 403.
	oldTs := asString(time.Now().Add(-2 * time.Minute).Unix())
	resp3, err := f.client.Do(hmacRequest(http.MethodGet, f.url("/health"), "/health", nil, testToken, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", oldTs))
	if err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusForbidden {
		t.Fatalf("expired timestamp status = %d, want 403", resp3.StatusCode)
	}

	// Wrong token HMAC poll on /cmd must be rejected with 403 and increment refused_polls.
	resp4, err := f.client.Do(hmacRequest(http.MethodGet, f.url("/cmd?ack=1"), "/cmd?ack=1", nil, "wrong-token", "cccccccccccccccccccccccccccccccc", nowStr))
	if err != nil {
		t.Fatal(err)
	}
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusForbidden {
		t.Fatalf("bad HMAC /cmd status = %d, want 403", resp4.StatusCode)
	}
	_, health := f.get("/health", testToken)
	if health["refused_polls"] != float64(1) {
		t.Fatalf("refused_polls = %v, want 1 after bad HMAC poll", health["refused_polls"])
	}
}
