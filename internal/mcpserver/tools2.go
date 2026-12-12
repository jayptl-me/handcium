package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerRest adds the network, console, dialog, emulation and dia_* tools.
func (s *Server) registerRest(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "list_network_requests", Description: "List the network requests a page has made since you attached."},
		func(_ context.Context, _ *mcp.CallToolRequest, in netListIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.listNetwork(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_network_request", Description: "Show one captured request with headers and response body."},
		func(_ context.Context, _ *mcp.CallToolRequest, in netGetIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.getNetwork(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_console_messages", Description: "List console messages and JavaScript errors."},
		func(_ context.Context, _ *mcp.CallToolRequest, in consoleListIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.listConsole(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_console_message", Description: "Show one console message in full."},
		func(_ context.Context, _ *mcp.CallToolRequest, in consoleGetIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.getConsole(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "handle_dialog", Description: "Answer a JavaScript dialog that is blocking the page."},
		func(_ context.Context, _ *mcp.CallToolRequest, in dialogIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, err := s.usePage(in.PageID); err != nil {
				return nil, nil, err
			}
			action := in.Action
			if action == "" {
				action = "accept"
			}
			params := map[string]any{"type": "dialog", "accept": action == "accept"}
			if in.PromptText != nil {
				params["promptText"] = *in.PromptText
			}
			if _, err := s.call(params, 20); err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("dialog %sed", action)), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "wait_for", Description: "Wait until any of the given strings appears on the page."},
		func(_ context.Context, _ *mcp.CallToolRequest, in waitIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.waitFor(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "emulate", Description: "Emulate device and network conditions."},
		func(_ context.Context, _ *mcp.CallToolRequest, in emulateIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.emulate(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "resize_page", Description: "Set the page viewport size.\n\nDia rejects window resizing, so this emulates device metrics instead."},
		func(_ context.Context, _ *mcp.CallToolRequest, in resizeIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pid, err := s.usePage(in.PageID)
			if err != nil {
				return nil, nil, err
			}
			w, h := in.Width, in.Height
			if w == 0 {
				w = 1280
			}
			if h == 0 {
				h = 800
			}
			if _, err := s.cdp("Emulation.setDeviceMetricsOverride", map[string]any{
				"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false,
			}, 0); err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("page %d viewport is now %dx%d", pid, w, h)), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_css_styles", Description: "Show the CSS rules that apply to an element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in cssIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.cssStyles(in)
			if err != nil {
				return nil, nil, err
			}
			return textResult(out), nil, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "upload_file", Description: "Attach a local file to a file input element."},
		func(_ context.Context, _ *mcp.CallToolRequest, in uploadIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, err := s.usePage(in.PageID); err != nil {
				return nil, nil, err
			}
			if in.FilePath == "" {
				return nil, nil, fmt.Errorf("file not found: %s", in.FilePath)
			}
			if _, err := os.Stat(in.FilePath); err != nil {
				return nil, nil, fmt.Errorf("file not found: %s", in.FilePath)
			}
			backend, err := s.uidNode(in.UID)
			if err != nil {
				return nil, nil, err
			}
			if _, err := s.call(map[string]any{
				"type":          "upload_file",
				"files":         []string{in.FilePath},
				"backendNodeId": backend,
			}, 0); err != nil {
				return nil, nil, err
			}
			return textResult(fmt.Sprintf("attached %s to uid=%s", in.FilePath, in.UID)), nil, nil
		})

	// Tools Dia cannot support, kept so the surface matches chrome-devtools-mcp.
	unsupportedTools := []struct{ name, desc, why, alt string }{
		{"lighthouse_audit", "Run a Lighthouse audit. Not available on Dia.",
			"Lighthouse needs to drive its own browser instance, which Dia cannot offer.",
			"chrome-devtools-mcp with Chrome, or `npx lighthouse` against the URL"},
		{"performance_start_trace", "Start a performance trace. Not available on Dia.",
			"Trace collection needs the browser-level Tracing domain, which the extension cannot reach.",
			"dia_cdp or DevTools open on that tab"},
		{"performance_stop_trace", "Stop a performance trace. Not available on Dia.",
			"No trace can be started without the Tracing domain.",
			"dia_cdp or DevTools open on that tab"},
		{"performance_analyze_insight", "Explain one performance insight. Not available on Dia.",
			"There is no trace to analyse when driving Dia.",
			"the Chrome DevTools Performance panel"},
		{"screencast_start", "Record the page as video. Not available on Dia.",
			"Frame streaming needs continuous events from the tab beyond the extension bridge.",
			"dia_screenshot in a loop, or QuickTime screen recording"},
		{"screencast_stop", "Stop a screencast. Not available on Dia.",
			"No screencast can be started.", "dia_screenshot"},
		{"take_heapsnapshot", "Capture a JS heap snapshot. Not available on Dia.",
			"The heap profiler streams chunks over browser-level events the bridge does not carry (it also fails on Dia when using chrome-devtools-mcp directly).",
			"the Chrome DevTools Memory panel"},
	}
	for _, u := range unsupportedTools {
		u := u
		mcp.AddTool(srv, &mcp.Tool{Name: u.name, Description: u.desc},
			func(_ context.Context, _ *mcp.CallToolRequest, _ unsupportedIn) (*mcp.CallToolResult, any, error) {
				return nil, nil, unsupported(u.name, u.why, u.alt)
			})
	}

	// Extras beyond the chrome-devtools-mcp surface.
	mcp.AddTool(srv, &mcp.Tool{Name: "dia_status", Description: "Diagnostics: attachment state, buffered traffic, page id map.\n\nNot part of chrome-devtools-mcp; useful when something looks wrong."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			resAny, err := s.call(map[string]any{"type": "status"}, 20)
			if err != nil {
				return nil, nil, err
			}
			pages, err := s.refreshPages()
			if err != nil {
				return nil, nil, err
			}
			var attached any
			if s.attachedTab != nil {
				attached = *s.attachedTab
			}
			var selected any
			if s.current != nil {
				selected = *s.current
			}
			out := map[string]any{
				"attached_tab":  attached,
				"selected_page": selected,
				"pages":         pages,
				"bridge":        resAny,
			}
			return nil, out, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "dia_detach", Description: "Detach from the page and clear the debug banner.\n\nNot part of chrome-devtools-mcp. Call it when you are done so the user can open DevTools on that tab again."},
		s.textTool(func() (string, error) {
			s.attachedTab = nil
			s.current = nil
			s.uids = map[string]int64{}
			_, err := s.call(map[string]any{"type": "detach"}, 20)
			if err != nil {
				return "", err
			}
			return "detached", nil
		}))

	mcp.AddTool(srv, &mcp.Tool{Name: "dia_dom", Description: "Drive a tab WITHOUT the debugger, for tabs where attach fails (WhatsApp Web, or any tab another extension's frame is in). Runs the extension's dom_<action> command."},
		func(_ context.Context, _ *mcp.CallToolRequest, in domIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.domAction(in)
			if err != nil {
				return nil, nil, err
			}
			return nil, out, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "dia_claim", Description: "Take a page of this session's own, and own it until `dia_release`.\n\nWith `tab_id`, attach to that tab. It must already be one of ours (`dia_list_tabs` marks ours `ours: true`): the extension refuses a tab this server did not open, and nothing here sends `force`. Without `tab_id`, the extension opens a tab - on `url`, or on its own blank shell - inside the session's window, attaches to it, and hands back where it landed.\n\nCall it at the start of the work, and `dia_close_session` at the end: a page claimed and never released outlives the session that opened it."},
		func(_ context.Context, _ *mcp.CallToolRequest, in claimIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.claim(in)
			if err != nil {
				return nil, nil, err
			}
			return nil, out, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "dia_release", Description: "Give back every page this session opened, and the window it borrowed.\n\nOnly the caller's own tabs close: every command carries this process's agent id (stamped in `_bridge`), and the extension looks the tabs up by it (`extension/owners.js`). Another session's tab and a tab no one claimed are left alone.\n\n`unattributed` names owned tabs this call could not close because no live owner holds them - normally a leftover of a worker restart. It is returned whenever it is non-empty, including on a refused window, so a session never reads `closed: []` as \"nothing of mine is open\" while its tabs are still there.\n\n`include_recovered=True` also closes the tabs a worker restart re-owned under the reserved `recovered` id. It is opt-in and explicit: the default release never closes such a tab, and no setting of this flag reaches another live agent's tab. Only pass it when those leftovers in the shared window are the ones you mean to clear.\n\nThe window is named too, and only one this session borrowed. Call it when the work is done. Twice is harmless - the second call closes nothing and says so - and a session that claimed nothing releases nothing without raising."},
		func(_ context.Context, _ *mcp.CallToolRequest, in releaseIn) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			out, err := s.release(in.IncludeRecovered)
			if err != nil {
				return nil, nil, err
			}
			return nil, out, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "dia_close_session", Description: "End the session's page hands: release its tabs, then detach. Call it last.\n\nIt closes only the tabs this process opened - another session's tabs are never touched, because the agent id travels with every command - and then detaches so the user can open DevTools on the tab again. What was closed is returned. The reply is the release answer itself, so the caller also sees `windowRemoved`, any refusal reason (`why`, `sharedWith`) and `unattributed` leftovers it could not close."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			released, err := s.release(false)
			if err != nil {
				return nil, nil, err
			}
			if _, err := s.callDetachLocked(); err != nil {
				return nil, nil, err
			}
			released["detached"] = "detached"
			return nil, released, nil
		})

	mcp.AddTool(srv, &mcp.Tool{Name: "dia_cdp", Description: "Send an allowlisted tab-scoped CDP command to the selected page.\n\nNot part of chrome-devtools-mcp. Escape hatch for allowlisted tab-scoped methods the tools above do not cover."},
		func(_ context.Context, _ *mcp.CallToolRequest, in cdpIn) (*mcp.CallToolResult, any, error) {
			if err := cdpMethodRefusal(in.Method); err != nil {
				return nil, nil, err
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, err := s.usePage(nil); err != nil {
				return nil, nil, err
			}
			params := in.Params
			if params == nil {
				params = map[string]any{}
			}
			res, err := s.cdp(in.Method, params, 0)
			if err != nil {
				return nil, nil, err
			}
			return nil, res, nil
		})
}

// allowedCDPMethods mirrors ALLOWED_CDP_METHODS in extension/cdp-guard.js.
// Never add Storage.*, Browser.*, Target.*, Fetch.*, Network.getAllCookies,
// Network.clearBrowserCookies, or DOM.setFileInputFiles here.
var allowedCDPMethods = map[string]bool{
	"CSS.enable":                         true,
	"CSS.getMatchedStylesForNode":        true,
	"DOM.getBoxModel":                    true,
	"DOM.getDocument":                    true,
	"DOM.pushNodesByBackendIdsToFrontend": true,
	"DOM.resolveNode":                    true,
	"Emulation.setCPUThrottlingRate":     true,
	"Emulation.setDeviceMetricsOverride": true,
	"Emulation.setEmulatedMedia":         true,
	"Emulation.setGeolocationOverride":   true,
	"Emulation.setUserAgentOverride":     true,
	"Input.dispatchKeyEvent":             true,
	"Input.dispatchMouseEvent":           true,
	"Input.insertText":                   true,
	"Network.emulateNetworkConditions":   true,
	"Network.setExtraHTTPHeaders":        true,
	"Page.bringToFront":                  true,
	"Page.captureScreenshot":             true,
	"Page.reload":                        true,
	"Runtime.callFunctionOn":             true,
}

func cdpMethodRefusal(method string) error {
	if allowedCDPMethods[method] {
		return nil
	}
	return fmt.Errorf("CDP method %q is not allowed; only allowlisted tab-scoped methods may be called via dia_cdp", method)
}

type netListIn struct {
	PageID   *int64   `json:"pageId,omitempty" jsonschema:"Page to read"`
	PageSize int64    `json:"pageSize,omitempty" jsonschema:"Requests per page"`
	PageIdx  int64    `json:"pageIdx,omitempty" jsonschema:"Zero-based page number"`
	Types    []string `json:"types,omitempty" jsonschema:"Only these resource types, for example [\"xhr\", \"fetch\", \"document\"]"`
}

type netGetIn struct {
	PageID *int64 `json:"pageId,omitempty" jsonschema:"Page the request belongs to"`
	ReqID  *int64 `json:"reqid,omitempty" jsonschema:"reqid from list_network_requests. Omit for the most recent request"`
}

type consoleListIn struct {
	PageID   *int64   `json:"pageId,omitempty" jsonschema:"Page to read"`
	PageSize int64    `json:"pageSize,omitempty" jsonschema:"Messages per page"`
	PageIdx  int64    `json:"pageIdx,omitempty" jsonschema:"Zero-based page number"`
	Types    []string `json:"types,omitempty" jsonschema:"Only these levels, for example [\"error\", \"warning\"]"`
}

type consoleGetIn struct {
	PageID *int64 `json:"pageId,omitempty" jsonschema:"Page the message belongs to"`
	MsgID  int64  `json:"msgid,omitempty" jsonschema:"msgid from list_console_messages"`
}

type dialogIn struct {
	PageID     *int64  `json:"pageId,omitempty" jsonschema:"Page with the dialog"`
	Action     string  `json:"action,omitempty" jsonschema:"accept or dismiss"`
	PromptText *string `json:"promptText,omitempty" jsonschema:"Text for a prompt dialog"`
}

type waitIn struct {
	PageID  *int64   `json:"pageId,omitempty" jsonschema:"Page to watch"`
	Text    []string `json:"text,omitempty" jsonschema:"Strings to look for"`
	Timeout float64  `json:"timeout,omitempty" jsonschema:"Milliseconds to wait"`
}

type emulateIn struct {
	PageID               *int64            `json:"pageId,omitempty" jsonschema:"Page to emulate on"`
	NetworkConditions    *string           `json:"networkConditions,omitempty" jsonschema:"Preset throttling profile: Offline, Slow 3G, Fast 3G, Slow 4G or Fast 4G"`
	CPUThrottlingRate    *float64          `json:"cpuThrottlingRate,omitempty" jsonschema:"CPU slowdown factor, 1 is off"`
	Geolocation          *string           `json:"geolocation,omitempty" jsonschema:"\"lat,long\" to fake"`
	UserAgent            *string           `json:"userAgent,omitempty" jsonschema:"User agent string to report"`
	ColorScheme          *string           `json:"colorScheme,omitempty" jsonschema:"Force dark or light mode"`
	ForcedColors         *string           `json:"forcedColors,omitempty" jsonschema:"Force high contrast"`
	PrefersContrast      *string           `json:"prefersContrast,omitempty" jsonschema:"Contrast media feature"`
	PrefersReducedMotion *string           `json:"prefersReducedMotion,omitempty" jsonschema:"Reduced motion media feature"`
	Viewport             *string           `json:"viewport,omitempty" jsonschema:"\"WIDTHxHEIGHT\", for example 390x844"`
	ExtraHTTPHeaders     map[string]string `json:"extraHttpHeaders,omitempty" jsonschema:"Extra headers for requests from this page"`
}

type resizeIn struct {
	PageID *int64 `json:"pageId,omitempty" jsonschema:"Page to resize"`
	Width  int64  `json:"width,omitempty" jsonschema:"Viewport width in CSS pixels"`
	Height int64  `json:"height,omitempty" jsonschema:"Viewport height in CSS pixels"`
}

type cssIn struct {
	PageID *int64 `json:"pageId,omitempty" jsonschema:"Page holding the element"`
	UID    string `json:"uid,omitempty" jsonschema:"Element uid from take_snapshot"`
}

type uploadIn struct {
	PageID   *int64 `json:"pageId,omitempty" jsonschema:"Page holding the input"`
	UID      string `json:"uid,omitempty" jsonschema:"Element uid of the file input"`
	FilePath string `json:"filePath,omitempty" jsonschema:"Absolute path to the file on this machine"`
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
	TabID   int64          `json:"tab_id" jsonschema:"The tab to drive (from dia_list_tabs / list_pages)"`
	Args    map[string]any `json:"args,omitempty" jsonschema:"The action's arguments"`
	Timeout float64        `json:"timeout,omitempty" jsonschema:"Seconds to wait for the answer"`
}

type claimIn struct {
	TabID *int64  `json:"tab_id,omitempty" jsonschema:"An existing tab of ours to attach to"`
	URL   *string `json:"url,omitempty" jsonschema:"Page to open when no tab_id is given"`
}

type releaseIn struct {
	IncludeRecovered bool `json:"include_recovered,omitempty" jsonschema:"Also close tabs a worker restart re-owned under the recovered id"`
}

type cdpIn struct {
	Method string         `json:"method" jsonschema:"CDP method, for example Page.bringToFront"`
	Params map[string]any `json:"params,omitempty" jsonschema:"Parameters for the method"`
}

var domActions = []string{"read", "click", "fill", "key", "scroll", "collect", "open_chat", "search", "type", "send"}

func (s *Server) domAction(in domIn) (any, error) {
	valid := false
	for _, a := range domActions {
		if a == in.Action {
			valid = true
		}
	}
	if !valid {
		return nil, fmt.Errorf("action must be one of %s", strings.Join(domActions, ", "))
	}
	cmd := map[string]any{}
	for k, v := range in.Args {
		switch k {
		case "type", "tabId", "agent", "force", "includeRecovered":
			continue
		}
		cmd[k] = v
	}
	cmd["type"] = "dom_" + in.Action
	cmd["tabId"] = in.TabID
	timeout := in.Timeout
	if timeout == 0 {
		timeout = 60
	}
	if in.Action == "collect" {
		timeout = maxF([]float64{timeout, num(cmd["budget"], 40, 5, 240) + 25})
	} else if in.Action == "scroll" {
		steps := num(cmd["steps"], 1, 1, 50)
		wait := 600.0
		if _, has := cmd["waitMs"]; has {
			wait = num(cmd["waitMs"], 600, 0, 5000)
		}
		timeout = maxF([]float64{timeout, steps*wait/1000 + 25})
	}
	return s.call(cmd, timeout)
}

func (s *Server) claim(in claimIn) (map[string]any, error) {
	var landed int64
	var windowID any
	if in.TabID != nil {
		// Attach only. The refusal at extension/background.js is the security
		// property that keeps an agent out of Jay's other windows; a claim
		// never routes around it.
		if _, err := s.call(map[string]any{"type": "attach", "tabId": *in.TabID}, 30); err != nil {
			return nil, err
		}
		landed = *in.TabID
		tabs, err := s.listTabs()
		if err != nil {
			return nil, err
		}
		for _, t := range tabs {
			if intVal(t["tabId"]) == landed {
				windowID = t["windowId"]
				break
			}
		}
	} else {
		sharedAny, err := s.call(map[string]any{"type": "ensure_window"}, 30)
		if err != nil {
			return nil, err
		}
		cmd := map[string]any{"type": "claim", "active": false}
		if shared, ok := sharedAny.(map[string]any); ok && shared["windowId"] != nil {
			cmd["windowId"] = intVal(shared["windowId"])
		}
		if ptrStr(in.URL) != "" {
			cmd["url"] = *in.URL
		}
		openedAny, err := s.call(cmd, 30)
		if err != nil {
			return nil, err
		}
		opened, _ := openedAny.(map[string]any)
		landed = intVal(opened["tabId"])
		if landed == 0 {
			return nil, errors.New("the extension opened no tab and named none; call dia_list_tabs")
		}
		windowID = opened["windowId"]
		if windowID != nil {
			w := intVal(windowID)
			s.window = &w
		}
	}
	s.attachedTab = &landed
	return map[string]any{"tabId": landed, "windowId": windowID}, nil
}

func (s *Server) release(includeRecovered bool) (map[string]any, error) {
	s.attachedTab = nil
	s.current = nil
	s.uids = map[string]int64{}
	borrowed := s.window
	cmd := map[string]any{"type": "release"}
	if includeRecovered {
		cmd["includeRecovered"] = true
	}
	if borrowed != nil {
		cmd["windowId"] = *borrowed
	}
	resAny, err := s.call(cmd, 30)
	if err != nil {
		return nil, err
	}
	res, _ := resAny.(map[string]any)
	out := map[string]any{"closed": intList(res["closed"])}
	if unattributed := intList(res["unattributed"]); len(unattributed) > 0 {
		out["unattributed"] = unattributed
	}
	if borrowed != nil {
		shared := intList(res["sharedWith"])
		out["windowRemoved"] = res["windowRemoved"]
		if strAny(res["why"]) != "" {
			out["why"] = strAny(res["why"])
		}
		if len(shared) > 0 {
			out["sharedWith"] = shared
		}
		// Another agent is still in it: the claim stays, and so does our memory
		// of it. Any other answer means we gave it up.
		if truthy(res["windowRemoved"]) || len(shared) == 0 {
			s.window = nil
		}
	}
	return out, nil
}

func (s *Server) callDetachLocked() (string, error) {
	s.attachedTab = nil
	s.current = nil
	s.uids = map[string]int64{}
	if _, err := s.call(map[string]any{"type": "detach"}, 20); err != nil {
		return "", err
	}
	return "detached", nil
}

func intList(v any) []int64 {
	arr, _ := v.([]any)
	out := make([]int64, 0, len(arr))
	for _, x := range arr {
		out = append(out, intVal(x))
	}
	return out
}

func (s *Server) listNetwork(in netListIn) (string, error) {
	pid, err := s.usePage(in.PageID)
	if err != nil {
		return "", err
	}
	resAny, err := s.call(map[string]any{"type": "network", "limit": 500}, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	allReqs, _ := res["requests"].([]any)
	ids := make([]string, len(allReqs))
	for i, r := range allReqs {
		if m, ok := r.(map[string]any); ok {
			ids[i] = strAny(m["requestId"])
		}
	}
	s.netIDs[pid] = ids
	type pair struct {
		idx int64
		rec map[string]any
	}
	indexed := []pair{}
	for i, r := range allReqs {
		if m, ok := r.(map[string]any); ok {
			indexed = append(indexed, pair{int64(i + 1), m})
		}
	}
	if len(in.Types) > 0 {
		wanted := map[string]bool{}
		for _, t := range in.Types {
			wanted[strings.ToLower(t)] = true
		}
		filtered := []pair{}
		for _, p := range indexed {
			if wanted[strings.ToLower(strAny(p.rec["type"]))] {
				filtered = append(filtered, p)
			}
		}
		indexed = filtered
	}
	if len(indexed) == 0 {
		return "## Network requests\n(none captured yet; reload the page after attaching)", nil
	}
	pageSize := in.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	pageIdx := in.PageIdx
	if pageIdx < 0 {
		pageIdx = 0
	}
	var start int64
	var window []pair
	if pageIdx <= (int64(len(indexed))-1)/pageSize {
		start = pageIdx * pageSize
		end := int64(len(indexed))
		if end-start > pageSize {
			end = start + pageSize
		}
		window = indexed[start:end]
	}
	var header string
	if len(window) == 0 {
		header = fmt.Sprintf("## Network requests (showing 0 of %d)", len(indexed))
	} else {
		header = fmt.Sprintf("## Network requests (showing %d-%d of %d)", start+1, start+int64(len(window)), len(indexed))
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
	resAny, err := s.call(map[string]any{"type": "network", "limit": 500}, 0)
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
	if bodyAny, err := s.call(map[string]any{"type": "body", "requestId": requestID, "max": 4000}, 0); err == nil {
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
	resAny, err := s.call(map[string]any{"type": "console", "limit": 500}, 0)
	if err != nil {
		return "", err
	}
	res, _ := resAny.(map[string]any)
	entriesAny, _ := res["entries"].([]any)
	entries := []map[string]any{}
	for _, e := range entriesAny {
		if m, ok := e.(map[string]any); ok {
			entries = append(entries, m)
		}
	}
	s.consoleIDs[pid] = entries
	type pair struct {
		idx   int64
		entry map[string]any
	}
	indexed := []pair{}
	for i, e := range entries {
		indexed = append(indexed, pair{int64(i + 1), e})
	}
	if len(in.Types) > 0 {
		wanted := map[string]bool{}
		for _, t := range in.Types {
			wanted[strings.ToLower(t)] = true
		}
		filtered := []pair{}
		for _, p := range indexed {
			if wanted[strings.ToLower(strAny(p.entry["level"]))] {
				filtered = append(filtered, p)
			}
		}
		indexed = filtered
	}
	if len(indexed) == 0 {
		return "## Console messages\n(none)", nil
	}
	pageSize := in.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	pageIdx := in.PageIdx
	if pageIdx < 0 {
		pageIdx = 0
	}
	var start int64
	var window []pair
	if pageIdx <= (int64(len(indexed))-1)/pageSize {
		start = pageIdx * pageSize
		end := int64(len(indexed))
		if end-start > pageSize {
			end = start + pageSize
		}
		window = indexed[start:end]
	}
	var header string
	if len(window) == 0 {
		header = fmt.Sprintf("## Console messages (showing 0 of %d)", len(indexed))
	} else {
		header = fmt.Sprintf("## Console messages (showing %d-%d of %d)", start+1, start+int64(len(window)), len(indexed))
	}
	lines := []string{header}
	for _, p := range window {
		text := strAny(p.entry["text"])
		if r := []rune(text); len(r) > 300 {
			text = string(r[:300])
		}
		lines = append(lines, fmt.Sprintf("msgid=%d [%s] %s", p.idx, strAny(p.entry["level"]), text))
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

func (s *Server) cssStyles(in cssIn) (string, error) {
	if _, err := s.usePage(in.PageID); err != nil {
		return "", err
	}
	backend, err := s.uidNode(in.UID)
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
