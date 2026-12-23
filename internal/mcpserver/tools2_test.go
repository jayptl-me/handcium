package mcpserver

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayptl-me/handcium/internal/sysutil"
)

func int64Ptr(v int64) *int64       { return &v }
func float64Ptr(v float64) *float64 { return &v }
func strPtrVal(v string) *string    { return &v }

func refusedByScoped(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}

func trafficBridge(t *testing.T) (*mockBridge, *Server) {
	t.Helper()
	mb := newMockBridge(t)
	mb.onCmd("network", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"requests": []any{
			map[string]any{"requestId": "a", "method": "GET", "url": "https://x.test/", "status": 200, "type": "Document", "bytes": 10},
			map[string]any{"requestId": "b", "method": "POST", "url": "https://x.test/api", "status": 500, "type": "Fetch", "bytes": 20},
		}}}
	})
	mb.onCmd("body", func(cmd map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"body": "body of " + strAny(cmd["requestId"])}}
	})
	mb.onCmd("console", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"entries": []any{
			map[string]any{"level": "log", "text": "ready"}, map[string]any{"level": "error", "text": "broken"},
		}}}
	})
	return mb, newTestServer(t, mb)
}

func TestNetworkToolsReadTheOwnedTab(t *testing.T) {
	mb, s := trafficBridge(t)
	out, err := s.listNetwork(netListIn{Types: []string{"FETCH"}})
	if err != nil || !strings.Contains(out, "reqid=2 POST https://x.test/api") || strings.Contains(out, "reqid=1") {
		t.Fatalf("list = %q, %v", out, err)
	}
	for _, in := range []netListIn{{PageSize: -5}, {PageSize: 1, PageIdx: -3}, {PageSize: 10, PageIdx: 5}} {
		if _, err := s.listNetwork(in); err != nil {
			t.Fatalf("list %+v: %v", in, err)
		}
	}
	out, err = s.getNetwork(netGetIn{ReqID: int64Ptr(2)})
	if err != nil || !strings.Contains(out, "status: 500") || !strings.Contains(out, "body of b") {
		t.Fatalf("get = %q, %v", out, err)
	}
	if _, err := s.getNetwork(netGetIn{ReqID: int64Ptr(3)}); err == nil {
		t.Fatal("accepted a request number that does not exist")
	}
	for _, kind := range []string{"network", "body"} {
		for _, c := range mb.cmdsOfType(kind) {
			if intVal(c["tabId"]) != 101 || c["requireOwner"] != true {
				t.Fatalf("%s did not name an owned tab: %v", kind, c)
			}
		}
	}
}

func TestConsoleToolsReadTheOwnedTab(t *testing.T) {
	mb, s := trafficBridge(t)
	out, err := s.listConsole(consoleListIn{Types: []string{"ERROR"}})
	if err != nil || !strings.Contains(out, "msgid=2 [error] broken") || strings.Contains(out, "ready") {
		t.Fatalf("list = %q, %v", out, err)
	}
	out, err = s.getConsole(consoleGetIn{MsgID: 1})
	if err != nil || !strings.Contains(out, "ready") {
		t.Fatalf("get = %q, %v", out, err)
	}
	if c := mb.cmdsOfType("console"); len(c) == 0 || intVal(c[0]["tabId"]) != 101 || c[0]["requireOwner"] != true {
		t.Fatalf("console did not name an owned tab: %v", c)
	}
}

func TestHistoryFromAnotherTabIsRefused(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("network", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"tabId": 999, "requests": []any{}}}
	})
	if _, err := newTestServer(t, mb).listNetwork(netListIn{}); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
		t.Fatalf("err = %v, want an unconfirmed target", err)
	}
}

func TestDiaDomRefusedByScopedProtocol(t *testing.T) {
	s := New()
	if _, err := s.call(map[string]any{"type": "dom_read", "tabId": 101}, 1); err == nil || !strings.Contains(err.Error(), "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("dom_read err = %v, want ERR_SCOPED_CAPABILITY", err)
	}
}

