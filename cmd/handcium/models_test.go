package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/handcium/models"
)

func shortenModelWaits(t *testing.T) {
	t.Helper()
	origPicker := models.PickerWait
	origMenu := models.MenuWait
	origSleep := models.SwitchSleep
	models.PickerWait = 5 * time.Millisecond
	models.MenuWait = 5 * time.Millisecond
	models.SwitchSleep = func(time.Duration) {}
	t.Cleanup(func() {
		models.PickerWait = origPicker
		models.MenuWait = origMenu
		models.SwitchSleep = origSleep
	})
}

func TestRunModelsArgValidation(t *testing.T) {
	cases := [][]string{
		nil,
		{},
		{"list"},
		{"refresh", "--bogus"},
	}
	for _, args := range cases {
		var code int
		_, stderr := captureOutput(t, func() {
			code = runModels(args)
		})
		if code != 2 {
			t.Fatalf("runModels(%v) = %d, want 2", args, code)
		}
		if !strings.Contains(stderr, "usage: handcium models refresh [--json]") {
			t.Fatalf("runModels(%v) stderr = %q, want usage", args, stderr)
		}
	}
}

func TestRunModelsAllSitesFail(t *testing.T) {
	shortenModelWaits(t)
	cachePath := filepath.Join(t.TempDir(), "models-cache.json")
	t.Setenv("HANDCIUM_MODELS_CACHE", cachePath)

	setupMockBridge(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": false, "error": "claim failed for test"})
	})

	// Text output
	var code int
	stdout, _ := captureOutput(t, func() {
		code = runModels([]string{"refresh"})
	})
	if code != 1 {
		t.Fatalf("runModels(all fail text) = %d, want 1", code)
	}
	if !strings.Contains(stdout, "FAILED:") || !strings.Contains(stdout, "cache: not written (no site was read)") {
		t.Fatalf("unexpected text output:\n%s", stdout)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("cache file should not be written when all sites fail, stat err = %v", err)
	}

	// JSON output
	stdout, _ = captureOutput(t, func() {
		code = runModels([]string{"refresh", "--json"})
	})
	if code != 1 {
		t.Fatalf("runModels(all fail json) = %d, want 1", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("unmarshal json output: %v\n%s", err, stdout)
	}
	if doc["read"] != float64(0) || doc["written"] != false {
		t.Fatalf("json doc = %#v, want read=0 written=false", doc)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("cache file should not be written when all sites fail (json), stat err = %v", err)
	}
}

