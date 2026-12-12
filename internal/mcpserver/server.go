// Package mcpserver is the handcium MCP server.
//
// It controls the Dia browser the user already has open, through a local bridge
// and a browser extension. Tool names, pageId routing and uid references mirror
// chrome-devtools-mcp. Tools Dia cannot support stay present and fail with an
// explicit message instead of silently missing.
//
// Every bridge command carries this process's agent id (internal/lease), so the
// extension can hand back only the tabs this server opened.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

const serverName = "handcium"
const serverVersion = "0.1.0"

const instructions = "Controls the Dia browser the user already has open. Tool names, pageId routing " +
	"and uid element references follow chrome-devtools-mcp. Start with list_pages, " +
	"then take_snapshot to get uids. Page calls focus the tab, because Dia freezes " +
	"background tabs. Claim a page with dia_claim, and call dia_close_session when " +
	"finished: it closes this session's tabs and detaches."

// Server holds all mutable server state. mu serializes tool execution: Python
// used a thread-local caller tab because FastMCP ran tools on many threads and
// two interleaved calls could be stamped with each other's tab (the two-lane
// misread, 4 Dec 2026). One mutex keeps that class of bug impossible; stdio
// clients call tools sequentially anyway.
type Server struct {
	mu sync.Mutex

	bridgeURL   string
	callTimeout float64 // seconds, DIA_CALL_TIMEOUT

	attachedTab *int64
	current     *int64
	window      *int64

	pages     map[int64]int64 // pageId -> tabId
	tabToPage map[int64]int64 // tabId -> pageId
	nextPage  int64

	uids        map[string]int64           // "page_uid" -> backendNodeId
	netIDs      map[int64][]string         // pageId -> requestIds in full-list order
	consoleIDs  map[int64][]map[string]any // pageId -> entries
	activated   map[int64]bool             // tabIds activated once (unfocused) by this process
	bridgeTried bool
	spawnBridge func() // overridable in tests; spawns `handcium bridge serve`
}

