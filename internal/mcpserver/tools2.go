package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerRest adds the network, console, dialog, emulation and the scoped browser tools.
func (s *Server) registerRest(srv *mcp.Server) {
	addTextTool(srv, s, "list_network_requests", "List requests the page made. Reload to see all.", s.listNetwork)
	addTextTool(srv, s, "get_network_request", "Show one request and its response body.", s.getNetwork)
	addTextTool(srv, s, "list_console_messages", "List console messages and errors.", s.listConsole)
	addTextTool(srv, s, "get_console_message", "Show one console message in full.", s.getConsole)
	addTextTool(srv, s, "handle_dialog", "Answer the alert, confirm or prompt blocking the page.", s.dialog)

	addTextTool(srv, s, "wait_for", "Wait for any string on the page.", s.waitFor)

	addTextTool(srv, s, "emulate", "Fake device, network or display settings on this page.", s.emulate)
	addTextTool(srv, s, "resize_page", "Set page size. 0x0 restores it.", s.resize)
	addTextTool(srv, s, "get_css_styles", "Show CSS rules matching an element.", s.cssStyles)
	addTextTool(srv, s, "upload_file", "Put a file in a file input. "+uploadRootHint, s.upload)

	// Tools this browser bridge cannot support, kept so the surface matches chrome-devtools-mcp.
	unsupportedTools := []struct{ name, desc, why, alt string }{
		{"lighthouse_audit", "Not available in this browser.",
			"Lighthouse needs to drive its own browser instance, which this bridge cannot offer.",
			"chrome-devtools-mcp with Chrome, or `npx lighthouse` against the URL"},
		{"performance_start_trace", "Unavailable.",
			"Recording a performance trace is only possible for the browser itself, not for an extension.",
			"cdp or DevTools open on that tab"},
		{"performance_stop_trace", "Unavailable.",
			"There is never a trace to stop, because an extension cannot start one.",
			"cdp or DevTools open on that tab"},
		{"performance_analyze_insight", "Unavailable.",
			"There is no trace to analyse when driving a browser through this bridge.",
			"the Chrome DevTools Performance panel"},
		{"screencast_start", "Unavailable.",
			"A live video of the page would need a constant stream, and the bridge carries one answer at a time.",
			"take_screenshot in a loop, or QuickTime screen recording"},
		{"screencast_stop", "Unavailable.",
			"No screencast can be started.", "take_screenshot"},
		{"take_heapsnapshot", "Unavailable.",
			"The heap profiler streams chunks over browser-level events the bridge does not carry (it also fails when using chrome-devtools-mcp directly).",
			"the Chrome DevTools Memory panel"},
	}
	for _, u := range unsupportedTools {
		if !allToolsEnabled() {
			break
		}
		u := u
		srv.AddTool(&mcp.Tool{Name: u.name, Description: u.desc, InputSchema: compactSchema[unsupportedIn]()},
			func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return errorResult(unsupported(u.name, u.why, u.alt)), nil
			})
	}

	// Extras beyond the chrome-devtools-mcp surface.
	addDataTool(srv, s, "status", "Diagnostics for attachment and pages.",
		func(_ struct{}) (map[string]any, error) {
			resAny, err := s.call(map[string]any{"type": "status"}, 20)
			if err != nil {
				return nil, err
			}
			pages, err := s.refreshPages()
			if err != nil {
				return nil, err
			}
			var attached any
			if s.attachedTab != nil {
				attached = *s.attachedTab
			}
			var selected any
			if s.current != nil {
				selected = *s.current
			}
			return map[string]any{
				"attached_tab":  attached,
				"selected_page": selected,
				"pages":         pages,
				"bridge":        resAny,
			}, nil
		})

	addTextTool(srv, s, "detach", "Detach this session's attached tab.",
		func(_ struct{}) (string, error) { return s.callDetachLocked() })

	addRefusalTool[domIn](srv, "dom", "Unavailable: the scoped browser protocol does not support direct DOM commands.")

	addDataTool(srv, s, "claim", "Open a session-owned tab or attach to this session's tab. Finish with close_session.", s.claim)

	addDataTool(srv, s, "release", "Release this session's tabs; returns closed, detached, failedToClose, failedToDetach, unattributed. Check failure lists.",
		func(in releaseIn) (map[string]any, error) { return s.release(in.IncludeRecovered) })

	addDataTool(srv, s, "close_session", "Release this session's tabs once; returns cleanup receipt including failures.",
		func(_ struct{}) (map[string]any, error) { return s.release(false) })

	addDataTool(srv, s, "cdp", "Send an allowed Input, Emulation, CSS or Page.reload method to the selected page.",
		func(in cdpIn) (map[string]any, error) {
			if err := cdpMethodRefusal(in.Method); err != nil {
				return nil, err
			}
			if _, err := s.usePage(nil); err != nil {
				return nil, err
			}
			params := in.Params
			if params == nil {
				params = map[string]any{}
			}
			return s.cdp(in.Method, params, 0)
		})
}

