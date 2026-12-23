package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Use separate SDK clients and real overlapping HTTP claims. Both numbered
// pages are page 1, but they must resolve to different tabs in the same window.
func TestConcurrentMCPClientsShareOnlyTheBridge(t *testing.T) {
	a, b := New(), New()
	ids := map[string]int{a.owner: 101, b.owner: 202}
	urls := map[string]string{a.owner: "https://a.example/", b.owner: "https://b.example/"}
	var mu sync.Mutex
	owned := map[string]bool{}
	releases := map[string]int{}
	bothClaimed := make(chan struct{})
	serveScoped(t, func(w http.ResponseWriter, op map[string]any) {
		owner := strAny(op["agent"])
		id, url := ids[owner], urls[owner]
		row := map[string]any{
			"tabId": id, "windowId": 17, "ours": true, "ownerVerified": true, "url": url,
		}
		switch op["type"] {
		case "ensure_window":
			scopedSuccess(w, map[string]any{"windowId": 17})
			return
		case "claim":
			if op["windowId"] != float64(17) || op["url"] != url || op["active"] != false {
				t.Errorf("incorrect claim for client %s: %v", owner, op)
			}
			mu.Lock()
			if owned[owner] {
				t.Error("duplicate claim")
				mu.Unlock()
				w.WriteHeader(http.StatusConflict)
				return
			}
			owned[owner] = true
			if len(owned) == 2 {
				close(bothClaimed)
			}
			mu.Unlock()
			select {
			case <-bothClaimed:
				scopedSuccess(w, row)
			case <-time.After(5 * time.Second):
				t.Error("second MCP did not reach the same bridge concurrently")
				w.WriteHeader(http.StatusRequestTimeout)
			}
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if !owned[owner] {
			t.Errorf("client %s no longer owns a tab", owner)
			w.WriteHeader(http.StatusConflict)
			return
		}
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{row})
		case "activate_tab", "snapshot":
			if op["tabId"] != float64(id) || op["requireOwner"] != true {
				t.Errorf("client %s acted on the wrong tab: %v", owner, op)
			}
			if op["type"] == "activate_tab" {
				scopedSuccess(w, map[string]any{"tabId": id})
				return
			}
			scopedSuccess(w, map[string]any{
				"tabId": id, "ownerVerified": true, "snapshotId": "012345abcdef",
				"elements": []any{map[string]any{"ref": "e5", "role": "link", "name": url}},
			})
		case "release":
			releases[owner]++
			delete(owned, owner)
			scopedSuccess(w, map[string]any{
				"closed": []int{id}, "detached": []int{id}, "failedToClose": []int{},
				"failedToDetach": []int{}, "unattributed": []int{}, "windowRemoved": len(owned) == 0,
			})
		default:
			t.Errorf("unexpected command: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	}, a, b)

	ctx := context.Background()
	ca, cb := connectTestClient(t, a), connectTestClient(t, b)
	var claims sync.WaitGroup
	for s, client := range map[*Server]*mcp.ClientSession{a: ca, b: cb} {
		claims.Add(1)
		go func() {
			defer claims.Done()
			res, err := client.CallTool(ctx, &mcp.CallToolParams{
				Name: "claim", Arguments: map[string]any{"url": urls[s.owner]},
			})
			if err != nil || res.IsError {
				t.Errorf("claim: %+v %v", res, err)
			}
		}()
	}
	claims.Wait()
	snapshot := func(client *mcp.ClientSession, want string) {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{
			Name: "take_snapshot", Arguments: map[string]any{"pageId": 1},
		})
		if err != nil || res.IsError || len(res.Content) != 1 {
			t.Fatalf("snapshot: %+v %v", res, err)
		}
		if tc, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(tc.Text, want) {
			t.Fatalf("wrong client snapshot: %+v, want %s", res.Content, want)
		}
	}
	snapshot(ca, urls[a.owner])
	snapshot(cb, urls[b.owner])
	if res, err := ca.CallTool(ctx, &mcp.CallToolParams{Name: "close_session"}); err != nil || res.IsError {
		t.Fatalf("close A: %+v %v", res, err)
	}
	a.closeOnExit() // no second release after explicit close
	snapshot(cb, urls[b.owner])
	b.closeOnExit() // normal stdio disconnect, no explicit close
	b.closeOnExit()
	mu.Lock()
	defer mu.Unlock()
	if len(owned) != 0 || releases[a.owner] != 1 || releases[b.owner] != 1 {
		t.Fatalf("incorrect cleanup: owners=%v releases=%v", owned, releases)
	}
}

func TestOwnedScreenshotsAndUIDClick(t *testing.T) {
	const image = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+s5X0AAAAASUVORK5CYII="
	const first, second = "012345abcdef", "765432abcdef"
	var snapshots, captures, clicks atomic.Int32
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		if op["type"] == "list_tabs" {
			scopedSuccess(w, []any{
				map[string]any{"tabId": 101, "ownerVerified": true, "ours": true},
				map[string]any{"tabId": 202, "ownerVerified": true, "ours": true},
			})
			return
		}
		if op["tabId"] != float64(101) || op["requireOwner"] != true {
			t.Errorf("unexpected target: %v", op)
		}
		result := map[string]any{"tabId": 101, "ownerVerified": true}
		switch op["type"] {
		case "attach", "activate_tab":
			scopedSuccess(w, result)
			return
		case "snapshot":
			id := first
			if snapshots.Add(1) > 1 {
				id = second
			}
			result["snapshotId"] = id
			result["elements"] = []any{map[string]any{"ref": "e22", "role": "button", "name": "Confirm"}}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": id, "lease": 1, "scopedProtocol": lease.ScopedProtocol, "ok": true, "result": result,
			})
			return
		case "screenshot":
			result["base64"], result["format"] = image, "png"
			if op["format"] != "png" || op["quality"] != nil || op["filePath"] != nil {
				t.Errorf("unexpected capture: %v", op)
			}
			if n := captures.Add(1); n <= 2 {
				if op["fullPage"] != (n == 2) || op["backendNodeId"] != nil || op["snapshotId"] != nil {
					t.Errorf("unexpected viewport/full page mode: %v", op)
				}
				scopedSuccess(w, result)
				return
			}
			if op["fullPage"] != nil {
				t.Errorf("unexpected fullPage for element: %v", op)
			}
		case "uid_click":
			clicks.Add(1)
			if op["dblClick"] != true {
				t.Errorf("missing double click: %v", op)
			}
			result["clicked"], result["clicks"] = true, 2
		default:
			t.Errorf("unexpected command %v", op)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if op["backendNodeId"] != float64(22) || op["snapshotId"] != second {
			t.Errorf("element is not bound to new snapshot: %v", op)
		}
		result["backendNodeId"], result["snapshotId"] = 22, second
		scopedSuccess(w, result)
	})
	cs := connectTestClient(t, s)
	call := func(name string, args map[string]any, wantError bool) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError != wantError {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		return res
	}
	call("take_snapshot", map[string]any{"pageId": 1}, false)
	call("take_snapshot", map[string]any{"pageId": 1}, false)
	call("click", map[string]any{"uid": "1_1"}, true) // cannot recycle an old uid
	call("click", map[string]any{"uid": "1_2", "pageId": 2}, true)
	call("take_screenshot", map[string]any{"uid": "1_2", "fullPage": true}, true)
	for _, args := range []map[string]any{{"pageId": 1}, {"fullPage": true}, {"uid": "1_2"}} {
		res := call("take_screenshot", args, false)
		if len(res.Content) != 1 {
			t.Fatalf("unexpected image result: %+v", res)
		}
		img, ok := res.Content[0].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/png" || len(img.Data) == 0 {
			t.Fatalf("expected inline PNG: %+v", res.Content)
		}
	}
	call("click", map[string]any{"uid": "1_2", "dblClick": true}, false)
	call("click", map[string]any{"uid": "1_2"}, true) // consumed
	if clicks.Load() != 1 || captures.Load() != 3 {
		t.Fatalf("unexpected command totals: clicks=%d screenshots=%d", clicks.Load(), captures.Load())
	}
}

