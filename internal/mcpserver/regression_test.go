package mcpserver

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTakeScreenshotElementClipOrigin(t *testing.T) {
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
	mb := newMockBridge(t)
	// Scoped path: the extension computes the clip from the element box
	// (quad top-left is the extension's tested rule); the server must send
	// the snapshot-verified backend node and snapshot id, never coordinates.
	mb.onCmd("screenshot", func(cmd map[string]any) map[string]any {
		pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("png-bytes")...)
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"base64": base64.StdEncoding.EncodeToString(pngBytes),
				"format": "png",
			},
		}
	})
	mb.onCmd("uid_hover", func(cmd map[string]any) map[string]any {
		return map[string]any{
			"ok":     true,
			"result": map[string]any{"hovered": true},
		}
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)

	// Populate uids ("1_1" -> 22, "1_2" -> 5).
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// 1. take_screenshot with uid sends the verified element identity.
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "take_screenshot",
		Arguments: map[string]any{
			"pageId": 1,
			"uid":    "1_1",
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("take_screenshot failed: err=%v, res=%+v", err, res)
	}
	shots := mb.cmdsOfType("screenshot")
	if len(shots) != 1 {
		t.Fatalf("screenshot calls = %d, want 1", len(shots))
	}
	if intVal(shots[0]["backendNodeId"]) != 22 {
		t.Errorf("screenshot backendNodeId = %v, want 22", shots[0]["backendNodeId"])
	}
	if intVal(shots[0]["tabId"]) != 101 {
		t.Errorf("screenshot tabId = %v, want 101", shots[0]["tabId"])
	}
	if strAny(shots[0]["snapshotId"]) == "" {
		t.Errorf("screenshot snapshotId empty: %v", shots[0])
	}

	// 2. hover sends uid_hover for the same verified element.
	mb.resetRequests()
	_ = callToolText(t, cs, "hover", map[string]any{"pageId": 1, "uid": "1_1"})
	hovers := mb.cmdsOfType("uid_hover")
	if len(hovers) != 1 {
		t.Fatalf("uid_hover calls = %d, want 1", len(hovers))
	}
	if intVal(hovers[0]["backendNodeId"]) != 22 {
		t.Errorf("hover backendNodeId = %v, want 22", hovers[0]["backendNodeId"])
	}
}

func TestEvaluateScriptOnASnapshotElement(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("uid_eval", func(_ map[string]any) map[string]any {
		return map[string]any{"ok": true, "result": map[string]any{"value": "Learn more!"}}
	})
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	args := map[string]any{
		"function": "(el, end) => el.textContent + end",
		"args":     []any{map[string]any{"uid": "1_1"}, "!"},
	}
	if out := callToolText(t, cs, "evaluate_script", args); !strings.Contains(out, "Learn more!") {
		t.Fatalf("out = %q", out)
	}
	sent := mb.cmdsOfType("uid_eval")
	if len(sent) != 1 || intVal(sent[0]["tabId"]) != 101 || strAny(sent[0]["snapshotId"]) == "" {
		t.Fatalf("sent = %v", sent)
	}
	parts, _ := sent[0]["args"].([]any)
	if len(parts) != 2 || intVal(parts[0].(map[string]any)["node"]) != 22 || parts[1].(map[string]any)["value"] != "!" {
		t.Fatalf("args = %v", parts)
	}
	args["args"] = []any{map[string]any{"uid": "1_99"}}
	callToolError(t, cs, "evaluate_script", args)
	if n := len(mb.cmdsOfType("uid_eval")) + len(mb.cmdsOfType("eval")); n != 1 {
		t.Fatalf("an unknown element was dispatched; %d calls", n)
	}
}