func TestClaimReleaseAndDetach(t *testing.T) {
	t.Run("claim existing tabId", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setTabs(map[string]any{"tabId": 101, "windowId": 10, "title": "Example", "url": "https://example.com"})
		s := newTestServer(t, mb)

		out, err := s.claim(claimIn{TabID: int64Ptr(101)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if intVal(out["tabId"]) != 101 || intVal(out["windowId"]) != 10 {
			t.Fatalf("unexpected claim output: %+v", out)
		}
		if s.attachedTab == nil || *s.attachedTab != 101 {
			t.Fatalf("attachedTab = %v, want 101", s.attachedTab)
		}
	})

	t.Run("claim new tab with URL and release with shared window then removed", func(t *testing.T) {
		releaseResp := map[string]any{
			"closed":        []any{202},
			"unattributed":  []any{303},
			"windowRemoved": false,
			"why":           "shared",
			"sharedWith":    []any{404},
		}
		mb := newMockBridge(t)
		mb.onCmd("ensure_window", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"windowId": 55}}
		})
		mb.onCmd("claim", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"tabId": 202, "windowId": 55}}
		})
		mb.onCmd("release", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": releaseResp}
		})
		s := newTestServer(t, mb)

		claimed, err := s.claim(claimIn{URL: strPtrVal("https://example.org")})
		if err != nil {
			t.Fatalf("unexpected claim error: %v", err)
		}
		if intVal(claimed["tabId"]) != 202 || intVal(claimed["windowId"]) != 55 {
			t.Fatalf("unexpected claim result: %+v", claimed)
		}
		if s.window == nil || *s.window != 55 {
			t.Fatalf("s.window = %v, want 55", s.window)
		}

		// Recovered tabs lack a verified owner, so release(true) is
		// refused and must not touch the leased window.
		if _, err := s.release(true); err == nil || !strings.Contains(err.Error(), "release refused") {
			t.Fatalf("release(true) err = %v, want release refused", err)
		}
		if s.window == nil || *s.window != 55 {
			t.Fatalf("refused release moved s.window = %v, want 55", s.window)
		}

		// Shared window -> s.window is preserved.
		rel, err := s.release(false)
		if err != nil {
			t.Fatalf("unexpected release error: %v", err)
		}
		if rel["why"] != "shared" || len(rel["sharedWith"].([]int64)) != 1 || len(rel["unattributed"].([]int64)) != 1 {
			t.Fatalf("unexpected release result: %+v", rel)
		}
		if s.window == nil || *s.window != 55 {
			t.Fatalf("expected s.window to stay 55 while shared, got %v", s.window)
		}

		// Now windowRemoved: true -> s.window cleared.
		releaseResp = map[string]any{"closed": []any{}, "windowRemoved": true}
		rel, err = s.release(false)
		if err != nil {
			t.Fatalf("unexpected second release error: %v", err)
		}
		if !sysutil.StrictBool(rel["windowRemoved"]) || s.window != nil {
			t.Fatalf("expected window removed and s.window nil, got rel=%+v window=%v", rel, s.window)
		}
	})

	t.Run("claim returns error when extension returns no tabId", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCmd("ensure_window", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"windowId": 55}}
		})
		mb.onCmd("claim", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{}}
		})
		s := newTestServer(t, mb)
		if _, err := s.claim(claimIn{}); err == nil {
			t.Fatalf("expected error when extension opens no tab")
		}
	})

	t.Run("callDetachLocked clears state and propagates error", func(t *testing.T) {
		failDetach := false
		mb := newMockBridge(t)
		mb.onCmd("detach", func(_ map[string]any) map[string]any {
			if failDetach {
				return map[string]any{"ok": false, "error": "detach failed"}
			}
			return map[string]any{"ok": true, "result": map[string]any{}}
		})
		s := newTestServer(t, mb)
		s.attachedTab = int64Ptr(101)
		s.current = int64Ptr(1)
		s.uids["1_1"] = 42

		msg, err := s.callDetachLocked()
		if err != nil || msg != "detached" {
			t.Fatalf("callDetachLocked = (%q, %v), want (detached, nil)", msg, err)
		}
		if s.attachedTab != nil || s.current != nil || len(s.uids) != 0 {
			t.Fatalf("expected state cleared after detach")
		}

		// A failed detach retains the selection for a later retry;
		// a detached server has nothing to detach.
		failDetach = true
		s.attachedTab = int64Ptr(101)
		if _, err := s.callDetachLocked(); err == nil {
			t.Fatalf("expected detach error")
		}
		if s.attachedTab == nil || *s.attachedTab != 101 {
			t.Fatalf("failed detach must retain selection, got %v", s.attachedTab)
		}
	})
}

