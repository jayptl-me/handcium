package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/handcium/loop"
	"github.com/jayptl-me/handcium/handcium/sites"
	"github.com/jayptl-me/handcium/handcium/turn"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeTab is the stubbed turn: sample/record answers by marker, no page.
type fakeTab struct{}

func (fakeTab) ID() int                      { return 9 }
func (fakeTab) Close() error                 { return nil }
func (fakeTab) Reload(context.Context) error { return nil }
func (fakeTab) CDP(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (fakeTab) Eval(_ context.Context, script string) (string, error) {
	switch {
	case strings.Contains(script, "RECORD"):
		return `{"ok":true,"status":"done","text":"old","messageId":"m1"}`, nil
	case strings.Contains(script, "SAMPLE"):
		return `{"composer":true,"title":"My Chat","url":"https://chatgpt.com/c/abc12345","assistants":0,"text":""}`, nil
	default:
		return `{}`, nil
	}
}

func stubServer(t *testing.T) (*Server, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HANDCIUM_STATE_PATH", filepath.Join(dir, "state.json"))
	t.Setenv("HANDCIUM_RECEIPTS_DIR", filepath.Join(dir, "receipts"))
	var buf bytes.Buffer
	srv := NewServer(&buf)
	srv.StatePath = filepath.Join(dir, "state.json")
	srv.Catalog = func(site string) []Model {
		switch site {
		case "claude":
			return []Model{{Slug: "sonnet-5-5", Label: "Sonnet 5.5", Description: "page default"}}
		case "gemini":
			return []Model{{Slug: "auto", Label: "Auto", Description: "adapts to your needs"}}
		case "mistral":
			return []Model{{Slug: "fast", Label: "Fast", Description: "get answers fast"}}
		}
		return []Model{
			{Slug: "auto", Label: "Auto", Description: "the page's own default"},
			{Slug: "gpt-x", Label: "GPT X", Description: "only if offered"},
		}
	}
	srv.DefaultModel = func(site string) string {
		switch site {
		case "claude":
			return "sonnet-5-5"
		case "mistral":
			return "fast"
		}
		return "auto"
	}
	site := &sites.Site{
		ID: "chatgpt", Home: "https://chatgpt.com/",
		ConvPattern: `/c/([0-9a-f-]{8,})`, Composer: "COMP",
		Sample: "SAMPLE", Type: "TYPE", Send: "SEND", Clear: "CLEAR",
		Record: "RECORD", StatesCompletion: true,
		DoneFunc: func(rec map[string]any) bool { return rec["status"] == "done" },
	}
	srv.OpenConv = func(_ context.Context, _ string, _ string, _ map[string]float64) (*turn.Conversation, bool, error) {
		return &turn.Conversation{Tab: fakeTab{}, Site: site}, false, nil
	}
	srv.LoopRun = func(_ context.Context, _ loop.Conv, _ string, opts loop.Options) (loop.Result, error) {
		if opts.Progress != nil {
			opts.Progress("Hello from stub")
		}
		return loop.Result{Outcome: "completed", Text: "Hello from stub", Steps: 1}, nil
	}
	return srv, &buf
}

type rpcMsg struct {
	ID     any            `json:"id"`
	Method string         `json:"method"`
	Result map[string]any `json:"result"`
	Error  map[string]any `json:"error"`
	Params map[string]any `json:"params"`
}

func decodeLines(t *testing.T, buf fmt.Stringer) []rpcMsg {
	t.Helper()
	out := []rpcMsg{}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m rpcMsg
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad output line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func findID(msgs []rpcMsg, id float64) *rpcMsg {
	for i := range msgs {
		if f, ok := msgs[i].ID.(float64); ok && f == id {
			return &msgs[i]
		}
	}
	return nil
}

func TestInitializeV1AndV2(t *testing.T) {
	srv, buf := stubServer(t)
	srv.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`)
	msgs := decodeLines(t, buf)
	m := findID(msgs, 1)
	if m == nil || m.Result == nil {
		t.Fatalf("no initialize reply: %+v", msgs)
	}
	if m.Result["protocolVersion"] != float64(1) {
		t.Fatalf("protocolVersion = %v", m.Result["protocolVersion"])
	}
	info, _ := m.Result["agentInfo"].(map[string]any)
	if info["name"] != "dia-agent" || info["title"] != "HANDCIUM" || info["version"] != "0.0.3" {
		t.Fatalf("agentInfo = %v", info)
	}
	if caps, _ := m.Result["agentCapabilities"].(map[string]any); caps["loadSession"] != false {
		t.Fatalf("loadSession must be false: %v", caps)
	}

	srv2, buf2 := stubServer(t)
	srv2.HandleLine(`{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":2,"clientCapabilities":{}}}`)
	m2 := findID(decodeLines(t, buf2), 9)
	if m2 == nil || m2.Result["protocolVersion"] != float64(2) {
		t.Fatalf("v2 reply = %+v", m2)
	}
	info2, _ := m2.Result["info"].(map[string]any)
	if info2["name"] != "dia-agent" || info2["title"] != "HANDCIUM" {
		t.Fatalf("v2 info = %v", info2)
	}
	if _, ok := m2.Result["capabilities"].(map[string]any)["session"]; !ok {
		t.Fatalf("v2 capabilities missing session: %v", m2.Result["capabilities"])
	}
}

func TestSessionNewServesCatalog(t *testing.T) {
	srv, buf := stubServer(t)
	srv.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`)
	srv.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp/proj","mcpServers":[]}}`)
	msgs := decodeLines(t, buf)
	m := findID(msgs, 2)
	if m == nil || m.Result == nil {
		t.Fatalf("no session/new reply: %+v", msgs)
	}
	sessionID, _ := m.Result["sessionId"].(string)
	if !strings.HasPrefix(sessionID, "sess_") {
		t.Fatalf("sessionId = %q", sessionID)
	}
	options, _ := m.Result["configOptions"].([]any)
	if len(options) != 3 {
		t.Fatalf("configOptions = %v", m.Result["configOptions"])
	}
	var modelOpt, effortOpt map[string]any
	for _, o := range options {
		om := o.(map[string]any)
		switch om["category"] {
		case "model":
			modelOpt = om
		case "thought_level":
			effortOpt = om
		}
	}
	if modelOpt == nil || effortOpt == nil {
		t.Fatalf("options = %v", options)
	}
	if modelOpt["currentValue"] != "auto" {
		t.Fatalf("model currentValue = %v", modelOpt["currentValue"])
	}
	opts := modelOpt["options"].([]any)
	// One combined picker: chatgpt bare slugs, other sites prefixed.
	if len(opts) != 5 {
		t.Fatalf("model options = %v", opts)
	}
	if opts[1].(map[string]any)["value"] != "gpt-x" {
		t.Fatalf("second model = %v", opts[1])
	}
	byValue := map[string]map[string]any{}
	for _, o := range opts {
		om := o.(map[string]any)
		byValue[om["value"].(string)] = om
	}
	if byValue["claude:sonnet-5-5"] == nil || byValue["claude:sonnet-5-5"]["name"] != "Claude Sonnet 5.5" {
		t.Fatalf("claude picker row = %v", byValue["claude:sonnet-5-5"])
	}
	if byValue["gemini:auto"] == nil || byValue["gemini:auto"]["name"] != "Gemini Auto" {
		t.Fatalf("gemini picker row = %v", byValue["gemini:auto"])
	}
	if byValue["mistral:fast"] == nil || byValue["mistral:fast"]["name"] != "Mistral Fast" {
		t.Fatalf("mistral picker row = %v", byValue["mistral:fast"])
	}
	if byValue["auto"] == nil || byValue["auto"]["name"] != "Instant" {
		t.Fatalf("chatgpt default picker row = %v", byValue["auto"])
	}
	effOpts := effortOpt["options"].([]any)
	if len(effOpts) != 3 || effortOpt["currentValue"] != "standard" {
		t.Fatalf("effort = %v", effortOpt)
	}
	// The slash menu update follows the result.
	foundCmds := false
	for _, mm := range msgs {
		if mm.Method == "session/update" {
			if u, _ := mm.Params["update"].(map[string]any); u["sessionUpdate"] == "available_commands_update" {
				foundCmds = true
			}
		}
	}
	if !foundCmds {
		t.Fatal("available_commands_update missing")
	}
}

func TestSessionLoadAndUnknownMethodNotFound(t *testing.T) {
	srv, buf := stubServer(t)
	srv.HandleLine(`{"jsonrpc":"2.0","id":3,"method":"session/load","params":{"sessionId":"sess_x"}}`)
	srv.HandleLine(`{"jsonrpc":"2.0","id":4,"method":"nope/method","params":{}}`)
	msgs := decodeLines(t, buf)
	for _, id := range []float64{3, 4} {
		m := findID(msgs, id)
		if m == nil || m.Error == nil || m.Error["code"] != float64(-32601) {
			t.Fatalf("id %v reply = %+v, want -32601 (session/load is not advertised)", id, m)
		}
	}
}

func TestPromptWithStubbedTurn(t *testing.T) {
	srv, buf := stubServer(t)
	srv.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`)
	srv.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp/proj"}}`)
	msgs := decodeLines(t, buf)
	m := findID(msgs, 2)
	sessionID := m.Result["sessionId"].(string)

	promptLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "session/prompt",
		"params": map[string]any{
			"sessionId": sessionID,
			"prompt":    []any{map[string]any{"type": "text", "text": "<user_request>hi there</user_request>"}},
		},
	})
	srv.HandleLine(string(promptLine))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), `"stopReason":"end_turn"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := buf.String()
	if !strings.Contains(out, "Hello from stub") {
		t.Fatalf("streamed answer missing:\n%s", out)
	}
	if !strings.Contains(out, "session_info_update") || !strings.Contains(out, "My Chat") {
		t.Fatalf("chat announce missing:\n%s", out)
	}
	msgs = decodeLines(t, buf)
	done := findID(msgs, 5)
	if done == nil || done.Result == nil || done.Result["stopReason"] != "end_turn" {
		t.Fatalf("prompt finish = %+v", done)
	}
}

func TestSetConfigOptionValidation(t *testing.T) {
	srv, buf := stubServer(t)
	srv.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"session/set_config_option","params":{"sessionId":"sess_nope","configId":"mode","value":"read"}}`)
	msgs := decodeLines(t, buf)
	m := findID(msgs, 1)
	if m == nil || m.Error == nil || m.Error["code"] != float64(-32001) {
		t.Fatalf("unknown session = %+v, want -32001", m)
	}
}

