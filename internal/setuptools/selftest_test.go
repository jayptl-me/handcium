package setuptools

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/sysutil"
)

const selftestToken = "walk-token-3dec"

// fakeBridge refuses without the exact header and records what it saw.
type fakeBridge struct {
	token  string
	status int
	mu     sync.Mutex
	seen   []string
	srv    *httptest.Server
}

func newFakeBridge(t *testing.T, token string, status int) *fakeBridge {
	t.Helper()
	f := &fakeBridge{token: token, status: status}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.seen = append(f.seen, r.Header.Get("x-bridge-token"))
		f.mu.Unlock()
		if f.status != 0 {
			w.WriteHeader(f.status)
			_, _ = w.Write([]byte(`{"ok": false, "error": "bridge is unwell"}`))
			return
		}
		if r.Header.Get("x-bridge-token") != f.token {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"ok": false, "error": "forbidden"}`))
			return
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"ok": true, "result": {}}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func selftestCfg(t *testing.T, baseURL string) (Config, string) {
	t.Helper()
	cfg, root, _ := testConfig(t)
	cfg.Binary = "handcium"
	cfg.BridgeURL = baseURL
	cfg.Sleep = func(time.Duration) {}
	return cfg, root
}

func TestSelftestSendsTheToken(t *testing.T) {
	fake := newFakeBridge(t, selftestToken, 0)
	cfg, root := selftestCfg(t, fake.srv.URL)
	writeFile(t, filepath.Join(root, ".bridge-token"), selftestToken+"\n")
	res, stop := HTTPCall(cfg, map[string]any{"type": "status"}, 10*time.Second)
	if stop != nil || !sysutil.StrictBool(res["ok"]) {
		t.Fatalf("res=%v stop=%v", res, stop)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.seen) != 1 || fake.seen[0] != selftestToken {
		t.Fatalf("the request must carry x-bridge-token: %v", fake.seen)
	}
}

func TestSelftestMissingTokenSendsNothing(t *testing.T) {
	fake := newFakeBridge(t, selftestToken, 0)
	cfg, root := selftestCfg(t, fake.srv.URL)
	code, stop := SelftestRun(cfg)
	out := outText(cfg)
	if code != 1 || stop != nil {
		t.Fatalf("code=%d stop=%v", code, stop)
	}
	if !strings.Contains(out, "rotate-token") || !strings.Contains(out, "--apply") {
		t.Fatalf("must name the fix:\n%s", out)
	}
	if !strings.Contains(out, filepath.Join(root, ".bridge-token")) {
		t.Fatalf("must name the path it looked for:\n%s", out)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.seen) != 0 {
		t.Fatalf("an empty token must never be sent: %v", fake.seen)
	}
	assertAccounted(t, out)
	if !strings.Contains(out, "cannot run without a bridge token") {
		t.Fatalf("skip reason:\n%s", out)
	}
}

func assertAccounted(t *testing.T, out string) {
	t.Helper()
	lines := 0
	for _, ln := range strings.Split(out, "\n") {
		if strings.HasPrefix(ln, "[PASS]") || strings.HasPrefix(ln, "[FAIL]") || strings.HasPrefix(ln, "[SKIP]") {
			lines++
		}
	}
	if lines != 18 {
		t.Fatalf("one line per check, got %d:\n%s", lines, out)
	}
	if !regexp.MustCompile(`\n0 of 18 checks passed \(18 could not run\)\n`).MatchString(out) {
		t.Fatalf("tally:\n%s", out)
	}
}

func TestSelftestWrongTokenExplained(t *testing.T) {
	fake := newFakeBridge(t, selftestToken, 0)
	cfg, root := selftestCfg(t, fake.srv.URL)
	stale := "stale-token-9dec"
	writeFile(t, filepath.Join(root, ".bridge-token"), stale+"\n")
	code, stop := SelftestRun(cfg)
	if code != 1 || stop == nil {
		t.Fatalf("code=%d stop=%v", code, stop)
	}
	line := stop.Line
	if !strings.Contains(line, "rotate-token") || !strings.Contains(line, "Reload") {
		t.Fatalf("must name the fix and the Reload: %q", line)
	}
	if strings.Contains(line, stale) || strings.Contains(line, selftestToken) ||
		strings.Contains(line, fmt.Sprint(len(stale))) {
		t.Fatalf("never print the token or its length: %q", line)
	}
}

func TestSelftestNothingListeningExplained(t *testing.T) {
	cfg, root := selftestCfg(t, "")
	// A port nobody listens on: bind it, learn the number, let it go.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cfg.BridgeURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	writeFile(t, filepath.Join(root, ".bridge-token"), selftestToken+"\n")
	code, stop := SelftestRun(cfg)
	if code != 1 || stop == nil {
		t.Fatalf("code=%d stop=%v", code, stop)
	}
	if !strings.Contains(stop.Line, "9777") || !strings.Contains(stop.Line, "bridge serve") {
		t.Fatalf("must name the port and the start line: %q", stop.Line)
	}
	if strings.Contains(outText(cfg), "Traceback") {
		t.Fatal("no traceback, ever")
	}
}

func TestSelftestOtherStatusIsOneLine(t *testing.T) {
	fake := newFakeBridge(t, selftestToken, 500)
	cfg, root := selftestCfg(t, fake.srv.URL)
	writeFile(t, filepath.Join(root, ".bridge-token"), selftestToken+"\n")
	code, stop := SelftestRun(cfg)
	if code != 1 || stop == nil || !strings.Contains(stop.Line, "500") {
		t.Fatalf("code=%d stop=%v", code, stop)
	}
}

// --- the standalone run claims its own tab (18 Dec 2026) -------------------

// recordingDia answers like fakeDia and keeps every command in order, so a
// test can prove what the run does before it touches a page.
type recordingDia struct {
	fakeDia
	cmds []map[string]any
}

func (r *recordingDia) call(cmd map[string]any, d time.Duration) (map[string]any, *CannotRun) {
	copied := make(map[string]any, len(cmd))
	for k, v := range cmd {
		copied[k] = v
	}
	r.cmds = append(r.cmds, copied)
	return r.fakeDia.call(cmd, d)
}

func (r *recordingDia) kind(i int) string { return fmt.Sprint(r.cmds[i]["type"]) }

func (r *recordingDia) scoped(i int) bool { return r.cmds[i]["requireOwner"] == true }

// pageWork is a command that touches a page or its tab, and therefore must
// name one. Opening a window and claiming a tab are the only commands that
// run before the run has a tab to name.
func pageWork(cmd map[string]any) bool {
	switch fmt.Sprint(cmd["type"]) {
	case "status", "ensure_window", "claim":
		return false
	}
	return true
}

func recordedRun(t *testing.T) (*recordingDia, string, int) {
	t.Helper()
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	rec := &recordingDia{fakeDia: fakeDia{fetchValue: 200, requests: requestsOK}}
	cfg.Call = rec.call
	cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	code, _ := SelftestRun(cfg)
	return rec, outText(cfg), code
}

// The live failure on 18 Dec 2026: a standalone selftest ran a plain attach
// first, the bridge refused ("no tab of our own is open - use claim"), and 17
// of 18 checks were skipped. The run must claim its own tab before any page
// work, and name that tab on every command after it.
func TestSelftestClaimsItsOwnTabBeforeAnyPageWork(t *testing.T) {
	rec, out, code := recordedRun(t)
	if code != 0 {
		t.Fatalf("a full run on a claimed tab must exit 0, got %d:\n%s", code, out)
	}

	claimAt, firstPage := -1, -1
	for i := range rec.cmds {
		if rec.kind(i) == "claim" && rec.scoped(i) && claimAt < 0 {
			claimAt = i
		}
		if firstPage < 0 && pageWork(rec.cmds[i]) {
			firstPage = i
		}
	}
	if claimAt < 0 {
		t.Fatalf("no scoped claim was sent: %v", rec.cmds)
	}
	if firstPage < 0 {
		t.Fatal("no page command was sent")
	}
	if firstPage < claimAt {
		t.Fatalf("page work %q ran before the claim at %d: the bridge refuses that", rec.kind(firstPage), claimAt)
	}
	if rec.kind(firstPage) != "attach" {
		t.Fatalf("the first page command must be the attach to our own tab, got %q", rec.kind(firstPage))
	}
	if rec.cmds[claimAt]["windowId"] == nil {
		t.Fatalf("claim named no window: %v", rec.cmds[claimAt])
	}
	for i := firstPage; i < len(rec.cmds); i++ {
		cmd := rec.cmds[i]
		if !pageWork(cmd) {
			continue
		}
		if cmd["tabId"] == nil {
			t.Fatalf("command %d (%s) names no tab; an unnamed command is refused", i, fmt.Sprint(cmd["type"]))
		}
	}
	// Every page command after the claim is about the one tab we claimed.
	wantTab := fmt.Sprint(rec.cmds[firstPage]["tabId"])
	for i := firstPage; i < len(rec.cmds); i++ {
		if !pageWork(rec.cmds[i]) {
			continue
		}
		if got := fmt.Sprint(rec.cmds[i]["tabId"]); got != wantTab {
			t.Fatalf("command %d (%s) drove tab %s, not our claimed %s", i, rec.kind(i), got, wantTab)
		}
	}
	if n := strings.Count(out, "[SKIP]"); n != 0 {
		t.Fatalf("a visible claimed tab must pass every check, got %d skips:\n%s", n, out)
	}
}

// A run must hand its tab back: a scoped detach, then a close, of the tab it
// claimed. The tab the person is reading is never named.
func TestSelftestClosesOnlyItsOwnTab(t *testing.T) {
	rec, out, code := recordedRun(t)
	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
	ourTab := fmt.Sprint(rec.cmds[len(rec.cmds)-1]["tabId"])
	var detached, closed bool
	for i := range rec.cmds {
		cmd := rec.cmds[i]
		if !rec.scoped(i) {
			continue
		}
		switch rec.kind(i) {
		case "detach":
			detached = cmd["tabId"] != nil && fmt.Sprint(cmd["tabId"]) == ourTab
		case "close_tab":
			closed = cmd["tabId"] != nil && fmt.Sprint(cmd["tabId"]) == ourTab
		}
	}
	if !detached || !closed {
		t.Fatalf("own tab %s must be detached (%v) and closed (%v): %v", ourTab, detached, closed, rec.cmds)
	}
	if line := rowLine(t, out, "detach (banner cleared)"); !strings.HasPrefix(line, "[PASS]") {
		t.Fatalf("detach row: %s", line)
	}
}

// Dia freezes a tab that sits in a background window, and its own refusal
// names the remedy: tab_go reload, then retry. One thaw must be enough.
func TestSelftestThawsAFrozenTabOnce(t *testing.T) {
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	var mu sync.Mutex
	var seen []string
	frozenOnce := false
	base := &fakeDia{fetchValue: 200, requests: requestsOK}
	cfg.Call = func(cmd map[string]any, d time.Duration) (map[string]any, *CannotRun) {
		mu.Lock()
		seen = append(seen, fmt.Sprint(cmd["type"]))
		thaw := !frozenOnce && fmt.Sprint(cmd["type"]) == "cdp"
		if thaw {
			frozenOnce = true
		}
		mu.Unlock()
		if thaw {
			return map[string]any{"ok": false,
				"error": "tab 2 is frozen by the browser while it sits in the background, so page work would hang. " +
					"Call tab_go with action reload on it, then retry."}, nil
		}
		return base.call(cmd, d)
	}
	cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	code, stop := SelftestRun(cfg)
	out := outText(cfg)
	if code != 0 || stop != nil {
		t.Fatalf("a thawed tab must still run green: code=%d stop=%v\n%s", code, stop, out)
	}
	joined := strings.Join(seen, ",")
	if !strings.Contains(joined, "cdp,tab_go,cdp") {
		t.Fatalf("expected cdp, then tab_go, then cdp again, got %s", joined)
	}
	if line := rowLine(t, out, "focus tab (Page.bringToFront)"); !strings.HasPrefix(line, "[PASS]") {
		t.Fatalf("focus row after one thaw: %s", line)
	}
}

// A claimed tab in a window the browser keeps in the background reports
// visibilityState "hidden" while it is still drivable (measured 18 Dec 2026:
// hasFocus true, timers run). That is the environment, not a broken bridge:
// the row is a skip and the run still exits 0. A visible tab passes it.
func TestSelftestHiddenTabIsASkipNotAFailure(t *testing.T) {
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	base := &fakeDia{fetchValue: 200, requests: requestsOK}
	cfg.Call = func(cmd map[string]any, d time.Duration) (map[string]any, *CannotRun) {
		if cmd["type"] == "eval" {
			if expr, _ := cmd["expression"].(string); expr == "document.visibilityState" {
				return map[string]any{"ok": true, "result": map[string]any{"value": "hidden"}}, nil
			}
		}
		return base.call(cmd, d)
	}
	cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	code, stop := SelftestRun(cfg)
	out := outText(cfg)
	if code != 0 || stop != nil {
		t.Fatalf("a hidden tab must not fail the run, code=%d stop=%v:\n%s", code, stop, out)
	}
	line := rowLine(t, out, "tab is visible after focus")
	if !strings.HasPrefix(line, "[SKIP]") || !strings.Contains(line, "could not run here") {
		t.Fatalf("hidden tab row: %s", line)
	}
	if strings.Contains(out, "[FAIL]") {
		t.Fatalf("no check failed:\n%s", out)
	}
	if !strings.Contains(out, "17/18 checks passed (1 could not run here") {
		t.Fatalf("tally must count the skip apart from the passes:\n%s", out)
	}
}

// --- no-Dia accounting, driven through Config.Call -------------------------

func noDiaCall(map[string]any, time.Duration) (map[string]any, *CannotRun) {
	return map[string]any{"ok": false, "error": "timeout waiting for extension"}, nil
}

func TestSelftestNoDiaAccountsForEveryCheck(t *testing.T) {
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	cfg.Call = noDiaCall
	writeFile(t, filepath.Join(root, ".bridge-token"), "nodia-token\n")
	code, stop := SelftestRun(cfg)
	out := outText(cfg)
	if code == 0 {
		t.Fatal("a run without Dia must exit non-zero")
	}
	assertAccounted(t, out)
	if n := strings.Count(out, "cannot run without Dia"); n != 18 {
		t.Fatalf("every check names Dia, got %d:\n%s", n, out)
	}
	if strings.Contains(out, "[FAIL]") {
		t.Fatalf("a missing extension is not a broken check:\n%s", out)
	}
	if stop == nil || !strings.Contains(stop.Line, "chrome://extensions") {
		t.Fatalf("the line says what to do: %v", stop)
	}
}

func TestSelftestNoBridgeAccountsForEveryCheck(t *testing.T) {
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	cfg.Call = func(map[string]any, time.Duration) (map[string]any, *CannotRun) {
		return nil, &CannotRun{Line: unreachableLine(cfg), Reason: "without the bridge"}
	}
	writeFile(t, filepath.Join(root, ".bridge-token"), "nodia-token\n")
	code, stop := SelftestRun(cfg)
	out := outText(cfg)
	if code == 0 {
		t.Fatal("a run without a bridge must exit non-zero")
	}
	assertAccounted(t, out)
	if !strings.Contains(out, "cannot run without the bridge") {
		t.Fatalf("skip reason:\n%s", out)
	}
	if stop == nil || !strings.Contains(stop.Line, "9777") || !strings.Contains(stop.Line, "bridge serve") {
		t.Fatalf("the fix line still reaches the screen: %v", stop)
	}
}

// fakeDia answers every command, with the fetch value and network list
// under test (the Python FakeDia).
type fakeDia struct {
	fetchValue any
	requests   []map[string]any
}

func (f *fakeDia) call(cmd map[string]any, _ time.Duration) (map[string]any, *CannotRun) {
	kind, _ := cmd["type"].(string)
	expr, _ := cmd["expression"].(string)
	ok := func(result map[string]any) (map[string]any, *CannotRun) {
		return map[string]any{"ok": true, "result": result}, nil
	}
	switch kind {
	case "attach":
		tab := cmd["tabId"]
		if tab == nil {
			tab = 1
		}
		return ok(map[string]any{"tabId": tab})
	case "snapshot":
		return ok(map[string]any{"elements": []any{
			map[string]any{"role": "button"}, map[string]any{"role": "link"}}})
	case "fill":
		return ok(map[string]any{"value": "hello from the agent"})
	case "network":
		list := make([]any, len(f.requests))
		for i, r := range f.requests {
			list[i] = r
		}
		return ok(map[string]any{"requests": list})
	case "body":
		return ok(map[string]any{"body": "<html>example</html>"})
	case "ensure_window":
		return ok(map[string]any{"windowId": 7})
	case "claim":
		return ok(map[string]any{"tabId": 2, "windowId": 7, "ours": true, "ownerVerified": true})
	case "detach":
		return ok(map[string]any{"detached": []any{2}})
	case "close_tab":
		return ok(map[string]any{"closed": 2})
	case "console":
		return ok(map[string]any{"entries": []any{
			map[string]any{"text": "dia-bridge console probe"}}})
	case "shot":
		return ok(map[string]any{"base64": "aGVsbG8="})
	case "eval":
		switch {
		case strings.Contains(expr, "dia-body=1"):
			// A body is only readable from the session that saw the request,
			// so the probe records itself the way the browser would.
			f.requests = append(f.requests, map[string]any{
				"requestId": "own", "url": "https://example.com/?dia-body=1", "status": 200})
			return ok(map[string]any{"value": 200})
		case strings.Contains(expr, "dia-probe=1"):
			return ok(map[string]any{"value": f.fetchValue})
		case strings.Contains(expr, "visibilityState"):
			return ok(map[string]any{"value": "visible"})
		case strings.Contains(expr, "timer ran"):
			return ok(map[string]any{"value": "timer ran"})
		case strings.Contains(expr, "dia-bridge-out"):
			return ok(map[string]any{"value": "clicked:hello from the agent"})
		case strings.Contains(expr, "JSON.stringify"):
			return ok(map[string]any{"value": "{}"})
		default:
			return ok(map[string]any{"value": true})
		}
	}
	return ok(map[string]any{})
}

var requestsOK = []map[string]any{
	{"requestId": "r1", "url": "https://example.com/?dia-probe=1", "status": 200},
	{"requestId": "r2", "url": "https://example.com/?dia-body=1", "status": 200},
}

func rowLine(t *testing.T, out, name string) string {
	t.Helper()
	re := regexp.MustCompile(`^\[(?:PASS|FAIL|SKIP)\] ` + regexp.QuoteMeta(name) + `(?:  .*)?$`)
	for _, ln := range strings.Split(out, "\n") {
		if re.MatchString(ln) {
			return ln
		}
	}
	t.Fatalf("no row line for %q in:\n%s", name, out)
	return ""
}

func runWithFake(t *testing.T, fetchValue any, requests []map[string]any) (string, int) {
	t.Helper()
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	fake := &fakeDia{fetchValue: fetchValue, requests: requests}
	cfg.Call = fake.call
	cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	code, _ := SelftestRun(cfg)
	return outText(cfg), code
}

func TestSelftestGreenRunStillPrints18Of18(t *testing.T) {
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	cfg.Call = (&fakeDia{fetchValue: 200, requests: requestsOK}).call
	cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	code, stop := SelftestRun(cfg)
	out := outText(cfg)
	if code != 0 || stop != nil {
		t.Fatalf("code=%d stop=%v out=%s", code, stop, out)
	}
	if !strings.Contains(out, "\n18/18 checks passed\n") {
		t.Fatalf("green line must keep its old shape:\n%s", out)
	}
	if regexp.MustCompile(`of 18 checks passed`).MatchString(out) {
		t.Fatalf("green line must not use the partial shape:\n%s", out)
	}
	if len(Checks) != 18 {
		t.Fatalf("still eighteen rows, got %d", len(Checks))
	}
}

func TestSelftestFetchRowChecksThePage(t *testing.T) {
	out, rc := runWithFake(t, "ERR TypeError: Failed to fetch", requestsOK)
	line := rowLine(t, out, "fetch completes on focused tab")
	if !strings.HasPrefix(line, "[FAIL]") || !strings.Contains(line, "TypeError: Failed to fetch") {
		t.Fatalf("the row passed on an error the page reported: %s", line)
	}
	if rc != 1 {
		t.Fatalf("rc=%d, want 1", rc)
	}

	out, rc = runWithFake(t, 200, requestsOK)
	line = rowLine(t, out, "fetch completes on focused tab")
	if !strings.HasPrefix(line, "[PASS]") || !strings.Contains(line, "200") || rc != 0 {
		t.Fatalf("line=%s rc=%d", line, rc)
	}
}

func TestSelftestNetworkRowNeedsAResponse(t *testing.T) {
	noStatus := []map[string]any{
		{"requestId": "r1", "url": "https://example.com/?dia-probe=1", "status": nil}}
	out, rc := runWithFake(t, 200, noStatus)
	line := rowLine(t, out, "network capture")
	if !strings.HasPrefix(line, "[FAIL]") || !strings.Contains(line, "no response was captured") {
		t.Fatalf("the row passed while every request had no status: %s", line)
	}
	if rc != 1 {
		t.Fatalf("rc=%d, want 1", rc)
	}

	out, rc = runWithFake(t, 200, requestsOK[:1])
	line = rowLine(t, out, "network capture")
	if !strings.HasPrefix(line, "[PASS]") || !strings.Contains(line, "200") || rc != 0 {
		t.Fatalf("line=%s rc=%d", line, rc)
	}
}

func TestSelftestScreenshotWritten(t *testing.T) {
	dir := t.TempDir()
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	cfg.Call = (&fakeDia{fetchValue: 200, requests: requestsOK}).call
	shotDir := filepath.Join(dir, "private-shots")
	cfg.ScreenshotPath = filepath.Join(shotDir, "shot.png")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	if code, _ := SelftestRun(cfg); code != 0 {
		t.Fatalf("code=%d out=%s", code, outText(cfg))
	}
	data, err := os.ReadFile(cfg.ScreenshotPath)
	if err != nil || string(data) != "hello" {
		t.Fatalf("screenshot = %q err=%v", data, err)
	}
	dirInfo, err := os.Stat(shotDir)
	if err != nil {
		t.Fatalf("stat screenshot dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("screenshot dir perm = %o, want 0700", perm)
	}
	info, err := os.Stat(cfg.ScreenshotPath)
	if err != nil {
		t.Fatalf("stat screenshot: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("screenshot perm = %o, want 0600", perm)
	}
}

func TestCannotRunErrorAndSelftestMain(t *testing.T) {
	cr := &CannotRun{Line: "bridge unreachable", Reason: "without a bridge"}
	if got := cr.Error(); got != "bridge unreachable" {
		t.Fatalf("CannotRun.Error() = %q, want %q", got, "bridge unreachable")
	}

	// Missing token -> exit 1, nothing on stderr.
	cfg, _ := selftestCfg(t, "http://127.0.0.1:9777")
	if rc := SelftestMain(nil, cfg); rc != 1 {
		t.Fatalf("missing token rc=%d, want 1", rc)
	}

	// Stop error -> exit 1 and stop.Line written to Err.
	cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	cfg.Call = func(cmd map[string]any, timeout time.Duration) (map[string]any, *CannotRun) {
		return nil, &CannotRun{Line: "bridge down line", Reason: "without a bridge"}
	}
	if rc := SelftestMain(nil, cfg); rc != 1 {
		t.Fatalf("stop error rc=%d, want 1", rc)
	}
	if !strings.Contains(cfg.Err.(*bytes.Buffer).String(), "bridge down line") {
		t.Fatalf("expected stop.Line on stderr, got: %q", cfg.Err.(*bytes.Buffer).String())
	}

	// Full green run -> exit 0.
	cfg, root = selftestCfg(t, "http://127.0.0.1:9777")
	writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
	cfg.Call = (&fakeDia{fetchValue: 200, requests: requestsOK}).call
	cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
	if rc := SelftestMain(nil, cfg); rc != 0 {
		t.Fatalf("green SelftestMain rc=%d, want 0\nout:\n%s", rc, outText(cfg))
	}
}

func TestHTTPCallSurfacesBad200Bodies(t *testing.T) {
	t.Run("malformed JSON on HTTP 200 returns CannotRun", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{not valid json`))
		}))
		t.Cleanup(srv.Close)

		cfg, root := selftestCfg(t, srv.URL)
		writeFile(t, filepath.Join(root, ".bridge-token"), selftestToken+"\n")
		res, stop := HTTPCall(cfg, map[string]any{"type": "status"}, 5*time.Second)
		if stop == nil {
			t.Fatalf("expected *CannotRun for malformed HTTP 200 JSON, got res=%#v", res)
		}
	})

	t.Run("truncated HTTP 200 body returns CannotRun", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("ResponseWriter does not support hijacking")
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				t.Fatal(err)
			}
			_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n{\"ok\":true")
			_ = buf.Flush()
			_ = conn.Close()
		}))
		t.Cleanup(srv.Close)

		cfg, root := selftestCfg(t, srv.URL)
		writeFile(t, filepath.Join(root, ".bridge-token"), selftestToken+"\n")
		res, stop := HTTPCall(cfg, map[string]any{"type": "status"}, 5*time.Second)
		if stop == nil {
			t.Fatalf("expected *CannotRun for truncated HTTP 200 body, got res=%#v", res)
		}
	})

	t.Run("empty HTTP 200 body returns empty map", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		cfg, root := selftestCfg(t, srv.URL)
		writeFile(t, filepath.Join(root, ".bridge-token"), selftestToken+"\n")
		res, stop := HTTPCall(cfg, map[string]any{"type": "status"}, 5*time.Second)
		if stop != nil || res == nil || len(res) != 0 {
			t.Fatalf("empty 200 body: res=%#v stop=%v, want empty map and nil stop", res, stop)
		}
	})
}

