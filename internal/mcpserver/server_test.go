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
)

func TestEnsureBridge(t *testing.T) {
	t.Run("already alive does not spawn", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		var spawned int
		s.spawnBridge = func() { spawned++ }

		s.ensureBridge()
		if spawned != 0 {
			t.Fatalf("spawnBridge called %d times, want 0", spawned)
		}
		if s.bridgeTried {
			t.Fatalf("bridgeTried = true, want false when already alive")
		}
	})

	t.Run("spawns once and becomes alive", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setHealth(http.StatusServiceUnavailable, map[string]any{"ok": false})
		s := newTestServer(t, mb)

		var spawned int
		s.spawnBridge = func() {
			spawned++
			mb.setHealth(http.StatusOK, map[string]any{"pollers": 1})
		}

		s.ensureBridge()
		if spawned != 1 {
			t.Fatalf("spawnBridge called %d times, want 1", spawned)
		}
		if !s.bridgeTried {
			t.Fatalf("bridgeTried = false, want true")
		}

		// Calling again even if health drops must not spawn a second time.
		mb.setHealth(http.StatusServiceUnavailable, map[string]any{"ok": false})
		s.ensureBridge()
		if spawned != 1 {
			t.Fatalf("spawnBridge called %d times after retry, want 1", spawned)
		}
	})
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

	t.Run("unreachable bridge returns diagnostic error", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		s.bridgeTried = true
		mb.Close()

		_, err := s.bridge(map[string]any{"type": "list_tabs"}, 1)
		if err == nil || !strings.Contains(err.Error(), "bridge unreachable") {
			t.Fatalf("err = %v, want bridge unreachable", err)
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

	t.Run("HTTP 500 with and without error field", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onRequest(func(w http.ResponseWriter, r *http.Request, rec recordedRequest) {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "bridge exploded"})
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
		if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
			t.Fatalf("err = %v, want HTTP 502 refusal", err)
		}
	})
}