func modelCurrentValue(t *testing.T, m *rpcMsg) string {
	t.Helper()
	if m == nil || m.Result == nil {
		t.Fatalf("no result: %+v", m)
	}
	for _, o := range m.Result["configOptions"].([]any) {
		om := o.(map[string]any)
		if om["category"] == "model" {
			return om["currentValue"].(string)
		}
	}
	t.Fatalf("no model option in %+v", m.Result["configOptions"])
	return ""
}

func TestSetModelOptionCrossSiteAndLegacy(t *testing.T) {
	srv, buf := stubServer(t)
	srv.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`)
	srv.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp/proj"}}`)
	sessID := findID(decodeLines(t, buf), 2).Result["sessionId"].(string)

	setModel := func(id float64, value string) *rpcMsg {
		line, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "session/set_config_option",
			"params": map[string]any{"sessionId": sessID, "configId": "model", "value": value},
		})
		srv.HandleLine(string(line))
		return findID(decodeLines(t, buf), id)
	}

	// A site-prefixed picker value binds the session to that site and
	// persists it for the next fresh process.
	m := setModel(3, "gemini:auto")
	if m.Error != nil {
		t.Fatalf("gemini:auto refused: %+v", m.Error)
	}
	if got := modelCurrentValue(t, m); got != "gemini:auto" {
		t.Fatalf("currentValue = %q want gemini:auto", got)
	}
	entry := entryOf(srv.loadState(), sessID)
	if entry == nil || entry["site"] != "gemini" || entry["model"] != "auto" {
		t.Fatalf("persisted entry = %v want site=gemini model=auto", entry)
	}

	// A bare slug only chatgpt offers rebinds a gemini-bound session
	// to chatgpt: picking across the combined list always lands.
	m = setModel(4, "gpt-x")
	if m == nil || m.Error != nil {
		t.Fatalf("bare gpt-x on gemini session refused: %+v", m)
	}
	if got := modelCurrentValue(t, m); got != "gpt-x" {
		t.Fatalf("bare gpt-x currentValue = %q want gpt-x", got)
	}
	if entry := entryOf(srv.loadState(), sessID); entry == nil || entry["site"] != "chatgpt" {
		t.Fatalf("entry after bare gpt-x = %v want site=chatgpt", entry)
	}
	// Bare claude slug binds claude the same way.
	m = setModel(5, "sonnet-5-5")
	if m == nil || m.Error != nil {
		t.Fatalf("bare sonnet-5-5 refused: %+v", m)
	}
	if got := modelCurrentValue(t, m); got != "claude:sonnet-5-5" {
		t.Fatalf("bare sonnet currentValue = %q want claude:sonnet-5-5", got)
	}
	// Unknown prefixed slug is refused.
	m = setModel(6, "claude:nope")
	if m == nil || m.Error == nil || m.Error["code"] != float64(-32602) {
		t.Fatalf("claude:nope = %+v want -32602", m)
	}

	// Bare auto on a claude-bound session binds chatgpt (the picker row
	// it came from) instead of erroring as an ambiguous slug.
	m = setModel(7, "auto")
	if m == nil || m.Error != nil {
		t.Fatalf("bare auto on claude session refused: %+v", m)
	}
	if got := modelCurrentValue(t, m); got != "auto" {
		t.Fatalf("bare auto currentValue = %q want auto", got)
	}
	if entry := entryOf(srv.loadState(), sessID); entry == nil || entry["site"] != "chatgpt" || entry["model"] != "auto" {
		t.Fatalf("entry after bare auto = %v want site=chatgpt model=auto", entry)
	}

	// Mode persists like effort: a fresh process (empty sess.Mode)
	// still reads Read only from the stored entry.
	modeLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 8, "method": "session/set_config_option",
		"params": map[string]any{"sessionId": sessID, "configId": "mode", "value": "read"},
	})
	srv.HandleLine(string(modeLine))
	if entry := entryOf(srv.loadState(), sessID); entry == nil || entry["mode"] != "read" {
		t.Fatalf("persisted mode entry = %v want mode=read", entry)
	}
	srv.mu.Lock()
	srv.sessions[sessID].Mode = ""
	srv.mu.Unlock()
	if got := srv.sessionMode(sessID); got != "read" {
		t.Fatalf("sessionMode after process reset = %q want read", got)
	}

	// Adopted resume in a fresh server over the same state file must
	// answer (it deadlocked on s.mu) and keep the stored mode.
	var bufB bytes.Buffer
	srvB := NewServer(&bufB)
	srvB.StatePath = srv.StatePath
	srvB.Catalog = srv.Catalog
	srvB.DefaultModel = srv.DefaultModel
	resumeLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 20, "method": "session/resume",
		"params": map[string]any{"sessionId": sessID, "cwd": "/tmp/proj"},
	})
	srvB.HandleLine(string(resumeLine))
	mB := findID(decodeLines(t, &bufB), 20)
	if mB == nil || mB.Error != nil {
		t.Fatalf("adopted resume reply = %+v", mB)
	}
	if got := srvB.sessionMode(sessID); got != "read" {
		t.Fatalf("adopted sessionMode = %q want read", got)
	}

	// Bare legacy value on a fresh (chatgpt) session still works.
	srv2, buf2 := stubServer(t)
	srv2.HandleLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`)
	srv2.HandleLine(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/tmp/proj"}}`)
	sess2 := findID(decodeLines(t, buf2), 2).Result["sessionId"].(string)
	line, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "session/set_config_option",
		"params": map[string]any{"sessionId": sess2, "configId": "model", "value": "gpt-x"},
	})
	srv2.HandleLine(string(line))
	m2 := findID(decodeLines(t, buf2), 3)
	if m2 == nil || m2.Error != nil {
		t.Fatalf("bare gpt-x refused: %+v", m2)
	}
	if got := modelCurrentValue(t, m2); got != "gpt-x" {
		t.Fatalf("bare currentValue = %q want gpt-x", got)
	}
}

