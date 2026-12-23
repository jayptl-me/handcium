// Package mcpserver is the handcium MCP server.
//
// It controls the browser the user already has open, through a local bridge
// and a browser extension. Tool names, pageId routing and uid references mirror
// chrome-devtools-mcp. Tools the browser cannot support stay present and fail
// with an explicit message instead of silently missing.
//
// One Server per stdio session. Its opaque, non-persistent owner scopes
// every browser command and the disconnect release to that session alone.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
	"github.com/jayptl-me/handcium/internal/envcompat"
	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

const serverName = "handcium"
const serverVersion = "0.1.0"

// wakeSeconds is how long a command may wait for a sleeping browser profile
// before its own timeout starts (bridge.WakeWait).
const wakeSeconds = 65

const instructions = "Controls only pages claimed by this session in the browser. Start with claim or new_page, " +
	"then list_pages and take_snapshot. End with close_session and check failedToClose and failedToDetach. " +
	"Global diagnostics, debugger-free DOM commands and CDP methods outside the scoped allowlist are unavailable."

// Server holds all mutable server state. mu serializes tool execution: Python
// used a thread-local caller tab because FastMCP ran tools on many threads and
// two interleaved calls could be stamped with each other's tab (the two-lane
// misread, 4 Dec 2026). One mutex keeps that class of bug impossible; stdio
// clients call tools sequentially anyway.
type Server struct {
	mu sync.Mutex

	owner         string
	releaseOnExit bool

	bridgeURL   string
	callTimeout float64 // seconds, HANDCIUM_CALL_TIMEOUT (legacy DIA_)
	fileRoot    string  // directory confining MCP file writes/uploads, HANDCIUM_FILE_ROOT (legacy DIA_)

	attachedTab *int64
	current     *int64
	window      *int64

	pages     map[int64]int64 // pageId -> tabId
	tabToPage map[int64]int64 // tabId -> pageId
	nextPage  int64

	nextUID      int64                      // never recycle a uid after a fresh snapshot
	snapshots    map[int64]string           // pageId -> last verified worker snapshot
	snapshotRows map[int64][]snapRow        // pageId -> previous compact rows for changesOnly
	uids         map[string]int64           // "page_uid" -> backendNodeId
	netIDs       map[int64][]string         // pageId -> requestIds in full-list order
	consoleIDs   map[int64][]map[string]any // pageId -> entries
	activated    map[int64]bool             // tabIds activated once (unfocused) by this process
	spawnBridge  func()                     // overridable in tests; spawns `handcium bridge serve`
	spawnedAt    time.Time                  // last start attempt
	startPause   time.Duration              // least time between two start attempts
	startWait    time.Duration              // how long one call waits for a started bridge
	profile      string                     // browser profile this session works in, once known
}

func New() *Server {
	bridgeURL := bridgecommand.BridgeURL(envcompat.Names("BRIDGE_URL")...)
	callTimeout := 60.0
	if v := envcompat.Get("CALL_TIMEOUT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			callTimeout = f
		}
	}
	fileRoot := strings.TrimSpace(envcompat.Get("FILE_ROOT"))
	if fileRoot == "" {
		fileRoot = defaultFileRoot()
	}
	s := &Server{
		owner:       lease.NewAgentID(),
		bridgeURL:   bridgeURL,
		callTimeout: callTimeout,
		fileRoot:    fileRoot,
		nextPage:    1,
		pages:       map[int64]int64{},
		tabToPage:   map[int64]int64{},
		snapshots:   map[int64]string{},
		uids:        map[string]int64{},
		netIDs:      map[int64][]string{},
		consoleIDs:  map[int64][]map[string]any{},
		activated:   map[int64]bool{},
		startPause:  2 * time.Second,
		startWait:   8 * time.Second,
	}
	s.spawnBridge = s.defaultSpawnBridge
	return s
}

func (s *Server) defaultSpawnBridge() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "bridge", "serve")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.Stdin = nil
	sysutil.DetachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}

// ---------------------------------------------------------------------------
// bridge transport
// ---------------------------------------------------------------------------

// No redirects, including health probes: a redirect must never move the
// local token or re-submit a command outside the versioned endpoint.
func localClient(timeout time.Duration) *http.Client {
	client := bridgecommand.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Timeout = timeout
	return client
}

func (s *Server) bridgeAlive() bool {
	if _, err := lease.ScopedURL(s.bridgeURL); err != nil {
		return false
	}
	return s.probe().Status == bridgecommand.HealthOK
}

func (s *Server) probe() bridgecommand.HealthProbe {
	return bridgecommand.ProbeHealth(context.Background(), localClient(3*time.Second), strings.TrimRight(s.bridgeURL, "/")+"/health", bridgeToken())
}

// ensureBridge starts the bridge when none answers. It stops itself when idle,
// so any call may have to start it again. Several chats may do so at once: only
// one bridge can hold the port and the others exit.
func (s *Server) ensureBridge() {
	for end := time.Now().Add(s.startWait); ; time.Sleep(100 * time.Millisecond) {
		res := s.probe()
		if res.Status == bridgecommand.HealthOK || res.StatusCode == http.StatusUnauthorized ||
			res.StatusCode == http.StatusForbidden || time.Now().After(end) {
			return // a bridge that refuses our token is still a bridge
		}
		if time.Since(s.spawnedAt) >= s.startPause {
			s.spawnedAt = time.Now()
			s.spawnBridge()
		}
	}
}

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
	if filepath.Base(path) != "go.mod" {
		return false
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer root.Close()
	data, err := root.ReadFile("go.mod")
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

// bridgeToken reads the token per call so a rotation takes effect without a
// restart; the value is never logged.
func bridgeToken() string {
	if v := strings.TrimSpace(envcompat.Get("BRIDGE_TOKEN")); v != "" {
		return v
	}
	candidates := []string{}
	if v := strings.TrimSpace(envcompat.Get("BRIDGE_TOKEN_PATH")); v != "" {
		candidates = append(candidates, v)
	}
	if v := strings.TrimSpace(envcompat.Get("BRIDGE_TOKEN_FILE")); v != "" {
		candidates = append(candidates, v)
	}
	if exe, err := resolvedExecutable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, ".bridge-token"),
			filepath.Join(dir, "..", ".bridge-token"),
			filepath.Join(dir, "..", "..", ".bridge-token"),
		)
	}
	if cwd, err := osGetwd(); err == nil {
		if root, ok := walkUpHandciumRoot(cwd); ok {
			dir := cwd
			if abs, err := filepath.Abs(dir); err == nil {
				dir = abs
			}
			for {
				candidates = append(candidates, filepath.Join(dir, ".bridge-token"))
				if dir == root {
					break
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
				dir = parent
			}
		}
	}
	for _, p := range candidates {
		if tok, ok := readTokenFile(p); ok {
			return tok
		}
	}
	return ""
}