// allowedCDPMethods mirrors ALLOWED_CDP_METHODS in extension/cdp-guard.js.
// Never add Storage.*, Browser.*, Target.*, Fetch.*, Network.getAllCookies,
// Network.clearBrowserCookies, or DOM.setFileInputFiles here.
var allowedCDPMethods = map[string]bool{
	"CSS.enable":                           true,
	"CSS.getMatchedStylesForNode":          true,
	"DOM.getBoxModel":                      true,
	"DOM.getDocument":                      true,
	"DOM.pushNodesByBackendIdsToFrontend":  true,
	"DOM.resolveNode":                      true,
	"Emulation.clearDeviceMetricsOverride": true,
	"Emulation.setCPUThrottlingRate":       true,
	"Emulation.setDeviceMetricsOverride":   true,
	"Emulation.setEmulatedMedia":           true,
	"Emulation.setGeolocationOverride":     true,
	"Emulation.setUserAgentOverride":       true,
	"Input.dispatchKeyEvent":               true,
	"Input.dispatchMouseEvent":             true,
	"Input.insertText":                     true,
	"Network.emulateNetworkConditions":     true,
	"Network.setExtraHTTPHeaders":          true,
	"Page.bringToFront":                    true,
	"Page.captureScreenshot":               true,
	"Page.reload":                          true,
	"Runtime.callFunctionOn":               true,
}

func cdpMethodRefusal(method string) error {
	if allowedCDPMethods[method] {
		return nil
	}
	return fmt.Errorf("%w: CDP method %q is not allowed; only allowlisted tab-scoped methods may be called via cdp", errUnscopedTool, method)
}

type netListIn struct {
	PageID   *int64   `json:"pageId,omitempty"`
	PageSize int64    `json:"pageSize,omitempty"`
	PageIdx  int64    `json:"pageIdx,omitempty" jsonschema:"From 0"`
	Types    []string `json:"types,omitempty" jsonschema:"e.g. fetch, document"`
}

type netGetIn struct {
	PageID *int64 `json:"pageId,omitempty"`
	ReqID  *int64 `json:"reqid,omitempty" jsonschema:"From the list; default latest"`
}

type consoleListIn struct {
	PageID   *int64   `json:"pageId,omitempty"`
	PageSize int64    `json:"pageSize,omitempty"`
	PageIdx  int64    `json:"pageIdx,omitempty" jsonschema:"From 0"`
	Types    []string `json:"types,omitempty" jsonschema:"e.g. error"`
}

type consoleGetIn struct {
	PageID *int64 `json:"pageId,omitempty"`
	MsgID  int64  `json:"msgid,omitempty" jsonschema:"From the list"`
}

type dialogIn struct {
	PageID     *int64  `json:"pageId,omitempty"`
	Action     string  `json:"action,omitempty" jsonschema:"accept or dismiss"`
	PromptText *string `json:"promptText,omitempty" jsonschema:"Prompt answer"`
}

type waitIn struct {
	PageID  *int64   `json:"pageId,omitempty"`
	Text    []string `json:"text,omitempty"`
	Timeout float64  `json:"timeout,omitempty" jsonschema:"ms"`
}

