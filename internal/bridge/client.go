package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

// Poster sends one JSON payload to a bridge path and returns the decoded
// answer. It is the injectable inside Call so the retry rule is testable
// without a server.
type Poster func(path string, payload map[string]any, timeout time.Duration) map[string]any

// Post sends payload to path with the bridge token and no proxy. A refusal
// body (409/403) is returned as the answer, with ok/error filled in when the
// bridge left them out: throwing the body away would turn "wait until
// inflight 0" into an error the caller cannot act on.
func (s *Server) Post(path string, payload map[string]any, timeout time.Duration) map[string]any {
	body := marshalJSON(payload)
	url := strings.TrimRight(s.cfg.BaseURL, "/") + path
	if path == lease.ScopedPath {
		endpoint, err := lease.ScopedURL(s.cfg.BaseURL)
		if err != nil {
			return scopedFailure(err.Error())
		}
		url = endpoint
	}
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	req.Header.Set("content-type", "application/json")
	bridgecommand.SetTokenHeader(req, s.cfg.Token)
	client := *s.httpClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	defer resp.Body.Close()
	if path == lease.ScopedPath && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed) {
		return scopedFailure("bridge does not support scoped commands")
	}
	data, readErr := io.ReadAll(resp.Body)
	var m map[string]any
	var unmarshalErr error
	if readErr == nil && len(bytes.TrimSpace(data)) > 0 {
		unmarshalErr = json.Unmarshal(data, &m)
		if unmarshalErr != nil {
			m = nil
		}
	}
	if resp.StatusCode != http.StatusOK {
		if m == nil {
			m = map[string]any{}
		}
		m["ok"] = false
		if _, ok := m["error"]; !ok {
			m["error"] = fmt.Sprintf("bridge refused the request (HTTP %d)", resp.StatusCode)
		}
		return m
	}
	if readErr != nil {
		return map[string]any{"ok": false, "error": readErr.Error()}
	}
	if unmarshalErr != nil {
		return map[string]any{"ok": false, "error": unmarshalErr.Error()}
	}
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// Call sends one command, with one legacy-only re-send: a command the bridge
// proves never started (started:false, withdrawn:true on a timeout) goes
// again exactly once, as a new command with a fresh id. A command that may
// have run is never sent again.
func Call(post Poster, cmd map[string]any, timeout time.Duration) map[string]any {
	if _, named := cmd["agent"]; named || needsScopedWire(cmd) {
		owner, _ := cmd["agent"].(string)
		if !lease.ValidOwner(owner) || cmd["type"] == "batch" || cmd["type"] == lease.ScopedProtocol {
			return scopedFailure("a single scoped command with a live owner is required")
		}
		res := post(lease.ScopedPath, map[string]any{
			"cmd": lease.ScopedCommand(cmd), "timeout": timeout.Seconds(),
		}, timeout+10*time.Second)
		if res["scopedProtocol"] != lease.ScopedProtocol {
			// A bridge refusal (403 token/host/origin, 409 reload) is written
			// without a scopedProtocol, so read its own sentence before the
			// receipt check replaces the reason a person needs.
			if said := bridgecommand.UnconfirmedRefusal(res); said != "" {
				return map[string]any{"ok": false, "code": "ERR_SCOPED_UNCONFIRMED", "error": said}
			}
			return map[string]any{"ok": false, "code": "ERR_SCOPED_UNCONFIRMED",
				"error": "missing scoped command receipt; do not replay"}
		}
		if res["ok"] == true {
			result, ok := res["result"].(map[string]any)
			_, list := res["result"].([]any)
			if (!ok && !(list && cmd["type"] == "list_tabs")) || res["error"] != nil || res["code"] != nil {
				return map[string]any{"ok": false, "code": "ERR_SCOPED_UNCONFIRMED",
					"error": "ambiguous scoped command receipt; do not replay"}
			}
			if cmd["type"] == "release" || cmd["type"] == "detach" {
				if !cleanupComplete(asString(cmd["type"]), result) {
					res["ok"], res["error"] = false, "scoped cleanup incomplete or unconfirmed"
				}
			}
		}
		return res // no retries or downgrade on this wire
	}
	payload := map[string]any{"cmd": cmd, "timeout": timeout.Seconds()}
	res := post("/request", payload, timeout+10*time.Second)
	if bridgecommand.NeverStarted(res) {
		res = post("/request", payload, timeout+10*time.Second)
	}
	return res
}

func truthy(v any) bool { return sysutil.StrictBool(v) }

// Call sends cmd through this server's Poster (or its real Post).
func (s *Server) Call(cmd map[string]any, timeout time.Duration) map[string]any {
	post := s.cfg.Poster
	if post == nil {
		post = s.Post
	}
	return Call(post, cmd, timeout)
}

