package mcpserver

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTakeScreenshotElementClipOrigin(t *testing.T) {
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

	// 3. drag is refused: a canceled drag cannot guarantee mouse release.
	errText := callToolError(t, cs, "drag", map[string]any{"pageId": 1, "fromUid": "1_1", "toUid": "1_2"})
	if !strings.Contains(errText, "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("drag err = %q, want ERR_SCOPED_CAPABILITY", errText)
	}
}

func TestEvaluateScriptUIDExceptionFallback(t *testing.T) {
	mb := newMockBridge(t)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// A uid argument would need the unscoped Runtime.callFunctionOn CDP
	// path, so evaluate_script refuses it before dispatch.
	errText := callToolError(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(el) => el.textContent",
		"args":     []any{map[string]any{"uid": "1_1"}},
	})
	if !strings.Contains(errText, "ERR_SCOPED_CAPABILITY") {
		t.Fatalf("uid evaluate_script err = %q, want ERR_SCOPED_CAPABILITY", errText)
	}
	if n := len(mb.cdpCalls("Runtime.callFunctionOn")); n != 0 {
		t.Fatalf("Runtime.callFunctionOn dispatched %d times, want 0", n)
	}
}
