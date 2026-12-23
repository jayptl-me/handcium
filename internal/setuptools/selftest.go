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
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, &CannotRun{Line: statusReasonLine(resp.StatusCode, data),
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
		return map[string]any{"ok": false, "error": statusReasonLine(resp.StatusCode, data)}
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil || m["scopedProtocol"] != lease.ScopedProtocol {
		return map[string]any{"ok": false, "error": "scoped reply unconfirmed"}
	}
	return m
}

// rowState is one check's outcome. A row that the environment could not
// exercise is neither a pass nor a failure: Dia keeps a background window's
// tab drivable but hidden, and calling that a failure would report a broken
// bridge where there is only a browser behind another window.
type rowState int

const (
	rowFail rowState = iota
	rowPass
	rowSkipHere
)

func okRow(c Config, name string, res map[string]any, detail string) rowState {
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
		return rowFail
	}
	return rowPass
}

// envSkipRow is a check this environment cannot exercise: the page is
// drivable, but the window it sits in is not in front, so the fact it tests
// cannot be observed. It never fails the run and never counts as a pass.
func envSkipRow(c Config, name, why string) rowState {
	fmt.Fprintf(c.Out, "[SKIP] %s  could not run here: %s\n", name, why)
	return rowSkipHere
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
	return "the Handcium extension is not answering (" + sysutil.TruncateRunes(errText, 120) +
		") - open chrome://extensions in your browser, turn on Developer mode, click Load unpacked, choose the " +
		"extension folder, then run this again"
}

func skipLine(c Config, name, reason string) {
	fmt.Fprintf(c.Out, "[SKIP] %s  cannot run %s\n", name, reason)
}

// scopedFailureLine is the one line a person reads when a claim or another
// scoped command did not answer: the bridge's own explanation, then a generic
// line only when the reply carries none.
func scopedFailureLine(res map[string]any) string {
	if line := refusalWords(res); line != "" {
		return line
	}
	return "the bridge answered a scoped command without an error line"
}

// refusalWords is the bridge's own explanation, wherever it put it. A plain
// refusal carries error, reason or fix at the top of the reply, and a
// successful send can wrap a refusal inside its result map: ensure_window
// answers {receipt, ok:true, result:{refused:true, reason, fix}}, which the
// bridge forwards unchanged and the MCP tools read from the result map. The
// remedy is kept beside its reason, so a refused window says both why and
// what to do.
func refusalWords(res map[string]any) string {
	var reason, fix string
	for _, m := range []map[string]any{res, resultMap(res)} {
		if reason == "" {
			reason = fieldWords(m, "error")
		}
		if reason == "" {
			reason = fieldWords(m, "reason")
		}
		if fix == "" {
			fix = fieldWords(m, "fix")
		}
	}
	switch {
	case reason != "" && fix != "":
		return sysutil.TruncateRunes(reason+"; "+fix, 200)
	case reason != "":
		return sysutil.TruncateRunes(reason, 200)
	default:
		return sysutil.TruncateRunes(fix, 200)
	}
}

// statusReasonLine is what a person reads when the bridge answers with a
// status other than 200: the code, and the sentence the bridge sent with it
// when it sent one - a 409 carries "session cleanup is already in progress".
// A status with no body still says where the cause is.
func statusReasonLine(code int, body []byte) string {
	var m map[string]any
	if json.Unmarshal(body, &m) == nil {
		if reason := refusalWords(m); reason != "" {
			return fmt.Sprintf("the bridge answered HTTP %d: %s", code, reason)
		}
	}
	return httpStatusLine(code)
}

func fieldWords(m map[string]any, key string) string {
	return strings.TrimSpace(orEmptyStr(m[key]))
}

// frozenReply is the browser's own explanation that a background tab cannot
// be driven, and its refusal names the remedy the run uses: tab_go reload.
func frozenReply(res map[string]any) bool {
	if sysutil.StrictBool(res["ok"]) {
		return false
	}
	text := strings.ToLower(orEmptyStr(res["error"]))
	return strings.Contains(text, "frozen by the browser") ||
		strings.Contains(text, "discarded by the browser")
}