type emulateIn struct {
	PageID               *int64            `json:"pageId,omitempty"`
	NetworkConditions    *string           `json:"networkConditions,omitempty" jsonschema:"Offline, Slow 3G, Fast 3G, Slow 4G, Fast 4G"`
	CPUThrottlingRate    *float64          `json:"cpuThrottlingRate,omitempty" jsonschema:"1 is off"`
	Geolocation          *string           `json:"geolocation,omitempty" jsonschema:"lat,long"`
	UserAgent            *string           `json:"userAgent,omitempty"`
	ColorScheme          *string           `json:"colorScheme,omitempty" jsonschema:"dark or light"`
	ForcedColors         *string           `json:"forcedColors,omitempty" jsonschema:"active or none"`
	PrefersContrast      *string           `json:"prefersContrast,omitempty" jsonschema:"more or less"`
	PrefersReducedMotion *string           `json:"prefersReducedMotion,omitempty" jsonschema:"reduce"`
	Viewport             *string           `json:"viewport,omitempty" jsonschema:"e.g. 390x844"`
	ExtraHTTPHeaders     map[string]string `json:"extraHttpHeaders,omitempty"`
}

type resizeIn struct {
	PageID *int64 `json:"pageId,omitempty"`
	Width  int64  `json:"width,omitempty"`
	Height int64  `json:"height,omitempty"`
}

type cssIn struct {
	PageID *int64 `json:"pageId,omitempty"`
	UID    string `json:"uid,omitempty"`
}

type uploadIn struct {
	PageID   *int64 `json:"pageId,omitempty"`
	UID      string `json:"uid,omitempty"`
	FilePath string `json:"filePath,omitempty" jsonschema:"Path in that folder"`
}

