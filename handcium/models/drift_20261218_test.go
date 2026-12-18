package models

// Tests pinning today's live pages (read through the Handcium bridge on
// 18 Dec 2026). Each fixture under testdata/ is the page's own answer, and
// each case proves the reader still turns that answer into the rows a
// person sees: the selectors may drift, the fixtures are what say so.
//
// The three drive cases prove one measured page fact: a tab the browser
// has parked in the background does not always let a CDP mouse press open
// the picker (Claude's menu never opened for a claimed-but-hidden tab on
// 18 Dec 2026, while the page's own click() opened it), so a silent menu
// is retried: the picker is read again, and the button is pressed in
// page.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return string(data)
}

// shortWaits keeps a drive test honest without spending the real page's
// waits: the sleeps are skipped and every wait is a few milliseconds.
func shortWaits(t *testing.T) {
	t.Helper()
	oldSleep, oldMenu, oldQuick, oldPicker := SwitchSleep, MenuWait, quickMenuWait, PickerWait
	SwitchSleep = func(time.Duration) {}
	MenuWait, quickMenuWait, PickerWait = 20*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() {
		SwitchSleep, MenuWait, quickMenuWait, PickerWait = oldSleep, oldMenu, oldQuick, oldPicker
	})
}

// constantTab answers every script with one fixture.
type constantTab struct{ answer string }

func (c *constantTab) JS(string) (any, error) { return c.answer, nil }
func (c *constantTab) CDP(string, map[string]any) (any, error) {
	return nil, nil
}

func TestChatGPTListFromTodayFixture(t *testing.T) {
	// The page's own answer, mapped the way ChatGPTList maps it.
	tab := &constantTab{answer: `{"ok":true,"items":[` +
		chatGPTItems(fixture(t, "chatgpt-models-2026-12-18.json")) + `]}`}
	entries, read := readModelList(tab)
	if !read {
		t.Fatal("the page's own model list must read")
	}
	if got, want := strings.Join(entryValues(entries), ","),
		"gpt-5-6,gpt-5-6-mini,gpt-6,gpt-6-mini,auto"; got != want {
		t.Fatalf("values = %s want %s", got, want)
	}
	if entries[0].Name != "GPT-5.6 Luna" || entries[4].Name != "Auto" {
		t.Fatalf("names = %q, %q", entries[0].Name, entries[4].Name)
	}
	if !strings.Contains(entries[4].Description, "right model") {
		t.Fatalf("Auto lost its line: %+v", entries[4])
	}
}

// Negative control: a page whose list call was refused is not a list. The
// refresh must fall back to the picker, never serve invented rows.
func TestReadModelListRefusesARefusedCall(t *testing.T) {
	tab := &constantTab{answer: `{"ok":false,"why":"the model list answered 401"}`}
	if entries, read := readModelList(tab); read || len(entries) != 0 {
		t.Fatalf("a refused list read as models: %+v", entries)
	}
}

func TestRefreshSiteReadsTheChatGPTListWhenTheComposerHasNoPicker(t *testing.T) {
	shortWaits(t)
	tab := &listOnlyTab{models: fixture(t, "chatgpt-models-2026-12-18.json")}
	entries, complete, err := RefreshSite(tab, "chatgpt")
	if err != nil || !complete {
		t.Fatalf("refresh: %v complete=%v", err, complete)
	}
	if len(entries) != 5 || entries[0].Value != "gpt-5-6" {
		t.Fatalf("entries = %+v", entries)
	}
	if tab.clicks != 0 {
		t.Fatalf("a page with no picker must not be clicked: %d clicks", tab.clicks)
	}
}

// listOnlyTab is today's ChatGPT page: no model control at all (the
// composer shows Add files, Think, Dictate, Start Voice), and its own
// list API is the only live source of model rows.
type listOnlyTab struct {
	models string
	clicks int
}

func (l *listOnlyTab) JS(script string) (any, error) {
	if strings.Contains(script, "backend-api/models") {
		return `{"ok":true,"items":[` + chatGPTItems(l.models) + `]}`, nil
	}
	return `{"ok":false}`, nil
}

