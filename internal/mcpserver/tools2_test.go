package mcpserver

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func int64Ptr(v int64) *int64      { return &v }
func float64Ptr(v float64) *float64 { return &v }
func strPtrVal(v string) *string   { return &v }

func TestListNetworkPaginationBugs(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("network", func(_ map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"requests": []any{
					map[string]any{"requestId": "r1", "method": "GET", "url": "https://example.com/1", "status": 200, "type": "document", "bytes": 100},
					map[string]any{"requestId": "r2", "method": "POST", "url": "https://example.com/2", "status": 201, "type": "fetch", "bytes": 200},
				},
			},
		}
	})
	s := newTestServer(t, mb)

	t.Run("negative pageSize defaults to 20 without panicking", func(t *testing.T) {
		out, err := s.listNetwork(netListIn{PageSize: -5, PageIdx: 0})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Network requests (showing 1-2 of 2)") {
			t.Fatalf("got %q, want showing 1-2 of 2", out)
		}
	})

	t.Run("negative pageIdx clamps to 0", func(t *testing.T) {
		out, err := s.listNetwork(netListIn{PageSize: 1, PageIdx: -3})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Network requests (showing 1-1 of 2)") {
			t.Fatalf("got %q, want showing 1-1 of 2", out)
		}
	})

	t.Run("out-of-range pageIdx prints showing 0 of N", func(t *testing.T) {
		out, err := s.listNetwork(netListIn{PageSize: 10, PageIdx: 5})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Network requests (showing 0 of 2)") {
			t.Fatalf("got %q, want showing 0 of 2", out)
		}
	})

	t.Run("type filter and defaults", func(t *testing.T) {
		out, err := s.listNetwork(netListIn{Types: []string{"FETCH"}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "reqid=2 POST https://example.com/2") || strings.Contains(out, "reqid=1") {
			t.Fatalf("unexpected filtered output: %q", out)
		}
	})

	t.Run("empty after filtering", func(t *testing.T) {
		out, err := s.listNetwork(netListIn{Types: []string{"image"}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "(none captured yet") {
			t.Fatalf("got %q, want empty notice", out)
		}
	})
}

func TestListNetworkDefaultsForMissingFields(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("network", func(_ map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"requests": []any{
					map[string]any{"requestId": "r1", "url": "https://example.com/pending", "bytes": 0},
				},
			},
		}
	})
	s := newTestServer(t, mb)

	out, err := s.listNetwork(netListIn{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "reqid=1 GET https://example.com/pending [pending, ?, 0 bytes]") {
		t.Fatalf("got %q", out)
	}
}

