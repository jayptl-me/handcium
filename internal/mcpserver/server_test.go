package mcpserver

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

func TestEnsureBridge(t *testing.T) {
	down := map[string]any{"ok": false}
	t.Run("already alive does not spawn", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		s.spawnBridge = func() { t.Error("spawned beside a live bridge") }
		s.ensureBridge()
	})

	t.Run("a bridge that stopped is started again, every time", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		s.startPause, s.startWait = 300*time.Millisecond, 2*time.Second
		var spawned int
		s.spawnBridge = func() {
			spawned++
			mb.setHealth(http.StatusOK, map[string]any{"pollers": 1})
		}
		for want := 1; want <= 3; want++ {
			mb.setHealth(http.StatusServiceUnavailable, down)
			s.ensureBridge()
			if spawned != want || !s.bridgeAlive() {
				t.Fatalf("stop %d: spawned %d times, alive=%v", want, spawned, s.bridgeAlive())
			}
		}
	})

	t.Run("a start that does not take is retried after a pause", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setHealth(http.StatusServiceUnavailable, down)
		s := newTestServer(t, mb)
		s.startPause, s.startWait = 400*time.Millisecond, 3*time.Second
		var at []time.Time
		s.spawnBridge = func() {
			at = append(at, time.Now())
			if len(at) == 2 {
				mb.setHealth(http.StatusOK, map[string]any{"pollers": 1})
			}
		}
		s.ensureBridge()
		if len(at) != 2 || at[1].Sub(at[0]) < s.startPause {
			t.Fatalf("starts = %v, want two with a pause between", at)
		}
	})

	t.Run("a bridge that refuses the token is not a missing bridge", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setHealth(http.StatusForbidden, down)
		s := newTestServer(t, mb)
		s.spawnBridge = func() { t.Error("spawned beside a live bridge") }
		s.ensureBridge()
	})
}

// The bridge may stop between the health check and the command. It says so
// before it takes the command, so that one case is safe to send again.
func TestCommandMeetsAStoppingBridge(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	var n atomic.Int32
	mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "scopedProtocol": lease.ScopedProtocol,
				"code": "ERR_BRIDGE_STOPPING", "error": "stopping"})
			return
		}
		scopedReply(w, rec.Cmd, map[string]any{"ok": true, "result": []any{}})
	})
	if _, err := s.bridge(map[string]any{"type": "list_tabs"}, 5); err != nil || n.Load() != 2 {
		t.Fatalf("err=%v sends=%d, want one clean retry", err, n.Load())
	}
}

// Once a session has worked in a profile it keeps naming it, so a bridge that
// restarted and forgot the session cannot put it in another profile.
func TestSessionKeepsNamingItsProfile(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": scopedReceiptID, "lease": 1,
			"scopedProtocol": lease.ScopedProtocol, "result": []any{}, "profile": "Personal"})
	})
	for i := 0; i < 2; i++ {
		if _, err := s.bridge(map[string]any{"type": "list_tabs"}, 5); err != nil {
			t.Fatal(err)
		}
	}
	got := mb.cmdsOfType("list_tabs")
	if got[0]["targetProfile"] != nil || got[1]["targetProfile"] != "Personal" {
		t.Fatalf("named profiles = %v then %v", got[0]["targetProfile"], got[1]["targetProfile"])
	}
	t.Setenv("HANDCIUM_TARGET_PROFILE", "Professional")
	if _, err := s.bridge(map[string]any{"type": "list_tabs"}, 5); err != nil {
		t.Fatal(err)
	}
	if got := mb.cmdsOfType("list_tabs")[2]["targetProfile"]; got != "Professional" {
		t.Fatalf("a named profile was overridden: %v", got)
	}
}

