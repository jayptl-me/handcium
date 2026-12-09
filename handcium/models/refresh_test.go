package models

// Tests for the model refresh + dated cache (Jay's pick, 9 Dec 2026).
// Every case pins one honesty rule: the page's own rows win, the built-in
// list fills what the page did not show, and a bad cache never empties the
// picker.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "handcium-models-test")
	if err == nil {
		os.Setenv("HANDCIUM_MODELS_CACHE", filepath.Join(dir, "models-cache.json"))
	}
	code := m.Run()
	if err == nil {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}

func TestParseMenuRows(t *testing.T) {
	cases := []struct {
		site string
		row  string
		want Entry
	}{
		{"chatgpt", "Instant\nFastest for everyday answers",
			Entry{"auto", "Instant", "Fastest for everyday answers"}},
		{"chatgpt", "GPT-6.2\nTop menu", Entry{"gpt-6-2", "GPT-6.2", "Top menu"}},
		{"chatgpt", "GPT-7 Nova\nA new model", Entry{"gpt-7-nova", "GPT-7 Nova", "A new model"}},
		{"claude", "Sonnet 5.5\nMost efficient", Entry{"sonnet-5-5", "Sonnet 5.5", "Most efficient"}},
		{"mistral", "Think\nHandle complex tasks", Entry{"think", "Think", "Handle complex tasks"}},
	}
	for _, c := range cases {
		got := ParseMenu(c.site, []string{c.row})
		if len(got) != 1 {
			t.Fatalf("%s %q: %d rows", c.site, c.row, len(got))
		}
		if got[0].Value != c.want.Value || got[0].Name != c.want.Name {
			t.Fatalf("%s %q = %+v want %+v", c.site, c.row, got[0], c.want)
		}
		if !strings.Contains(got[0].Description, c.want.Description) {
			t.Fatalf("%s %q desc = %q", c.site, c.row, got[0].Description)
		}
	}
}

func TestParseMenuKeepsLockedAndSkipsSubmenu(t *testing.T) {
	rows := []string{
		"Fable 5.2\nPro, Max, or Ultra\nUpgrade",
		"More models",
		"Older models",
	}
	got := ParseMenu("claude", rows)
	if len(got) != 1 || got[0].Value != "fable-5-2" {
		t.Fatalf("locked parse = %+v", got)
	}
	if !Locked(got[0].Description) {
		t.Fatalf("locked row lost its state: %+v", got[0])
	}
}

func TestParseMenuGeminiValueFromDescription(t *testing.T) {
	got := ParseMenu("gemini", []string{"Everyday help\nHydrogen"})
	if len(got) != 1 || got[0].Value != "hydrogen" {
		t.Fatalf("gemini parse = %+v", got)
	}
}

func TestParseMenuDuplicateRowsKeepFirst(t *testing.T) {
	got := ParseMenu("chatgpt", []string{"GPT-6.2\nTop menu", "GPT-6.2\nAgain"})
	if len(got) != 1 || got[0].Description != "Top menu" {
		t.Fatalf("duplicate parse = %+v", got)
	}
}

func TestMergeCatalogComplete(t *testing.T) {
	static := []Entry{
		{"auto", "Auto", "built-in auto"},
		{"gpt-6-2", "GPT-6.2", "built-in 6.2"},
	}
	c := SiteCache{Complete: true, Entries: []CachedEntry{
		{"auto", "Instant", "page default"},
		{"gpt-7-nova", "GPT-7 Nova", "new row"},
	}}
	got := mergeCatalog("chatgpt", static, c)
	values := []string{}
	for _, e := range got {
		values = append(values, e.Value)
	}
	if strings.Join(values, ",") != "auto,gpt-7-nova" {
		t.Fatalf("complete merge = %v", values)
	}
	// A row the catalog already knows keeps its curated name.
	if got[0].Name != "Auto" {
		t.Fatalf("curated name lost: %+v", got[0])
	}
}

func TestMergeCatalogPartialFillsGaps(t *testing.T) {
	static := []Entry{
		{"auto", "Auto", "d"},
		{"gpt-6-2", "GPT-6.2", "d"},
	}
	c := SiteCache{Complete: false, Entries: []CachedEntry{
		{"gpt-7-nova", "GPT-7 Nova", "new row"},
	}}
	got := mergeCatalog("chatgpt", static, c)
	values := []string{}
	for _, e := range got {
		values = append(values, e.Value)
	}
	if strings.Join(values, ",") != "gpt-7-nova,auto,gpt-6-2" {
		t.Fatalf("partial merge = %v", values)
	}
}

func TestMergeCatalogKeepsDefault(t *testing.T) {
	static := []Entry{{"auto", "Auto", "d"}, {"gpt-6-2", "GPT-6.2", "d"}}
	c := SiteCache{Complete: true, Entries: []CachedEntry{{"gpt-6-2", "GPT-6.2", "d"}}}
	got := mergeCatalog("chatgpt", static, c)
	last := got[len(got)-1]
	if last.Value != "auto" {
		t.Fatalf("default dropped from complete merge: %+v", got)
	}
}

func TestCatalogServesCacheAndFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models-cache.json")
	t.Setenv("HANDCIUM_MODELS_CACHE", path)
	ReloadCache()

	if got := Values("chatgpt"); strings.Join(got, ",") != strings.Join(StaticValues("chatgpt"), ",") {
		t.Fatalf("no cache must serve built-ins, got %v", got)
	}

	if err := SaveCache(Cache{Sites: map[string]SiteCache{
		"chatgpt": {Complete: true, Entries: []CachedEntry{{"gpt-7-nova", "GPT-7 Nova", "new"}}},
	}}); err != nil {
		t.Fatal(err)
	}
	ReloadCache()
	got := Values("chatgpt")
	if got[0] != "gpt-7-nova" || got[len(got)-1] != "auto" {
		t.Fatalf("cache not served: %v", got)
	}

	// An unreadable cache is the built-in list, never an empty picker.
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	ReloadCache()
	if got := Values("gemini"); strings.Join(got, ",") != strings.Join(StaticValues("gemini"), ",") {
		t.Fatalf("bad cache must fall back, got %v", got)
	}
}

func TestSaveCacheKeepsBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models-cache.json")
	t.Setenv("HANDCIUM_MODELS_CACHE", path)
	if err := SaveCache(Cache{Sites: map[string]SiteCache{"chatgpt": {Entries: []CachedEntry{{"a", "A", ""}}}}}); err != nil {
		t.Fatal(err)
	}
	if err := SaveCache(Cache{Sites: map[string]SiteCache{"chatgpt": {Entries: []CachedEntry{{"b", "B", ""}}}}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatal("backup missing:", err)
	}
	if !strings.Contains(string(data), `"a"`) {
		t.Fatalf("backup holds the wrong copy: %s", data)
	}
}

// menuTab scripts the page: the picker read, the open menu before and
// after a submenu opens, and the expand trigger.
type menuTab struct {
	label    string
	first    string
	after    string
	expanded bool
	clicks   int
}

func (m *menuTab) JS(script string) (any, error) {
	switch {
	case strings.Contains(script, "ArrowRight"):
		m.expanded = true
		return `{"ok":true}`, nil
	case strings.Contains(script, "menuitemradio"):
		if m.expanded && m.after != "" {
			return m.after, nil
		}
		return m.first, nil
	default:
		b, _ := json.Marshal(map[string]any{"ok": true, "label": m.label, "x": 10, "y": 20})
		return string(b), nil
	}
}

func (m *menuTab) CDP(method string, params map[string]any) (any, error) {
	m.clicks++
	return nil, nil
}

func TestRefreshSiteReadsPageMenu(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &menuTab{
		label: "6.2 High",
		first: `{"ok":true,"items":[
			{"text":"Instant","lines":["Instant","Fastest for everyday answers"]},
			{"text":"GPT-6.2","lines":["GPT-6.2","Top menu"]}]}`,
	}
	entries, complete, err := RefreshSite(tab, "chatgpt")
	if err != nil || !complete {
		t.Fatalf("refresh: %v complete=%v", err, complete)
	}
	if len(entries) != 2 || entries[0].Value != "auto" || entries[1].Value != "gpt-6-2" {
		t.Fatalf("entries = %+v", entries)
	}
	if tab.clicks == 0 {
		t.Fatal("refresh never opened the picker")
	}
}