func TestGetNetwork(t *testing.T) {
	t.Run("auto-populates netIDs and returns latest or specific request", func(t *testing.T) {
		bodyResp := map[string]any{"ok": true, "result": map[string]any{"body": `{"ok":true}`}}
		mb := newMockBridge(t)
		mb.onCmd("network", func(_ map[string]any) map[string]any {
			return map[string]any{
				"ok": true,
				"result": map[string]any{
					"requests": []any{
						map[string]any{"requestId": "r1", "method": "GET", "url": "https://example.com/a", "status": 200, "type": "document", "bytes": 12},
						map[string]any{"requestId": "r2", "method": "POST", "url": "https://example.com/b", "status": 201, "type": "fetch", "bytes": 34},
					},
				},
			}
		})
		mb.onCmd("body", func(_ map[string]any) map[string]any {
			return bodyResp
		})
		s := newTestServer(t, mb)

		// Default reqid picks the latest request (2).
		out, err := s.getNetwork(netGetIn{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Request 2") || !strings.Contains(out, "POST https://example.com/b") || !strings.Contains(out, `{"ok":true}`) {
			t.Fatalf("unexpected output: %q", out)
		}

		// Explicit reqid=1 with empty body -> "(empty)"
		bodyResp = map[string]any{"ok": true, "result": map[string]any{"body": ""}}
		out, err = s.getNetwork(netGetIn{ReqID: int64Ptr(1)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Request 1") || !strings.Contains(out, "(empty)") {
			t.Fatalf("unexpected output: %q", out)
		}

		// Body error falls back to default message.
		bodyResp = map[string]any{"ok": false, "error": "no resource"}
		out, err = s.getNetwork(netGetIn{ReqID: int64Ptr(1)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "(no body available") {
			t.Fatalf("unexpected output: %q", out)
		}

		// Long body is truncated to 4000 runes.
		bodyResp = map[string]any{"ok": true, "result": map[string]any{"body": strings.Repeat("x", 4500)}}
		out, err = s.getNetwork(netGetIn{ReqID: int64Ptr(1)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		parts := strings.SplitN(out, "### Response body\n", 2)
		if len(parts) != 2 || len([]rune(parts[1])) != 4000 {
			t.Fatalf("expected truncated body of 4000 runes, got %d", len([]rune(parts[1])))
		}

		// Out of range reqid returns error.
		if _, err := s.getNetwork(netGetIn{ReqID: int64Ptr(99)}); err == nil {
			t.Fatalf("expected out-of-range error")
		}
	})

	t.Run("no captured requests returns error", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.onCmd("network", func(_ map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"requests": []any{}}}
		})
		s := newTestServer(t, mb)
		if _, err := s.getNetwork(netGetIn{}); err == nil || !strings.Contains(err.Error(), "no requests captured") {
			t.Fatalf("got err=%v, want no requests captured", err)
		}
	})
}

func TestListConsolePaginationBugs(t *testing.T) {
	longText := strings.Repeat("a", 350)
	mb := newMockBridge(t)
	mb.onCmd("console", func(_ map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"entries": []any{
					map[string]any{"level": "error", "text": "boom"},
					map[string]any{"level": "info", "text": longText},
				},
			},
		}
	})
	s := newTestServer(t, mb)

	t.Run("negative pageSize defaults to 20 without panicking", func(t *testing.T) {
		out, err := s.listConsole(consoleListIn{PageSize: -5, PageIdx: 0})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Console messages (showing 1-2 of 2)") {
			t.Fatalf("got %q, want showing 1-2 of 2", out)
		}
		// Verify long text was truncated to 300 runes.
		if strings.Contains(out, strings.Repeat("a", 301)) {
			t.Fatalf("expected console text to be truncated to 300 runes")
		}
	})

	t.Run("negative pageIdx clamps to 0", func(t *testing.T) {
		out, err := s.listConsole(consoleListIn{PageSize: 1, PageIdx: -2})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Console messages (showing 1-1 of 2)") {
			t.Fatalf("got %q, want showing 1-1 of 2", out)
		}
	})

	t.Run("out-of-range pageIdx prints showing 0 of N", func(t *testing.T) {
		out, err := s.listConsole(consoleListIn{PageSize: 10, PageIdx: 5})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "## Console messages (showing 0 of 2)") {
			t.Fatalf("got %q, want showing 0 of 2", out)
		}
	})

	t.Run("type filter and empty result", func(t *testing.T) {
		out, err := s.listConsole(consoleListIn{Types: []string{"ERROR"}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "msgid=1 [error] boom") || strings.Contains(out, "msgid=2") {
			t.Fatalf("unexpected filtered console output: %q", out)
		}
		empty, err := s.listConsole(consoleListIn{Types: []string{"debug"}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if empty != "## Console messages\n(none)" {
			t.Fatalf("got %q, want empty console output", empty)
		}
	})
}

func TestGetConsole(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("console", func(_ map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"entries": []any{
					map[string]any{"level": "error", "text": "first error"},
					map[string]any{"level": "warn", "text": strings.Repeat("w", 4500)},
				},
			},
		}
	})
	s := newTestServer(t, mb)

	// Default msgid=0 -> 1, auto-populating consoleIDs.
	out, err := s.getConsole(consoleGetIn{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, `"first error"`) {
		t.Fatalf("got %q", out)
	}

	// Explicit msgid=2 truncated to 4000 runes.
	out, err = s.getConsole(consoleGetIn{MsgID: 2})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len([]rune(out)) != 4000 {
		t.Fatalf("expected 4000 runes, got %d", len([]rune(out)))
	}

	// Out-of-range msgid returns error.
	if _, err := s.getConsole(consoleGetIn{MsgID: 5}); err == nil {
		t.Fatalf("expected out-of-range error")
	}
}

func TestDomAction(t *testing.T) {
	mb := newMockBridge(t)
	domHandler := func(cmd map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"done": cmd["type"]}}
	}
	mb.onCmd("dom_read", domHandler)
	mb.onCmd("dom_collect", domHandler)
	mb.onCmd("dom_scroll", domHandler)
	s := newTestServer(t, mb)

	t.Run("invalid action", func(t *testing.T) {
		if _, err := s.domAction(domIn{Action: "bogus", TabID: 101}); err == nil {
			t.Fatalf("expected error for invalid action")
		}
	})

	t.Run("read strips type and tabId from args", func(t *testing.T) {
		res, err := s.domAction(domIn{
			Action: "read",
			TabID:  101,
			Args:   map[string]any{"type": "evil", "tabId": 999, "selector": "main"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		m, _ := res.(map[string]any)
		if m["done"] != "dom_read" {
			t.Fatalf("got %v", res)
		}
		calls := mb.requests()
		last := calls[len(calls)-1]
		if last.Cmd["type"] != "dom_read" || intVal(last.Cmd["tabId"]) != 101 || last.Cmd["selector"] != "main" {
			t.Fatalf("unexpected cmd: %+v", last.Cmd)
		}
		if last.Timeout != 60 {
			t.Fatalf("default timeout = %v, want 60", last.Timeout)
		}
	})

	t.Run("collect adjusts timeout from budget", func(t *testing.T) {
		if _, err := s.domAction(domIn{
			Action:  "collect",
			TabID:   101,
			Timeout: 10,
			Args:    map[string]any{"budget": 100},
		}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		calls := mb.requests()
		if got := calls[len(calls)-1].Timeout; got != 125 {
			t.Fatalf("collect timeout = %v, want 125", got)
		}
	})

	t.Run("scroll adjusts timeout from steps and waitMs", func(t *testing.T) {
		if _, err := s.domAction(domIn{
			Action:  "scroll",
			TabID:   101,
			Timeout: 10,
			Args:    map[string]any{"steps": 20, "waitMs": 2000},
		}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		calls := mb.requests()
		// 20 * 2000 / 1000 + 25 = 65
		if got := calls[len(calls)-1].Timeout; got != 65 {
			t.Fatalf("scroll timeout = %v, want 65", got)
		}
	})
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

		// Shared window -> s.window is preserved.
		rel, err := s.release(true)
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
		if !truthy(rel["windowRemoved"]) || s.window != nil {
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

		failDetach = true
		if _, err := s.callDetachLocked(); err == nil {
			t.Fatalf("expected detach error")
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
	t.Run("all valid emulation options", func(t *testing.T) {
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
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{"network=Slow 3G", "cpu=4x", "geolocation", "userAgent", "headers", "media", "viewport=390x844"} {
			if !strings.Contains(out, want) {
				t.Fatalf("emulate output %q missing %q", out, want)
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
			if err == nil {
				t.Fatalf("emulate(%q) succeeded, want error", geo)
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

	_, err := s.bridge(map[string]any{"type": "cdp", "bad": math.NaN()}, 5)
	if err == nil {
		t.Fatalf("bridge with NaN payload succeeded, want marshal error")
	}
	if got := len(mb.requests()); got != 0 {
		t.Fatalf("recorded %d HTTP /request calls on marshal error, want 0", got)
	}
}

func TestCSSStyles(t *testing.T) {
	var matchedRules []any
	var pushedNodeIDs []any
	mb := newMockBridge(t)
	mb.onCDP("DOM.pushNodesByBackendIdsToFrontend", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"nodeIds": pushedNodeIDs}}
	})
	mb.onCDP("CSS.getMatchedStylesForNode", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"matchedCSSRules": matchedRules}}
	})
	s := newTestServer(t, mb)
	s.uids["1_1"] = 42

	t.Run("unknown uid", func(t *testing.T) {
		if _, err := s.cssStyles(cssIn{UID: "missing"}); err == nil {
			t.Fatalf("expected error for unknown uid")
		}
	})

	t.Run("empty nodeIds", func(t *testing.T) {
		pushedNodeIDs = []any{}
		if _, err := s.cssStyles(cssIn{UID: "1_1"}); err == nil {
			t.Fatalf("expected error for empty nodeIds")
		}
	})

	t.Run("matched rules formatted", func(t *testing.T) {
		pushedNodeIDs = []any{99}
		matchedRules = []any{
			map[string]any{
				"rule": map[string]any{
					"selectorList": map[string]any{"text": ".btn"},
					"style": map[string]any{
						"cssProperties": []any{
							map[string]any{"name": "color", "value": "red"},
							map[string]any{"name": "empty", "value": ""},
						},
					},
				},
			},
			map[string]any{
				"rule": map[string]any{
					"selectorList": map[string]any{"text": ""},
					"style":        map[string]any{"cssProperties": []any{}},
				},
			},
		}
		out, err := s.cssStyles(cssIn{UID: "1_1"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, ".btn {\n  color: red;\n}") || !strings.Contains(out, "? {\n}") {
			t.Fatalf("unexpected css output: %q", out)
		}
	})

	t.Run("no matched rules", func(t *testing.T) {
		pushedNodeIDs = []any{99}
		matchedRules = []any{}
		out, err := s.cssStyles(cssIn{UID: "1_1"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "(no matched rules reported)") {
			t.Fatalf("got %q", out)
		}
	})
}

func TestRegisteredTools2MCPHandlers(t *testing.T) {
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
	mb.onCmd("dom_read", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{}}
	})
	s := newTestServer(t, mb)
	s.uids["1_1"] = 77
	cs := newTestMCPClient(t, s)

	t.Run("handle_dialog", func(t *testing.T) {
		got := callToolText(t, cs, "handle_dialog", map[string]any{"action": "dismiss", "promptText": "hello"})
		if got != "dialog dismissed" {
			t.Fatalf("got %q, want dialog dismissed", got)
		}
	})

	t.Run("resize_page", func(t *testing.T) {
		got := callToolText(t, cs, "resize_page", map[string]any{})
		if got != "page 1 viewport is now 1280x800" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("upload_file", func(t *testing.T) {
		// Empty path -> tool error.
		callToolError(t, cs, "upload_file", map[string]any{"uid": "1_1", "filePath": ""})

		// Nonexistent path -> tool error.
		callToolError(t, cs, "upload_file", map[string]any{"uid": "1_1", "filePath": filepath.Join(t.TempDir(), "missing.txt")})

		// Existing file -> succeeds.
		tmpFile := filepath.Join(t.TempDir(), "sample.txt")
		if err := os.WriteFile(tmpFile, []byte("hi"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := callToolText(t, cs, "upload_file", map[string]any{"uid": "1_1", "filePath": tmpFile})
		if !strings.Contains(got, "attached "+tmpFile+" to uid=1_1") {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("dia_status", func(t *testing.T) {
		got := callToolText(t, cs, "dia_status", nil)
		if !strings.Contains(got, `"attached_tab"`) || !strings.Contains(got, `"bridge"`) {
			t.Fatalf("unexpected dia_status output: %q", got)
		}
	})

	t.Run("dia_cdp", func(t *testing.T) {
		got := callToolText(t, cs, "dia_cdp", map[string]any{"method": "Page.getFrameTree"})
		if !strings.Contains(got, `"frameId"`) {
			t.Fatalf("unexpected dia_cdp output: %q", got)
		}
	})

	t.Run("dia_dom_claim_release_detach_close_session", func(t *testing.T) {
		callToolText(t, cs, "dia_dom", map[string]any{"action": "read", "tab_id": 101})
		callToolText(t, cs, "dia_claim", map[string]any{"url": "https://example.com"})
		callToolText(t, cs, "dia_release", map[string]any{})

		got := callToolText(t, cs, "dia_detach", nil)
		if got != "detached" {
			t.Fatalf("dia_detach = %q, want detached", got)
		}

		got = callToolText(t, cs, "dia_close_session", nil)
		if !strings.Contains(got, `"detached":"detached"`) {
			t.Fatalf("dia_close_session = %q", got)
		}
	})

	t.Run("unsupported tools and helper", func(t *testing.T) {
		direct := unsupported("lighthouse_audit", "Needs own browser.", "npx lighthouse")
		if direct == nil || !strings.Contains(direct.Error(), "lighthouse_audit is not available when driving Dia.") {
			t.Fatalf("unexpected unsupported() error: %v", direct)
		}
		got := callToolError(t, cs, "lighthouse_audit", nil)
		if !strings.Contains(got, "lighthouse_audit is not available when driving Dia.") {
			t.Fatalf("unexpected unsupported tool output: %q", got)
		}
	})
}