func readTokenFile(p string) (string, bool) {
	root, err := os.OpenRoot(filepath.Dir(p))
	if err != nil {
		return "", false
	}
	defer func() { _ = root.Close() }()
	b, err := root.ReadFile(filepath.Base(p))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

// closeOnExit is per client, not the process-global lease exit hook. Do
// not replay an explicit release, even if its outcome was unconfirmed.
func (s *Server) closeOnExit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.releaseOnExit {
		s.releaseOnExit = false
		lease.SendExit(s.bridgeURL, bridgeToken(), s.owner)
	}
}

func (s *Server) bridge(cmd map[string]any, timeout float64) (map[string]any, error) {
	endpoint, err := lease.ScopedURL(s.bridgeURL)
	if err != nil {
		return nil, err
	}
	scoped, err := s.scopedCommand(cmd)
	if err != nil {
		return nil, err
	}
	if envcompat.Get("WAKE") == "1" {
		if age := s.pollerAge(); age == nil || *age > 10 {
			wakeBrowser()
		}
	}
	token := bridgeToken()
	if token == "" {
		return nil, errors.New(bridgecommand.TokenRefusal(""))
	}
	body, err := json.Marshal(map[string]any{"cmd": scoped, "timeout": timeout, "wake": wakeSeconds})
	if err != nil {
		return nil, err
	}
	switch cmd["type"] {
	case "release":
		s.releaseOnExit = false
	default:
		// Any owner-stamped command means this session touched the browser,
		// so spec 2.7 owes it exactly one release on exit. 27ebb16 narrowed
		// this to claim/ensure_window, silently dropping read-only sessions.
		s.releaseOnExit = true
	}
	var resp *http.Response
	for try := 0; ; try++ {
		s.ensureBridge()
		req, err := bridgecommand.NewRequestWithToken(http.MethodPost, endpoint, bytes.NewReader(body), token)
		if err != nil {
			return nil, err
		}
		resp, err = localClient(time.Duration(timeout+10+wakeSeconds) * time.Second).Do(req)
		// The bridge may stop between the check and the command. Only a
		// command it provably never took is sent again, and only once.
		var dial *net.OpError
		down := err != nil && errors.As(err, &dial) && dial.Op == "dial"
		if err != nil && !down {
			return nil, errors.New("ERR_SCOPED_UNCONFIRMED: bridge did not confirm the command; do not replay")
		}
		if !down && resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		if !down {
			_ = resp.Body.Close()
		}
		if try > 0 {
			return nil, errors.New("ERR_BRIDGE_DOWN: the browser bridge is not running and could not be started; " +
				"nothing was sent, so try again in a few seconds")
		}
	}
	defer resp.Body.Close()
	const maxReceipt = 16 << 20
	// Read the body before judging the status: a 403 refusal (bad token, host
	// or origin) and a 409 reload refusal carry the reason in the body and are
	// written without a scopedProtocol, so a status check that ran first would
	// replace their own sentence with a generic one.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxReceipt+1))
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New(bridgecommand.TokenRefusal(refusalSaid(raw)))
	}
	if resp.StatusCode == http.StatusForbidden {
		// The bridge writes its token refusal through TokenRefusal, so the
		// repair line is normally already there. A host or origin refusal is
		// not a token problem, and pasting the token repair onto it would send
		// the person to the wrong fix.
		said := refusalSaid(raw)
		if said == "" {
			return nil, errors.New(bridgecommand.TokenRefusal(""))
		}
		if strings.Contains(strings.ToLower(said), "token") {
			return nil, errors.New(bridgecommand.TokenRefusal(said))
		}
		return nil, errors.New(said)
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, errors.New("ERR_SCOPED_CAPABILITY: this bridge does not support scoped browser commands")
	}
	if readErr != nil || len(raw) > maxReceipt {
		return nil, errors.New("ERR_SCOPED_UNCONFIRMED: unreadable bridge receipt; do not replay")
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("ERR_SCOPED_UNCONFIRMED: missing versioned bridge receipt; do not replay")
	}
	if out["scopedProtocol"] != lease.ScopedProtocol {
		// A refusal that carries its own sentence (a 409 reload, or any other
		// reply the bridge refused before dispatch) is the answer the person
		// needs; the receipt guard still refuses a replay.
		if said := bridgecommand.UnconfirmedRefusal(out); said != "" {
			return nil, errors.New("ERR_SCOPED_UNCONFIRMED: " + said)
		}
		return nil, errors.New("ERR_SCOPED_UNCONFIRMED: missing versioned bridge receipt; do not replay")
	}
	ok, typed := out["ok"].(bool)
	if !typed || resp.StatusCode != http.StatusOK || !ok {
		message := strAny(out["error"])
		if message == "" {
			message = "scoped browser command was not confirmed; do not replay"
		}
		if code, _ := out["code"].(string); code != "" {
			message = code + ": " + message
		}
		return nil, errors.New(message)
	}
	// The authenticated bridge correlates the worker ACK and result. Require
	// its actual dispatch receipt, not merely a versioned success flag.
	var receipt struct {
		Lease int64
	}
	id, _ := out["id"].(string)
	if _, err := hex.DecodeString(id); len(id) != 12 || err != nil ||
		json.Unmarshal(raw, &receipt) != nil || receipt.Lease <= 0 {
		return nil, errors.New("ERR_SCOPED_UNCONFIRMED: missing dispatch receipt; do not replay")
	}
	if _, has := out["result"]; !has || out["error"] != nil || out["code"] != nil {
		return nil, errors.New("ERR_SCOPED_UNCONFIRMED: conflicting or missing result; do not replay")
	}
	if ran, _ := out["profile"].(string); ran != "" {
		s.profile = ran
	}
	return out, nil
}