func TestBridgeTransportErrorsAndTokenRefusal(t *testing.T) {
	t.Run("refuses non-loopback URL without sending", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		s.bridgeURL = "https://example.com:9777"

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || !strings.Contains(err.Error(), "refused") {
			t.Fatalf("err = %v, want URL refusal", err)
		}
		if got := len(mb.requests()); got != 0 {
			t.Fatalf("recorded %d requests, want 0", got)
		}
	})

	t.Run("a bridge that cannot be started is a plain failure", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		mb.Close()

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 1)
		if err == nil || !strings.Contains(err.Error(), "ERR_BRIDGE_DOWN") || !strings.Contains(err.Error(), "nothing was sent") {
			t.Fatalf("err = %v, want ERR_BRIDGE_DOWN", err)
		}
	})

	t.Run("a connection lost after sending is unconfirmed and never replayed", func(t *testing.T) {
		mb := newMockBridge(t)
		var n atomic.Int32
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			n.Add(1)
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
		})
		s := newTestServer(t, mb)
		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 1)
		if err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_UNCONFIRMED") || n.Load() != 1 {
			t.Fatalf("err = %v after %d sends, want ERR_SCOPED_UNCONFIRMED after one", err, n.Load())
		}
	})

	t.Run("HTTP 401 token error returns TokenRefusal", func(t *testing.T) {
		t.Setenv("DIA_BRIDGE_TOKEN", "bad-token")
		mb := newMockBridge(t)
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid token"})
		})
		s := newTestServer(t, mb)

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || !strings.Contains(err.Error(), "hold different tokens") {
			t.Fatalf("err = %v, want TokenRefusal", err)
		}
		reqs := mb.requests()
		if len(reqs) != 1 || reqs[0].Token != "bad-token" {
			t.Fatalf("recorded token = %q, want bad-token", reqs[0].Token)
		}
	})

	t.Run("HTTP 403 empty error returns TokenRefusal", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusForbidden)
		})
		s := newTestServer(t, mb)

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || !strings.Contains(err.Error(), "hold different tokens") {
			t.Fatalf("err = %v, want TokenRefusal", err)
		}
	})

	t.Run("HTTP 403 origin refusal surfaces its own sentence", func(t *testing.T) {
		// The bridge writes a host or origin refusal without a scopedProtocol,
		// so the status check must not replace its reason with the token repair.
		mb := newMockBridge(t)
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "forbidden: untrusted Origin header"})
		})
		s := newTestServer(t, mb)

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || !strings.Contains(err.Error(), "untrusted Origin header") {
			t.Fatalf("err = %v, want the origin refusal's own sentence", err)
		}
		if strings.Contains(err.Error(), "hold different tokens") {
			t.Fatalf("err = %v, the token repair was pasted onto an origin refusal", err)
		}
	})

	t.Run("HTTP 409 reload refusal surfaces its own sentence", func(t *testing.T) {
		// A 409 refusal carries its reason in the body and no scopedProtocol,
		// so the receipt check must not bury it under "missing receipt".
		mb := newMockBridge(t)
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "the browser is still running 2 command(s), so a reload now can leave it silent."})
		})
		s := newTestServer(t, mb)

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || !strings.Contains(err.Error(), "still running 2 command(s)") {
			t.Fatalf("err = %v, want the reload refusal's own sentence", err)
		}
		if strings.Contains(err.Error(), "missing versioned bridge receipt") {
			t.Fatalf("err = %v, the receipt line replaced the reason", err)
		}
	})

	t.Run("HTTP 500 scoped error surfaces, empty 502 is missing receipt", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "012345abcdef", "lease": 1, "scopedProtocol": lease.ScopedProtocol,
				"ok": false, "error": "bridge exploded",
			})
		})
		s := newTestServer(t, mb)

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || err.Error() != "bridge exploded" {
			t.Fatalf("err = %v, want 'bridge exploded'", err)
		}

		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusBadGateway)
		})
		_, err = s.bridge(map[string]any{"type": "list_tabs"}, 5)
		if err == nil || !strings.Contains(err.Error(), "missing versioned bridge receipt") {
			t.Fatalf("err = %v, want missing receipt refusal", err)
		}
	})
}