func TestUIDFillAndHoverConsumeVerifiedSnapshot(t *testing.T) {
	const ref = "123456abcdef"
	const text = "sample text reserved for the selected field"
	for _, mode := range []string{"single", "multiple", "hover", "partial", "rejected", "wrong receipt"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
				if op["type"] == "list_tabs" {
					scopedSuccess(w, []any{map[string]any{"tabId": 101, "ownerVerified": true, "ours": true}})
					return
				}
				calls.Add(1)
				if op["tabId"] != float64(101) || op["requireOwner"] != true || op["snapshotId"] != ref {
					t.Error("action missing its verified target")
				}
				result := map[string]any{"tabId": 101, "ownerVerified": true, "snapshotId": ref}
				if mode == "hover" {
					if op["type"] != "uid_hover" || op["backendNodeId"] != float64(22) {
						t.Error("unexpected hover target")
					}
					result["hovered"], result["backendNodeId"] = true, 22
					scopedSuccess(w, result)
					return
				}
				fields, _ := op["fields"].([]any)
				if op["type"] != "uid_fill" || len(fields) == 0 {
					t.Error("missing typed fields")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				want := []int{22}
				if mode == "multiple" || mode == "partial" {
					want = append(want, 23)
				}
				if len(fields) != len(want) {
					t.Error("wrong number of fields")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				for i, f := range fields {
					field, _ := f.(map[string]any)
					if len(field) != 2 || field["backendNodeId"] != float64(want[i]) || field["value"] != text {
						t.Error("wrong field or value")
					}
				}
				switch mode {
				case "rejected":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"ok": false, "scopedProtocol": lease.ScopedProtocol, "error": text,
					})
					return
				case "wrong receipt":
					result["snapshotId"] = "000000000000"
				case "partial":
					want = want[:1]
				}
				result["filled"] = want
				scopedSuccess(w, result)
			})
			page, tab := int64(1), int64(101)
			s.pages[page], s.tabToPage[tab] = tab, page
			s.current, s.attachedTab, s.activated[tab] = &page, &tab, true
			s.snapshots[page], s.uids["1_1"], s.uids["1_2"] = ref, 22, 23
			var out string
			var err error
			switch mode {
			case "hover":
				out, err = s.hover(hoverIn{UID: "1_1"})
			case "multiple", "partial":
				out, err = s.fillForm(fillFormIn{Elements: []formElement{{"1_1", text}, {"1_2", text}}})
			default:
				out, err = s.fill(nil, "1_1", text, false)
			}
			wantErr := mode == "partial" || mode == "rejected" || mode == "wrong receipt"
			if (err != nil) != wantErr || strings.Contains(out, text) || (err != nil && strings.Contains(err.Error(), text)) {
				t.Error("incorrect action status or leaked input")
			}
			if calls.Load() != 1 || len(s.uids) != 0 || len(s.snapshots) != 0 {
				t.Fatal("action retried or retained its old snapshot")
			}
		})
	}
}

