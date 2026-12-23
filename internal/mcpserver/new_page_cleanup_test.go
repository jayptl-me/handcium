package mcpserver

import (
	"strings"
	"testing"
)

const unavailable = "ERR_TARGET_UNAVAILABLE: no connected worker matches the requested profile"

func refusedCmd(map[string]any) map[string]any {
	return map[string]any{"ok": false, "error": unavailable}
}

func claims77(map[string]any) map[string]any {
	return map[string]any{"ok": true, "result": map[string]any{"tabId": 77}}
}

// The claim step opens the tab, so a later step that fails must not leave it
// behind an error that does not mention it.
func TestNewPageClosesItsTabWhenALaterStepFails(t *testing.T) {
	for _, step := range []string{"list_tabs", "tab never listed", "activate_tab"} {
		t.Run(step, func(t *testing.T) {
			mb := newMockBridge(t)
			mb.onCmd("claim", claims77)
			if step == "tab never listed" {
				mb.setTabs()
			} else {
				mb.setTabs(map[string]any{"tabId": 77, "windowId": 10, "url": "https://example.com/"})
				mb.onCmd(step, refusedCmd)
			}
			s := newTestServer(t, mb)
			_, err := s.newPage(newPageIn{URL: "https://example.com", Timeout: 2})
			if err == nil {
				t.Fatal("new_page succeeded, want the failed step's error")
			}
			if step != "tab never listed" && !strings.Contains(err.Error(), unavailable) {
				t.Fatalf("error %q lost the real reason", err)
			}
			closes := mb.cmdsOfType("close_tab")
			if len(closes) != 1 || intVal(closes[0]["tabId"]) != 77 {
				t.Fatalf("close_tab calls = %v, want exactly tab 77", closes)
			}
			if s.attachedTab != nil || s.current != nil {
				t.Fatal("the closed tab is still selected")
			}
		})
	}
}

func TestNewPageNamesTheTabItCouldNotClose(t *testing.T) {
	mb := newMockBridge(t)
	mb.onCmd("claim", claims77)
	mb.onCmd("list_tabs", refusedCmd)
	mb.onCmd("close_tab", refusedCmd)
	s := newTestServer(t, mb)
	_, err := s.newPage(newPageIn{URL: "https://example.com", Timeout: 2})
	if err == nil || !strings.Contains(err.Error(), unavailable) ||
		!strings.Contains(err.Error(), "tab 77") || !strings.Contains(err.Error(), "close_session") {
		t.Fatalf("error = %v, want the reason, the tab and close_session", err)
	}
}

func TestFailedClaimStillReleasesItsWindow(t *testing.T) {
	for name, claim := range map[string]func(map[string]any) map[string]any{
		"refused": refusedCmd,
		"unconfirmed": func(map[string]any) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"tabId": 77, "ours": false}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			mb := newMockBridge(t)
			mb.onCmd("claim", claim)
			s := newTestServer(t, mb)
			if _, err := s.newPage(newPageIn{URL: "https://example.com", Timeout: 2}); err == nil {
				t.Fatal("new_page succeeded, want the claim error")
			}
			if _, err := s.release(false); err != nil {
				t.Fatal(err)
			}
			rel := mb.cmdsOfType("release")
			if len(rel) != 1 || intVal(rel[0]["windowId"]) != 10 {
				t.Fatalf("release = %v, want the leased window 10", rel)
			}
		})
	}
}