func TestCallNeverRetriesScopedCommands(t *testing.T) {
	t.Run("withdrawn timeout is not retried", func(t *testing.T) {
		mb := newMockBridge(t)
		var attempts atomic.Int32
		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			attempts.Add(1)
			return map[string]any{
				"ok":        false,
				"error":     "timeout waiting for extension",
				"started":   false,
				"withdrawn": true,
			}
		})
		s := newTestServer(t, mb)
		tab := int64(101)
		s.attachedTab = &tab

		if _, err := s.call(map[string]any{"type": "eval", "expression": "1+1"}, 10); err == nil ||
			!strings.Contains(err.Error(), "timeout waiting for extension") {
			t.Fatalf("call err = %v, want scoped timeout surfaced once", err)
		}
		reqs := mb.requests()
		if len(reqs) != 1 || attempts.Load() != 1 {
			t.Fatalf("request count = %d (attempts %d), want 1 with no replay", len(reqs), attempts.Load())
		}
		if reqs[0].Timeout != 10 {
			t.Fatalf("timeout = %v, want 10", reqs[0].Timeout)
		}
		if intVal(reqs[0].Cmd["tabId"]) != 101 {
			t.Fatalf("stamped tabId = %v, want 101", reqs[0].Cmd["tabId"])
		}
	})

	t.Run("started timeout is not retried either", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			return map[string]any{
				"ok":        false,
				"error":     "timeout waiting for extension",
				"started":   true,
				"withdrawn": false,
			}
		})
		s := newTestServer(t, mb)
		tab := int64(101)
		s.attachedTab = &tab

		_, err := s.call(map[string]any{"type": "eval", "expression": "1"}, 5)
		if err == nil || !strings.Contains(err.Error(), "timeout waiting for extension") {
			t.Fatalf("err = %v, want scoped timeout surfaced once", err)
		}
		if got := len(mb.requests()); got != 1 {
			t.Fatalf("request count = %d, want 1 (must not retry started command)", got)
		}
	})

	t.Run("timeout gets no stale-poller diagnosis or replay", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setHealth(http.StatusOK, map[string]any{
			"pollers":                  0,
			"refused_polls":            3,
			"last_refused_seconds_ago": 5.0,
			"refused_since_poll":       true,
			"last_poll_seconds_ago":    90.0,
		})
		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			return map[string]any{
				"ok":        false,
				"error":     "timeout waiting for extension",
				"started":   false,
				"withdrawn": false,
			}
		})
		s := newTestServer(t, mb)
		tab := int64(101)
		s.attachedTab = &tab

		_, err := s.call(map[string]any{"type": "eval", "expression": "1"}, 5)
		if err == nil || !strings.Contains(err.Error(), "timeout waiting for extension") {
			t.Fatalf("err = %v, want scoped timeout surfaced once", err)
		}
		if got := len(mb.requests()); got != 1 {
			t.Fatalf("request count = %d, want 1 (no health-based replay)", got)
		}
	})

	t.Run("non-timeout bridge errors", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			return map[string]any{"ok": false, "error": "custom failure"}
		})
		s := newTestServer(t, mb)
		tab := int64(101)
		s.attachedTab = &tab

		if _, err := s.call(map[string]any{"type": "eval"}, 5); err == nil || err.Error() != "custom failure" {
			t.Fatalf("err = %v, want custom failure", err)
		}

		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			return map[string]any{"ok": false}
		})
		if _, err := s.call(map[string]any{"type": "eval"}, 5); err == nil ||
			!strings.Contains(err.Error(), "scoped browser command was not confirmed; do not replay") {
			t.Fatalf("err = %v, want scoped unconfirmed refusal", err)
		}
	})
}

func TestUsePage(t *testing.T) {
	t.Run("unknown pageId returns explicit error", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		bad := int64(999)

		_, err := s.usePage(&bad)
		if err == nil || !strings.Contains(err.Error(), "unknown pageId 999") {
			t.Fatalf("err = %v, want unknown pageId 999", err)
		}
	})

	t.Run("empty tab list returns no web tabs error", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs()
		s := newTestServer(t, mb)

		_, err := s.usePage(nil)
		if err == nil || !strings.Contains(err.Error(), "no web tabs open in the browser") {
			t.Fatalf("err = %v, want no web tabs open in the browser", err)
		}
	})

	t.Run("attaches and activates once per tab", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs(
			map[string]any{"tabId": 101, "title": "One", "url": "https://one.test"},
			map[string]any{"tabId": 202, "title": "Two", "url": "https://two.test"},
		)
		s := newTestServer(t, mb)

		pid, err := s.usePage(nil)
		if err != nil {
			t.Fatalf("usePage(nil) failed: %v", err)
		}
		if pid != 2 {
			t.Fatalf("pid = %d, want 2 (highest pageId)", pid)
		}
		// Second call on same page should not re-attach or re-activate.
		pid2, err := s.usePage(nil)
		if err != nil || pid2 != 2 {
			t.Fatalf("second usePage(nil) = (%d, %v), want (2, nil)", pid2, err)
		}
		if got := len(mb.cmdsOfType("attach")); got != 1 {
			t.Fatalf("attach calls = %d, want 1", got)
		}
		if got := len(mb.cmdsOfType("activate_tab")); got != 1 {
			t.Fatalf("activate_tab calls = %d, want 1", got)
		}

		// Switching to page 1 attaches and activates tab 101.
		p1 := int64(1)
		if _, err := s.usePage(&p1); err != nil {
			t.Fatalf("usePage(1) failed: %v", err)
		}
		if got := len(mb.cmdsOfType("attach")); got != 2 {
			t.Fatalf("attach calls after switch = %d, want 2", got)
		}
		if got := len(mb.cmdsOfType("activate_tab")); got != 2 {
			t.Fatalf("activate_tab calls after switch = %d, want 2", got)
		}
	})
}

