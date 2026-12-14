package mcpserver

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jayptl-me/handcium/internal/sysutil"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTakeScreenshotElementClipOrigin(t *testing.T) {
	mb := newMockBridge(t)
	// Element 22: quad from (100, 200) to (180, 240) -> top-left (100, 200), center (140, 220), size 80x40.
	// Element 5:  quad from (300, 400) to (360, 420) -> top-left (300, 400), center (330, 410), size 60x20.
	mb.onCDP("DOM.getBoxModel", func(params map[string]any) map[string]any {
		switch intVal(params["backendNodeId"]) {
		case 22:
			return cdpOK(map[string]any{
				"model": map[string]any{
					"content": []any{100.0, 200.0, 180.0, 200.0, 180.0, 240.0, 100.0, 240.0},
				},
			})
		case 5:
			return cdpOK(map[string]any{
				"model": map[string]any{
					"content": []any{300.0, 400.0, 360.0, 400.0, 360.0, 420.0, 300.0, 420.0},
				},
			})
		default:
			return cdpOK(map[string]any{"model": map[string]any{}})
		}
	})
	mb.onCDP("Page.captureScreenshot", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{
			"data": base64.StdEncoding.EncodeToString([]byte("png-bytes")),
		})
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)

	// Populate uids ("1_1" -> 22, "1_2" -> 5).
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	// 1. take_screenshot with uid must pass quad top-left (100, 200) as clip.x and clip.y.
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
	shots := mb.cdpCalls("Page.captureScreenshot")
	if len(shots) != 1 {
		t.Fatalf("Page.captureScreenshot calls = %d, want 1", len(shots))
	}
	clip, _ := shots[0]["clip"].(map[string]any)
	if clip == nil {
		t.Fatalf("Page.captureScreenshot missing clip: %v", shots[0])
	}
	if x, _ := sysutil.AsFloat(clip["x"]); x != 100 {
		t.Errorf("clip.x = %v, want 100 (quad minX, not center 140)", clip["x"])
	}
	if y, _ := sysutil.AsFloat(clip["y"]); y != 200 {
		t.Errorf("clip.y = %v, want 200 (quad minY, not center 220)", clip["y"])
	}
	if w, _ := sysutil.AsFloat(clip["width"]); w != 80 {
		t.Errorf("clip.width = %v, want 80", clip["width"])
	}
	if h, _ := sysutil.AsFloat(clip["height"]); h != 40 {
		t.Errorf("clip.height = %v, want 40", clip["height"])
	}

	// 2. hover must continue to receive quad center (140, 220).
	mb.resetRequests()
	_ = callToolText(t, cs, "hover", map[string]any{"pageId": 1, "uid": "1_1"})
	mouseCalls := mb.cdpCalls("Input.dispatchMouseEvent")
	if len(mouseCalls) != 1 {
		t.Fatalf("hover mouse calls = %d, want 1", len(mouseCalls))
	}
	if x, _ := sysutil.AsFloat(mouseCalls[0]["x"]); x != 140 {
		t.Errorf("hover x = %v, want 140 (center)", mouseCalls[0]["x"])
	}
	if y, _ := sysutil.AsFloat(mouseCalls[0]["y"]); y != 220 {
		t.Errorf("hover y = %v, want 220 (center)", mouseCalls[0]["y"])
	}

	// 3. drag must continue to start at center (140, 220) and release at center (330, 410).
	mb.resetRequests()
	_ = callToolText(t, cs, "drag", map[string]any{"pageId": 1, "fromUid": "1_1", "toUid": "1_2"})
	dragCalls := mb.cdpCalls("Input.dispatchMouseEvent")
	if len(dragCalls) != 8 {
		t.Fatalf("drag mouse calls = %d, want 8 (move, press, 5 steps, release)", len(dragCalls))
	}
	if x, _ := sysutil.AsFloat(dragCalls[0]["x"]); x != 140 {
		t.Errorf("drag start x = %v, want 140 (center)", dragCalls[0]["x"])
	}
	if y, _ := sysutil.AsFloat(dragCalls[0]["y"]); y != 220 {
		t.Errorf("drag start y = %v, want 220 (center)", dragCalls[0]["y"])
	}
	last := dragCalls[len(dragCalls)-1]
	if x, _ := sysutil.AsFloat(last["x"]); x != 330 {
		t.Errorf("drag end x = %v, want 330 (center)", last["x"])
	}
	if y, _ := sysutil.AsFloat(last["y"]); y != 410 {
		t.Errorf("drag end y = %v, want 410 (center)", last["y"])
	}
}

func TestEvaluateScriptUIDExceptionFallback(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCDP("DOM.resolveNode", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{"object": map[string]any{"objectId": "obj-22"}})
	})
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{
			"exceptionDetails": map[string]any{
				"text": "Uncaught ReferenceError: nope is not defined",
			},
		})
	})

	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	_ = callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})

	errText := callToolError(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(el) => nope(el)",
		"args":     []any{map[string]any{"uid": "1_1"}},
	})
	if strings.TrimSpace(errText) == "" {
		t.Fatalf("evaluate_script returned empty error when exception.description was omitted")
	}
	if !strings.Contains(errText, "Uncaught ReferenceError: nope is not defined") {
		t.Fatalf("evaluate_script error = %q, want fallback to exceptionDetails.text", errText)
	}

	// Also verify that even if both description and text are absent, error is non-empty.
	mb.onCDP("Runtime.callFunctionOn", func(params map[string]any) map[string]any {
		return cdpOK(map[string]any{
			"exceptionDetails": map[string]any{},
		})
	})
	errText2 := callToolError(t, cs, "evaluate_script", map[string]any{
		"pageId":   1,
		"function": "(el) => el",
		"args":     []any{map[string]any{"uid": "1_1"}},
	})
	if strings.TrimSpace(errText2) == "" {
		t.Fatalf("evaluate_script returned empty error when both description and text were omitted")
	}
}