const usage = `Dia Live Bridge — local half.

One process, two roles:
  * serves the extension: GET /cmd (long-poll for work), POST /result, POST /report
  * serves callers/agents: POST /request (send a command, block for its result)

Run it in the background, then drive it:
    bridge serve
    bridge cmd list_tabs
    bridge cmd eval '{"expression": "document.title"}'
    bridge shot /tmp/shot.png

Commands understood by the extension: status, list_tabs, attach, detach, eval, cdp,
navigate, snapshot, click, fill, network, body, console, shot.
Named commands and cleanup require a scoped worker and a live agent.
Only unscoped non-cleanup operations retain legacy compatibility.

Every command path requires the x-bridge-token header matching .bridge-token.
No CORS headers are sent.`

func indentJSON(v any) string {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return "{}"
	}
	return string(data)
}

func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Main is the bridge CLI: serve | cmd <type> [json] | shot [file] | eval <expr>.
// It fails closed on a missing token before anything else, like the Python
// import-time load did. Exit codes: 0 ok, 1 command/token failure, 2 usage.
func Main(args []string, cfg Config, stdout, stderr io.Writer) int {
	out := stdout
	if out == nil {
		out = os.Stdout
	}
	errW := stderr
	if errW == nil {
		errW = os.Stderr
	}
	if cfg.Out == nil {
		cfg.Out = out
	}
	tok, path, err := resolveToken(cfg)
	if err != nil {
		fmt.Fprintln(errW, err)
		return 1
	}
	cfg.Token = tok
	cfg.TokenPath = path
	cfg = cfg.withDefaults()
	srv := &Server{cfg: cfg}

	if len(args) < 2 || args[1] == "-h" || args[1] == "--help" || args[1] == "help" {
		fmt.Fprintln(out, usage)
		return 0
	}
	mode := args[1]
	switch mode {
	case "serve":
		full, nerr := New(cfg)
		if nerr != nil {
			fmt.Fprintln(errW, nerr)
			return 1
		}
		if serr := full.Serve(); serr != nil {
			return 1
		}
		return 0
	case "cmd":
		if len(args) < 3 {
			fmt.Fprintln(out, "usage: bridge cmd <type> [json-args]")
			return 2
		}
		cmd := map[string]any{"type": args[2]}
		if len(args) > 3 {
			var extra map[string]any
			if err := json.Unmarshal([]byte(args[3]), &extra); err != nil {
				fmt.Fprintln(out, err.Error())
				return 1
			}
			for k, v := range extra {
				cmd[k] = v
			}
		}
		res := srv.Call(cmd, cfg.CallWait)
		fmt.Fprintln(out, truncate(indentJSON(res), 6000))
		if sysutil.StrictBool(res["ok"]) {
			return 0
		}
		return 1
	case "shot":
		name := "shot.png"
		if len(args) > 2 {
			name = args[2]
		}
		ext := strings.TrimPrefix(filepath.Ext(name), ".")
		if ext == "" {
			ext = "png"
		}
		res := srv.Call(map[string]any{"type": "shot", "format": ext}, cfg.CallWait)
		if !sysutil.StrictBool(res["ok"]) {
			fmt.Fprintln(out, string(marshalJSON(res)))
			return 1
		}
		b64 := ""
		if result, ok := res["result"].(map[string]any); ok {
			b64 = asString(result["base64"])
		}
		if strings.TrimSpace(b64) == "" {
			fmt.Fprintln(out, string(marshalJSON(res)))
			return 1
		}
		raw, derr := base64.StdEncoding.DecodeString(b64)
		if derr != nil {
			raw, derr = base64.RawStdEncoding.DecodeString(b64)
		}
		if derr != nil {
			fmt.Fprintln(out, string(marshalJSON(res)))
			return 1
		}
		if werr := os.WriteFile(name, raw, 0o644); werr != nil {
			fmt.Fprintln(errW, werr)
			return 1
		}
		fmt.Fprintf(out, "saved %s (%d bytes)\n", name, len(raw))
		return 0
	case "eval":
		if len(args) < 3 {
			fmt.Fprintln(out, "usage: bridge eval <expression>")
			return 2
		}
		res := srv.Call(map[string]any{"type": "eval", "expression": args[2]}, cfg.CallWait)
		v := res["result"]
		if v == nil {
			v = res
		}
		fmt.Fprintln(out, truncate(indentJSON(v), 6000))
		if sysutil.StrictBool(res["ok"]) {
			return 0
		}
		return 1
	default:
		fmt.Fprintf(out, "unknown mode: %s\n", mode)
		return 2
	}
}