func TestCDPScopedAllowlist(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	tab := int64(101)
	s.attachedTab = &tab

	mb.onCDP("Page.reload", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"frame": "root"})
	})
	res, err := s.cdp("Page.reload", nil, 0)
	if err != nil || strAny(res["frame"]) != "root" {
		t.Fatalf("cdp unwrapped = (%v, %v), want frame=root", res, err)
	}

	mb.onCDP("Input.insertText", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"direct": true},
		}
	})
	res, err = s.cdp("Input.insertText", map[string]any{"text": "hi"}, 5)
	if err != nil || !sysutil.StrictBool(res["direct"]) {
		t.Fatalf("cdp flat = (%v, %v), want direct=true", res, err)
	}

	mb.onCDP("Input.dispatchMouseEvent", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"result": "not-a-map"},
		}
	})
	res, err = s.cdp("Input.dispatchMouseEvent", nil, 0)
	if err != nil || len(res) != 0 {
		t.Fatalf("cdp non-map inner = (%v, %v), want empty map", res, err)
	}

	mb.onCDP("Page.reload", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"error": map[string]any{"message": "no such node"}},
		}
	})
	if _, err := s.cdp("Page.reload", nil, 0); err == nil || !strings.Contains(err.Error(), "Page.reload failed: no such node") {
		t.Fatalf("cdp error object = %v, want message", err)
	}

	mb.onCDP("Page.reload", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"error": "plain cdp err"},
		}
	})
	if _, err := s.cdp("Page.reload", nil, 0); err == nil || !strings.Contains(err.Error(), "Page.reload failed: plain cdp err") {
		t.Fatalf("cdp error string = %v, want plain cdp err", err)
	}

	// Methods outside the scoped allowlist are refused before dispatch.
	before := len(mb.requests())
	for _, method := range []string{"Page.getFrameTree", "DOM.resolveNode", "Runtime.callFunctionOn"} {
		if _, err := s.cdp(method, nil, 0); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("cdp(%s) err = %v, want ERR_SCOPED_CAPABILITY", method, err)
		}
	}
	if got := len(mb.requests()); got != before {
		t.Fatalf("refused CDP dispatched %d requests, want 0", got-before)
	}
}