func TestCallRetryAndStalePollerDiagnosis(t *testing.T) {
	t.Run("retries once on withdrawn timeout and succeeds", func(t *testing.T) {
		mb := newMockBridge(t)
		var attempts atomic.Int32
		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			if attempts.Add(1) == 1 {
				return map[string]any{
					"ok":        false,
					"error":     "timeout waiting for extension",
					"started":   false,
					"withdrawn": true,
				}
			}
			return map[string]any{"ok": true, "result": map[string]any{"value": "ok"}}
		})
		s := newTestServer(t, mb)
		tab := int64(101)
		s.attachedTab = &tab

		res, err := s.call(map[string]any{"type": "eval", "expression": "1+1"}, 10)
		if err != nil {
			t.Fatalf("call failed after retry: %v", err)
		}
		m, _ := res.(map[string]any)
		if strAny(m["value"]) != "ok" {
			t.Fatalf("result = %v, want value=ok", res)
		}
		reqs := mb.requests()
		if len(reqs) != 2 {
			t.Fatalf("request count = %d, want 2", len(reqs))
		}
		if reqs[0].Timeout != 10 || reqs[1].Timeout < 45 {
			t.Fatalf("timeouts = (%v, %v), want (10, >=45)", reqs[0].Timeout, reqs[1].Timeout)
		}
		if intVal(reqs[0].Cmd["tabId"]) != 101 {
			t.Fatalf("stamped tabId = %v, want 101", reqs[0].Cmd["tabId"])
		}
	})

	t.Run("does not retry when command already started", func(t *testing.T) {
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

		_, err := s.call(map[string]any{"type": "eval", "expression": "1"}, 5)
		if err == nil || !strings.Contains(err.Error(), "It started, so it may still finish") {
			t.Fatalf("err = %v, want started timeout diagnostic", err)
		}
		if got := len(mb.requests()); got != 1 {
			t.Fatalf("request count = %d, want 1 (must not retry started command)", got)
		}
	})

	t.Run("timeout surfaces stale-poller diagnosis from /health", func(t *testing.T) {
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

		_, err := s.call(map[string]any{"type": "eval", "expression": "1"}, 5)
		if err == nil || !strings.Contains(err.Error(), "polling with a token the bridge refuses") {
			t.Fatalf("err = %v, want stale-poller diagnosis", err)
		}
	})

	t.Run("non-timeout bridge errors", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			return map[string]any{"ok": false, "error": "custom failure"}
		})
		s := newTestServer(t, mb)

		if _, err := s.call(map[string]any{"type": "eval"}, 5); err == nil || err.Error() != "custom failure" {
			t.Fatalf("err = %v, want custom failure", err)
		}

		mb.onCmd("eval", func(cmd map[string]any) map[string]any {
			return map[string]any{"ok": false}
		})
		if _, err := s.call(map[string]any{"type": "eval"}, 5); err == nil || err.Error() != "unknown bridge error" {
			t.Fatalf("err = %v, want unknown bridge error", err)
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
		if err == nil || !strings.Contains(err.Error(), "no web tabs open in Dia") {
			t.Fatalf("err = %v, want no web tabs open in Dia", err)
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

func TestCDPAndEnsureDOM(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)

	mb.onCDP("Page.getFrameTree", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"result": map[string]any{"frame": "root"}},
		}
	})
	res, err := s.cdp("Page.getFrameTree", nil, 0)
	if err != nil || strAny(res["frame"]) != "root" {
		t.Fatalf("cdp unwrapped = (%v, %v), want frame=root", res, err)
	}

	mb.onCDP("Custom.flat", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"direct": true},
		}
	})
	res, err = s.cdp("Custom.flat", map[string]any{"a": 1}, 5)
	if err != nil || !truthy(res["direct"]) {
		t.Fatalf("cdp flat = (%v, %v), want direct=true", res, err)
	}

	mb.onCDP("Custom.nonMapInner", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"result": "not-a-map"},
		}
	})
	res, err = s.cdp("Custom.nonMapInner", nil, 0)
	if err != nil || len(res) != 0 {
		t.Fatalf("cdp non-map inner = (%v, %v), want empty map", res, err)
	}

	mb.onCDP("Custom.errObj", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"error": map[string]any{"message": "no such node"}},
		}
	})
	if _, err := s.cdp("Custom.errObj", nil, 0); err == nil || !strings.Contains(err.Error(), "Custom.errObj failed: no such node") {
		t.Fatalf("cdp error object = %v, want message", err)
	}

	mb.onCDP("Custom.errStr", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"error": "plain cdp err"},
		}
	})
	if _, err := s.cdp("Custom.errStr", nil, 0); err == nil || !strings.Contains(err.Error(), "Custom.errStr failed: plain cdp err") {
		t.Fatalf("cdp error string = %v, want plain cdp err", err)
	}

	if err := s.ensureDOM(); err != nil {
		t.Fatalf("ensureDOM failed: %v", err)
	}
	domCalls := mb.cdpCalls("DOM.getDocument")
	if len(domCalls) != 1 || intVal(domCalls[0]["depth"]) != 1 {
		t.Fatalf("DOM.getDocument calls = %v, want depth=1", domCalls)
	}
}

func TestUIDNodeResolveObjectAndCallOnElement(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	s.uids["1_1"] = 42

	id, err := s.uidNode("1_1")
	if err != nil || id != 42 {
		t.Fatalf("uidNode(1_1) = (%d, %v), want (42, nil)", id, err)
	}
	if _, err := s.uidNode("missing"); err == nil || !strings.Contains(err.Error(), `unknown uid "missing"`) {
		t.Fatalf("uidNode(missing) err = %v, want unknown uid", err)
	}

	mb.onCDP("DOM.resolveNode", func(params map[string]any) map[string]any {
		if intVal(params["backendNodeId"]) == 42 {
			return map[string]any{
				"ok":     true,
				"result": map[string]any{"object": map[string]any{"objectId": "obj-42"}},
			}
		}
		return map[string]any{"ok": true, "result": map[string]any{}}
	})

	objID, err := s.resolveObject(42)
	if err != nil || objID != "obj-42" {
		t.Fatalf("resolveObject(42) = (%q, %v), want obj-42", objID, err)
	}
	if _, err := s.resolveObject(99); err == nil || !strings.Contains(err.Error(), "could not resolve") {
		t.Fatalf("resolveObject(99) err = %v, want could not resolve", err)
	}

	// callOnElement success with args
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"result": map[string]any{"value": "clicked-label"}})
	})
	val, err := s.callOnElement(42, "function(x){return x;}", []any{"hello"})
	if err != nil || val != "clicked-label" {
		t.Fatalf("callOnElement = (%v, %v), want clicked-label", val, err)
	}
	calls := mb.cdpCalls("Runtime.callFunctionOn")
	if len(calls) != 1 || strAny(calls[0]["objectId"]) != "obj-42" {
		t.Fatalf("Runtime.callFunctionOn params = %v", calls)
	}
	args, _ := calls[0]["arguments"].([]any)
	if len(args) != 1 || strAny(args[0].(map[string]any)["value"]) != "hello" {
		t.Fatalf("Runtime.callFunctionOn arguments = %v, want [{value: hello}]", args)
	}

	// callOnElement exception with description
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"exceptionDetails": map[string]any{
					"text":      "Uncaught",
					"exception": map[string]any{"description": "TypeError: boom"},
				},
			},
		}
	})
	if _, err := s.callOnElement(42, "function(){}", nil); err == nil || err.Error() != "TypeError: boom" {
		t.Fatalf("callOnElement exception desc err = %v, want TypeError: boom", err)
	}

	// callOnElement exception fallback to text when description is missing
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"exceptionDetails": map[string]any{
					"text": "Uncaught SyntaxError",
				},
			},
		}
	})
	if _, err := s.callOnElement(42, "function(){}", nil); err == nil || err.Error() != "Uncaught SyntaxError" {
		t.Fatalf("callOnElement exception text fallback err = %v, want Uncaught SyntaxError", err)
	}
}

