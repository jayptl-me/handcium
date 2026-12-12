package lease

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var hex12 = regexp.MustCompile(`^[0-9a-f]{12}$`)

func TestStamp(t *testing.T) {
	sent := map[string]any{"type": "claim", "url": "https://example.com/"}
	out := Stamp(sent, "abc123def456")
	if out["agent"] != "abc123def456" {
		t.Fatalf("stamp must add the agent: %v", out)
	}
	if out["type"] != "claim" {
		t.Fatalf("stamp must copy the command: %v", out)
	}
	if _, mutated := sent["agent"]; mutated {
		t.Fatalf("stamp must not mutate its input: %v", sent)
	}

	already := map[string]any{"type": "status", "agent": "someone-else"}
	if got := Stamp(already, "abc123def456")["agent"]; got != "abc123def456" {
		t.Fatalf("a pre-set agent must be overwritten with the process identity, got %v", got)
	}
	if already["agent"] != "someone-else" {
		t.Fatalf("that command is also not mutated: %v", already)
	}

	spoof := map[string]any{"agent": "other"}
	if got := Stamp(spoof, "self")["agent"]; got != "self" {
		t.Fatalf("stamp must overwrite spoofed agent, got %v", got)
	}
	if spoof["agent"] != "other" {
		t.Fatalf("spoof input map must not be mutated: %v", spoof)
	}
}

func TestAgentIDs(t *testing.T) {
	one, two := NewAgentID(), NewAgentID()
	if !hex12.MatchString(one) {
		t.Fatalf("an id is 12 hex characters, got %q", one)
	}
	if one == two {
		t.Fatalf("two ids must differ, both were %q", one)
	}
	if !hex12.MatchString(AgentID) {
		t.Fatalf("the process id must be 12 hex characters, got %q", AgentID)
	}
}

func TestExitPayload(t *testing.T) {
	cmd, _ := Payload("abc123def456", ExitTimeoutSeconds)["cmd"].(map[string]any)
	if cmd["type"] != "release" {
		t.Fatalf("the exit command is a release, got %v", cmd)
	}
	if cmd["agent"] != "abc123def456" {
		t.Fatalf("and it names this process, got %v", cmd)
	}
	if want := map[string]any{"type": "release", "agent": "abc123def456"}; !reflect.DeepEqual(cmd, want) {
		t.Fatalf("no other agent can be swept by it: got %v want %v", cmd, want)
	}
	if timeout := Payload("a", ExitTimeoutSeconds)["timeout"].(float64); timeout > 1.5 {
		t.Fatalf("the deadline is short, got %v", timeout)
	}
}

type recorder struct {
	mu   sync.Mutex
	seen []map[string]any
}

func (r *recorder) handler(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		r.mu.Lock()
		r.seen = append(r.seen, map[string]any{
			"path": req.URL.Path, "token": req.Header.Get("x-bridge-token"), "body": body,
		})
		r.mu.Unlock()
		if mode == "hang" {
			time.Sleep(2 * time.Second) // past the 1.5 s client deadline
			return
		}
		if mode == "refuse" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok": false, "error": "no lease"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok": true}`))
	}
}

func TestSendExitToLiveBridge(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler("ok"))
	defer srv.Close()

	sent, why := SendExit(srv.URL, "test-token", "abc123def456")
	if !sent || why != "released" {
		t.Fatalf("a live bridge is told: sent=%v why=%q", sent, why)
	}
	if len(rec.seen) != 1 {
		t.Fatalf("one release, not a retry storm: %d requests", len(rec.seen))
	}
	hit := rec.seen[0]
	if hit["path"] != "/request" {
		t.Fatalf("the request path is the bridge's own: %v", hit["path"])
	}
	if hit["token"] != "test-token" {
		t.Fatalf("the token travels with it: %v", hit["token"])
	}
	body := hit["body"].(map[string]any)
	cmd := body["cmd"].(map[string]any)
	if cmd["agent"] != "abc123def456" {
		t.Fatalf("the body is the command that was built: %v", cmd)
	}
}

func TestSendExitRefusalIsReported(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler("refuse"))
	defer srv.Close()

	sent, why := SendExit(srv.URL, "test-token", "abc123def456")
	if sent || why != "refused (HTTP 409)" {
		t.Fatalf("a refusal is reported, never raised: sent=%v why=%q", sent, why)
	}
}

func TestSendExitHungBridgeCannotHangExit(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler("hang"))
	defer srv.Close()

	started := time.Now()
	sent, why := SendExit(srv.URL, "test-token", "abc123def456")
	took := time.Since(started)
	if sent {
		t.Fatal("a hung bridge is not reported as released")
	}
	if !strings.HasPrefix(why, "unreachable") {
		t.Fatalf("the reason says the bridge, not us: %q", why)
	}
	if took > 2500*time.Millisecond {
		t.Fatalf("inside the 1.5 s deadline plus margin, took %v", took)
	}
}

func TestSendExitDeadBridge(t *testing.T) {
	sent, why := Send("http://127.0.0.1:9", "test-token", "abc123def456", 0.3)
	if sent || !strings.HasPrefix(why, "unreachable") {
		t.Fatalf("a dead bridge does not raise: sent=%v why=%q", sent, why)
	}
}

func TestSendExitRefusesRemoteBridge(t *testing.T) {
	sent, why := SendExit("http://10.0.0.5:9777", "test-token", "abc123def456")
	if sent || !strings.Contains(why, "10.0.0.5") {
		t.Fatalf("a remote bridge is refused and named: sent=%v why=%q", sent, why)
	}
}

func TestArmRegistersOnce(t *testing.T) {
	armMu.Lock()
	armed = false
	exitFn = nil
	armMu.Unlock()

	var registered []func()
	register := func(fn func()) { registered = append(registered, fn) }
	first := Arm(func() {}, register)
	second := Arm(func() {}, register)
	if !first || second {
		t.Fatalf("the first arm registers, the second does not: %v %v", first, second)
	}
	if len(registered) != 1 {
		t.Fatalf("exactly one handler is on the way out: %d", len(registered))
	}
}