func TestPressKey(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	tab := int64(101)
	s.attachedTab = &tab

	// Known key ("Enter")
	if err := s.pressKey("Enter"); err != nil {
		t.Fatalf("pressKey(Enter) failed: %v", err)
	}
	// Single rune ("a")
	if err := s.pressKey("a"); err != nil {
		t.Fatalf("pressKey(a) failed: %v", err)
	}
	// Modifier combo ("Control+Shift+a") -> modifiers = 2|8 = 10, no text field
	if err := s.pressKey("Control+Shift+a"); err != nil {
		t.Fatalf("pressKey(Control+Shift+a) failed: %v", err)
	}
	// Literal "+" key -> modifiers = 0, base = "+", text = "+"
	if err := s.pressKey("+"); err != nil {
		t.Fatalf("pressKey(+) failed: %v", err)
	}
	// Shift++" -> modifiers = 8, base = "+", text = "+"
	if err := s.pressKey("Shift++"); err != nil {
		t.Fatalf("pressKey(Shift++) failed: %v", err)
	}
	// Shift+A -> modifiers = 8, base = "A", code = 'A', text = "A"
	if err := s.pressKey("Shift+A"); err != nil {
		t.Fatalf("pressKey(Shift+A) failed: %v", err)
	}

	keyCalls := mb.cdpCalls("Input.dispatchKeyEvent")
	if len(keyCalls) != 12 {
		t.Fatalf("key calls = %d, want 12", len(keyCalls))
	}
	if strAny(keyCalls[0]["type"]) != "keyDown" || strAny(keyCalls[1]["type"]) != "keyUp" ||
		intVal(keyCalls[0]["windowsVirtualKeyCode"]) != 13 || strAny(keyCalls[0]["text"]) != "\r" {
		t.Fatalf("Enter events = %v, %v", keyCalls[0], keyCalls[1])
	}
	if intVal(keyCalls[2]["windowsVirtualKeyCode"]) != int64('A') || strAny(keyCalls[2]["text"]) != "a" {
		t.Fatalf("single rune event = %v", keyCalls[2])
	}
	if intVal(keyCalls[4]["modifiers"]) != 10 || intVal(keyCalls[4]["windowsVirtualKeyCode"]) != int64('A') {
		t.Fatalf("Control+Shift+a event = %v, want modifiers=10 vk='A'", keyCalls[4])
	}
	if _, hasText := keyCalls[4]["text"]; hasText {
		t.Fatalf("Control+Shift+a unexpectedly set text = %v", keyCalls[4]["text"])
	}
	if strAny(keyCalls[6]["key"]) != "+" || intVal(keyCalls[6]["modifiers"]) != 0 ||
		intVal(keyCalls[6]["windowsVirtualKeyCode"]) != int64('+') || strAny(keyCalls[6]["text"]) != "+" {
		t.Fatalf("+ event = %v", keyCalls[6])
	}
	if strAny(keyCalls[8]["key"]) != "+" || intVal(keyCalls[8]["modifiers"]) != 8 ||
		intVal(keyCalls[8]["windowsVirtualKeyCode"]) != int64('+') || strAny(keyCalls[8]["text"]) != "+" {
		t.Fatalf("Shift++ event = %v", keyCalls[8])
	}
	if strAny(keyCalls[10]["key"]) != "A" || intVal(keyCalls[10]["modifiers"]) != 8 ||
		intVal(keyCalls[10]["windowsVirtualKeyCode"]) != int64('A') || strAny(keyCalls[10]["text"]) != "A" {
		t.Fatalf("Shift+A event = %v", keyCalls[10])
	}
}