func TestUIDFillValidatesWholeBatchBeforeSelection(t *testing.T) {
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		t.Error("invalid form triggered a command")
		w.WriteHeader(http.StatusBadRequest)
	})
	s.snapshots[1], s.snapshots[2] = "123456abcdef", "abcdef012345"
	s.uids["1_1"], s.uids["2_2"] = 1, 2
	for _, items := range [][]formElement{
		{{"1_1", "first"}, {"2_2", "other page"}},
		{{"1_1", "first"}, {"1_1", "duplicate"}},
		{{"1_1", strings.Repeat("é", 2049)}},
		make([]formElement, 33),
	} {
		if _, err := s.fillForm(fillFormIn{Elements: items}); err == nil {
			t.Fatal("invalid form accepted")
		}
	}
}

func TestCloseSessionIsOneRelease(t *testing.T) {
	var requests atomic.Int32
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		requests.Add(1)
		if op["type"] != "release" || op["windowId"] != float64(17) || op["requireOwner"] != true || len(op) != 4 {
			t.Errorf("unexpected cleanup: %v", op)
		}
		scopedSuccess(w, map[string]any{
			"closed": []int{101}, "detached": []int{101}, "failedToClose": []int{},
			"failedToDetach": []int{}, "unattributed": []int{888}, "windowRemoved": true,
		})
	})
	tab, win := int64(101), int64(17)
	s.attachedTab, s.window = &tab, &win
	cs := connectTestClient(t, s)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "close_session"})
	if err != nil || res.IsError {
		t.Fatalf("error closing: %+v %v", res, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if requests.Load() != 1 || s.attachedTab != nil || s.window != nil {
		t.Fatalf("expected one confirmed release and no detach; calls=%d", requests.Load())
	}
}

func TestCleanupRetainsPointersForFailures(t *testing.T) {
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		if op["type"] != "release" {
			t.Errorf("unexpected cleanup: %v", op)
		}
		scopedSuccess(w, map[string]any{
			"closed": []int{101}, "detached": []int{101}, "failedToClose": []int{102},
			"failedToDetach": []int{102}, "unattributed": []int{888}, "windowRemoved": false,
			"why": "cleanup incomplete", "sharedWith": []int{103},
		})
	})
	tab, win := int64(102), int64(17)
	s.attachedTab, s.window = &tab, &win
	s.pages[1], s.tabToPage[101] = 101, 1
	out, err := s.release(false)
	if err != nil || s.attachedTab != &tab || s.window != &win || len(s.pages) != 0 || len(s.tabToPage) != 0 {
		t.Fatalf("incorrect state after partial cleanup: %+v %v", out, err)
	}
	want := map[string]any{
		"closed": []int64{101}, "detached": []int64{101}, "failedToClose": []int64{102},
		"failedToDetach": []int64{102}, "unattributed": []int64{888}, "windowRemoved": false,
		"why": "cleanup incomplete", "sharedWith": []int64{103}, "complete": false,
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("cleanup receipt lost details: %+v", out)
	}
}