func TestRunModelsRefreshMixedTextAndJSON(t *testing.T) {
	shortenModelWaits(t)

	// Build menu items that cover every built-in model for mistral (complete) + a brand-new model,
	// plus a partial list for chatgpt, a refresh failure for claude, and a claim failure for gemini.
	mistralCatalog := models.Catalog("mistral")
	mistralItems := make([]map[string]any, 0, len(mistralCatalog)+1)
	for _, e := range mistralCatalog {
		mistralItems = append(mistralItems, map[string]any{
			"role": "menuitemradio",
			"text": e.Name + "\n" + e.Description,
		})
	}
	mistralItems = append(mistralItems, map[string]any{
		"role": "menuitemradio",
		"text": "Mistral Fresh 99\nBrand new test model",
	})
	mistralMenuBytes, _ := json.Marshal(map[string]any{"items": mistralItems})

	chatgptMenuBytes, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{"role": "menuitemradio", "text": "GPT-5.2\nPartial menu row"},
		},
	})

	var mu sync.Mutex
	evalCounts := map[int]int{}
	tabSite := map[int]string{}
	nextTab := 10

	setupMockBridge(t, func(w http.ResponseWriter, r *http.Request) {
		var req bridgeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch req.Cmd["type"] {
		case "claim":
			u, _ := req.Cmd["url"].(string)
			switch {
			case strings.Contains(u, "gemini"):
				writeJSON(w, map[string]any{"ok": false, "error": "gemini tab unavailable"})
				return
			case strings.Contains(u, "chatgpt"):
				nextTab++
				tabSite[nextTab] = "chatgpt"
			case strings.Contains(u, "claude"):
				nextTab++
				tabSite[nextTab] = "claude"
			case strings.Contains(u, "mistral"):
				nextTab++
				tabSite[nextTab] = "mistral"
			}
			writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"tabId": nextTab, "windowId": 1}})
		case "activate_tab":
			writeJSON(w, map[string]any{"ok": true, "result": map[string]any{}})
		case "cdp":
			writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"result": map[string]any{}}})
		case "close_tab":
			id := toInt(req.Cmd["tabId"])
			if tabSite[id] == "chatgpt" {
				// Return invalid JSON to trigger a Post error on close_tab.
				_, _ = w.Write([]byte("{bad json"))
				return
			}
			writeJSON(w, map[string]any{"ok": true, "result": map[string]any{}})
		case "eval":
			id := toInt(req.Cmd["tabId"])
			site := tabSite[id]
			evalCounts[id]++
			n := evalCounts[id]
			if site == "claude" {
				// No picker found -> RefreshSite fails.
				writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"value": `{"ok":false,"why":"no picker"}`}})
				return
			}
			switch n {
			case 1:
				// AwaitComposer
				writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"value": `{"ok":true}`}})
			case 2:
				// awaitPicker / Page
				writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"value": `{"ok":true,"label":"Model","x":100,"y":200}`}})
			default:
				// menuRows
				if site == "mistral" {
					writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"value": string(mistralMenuBytes)}})
				} else {
					writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"value": string(chatgptMenuBytes)}})
				}
			}
		}
	})

	// Text mode
	cachePath := filepath.Join(t.TempDir(), "models-cache.json")
	t.Setenv("HANDCIUM_MODELS_CACHE", cachePath)
	var code int
	stdout, _ := captureOutput(t, func() {
		code = runModels([]string{"refresh"})
	})
	if code != 0 {
		t.Fatalf("runModels(mixed text) = %d, want 0\nstdout:\n%s", code, stdout)
	}
	for _, want := range []string{
		"HANDCIUM model refresh",
		"chatgpt",
		"partial (built-in list fills gaps)",
		"(tab close failed:",
		"claude    FAILED:",
		"gemini    FAILED:",
		"mistral",
		"complete",
		"new: ",
		"cache: " + cachePath,
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("text output missing %q:\n%s", want, stdout)
		}
	}

	loaded := models.LoadCache()
	if _, ok := loaded.Sites["chatgpt"]; !ok {
		t.Fatalf("cache missing chatgpt: %#v", loaded.Sites)
	}
	if sc, ok := loaded.Sites["mistral"]; !ok || !sc.Complete {
		t.Fatalf("cache mistral = %#v, want complete=true", sc)
	}

	// JSON mode
	cachePath2 := filepath.Join(t.TempDir(), "models-cache-json.json")
	t.Setenv("HANDCIUM_MODELS_CACHE", cachePath2)
	stdout, _ = captureOutput(t, func() {
		code = runModels([]string{"refresh", "--json"})
	})
	if code != 0 {
		t.Fatalf("runModels(mixed json) = %d, want 0\nstdout:\n%s", code, stdout)
	}
	var doc struct {
		Sites     []refreshResult `json:"sites"`
		CachePath string          `json:"cachePath"`
		Read      int             `json:"read"`
		Written   bool            `json:"written"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, stdout)
	}
	if doc.Read != 2 || !doc.Written || doc.CachePath != cachePath2 {
		t.Fatalf("json summary = %+v, want read=2 written=true cachePath=%s", doc, cachePath2)
	}
	if len(doc.Sites) != 4 {
		t.Fatalf("len(doc.Sites) = %d, want 4", len(doc.Sites))
	}

	// Cache save failure (parent path is a regular file).
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	badCache := filepath.Join(blocker, "models-cache.json")
	t.Setenv("HANDCIUM_MODELS_CACHE", badCache)

	stdout, _ = captureOutput(t, func() {
		code = runModels([]string{"refresh"})
	})
	if code != 1 {
		t.Fatalf("runModels(save error text) = %d, want 1", code)
	}
	if !strings.Contains(stdout, "NOT written:") {
		t.Fatalf("expected NOT written in text output:\n%s", stdout)
	}

	stdout, _ = captureOutput(t, func() {
		code = runModels([]string{"refresh", "--json"})
	})
	if code != 1 {
		t.Fatalf("runModels(save error json) = %d, want 1", code)
	}
	var errDoc map[string]any
	if err := json.Unmarshal([]byte(stdout), &errDoc); err != nil {
		t.Fatalf("unmarshal saveError json: %v", err)
	}
	if errDoc["written"] != false || errDoc["saveError"] == nil {
		t.Fatalf("expected written=false and saveError in %#v", errDoc)
	}
}
