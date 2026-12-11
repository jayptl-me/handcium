// Package tabdriver is our side of the Dia bridge: own a tab and talk to it.
//
// Port of dia-agent/tabdriver.py. The extension attaches to the tab each
// command names; attach and dispatch belong in the same browser worker.
// Nothing here knows about any chat site.
package tabdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CallWait and TabWait mirror CALL_WAIT_S and TAB_WAIT_S.
const (
	CallWait = 90 * time.Second
	TabWait  = 20 * time.Second
)

var loopbackHosts = map[string]bool{"127.0.0.1": true, "::1": true, "localhost": true}

// TokenPath is where the bridge token file lives (DIA_BRIDGE_TOKEN wins).
var TokenPath string

const handciumModule = "github.com/jayptl-me/handcium"

var (
	osExecutable = os.Executable
	osGetwd      = os.Getwd
)

func resolvedExecutable() (string, error) {
	exe, err := osExecutable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func isHandciumGoMod(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "module" {
			if len(fields) != 2 {
				return false
			}
			return strings.Trim(fields[1], "\"`") == handciumModule
		}
	}
	return false
}

func walkUpHandciumRoot(start string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		modPath := filepath.Join(dir, "go.mod")
		if info, err := os.Stat(modPath); err == nil && !info.IsDir() {
			if isHandciumGoMod(modPath) {
				return dir, true
			}
			return "", false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// defaultTokenPath mirrors bridge.DefaultTokenPath: env override
// (DIA_TOKEN_FILE, then HANDCIUM_TOKEN_FILE, then DIA_BRIDGE_TOKEN_PATH),
// then walk up from the executable's directory, then walk up from cwd when
// inside a verified Handcium checkout, else .bridge-token next to the executable.
func defaultTokenPath() string {
	for _, env := range []string{"DIA_TOKEN_FILE", "HANDCIUM_TOKEN_FILE", "DIA_BRIDGE_TOKEN_PATH"} {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	exe, exeErr := resolvedExecutable()
	if exeErr == nil {
		if found, ok := walkUpToken(filepath.Dir(exe)); ok {
			return found
		}
	}
	if cwd, err := osGetwd(); err == nil {
		if root, ok := walkUpHandciumRoot(cwd); ok {
			if found, ok := walkUpTokenWithin(cwd, root); ok {
				return found
			}
		}
	}
	if exeErr == nil {
		return filepath.Join(filepath.Dir(exe), ".bridge-token")
	}
	return ".bridge-token"
}

func walkUpToken(start string) (string, bool) {
	return walkUpTokenWithin(start, "")
}

func walkUpTokenWithin(start, stopAt string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if stopAt != "" {
		if abs, err := filepath.Abs(stopAt); err == nil {
			stopAt = abs
		}
	}
	for {
		cand := filepath.Join(dir, ".bridge-token")
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, true
		}
		if stopAt != "" && dir == stopAt {
			return "", false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func init() {
	if v := os.Getenv("DIA_BRIDGE_TOKEN"); v != "" {
		TokenPath = v
	} else {
		TokenPath = defaultTokenPath()
	}
}

// BridgeURL is DIA_BRIDGE, refused unless loopback http: this process sends
// the bridge token to it, so a non-loopback URL would leak the credential.
func BridgeURL() (string, error) {
	raw := os.Getenv("DIA_BRIDGE")
	if raw == "" {
		raw = "http://127.0.0.1:9777"
	}
	parts, err := url.Parse(raw)
	if err != nil || parts.Scheme != "http" || !loopbackHosts[strings.ToLower(parts.Hostname())] {
		return "", fmt.Errorf("DIA_BRIDGE must be a loopback http URL (127.0.0.1, ::1 or localhost): this process sends the bridge token to it, so %q is refused. Leave DIA_BRIDGE unset when the bridge is on this machine", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// BridgeUnavailable: the extension or bridge did not confirm delivery.
type BridgeUnavailable struct{ Msg string }

func (e *BridgeUnavailable) Error() string { return e.Msg }

// TabClosed: the extension explicitly confirmed the tab is gone.
type TabClosed struct{ Msg string }

func (e *TabClosed) Error() string { return e.Msg }

// Token reads the bridge token file.
func Token() (string, error) {
	b, err := os.ReadFile(TokenPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// No proxies, ever: a request to 127.0.0.1 carrying the token must not go to
// a proxy named by the environment.
var httpClient = &http.Client{Transport: &http.Transport{Proxy: nil}}

// sendFunc is the one POST to /request, with the token. Tests swap it.
var sendFunc = func(body []byte, timeout time.Duration) (map[string]any, error) {
	base, err := BridgeURL()
	if err != nil {
		return nil, err
	}
	token, err := Token()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout+3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/request", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-bridge-token", token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, &BridgeUnavailable{Msg: fmt.Sprintf("browser bridge connection failed: %v", err)}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// NeverStarted is the bridge's proof nobody took the command, so re-sending
// cannot repeat it: started false and withdrawn true with a timeout error.
func NeverStarted(response map[string]any) bool {
	if ok, _ := response["ok"].(bool); ok {
		return false
	}
	errText, _ := response["error"].(string)
	started, hasStarted := response["started"].(bool)
	withdrawn, _ := response["withdrawn"].(bool)
	return strings.Contains(errText, "timeout waiting for extension") &&
		hasStarted && !started && withdrawn
}

// Post wraps every command as {"cmd": {...}, "timeout": N} and re-sends once
// when the first answer proves the command never started.
func Post(cmd map[string]any, timeout time.Duration) (map[string]any, error) {
	body, err := json.Marshal(map[string]any{"cmd": cmd, "timeout": timeout.Seconds()})
	if err != nil {
		return nil, err
	}
	response, err := sendFunc(body, timeout)
	if err != nil {
		return nil, err
	}
	if NeverStarted(response) {
		response, err = sendFunc(body, timeout)
		if err != nil {
			return nil, err
		}
	}
	return response, nil
}

func resultOf(response map[string]any, kind string, tabID *int) (any, error) {
	if ok, _ := response["ok"].(bool); ok {
		return response["result"], nil
	}
	errText, _ := response["error"].(string)
	if errText == "" {
		errText = kind + " failed"
	}
	if strings.Contains(errText, "timeout waiting for extension") {
		return nil, &BridgeUnavailable{Msg: errText + AsleepNote()}
	}
	if tabID != nil && errText == fmt.Sprintf("no such tab: %d", *tabID) {
		return nil, &TabClosed{Msg: errText}
	}
	return nil, fmt.Errorf("%s", errText)
}

// Call is one bridge command, returning its result and raising on failure.
func Call(kind string, args map[string]any) (any, error) {
	cmd := map[string]any{"type": kind}
	for k, v := range args {
		cmd[k] = v
	}
	response, err := Post(cmd, CallWait)
	if err != nil {
		return nil, err
	}
	return resultOf(response, kind, nil)
}

// ---- health --------------------------------------------------------------

type healthMarker int

const (
	markerNoAnswer healthMarker = iota
	markerUnreadable
)

// NoAnswer and Unreadable are the two /health answers that are not a dict:
// nothing answered at all, versus something answered unreadably (a port
// squatter). They are different facts and get different sentences.
var (
	NoAnswer   any = markerNoAnswer
	Unreadable any = markerUnreadable
)

const squatterSuffix = "the bridge port answered, but not in a readable form; another process may be holding the port, so check nothing else is using it"

// healthFunc fetches /health. Tests swap it.
var healthFunc = fetchHealth

func fetchHealth() any {
	base, err := BridgeURL()
	if err != nil {
		return NoAnswer
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return NoAnswer
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return NoAnswer
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Unreadable
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		return Unreadable
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return Unreadable
	}
	if _, isMap := parsed.(map[string]any); !isMap {
		return Unreadable
	}
	return parsed
}

// Health is the bridge's own view of the worker, as a parsed dict or marker.
func Health() any { return healthFunc() }

// Count is an integer count the bridge reported, or (0,false) when unreadable.
// A numeric string, a float-shaped junk value, a bool or nil is not a count.
func Count(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(n), true
	case float64:
		// encoding/json without UseNumber lands here; an integral value is
		// the bridge's int seen through Go's decoder. Wire reads use
		// UseNumber, so fractional floats stay unreadable via json.Number.
		if v == float64(int64(v)) {
			return int(v), true
		}
		return 0, false
	}
	return 0, false
}

// HealthState says which fact an answer from /health proves: awake, asleep,
// unreadable or no answer. Pure: takes what a reader returned.
func HealthState(health any) string {
	if health == nil || health == NoAnswer {
		return "no answer"
	}
	m, isMap := health.(map[string]any)
	if health == Unreadable || !isMap {
		return "unreadable"
	}
	count, ok := Count(m["pollers"])
	if !ok {
		return "unreadable"
	}
	if count > 0 {
		return "awake"
	}
	return "asleep"
}

// NotAwakeNote is why a probe skipped, in this module's own words. Pure.
func NotAwakeNote(state string) string {
	switch state {
	case "unreadable":
		return squatterSuffix
	case "asleep":
		return "nothing is polling the bridge (Dia's background worker may be asleep)"
	default:
		return "the bridge is not answering"
	}
}

// AsleepNote names why a call waited (a sleeping worker), or "" when it does
// not fit. Only a readable pollers: 0 is a nap; unreadable gets the squatter
// sentence; silence gets nothing.
func AsleepNote() string {
	health := healthFunc()
	if health == NoAnswer || health == nil {
		return ""
	}
	m, isMap := health.(map[string]any)
	if health == Unreadable || !isMap {
		return " — " + squatterSuffix
	}
	count, ok := Count(m["pollers"])
	if !ok {
		return " — " + squatterSuffix
	}
	if count > 0 {
		return ""
	}
	waited := ""
	if ago, ok := Count(m["last_poll_seconds_ago"]); ok {
		waited = fmt.Sprintf(", last poll %ds ago", ago)
	} else if f, isFloat := m["last_poll_seconds_ago"].(float64); isFloat {
		waited = fmt.Sprintf(", last poll %.0fs ago", f)
	}
	return fmt.Sprintf(" — Dia's background worker is asleep (nothing is polling%s); bring Dia to the front and run it again", waited)
}

// ---- Tab -----------------------------------------------------------------

// Tab is a tab we opened. One per conversation.
type Tab struct {
	ID       int
	WindowID *int
}

func (t *Tab) act(kind string, timeout time.Duration, args map[string]any) (any, error) {
	cmd := map[string]any{"type": kind, "tabId": t.ID}
	for k, v := range args {
		cmd[k] = v
	}
	if timeout == 0 {
		timeout = TabWait
	}
	response, err := Post(cmd, timeout)
	if err != nil {
		return nil, err
	}
	return resultOf(response, kind, &t.ID)
}

// JS evaluates an expression and returns its value.
func (t *Tab) JS(expression string) (any, error) {
	result, err := t.act("eval", 0, map[string]any{"expression": expression})
	if err != nil {
		return nil, err
	}
	if m, isMap := result.(map[string]any); isMap {
		return m["value"], nil
	}
	return nil, nil
}

// Reload reloads this tab without the debugger and waits for the load. The
// client wait covers the extension's own limit for tab_go.
func (t *Tab) Reload(waitS int) (any, error) {
	return t.act("tab_go", TabWait+time.Duration(waitS)*time.Second+10*time.Second,
		map[string]any{"action": "reload", "wait": waitS})
}

// CDP dispatches a debugger command and returns its result.
func (t *Tab) CDP(method string, params map[string]any) (any, error) {
	if params == nil {
		params = map[string]any{}
	}
	result, err := t.act("cdp", 0, map[string]any{"method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if m, isMap := result.(map[string]any); isMap {
		return m["result"], nil
	}
	return nil, nil
}

// Network lists captured requests matching a filter.
func (t *Tab) Network(contains string, limit int) ([]map[string]any, error) {
	result, err := t.act("network", 0, map[string]any{"filter": contains, "limit": limit})
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	if m, isMap := result.(map[string]any); isMap {
		if reqs, isList := m["requests"].([]any); isList {
			for _, r := range reqs {
				if rm, isRM := r.(map[string]any); isRM {
					out = append(out, rm)
				}
			}
		}
	}
	return out, nil
}

// Release closes every tab this bridge instance opened, then gives its
// window back when it was told which one. Best effort.
func (t *Tab) Release() {
	cmd := map[string]any{"type": "release"}
	if t.WindowID != nil {
		cmd["windowId"] = *t.WindowID
	}
	_, _ = Post(cmd, CallWait)
}

// Close closes this tab, and only this one. Best effort; the Post error
// is returned so callers that close a probe tab can report a failed close.
func (t *Tab) Close() error {
	_, err := Post(map[string]any{"type": "close_tab", "tabId": t.ID}, CallWait)
	return err
}

// Claim opens a tab we own and attaches to it. Never his tab.
func Claim(url string, active bool) (*Tab, error) {
	result, err := func() (any, error) {
		response, err := Post(map[string]any{"type": "claim", "url": url, "active": active}, TabWait)
		if err != nil {
			return nil, err
		}
		return resultOf(response, "claim", nil)
	}()
	if err != nil {
		return nil, err
	}
	m, isMap := result.(map[string]any)
	if !isMap {
		return nil, fmt.Errorf("claim failed")
	}
	tabID, ok := Count(m["tabId"])
	if !ok {
		if f, isFloat := m["tabId"].(float64); isFloat {
			tabID, ok = int(f), true
		}
	}
	if !ok {
		return nil, fmt.Errorf("claim failed: no tabId in %v", m["tabId"])
	}
	tab := &Tab{ID: tabID}
	if win, ok := Count(m["windowId"]); ok {
		tab.WindowID = &win
	}
	return tab, nil
}
