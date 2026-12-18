package setuptools

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
	"github.com/jayptl-me/handcium/internal/envcompat"
	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

// Checks is one name per self-test row, in run order: 18, like the tally.
var Checks = []string{
	"attach to live tab",
	"focus tab (Page.bringToFront)",
	"tab is visible after focus",
	"timers run (not frozen)",
	"eval / read page state",
	"snapshot (accessibility elements)",
	"inject throwaway widget",
	"fill input via native setter",
	"click element",
	"click+fill roundtrip",
	"clean up injected widget",
	"fetch completes on focused tab",
	"network capture",
	"read response body (own tab)",
	"emit console message",
	"console capture",
	"screenshot",
	"detach (banner cleared)",
}

// CannotRun stops the checks: the bridge or Dia cannot answer. Line is the
// one line a person reads; Reason completes "cannot run <reason>".
type CannotRun struct {
	Line   string
	Reason string
}

func (e *CannotRun) Error() string { return e.Line }

// TokenPath is $HANDCIUM_BRIDGE_TOKEN_PATH (legacy $DIA_BRIDGE_TOKEN_PATH),
// else .bridge-token at the root.
func TokenPath(c Config) string {
	return bridgecommand.TokenPath(bridgecommand.TokenPathOptions{
		EnvVars:  envcompat.Names("BRIDGE_TOKEN_PATH"),
		Fallback: filepath.Join(c.withDefaults().Root, bridgecommand.DefaultTokenFile),
	})
}

// LoadToken is the bridge's local secret, or "" when there is none. The
// value is never printed.
func LoadToken(c Config) string {
	tok, err := bridgecommand.ReadTokenFile(TokenPath(c))
	if err != nil {
		return ""
	}
	return tok
}

func missingTokenLine(c Config) string {
	return fmt.Sprintf("no bridge token at %s - create both copies with: %s rotate-token --apply",
		TokenPath(c), c.withDefaults().Binary)
}

func refusedTokenLine(c Config) string {
	return "the bridge refused the token - it and the extension disagree about the one they hold. " +
		fmt.Sprintf("Write both sides with: %s rotate-token --apply, then Reload the "+
			"extension in chrome://extensions; a bridge started before the token changed needs a restart",
			c.withDefaults().Binary)
}

func unreachableLine(c Config) string {
	return fmt.Sprintf("nothing is listening on 127.0.0.1:9777 - start the bridge with: %s bridge serve",
		c.withDefaults().Binary)
}

func httpStatusLine(code int) string {
	return fmt.Sprintf("the bridge answered HTTP %d - see its log for the cause", code)
}