func (l *listOnlyTab) CDP(string, map[string]any) (any, error) {
	l.clicks++
	return nil, nil
}

// chatGPTItems turns the fixture's models array into the rows the list
// script returns: name, then the page's own line, slug as the value.
func chatGPTItems(raw string) string {
	var doc struct {
		Models []struct {
			Slug        string `json:"slug"`
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return ""
	}
	items := make([]string, 0, len(doc.Models))
	for _, m := range doc.Models {
		row, _ := json.Marshal(map[string]any{
			"text":  m.Title + "\n" + m.Description,
			"slug":  m.Slug,
			"lines": []string{m.Title, m.Description},
		})
		items = append(items, string(row))
	}
	return strings.Join(items, ",")
}

func TestClaudeMenuFromTodayFixture(t *testing.T) {
	tab := &constantTab{answer: fixture(t, "claude-menu-2026-12-18.json")}
	rows, dropped, err := menuRows(tab, "claude")
	if err != nil {
		t.Fatal(err)
	}
	entries := ParseMenu("claude", rows)
	if got, want := strings.Join(entryValues(entries), ","),
		"fable-5-2,opus-5-5,sonnet-5-5,haiku-5-5"; got != want {
		t.Fatalf("values = %s want %s (rows %v)", got, want, rows)
	}
	// The Effort control, the submenu trigger and the plan note share the
	// popup; none of them is a model.
	joined := strings.Join(dropped, "|")
	for _, want := range []string{"Effort", "More models", "Fable is included"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("dropped = %v, want it to hold %q", dropped, want)
		}
	}
}

func TestGeminiMenuFromTodayFixture(t *testing.T) {
	tab := &constantTab{answer: fixture(t, "gemini-menu-2026-12-18.json")}
	rows, dropped, err := menuRows(tab, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	entries := ParseMenu("gemini", rows)
	// The page names its everyday mode Helium today; an earlier read the
	// same day said "4 Hydrogen". A name this build has never seen still
	// reads as itself, and the built-in Hydrogen row stays as the fallback.
	if got, want := strings.Join(entryValues(entries), ","),
		"auto,helium,neon,carbon"; got != want {
		t.Fatalf("values = %s want %s (rows %v)", got, want, rows)
	}
	// The attach rows share this one popup today.
	joined := strings.Join(dropped, "|")
	for _, want := range []string{"Upload files", "Add from Drive", "Thinking level"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("dropped = %v, want it to hold %q", dropped, want)
		}
	}
}