func TestWaitFor(t *testing.T) {
	t.Run("empty text returns error", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		if _, err := s.waitFor(waitIn{}); err == nil {
			t.Fatalf("expected error for empty text")
		}
	})

	t.Run("finds text after polling", func(t *testing.T) {
		evalCount := 0
		mb := newMockBridge(t)
		mb.onCmd("eval", func(_ map[string]any) map[string]any {
			evalCount++
			if evalCount >= 2 {
				return map[string]any{"ok": true, "result": map[string]any{"value": "Checkout"}}
			}
			return map[string]any{"ok": true, "result": map[string]any{"value": nil}}
		})
		s := newTestServer(t, mb)

		out, err := s.waitFor(waitIn{Text: []string{"Checkout"}, Timeout: 2000})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != `found "Checkout" on page 1` {
			t.Fatalf("got %q", out)
		}
	})

	t.Run("timeout returns formatted error", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCmd("eval", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"value": nil}}
		})
		s := newTestServer(t, mb)

		_, err := s.waitFor(waitIn{Text: []string{"Never"}, Timeout: 50.5})
		if err == nil || !strings.Contains(err.Error(), "within 50.5 ms") {
			t.Fatalf("got err=%v, want timeout error with 50.5 ms", err)
		}
	})
}

func TestEmulate(t *testing.T) {
	t.Run("every option reaches the owned tab", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)
		out, err := s.emulate(emulateIn{
			NetworkConditions:    strPtrVal("Slow 3G"),
			CPUThrottlingRate:    float64Ptr(4),
			Geolocation:          strPtrVal("37.7749, -122.4194"),
			UserAgent:            strPtrVal("CustomUA/1.0"),
			ExtraHTTPHeaders:     map[string]string{"X-Test": "1"},
			ColorScheme:          strPtrVal("dark"),
			ForcedColors:         strPtrVal("active"),
			PrefersContrast:      strPtrVal("more"),
			PrefersReducedMotion: strPtrVal("reduce"),
			Viewport:             strPtrVal("390x844"),
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"Network.emulateNetworkConditions", "Emulation.setCPUThrottlingRate",
			"Emulation.setGeolocationOverride", "Emulation.setUserAgentOverride", "Network.setExtraHTTPHeaders",
			"Emulation.setEmulatedMedia", "Emulation.setDeviceMetricsOverride"} {
			if len(mb.cdpCalls(method)) != 1 {
				t.Errorf("%s was not sent once; output %q", method, out)
			}
		}
		for _, c := range mb.cmdsOfType("cdp") {
			if intVal(c["tabId"]) != 101 || c["requireOwner"] != true {
				t.Fatalf("override did not name an owned tab: %v", c)
			}
		}
	})

	t.Run("empty emulate reports nothing", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)

		out, err := s.emulate(emulateIn{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "emulated on page 1: nothing" {
			t.Fatalf("got %q", out)
		}
	})

	t.Run("invalid networkConditions and viewport", func(t *testing.T) {
		mb := newMockBridge(t)
		s := newTestServer(t, mb)

		if _, err := s.emulate(emulateIn{NetworkConditions: strPtrVal("Dialup")}); err == nil {
			t.Fatalf("expected error for unknown networkConditions")
		}
		if _, err := s.emulate(emulateIn{Viewport: strPtrVal("bad")}); err == nil {
			t.Fatalf("expected error for malformed viewport")
		}
		if _, err := s.emulate(emulateIn{Geolocation: strPtrVal("37.7749")}); err == nil {
			t.Fatalf("expected error for geolocation without comma")
		}
	})
}

func TestEmulateRejectsNonFiniteGeolocation(t *testing.T) {
	cases := []string{"NaN,0", "0,NaN", "Inf,0", "-Inf,0", "0,+Inf", "0,-Inf"}
	for _, geo := range cases {
		t.Run(geo, func(t *testing.T) {
			mb := newMockBridge(t)
			s := newTestServer(t, mb)
			_, err := s.emulate(emulateIn{Geolocation: strPtrVal(geo)})
			// The NaN/Inf validation itself must reject it; the scoped
			// CDP refusal alone would also error, but would let a
			// deleted validation pass.
			if err == nil || !strings.Contains(err.Error(), "geolocation must be") {
				t.Fatalf("emulate(%q) err = %v, want geolocation validation error", geo, err)
			}
			if len(mb.cdpCalls("Emulation.setGeolocationOverride")) > 0 {
				t.Fatalf("emulate(%q) unexpectedly dispatched CDP geolocation override", geo)
			}
		})
	}
}