func TestElemBox(t *testing.T) {
	t.Run("content quad", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCDP("DOM.getBoxModel", func(params map[string]any) map[string]any {
			return map[string]any{
				"ok": true,
				"result": map[string]any{
					"model": map[string]any{
						"content": []any{10.0, 20.0, 110.0, 20.0, 110.0, 70.0, 10.0, 70.0},
					},
				},
			}
		})
		s := newTestServer(t, mb)

		b, err := s.elemBox(7)
		if err != nil {
			t.Fatalf("elemBox failed: %v", err)
		}
		if b.X != 60 || b.Y != 45 || b.Width != 100 || b.Height != 50 {
			t.Fatalf("box = %+v, want X=60 Y=45 Width=100 Height=50", b)
		}
	})

	t.Run("falls back to border quad", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCDP("DOM.getBoxModel", func(params map[string]any) map[string]any {
			return map[string]any{
				"ok": true,
				"result": map[string]any{
					"model": map[string]any{
						"content": []any{},
						"border":  []any{4.0, 8.0, 24.0, 8.0, 24.0, 18.0, 4.0, 18.0},
					},
				},
			}
		})
		s := newTestServer(t, mb)

		b, err := s.elemBox(7)
		if err != nil {
			t.Fatalf("elemBox border fallback failed: %v", err)
		}
		if b.X != 14 || b.Y != 13 || b.Width != 20 || b.Height != 10 {
			t.Fatalf("box = %+v, want X=14 Y=13 Width=20 Height=10", b)
		}
	})

	t.Run("missing quad returns error", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCDP("DOM.getBoxModel", func(params map[string]any) map[string]any {
			return map[string]any{
				"ok":     true,
				"result": map[string]any{"model": map[string]any{}},
			}
		})
		s := newTestServer(t, mb)

		if _, err := s.elemBox(7); err == nil || !strings.Contains(err.Error(), "no box") {
			t.Fatalf("elemBox missing quad err = %v, want no box", err)
		}
	})
}

func TestMouseAndPressKey(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)

	if err := s.mouse("mousePressed", 12, 34, "", 0); err != nil {
		t.Fatalf("mousePressed failed: %v", err)
	}
	if err := s.mouse("mouseReleased", 12, 34, "right", 2); err != nil {
		t.Fatalf("mouseReleased failed: %v", err)
	}
	mouseCalls := mb.cdpCalls("Input.dispatchMouseEvent")
	if len(mouseCalls) != 2 {
		t.Fatalf("mouse calls = %d, want 2", len(mouseCalls))
	}
	if strAny(mouseCalls[0]["button"]) != "left" || intVal(mouseCalls[0]["clickCount"]) != 1 || intVal(mouseCalls[0]["buttons"]) != 1 {
		t.Fatalf("mousePressed params = %v", mouseCalls[0])
	}
	if strAny(mouseCalls[1]["button"]) != "right" || intVal(mouseCalls[1]["clickCount"]) != 2 || intVal(mouseCalls[1]["buttons"]) != 0 {
		t.Fatalf("mouseReleased params = %v", mouseCalls[1])
	}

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