func TestBridgeToken(t *testing.T) {
	t.Run("trims whitespace from DIA_BRIDGE_TOKEN", func(t *testing.T) {
		t.Setenv("DIA_BRIDGE_TOKEN", "  secret-token \n\t")
		t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")
		t.Setenv("DIA_BRIDGE_TOKEN_FILE", "")
		if got := bridgeToken(); got != "secret-token" {
			t.Fatalf("bridgeToken() = %q, want %q", got, "secret-token")
		}
	})

	t.Run("whitespace-only DIA_BRIDGE_TOKEN falls back to DIA_BRIDGE_TOKEN_PATH before DIA_BRIDGE_TOKEN_FILE", func(t *testing.T) {
		dir := t.TempDir()
		pathFile := filepath.Join(dir, "path.token")
		fileFile := filepath.Join(dir, "file.token")
		if err := os.WriteFile(pathFile, []byte("  from-path \n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fileFile, []byte("from-file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DIA_BRIDGE_TOKEN", "   \n\t ")
		t.Setenv("DIA_BRIDGE_TOKEN_PATH", pathFile)
		t.Setenv("DIA_BRIDGE_TOKEN_FILE", fileFile)

		if got := bridgeToken(); got != "from-path" {
			t.Fatalf("bridgeToken() = %q, want %q", got, "from-path")
		}
	})

	t.Run("falls back to DIA_BRIDGE_TOKEN_FILE when DIA_BRIDGE_TOKEN_PATH is unset", func(t *testing.T) {
		dir := t.TempDir()
		fileFile := filepath.Join(dir, "file.token")
		if err := os.WriteFile(fileFile, []byte("  from-file \n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DIA_BRIDGE_TOKEN", "")
		t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")
		t.Setenv("DIA_BRIDGE_TOKEN_FILE", fileFile)

		if got := bridgeToken(); got != "from-file" {
			t.Fatalf("bridgeToken() = %q, want %q", got, "from-file")
		}
	})
}

func TestPureHelpers(t *testing.T) {
	orig := map[string]any{"a": 1, "b": "two"}
	cp := cloneMap(orig)
	cp["a"] = 99
	cp["c"] = true
	if orig["a"] != 1 {
		t.Fatalf("cloneMap mutated original: %v", orig)
	}
	if _, has := orig["c"]; has {
		t.Fatalf("cloneMap added key to original: %v", orig)
	}

	if got := minF([]float64{5, -2, 3, -2}); got != -2 {
		t.Fatalf("minF = %v, want -2", got)
	}
	if got := maxF([]float64{5, -2, 9.5, 3}); got != 9.5 {
		t.Fatalf("maxF = %v, want 9.5", got)
	}
	if got := num("bad", 7, 0, 10); got != 7 {
		t.Fatalf("num(non-number) = %v, want 7", got)
	}
	if got := num(math.NaN(), 7, 0, 10); got != 7 {
		t.Fatalf("num(NaN) = %v, want 7", got)
	}
	if got := num(25, 7, 0, 10); got != 10 {
		t.Fatalf("num(25) = %v, want 10", got)
	}
	if got := num(-5, 7, 0, 10); got != 0 {
		t.Fatalf("num(-5) = %v, want 0", got)
	}
}

func TestBridgeTokenPrecedenceAndDeepWalkUp(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/jayptl-me/handcium\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".bridge-token"), []byte("walkup-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "a", "b", "c", "d")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DIA_BRIDGE_TOKEN", "")
	t.Setenv("DIA_BRIDGE_TOKEN_FILE", "")
	if got := bridgeToken(); got != "walkup-tok" {
		t.Fatalf("bridgeToken() deep walk-up = %q, want walkup-tok", got)
	}

	customFile := filepath.Join(t.TempDir(), "custom-tok")
	if err := os.WriteFile(customFile, []byte("file-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIA_BRIDGE_TOKEN_FILE", customFile)
	if got := bridgeToken(); got != "file-tok" {
		t.Fatalf("bridgeToken() DIA_BRIDGE_TOKEN_FILE = %q, want file-tok", got)
	}

	t.Setenv("DIA_BRIDGE_TOKEN", "literal-tok")
	if got := bridgeToken(); got != "literal-tok" {
		t.Fatalf("bridgeToken() DIA_BRIDGE_TOKEN = %q, want literal-tok", got)
	}
}

func TestScopedCommandTargetEnvAttachment(t *testing.T) {
	s := New()
	clearTargetEnv := func() {
		t.Setenv("HANDCIUM_TARGET_WORKER", "")
		t.Setenv("HANDCIUM_TARGET_PROFILE", "")
		t.Setenv("DIA_TARGET_WORKER", "")
		t.Setenv("DIA_TARGET_PROFILE", "")
	}

	clearTargetEnv()
	env, err := s.scopedCommand(map[string]any{"type": "status"})
	if err != nil {
		t.Fatal(err)
	}
	inner, _ := env["command"].(map[string]any)
	if inner["type"] != "status" || inner["agent"] != s.owner {
		t.Fatalf("base scoped envelope = %v", env)
	}
	if _, ok := inner["targetWorker"]; ok {
		t.Fatalf("unset env must not attach targetWorker: %v", inner)
	}
	if _, ok := inner["targetProfile"]; ok {
		t.Fatalf("unset env must not attach targetProfile: %v", inner)
	}

	t.Setenv("HANDCIUM_TARGET_WORKER", " worker-1 ")
	t.Setenv("HANDCIUM_TARGET_PROFILE", "Work")
	env, err = s.scopedCommand(map[string]any{"type": "status"})
	if err != nil {
		t.Fatal(err)
	}
	inner, _ = env["command"].(map[string]any)
	if inner["targetWorker"] != "worker-1" || inner["targetProfile"] != "Work" {
		t.Fatalf("target env not attached: %v", inner)
	}
	if env["type"] != "handcium.scoped.v1" {
		t.Fatalf("envelope type = %v", env["type"])
	}

	// Caller-supplied target fields are preserved when env is unset.
	clearTargetEnv()
	env, err = s.scopedCommand(map[string]any{
		"type": "status", "targetWorker": "caller-worker", "targetProfile": "Personal",
	})
	if err != nil {
		t.Fatal(err)
	}
	inner, _ = env["command"].(map[string]any)
	if inner["targetWorker"] != "caller-worker" || inner["targetProfile"] != "Personal" {
		t.Fatalf("caller target fields not preserved: %v", inner)
	}
}