func (s *Server) health() map[string]any {
	if _, err := lease.ScopedURL(s.bridgeURL); err != nil {
		return nil
	}
	res := s.probe()
	if res.Status != bridgecommand.HealthOK {
		return nil
	}
	return res.Data
}

func (s *Server) pollerAge() *float64 {
	health := s.health()
	if health == nil {
		return nil
	}
	if age, ok := sysutil.AsFloat(health["last_poll_seconds_ago"]); ok {
		return &age
	}
	return nil
}

// browserWake is how to bring one browser forward so its parked extension
// worker wakes. A browser with no row here must already be open; no OS command
// is guessed for it.
type browserWake struct {
	appPath string // checked before waking; a missing app means no wake
	appName string // name passed to `open -a`
}

// browserWakeTable is keyed by the browser id selected with HANDCIUM_BROWSER
// (legacy DIA_BROWSER).
var browserWakeTable = map[string]browserWake{
	"chrome":   {appPath: "/Applications/Google Chrome.app", appName: "Google Chrome"},
	"chromium": {appPath: "/Applications/Chromium.app", appName: "Chromium"},
	"edge":     {appPath: "/Applications/Microsoft Edge.app", appName: "Microsoft Edge"},
	"brave":    {appPath: "/Applications/Brave Browser.app", appName: "Brave Browser"},
	"arc":      {appPath: "/Applications/Arc.app", appName: "Arc"},
	"vivaldi":  {appPath: "/Applications/Vivaldi.app", appName: "Vivaldi"},
	"opera":    {appPath: "/Applications/Opera.app", appName: "Opera"},
	"ardia":    {appPath: "/Applications/Ardia.app", appName: "Ardia"},
	"dia":      {appPath: "/Applications/Dia.app", appName: "Dia"},
}

// defaultBrowserID is the neutral default. A browser with no row is treated
// as already open rather than assumed to be Dia.
const defaultBrowserID = "chrome"

// configuredBrowserID is the selected browser id, or the neutral default.
func configuredBrowserID() string {
	id := strings.ToLower(strings.TrimSpace(envcompat.Get("BROWSER")))
	if id == "" {
		return defaultBrowserID
	}
	return id
}

// wakeTarget resolves a browser id to its wake instructions. An unknown id
// (a browser with no OS wake path, or no extension present) resolves to no
// target, so nothing is launched.
func wakeTarget(id string) (browserWake, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		id = defaultBrowserID
	}
	w, ok := browserWakeTable[id]
	return w, ok
}

