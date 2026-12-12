// Wiring adapters between the ported packages. The Python modules talked to
// each other through loose duck typing; Go needs these explicit seams.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jayptl-me/handcium/handcium/agent"
	"github.com/jayptl-me/handcium/handcium/core"
	"github.com/jayptl-me/handcium/handcium/loop"
	"github.com/jayptl-me/handcium/handcium/mcpclient"
	"github.com/jayptl-me/handcium/handcium/models"
	"github.com/jayptl-me/handcium/handcium/tabdriver"
	"github.com/jayptl-me/handcium/handcium/turn"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

func init() {
	turn.Pacer = pacerAdapter{}
	turn.Stuck = stuckAdapter{}
	turn.BridgePollers = func() *int {
		h := tabdriver.Health()
		m, ok := h.(map[string]any)
		if !ok {
			return nil
		}
		n, ok := tabdriver.Count(m["pollers"])
		if !ok {
			return nil
		}
		return &n
	}
	turn.BridgeAsleepNote = func() string {
		switch tabdriver.HealthState(tabdriver.Health()) {
		case "unreadable":
			return turn.SquatterNote
		default:
			return ""
		}
	}
}

type pacerAdapter struct{}

func (pacerAdapter) Blocked(siteID string) string { return core.Blocked(siteID) }
func (pacerAdapter) Record(kind, siteID string)   { _ = core.Record(kind, siteID) }
func (pacerAdapter) NoteLimit(text, siteID string) bool {
	_, hit := core.NoteLimit(text, siteID)
	return hit
}

type stuckAdapter struct{}

func (stuckAdapter) Note(session, what string, ok bool, detail string) {
	_ = core.Note(session, what, ok, detail)
}
func (stuckAdapter) GiveUp(session, why string) { _ = core.GiveUp(session, why) }
func (stuckAdapter) Clear(session string)       { core.Clear(session) }

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var unavail *tabdriver.BridgeUnavailable
	if errors.As(err, &unavail) {
		return fmt.Errorf("%w: %s", turn.ErrBridgeUnavailable, unavail.Msg)
	}
	var closed *tabdriver.TabClosed
	if errors.As(err, &closed) {
		return fmt.Errorf("%w: %s", turn.ErrTabClosed, closed.Msg)
	}
	return err
}

func toInt(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	default:
		return 0
	}
}

// tabWrap adapts tabdriver.Tab to turn.Tab.
type tabWrap struct{ t *tabdriver.Tab }

func (w *tabWrap) ID() int { return w.t.ID }

func (w *tabWrap) Eval(ctx context.Context, script string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	v, err := w.t.JS(script)
	if err != nil {
		return "", mapErr(err)
	}
	if s, ok := v.(string); ok {
		return s, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (w *tabWrap) CDP(ctx context.Context, method string, params map[string]any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v, err := w.t.CDP(method, params)
	return v, mapErr(err)
}

func (w *tabWrap) Reload(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := w.t.Reload(20)
	return mapErr(err)
}

func (w *tabWrap) Close() error { return mapErr(w.t.Close()) }

// driverWrap adapts tabdriver calls to turn.Driver.
type driverWrap struct{}

func (driverWrap) EnsureWindow(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	v, err := tabdriver.Call("ensure_window", nil)
	if err != nil {
		return 0, mapErr(err)
	}
	if m, ok := v.(map[string]any); ok {
		return toInt(m["windowId"]), nil
	}
	return 0, nil
}

func (driverWrap) Claim(ctx context.Context, url string, active bool, windowID int) (turn.Tab, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if windowID != 0 {
		args := map[string]any{"type": "claim", "active": active, "windowId": windowID}
		if url != "" {
			args["url"] = url
		}
		v, err := tabdriver.Call("claim", args)
		if err != nil {
			return nil, 0, mapErr(err)
		}
		m, _ := v.(map[string]any)
		tb := &tabdriver.Tab{ID: toInt(m["tabId"])}
		if w := toInt(m["windowId"]); w != 0 {
			tb.WindowID = &w
		} else {
			tb.WindowID = &windowID
		}
		return &tabWrap{tb}, *tb.WindowID, nil
	}
	tb, err := tabdriver.Claim(url, active)
	if err != nil {
		return nil, 0, mapErr(err)
	}
	win := 0
	if tb.WindowID != nil {
		win = *tb.WindowID
	}
	return &tabWrap{tb}, win, nil
}

func (driverWrap) ActivateTab(ctx context.Context, tabID int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := tabdriver.Call("activate_tab", map[string]any{"tabId": tabID})
	return mapErr(err)
}

func (driverWrap) Attach(ctx context.Context, tabID int) (turn.Tab, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := tabdriver.Call("attach", map[string]any{"tabId": tabID}); err != nil {
		return nil, mapErr(err)
	}
	return &tabWrap{&tabdriver.Tab{ID: tabID}}, nil
}

func (driverWrap) CloseTab(ctx context.Context, tabID int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := tabdriver.Call("close_tab", map[string]any{"tabId": tabID})
	return mapErr(err)
}

func (driverWrap) TidyWindows(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := tabdriver.Call("tidy_windows", nil)
	return mapErr(err)
}

// modelsTab adapts turn.Tab to models.Tab (parsed JS values, real CDP).
type modelsTab struct {
	tab turn.Tab
	ctx context.Context
}

func (a modelsTab) JS(script string) (any, error) {
	if tw, ok := a.tab.(*tabWrap); ok {
		if a.ctx != nil {
			if err := a.ctx.Err(); err != nil {
				return nil, err
			}
		}
		v, err := tw.t.JS(script)
		return v, mapErr(err)
	}
	return a.tab.Eval(a.ctx, script)
}

func (a modelsTab) CDP(method string, params map[string]any) (any, error) {
	return a.tab.CDP(a.ctx, method, params)
}

// routerWrap adapts core.Native (nil = fallthrough) to loop.Router.
type routerWrap struct{ n *core.Native }

func (r routerWrap) CallTool(ctx context.Context, name string, args map[string]any) map[string]any {
	return r.n.CallContext(ctx, name, args)
}

// poolWrap adapts mcpclient.Pool to agent.PoolIface.
type poolWrap struct{ p *mcpclient.Pool }

func (w *poolWrap) Tools() []loop.ExtraTool {
	out := []loop.ExtraTool{}
	for _, tool := range w.p.Tools {
		name, _ := tool["name"].(string)
		et := loop.ExtraTool{Name: name}
		if schema, ok := tool["inputSchema"].(map[string]any); ok {
			if props, ok := schema["properties"].(map[string]any); ok {
				for k := range props {
					et.Params = append(et.Params, k)
				}
			}
		}
		out = append(out, et)
	}
	return out
}

func (w *poolWrap) Call(name string, args map[string]any) (string, error) {
	return w.p.Call(name, args)
}

func (w *poolWrap) Broken() map[string]string { return w.p.Broken }
func (w *poolWrap) Close()                    { w.p.Close() }

// ensureBridge starts `handcium bridge serve` detached when nothing answers
// /health, mirroring agent.py spawning tools/bridge.py.
func ensureBridge() {
	switch tabdriver.HealthState(tabdriver.Health()) {
	case "awake", "asleep":
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "bridge", "serve")
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil
	sysutil.DetachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}

// statePathOf mirrors agent.py: state.json beside the code, overridable.
func statePathOf() string {
	if v := os.Getenv("HANDCIUM_STATE_PATH"); v != "" {
		return v
	}
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), "state.json")
	}
	return "state.json"
}