// Negative control, exactly the 18 Dec failure: the popup the old script
// opened held only the attach rows. It must not read as a model list.
func TestTheStaleAttachOnlyMenuIsNotAModelList(t *testing.T) {
	tab := &constantTab{answer: `{"ok":true,"items":[
		{"text":"Upload files","role":"menuitem","lines":["Upload files"]},
		{"text":"Add from Drive","role":"menuitem","lines":["Add from Drive"]}]}`}
	rows, dropped, err := menuRows(tab, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 || len(dropped) != 2 {
		t.Fatalf("an attach-only popup read as models: rows=%q dropped=%q", rows, dropped)
	}
}

func TestMistralMenuFromTodayFixture(t *testing.T) {
	tab := &constantTab{answer: fixture(t, "mistral-menu-2026-12-18.json")}
	rows, dropped, err := menuRows(tab, "mistral")
	if err != nil {
		t.Fatal(err)
	}
	entries := ParseMenu("mistral", rows)
	if got, want := strings.Join(entryValues(entries), ","),
		"fast,think,mistral-5-flash,mistral-5-nano,mistral-large-4"; got != want {
		t.Fatalf("values = %s want %s (rows %v)", got, want, rows)
	}
	if !strings.Contains(strings.Join(dropped, "|"), "Managed by Mistral") {
		t.Fatalf("the footer must never be a model: %v", dropped)
	}
}

// lateRowsTab paints its menu one row at a time, as Gemini does: the
// fourth row arrives after the first three.
type lateRowsTab struct {
	reads  int
	picker string
	menu   []string
}

func (l *lateRowsTab) JS(script string) (any, error) {
	switch {
	case strings.Contains(script, "ArrowRight"):
		return `{"ok":true}`, nil
	case strings.Contains(script, "menuitemradio"):
		l.reads++
		show := 3
		if l.reads > 1 {
			show = len(l.menu)
		}
		if show > len(l.menu) {
			show = len(l.menu)
		}
		return menuDoc(l.menu[:show]...), nil
	default:
		return l.picker, nil
	}
}

func (l *lateRowsTab) CDP(string, map[string]any) (any, error) { return nil, nil }

func TestAwaitMenuWaitsForRowsToSettle(t *testing.T) {
	shortWaits(t)
	tab := &lateRowsTab{
		picker: `{"ok":true,"label":"Neon","x":10,"y":20}`,
		menu: []string{
			menuItemJSON("Auto", "menuitemradio"),
			menuItemJSON("Everyday help\n4 Hydrogen", "menuitemradio"),
			menuItemJSON("Deeper analysis\n4 Neon", "menuitemradio"),
			menuItemJSON("Code and complex work\n4 Carbon", "menuitemradio"),
		},
	}
	rows, _, err := awaitMenu(tab, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("the menu's last row was lost: %v", rows)
	}
}

// shutMenuTab is a claimed-but-hidden tab: the CDP press lands on nothing,
// while the page's own click() opens the picker.
type shutMenuTab struct {
	menu    string
	open    bool
	clicks  int
	presses int
}

func (s *shutMenuTab) JS(script string) (any, error) {
	switch {
	case strings.Contains(script, "ArrowRight"):
		return `{"ok":true}`, nil
	case strings.Contains(script, "menuitemradio"):
		if s.open {
			return s.menu, nil
		}
		return `{"ok":false,"items":[]}`, nil
	case strings.Contains(script, "pointerdown"):
		s.presses++
		s.open = true
		return `{"ok":true}`, nil
	default:
		return `{"ok":true,"label":"Sonnet 5.5 Medium","x":10,"y":20}`, nil
	}
}

func (s *shutMenuTab) CDP(string, map[string]any) (any, error) {
	s.clicks++
	return nil, nil
}

func TestRefreshSitePressesTheTriggerWhenTheClickIsIgnored(t *testing.T) {
	shortWaits(t)
	tab := &shutMenuTab{menu: menuDoc(menuItemJSON("Sonnet 5.5", "menuitemradio"))}
	entries, _, err := RefreshSite(tab, "claude")
	if err != nil {
		t.Fatalf("a hidden tab's menu must still read: %v", err)
	}
	if len(entries) != 1 || entries[0].Value != "sonnet-5-5" {
		t.Fatalf("entries = %+v", entries)
	}
	if tab.presses == 0 {
		t.Fatal("the trigger was never pressed in page")
	}
}

// lateClickTab opens its menu only on the second CDP press, for a site
// whose picker has no in-page press (ChatGPT's old header button).
type lateClickTab struct {
	menu   string
	clicks int
}

func (l *lateClickTab) JS(script string) (any, error) {
	switch {
	case strings.Contains(script, "ArrowRight"):
		return `{"ok":true}`, nil
	case strings.Contains(script, "menuitemradio"):
		if l.clicks > 1 {
			return l.menu, nil
		}
		return `{"ok":false,"items":[]}`, nil
	case strings.Contains(script, ".click()"):
		return `{"ok":false}`, nil
	default:
		return `{"ok":true,"label":"6.2 High","x":10,"y":20}`, nil
	}
}

func (l *lateClickTab) CDP(string, map[string]any) (any, error) {
	l.clicks++
	return nil, nil
}

func TestRefreshSiteRetriesASilentClick(t *testing.T) {
	shortWaits(t)
	tab := &lateClickTab{menu: menuDoc(menuItemJSON("GPT-6", "menuitemradio"))}
	entries, _, err := RefreshSite(tab, "chatgpt")
	if err != nil {
		t.Fatalf("a menu that opens on the second press must read: %v", err)
	}
	if len(entries) != 1 || entries[0].Value != "gpt-6" {
		t.Fatalf("entries = %+v", entries)
	}
	if tab.clicks < 2 {
		t.Fatalf("the click was not retried: %d clicks", tab.clicks)
	}
}