func TestSelftestScreenshotDecodeAndWriteErrorsFail(t *testing.T) {
	t.Run("invalid base64 fails screenshot check", func(t *testing.T) {
		cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
		base := &fakeDia{fetchValue: 200, requests: requestsOK}
		cfg.Call = func(cmd map[string]any, timeout time.Duration) (map[string]any, *CannotRun) {
			if cmd["type"] == "shot" {
				return map[string]any{"ok": true, "result": map[string]any{"base64": "%%%not-base64%%%"}}, nil
			}
			return base.call(cmd, timeout)
		}
		cfg.ScreenshotPath = filepath.Join(t.TempDir(), "shot.png")
		writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
		code, _ := SelftestRun(cfg)
		out := outText(cfg)
		line := rowLine(t, out, "screenshot")
		if !strings.HasPrefix(line, "[FAIL]") || code != 1 {
			t.Fatalf("invalid base64 must fail screenshot row: code=%d line=%q\n%s", code, line, out)
		}
	})

	t.Run("write failure fails screenshot check", func(t *testing.T) {
		cfg, root := selftestCfg(t, "http://127.0.0.1:9777")
		cfg.Call = (&fakeDia{fetchValue: 200, requests: requestsOK}).call
		// Point ScreenshotPath at a directory so os.WriteFile fails.
		cfg.ScreenshotPath = t.TempDir()
		writeFile(t, filepath.Join(root, ".bridge-token"), "stub-token\n")
		code, _ := SelftestRun(cfg)
		out := outText(cfg)
		line := rowLine(t, out, "screenshot")
		if !strings.HasPrefix(line, "[FAIL]") || code != 1 {
			t.Fatalf("write error must fail screenshot row: code=%d line=%q\n%s", code, line, out)
		}
	})
}