func waitForPendingRequestID(t *testing.T, buf *syncBuffer) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		msgs := decodeLines(t, buf)
		for _, m := range msgs {
			if id, ok := m.ID.(string); ok && strings.HasPrefix(id, "req_") {
				return id
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for outbound req_ id; got %q", buf.String())
	return ""
}

func TestRequestReplyCorrelation(t *testing.T) {
	var buf syncBuffer
	srv := NewServer(&buf)

	type reqResult struct {
		val any
		ok  bool
	}
	done := make(chan reqResult, 1)
	go func() {
		v, ok := srv.Request("session/request_permission", map[string]any{"sessionId": "sess_1"}, 2.0)
		done <- reqResult{val: v, ok: ok}
	}()

	reqID := waitForPendingRequestID(t, &buf)
	replyLine, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"result": map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": "allow_once"},
		},
	})
	srv.HandleLine(string(replyLine))

	select {
	case got := <-done:
		if !got.ok {
			t.Fatalf("Request returned ok=false, want true")
		}
		m, _ := got.val.(map[string]any)
		outcome, _ := m["outcome"].(map[string]any)
		if outcome["outcome"] != "selected" || outcome["optionId"] != "allow_once" {
			t.Fatalf("Request result = %#v, want allow_once outcome", got.val)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Request did not receive reply for quoted string ID")
	}
}

