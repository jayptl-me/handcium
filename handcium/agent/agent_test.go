package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/damnitjoshua/handcium/handcium/loop"
	"github.com/damnitjoshua/handcium/handcium/sites"
	"github.com/damnitjoshua/handcium/handcium/turn"
)

// fakeTab is the stubbed turn: sample/record answers by marker, no page.
type fakeTab struct{}

func (fakeTab) ID() int                      { return 9 }
func (fakeTab) Close()                       {}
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
		if site == "claude" {
			return []Model{{Slug: "sonnet-5-5", Label: "Sonnet 5.5", Description: "page default"}}
		}
		return []Model{
			{Slug: "auto", Label: "Auto", Description: "the page's own default"},
			{Slug: "gpt-x", Label: "GPT X", Description: "only if offered"},
		}
	}
	srv.DefaultModel = func(site string) string {
		if site == "claude" {
			return "sonnet-5-5"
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

func decodeLines(t *testing.T, buf *bytes.Buffer) []rpcMsg {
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
	if len(opts) != 2 {
		t.Fatalf("model options = %v", opts)
	}
	if opts[1].(map[string]any)["value"] != "gpt-x" {
		t.Fatalf("second model = %v", opts[1])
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
