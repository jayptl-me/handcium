package mcpclient

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The wire is proved against a fake server this test starts itself, by
// re-executing the test binary as the server process.

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	runFakeServer()
	os.Exit(0)
}

func runFakeServer() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	enc := func(v map[string]any) {
		data, _ := json.Marshal(v)
		out.Write(data)
		out.WriteByte('\n')
		out.Flush()
	}
	for in.Scan() {
		var msg map[string]any
		if err := json.Unmarshal(in.Bytes(), &msg); err != nil {
			continue
		}
		method, _ := msg["method"].(string)
		id := msg["id"]
		params, _ := msg["params"].(map[string]any)
		switch method {
		case "initialize":
			enc(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"protocolVersion": Protocol,
				"serverInfo":      map[string]any{"name": "fake", "version": "1"},
			}})
		case "notifications/initialized":
			// no reply, by design
		case "tools/list":
			enc(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"tools": []any{
					map[string]any{"name": "echo", "description": "echo text",
						"inputSchema": map[string]any{"type": "object"}},
				},
			}})
		case "tools/call":
			name, _ := params["name"].(string)
			args, _ := params["arguments"].(map[string]any)
			text, _ := args["text"].(string)
			if name == "env" {
				raw, _ := json.Marshal(os.Environ())
				enc(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
					"content": []any{map[string]any{"type": "text", "text": string(raw)}},
				}})
				continue
			}
			if name == "boom" {
				enc(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
					"content": []any{map[string]any{"type": "text", "text": "it broke"}},
					"isError": true,
				}})
				continue
			}
			enc(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"content": []any{map[string]any{"type": "text", "text": "echo:" + text}},
			}})
		default:
			enc(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{
				"code": -32601, "message": "unknown method",
			}})
		}
	}
}

func fakeServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer("fake", os.Args[0],
		[]string{"-test.run=TestHelperProcess"},
		map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
		10*time.Second)
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestHandshakeListCall(t *testing.T) {
	s := fakeServer(t)
	if name, _ := s.ServerInfo["name"].(string); name != "fake" {
		t.Fatalf("serverInfo = %v", s.ServerInfo)
	}
	tools, err := s.Tools()
	if err != nil {
		t.Fatalf("tools: %v", err)
	}
	if len(tools) != 1 || tools[0]["name"] != "echo" {
		t.Fatalf("tools = %v", tools)
	}
	text, err := s.Call("echo", map[string]any{"text": "hello"})
	if err != nil || text != "echo:hello" {
		t.Fatalf("call = %q %v", text, err)
	}
	// An isError result is an error, not an answer.
	if _, err := s.Call("boom", nil); err == nil || !strings.Contains(err.Error(), "it broke") {
		t.Fatalf("boom err = %v", err)
	}
}

func TestStartFailureIsAnError(t *testing.T) {
	s := NewServer("nope", "/nonexistent/definitely-not-a-binary-xyz", nil, nil, time.Second)
	if err := s.Start(); err == nil || !strings.Contains(err.Error(), "cannot start") {
		t.Fatalf("start err = %v", err)
	}
}

func TestPoolRecordsBrokenServers(t *testing.T) {
	good := NewServer("fake", os.Args[0],
		[]string{"-test.run=TestHelperProcess"},
		map[string]string{"GO_WANT_HELPER_PROCESS": "1"}, 10*time.Second)
	bad := NewServer("bad", "/nonexistent/definitely-not-a-binary-xyz", nil, nil, time.Second)
	pool := NewPool([]*Server{good, bad}, nil)
	pool.Start()
	defer pool.Close()
	if len(pool.Broken) != 1 || pool.Broken["bad"] == "" {
		t.Fatalf("broken = %v", pool.Broken)
	}
	names := pool.Names()
	if len(names) != 1 || names[0] != "echo" {
		t.Fatalf("names = %v", names)
	}
	text, err := pool.Call("echo", map[string]any{"text": "pool"})
	if err != nil || text != "echo:pool" {
		t.Fatalf("pool call = %q %v", text, err)
	}
	if _, err := pool.Call("nosuchtool", nil); err == nil {
		t.Fatal("unknown tool must error")
	}
}