// wakeOpen is the one OS call; tests swap it so wake selection is testable
// without taking the owner's screen.
var wakeOpen = func(appName string) error {
	cmd := exec.Command("open", "-a", appName)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

// wakeBrowser brings the selected browser forward so the browser revives the
// parked service worker. Off unless HANDCIUM_WAKE=1 (legacy DIA_WAKE), because
// it takes the owner's screen.
func wakeBrowser() bool {
	if envcompat.Get("WAKE") != "1" {
		return false
	}
	target, ok := wakeTarget(configuredBrowserID())
	if !ok {
		return false // no wake path for this browser: it must already be open
	}
	if _, err := os.Stat(target.appPath); err != nil {
		return false // not the expected macOS layout
	}
	return wakeOpen(target.appName) == nil
}

// scopedCommand is the sole wire shape for MCP. Do not infer isolation
// from a separate status probe: a different worker can take the next call.
func (s *Server) scopedCommand(cmd map[string]any) (map[string]any, error) {
	if !lease.ValidOwner(s.owner) {
		return nil, errors.New("scoped browser commands require a live owner")
	}
	for _, field := range []string{"agent", "requireOwner", "force", "includeRecovered", "id", "lease"} {
		if _, supplied := cmd[field]; supplied {
			return nil, fmt.Errorf("reserved browser command field: %s", field)
		}
	}
	op := lease.Stamp(cmd, s.owner)
	switch op["type"] {
	case "status", "list_tabs", "ensure_window", "claim", "release":
		// Every window command is owner-verified: ensure leases a window to
		// this server's owner only, and claim/release act only inside it.
		op["requireOwner"] = true
		if _, has := op["tabId"]; has {
			return nil, errUnscopedTool
		}
		if _, supplied := op["windowId"]; supplied || op["type"] == "claim" {
			if !validBrowserID(op["windowId"]) {
				return nil, errors.New("a verified window is required")
			}
		}
	case "attach", "activate_tab", "close_tab", "detach", "eval", "navigate", "snapshot", "cdp",
		"screenshot", "uid_click", "uid_hover", "uid_fill", "uid_drag", "uid_eval", "upload_file",
		"network", "body", "console", "dialog":
		if op["type"] == "cdp" {
			switch op["method"] {
			case "Input.insertText", "Input.dispatchKeyEvent", "Input.dispatchMouseEvent", "Page.reload",
				"Emulation.clearDeviceMetricsOverride", "Emulation.setCPUThrottlingRate", "Emulation.setDeviceMetricsOverride", "Emulation.setEmulatedMedia",
				"Emulation.setGeolocationOverride", "Emulation.setUserAgentOverride",
				"Network.emulateNetworkConditions", "Network.setExtraHTTPHeaders",
				"DOM.getDocument", "DOM.pushNodesByBackendIdsToFrontend", "CSS.enable", "CSS.getMatchedStylesForNode":
			default:
				return nil, errUnscopedTool
			}
		}
		if _, named := op["tabId"]; !named && s.attachedTab != nil {
			switch op["type"] {
			case "eval", "navigate", "snapshot", "cdp", "network", "body", "console", "dialog":
				op["tabId"] = *s.attachedTab
			}
		}
		if !validBrowserID(op["tabId"]) {
			return nil, errors.New("scoped browser command requires a specific owned tab")
		}
		switch op["type"] {
		case "screenshot", "uid_click", "uid_hover", "uid_fill", "uid_drag", "uid_eval", "upload_file":
			if s.attachedTab == nil || *s.attachedTab != intVal(op["tabId"]) ||
				s.current == nil || s.pages[*s.current] != *s.attachedTab {
				return nil, errors.New("no verified target for the requested page")
			}
			if op["type"] == "uid_fill" {
				fields, _ := op["fields"].([]scopedFillField)
				want := s.snapshots[*s.current]
				if len(fields) == 0 || len(fields) > 32 || want == "" || op["snapshotId"] != want {
					return nil, errors.New("fill requires verified fields from one fresh snapshot")
				}
			} else if op["type"] == "uid_eval" {
				if want := s.snapshots[*s.current]; want == "" || op["snapshotId"] != want {
					return nil, errors.New("this element requires a fresh snapshot of the same page")
				}
			} else if _, has := op["backendNodeId"]; has || op["type"] != "screenshot" {
				want := s.snapshots[*s.current]
				if !validBrowserID(op["backendNodeId"]) || want == "" || op["snapshotId"] != want {
					return nil, errors.New("this element requires a fresh snapshot of the same page")
				}
			}
		}
		op["requireOwner"] = true
	default:
		return nil, errUnscopedTool
	}
	// Optional targeted routing: HANDCIUM_TARGET_WORKER / _PROFILE attach the
	// bridge routing hints to every outgoing scoped command when set. Any
	// targetWorker/targetProfile already supplied on cmd is preserved.
	if tw := strings.TrimSpace(envcompat.Get("TARGET_WORKER")); tw != "" {
		op[lease.TargetWorkerField] = tw
	}
	if tp := strings.TrimSpace(envcompat.Get("TARGET_PROFILE")); tp != "" {
		op[lease.TargetProfileField] = tp
	} else if _, named := op[lease.TargetProfileField]; !named && op[lease.TargetWorkerField] == nil && s.profile != "" {
		// Its tabs live there. A restarted bridge no longer knows that.
		op[lease.TargetProfileField] = s.profile
	}
	return lease.ScopedCommand(op), nil
}

func validBrowserID(v any) bool {
	n, ok := sysutil.AsFloat(v)
	return ok && n > 0 && n <= math.MaxInt32 && n == math.Trunc(n)
}

func (s *Server) call(cmd map[string]any, timeout float64) (any, error) {
	if timeout <= 0 {
		timeout = s.callTimeout
	}
	res, err := s.bridge(cmd, timeout)
	if err != nil {
		return nil, err
	}
	// A successful transport alone is not evidence of acting on the right tab.
	fields, _ := res["result"].(map[string]any)
	switch cmd["type"] {
	case "status":
		if fields["scopedProtocol"] != lease.ScopedProtocol || fields["scopedBrowserCommands"] != true {
			return nil, errors.New("unconfirmed scoped browser status")
		}
		return map[string]any{
			"build": fields["build"], "scopedProtocol": lease.ScopedProtocol, "scopedBrowserCommands": true,
		}, nil
	case "attach", "activate_tab":
		if fields["tabId"] != float64(intVal(cmd["tabId"])) ||
			(cmd["type"] == "attach" && fields["ownerVerified"] != true) {
			return nil, errors.New("unconfirmed target tab")
		}
	case "snapshot", "screenshot", "uid_click", "uid_hover", "uid_fill", "uid_drag", "uid_eval", "upload_file",
		"network", "body", "console", "dialog":
		if fields["tabId"] != float64(intVal(cmd["tabId"])) || fields["ownerVerified"] != true {
			return nil, errors.New("unconfirmed target for scoped action; do not replay")
		}
		if cmd["type"] == "snapshot" && fields["snapshotId"] != res["id"] {
			return nil, errors.New("unconfirmed snapshot identity")
		}
		if snapshot, has := cmd["snapshotId"]; has && fields["snapshotId"] != snapshot {
			return nil, errors.New("unconfirmed snapshot; do not replay")
		}
		if id, has := cmd["backendNodeId"]; has && fields["backendNodeId"] != float64(intVal(id)) {
			return nil, errors.New("unconfirmed element; do not replay")
		}
	case "close_tab":
		if fields["closed"] != float64(intVal(cmd["tabId"])) {
			return nil, errors.New("unconfirmed tab close")
		}
	}
	return res["result"], nil
}

func (s *Server) cdp(method string, params map[string]any, timeout float64) (map[string]any, error) {
	if err := cdpMethodRefusal(method); err != nil {
		return nil, err
	}
	if params == nil {
		params = map[string]any{}
	}
	res, err := s.call(map[string]any{"type": "cdp", "method": method, "params": params}, timeout)
	if err != nil {
		return nil, err
	}
	if m, ok := res.(map[string]any); ok {
		if e := m["error"]; e != nil {
			msg := strAny(e)
			if em, ok := e.(map[string]any); ok {
				msg = strAny(em["message"])
			}
			return nil, fmt.Errorf("%s failed: %s", method, msg)
		}
		if inner, has := m["result"]; has {
			if im, ok := inner.(map[string]any); ok {
				return im, nil
			}
			return map[string]any{}, nil
		}
		return m, nil
	}
	return map[string]any{}, nil
}

func (s *Server) ensureDOM() error {
	_, err := s.cdp("DOM.getDocument", map[string]any{"depth": 1}, 0)
	return err
}

// ---------------------------------------------------------------------------
// pages and elements
// ---------------------------------------------------------------------------

func (s *Server) listTabs() ([]map[string]any, error) {
	res, err := s.call(map[string]any{"type": "list_tabs"}, 20)
	if err != nil {
		return nil, err
	}
	tabs, ok := res.([]any)
	if !ok {
		return nil, errors.New("unconfirmed scoped tab list")
	}
	out := make([]map[string]any, 0, len(tabs))
	for _, t := range tabs {
		m, ok := t.(map[string]any)
		if !ok || m["ownerVerified"] != true || m["ours"] != true || !validBrowserID(m["tabId"]) {
			return nil, errors.New("unverified tab in scoped tab list")
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *Server) refreshPages() (map[int64]int64, error) {
	tabs, err := s.listTabs()
	if err != nil {
		return nil, err
	}
	live := map[int64]bool{}
	for _, t := range tabs {
		live[intVal(t["tabId"])] = true
	}
	for tabID, pid := range s.tabToPage {
		if !live[tabID] {
			delete(s.tabToPage, tabID)
			delete(s.pages, pid)
			s.forgetPage(pid)
		}
	}
	for _, t := range tabs {
		tabID := intVal(t["tabId"])
		if _, has := s.tabToPage[tabID]; !has {
			s.tabToPage[tabID] = s.nextPage
			s.pages[s.nextPage] = tabID
			s.nextPage++
		}
	}
	return s.pages, nil
}

// usePage attaches to the page (default current, else most recent) and focuses it.
// A named pageId that no longer exists is an error, never a fallback to another
// tab: that fallback once served a read for page 9999 from a different tab.
func (s *Server) usePage(pageID *int64) (int64, error) {
	pages, err := s.refreshPages()
	if err != nil {
		return 0, err
	}
	if pageID != nil {
		if _, has := pages[*pageID]; !has {
			return 0, fmt.Errorf("unknown pageId %d: that page is closed or was never opened. "+
				"Call list_pages for the current ids", *pageID)
		}
	}
	var pid int64
	if pageID != nil {
		pid = *pageID
	} else if s.current != nil {
		if _, has := pages[*s.current]; !has {
			return 0, errors.New("the selected page is no longer available; choose a page explicitly")
		}
		pid = *s.current
	} else if s.attachedTab != nil {
		pid = s.tabToPage[*s.attachedTab]
		if pid == 0 {
			return 0, errors.New("the attached tab is no longer available; choose a page explicitly")
		}
	}
	if pid == 0 {
		if len(pages) == 0 {
			return 0, errors.New("no web tabs open in the browser")
		}
		for id := range pages {
			if id > pid {
				pid = id
			}
		}
	}
	tabID := pages[pid]
	if s.attachedTab == nil || *s.attachedTab != tabID {
		if _, err := s.call(map[string]any{"type": "attach", "tabId": tabID}, 30); err != nil {
			return 0, err
		}
	}
	s.attachedTab = &tabID
	// Background rule: a tab only needs to be shown once to keep running
	// unfocused (measured in the extension's parallel-tab probe), so activate
	// it exactly once, without raising its window, and never again. The old
	// Page.bringToFront on every call stole the user's screen and selection.
	if !s.activated[tabID] {
		if _, err := s.call(map[string]any{"type": "activate_tab", "tabId": tabID, "focus": false}, 15); err != nil {
			return 0, err
		}
		s.activated[tabID] = true
	}
	s.current = &pid
	return pid, nil
}

func (s *Server) pagesText() (string, error) {
	pages, err := s.refreshPages()
	if err != nil {
		return "", err
	}
	tabs, err := s.listTabs()
	if err != nil {
		return "", err
	}
	byTab := map[int64]map[string]any{}
	for _, t := range tabs {
		byTab[intVal(t["tabId"])] = t
	}
	ids := sortedKeys(pages)
	lines := []string{}
	for _, pid := range ids {
		tid := pages[pid]
		t, has := byTab[tid]
		if !has {
			continue
		}
		title := strAny(t["title"])
		if title == "" {
			title = "(no title)"
		}
		line := fmt.Sprintf("%d: %s (%s)", pid, title, strAny(t["url"]))
		if s.current != nil && *s.current == pid {
			line += " [selected]"
		}
		lines = append(lines, line)
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = "(none; open one with new_page)"
	}
	return "## Pages\n" + body, nil
}

// forgetPage also drops the rows kept for changesOnly: the page is gone or is
// loading something else. forgetSnapshot keeps them, so a click can be followed
// by a short list of what it changed.
func (s *Server) forgetPage(pageID int64) {
	delete(s.snapshotRows, pageID)
	s.forgetSnapshot(pageID)
}

func (s *Server) forgetSnapshot(pageID int64) {
	delete(s.snapshots, pageID)
	prefix := fmt.Sprintf("%d_", pageID)
	for uid := range s.uids {
		if strings.HasPrefix(uid, prefix) {
			delete(s.uids, uid)
		}
	}
}

// Resolve the UID's own page before any attach, activation or click. Never
// substitute a different current tab for a stale or mismatched UID.
func (s *Server) lookupUIDPage(requested *int64, uid string) (int64, int64, error) {
	prefix, _, ok := strings.Cut(uid, "_")
	page, err := strconv.ParseInt(prefix, 10, 64)
	backend, has := s.uids[uid]
	if !ok || err != nil || !has || s.snapshots[page] == "" ||
		(requested != nil && *requested != page) {
		return 0, 0, errors.New("unknown or expired uid; take a fresh snapshot of the requested page")
	}
	return page, backend, nil
}

func (s *Server) useUIDPage(requested *int64, uid string) (int64, int64, error) {
	page, backend, err := s.lookupUIDPage(requested, uid)
	if err != nil {
		return 0, 0, err
	}
	if _, err := s.usePage(&page); err != nil {
		return 0, 0, err
	}
	return page, backend, nil
}

var keyCodes = map[string]struct {
	code int
	text string
}{
	"Enter": {13, "\r"}, "Tab": {9, "\t"}, "Escape": {27, ""}, "Backspace": {8, ""},
	"Delete": {46, ""}, "ArrowUp": {38, ""}, "ArrowDown": {40, ""},
	"ArrowLeft": {37, ""}, "ArrowRight": {39, ""}, "Home": {36, ""}, "End": {35, ""},
	"PageUp": {33, ""}, "PageDown": {34, ""}, " ": {32, " "},
}

var modifiers = map[string]int{"Alt": 1, "Control": 2, "Meta": 4, "Shift": 8}

func (s *Server) pressKey(key string) error {
	mods := 0
	var base string
	if key == "+" {
		base = "+"
	} else if strings.HasSuffix(key, "++") {
		base = "+"
		if prefix := key[:len(key)-2]; prefix != "" {
			for _, p := range strings.Split(prefix, "+") {
				mods |= modifiers[p]
			}
		}
	} else {
		parts := strings.Split(key, "+")
		for _, p := range parts[:len(parts)-1] {
			mods |= modifiers[p]
		}
		base = parts[len(parts)-1]
	}
	kc, has := keyCodes[base]
	code, text := 0, ""
	if has {
		code, text = kc.code, kc.text
	} else if len([]rune(base)) == 1 {
		r := []rune(base)[0]
		code, text = int(r), base
		if r >= 'a' && r <= 'z' {
			code = int(r - 'a' + 'A')
		}
	}
	common := map[string]any{
		"key": base, "code": base,
		"windowsVirtualKeyCode": code, "nativeVirtualKeyCode": code,
		"modifiers": mods,
	}
	if text != "" && mods&^modifiers["Shift"] == 0 {
		common["text"] = text
	}
	down := cloneMap(common)
	down["type"] = "keyDown"
	if _, err := s.cdp("Input.dispatchKeyEvent", down, 0); err != nil {
		return err
	}
	up := cloneMap(common)
	up["type"] = "keyUp"
	_, err := s.cdp("Input.dispatchKeyEvent", up, 0)
	return err
}

type snapshotOptions struct {
	Verbose     bool
	Query       string
	MaxChars    int
	ChangesOnly bool
}

type snapRow struct {
	backend    int64
	role       string
	short      string
	name       string
	trimmed    string
	actionable bool
	heading    bool
	text       bool
	layout     bool
	uid        string
	mark       byte // 0, '+' added, '-' removed
}

// snapshotActionableRoles are the roles an agent can act on through the uid
// tools, matching the extension's interactive target set.
var snapshotActionableRoles = map[string]bool{
	"button": true, "link": true, "checkbox": true, "radio": true,
	"textbox": true, "combobox": true, "option": true, "menuitem": true,
	"menuitemcheckbox": true, "menuitemradio": true, "tab": true,
	"switch": true, "searchbox": true, "spinbutton": true, "slider": true,
}

var snapshotLayoutRoles = map[string]bool{
	"layouttable": true, "layouttablerow": true, "layouttablecell": true,
	"layouttablerowheader": true, "layouttablecolumnheader": true,
	"layouttablecolumn": true, "generic": true, "genericcontainer": true,
	"none": true, "presentation": true, "group": true,
}

var snapshotShortRoles = map[string]string{
	"rootwebarea":             "root",
	"webarea":                 "root",
	"document":                "doc",
	"statictext":              "text",
	"inlinetextbox":           "text",
	"layouttable":             "table",
	"layouttablerow":          "row",
	"layouttablecell":         "cell",
	"layouttablerowheader":    "rowheader",
	"layouttablecolumnheader": "colheader",
	"layouttablecolumn":       "col",
	"genericcontainer":        "generic",
	"image":                   "img",
	"navigation":              "nav",
	"complementary":           "aside",
	"contentinfo":             "footer",
	"banner":                  "header",
	"paragraph":               "para",
	"labeltext":               "label",
	"listitem":                "item",
	"listmarker":              "marker",
	"application":             "app",
}

func snapshotShortRole(role string) string {
	lower := strings.ToLower(role)
	if short, ok := snapshotShortRoles[lower]; ok {
		return short
	}
	return lower
}

func (s *Server) snapshotText(pageID int64) (string, error) {
	return s.snapshotTextWithOptions(pageID, snapshotOptions{})
}

func (s *Server) snapshotTextWithOptions(pageID int64, opts snapshotOptions) (string, error) {
	prevRows, hadPrev := s.snapshotRows[pageID]
	s.forgetSnapshot(pageID)
	tab := s.pages[pageID]
	if tab <= 0 || s.attachedTab == nil || *s.attachedTab != tab || s.current == nil || *s.current != pageID {
		return "", errors.New("snapshot requires the selected page")
	}
	res, err := s.call(map[string]any{"type": "snapshot", "tabId": tab}, 0)
	if err != nil {
		return "", err
	}
	m, _ := res.(map[string]any)
	elements, ok := m["elements"].([]any)
	if !ok {
		return "", errors.New("unconfirmed snapshot elements")
	}
	s.snapshots[pageID] = strAny(m["snapshotId"])
	rows := parseSnapshotRows(elements)

	// verbose keeps the exact old line format and every row/uid.
	if opts.Verbose {
		lines := []string{"## Latest page snapshot"}
		for _, row := range rows {
			s.nextUID++
			uid := fmt.Sprintf("%d_%d", pageID, s.nextUID)
			s.uids[uid] = row.backend
			lines = append(lines, fmt.Sprintf("uid=%s %s %q", uid, row.role, row.name))
		}
		// These uids are not the compact rows' uids, so changesOnly starts afresh.
		delete(s.snapshotRows, pageID)
		return strings.Join(lines, "\n"), nil
	}

	compact := compactSnapshotRows(rows)
	changed := opts.ChangesOnly && hadPrev
	// These two answers do not print every row again, so the uids the agent already
	// holds must keep working: same node, same role, same name.
	query := strings.TrimSpace(opts.Query)
	kept := map[string]string{}
	if hadPrev && (opts.ChangesOnly || query != "") {
		for _, row := range prevRows {
			if row.uid != "" {
				kept[fmt.Sprint(row.backend, " ", snapshotRowKey(row))] = row.uid
			}
		}
	}
	for i := range compact {
		if !compact[i].actionable {
			continue
		}
		uid := kept[fmt.Sprint(compact[i].backend, " ", snapshotRowKey(compact[i]))]
		if uid == "" {
			s.nextUID++
			uid = fmt.Sprintf("%d_%d", pageID, s.nextUID)
		}
		s.uids[uid] = compact[i].backend
		compact[i].uid = uid
	}
	s.storeSnapshotRows(pageID, compact)
	display := compact
	label := ""
	if changed {
		added, removed := diffSnapshotRows(prevRows, compact)
		// When most of the page is new, the full list is shorter and clearer.
		if len(added)+len(removed) < len(compact) || len(added)+len(removed) == 0 {
			display = append(added, removed...)
			label = "changes only, your other uids still work"
		} else {
			changed = false
		}
	}
	if query != "" {
		display = filterSnapshotQuery(display, query)
		if label != "" {
			label += ", "
		}
		label += fmt.Sprintf("query %q", query)
	}

	header := "## Latest page snapshot"
	if label != "" {
		header += " (" + label + ")"
	}
	rowLines := make([]string, len(display))
	for i, row := range display {
		rowLines[i] = renderSnapshotRow(row)
	}
	if len(rowLines) == 0 {
		note := ""
		if query != "" {
			note = "(no matching rows)"
		} else if changed {
			note = "(no changes)"
		}
		if note != "" {
			rowLines = []string{note}
		}
	}
	return joinSnapshotWithMaxChars(header, rowLines, opts.MaxChars), nil
}

func parseSnapshotRows(elements []any) []snapRow {
	rows := make([]snapRow, 0, len(elements))
	for _, elAny := range elements {
		el, _ := elAny.(map[string]any)
		backend, has := sysutil.AsFloat(el["backendNodeId"])
		if !has {
			// The extension's snapshot rows carry ref ("e<backendNodeId>")
			// and no backendNodeId field; the ref IS the backend id.
			ref := strAny(el["ref"])
			n, err := strconv.ParseInt(strings.TrimPrefix(ref, "e"), 10, 64)
			if err != nil {
				continue
			}
			backend = float64(n)
		}
		if !validBrowserID(backend) {
			continue
		}
		role := strAny(el["role"])
		if role == "" {
			role = "generic"
		}
		name := strAny(el["name"])
		if r := []rune(name); len(r) > 120 {
			name = string(r[:120])
		}
		lower := strings.ToLower(role)
		row := snapRow{
			backend:    int64(backend),
			role:       role,
			short:      snapshotShortRole(role),
			name:       name,
			trimmed:    strings.TrimSpace(name),
			actionable: snapshotActionableRoles[lower],
			heading:    lower == "heading" || strings.HasPrefix(lower, "heading"),
			text:       lower == "statictext" || lower == "inlinetextbox" || lower == "text",
			layout:     snapshotLayoutRoles[lower],
		}
		if row.actionable {
			row.layout = false
		}
		rows = append(rows, row)
	}
	return rows
}

func compactSnapshotRows(rows []snapRow) []snapRow {
	// 1. Drop blank names, except an actionable control whose empty name an
	// agent may still need to reach.
	nonBlank := make([]snapRow, 0, len(rows))
	for _, row := range rows {
		if row.trimmed == "" && !row.actionable {
			continue
		}
		nonBlank = append(nonBlank, row)
	}

	// 2. Drop a text row when the interactive or heading row just before it
	// (ignoring layout-only wrappers) has the same trimmed name.
	deduped := make([]snapRow, 0, len(nonBlank))
	for _, row := range nonBlank {
		if row.text && !row.actionable && row.trimmed != "" {
			drop := false
			for k := len(deduped) - 1; k >= 0; k-- {
				if deduped[k].layout && !deduped[k].actionable {
					continue
				}
				if (deduped[k].actionable || deduped[k].heading) && deduped[k].trimmed == row.trimmed {
					drop = true
				}
				break
			}
			if drop {
				continue
			}
		}
		deduped = append(deduped, row)
	}

	// 3. Drop layout-only rows whose text is fully repeated in the rows after
	// them, before the next sibling/outer layout boundary.
	keep := make([]bool, len(deduped))
	for i := range deduped {
		keep[i] = true
	}
	for i, row := range deduped {
		if !row.layout || row.actionable || row.trimmed == "" {
			continue
		}
		if layoutRepeatedAfter(deduped, i) {
			keep[i] = false
		}
	}
	withoutLayout := make([]snapRow, 0, len(deduped))
	for i, row := range deduped {
		if keep[i] {
			withoutLayout = append(withoutLayout, row)
		}
	}

	// 4. Join neighbouring plain text rows into one row.
	joined := make([]snapRow, 0, len(withoutLayout))
	for _, row := range withoutLayout {
		if row.text && !row.actionable && len(joined) > 0 {
			prev := &joined[len(joined)-1]
			if prev.text && !prev.actionable && !prev.heading && !prev.layout {
				if prev.name == "" {
					prev.name = row.trimmed
				} else if row.trimmed != "" {
					prev.name = strings.TrimSpace(prev.name) + " " + row.trimmed
				}
				prev.trimmed = strings.TrimSpace(prev.name)
				continue
			}
		}
		joined = append(joined, row)
	}
	return joined
}

func snapshotLayoutRank(role string) int {
	switch strings.ToLower(role) {
	case "layouttable":
		return 0
	case "layouttablerow":
		return 1
	case "layouttablecell", "layouttablerowheader", "layouttablecolumnheader", "layouttablecolumn":
		return 2
	default:
		return 3
	}
}

func layoutRepeatedAfter(rows []snapRow, i int) bool {
	target := strings.Fields(strings.TrimSpace(rows[i].trimmed))
	if len(target) == 0 {
		return false
	}
	rank := snapshotLayoutRank(rows[i].role)
	next := 0
	end := i + 200
	if end > len(rows) {
		end = len(rows)
	}
	for j := i + 1; j < end; j++ {
		row := rows[j]
		if row.layout && !row.actionable && snapshotLayoutRank(row.role) <= rank {
			break // next sibling or outer layout node
		}
		for _, tok := range strings.Fields(strings.TrimSpace(row.name)) {
			if tok == target[next] {
				next++
				if next == len(target) {
					return true
				}
			}
		}
	}
	return false
}

func renderSnapshotRow(row snapRow) string {
	prefix := ""
	if row.mark != 0 {
		prefix = string(row.mark) + " "
	}
	if row.uid != "" {
		return fmt.Sprintf("%s%s %s %q", prefix, row.uid, row.short, row.name)
	}
	return fmt.Sprintf("%s%s %q", prefix, row.short, row.name)
}

func snapshotRowKey(row snapRow) string {
	return row.role + "\x00" + row.name + "\x00" + strconv.FormatBool(row.actionable)
}

func diffSnapshotRows(oldRows, newRows []snapRow) (added, removed []snapRow) {
	oldUIDs := map[string]bool{}
	oldCount := map[string]int{}
	for _, row := range oldRows {
		oldCount[snapshotRowKey(row)]++
		oldUIDs[row.uid] = true
	}
	newCount := map[string]int{}
	for _, row := range newRows {
		newCount[snapshotRowKey(row)]++
	}
	seenNew := map[string]int{}
	for _, row := range newRows {
		key := snapshotRowKey(row)
		seenNew[key]++
		if seenNew[key] > oldCount[key] || (row.uid != "" && !oldUIDs[row.uid]) {
			row.mark = '+'
			added = append(added, row)
		}
	}
	seenOld := map[string]int{}
	for _, row := range oldRows {
		key := snapshotRowKey(row)
		seenOld[key]++
		if seenOld[key] > newCount[key] {
			row.mark, row.uid = '-', ""
			removed = append(removed, row)
		}
	}
	return added, removed
}

func filterSnapshotQuery(rows []snapRow, query string) []snapRow {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return rows
	}
	keep := make([]bool, len(rows))
	lastHeading := -1
	for i, row := range rows {
		if row.heading {
			lastHeading = i
		}
		if strings.Contains(strings.ToLower(row.name), q) {
			keep[i] = true
			if !row.heading && lastHeading >= 0 {
				keep[lastHeading] = true
			}
		}
	}
	out := make([]snapRow, 0, len(rows))
	for i, row := range rows {
		if keep[i] {
			out = append(out, row)
		}
	}
	return out
}

func joinSnapshotWithMaxChars(header string, rowLines []string, maxChars int) string {
	if maxChars <= 0 || len(rowLines) == 0 {
		return strings.Join(append([]string{header}, rowLines...), "\n")
	}
	all := strings.Join(append([]string{header}, rowLines...), "\n")
	if utf8.RuneCountInString(all) <= maxChars {
		return all
	}
	for k := len(rowLines) - 1; k >= 0; k-- {
		omitted := len(rowLines) - k
		footer := fmt.Sprintf("... %d rows omitted; call take_snapshot with a larger maxChars or a query to get them", omitted)
		lines := make([]string, 0, k+2)
		lines = append(lines, header)
		lines = append(lines, rowLines[:k]...)
		lines = append(lines, footer)
		out := strings.Join(lines, "\n")
		if utf8.RuneCountInString(out) <= maxChars {
			return out
		}
	}
	footer := fmt.Sprintf("... %d rows omitted; call take_snapshot with a larger maxChars or a query to get them", len(rowLines))
	return header + "\n" + footer
}

func (s *Server) storeSnapshotRows(pageID int64, rows []snapRow) {
	if s.snapshotRows == nil {
		s.snapshotRows = map[int64][]snapRow{}
	}
	copied := make([]snapRow, len(rows))
	copy(copied, rows)
	s.snapshotRows[pageID] = copied
}

func unsupported(what, why, alternative string) error {
	return fmt.Errorf("%s is not available in this browser. %s Use %s instead", what, why, alternative)
}

// num clamps a caller number like run-limits.js; non-numbers take the default.
func num(v any, def, lo, hi float64) float64 {
	f, ok := sysutil.AsFloat(v)
	if !ok || math.IsNaN(f) {
		return def
	}
	return minF([]float64{hi, maxF([]float64{lo, f})})
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func sortedKeys(m map[int64]int64) []int64 {
	ids := make([]int64, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			if ids[j] < ids[i] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	return ids
}

func strAny(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// refusalSaid returns the bridge's own sentence from a refusal body, or "" when
// the body is empty or is not JSON.
func refusalSaid(raw []byte) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return ""
	}
	return strAny(out["error"])
}

func intVal(v any) int64 {
	f, ok := sysutil.AsFloat(v)
	if !ok {
		return 0
	}
	return int64(f)
}

func minF(xs []float64) float64 {
	m := xs[0]
	for _, x := range xs[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

func maxF(xs []float64) float64 {
	m := xs[0]
	for _, x := range xs[1:] {
		if x > m {
			m = x
		}
	}
	return m
}
