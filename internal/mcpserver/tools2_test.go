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

func TestListNetworkRefusedByScopedProtocol(t *testing.T) {
	// Network history belongs to the whole worker, not to this session,
	// so the scoped protocol refuses it before dispatch (the MCP tool
	// registration refuses it too). Pagination of a pooled log is
	// unreachable under scoped isolation.
	mb := newMockBridge(t)
	s := newTestServer(t, mb)

	for _, in := range []netListIn{
		{PageSize: -5, PageIdx: 0},
		{PageSize: 1, PageIdx: -3},
		{PageSize: 10, PageIdx: 5},
		{Types: []string{"FETCH"}},
		{Types: []string{"image"}},
		{},
	} {
		_, err := s.listNetwork(in)
		refusedByScoped(t, err)
	}
	for _, c := range mb.requests() {
		if c.Cmd["type"] == "network" {
			t.Fatalf("network command dispatched: %v", c.Cmd)
		}
	}
}

func TestGetNetworkRefusedByScopedProtocol(t *testing.T) {
	// Response bodies are not session-scoped; getNetwork first needs
	// listNetwork, which the scoped protocol refuses.
	mb := newMockBridge(t)
	s := newTestServer(t, mb)

	_, err := s.getNetwork(netGetIn{})
	refusedByScoped(t, err)
	_, err = s.getNetwork(netGetIn{ReqID: int64Ptr(1)})
	refusedByScoped(t, err)
	for _, c := range mb.requests() {
		if c.Cmd["type"] == "network" || c.Cmd["type"] == "body" {
			t.Fatalf("unscoped command dispatched: %v", c.Cmd)
		}
	}
}

func TestListConsoleRefusedByScopedProtocol(t *testing.T) {
	// Console history belongs to the whole worker, not to this session,
	// so the scoped protocol refuses it before dispatch.
	mb := newMockBridge(t)
	s := newTestServer(t, mb)

	for _, in := range []consoleListIn{
		{PageSize: -5, PageIdx: 0},
		{PageSize: 1, PageIdx: -2},
		{PageSize: 10, PageIdx: 5},
		{Types: []string{"ERROR"}},
		{Types: []string{"debug"}},
		{},
	} {
		_, err := s.listConsole(in)
		refusedByScoped(t, err)
	}
	for _, c := range mb.requests() {
		if c.Cmd["type"] == "console" {
			t.Fatalf("console command dispatched: %v", c.Cmd)
		}
	}
}

func TestGetConsoleRefusedByScopedProtocol(t *testing.T) {
	// getConsole first needs listConsole, which the scoped protocol refuses.
	mb := newMockBridge(t)
	s := newTestServer(t, mb)

	_, err := s.getConsole(consoleGetIn{})
	refusedByScoped(t, err)
	_, err = s.getConsole(consoleGetIn{MsgID: 2})
	refusedByScoped(t, err)
	for _, c := range mb.requests() {
		if c.Cmd["type"] == "console" {
			t.Fatalf("console command dispatched: %v", c.Cmd)
		}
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
	t.Run("all valid emulation options are refused before dispatch", func(t *testing.T) {
		// Device/network overrides are not session-scoped; the first
		// CDP override is outside the scoped allowlist.
		mb := newMockBridge(t)
		s := newTestServer(t, mb)

		_, err := s.emulate(emulateIn{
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
		refusedByScoped(t, err)
		for _, c := range mb.requests() {
			if c.Cmd["type"] == "cdp" {
				t.Fatalf("emulation CDP dispatched: %v", c.Cmd)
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

func TestCSSStylesRefusedByScopedProtocol(t *testing.T) {
	// Stylesheet inspection rides DOM/CSS CDP outside the scoped
	// allowlist; ensureDOM refuses before any dispatch.
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	s.uids["1_1"] = 42

	t.Run("unknown uid", func(t *testing.T) {
		if _, err := s.cssStyles(cssIn{UID: "missing"}); err == nil {
			t.Fatalf("expected error for unknown uid")
		}
	})

	t.Run("known uid is refused by the scoped protocol", func(t *testing.T) {
		_, err := s.cssStyles(cssIn{UID: "1_1"})
		refusedByScoped(t, err)
		for _, c := range mb.requests() {
			if c.Cmd["type"] == "cdp" {
				t.Fatalf("CSS/DOM CDP dispatched: %v", c.Cmd)
			}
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
	s := newTestServer(t, mb)
	s.uids["1_1"] = 77
	cs := newTestMCPClient(t, s)

	t.Run("handle_dialog", func(t *testing.T) {
		// Dialogs are not session-scoped, so the tool refuses outright.
		got := callToolError(t, cs, "handle_dialog", map[string]any{"action": "dismiss", "promptText": "hello"})
		if !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}
	})

	t.Run("resize_page", func(t *testing.T) {
		// Scoped viewport restoration is not supported.
		got := callToolError(t, cs, "resize_page", map[string]any{})
		if !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}
	})

	t.Run("upload_file", func(t *testing.T) {
		// The scoped protocol grants no local file access, so every
		// upload_file call refuses before uid or path handling.
		for _, args := range []map[string]any{
			{"uid": "1_1", "filePath": ""},
			{"uid": "1_1", "filePath": filepath.Join(t.TempDir(), "missing.txt")},
		} {
			got := callToolError(t, cs, "upload_file", args)
			if !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
				t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
			}
		}

		// Even an existing file is refused.
		tmpFile := filepath.Join(t.TempDir(), "sample.txt")
		if err := os.WriteFile(tmpFile, []byte("hi"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := callToolError(t, cs, "upload_file", map[string]any{"uid": "1_1", "filePath": tmpFile})
		if !strings.Contains(got, "ERR_SCOPED_CAPABILITY") {
			t.Fatalf("got %q, want ERR_SCOPED_CAPABILITY", got)
		}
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
		if direct == nil || !strings.Contains(direct.Error(), "lighthouse_audit is not available when driving Dia.") {
			t.Fatalf("unexpected unsupported() error: %v", direct)
		}
		got := callToolError(t, cs, "lighthouse_audit", nil)
		if !strings.Contains(got, "lighthouse_audit is not available when driving Dia.") {
			t.Fatalf("unexpected unsupported tool output: %q", got)
		}
	})
}

func TestClaimRejectsDisallowedURLSchemes(t *testing.T) {
	disallowed := []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"data:text/html,<h1>hi</h1>",
		"chrome://settings/",
		"chrome-extension://abcdefghijklmnop/shell.html",
		"about:blank",
		"about:srcdoc",
		"ftp://example.com/file.txt",
		"http://",
		"https:///no-host",
		"not a url",
	}

	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)

	for _, bad := range disallowed {
		errText := callToolError(t, cs, "claim", map[string]any{"url": bad})
		if errText == "" {
			t.Fatalf("claim(%q) expected error text, got empty", bad)
		}
	}

	if calls := mb.requests(); len(calls) != 0 {
		t.Fatalf("claim with disallowed URLs sent %d bridge calls, want 0: %+v", len(calls), calls)
	}
}