func TestRefreshSitePartialWhenSubmenuEmpty(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &menuTab{
		label: "Sonnet 5.5 Medium",
		first: `{"ok":true,"items":[
			{"text":"Sonnet 5.5","lines":["Sonnet 5.5","Most efficient"]},
			{"text":"More models","lines":["More models"]}]}`,
		after: `{"ok":false,"items":[]}`,
	}
	entries, complete, err := RefreshSite(tab, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if complete {
		t.Fatal("an empty submenu must mark the read partial")
	}
	if len(entries) != 1 || entries[0].Value != "sonnet-5-5" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestRefreshSiteCompleteAfterSubmenu(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &menuTab{
		label: "Sonnet 5.5 Medium",
		first: `{"ok":true,"items":[
			{"text":"Sonnet 5.5","lines":["Sonnet 5.5","Most efficient"]},
			{"text":"More models","lines":["More models"]}]}`,
		after: `{"ok":true,"items":[
			{"text":"Opus 5.5","lines":["Opus 5.5","Pro"]}]}`,
	}
	entries, complete, err := RefreshSite(tab, "claude")
	if err != nil || !complete {
		t.Fatalf("refresh: %v complete=%v", err, complete)
	}
	if len(entries) != 2 || entries[1].Value != "opus-5-5" {
		t.Fatalf("entries = %+v", entries)
	}
}

// loadingTab answers the page read with "not yet" until the scripted
// number of attempts has passed, then behaves like menuTab.
type loadingTab struct {
	menuTab
	notYet int
}

func (l *loadingTab) JS(script string) (any, error) {
	if strings.Contains(script, "menuitemradio") {
		return l.menuTab.JS(script)
	}
	if l.notYet > 0 {
		l.notYet--
		return `{"ok":false,"why":"still loading"}`, nil
	}
	return l.menuTab.JS(script)
}

func TestRefreshSiteWaitsForThePicker(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	old := PickerWait
	PickerWait = time.Second
	defer func() { PickerWait = old }()
	tab := &loadingTab{
		notYet: 3,
		menuTab: menuTab{
			label: "6.2 High",
			first: `{"ok":true,"items":[{"text":"GPT-6.2","lines":["GPT-6.2","Top menu"]}]}`,
		},
	}
	entries, complete, err := RefreshSite(tab, "chatgpt")
	if err != nil || !complete || len(entries) != 1 {
		t.Fatalf("refresh after load: entries=%+v complete=%v err=%v", entries, complete, err)
	}
	if tab.notYet != 0 {
		t.Fatalf("refresh did not wait the page out: %d reads left", tab.notYet)
	}
}

func TestRefreshSiteGivesUpOnASilentPage(t *testing.T) {
	SwitchSleep = func(d time.Duration) { time.Sleep(10 * time.Millisecond) }
	old := PickerWait
	PickerWait = 40 * time.Millisecond
	defer func() { PickerWait = old }()
	tab := &loadingTab{notYet: 1000}
	if _, _, err := RefreshSite(tab, "chatgpt"); err == nil {
		t.Fatal("a page that never shows its picker must be an error")
	}
}

func TestMenuRowsDropActionRowsWhenRadioRowsExist(t *testing.T) {
	tab := &menuTab{
		first: `{"ok":true,"items":[
			{"text":"Hydrogen","role":"menuitemradio","lines":["Hydrogen","Everyday help"]},
			{"text":"Upload files","role":"menuitem","lines":["Upload files"]},
			{"text":"Add from Drive","role":"menuitem","lines":["Add from Drive"]}]}`,
	}
	rows, dropped, err := menuRows(tab, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0] != "Hydrogen\nEveryday help" {
		t.Fatalf("rows = %q", rows)
	}
	if len(dropped) != 2 {
		t.Fatalf("dropped = %q", dropped)
	}
}

func TestMenuRowsKeepPlainRowsWhenNoRadio(t *testing.T) {
	tab := &menuTab{first: `{"ok":true,"items":[
		{"text":"Think","lines":["Think","Complex tasks"]}]}`}
	rows, dropped, err := menuRows(tab, "mistral")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(dropped) != 0 {
		t.Fatalf("rows=%q dropped=%q", rows, dropped)
	}
}

// composerTab answers the composer probe: not yet, then ready.
type composerTab struct {
	*menuTab
	notYet int
}

func (c *composerTab) JS(script string) (any, error) {
	if strings.Contains(script, "const c =") {
		if c.notYet > 0 {
			c.notYet--
			return `{"ok":false}`, nil
		}
		return `{"ok":true}`, nil
	}
	return c.menuTab.JS(script)
}

func TestAwaitComposerWaitsForThePage(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &composerTab{menuTab: &menuTab{}, notYet: 3}
	if !AwaitComposer(tab, "document.querySelector('#prompt-textarea')", time.Second) {
		t.Fatal("a loading page must come good inside the limit")
	}
	if tab.notYet != 0 {
		t.Fatalf("composer wait stopped early: %d probes left", tab.notYet)
	}
}

func TestAwaitComposerGivesUp(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &composerTab{menuTab: &menuTab{}, notYet: 1000000}
	if AwaitComposer(tab, "document.querySelector('#prompt-textarea')", 30*time.Millisecond) {
		t.Fatal("a page that never loads must not read as ready")
	}
}

func TestAwaitComposerWithoutASelectorIsInstant(t *testing.T) {
	if !AwaitComposer(&composerTab{menuTab: &menuTab{}, notYet: 1}, "", time.Second) {
		t.Fatal("a site without a composer selector must not wait")
	}
}

func TestRefreshSiteOpensASubmenuWhoseTriggerWasDropped(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &menuTab{
		label: "Instant",
		first: `{"ok":true,"items":[
			{"text":"Default","role":"menuitemradio","lines":["Default"]},
			{"text":"Older models","role":"menuitem","lines":["Older models"]}]}`,
		after: `{"ok":true,"items":[
			{"text":"GPT-5.5 Legacy","role":"menuitemradio","lines":["GPT-5.5 Legacy"]}]}`,
	}
	entries, complete, err := RefreshSite(tab, "chatgpt")
	if err != nil || !complete {
		t.Fatalf("refresh: %v complete=%v", err, complete)
	}
	if len(entries) != 2 || entries[1].Value != "gpt-5-5-legacy" {
		t.Fatalf("older models behind the dropped trigger were lost: %+v", entries)
	}
}

func TestRefreshSiteRefusesNoPicker(t *testing.T) {
	SwitchSleep = func(time.Duration) {}
	tab := &menuTab{first: `{"ok":true,"items":[]}`}
	if _, _, err := RefreshSite(tab, "chatgpt"); err == nil {
		t.Fatal("a menu with no rows must be an error")
	}
}