// HTTPCall is the default self-test call: POST /request with the token, no
// proxy. A missing token sends nothing (the bridge would only say 403).
func HTTPCall(c Config, cmd map[string]any, timeout time.Duration) (map[string]any, *CannotRun) {
	c = c.withDefaults()
	token := LoadToken(c)
	if token == "" {
		return nil, &CannotRun{Line: missingTokenLine(c), Reason: "without a bridge token"}
	}
	payload := map[string]any{"cmd": cmd, "timeout": timeout.Seconds()}
	body := marshalNoEscape(payload)
	url := strings.TrimRight(c.BridgeURL, "/") + "/request"
	if refusal := bridgecommand.BridgeURLRefusal(url); refusal != "" {
		return nil, &CannotRun{Line: refusal, Reason: "without the bridge"}
	}
	client := bridgecommand.ClientWithTimeout(timeout + 10*time.Second)
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return nil, &CannotRun{Line: unreachableLine(c), Reason: "without the bridge"}
	}
	req.Header.Set("content-type", "application/json")
	bridgecommand.SetTokenHeader(req, token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, &CannotRun{Line: unreachableLine(c), Reason: "without the bridge"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 {
		return nil, &CannotRun{Line: refusedTokenLine(c), Reason: "with a token the bridge refuses"}
	}
	if resp.StatusCode != 200 {
		return nil, &CannotRun{Line: httpStatusLine(resp.StatusCode),
			Reason: fmt.Sprintf("while the bridge answers HTTP %d", resp.StatusCode)}
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &CannotRun{
			Line:   fmt.Sprintf("could not read the bridge response (%v)", err),
			Reason: "while reading the bridge response",
		}
	}
	var m map[string]any
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, &CannotRun{
				Line:   fmt.Sprintf("the bridge returned invalid JSON (%v)", err),
				Reason: "while the bridge returns invalid JSON",
			}
		}
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func (c Config) call(cmd map[string]any, timeout time.Duration) (map[string]any, *CannotRun) {
	if c.Call != nil {
		return c.Call(cmd, timeout)
	}
	return HTTPCall(c, cmd, timeout)
}

// scopedCall sends one owner-scoped command for the selftest's own tab.
// Legacy close_tab and detach are refused by the bridge (HTTP 409); the
// old cleanup panicked on that refusal, aborting every later check and
// leaking the probe tab. A scoped failure is reported as an ordinary
// ok:false reply instead, so the tally still accounts for each check.
func (c Config) scopedCall(cmd map[string]any, timeout time.Duration) map[string]any {
	c = c.withDefaults()
	if c.Call != nil {
		res, cr := c.Call(cmd, timeout)
		if cr != nil {
			return map[string]any{"ok": false, "error": cr.Line}
		}
		if res == nil {
			return map[string]any{"ok": false, "error": "no reply"}
		}
		return res
	}
	token := LoadToken(c)
	if token == "" {
		return map[string]any{"ok": false, "error": missingTokenLine(c)}
	}
	endpoint, err := lease.ScopedURL(c.BridgeURL)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	payload := map[string]any{"cmd": lease.ScopedCommand(cmd), "timeout": timeout.Seconds()}
	body := marshalNoEscape(payload)
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return map[string]any{"ok": false, "error": unreachableLine(c)}
	}
	req.Header.Set("content-type", "application/json")
	bridgecommand.SetTokenHeader(req, token)
	// Never replay a token-bearing command at a redirect target.
	client := bridgecommand.ClientWithTimeout(timeout + 10*time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"ok": false, "error": unreachableLine(c)}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return map[string]any{"ok": false, "error": httpStatusLine(resp.StatusCode)}
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil || m["scopedProtocol"] != lease.ScopedProtocol {
		return map[string]any{"ok": false, "error": "scoped reply unconfirmed"}
	}
	return m
}

func okRow(c Config, name string, res map[string]any, detail string) bool {
	good := sysutil.StrictBool(res["ok"])
	mark := "PASS"
	if !good {
		mark = "FAIL"
	}
	if detail != "" {
		fmt.Fprintf(c.Out, "[%s] %s  %s\n", mark, name, detail)
	} else {
		fmt.Fprintf(c.Out, "[%s] %s\n", mark, name)
	}
	if !good {
		fmt.Fprintf(c.Out, "         %s\n", sysutil.TruncateRunes(fmt.Sprint(orEmpty(res["error"])), 200))
	}
	return good
}

func orEmpty(v any) any {
	if v == nil {
		return "None"
	}
	return v
}

func pythonStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func resultMap(res map[string]any) map[string]any {
	if m, ok := res["result"].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func resultValue(res map[string]any) any {
	if !sysutil.StrictBool(res["ok"]) {
		return nil
	}
	return resultMap(res)["value"]
}

// HTTPStatus is the status the page or network reader reported, or nil.
// Only a numeric status counts as a completed round trip.
func HTTPStatus(value any) *int {
	if b, ok := value.(bool); ok && b {
		return nil
	}
	if _, isBool := value.(bool); isBool {
		return nil
	}
	var n int
	switch v := value.(type) {
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return nil
		}
		n = parsed
	case int:
		n = v
	case int64:
		n = int(v)
	case float64:
		if v != float64(int(v)) {
			return nil
		}
		n = int(v)
	case json.Number:
		parsed, err := v.Int64()
		if err != nil {
			return nil
		}
		n = int(parsed)
	default:
		return nil
	}
	if n < 100 || n > 599 {
		return nil
	}
	return &n
}