func TestRequestErrorTimeoutAndCancel(t *testing.T) {
	t.Run("client error payload", func(t *testing.T) {
		var buf syncBuffer
		srv := NewServer(&buf)

		type reqResult struct {
			val any
			ok  bool
		}
		done := make(chan reqResult, 1)
		go func() {
			v, ok := srv.Request("fs/read_text_file", map[string]any{"path": "/tmp/a"}, 2.0)
			done <- reqResult{val: v, ok: ok}
		}()

		reqID := waitForPendingRequestID(t, &buf)
		replyLine, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      reqID,
			"error":   map[string]any{"code": -32000, "message": "permission denied"},
		})
		srv.HandleLine(string(replyLine))

		select {
		case got := <-done:
			if !got.ok {
				t.Fatalf("Request on error payload returned ok=false, want true")
			}
			if got.val != nil {
				t.Fatalf("Request error payload result = %#v, want nil", got.val)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("Request did not receive client error reply")
		}
	})

	t.Run("timeout", func(t *testing.T) {
		var buf syncBuffer
		srv := NewServer(&buf)
		v, ok := srv.Request("fs/read_text_file", map[string]any{}, 0.03)
		if ok || v != nil {
			t.Fatalf("Request timeout = (%#v, %v), want (nil, false)", v, ok)
		}
	})

	t.Run("baseCtx cancellation", func(t *testing.T) {
		var buf syncBuffer
		srv := NewServer(&buf)
		ctx, cancel := context.WithCancel(context.Background())
		srv.mu.Lock()
		srv.ctx = ctx
		srv.mu.Unlock()

		type reqResult struct {
			val any
			ok  bool
		}
		done := make(chan reqResult, 1)
		go func() {
			v, ok := srv.Request("session/request_permission", map[string]any{}, 5.0)
			done <- reqResult{val: v, ok: ok}
		}()

		_ = waitForPendingRequestID(t, &buf)
		cancel()

		select {
		case got := <-done:
			if got.ok || got.val != nil {
				t.Fatalf("Request after cancel = (%#v, %v), want (nil, false)", got.val, got.ok)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("Request did not unblock on baseCtx cancellation")
		}
	})
}