// runAgent builds the ACP server with every seam wired to the real packages.
func runAgent(ctx context.Context) error {
	srv := agent.NewServer(os.Stdout)
	srv.StatePath = statePathOf()
	srv.Driver = driverWrap{}
	srv.Catalog = func(site string) []agent.Model {
		entries := models.Catalog(site)
		out := make([]agent.Model, len(entries))
		for i, e := range entries {
			out[i] = agent.Model{Slug: e.Value, Label: e.Name, Description: e.Description}
		}
		return out
	}
	srv.DefaultModel = models.DefaultModelFor
	srv.SwitchModel = func(ctx context.Context, site, slug string, tab turn.Tab) agent.SwitchResult {
		if tab == nil {
			return agent.SwitchResult{Truth: "recorded_only", Reason: "no tab attached"}
		}
		r := models.Switch(slug, modelsTab{tab: tab, ctx: ctx}, site)
		return agent.SwitchResult{Applied: r.Applied, Truth: r.Truth, Reason: r.Why, Label: r.Page}
	}
	srv.AttachTab = func(ctx context.Context, tabID int) (turn.Tab, bool) {
		t, err := driverWrap{}.Attach(ctx, tabID)
		return t, err == nil
	}
	srv.CloseTabByID = func(ctx context.Context, tabID int) error {
		return driverWrap{}.CloseTab(ctx, tabID)
	}
	srv.BridgeStatus = func() string {
		return tabdriver.HealthState(tabdriver.Health())
	}
	srv.PacingWarn = func() string {
		for _, site := range []string{"chatgpt", "claude", "mistral", "gemini"} {
			if note := core.Blocked(site); note != "" {
				return note
			}
		}
		return ""
	}
	srv.StuckNote = func(sessionID string) string {
		return core.Text(core.Row(sessionID))
	}
	srv.NewRouter = func(sessionID, workdir string, caps map[string]any,
		request func(method string, params map[string]any, limitS float64) (any, bool)) loop.Router {
		cr := func(method string, params map[string]any, limit time.Duration) (any, error) {
			v, ok := request(method, params, limit.Seconds())
			if !ok {
				return nil, errors.New("client did not answer")
			}
			return v, nil
		}
		return routerWrap{core.NewNative(cr, caps, sessionID, workdir, nil)}
	}
	srv.NewPool = func(servers []any) agent.PoolIface {
		list := mcpclient.ServersFrom(map[string]any{"mcpServers": servers}, 20*time.Second)
		if len(list) == 0 {
			return nil
		}
		pool := mcpclient.NewPool(list, nil).Start()
		return &poolWrap{pool}
	}
	srv.EnsureBridge = ensureBridge
	return srv.Serve(ctx, os.Stdin)
}