func TestDetachUsesExactTabOnce(t *testing.T) {
	var requests atomic.Int32
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		requests.Add(1)
		if op["type"] != "detach" || op["tabId"] != float64(101) || op["requireOwner"] != true {
			t.Errorf("wrong detach target: %v", op)
		}
		scopedSuccess(w, map[string]any{"detached": []int{101}, "failedToDetach": []int{}})
	})
	tab := int64(101)
	s.attachedTab = &tab
	cs := connectTestClient(t, s)
	for i := 0; i < 2; i++ {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "detach"})
		if err != nil || res.IsError {
			t.Fatalf("error detaching: %+v %v", res, err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if requests.Load() != 1 || s.attachedTab != nil {
		t.Fatalf("expected exactly one scoped detach; calls=%d", requests.Load())
	}
}

func TestDetachRefusesUnconfirmedReplyWithoutReplay(t *testing.T) {
	for _, mode := range []string{
		"redirect", "404", "legacy", "wrong version", "bad ok", "late", "missing lists",
		"wrong tab", "failure", "conflict", "missing id", "bad lease",
	} {
		t.Run(mode, func(t *testing.T) {
			var requests atomic.Int32
			s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
				requests.Add(1)
				result := map[string]any{"detached": []int{101}, "failedToDetach": []int{}}
				reply := map[string]any{"id": "012345abcdef", "lease": 1, "ok": true, "scopedProtocol": lease.ScopedProtocol, "result": result}
				switch mode {
				case "redirect":
					w.Header().Set("Location", "/request")
					w.WriteHeader(http.StatusTemporaryRedirect)
					return
				case "404":
					w.WriteHeader(http.StatusNotFound)
					return
				case "legacy":
					delete(reply, "scopedProtocol")
				case "wrong version":
					reply["scopedProtocol"] = "handcium.scoped.v0"
				case "missing id":
					delete(reply, "id")
				case "bad lease":
					reply["lease"] = 0
				case "bad ok":
					reply["ok"] = "true"
				case "late":
					reply["ok"], reply["code"] = false, "ERR_SCOPED_UNCONFIRMED"
					reply["error"] = "scoped command outcome unconfirmed; do not replay"
				case "missing lists":
					delete(result, "failedToDetach")
				case "wrong tab":
					result["detached"] = []int{999}
				case "failure":
					result["detached"], result["failedToDetach"] = []int{}, []int{101}
				case "conflict":
					reply["error"] = "failed"
				}
				_ = json.NewEncoder(w).Encode(reply)
			})
			tab := int64(101)
			s.attachedTab = &tab
			if _, err := s.callDetachLocked(); err == nil || s.attachedTab != &tab || requests.Load() != 1 {
				t.Fatalf("unconfirmed cleanup changed selection or retried: %v (%d calls)", err, requests.Load())
			}
		})
	}
}