type unsupportedIn struct {
	PageID      *int64 `json:"pageId,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Reload      *bool  `json:"reload,omitempty"`
	AutoStop    *bool  `json:"autoStop,omitempty"`
	InsightName string `json:"insightName,omitempty"`
	FilePath    string `json:"filePath,omitempty"`
}

type domIn struct {
	Action  string         `json:"action" jsonschema:"One of read, click, fill, key, scroll, collect, open_chat, search, type, send"`
	TabID   int64          `json:"tab_id" jsonschema:"The tab to drive (from list_pages)"`
	Args    map[string]any `json:"args,omitempty" jsonschema:"The action's arguments"`
	Timeout float64        `json:"timeout,omitempty" jsonschema:"Seconds to wait for the answer"`
}

type claimIn struct {
	TabID *int64  `json:"tab_id,omitempty" jsonschema:"Existing tab id"`
	URL   *string `json:"url,omitempty" jsonschema:"URL if no tab_id"`
}

type releaseIn struct {
	IncludeRecovered bool `json:"include_recovered,omitempty" jsonschema:"Unsupported; keep false"`
}

type cdpIn struct {
	Method string         `json:"method" jsonschema:"e.g. Page.reload"`
	Params map[string]any `json:"params,omitempty" jsonschema:"Parameters"`
}

var errUnscopedTool = errors.New("ERR_SCOPED_CAPABILITY: this operation cannot be isolated by the scoped browser protocol")

func (s *Server) claim(in claimIn) (map[string]any, error) {
	var landed int64
	var windowID any
	if in.TabID != nil {
		// Resolve before attaching so a failed lookup can't leave a new
		// attachment without a corresponding local cleanup pointer.
		tabs, err := s.listTabs()
		if err != nil {
			return nil, err
		}
		landed = *in.TabID
		for _, t := range tabs {
			if intVal(t["tabId"]) == landed {
				windowID = t["windowId"]
				break
			}
		}
		if !validBrowserID(windowID) {
			return nil, errors.New("tab not in this session's verified list")
		}
		if _, err := s.call(map[string]any{"type": "attach", "tabId": landed}, 30); err != nil {
			return nil, err
		}
	} else {
		var cleanURL string
		if ptrStr(in.URL) != "" {
			var err error
			cleanURL, err = validateWebURL(*in.URL)
			if err != nil {
				return nil, err
			}
		}
		// This session's own leased window (per-agent, cap 2 in the
		// extension), stamped with this server's owner by s.call.
		leasedAny, err := s.call(map[string]any{"type": "ensure_window"}, 30)
		if err != nil {
			return nil, err
		}
		leased, _ := leasedAny.(map[string]any)
		if leased["refused"] == true {
			reason, fix := strAny(leased["reason"]), strAny(leased["fix"])
			if reason != "" && fix != "" {
				return nil, fmt.Errorf("%s; %s", reason, fix)
			}
			if reason != "" {
				return nil, errors.New(reason)
			}
		}
		windowID = leased["windowId"]
		if !validBrowserID(windowID) {
			return nil, errors.New("unconfirmed managed window; claim refused")
		}
		w := intVal(windowID)
		s.window = &w // leased from here on, so close_session must give it back
		cmd := map[string]any{"type": "claim", "active": false, "windowId": windowID, "url": "about:blank"}
		if cleanURL != "" {
			cmd["url"] = cleanURL
		}
		openedAny, err := s.call(cmd, 30)
		if err != nil {
			return nil, err
		}
		opened, _ := openedAny.(map[string]any)
		if !validBrowserID(opened["tabId"]) || opened["ours"] != true ||
			opened["ownerVerified"] != true || opened["windowId"] != windowID {
			return nil, errors.New("claim unconfirmed; call close_session to hand its window back before retrying")
		}
		landed = intVal(opened["tabId"])
	}
	s.attachedTab = &landed
	s.current = nil
	return map[string]any{"tabId": landed, "windowId": windowID}, nil
}

func (s *Server) clearSelection() {
	s.attachedTab = nil
	s.current = nil
	clear(s.uids)
	clear(s.snapshots)
}

// An absent or malformed list must not look like "nothing failed".
func receiptIDs(res map[string]any, field string) ([]int64, error) {
	arr, ok := res[field].([]any)
	if !ok {
		return nil, fmt.Errorf("cleanup unconfirmed: missing %s receipt", field)
	}
	ids := make([]int64, 0, len(arr))
	for _, x := range arr {
		if !validBrowserID(x) {
			return nil, fmt.Errorf("cleanup unconfirmed: invalid %s receipt", field)
		}
		ids = append(ids, intVal(x))
	}
	return ids, nil
}

func (s *Server) release(includeRecovered bool) (map[string]any, error) {
	if includeRecovered {
		return nil, errors.New("recovered tabs lack a verified owner; release refused")
	}
	cmd := map[string]any{"type": "release"}
	if s.window != nil {
		cmd["windowId"] = *s.window
	}
	resAny, err := s.call(cmd, 30)
	if err != nil {
		return nil, err
	}
	res, _ := resAny.(map[string]any)
	ids := map[string][]int64{}
	out := map[string]any{}
	for _, field := range []string{"closed", "detached", "failedToClose", "failedToDetach", "unattributed", "sharedWith"} {
		if _, has := res[field]; !has && field == "sharedWith" {
			continue
		}
		list, err := receiptIDs(res, field)
		if err != nil {
			return nil, err
		}
		ids[field], out[field] = list, list
	}
	complete := len(ids["failedToClose"]) == 0 && len(ids["failedToDetach"]) == 0
	out["complete"] = complete
	if s.window != nil {
		removed, ok := res["windowRemoved"].(bool)
		if !ok {
			return nil, errors.New("cleanup unconfirmed: missing window receipt")
		}
		out["windowRemoved"] = removed
		if why, ok := res["why"].(string); ok {
			out["why"] = why
		}
		if removed || (complete && len(ids["sharedWith"]) == 0) {
			s.window = nil
		}
	}
	for _, id := range ids["closed"] {
		s.forgetPage(s.tabToPage[id])
		delete(s.pages, s.tabToPage[id])
		delete(s.tabToPage, id)
		delete(s.activated, id)
		if s.attachedTab != nil && *s.attachedTab == id {
			s.clearSelection()
		}
	}
	if complete {
		s.clearSelection()
	}
	return out, nil
}

func (s *Server) callDetachLocked() (string, error) {
	if s.attachedTab == nil {
		return "no tab attached", nil
	}
	tab := *s.attachedTab
	answer, err := s.call(map[string]any{"type": "detach", "tabId": tab}, 20)
	if err != nil {
		return "", err
	}
	res, _ := answer.(map[string]any)
	detached, err := receiptIDs(res, "detached")
	if err != nil {
		return "", err
	}
	failed, err := receiptIDs(res, "failedToDetach")
	if err != nil {
		return "", err
	}
	if len(failed) != 0 || len(detached) != 1 || detached[0] != tab {
		return "", fmt.Errorf("detach of tab %d not confirmed; selection retained", tab)
	}
	s.clearSelection()
	return "detached", nil
}

type indexedRecord struct {
	idx int64
	rec map[string]any
}

func filterAndPaginate(records []map[string]any, field string, types []string, pageSize, pageIdx int64) (window []indexedRecord, start int64, total int) {
	indexed := make([]indexedRecord, 0, len(records))
	for i, r := range records {
		indexed = append(indexed, indexedRecord{idx: int64(i + 1), rec: r})
	}
	if len(types) > 0 {
		wanted := make(map[string]bool, len(types))
		for _, t := range types {
			wanted[strings.ToLower(t)] = true
		}
		filtered := make([]indexedRecord, 0, len(indexed))
		for _, p := range indexed {
			if wanted[strings.ToLower(strAny(p.rec[field]))] {
				filtered = append(filtered, p)
			}
		}
		indexed = filtered
	}
	total = len(indexed)
	if total == 0 {
		return nil, 0, 0
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageIdx < 0 {
		pageIdx = 0
	}
	if pageIdx <= (int64(total)-1)/pageSize {
		start = pageIdx * pageSize
		end := int64(total)
		if end-start > pageSize {
			end = start + pageSize
		}
		window = indexed[start:end]
	}
	return window, start, total
}

func (s *Server) listNetwork(in netListIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	resAny, err := s.call(map[string]any{"type": "network", "tabId": s.pages[pid], "limit": 500}, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	allReqs, _ := res["requests"].([]any)
	reqs := make([]map[string]any, 0, len(allReqs))
	ids := make([]string, 0, len(allReqs))
	for _, r := range allReqs {
		if m, ok := r.(map[string]any); ok {
			reqs = append(reqs, m)
			ids = append(ids, strAny(m["requestId"]))
		}
	}
	s.netIDs[pid] = ids
	window, start, total := filterAndPaginate(reqs, "type", in.Types, in.PageSize, in.PageIdx)
	if total == 0 {
		return "## Network requests\n(none captured yet; reload the page after attaching)", nil
	}
	var header string
	if len(window) == 0 {
		header = fmt.Sprintf("## Network requests (showing 0 of %d)", total)
	} else {
		header = fmt.Sprintf("## Network requests (showing %d-%d of %d)", start+1, start+int64(len(window)), total)
	}
	lines := []string{header}
	for _, p := range window {
		method := strAny(p.rec["method"])
		if method == "" {
			method = "GET"
		}
		typ := strAny(p.rec["type"])
		if typ == "" {
			typ = "?"
		}
		status := p.rec["status"]
		if status == nil {
			status = "pending"
		}
		lines = append(lines, fmt.Sprintf("reqid=%d %s %s [%v, %s, %s bytes]",
			p.idx, method, strAny(p.rec["url"]), status, typ, strAny(p.rec["bytes"])))
	}
	return strings.Join(lines, "\n"), nil
}

func (s *Server) getNetwork(in netGetIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	ids := s.netIDs[pid]
	if len(ids) == 0 {
		if _, err := s.listNetwork(netListIn{PageID: &pid, PageSize: 200}); err != nil {
			return "", err
		}
		ids = s.netIDs[pid]
	}
	if len(ids) == 0 {
		return "", errors.New("no requests captured yet; reload the page after attaching")
	}
	reqid := int64(len(ids))
	if in.ReqID != nil {
		reqid = *in.ReqID
	}
	index := reqid - 1
	if index < 0 || index >= int64(len(ids)) {
		return "", fmt.Errorf("reqid %d out of range, there are %d requests", reqid, len(ids))
	}
	requestID := ids[index]
	resAny, err := s.call(map[string]any{"type": "network", "tabId": s.pages[pid], "limit": 500}, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	meta, _ := res["requests"].([]any)
	var record map[string]any
	for _, r := range meta {
		if m, ok := r.(map[string]any); ok && strAny(m["requestId"]) == requestID {
			record = m
			break
		}
	}
	if record == nil {
		record = map[string]any{}
	}
	body := "(no body available: empty response, 204, or blocked request)"
	if bodyAny, err := s.call(map[string]any{"type": "body", "tabId": s.pages[pid], "requestId": requestID, "max": 4000}, 0); err == nil {
		if bm, ok := bodyAny.(map[string]any); ok {
			body = strAny(bm["body"])
		}
	}
	head := []string{
		fmt.Sprintf("## Request %d", index+1),
		fmt.Sprintf("%s %s", strAny(record["method"]), strAny(record["url"])),
		fmt.Sprintf("status: %s  type: %s  bytes: %s",
			strAny(record["status"]), strAny(record["type"]), strAny(record["bytes"])),
	}
	if body == "" {
		body = "(empty)"
	}
	r := []rune(body)
	if len(r) > 4000 {
		body = string(r[:4000])
	}
	return strings.Join(head, "\n") + "\n\n### Response body\n" + body, nil
}

func (s *Server) listConsole(in consoleListIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	resAny, err := s.call(map[string]any{"type": "console", "tabId": s.pages[pid], "limit": 500}, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	entriesAny, _ := res["entries"].([]any)
	entries := make([]map[string]any, 0, len(entriesAny))
	for _, e := range entriesAny {
		if m, ok := e.(map[string]any); ok {
			entries = append(entries, m)
		}
	}
	s.consoleIDs[pid] = entries
	window, start, total := filterAndPaginate(entries, "level", in.Types, in.PageSize, in.PageIdx)
	if total == 0 {
		return "## Console messages\n(none; reload or interact with the page to capture messages)", nil
	}
	var header string
	if len(window) == 0 {
		header = fmt.Sprintf("## Console messages (showing 0 of %d)", total)
	} else {
		header = fmt.Sprintf("## Console messages (showing %d-%d of %d)", start+1, start+int64(len(window)), total)
	}
	lines := []string{header}
	for _, p := range window {
		text := strAny(p.rec["text"])
		if r := []rune(text); len(r) > 300 {
			text = string(r[:300])
		}
		lines = append(lines, fmt.Sprintf("msgid=%d [%s] %s", p.idx, strAny(p.rec["level"]), text))
	}
	return strings.Join(lines, "\n"), nil
}

func (s *Server) getConsole(in consoleGetIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	entries := s.consoleIDs[pid]
	if len(entries) == 0 {
		if _, err := s.listConsole(consoleListIn{PageID: &pid, PageSize: 500}); err != nil {
			return "", err
		}
		entries = s.consoleIDs[pid]
	}
	msgid := in.MsgID
	if msgid == 0 {
		msgid = 1
	}
	if msgid < 1 || msgid > int64(len(entries)) {
		return "", fmt.Errorf("msgid %d out of range, there are %d messages", msgid, len(entries))
	}
	b, _ := json.MarshalIndent(entries[msgid-1], "", "  ")
	text := string(b)
	if r := []rune(text); len(r) > 4000 {
		text = string(r[:4000])
	}
	return text, nil
}

func (s *Server) waitFor(in waitIn) (string, error) {
	if len(in.Text) == 0 {
		return "", errors.New(`text is required, for example ["Checkout"]`)
	}
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	timeoutMs := in.Timeout
	if timeoutMs == 0 {
		timeoutMs = 30000
	}
	needle, _ := json.Marshal(in.Text)
	// textContent, not innerText: innerText needs rendered layout, which a
	// background tab may not have; textContent reads the same words anywhere.
	expr := fmt.Sprintf("(() => { const t = %s; const body = document.body ? document.body.textContent : ''; "+
		"return t.find(s => body.includes(s)) || null; })()", needle)
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	for time.Now().Before(deadline) {
		resAny, err := s.call(map[string]any{"type": "eval", "expression": expr}, 0)
		if err != nil {
			return "", err
		}
		res, _ := resAny.(map[string]any)
		if hit := strAny(res["value"]); hit != "" {
			return fmt.Sprintf("found %q on page %d", hit, pid), nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return "", fmt.Errorf("none of %v appeared within %s ms", in.Text, formatMs(timeoutMs))
}

func formatMs(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func (s *Server) emulate(in emulateIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	applied := []string{}
	profiles := map[string]struct {
		offline           bool
		latency, down, up float64
	}{
		"Offline": {true, 0, 0, 0},
		"Slow 3G": {false, 400, 400 * 1024 / 8, 400 * 1024 / 8},
		"Fast 3G": {false, 150, 1.6 * 1024 * 1024 / 8, 750 * 1024 / 8},
		"Slow 4G": {false, 100, 3 * 1024 * 1024 / 8, 1.5 * 1024 * 1024 / 8},
		"Fast 4G": {false, 20, 40 * 1024 * 1024 / 8, 10 * 1024 * 1024 / 8},
	}
	if ptrStr(in.NetworkConditions) != "" {
		p, has := profiles[*in.NetworkConditions]
		if !has {
			return "", fmt.Errorf("unknown networkConditions %s", *in.NetworkConditions)
		}
		if _, err := s.cdp("Network.emulateNetworkConditions", map[string]any{
			"offline": p.offline, "latency": p.latency,
			"downloadThroughput": p.down, "uploadThroughput": p.up,
		}, 0); err != nil {
			return "", err
		}
		applied = append(applied, "network="+*in.NetworkConditions)
	}
	if in.CPUThrottlingRate != nil {
		if _, err := s.cdp("Emulation.setCPUThrottlingRate", map[string]any{"rate": *in.CPUThrottlingRate}, 0); err != nil {
			return "", err
		}
		applied = append(applied, fmt.Sprintf("cpu=%sx", formatMs(*in.CPUThrottlingRate)))
	}
	if ptrStr(in.Geolocation) != "" {
		latS, lonS, ok := strings.Cut(*in.Geolocation, ",")
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(latS), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(lonS), 64)
		if !ok || err1 != nil || err2 != nil ||
			math.IsNaN(lat) || math.IsInf(lat, 0) ||
			math.IsNaN(lon) || math.IsInf(lon, 0) {
			return "", fmt.Errorf("geolocation must be \"lat,long\": %s", *in.Geolocation)
		}
		if _, err := s.cdp("Emulation.setGeolocationOverride", map[string]any{
			"latitude": lat, "longitude": lon, "accuracy": 1,
		}, 0); err != nil {
			return "", err
		}
		applied = append(applied, "geolocation")
	}
	if ptrStr(in.UserAgent) != "" {
		if _, err := s.cdp("Emulation.setUserAgentOverride", map[string]any{"userAgent": *in.UserAgent}, 0); err != nil {
			return "", err
		}
		applied = append(applied, "userAgent")
	}
	if len(in.ExtraHTTPHeaders) > 0 {
		headers := map[string]any{}
		for k, v := range in.ExtraHTTPHeaders {
			headers[k] = v
		}
		if _, err := s.cdp("Network.setExtraHTTPHeaders", map[string]any{"headers": headers}, 0); err != nil {
			return "", err
		}
		applied = append(applied, "headers")
	}
	media := []any{}
	if ptrStr(in.ColorScheme) != "" {
		media = append(media, map[string]any{"name": "prefers-color-scheme", "value": *in.ColorScheme})
	}
	if ptrStr(in.ForcedColors) != "" {
		media = append(media, map[string]any{"name": "forced-colors", "value": *in.ForcedColors})
	}
	if ptrStr(in.PrefersContrast) != "" {
		media = append(media, map[string]any{"name": "prefers-contrast", "value": *in.PrefersContrast})
	}
	if ptrStr(in.PrefersReducedMotion) != "" {
		media = append(media, map[string]any{"name": "prefers-reduced-motion", "value": *in.PrefersReducedMotion})
	}
	if len(media) > 0 {
		if _, err := s.cdp("Emulation.setEmulatedMedia", map[string]any{"features": media}, 0); err != nil {
			return "", err
		}
		applied = append(applied, "media")
	}
	if ptrStr(in.Viewport) != "" {
		wS, hS, _ := strings.Cut(*in.Viewport, "x")
		w, err1 := strconv.Atoi(strings.TrimSpace(wS))
		h, err2 := strconv.Atoi(strings.TrimSpace(hS))
		if err1 != nil || err2 != nil {
			return "", fmt.Errorf("viewport must be \"WIDTHxHEIGHT\": %s", *in.Viewport)
		}
		if _, err := s.cdp("Emulation.setDeviceMetricsOverride", map[string]any{
			"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false,
		}, 0); err != nil {
			return "", err
		}
		applied = append(applied, "viewport="+*in.Viewport)
	}
	joined := strings.Join(applied, ", ")
	if joined == "" {
		joined = "nothing"
	}
	return fmt.Sprintf("emulated on page %d: %s", pid, joined), nil
}

// uploadRootHint tells agents where a file must be before it can be uploaded.
const uploadRootHint = "File must be in the Handcium file folder."

func (s *Server) dialog(in dialogIn) (string, error) {
	action := in.Action
	if action == "" {
		action = "accept"
	}
	if action != "accept" && action != "dismiss" {
		return "", fmt.Errorf("action must be accept or dismiss, not %q", in.Action)
	}
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	cmd := map[string]any{"type": "dialog", "tabId": s.pages[pid], "accept": action == "accept"}
	if in.PromptText != nil {
		cmd["promptText"] = *in.PromptText
	}
	if _, err := s.call(cmd, 0); err != nil {
		return "", err
	}
	return fmt.Sprintf("dialog on page %d: %s", pid, action), nil
}

func (s *Server) resize(in resizeIn) (string, error) {
	if in.Width < 0 || in.Height < 0 || in.Width > 10000 || in.Height > 10000 || (in.Width == 0) != (in.Height == 0) {
		return "", errors.New("width and height must both be 1 to 10000, or both 0 to restore the page")
	}
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	method, params := "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": in.Width, "height": in.Height, "deviceScaleFactor": 0, "mobile": false,
	}
	if in.Width == 0 {
		method, params = "Emulation.clearDeviceMetricsOverride", nil
	}
	if _, err := s.cdp(method, params, 0); err != nil {
		return "", err
	}
	if in.Width == 0 {
		return fmt.Sprintf("page %d is back to its own size", pid), nil
	}
	return fmt.Sprintf("page %d is now %dx%d", pid, in.Width, in.Height), nil
}

func (s *Server) upload(in uploadIn) (string, error) {
	file, err := s.resolveUploadFile(in.FilePath)
	if err != nil {
		return "", err
	}
	page, node, err := s.useUIDPage(in.PageID, in.UID)
	if err != nil {
		return "", err
	}
	res, err := s.call(map[string]any{
		"type": "upload_file", "tabId": s.pages[page], "backendNodeId": node,
		"snapshotId": s.snapshots[page], "files": []string{file},
	}, 30)
	if err != nil {
		if strings.Contains(err.Error(), "Not allowed") {
			return "", errors.New("the browser refused. Turn on \"Allow access to file URLs\" for Handcium at chrome://extensions, then try again")
		}
		return "", err
	}
	if result, _ := res.(map[string]any); result["uploaded"] != true {
		return "", errors.New("upload unconfirmed")
	}
	return "added " + filepath.Base(file) + " to uid=" + in.UID, nil
}

func (s *Server) cssStyles(in cssIn) (string, error) {
	_, backend, err := s.useUIDPage(in.PageID, in.UID)
	if err != nil {
		return "", err
	}
	if err := s.ensureDOM(); err != nil {
		return "", err
	}
	pushed, err := s.cdp("DOM.pushNodesByBackendIdsToFrontend", map[string]any{"backendNodeIds": []int64{backend}}, 0)
	if err != nil {
		return "", err
	}
	nodeIDs, _ := pushed["nodeIds"].([]any)
	if len(nodeIDs) == 0 {
		return "", errors.New("could not map that element to a DOM node")
	}
	if _, err := s.cdp("CSS.enable", nil, 0); err != nil {
		return "", err
	}
	styles, err := s.cdp("CSS.getMatchedStylesForNode", map[string]any{"nodeId": nodeIDs[0]}, 0)
	if err != nil {
		return "", err
	}
	lines := []string{fmt.Sprintf("## Styles for uid=%s", in.UID)}
	rules, _ := styles["matchedCSSRules"].([]any)
	if len(rules) > 20 {
		rules = rules[:20]
	}
	for _, rAny := range rules {
		rule, _ := rAny.(map[string]any)
		r, _ := rule["rule"].(map[string]any)
		selList, _ := r["selectorList"].(map[string]any)
		selector := strAny(selList["text"])
		if selector == "" {
			selector = "?"
		}
		lines = append(lines, "\n"+selector+" {")
		style, _ := r["style"].(map[string]any)
		props, _ := style["cssProperties"].([]any)
		if len(props) > 25 {
			props = props[:25]
		}
		for _, pAny := range props {
			p, _ := pAny.(map[string]any)
			if strAny(p["value"]) != "" {
				lines = append(lines, fmt.Sprintf("  %s: %s;", strAny(p["name"]), strAny(p["value"])))
			}
		}
		lines = append(lines, "}")
	}
	if len(lines) == 1 {
		lines = append(lines, "(no matched rules reported)")
	}
	return strings.Join(lines, "\n"), nil
}