func noExtension(res map[string]any) bool {
	errText := strings.ToLower(fmt.Sprint(orEmptyStr(res["error"])))
	return strings.Contains(errText, "timeout waiting for extension") ||
		strings.Contains(errText, "no tabs") || strings.Contains(errText, "no page")
}

func orEmptyStr(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func extensionLine(res map[string]any) string {
	errText := orEmptyStr(res["error"])
	if errText == "" {
		errText = "no error given"
	}
	return "no Dia extension is answering (" + sysutil.TruncateRunes(errText, 120) +
		") - load it in Dia at chrome://extensions, Developer mode, Load unpacked, choose the " +
		"extension folder, then run this again"
}

func skipLine(c Config, name, reason string) {
	fmt.Fprintf(c.Out, "[SKIP] %s  cannot run %s\n", name, reason)
}

// Tally prints one readable line and returns the exit code.
func Tally(c Config, results []bool) int {
	c = c.withDefaults()
	passed := 0
	for _, r := range results {
		if r {
			passed++
		}
	}
	total := len(Checks)
	if len(results) == total && passed == total {
		fmt.Fprintf(c.Out, "\n%d/%d checks passed\n", passed, len(results))
		return 0
	}
	unrun := total - len(results)
	suffix := ""
	if unrun != 0 {
		suffix = fmt.Sprintf(" (%d could not run)", unrun)
	}
	fmt.Fprintf(c.Out, "\n%d of %d checks passed%s\n", passed, total, suffix)
	return 1
}

const injectWidgetJS = `(function(){
      document.getElementById('dia-bridge-test')?.remove();
      const d=document.createElement('div'); d.id='dia-bridge-test';
      d.style.cssText='position:fixed;right:8px;bottom:8px;z-index:2147483647;background:#111;color:#fff;padding:8px;font:12px system-ui';
      d.innerHTML='<input id="dia-bridge-input" placeholder="x"><button id="dia-bridge-btn">Go</button><span id="dia-bridge-out"></span>';
      document.body.appendChild(d);
      document.getElementById('dia-bridge-btn').onclick=()=>{document.getElementById('dia-bridge-out').textContent='clicked:'+document.getElementById('dia-bridge-input').value;};
      return true;})()`

// runChecks runs the 18 checks. A CannotRun panic unwinds to SelftestRun,
// which accounts for every unrun check. Sleeps go through Config.Sleep so
// tests run instantly.
func runChecks(c Config, results *[]bool) (stop *CannotRun) {
	defer func() {
		if r := recover(); r != nil {
			if cr, ok := r.(*CannotRun); ok {
				stop = cr
				return
			}
			panic(r)
		}
	}()
	call := func(cmd map[string]any, timeout time.Duration) map[string]any {
		res, cr := c.call(cmd, timeout)
		if cr != nil {
			panic(cr)
		}
		return res
	}
	defaultCall := func(cmd map[string]any) map[string]any { return call(cmd, 40*time.Second) }
	appendOK := func(name string, res map[string]any, detail string) {
		*results = append(*results, okRow(c, name, res, detail))
	}

	res := call(map[string]any{"type": "attach"}, 20*time.Second)
	attached := sysutil.StrictBool(res["ok"])
	homeTab := resultMap(res)["tabId"]
	if !attached && noExtension(res) {
		panic(&CannotRun{Line: extensionLine(res), Reason: "without Dia"})
	}
	appendOK("attach to live tab", res, sysutil.TruncateRunes(marshalNoEscape(res["result"]), 110))
	if !attached {
		line := orEmptyStr(res["error"])
		if line == "" {
			line = "attach failed"
		}
		panic(&CannotRun{Line: sysutil.TruncateRunes(line, 200), Reason: "without an attached tab"})
	}

	res = defaultCall(map[string]any{"type": "cdp", "method": "Page.bringToFront", "params": map[string]any{}})
	appendOK("focus tab (Page.bringToFront)", res, "")
	c.Sleep(500 * time.Millisecond)

	res = defaultCall(map[string]any{"type": "eval", "expression": "document.visibilityState"})
	appendOK("tab is visible after focus", res, pythonStr(resultValue(res)))

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "new Promise(r=>setTimeout(()=>r('timer ran'),50))", "awaitPromise": true})
	appendOK("timers run (not frozen)", res, pythonStr(resultValue(res)))

	res = defaultCall(map[string]any{"type": "eval", "expression": "JSON.stringify({title:document.title," +
		"url:location.href,w:innerWidth,h:innerHeight,els:document.querySelectorAll('*').length})"})
	appendOK("eval / read page state", res, sysutil.TruncateRunes(pythonStr(resultValue(res)), 150))

	res = defaultCall(map[string]any{"type": "snapshot"})
	els, _ := resultMap(res)["elements"].([]any)
	roles := make([]string, 0, 6)
	for i, e := range els {
		if i >= 6 {
			break
		}
		if m, ok := e.(map[string]any); ok {
			roles = append(roles, fmt.Sprint(m["role"]))
		}
	}
	appendOK("snapshot (accessibility elements)", res,
		fmt.Sprintf("%d elements, e.g. %v", len(els), roles))

	res = defaultCall(map[string]any{"type": "eval", "expression": injectWidgetJS})
	appendOK("inject throwaway widget", res, "")

	res = defaultCall(map[string]any{"type": "fill", "selector": "#dia-bridge-input", "value": "hello from the agent"})
	appendOK("fill input via native setter", res, pythonStr(resultValue(res)))

	res = defaultCall(map[string]any{"type": "click", "selector": "#dia-bridge-btn"})
	appendOK("click element", res, sysutil.TruncateRunes(marshalNoEscape(res["result"]), 100))

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "document.getElementById('dia-bridge-out').textContent"})
	val := resultValue(res)
	appendOK("click+fill roundtrip", res, pythonStr(val))
	if val != "clicked:hello from the agent" {
		fmt.Fprintln(c.Out, "        unexpected roundtrip value")
		(*results)[len(*results)-1] = false
	}

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "document.getElementById('dia-bridge-test').remove(); true"})
	appendOK("clean up injected widget", res, "")

	// Network: fire a same-origin request, then read it back plus its body.
	fetchExpr := "fetch(location.pathname + '?dia-probe=1', {cache:'no-store'})" +
		".then(r=>r.status).catch(e=>'ERR '+e)"
	res = defaultCall(map[string]any{"type": "eval", "expression": fetchExpr, "awaitPromise": true})
	fetchValue := resultValue(res)
	if status := HTTPStatus(fetchValue); !sysutil.StrictBool(res["ok"]) {
		appendOK("fetch completes on focused tab", res, "")
	} else if status == nil {
		// A delivered command is not a completed fetch: the page's own
		// answer is the check, and its error text is the useful line.
		appendOK("fetch completes on focused tab",
			map[string]any{"ok": false, "error": "the page returned no HTTP status"},
			sysutil.TruncateRunes(pythonStr(fetchValue), 40))
	} else {
		appendOK("fetch completes on focused tab", res, sysutil.TruncateRunes(pythonStr(fetchValue), 40))
	}

	c.Sleep(time.Second)
	res = defaultCall(map[string]any{"type": "network", "limit": 20})
	reqs, _ := resultMap(res)["requests"].([]any)
	var withStatus []map[string]any
	for _, r := range reqs {
		if m, ok := r.(map[string]any); ok && HTTPStatus(m["status"]) != nil {
			withStatus = append(withStatus, m)
		}
	}
	var probe []map[string]any
	for _, r := range withStatus {
		if strings.Contains(fmt.Sprint(r["url"]), "dia-probe=1") {
			probe = append(probe, r)
		}
	}
	target := map[string]any(nil)
	switch {
	case len(probe) > 0:
		target = probe[len(probe)-1]
	case len(withStatus) > 0:
		target = withStatus[len(withStatus)-1]
	}
	if !sysutil.StrictBool(res["ok"]) {
		appendOK("network capture", res, "")
	} else if len(withStatus) == 0 {
		// Counting requests is not capturing one: no status, no response.
		appendOK("network capture",
			map[string]any{"ok": false, "error": "no captured request carries an HTTP status"},
			fmt.Sprintf("%d requests; no response was captured", len(reqs)))
	} else {
		appendOK("network capture", res, fmt.Sprintf("%d requests; last with status=%s status=%v",
			len(reqs), sysutil.TruncateRunes(fmt.Sprint(target["url"]), 60), target["status"]))
	}

	// Bodies on a page we do not own can be refused, so verify retrieval
	// on a tab this test opens and closes itself. Claim, eval, detach
	// and close ride the scoped protocol under one selftest owner, so
	// cleanup can never fall back to the refused legacy path.
	ownOwner := lease.NewAgentID()
	ownWin := c.scopedCall(map[string]any{"type": "ensure_window", "agent": ownOwner, "requireOwner": true}, 20*time.Second)
	var ownTab any
	if ownWindow := resultMap(ownWin)["windowId"]; ownWindow != nil {
		claimed := c.scopedCall(map[string]any{"type": "claim", "agent": ownOwner, "requireOwner": true,
			"windowId": ownWindow, "url": "https://example.com/", "active": true}, 20*time.Second)
		ownTab = resultMap(claimed)["tabId"]
	}
	var ownDetach map[string]any
	if ownTab != nil {
		c.Sleep(time.Second)
		c.scopedCall(map[string]any{"type": "attach", "agent": ownOwner, "requireOwner": true, "tabId": ownTab}, 20*time.Second)
		c.scopedCall(map[string]any{"type": "eval", "agent": ownOwner, "requireOwner": true, "tabId": ownTab,
			"expression": "fetch('/?dia-body=1',{cache:'no-store'}).then(r=>r.status)", "awaitPromise": true},
			40*time.Second)
		c.Sleep(time.Second)
		// network and body follow the worker's legacy selection, and a scoped
		// attach deliberately leaves that alone (background.js:206, :249), so
		// without this the probe is read from the session that never saw it and
		// Network.getResponseBody answers -32000 (measured 17 Dec 2026). Our own
		// tab is owned, so naming it here is allowed and moves only the reader.
		call(map[string]any{"type": "attach", "tabId": ownTab}, 20*time.Second)
		ownRes := defaultCall(map[string]any{"type": "network", "limit": 20})
		ownReqs, _ := resultMap(ownRes)["requests"].([]any)
		var ownProbe []map[string]any
		for _, r := range ownReqs {
			if m, ok := r.(map[string]any); ok && strings.Contains(fmt.Sprint(m["url"]), "dia-body=1") {
				ownProbe = append(ownProbe, m)
			}
		}
		if len(ownProbe) > 0 {
			res = defaultCall(map[string]any{"type": "body",
				"requestId": ownProbe[len(ownProbe)-1]["requestId"], "max": 200})
			body := ""
			if sysutil.StrictBool(res["ok"]) {
				if s, ok := resultMap(res)["body"].(string); ok {
					body = s
				}
			}
			appendOK("read response body (own tab)", res,
				fmt.Sprintf("%d chars: %s", len(body), sysutil.TruncateRunes(fmt.Sprintf("%q", body), 60)))
		} else {
			appendOK("read response body (own tab)",
				map[string]any{"ok": false, "error": "probe request not captured"}, "")
		}
		ownDetach = c.scopedCall(map[string]any{"type": "detach", "agent": ownOwner, "requireOwner": true, "tabId": ownTab}, 20*time.Second)
		c.scopedCall(map[string]any{"type": "close_tab", "agent": ownOwner, "requireOwner": true, "tabId": ownTab}, 20*time.Second)
		if homeTab != nil {
			call(map[string]any{"type": "attach", "tabId": homeTab}, 20*time.Second)
			defaultCall(map[string]any{"type": "cdp", "method": "Page.bringToFront", "params": map[string]any{}})
		}
	} else {
		appendOK("read response body (own tab)",
			map[string]any{"ok": false, "error": "could not open a tab"}, "")
	}

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "console.log('dia-bridge console probe'); 'ok'"})
	appendOK("emit console message", res, "")
	res = defaultCall(map[string]any{"type": "console", "limit": 10})
	entries, _ := resultMap(res)["entries"].([]any)
	hits := false
	for _, e := range entries {
		if m, ok := e.(map[string]any); ok && strings.Contains(fmt.Sprint(m["text"]), "dia-bridge") {
			hits = true
		}
	}
	appendOK("console capture", res, fmt.Sprintf("%d entries, probe found=%s", len(entries), pythonStr(hits)))

	res = call(map[string]any{"type": "shot", "format": "png"}, 60*time.Second)
	data := ""
	if sysutil.StrictBool(res["ok"]) {
		if s, ok := resultMap(res)["base64"].(string); ok {
			data = s
		}
	}
	if data != "" {
		raw, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			appendOK("screenshot",
				map[string]any{"ok": false, "error": fmt.Sprintf("invalid screenshot base64: %v", err)},
				"")
		} else {
			path := c.ScreenshotPath
			if path == "" {
				path = "/tmp/dia-live-selftest.png"
			}
			if err := writePrivateScreenshot(path, raw); err != nil {
				appendOK("screenshot",
					map[string]any{"ok": false, "error": fmt.Sprintf("could not write screenshot %s: %v", path, err)},
					"")
			} else {
				appendOK("screenshot", res, fmt.Sprintf("%d bytes -> %s", len(raw), path))
			}
		}
	} else {
		appendOK("screenshot", res, "")
	}

	// The detach row reports the scoped detach of the selftest's own
	// tab above. The live tab attached for the early checks is Jay's,
	// so no scoped detach may touch it; its banner clears when that
	// attachment ends with the worker, never by a sweep from here.
	if ownDetach != nil {
		appendOK("detach (banner cleared)", ownDetach, "")
	} else {
		appendOK("detach (banner cleared)",
			map[string]any{"ok": false, "error": "no own tab was detached"}, "")
	}
	return nil
}