func New() *Server {
	bridgeURL := os.Getenv("DIA_BRIDGE_URL")
	if bridgeURL == "" {
		bridgeURL = "http://127.0.0.1:9777"
	}
	callTimeout := 60.0
	if v := os.Getenv("DIA_CALL_TIMEOUT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			callTimeout = f
		}
	}
	s := &Server{
		bridgeURL:   bridgeURL,
		callTimeout: callTimeout,
		nextPage:    1,
		pages:       map[int64]int64{},
		tabToPage:   map[int64]int64{},
		uids:        map[string]int64{},
		netIDs:      map[int64][]string{},
		consoleIDs:  map[int64][]map[string]any{},
		activated:   map[int64]bool{},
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

func (s *Server) bridgeAlive() bool {
	if bridgecommand.URLRefusal(s.bridgeURL) != "" {
		return false
	}
	res := bridgecommand.ProbeHealth(context.Background(), bridgecommand.Client(), s.bridgeURL+"/health")
	return res.Status == bridgecommand.HealthOK
}

func (s *Server) ensureBridge() {
	if s.bridgeAlive() || s.bridgeTried {
		return
	}
	s.bridgeTried = true
	s.spawnBridge()
	for i := 0; i < 20; i++ {
		if s.bridgeAlive() {
			return
		}
		time.Sleep(250 * time.Millisecond)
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
	candidates := []string{}
	if v := os.Getenv("DIA_BRIDGE_TOKEN"); v != "" {
		return v
	}
	if v := os.Getenv("DIA_BRIDGE_TOKEN_FILE"); v != "" {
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
		b, err := os.ReadFile(p)
		if err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func (s *Server) bridge(cmd map[string]any, timeout float64) (map[string]any, error) {
	if refused := bridgecommand.URLRefusal(s.bridgeURL); refused != "" {
		return nil, errors.New(refused)
	}
	if !s.bridgeAlive() {
		s.ensureBridge()
	}
	window := timeout
	if window <= 0 {
		window = s.callTimeout
	}
	payload := map[string]any{
		"cmd":     lease.Stamp(cmd, lease.AgentID),
		"timeout": window,
	}
	// A process that has reached this line may own a tab, so it must give it
	// back even when killed rather than asked to detach. Armed once.
	lease.ArmExit(func() {
		lease.SendExit(s.bridgeURL, bridgeToken(), lease.AgentID)
	})
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal bridge payload: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, s.bridgeURL+"/request", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-bridge-token", bridgeToken())
	client := bridgecommand.ClientWithTimeout(time.Duration(window+10) * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bridge unreachable (%s). Check that Dia is running with "+
			"the Handcium extension loaded: chrome://extensions, Developer mode, Load unpacked.", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK {
		said := strings.TrimSpace(strAny(out["error"]))
		if (resp.StatusCode == 401 || resp.StatusCode == 403) &&
			(strings.Contains(strings.ToLower(said), "token") || said == "") {
			return nil, errors.New(bridgecommand.TokenRefusal(said))
		}
		if said == "" {
			said = fmt.Sprintf("bridge refused the command (HTTP %d).", resp.StatusCode)
		}
		return nil, errors.New(said)
	}
	return out, nil
}

func (s *Server) health() map[string]any {
	if bridgecommand.URLRefusal(s.bridgeURL) != "" {
		return nil
	}
	res := bridgecommand.ProbeHealth(context.Background(), bridgecommand.Client(), s.bridgeURL+"/health")
	if res.Status != bridgecommand.HealthOK {
		return nil
	}
	return res.Data
}

func (s *Server) pollerAge() *float64 {
	h := s.health()
	if h == nil {
		return nil
	}
	if f, ok := numVal(h["last_poll_seconds_ago"]); ok {
		return &f
	}
	return nil
}

// wakeDia brings Dia forward so Chrome revives the parked service worker.
// Off unless DIA_WAKE=1, because it takes the owner's screen.
func wakeDia() bool {
	if os.Getenv("DIA_WAKE") != "1" {
		return false
	}
	if _, err := os.Stat("/Applications/Dia.app"); err != nil {
		return false // not macOS layout
	}
	cmd := exec.Command("open", "-a", "Dia")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

// tabAgnostic mirrors TAB_AGNOSTIC in the extension: commands that carry their
// own tab handling. Everything else must name the caller's tab, or the
// extension uses whichever tab it touched last and two servers read each
// other's page (measured 3 Dec 2026).
var tabAgnostic = map[string]bool{
	"status": true, "list_tabs": true, "claim": true, "release": true,
	"attach": true, "detach": true, "new_window": true, "list_windows": true,
	"close_window": true, "ensure_window": true, "tidy_windows": true,
	"create_tab": true, "close_tab": true, "activate_tab": true,
	"reload_extension": true,
}

func (s *Server) tabbed(cmd map[string]any) map[string]any {
	t, _ := cmd["type"].(string)
	if tabAgnostic[t] {
		return cmd
	}
	if _, has := cmd["tabId"]; has {
		return cmd
	}
	tab := s.attachedTab
	if tab == nil {
		return cmd
	}
	out := make(map[string]any, len(cmd)+1)
	for k, v := range cmd {
		out[k] = v
	}
	out["tabId"] = *tab
	return out
}

func (s *Server) call(cmd map[string]any, timeout float64) (any, error) {
	cmd = s.tabbed(cmd)
	window := timeout
	if window <= 0 {
		window = s.callTimeout
	}
	if age := s.pollerAge(); age == nil || *age > 10 {
		wakeDia()
	}
	res, err := s.bridge(cmd, window)
	if err != nil {
		return nil, err
	}
	// Retry only what the bridge proves never started and can no longer start:
	// a second send of a click that did run would click twice.
	if bridgecommand.NeverStarted(res) {
		wakeDia()
		res, err = s.bridge(cmd, math.Max(45, window))
		if err != nil {
			return nil, err
		}
	}
	if !truthy(res["ok"]) {
		msg := strAny(res["error"])
		if msg == "" {
			msg = "unknown bridge error"
		}
		if strings.Contains(msg, "timeout waiting for extension") {
			state := "It never started."
			if truthy(res["started"]) {
				state = "It started, so it may still finish: check the page before repeating it."
			}
			if stale := bridgecommand.PollDiagnosis(s.health()); stale != "" {
				return nil, fmt.Errorf("Dia's extension did not answer. %s", stale)
			}
			return nil, fmt.Errorf("Dia's extension did not answer in time. %s Its worker may be parked: "+
				"call status to wake it (the 1-minute alarm also does), then call again. If it "+
				"never answers, reload the extension in chrome://extensions.", state)
		}
		return nil, errors.New(msg)
	}
	return res["result"], nil
}

func (s *Server) cdp(method string, params map[string]any, timeout float64) (map[string]any, error) {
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
	tabs, _ := res.([]any)
	out := make([]map[string]any, 0, len(tabs))
	for _, t := range tabs {
		if m, ok := t.(map[string]any); ok {
			out = append(out, m)
		}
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
				"Call list_pages for the current ids.", *pageID)
		}
	}
	var pid int64
	if pageID != nil {
		pid = *pageID
	} else if s.current != nil {
		if _, has := pages[*s.current]; has {
			pid = *s.current
		}
	}
	if pid == 0 {
		if len(pages) == 0 {
			return 0, errors.New("no web tabs open in Dia")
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
		s.attachedTab = &tabID
	}
	s.attachedTab = &tabID
	// Background rule: a tab only needs to be shown once to keep running
	// unfocused (measured in the extension's parallel-tab probe), so activate
	// it exactly once, without raising its window, and never again. The old
	// Page.bringToFront on every call stole Jay's screen and selection.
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
		body = "(none)"
	}
	return "## Pages\n" + body, nil
}

func (s *Server) uidNode(uid string) (int64, error) {
	backend, has := s.uids[uid]
	if !has {
		return 0, fmt.Errorf("unknown uid %q. Call take_snapshot first and use a uid from it.", uid)
	}
	return backend, nil
}

func (s *Server) resolveObject(backendNodeID int64) (string, error) {
	if err := s.ensureDOM(); err != nil {
		return "", err
	}
	res, err := s.cdp("DOM.resolveNode", map[string]any{"backendNodeId": backendNodeID}, 0)
	if err != nil {
		return "", err
	}
	obj, _ := res["object"].(map[string]any)
	if obj == nil || strAny(obj["objectId"]) == "" {
		return "", errors.New("could not resolve that element; take a fresh snapshot")
	}
	return strAny(obj["objectId"]), nil
}

func (s *Server) callOnElement(backendNodeID int64, function string, args []any) (any, error) {
	objectID, err := s.resolveObject(backendNodeID)
	if err != nil {
		return nil, err
	}
	params := map[string]any{
		"objectId":            objectID,
		"functionDeclaration": function,
		"returnByValue":       true,
		"awaitPromise":        true,
	}
	if len(args) > 0 {
		vals := make([]any, len(args))
		for i, a := range args {
			vals[i] = map[string]any{"value": a}
		}
		params["arguments"] = vals
	}
	res, err := s.cdp("Runtime.callFunctionOn", params, 0)
	if err != nil {
		return nil, err
	}
	if detail, has := res["exceptionDetails"]; has && detail != nil {
		dm, _ := detail.(map[string]any)
		exc, _ := dm["exception"].(map[string]any)
		desc := strAny(exc["description"])
		if desc == "" {
			desc = strAny(dm["text"])
		}
		if desc == "" {
			desc = "script evaluation failed"
		}
		return nil, errors.New(desc)
	}
	result, _ := res["result"].(map[string]any)
	return result["value"], nil
}

type box struct{ X, Y, Left, Top, Width, Height float64 }

func (s *Server) elemBox(backendNodeID int64) (box, error) {
	if err := s.ensureDOM(); err != nil {
		return box{}, err
	}
	res, err := s.cdp("DOM.getBoxModel", map[string]any{"backendNodeId": backendNodeID}, 0)
	if err != nil {
		return box{}, err
	}
	model, _ := res["model"].(map[string]any)
	quadAny, _ := model["content"].([]any)
	if len(quadAny) < 8 {
		quadAny, _ = model["border"].([]any)
	}
	if len(quadAny) < 8 {
		return box{}, errors.New("element has no box; is it visible?")
	}
	quad := make([]float64, 8)
	for i := 0; i < 8; i++ {
		quad[i], _ = numVal(quadAny[i])
	}
	xs := []float64{quad[0], quad[2], quad[4], quad[6]}
	ys := []float64{quad[1], quad[3], quad[5], quad[7]}
	minX, maxX := minF(xs), maxF(xs)
	minY, maxY := minF(ys), maxF(ys)
	return box{
		X:      (minX + maxX) / 2,
		Y:      (minY + maxY) / 2,
		Left:   minX,
		Top:    minY,
		Width:  maxX - minX,
		Height: maxY - minY,
	}, nil
}

func (s *Server) mouse(event string, x, y float64, button string, clicks int) error {
	if button == "" {
		button = "left"
	}
	if clicks == 0 {
		clicks = 1
	}
	buttons := 1
	if event == "mouseReleased" {
		buttons = 0
	}
	_, err := s.cdp("Input.dispatchMouseEvent", map[string]any{
		"type": event, "x": x, "y": y, "button": button,
		"clickCount": clicks, "buttons": buttons,
	}, 0)
	return err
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
	parts := strings.Split(key, "+")
	mods := 0
	for _, p := range parts[:len(parts)-1] {
		mods |= modifiers[p]
	}
	base := parts[len(parts)-1]
	kc, has := keyCodes[base]
	code, text := 0, ""
	if has {
		code, text = kc.code, kc.text
	} else if len([]rune(base)) == 1 {
		r := []rune(base)[0]
		code, text = int(r), base
	}
	common := map[string]any{
		"key": base, "code": base,
		"windowsVirtualKeyCode": code, "nativeVirtualKeyCode": code,
		"modifiers": mods,
	}
	if text != "" && mods == 0 {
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

func (s *Server) snapshotText(pageID int64) (string, error) {
	res, err := s.call(map[string]any{"type": "snapshot"}, 0)
	if err != nil {
		return "", err
	}
	m, _ := res.(map[string]any)
	elements, _ := m["elements"].([]any)
	prefix := fmt.Sprintf("%d:", pageID)
	_ = prefix
	for k := range s.uids {
		if strings.HasPrefix(k, fmt.Sprintf("%d_", pageID)) {
			delete(s.uids, k)
		}
	}
	lines := []string{"## Latest page snapshot"}
	index := 0
	for _, elAny := range elements {
		el, _ := elAny.(map[string]any)
		backend, has := numVal(el["backendNodeId"])
		if !has {
			// The extension's snapshot rows carry ref ("e<backendNodeId>")
			// and no backendNodeId field; the ref IS the backend id.
			ref := strAny(el["ref"])
			n, err := strconv.ParseInt(strings.TrimPrefix(ref, "e"), 10, 64)
			if err != nil {
				continue
			}
			backend, has = float64(n), true
		}
		index++
		uid := fmt.Sprintf("%d_%d", pageID, index)
		s.uids[uid] = int64(backend)
		role := strAny(el["role"])
		if role == "" {
			role = "generic"
		}
		name := strAny(el["name"])
		if r := []rune(name); len(r) > 120 {
			name = string(r[:120])
		}
		lines = append(lines, fmt.Sprintf("uid=%s %s %q", uid, role, name))
	}
	return strings.Join(lines, "\n"), nil
}

func unsupported(what, why, alternative string) error {
	return fmt.Errorf("%s is not available when driving Dia. %s Use %s instead.", what, why, alternative)
}

// num clamps a caller number like run-limits.js; non-numbers take the default.
func num(v any, def, lo, hi float64) float64 {
	f, ok := numVal(v)
	if !ok || math.IsNaN(f) {
		return def
	}
	return minF([]float64{hi, maxF([]float64{lo, f})})
}

func strPtr(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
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

func numVal(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func intVal(v any) int64 {
	f, ok := numVal(v)
	if !ok {
		return 0
	}
	return int64(f)
}

func truthy(v any) bool {
	b, _ := v.(bool)
	return b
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

var _ = base64.StdEncoding
var _ = context.Background