func TestServersFromEnvShapes(t *testing.T) {
	params := map[string]any{
		"mcpServers": []any{
			map[string]any{
				"name": "srv", "command": "srv-bin", "args": []any{"--flag"},
				"env": []any{
					map[string]any{"name": "A", "value": "1"},
					map[string]any{"name": "B", "value": "2"},
				},
			},
			map[string]any{"command": "plain", "env": map[string]any{"C": "3"}},
			map[string]any{"name": "skip-me"}, // no command: skipped
			"not-a-map",
		},
	}
	servers := ServersFrom(params, 5*time.Second)
	if len(servers) != 2 {
		t.Fatalf("servers = %d want 2", len(servers))
	}
	if servers[0].Name != "srv" || servers[0].Env["A"] != "1" || servers[0].Env["B"] != "2" {
		t.Fatalf("srv = %+v env=%v", servers[0], servers[0].Env)
	}
	if servers[1].Name != "plain" || servers[1].Env["C"] != "3" {
		t.Fatalf("plain = %+v env=%v", servers[1], servers[1].Env)
	}
	if len(servers[0].Args) != 1 || servers[0].Args[0] != "--flag" {
		t.Fatalf("args = %v", servers[0].Args)
	}
}

func TestStartFiltersHostEnvAndAppliesExplicitOverrides(t *testing.T) {
	t.Setenv("DIA_BRIDGE_SECRET", "strip-dia")
	t.Setenv("OPENAI_API_KEY", "strip-key")
	t.Setenv("MY_AUTH_TOKEN", "strip-token")
	t.Setenv("HANDCIUM_SAFE_HOST_VAR", "keep-me")
	t.Setenv("HANDCIUM_OVERRIDE_VAR", "host-value")

	s := NewServer("fake", os.Args[0],
		[]string{"-test.run=TestHelperProcess"},
		map[string]string{
			"GO_WANT_HELPER_PROCESS": "1",
			"CONNECTOR_API_KEY":      "explicit-connector-secret",
			"DIA_CONNECTOR_FLAG":     "explicit-dia",
			"HANDCIUM_OVERRIDE_VAR":  "override-value",
		},
		10*time.Second)
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(s.Close)

	raw, err := s.Call("env", nil)
	if err != nil {
		t.Fatalf("env call: %v", err)
	}
	var pairs []string
	if err := json.Unmarshal([]byte(raw), &pairs); err != nil {
		t.Fatalf("unmarshal env: %v", err)
	}

	seen := map[string][]string{}
	for _, kv := range pairs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		seen[k] = append(seen[k], v)
	}

	for _, stripped := range []string{"DIA_BRIDGE_SECRET", "OPENAI_API_KEY", "MY_AUTH_TOKEN"} {
		if vals, ok := seen[stripped]; ok {
			t.Fatalf("host var %s leaked to child env: %v", stripped, vals)
		}
	}
	if vals := seen["HANDCIUM_SAFE_HOST_VAR"]; len(vals) != 1 || vals[0] != "keep-me" {
		t.Fatalf("HANDCIUM_SAFE_HOST_VAR = %v, want [keep-me]", vals)
	}
	if vals := seen["CONNECTOR_API_KEY"]; len(vals) != 1 || vals[0] != "explicit-connector-secret" {
		t.Fatalf("CONNECTOR_API_KEY = %v, want [explicit-connector-secret]", vals)
	}
	if vals := seen["DIA_CONNECTOR_FLAG"]; len(vals) != 1 || vals[0] != "explicit-dia" {
		t.Fatalf("DIA_CONNECTOR_FLAG = %v, want [explicit-dia]", vals)
	}
	if vals := seen["HANDCIUM_OVERRIDE_VAR"]; len(vals) != 1 || vals[0] != "override-value" {
		t.Fatalf("HANDCIUM_OVERRIDE_VAR = %v, want single deduplicated [override-value]", vals)
	}
}