func TestServeProcessesLinesUntilEOF(t *testing.T) {
	var buf syncBuffer
	srv := NewServer(&buf)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"authenticate","params":{}}`,
	}, "\n") + "\n"

	if err := srv.Serve(context.Background(), strings.NewReader(input)); err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
	msgs := decodeLines(t, &buf)
	if findID(msgs, 1) == nil || findID(msgs, 2) == nil {
		t.Fatalf("expected replies for id 1 and 2, got %+v", msgs)
	}
}

func TestServeCancellationExitsLoopAndPropagatesBaseCtx(t *testing.T) {
	t.Run("pre-canceled context skips lines", func(t *testing.T) {
		var buf syncBuffer
		srv := NewServer(&buf)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		input := `{"jsonrpc":"2.0","id":1,"method":"authenticate","params":{}}` + "\n"
		if err := srv.Serve(ctx, strings.NewReader(input)); err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
		if got := decodeLines(t, &buf); len(got) != 0 {
			t.Fatalf("expected no processed lines when ctx is pre-canceled, got %+v", got)
		}
		select {
		case <-srv.baseCtx().Done():
		default:
			t.Fatal("baseCtx().Done() was not closed after Serve with canceled ctx")
		}
	})

	t.Run("cancel mid-stream stops before next line", func(t *testing.T) {
		var buf syncBuffer
		srv := NewServer(&buf)
		ctx, cancel := context.WithCancel(context.Background())
		srv.Catalog = func(string) []Model {
			cancel()
			return []Model{{Slug: "auto", Label: "Auto"}}
		}

		input := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"/tmp/proj"}}`,
			`{"jsonrpc":"2.0","id":2,"method":"authenticate","params":{}}`,
		}, "\n") + "\n"

		if err := srv.Serve(ctx, strings.NewReader(input)); err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
		msgs := decodeLines(t, &buf)
		if findID(msgs, 1) == nil {
			t.Fatalf("expected first line (id 1) to be processed, got %+v", msgs)
		}
		if findID(msgs, 2) != nil {
			t.Fatalf("expected Serve to exit after ctx cancellation before line 2, got %+v", msgs)
		}
		select {
		case <-srv.baseCtx().Done():
		default:
			t.Fatal("baseCtx().Done() was not closed after Serve ctx cancellation")
		}
	})
}