func TestBridgeMarshalErrorSendsNoRequest(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	tab := int64(101)
	s.attachedTab = &tab

	// An allowed CDP method on the attached tab passes scopedCommand, so
	// JSON marshaling the NaN param is the step that must fail.
	_, err := s.bridge(map[string]any{
		"type":   "cdp",
		"method": "Page.reload",
		"params": map[string]any{"x": math.NaN()},
	}, 5)
	if err == nil || !strings.Contains(err.Error(), "NaN") {
		t.Fatalf("bridge with NaN payload err = %v, want marshal error naming NaN", err)
	}
	if got := len(mb.requests()); got != 0 {
		t.Fatalf("recorded %d scoped calls on marshal error, want 0", got)
	}
}

func TestCSSStylesNeedsAFreshElement(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCDP("DOM.pushNodesByBackendIdsToFrontend", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"result": map[string]any{"nodeIds": []any{7}}}}
	})
	mb.onCDP("CSS.getMatchedStylesForNode", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"result": map[string]any{"matchedCSSRules": []any{map[string]any{"rule": map[string]any{
			"selectorList": map[string]any{"text": ".button"},
			"style":        map[string]any{"cssProperties": []any{map[string]any{"name": "color", "value": "red"}}},
		}}}}}}
	})
	s := newTestServer(t, mb)
	s.uids["1_1"] = 22
	if _, err := s.cssStyles(cssIn{UID: "1_1"}); err == nil {
		t.Fatal("accepted an element without a snapshot")
	}
	s.uids["1_1"] = 22
	s.snapshots[1] = scopedReceiptID
	out, err := s.cssStyles(cssIn{UID: "1_1"})
	if err != nil || !strings.Contains(out, ".button {") || !strings.Contains(out, "color: red;") {
		t.Fatalf("styles = %q, %v", out, err)
	}
}

func TestDragUsesTwoElementsOnce(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("uid_drag", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"dragged": true}}
	})
	s := newTestServer(t, mb)
	s.uids["1_1"], s.uids["1_2"] = 22, 5
	s.snapshots[1] = scopedReceiptID
	if _, err := s.drag(dragIn{FromUID: "1_1", ToUID: "1_1"}); err == nil {
		t.Fatal("dragged an element onto itself")
	}
	if _, err := s.drag(dragIn{FromUID: "1_1", ToUID: "1_2"}); err != nil {
		t.Fatal(err)
	}
	if c := mb.cmdsOfType("uid_drag"); len(c) != 1 || intVal(c[0]["backendNodeId"]) != 22 || intVal(c[0]["toNodeId"]) != 5 {
		t.Fatalf("drags = %v", c)
	}
	if _, err := s.drag(dragIn{FromUID: "1_1", ToUID: "1_2"}); err == nil {
		t.Fatal("used the same snapshot twice")
	}
}