func TestMCPRejectsUnscopedBeforeDispatch(t *testing.T) {
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		t.Errorf("dispatched forbidden operation: %v", op)
		w.WriteHeader(http.StatusBadRequest)
	})
	tab := int64(101)
	s.attachedTab = &tab
	for _, op := range []map[string]any{
		{"type": "detach"}, {"type": "detach", "tabId": 0}, {"type": "detach", "tabId": 1.5},
		{"type": "release", "agent": "other"}, {"type": "release", "includeRecovered": true},
		{"type": "attach", "tabId": 101, "force": true}, {"type": "claim"}, {"type": "create_tab"},
		{"type": "cdp", "method": "Network.getResponseBody"}, {"type": "dom_read"},
		{"type": "network", "agent": "other"}, {"type": "record"}, {"type": "uid_drag"}, {"type": "upload_file"},
	} {
		if _, err := s.call(op, 1); err == nil {
			t.Errorf("accepted forbidden operation: %v", op)
		}
	}
	if _, err := s.release(true); err == nil {
		t.Error("accepted recovered release")
	}
	if _, err := s.evaluate(evaluateIn{
		Function: "el => el.tagName",
		Args:     []any{map[string]any{"uid": "e1"}},
	}); err == nil || !strings.Contains(err.Error(), "expired uid") {
		t.Errorf("accepted uid evaluate_script before dispatch: %v", err)
	}
}