func writePrivateScreenshot(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(dir, ".dia-selftest-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// SelftestRun runs every check it can and accounts for the rest: a check
// that cannot run says so instead of failing, so "not installed yet" never
// reads as "broken". The returned CannotRun (when non-nil) is the one-line
// stop reason the CLI prints to stderr, like the Python SystemExit line.
func SelftestRun(c Config) (int, *CannotRun) {
	c = c.withDefaults()
	if LoadToken(c) == "" {
		for _, name := range Checks {
			skipLine(c, name, "without a bridge token")
		}
		Tally(c, nil)
		fmt.Fprintln(c.Out, missingTokenLine(c))
		return 1, nil
	}
	var results []bool
	stop := runChecks(c, &results)
	if stop != nil {
		for _, name := range Checks[len(results):] {
			skipLine(c, name, stop.Reason)
		}
		Tally(c, results)
		return 1, stop
	}
	return Tally(c, results), nil
}

// SelftestMain is the selftest CLI: exit 0 only on a full pass.
func SelftestMain(args []string, c Config) int {
	c = c.withDefaults()
	code, stop := SelftestRun(c)
	if stop != nil {
		fmt.Fprintln(c.Err, stop.Line)
	}
	return code
}

// RunSelftest is the cmd/handcium entry point for `selftest`.
func RunSelftest(args []string) int { return SelftestMain(args, Config{}) }