func TestRegisteredTools2MCPHandlers(t *testing.T) {
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
	mb := newMockBridge(t)
	mb.onCmd("status", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"attached": true}}
	})
	mb.onCmd("ensure_window", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"windowId": 10}}
	})
	mb.onCmd("claim", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"tabId": 101, "windowId": 10}}
	})
	mb.onCmd("release", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"closed": []any{101}, "windowRemoved": true}}
	})
	mb.onCmd("cdp", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"frameId": "F1"}}
	})
	s := newTestServer(t, mb)
	s.uids["1_1"] = 77
	cs := newTestMCPClient(t, s)

	t.Run("handle_dialog", func(t *testing.T) {
		callToolText(t, cs, "handle_dialog", map[string]any{"action": "dismiss", "promptText": "hello"})
		if c := mb.cmdsOfType("dialog"); len(c) != 1 || c[0]["accept"] != false || c[0]["promptText"] != "hello" {
			t.Fatalf("dialogs = %v", c)
		}
		callToolError(t, cs, "handle_dialog", map[string]any{"action": "maybe"})
	})

	t.Run("resize_page", func(t *testing.T) {
		if got := callToolText(t, cs, "resize_page", map[string]any{"width": 390, "height": 844}); !strings.Contains(got, "390x844") {
			t.Fatalf("got %q", got)
		}
		if got := callToolText(t, cs, "resize_page", map[string]any{}); !strings.Contains(got, "own size") {
			t.Fatalf("got %q", got)
		}
		if n := len(mb.cdpCalls("Emulation.clearDeviceMetricsOverride")); n != 1 {
			t.Fatalf("cleared the size %d times, want 1", n)
		}
		callToolError(t, cs, "resize_page", map[string]any{"width": 390})
	})

	t.Run("upload_file", func(t *testing.T) {
		mb.onCmd("upload_file", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"uploaded": true}}
		})
		s.fileRoot = t.TempDir()
		s.uids["1_1"] = 77
		s.snapshots[1] = scopedReceiptID
		outside := filepath.Join(t.TempDir(), "private.txt")
		inside := filepath.Join(s.fileRoot, "sample.txt")
		for _, p := range []string{outside, inside} {
			if err := os.WriteFile(p, []byte("hi"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range []string{"", "missing.txt", outside} {
			callToolError(t, cs, "upload_file", map[string]any{"uid": "1_1", "filePath": p})
		}
		if c := mb.cmdsOfType("upload_file"); len(c) != 0 {
			t.Fatalf("a file outside the folder was sent: %v", c)
		}
		callToolText(t, cs, "upload_file", map[string]any{"uid": "1_1", "filePath": "sample.txt"})
	})

	t.Run("status", func(t *testing.T) {
		got := callToolText(t, cs, "status", nil)
		if !strings.Contains(got, `"attached_tab"`) || !strings.Contains(got, `"bridge"`) {
			t.Fatalf("unexpected status output: %q", got)
		}
	})

	t.Run("cdp", func(t *testing.T) {
		// Methods outside the scoped allowlist refuse before dispatch.
		got := callToolError(t, cs, "cdp", map[string]any{"method": "Page.getFrameTree"})
		if !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}

		// An allowed method reaches the bridge.
		got = callToolText(t, cs, "cdp", map[string]any{"method": "Page.reload"})
		if !strings.Contains(got, `"frameId"`) {
			t.Fatalf("unexpected cdp output: %q", got)
		}
	})

	t.Run("dom_claim_release_detach_close_session", func(t *testing.T) {
		callToolError(t, cs, "dom", map[string]any{"action": "read", "tab_id": 101})
		callToolText(t, cs, "claim", map[string]any{"url": "https://example.com"})

		// Detach first: a completed release clears the selection, so
		// detaching afterwards would report "no tab attached".
		got := callToolText(t, cs, "detach", nil)
		if got != "detached" {
			t.Fatalf("detach = %q, want detached", got)
		}

		got = callToolText(t, cs, "release", map[string]any{})
		if !strings.Contains(got, `"windowRemoved":true`) {
			t.Fatalf("release = %q, want windowRemoved receipt", got)
		}

		got = callToolText(t, cs, "close_session", nil)
		if !strings.Contains(got, `"closed"`) {
			t.Fatalf("close_session = %q, want cleanup receipt", got)
		}
	})

	t.Run("unsupported tools and helper", func(t *testing.T) {
		direct := unsupported("lighthouse_audit", "Needs own browser.", "npx lighthouse")
		if direct == nil || !strings.Contains(direct.Error(), "lighthouse_audit is not available in this browser.") {
			t.Fatalf("unexpected unsupported() error: %v", direct)
		}
		got := callToolError(t, cs, "lighthouse_audit", nil)
		if !strings.Contains(got, "lighthouse_audit is not available in this browser.") {
			t.Fatalf("unexpected unsupported tool output: %q", got)
		}
	})
}

func TestClickThatOpensADialogSaysSo(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	mb.onCmd("uid_click", func(cmd map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{
			"tabId": cmd["tabId"], "backendNodeId": cmd["backendNodeId"], "snapshotId": cmd["snapshotId"], "ownerVerified": true,
			"clicked": true, "dialog": map[string]any{"type": "confirm", "message": "Sure?"},
		}}
	})
	before := len(mb.cmdsOfType("snapshot"))
	out := callToolText(t, cs, "click", map[string]any{"pageId": 1, "uid": "1_1", "includeSnapshot": true})
	if !strings.Contains(out, `confirm: "Sure?"`) || !strings.Contains(out, "handle_dialog") {
		t.Fatalf("click = %q, want the dialog and how to answer it", out)
	}
	if after := len(mb.cmdsOfType("snapshot")); after != before {
		t.Fatal("asked a frozen page for a snapshot")
	}
}