func TestUntrustedTabOrClaimCannotSelectPage(t *testing.T) {
	s := newScopedFixture(t, func(w http.ResponseWriter, op map[string]any) {
		switch op["type"] {
		case "list_tabs":
			scopedSuccess(w, []any{map[string]any{"tabId": 101, "windowId": 17, "ours": true}})
		case "ensure_window":
			scopedSuccess(w, map[string]any{"windowId": 17})
		case "claim":
			if op["windowId"] != float64(17) || op["active"] != false || op["url"] != "about:blank" {
				t.Errorf("unexpected claim: %v", op)
			}
			scopedSuccess(w, map[string]any{"tabId": 102, "windowId": 18, "ours": true, "ownerVerified": true})
		default:
			t.Errorf("unexpected operation: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	tab := int64(101)
	if _, err := s.claim(claimIn{TabID: &tab}); err == nil || !strings.Contains(err.Error(), "unverified tab") {
		t.Fatalf("unverified list accepted: %v", err)
	}
	if _, err := s.claim(claimIn{}); err == nil || !strings.Contains(err.Error(), "claim unconfirmed") {
		t.Fatalf("wrong window accepted: %v", err)
	}
	if s.attachedTab != nil {
		t.Fatal("unconfirmed claim changed selection")
	}
	// The leased window, never the unconfirmed one, stays known for close_session.
	if s.window == nil || *s.window != 17 {
		t.Fatalf("window = %v, want the leased 17", s.window)
	}
}

// Per-agent window lease (15 Dec 2026): each server's owner is stamped on
// ensure+claim, two servers receive different leased windows, a third is
// refused at the extension cap, and release carries its own exact windowId.
func TestScopedClientsGetDistinctLeasedWindowsAndThirdIsRefused(t *testing.T) {
	a, b, c := New(), New(), New()
	tabs := map[string]int{a.owner: 101, b.owner: 202}
	var mu sync.Mutex
	nextWindow := int64(70)
	leased := map[string]int64{}
	serveScoped(t, func(w http.ResponseWriter, op map[string]any) {
		owner := strAny(op["agent"])
		switch op["type"] {
		case "ensure_window":
			mu.Lock()
			if win, ok := leased[owner]; ok {
				mu.Unlock()
				scopedSuccess(w, map[string]any{"windowId": win})
				return
			}
			if len(leased) >= 2 {
				mu.Unlock()
				scopedSuccess(w, map[string]any{
					"refused": true,
					"reason":  "window capacity (2) reached",
					"fix":     "wait for a helper to release its window",
					"windows": []int64{70, 71},
				})
				return
			}
			win := nextWindow
			nextWindow++
			leased[owner] = win
			mu.Unlock()
			scopedSuccess(w, map[string]any{"windowId": win})
		case "claim":
			mu.Lock()
			win := leased[owner]
			mu.Unlock()
			if op["windowId"] != float64(win) {
				t.Errorf("claim for %s escaped its leased window: %v want %d", owner, op, win)
			}
			scopedSuccess(w, map[string]any{
				"tabId": tabs[owner], "windowId": win, "ours": true, "ownerVerified": true,
			})
		case "release":
			mu.Lock()
			win := leased[owner]
			mu.Unlock()
			if op["windowId"] != float64(win) {
				t.Errorf("release for %s named the wrong window: %v want %d", owner, op, win)
			}
			scopedSuccess(w, map[string]any{
				"closed": []int{tabs[owner]}, "detached": []int{tabs[owner]},
				"failedToClose": []int{}, "failedToDetach": []int{}, "unattributed": []int{},
				"windowRemoved": true,
			})
		default:
			t.Errorf("unexpected operation: %v", op)
			w.WriteHeader(http.StatusBadRequest)
		}
	}, a, b, c)

	urlA, urlB := "https://a.example/", "https://b.example/"
	if _, err := a.claim(claimIn{URL: &urlA}); err != nil {
		t.Fatalf("claim A: %v", err)
	}
	if _, err := b.claim(claimIn{URL: &urlB}); err != nil {
		t.Fatalf("claim B: %v", err)
	}
	if a.window == nil || b.window == nil || *a.window == *b.window {
		t.Fatalf("clients share a window: a=%v b=%v", a.window, b.window)
	}
	if _, err := c.claim(claimIn{}); err == nil ||
		!strings.Contains(err.Error(), "window capacity (2) reached") ||
		!strings.Contains(err.Error(), "wait for a helper") {
		t.Fatalf("third helper at cap 2: err=%v", err)
	}
	if c.window != nil || c.attachedTab != nil {
		t.Fatal("refused third helper changed selection")
	}
	out, err := a.release(false)
	if err != nil || out["complete"] != true || out["windowRemoved"] != true {
		t.Fatalf("release A: out=%v err=%v", out, err)
	}
}