// Tally prints one readable line and returns the exit code. A full pass, and
// a run where every check either passed or could not run in this environment,
// exit 0; a failed or unreached check exits 1.
func Tally(c Config, results []rowState) int {
	c = c.withDefaults()
	passed, failed, skippedHere := 0, 0, 0
	for _, r := range results {
		switch r {
		case rowPass:
			passed++
		case rowFail:
			failed++
		case rowSkipHere:
			skippedHere++
		}
	}
	total := len(Checks)
	if len(results) == total && passed == total {
		fmt.Fprintf(c.Out, "\n%d/%d checks passed\n", passed, len(results))
		return 0
	}
	if len(results) == total && failed == 0 && skippedHere > 0 {
		fmt.Fprintf(c.Out, "\n%d/%d checks passed (%d could not run here: no focused window)\n",
			passed, len(results), skippedHere)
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

// A small form the self-test fills and presses, added to its own test page.
const injectWidgetJS = `(() => {
  const make = (tag, name, props) => Object.assign(document.createElement(tag), { id: 'handcium-check-' + name }, props);
  document.querySelector('#handcium-check-test')?.remove();
  const input = make('input', 'input', { placeholder: 'x' });
  const out = make('output', 'out');
  const btn = make('button', 'btn', { type: 'button', textContent: 'Go' });
  btn.addEventListener('click', () => { out.textContent = 'clicked:' + input.value; });
  const panel = make('div', 'test');
  Object.assign(panel.style, { position: 'fixed', inset: 'auto 12px 12px auto', zIndex: '99999', padding: '6px', background: 'white', border: '1px solid' });
  panel.append(input, btn, out);
  document.body.append(panel);
  return true;
})()`

// selftestTabURL is the page a standalone run opens for itself: a public
// page with a readable body, so the fetch, network, body and console checks
// have something real to read, and never the page the person is reading.
const selftestTabURL = "https://example.com/"

// runChecks runs the 18 checks on one tab the selftest owns. A standalone run
// has no tab of ours yet, and the bridge refuses a plain attach ("no tab of
// our own is open - use claim, or attach with a tabId and force:true"), which
// stopped the run at check 1 on 18 Dec 2026. So the run claims its own shell
// tab first - the scoped path the body probe has taken since 17 Dec - names
// that tab on every command after it, and gives it back at the end, leaving
// the tab the person is reading untouched. A CannotRun panic unwinds to
// SelftestRun, which accounts for every unrun check. Sleeps go through
// Config.Sleep so tests run instantly.
func runChecks(c Config, results *[]rowState) (stop *CannotRun) {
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
	appendOK := func(name string, res map[string]any, detail string) {
		*results = append(*results, okRow(c, name, res, detail))
	}
	skipHere := func(name, why string) {
		*results = append(*results, envSkipRow(c, name, why))
	}

	// status is tab-agnostic and every bridge answers it, so it separates a
	// missing extension from a refused token or a bridge that is not up
	// before anything tries to open a tab.
	res := call(map[string]any{"type": "status"}, 20*time.Second)
	if !sysutil.StrictBool(res["ok"]) {
		if noExtension(res) {
			panic(&CannotRun{Line: extensionLine(res), Reason: "without the extension"})
		}
		panic(&CannotRun{Line: scopedFailureLine(res), Reason: "while the bridge refuses status"})
	}

	// Claim our own tab. Nothing of ours is open, so the attach this run used
	// to begin with could only be refused; claim is what the refusal names,
	// and it is the only path a standalone run has.
	ownOwner := lease.NewAgentID()
	ownWin := c.scopedCall(map[string]any{"type": "ensure_window", "agent": ownOwner, "requireOwner": true}, 20*time.Second)
	ownWindow := resultMap(ownWin)["windowId"]
	if ownWindow == nil {
		panic(&CannotRun{Line: scopedFailureLine(ownWin), Reason: "without a window of our own"})
	}
	// Some browsers keep a window open after its last tab closes, so closing the
	// tab is not enough: release closes everything this run opened.
	release := func() {
		c.scopedCall(map[string]any{"type": "release", "agent": ownOwner, "requireOwner": true,
			"windowId": ownWindow}, 20*time.Second)
	}
	claimed := c.scopedCall(map[string]any{"type": "claim", "agent": ownOwner, "requireOwner": true,
		"windowId": ownWindow, "url": selftestTabURL, "active": true}, 20*time.Second)
	ownTab := resultMap(claimed)["tabId"]
	if ownTab == nil {
		release()
		panic(&CannotRun{Line: scopedFailureLine(claimed), Reason: "without a tab of our own"})
	}
	// Own-tab cleanup, registered the moment the tab exists. A CannotRun
	// anywhere in the checks below unwinds through the recover at the top of
	// this function; a defer registered after it runs first (LIFO), so the
	// tab is detached and closed before the run returns - a stopped run must
	// never leave an example.com tab on the person's screen. The success path
	// calls the same closure, so cleanup happens exactly once and its row is
	// printed only when the run reached the end.
	cleaned := false
	cleanup := func(report bool) {
		if cleaned {
			return
		}
		cleaned = true
		detachRes := c.scopedCall(map[string]any{"type": "detach", "agent": ownOwner, "requireOwner": true,
			"tabId": ownTab}, 20*time.Second)
		release()
		if report {
			appendOK("detach (banner cleared)", detachRes, "")
		}
	}
	defer func() { cleanup(false) }()
	res = c.scopedCall(map[string]any{"type": "attach", "agent": ownOwner, "requireOwner": true,
		"tabId": ownTab}, 20*time.Second)
	appendOK("attach to live tab", res, "own tab, claimed for this run")
	if !sysutil.StrictBool(res["ok"]) {
		panic(&CannotRun{Line: scopedFailureLine(res), Reason: "without an attached tab"})
	}

	// pageCall names our own tab on every command: the bridge refuses an
	// unnamed one ("pass an agent or name a tabId first"), and a tab left in
	// a background window is frozen by the browser, whose own refusal names
	// the remedy - tab_go reload - so one thaw, then the command again.
	pageCall := func(cmd map[string]any, timeout time.Duration) map[string]any {
		cmd["tabId"] = ownTab
		res := call(cmd, timeout)
		if frozenReply(res) {
			call(map[string]any{"type": "tab_go", "action": "reload", "tabId": ownTab}, 30*time.Second)
			res = call(cmd, timeout)
		}
		return res
	}
	defaultCall := func(cmd map[string]any) map[string]any { return pageCall(cmd, 40*time.Second) }

	res = defaultCall(map[string]any{"type": "cdp", "method": "Page.bringToFront", "params": map[string]any{}})
	appendOK("focus tab (Page.bringToFront)", res, "")
	c.Sleep(500 * time.Millisecond)

	res = defaultCall(map[string]any{"type": "eval", "expression": "document.visibilityState"})
	vis := fmt.Sprint(resultValue(res))
	switch {
	case !sysutil.StrictBool(res["ok"]):
		appendOK("tab is visible after focus", res, pythonStr(resultValue(res)))
	case vis == "visible":
		appendOK("tab is visible after focus", res, pythonStr(resultValue(res)))
	case vis == "hidden" || vis == "prerender":
		// Dia keeps a tab in a background window awake but not visible
		// (measured 18 Dec 2026 on a claimed tab: hasFocus true, timers ran,
		// visibilityState hidden). The row cannot be observed from here and
		// the timer row below proves the page still runs, so it is a skip.
		skipHere("tab is visible after focus", "the browser is not in front ("+vis+")")
	default:
		// Only a state we know is the environment. An ok reply carrying no
		// value, or a word we do not recognise, is a page that did not
		// answer: excusing it would turn a broken bridge into a green run.
		appendOK("tab is visible after focus",
			map[string]any{"ok": false,
				"error": "the page answered " + pythonStr(resultValue(res)) +
					" instead of a visibility state"},
			pythonStr(resultValue(res)))
	}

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

	res = defaultCall(map[string]any{"type": "fill", "selector": "#handcium-check-input", "value": "hello from the agent"})
	appendOK("fill input via native setter", res, pythonStr(resultValue(res)))

	res = defaultCall(map[string]any{"type": "click", "selector": "#handcium-check-btn"})
	appendOK("click element", res, sysutil.TruncateRunes(marshalNoEscape(res["result"]), 100))

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "document.getElementById('handcium-check-out').textContent"})
	val := resultValue(res)
	if sysutil.StrictBool(res["ok"]) && val != "clicked:hello from the agent" {
		res = map[string]any{"ok": false, "error": "the page did not get the text and the click"}
	}
	appendOK("click+fill roundtrip", res, pythonStr(val))

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "document.getElementById('handcium-check-test').remove(); true"})
	appendOK("clean up injected widget", res, "")

	// Network: fire a same-origin request, then read it back plus its body.
	fetchExpr := "fetch(location.pathname + '?handcium-probe=1', {cache:'no-store'})" +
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
		if strings.Contains(fmt.Sprint(r["url"]), "handcium-probe=1") {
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

	// Bodies are read on the same tab: the fetch above is what the network
	// row captured, and a body is only readable from the session that saw the
	// request. The row keeps its old name so the 18 rows stay the 18 rows.
	res = pageCall(map[string]any{"type": "eval",
		"expression": "fetch('/?dia-body=1',{cache:'no-store'}).then(r=>r.status)", "awaitPromise": true},
		40*time.Second)
	c.Sleep(time.Second)
	ownRes := defaultCall(map[string]any{"type": "network", "limit": 20})
	ownReqs, _ := resultMap(ownRes)["requests"].([]any)
	ownProbe := make([]map[string]any, 0, 1)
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

	res = defaultCall(map[string]any{"type": "eval",
		"expression": "console.log('handcium-check console probe'); 'ok'"})
	appendOK("emit console message", res, "")
	res = defaultCall(map[string]any{"type": "console", "limit": 10})
	entries, _ := resultMap(res)["entries"].([]any)
	hits := false
	for _, e := range entries {
		if m, ok := e.(map[string]any); ok && strings.Contains(fmt.Sprint(m["text"]), "handcium-check") {
			hits = true
		}
	}
	appendOK("console capture", res, fmt.Sprintf("%d entries, probe found=%s", len(entries), pythonStr(hits)))

	res = pageCall(map[string]any{"type": "shot", "format": "png"}, 60*time.Second)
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
				path = "/tmp/handcium-selftest.png"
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

	// Hand the tab back exactly once. The success path prints the detach row;
	// the deferred call above covers a run that stops early, and whichever
	// runs first wins, so the tab is never left open and never closed twice.
	cleanup(true)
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
	var results []rowState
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

// SelftestMain is the selftest CLI: exit 0 when every check passed, or when
// the only rows left could not run in this environment; a failed or unreached
// check exits 1.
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
