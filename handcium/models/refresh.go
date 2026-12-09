package models

// Refresh reads each site's own model menu through Dia and keeps a dated
// cache, so the picker follows the pages without a code edit (Jay's pick,
// 9 Dec 2026: "Refresh + cache"). The built-in catalogs stay as the
// fallback: a missing, unreadable or partial cache never empties the list.
//
// One read is one honest page fact: rows in page order, name on the first
// line, the page's own description after it. Rows behind a submenu count
// only when the submenu opened; otherwise the read is partial and the
// built-in catalog fills the gaps.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

// CachedEntry is one picker row as a page showed it.
type CachedEntry struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// SiteCache is one site's last good menu read.
type SiteCache struct {
	MenuAt   string        `json:"menuAt,omitempty"`
	Complete bool          `json:"complete"`
	Entries  []CachedEntry `json:"entries"`
}

// Cache is the dated file the picker serves over the built-in lists.
type Cache struct {
	Version     int                  `json:"version"`
	RefreshedAt string               `json:"refreshedAt,omitempty"`
	Sites       map[string]SiteCache `json:"sites"`
}

// CachePath is where the dated cache lives: HANDCIUM_MODELS_CACHE wins,
// else beside the running binary (next to state.json).
func CachePath() string {
	if v := os.Getenv("HANDCIUM_MODELS_CACHE"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "models-cache.json")
	}
	return "models-cache.json"
}

// LoadCache reads the cache at CachePath; a missing or unreadable file is
// an empty cache, never an error, because the built-in lists still serve.
func LoadCache() Cache {
	return loadCacheFile(CachePath())
}

func loadCacheFile(path string) Cache {
	out := Cache{Version: 1, Sites: map[string]SiteCache{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var got Cache
	if json.Unmarshal(data, &got) != nil || got.Sites == nil {
		return out
	}
	if got.Version == 0 {
		got.Version = 1
	}
	return got
}

// SaveCache writes the cache atomically, keeping the previous file as .bak
// (the same one-copy habit as state.json).
func SaveCache(c Cache) error {
	if c.Version == 0 {
		c.Version = 1
	}
	if c.Sites == nil {
		c.Sites = map[string]SiteCache{}
	}
	path := CachePath()
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if existing, err := os.ReadFile(path); err == nil {
		_ = os.WriteFile(path+".bak", existing, 0o644)
	}
	data, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// CacheEntries converts model rows to their cached form.
func CacheEntries(entries []Entry) []CachedEntry {
	out := make([]CachedEntry, len(entries))
	for i, e := range entries {
		out[i] = CachedEntry{Value: e.Value, Name: e.Name, Description: e.Description}
	}
	return out
}

var (
	cacheMu       sync.Mutex
	cachePathRead string
	cacheLoaded   Cache
)

// servedCache reads the cache once per process. T3 spawns a fresh process
// per turn, so a refresh lands on the next turn without touching state.
func servedCache() Cache {
	path := CachePath()
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if path == cachePathRead {
		return cacheLoaded
	}
	cacheLoaded = loadCacheFile(path)
	cachePathRead = path
	return cacheLoaded
}

// ReloadCache forgets the in-process copy, so the next read sees the file
// a refresh just wrote (used by the CLI and tests).
func ReloadCache() {
	cacheMu.Lock()
	cachePathRead = "\x00"
	cacheLoaded = Cache{}
	cacheMu.Unlock()
}

// StaticValues lists a site's built-in catalog values, for telling new
// page rows from names this build already knew.
func StaticValues(site string) []string {
	cat := staticCatalog(site)
	out := make([]string, 0, len(cat))
	for _, e := range cat {
		out = append(out, e.Value)
	}
	return out
}

// RefreshSite opens the site's own picker on tab and reads every row it
// shows. complete is false when a submenu row was present but its second
// menu produced nothing, so the caller unions the built-in list instead of
// replacing it. The picker is dismissed before returning.
func RefreshSite(tab Tab, site string) (entries []Entry, complete bool, err error) {
	page, err := awaitPicker(tab, site)
	if err != nil {
		return nil, false, err
	}
	x, y := coord(page, "x"), coord(page, "y")
	if x == 0 || y == 0 {
		return nil, false, fmt.Errorf("the model picker is not on screen")
	}
	if err := click(tab, x, y); err != nil {
		return nil, false, err
	}
	rows, dropped, err := awaitMenu(tab, site)
	if err != nil {
		dismiss(tab)
		return nil, false, err
	}
	complete = true
	if hasSubmenuRow(rows) || hasSubmenuRow(dropped) {
		opened := false
		if _, err := jsString(tab, SubmenuExpand); err == nil {
			SwitchSleep(700 * time.Millisecond)
			if more, _, err2 := awaitMenu(tab, site); err2 == nil && len(more) > 0 {
				rows = append(rows, more...)
				opened = true
			}
		}
		complete = opened
	}
	dismiss(tab)
	entries = ParseMenu(site, rows)
	if len(entries) == 0 {
		seen := append(append([]string{}, rows...), dropped...)
		why := "the page's menu showed no models"
		if len(seen) > 0 {
			why += "; it showed only: " + previewRows(seen, 4)
		}
		return nil, complete, fmt.Errorf("%s", why)
	}
	return entries, complete, nil
}

// MenuWait is how long a clicked picker may take to render its rows.
var MenuWait = 12 * time.Second

// awaitMenu polls the open popup until it shows rows. The page animates its
// menu open, so a fixed sleep either races it or wastes time.
func awaitMenu(tab Tab, site string) (rows, dropped []string, err error) {
	deadline := time.Now().Add(MenuWait)
	for {
		rows, dropped, err = menuRows(tab, site)
		if err != nil {
			return nil, nil, err
		}
		if len(rows) > 0 || time.Now().After(deadline) {
			return rows, dropped, nil
		}
		SwitchSleep(400 * time.Millisecond)
	}
}

// previewRows joins a few row texts for an error line.
func previewRows(rows []string, n int) string {
	if len(rows) > n {
		rows = rows[:n]
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.SplitN(strings.TrimSpace(r), "\n", 2)[0]
	}
	return strings.Join(out, ", ")
}

// PickerWait is how long a freshly claimed tab may take to show its model
// picker. Test stubs shorten it; a real cold page loads in seconds.
var PickerWait = 20 * time.Second

// awaitPicker polls the page until its model picker is on screen. A tab
// claimed a moment ago is still loading; reading it at once is the bug
// this wait exists to prevent.
func awaitPicker(tab Tab, site string) (map[string]any, error) {
	deadline := time.Now().Add(PickerWait)
	for {
		page := Page(tab, site)
		if ok, _ := page["ok"].(bool); ok {
			return page, nil
		}
		if time.Now().After(deadline) {
			why, _ := page["why"].(string)
			if why == "" {
				why = "the page has no model picker"
			}
			return nil, fmt.Errorf("%s after %s", why, PickerWait)
		}
		SwitchSleep(500 * time.Millisecond)
	}
}

// AwaitComposer polls a freshly claimed tab until the site's composer is
// on screen, or the limit passes. The model pill lives beside the
// composer, so a page still loading its chat UI has no picker to read.
func AwaitComposer(tab Tab, selector string, limit time.Duration) bool {
	if strings.TrimSpace(selector) == "" {
		return true
	}
	script := "(() => { const c = " + selector + "; return JSON.stringify({ok: !!c}); })()"
	deadline := time.Now().Add(limit)
	for {
		if raw, err := jsString(tab, script); err == nil && strings.Contains(raw, `"ok":true`) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		SwitchSleep(400 * time.Millisecond)
	}
}

// menuRows reads the open menu and returns one string per row, its lines
// joined by newlines. When the popup carries radio rows (the model rows on
// every site today), plain action rows that share it ("Upload files") are
// dropped into `dropped`; a menu that offers no radio row at all keeps its
// rows, so a site whose model rows are plain menuitems still reads.
func menuRows(tab Tab, site string) (rows, dropped []string, err error) {
	script := Menus[site]
	if script == "" {
		script = Menu
	}
	raw, err := jsString(tab, script)
	if err != nil {
		return nil, nil, err
	}
	var doc struct {
		Items []struct {
			Text  string   `json:"text"`
			Role  string   `json:"role"`
			Lines []string `json:"lines"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(rawOrEmpty(raw)), &doc); err != nil {
		return nil, nil, err
	}
	hasRadio := false
	for _, it := range doc.Items {
		if it.Role == "menuitemradio" || it.Role == "option" {
			hasRadio = true
			break
		}
	}
	for _, it := range doc.Items {
		text := it.Text
		if len(it.Lines) > 0 {
			text = strings.Join(it.Lines, "\n")
		}
		if text == "" {
			continue
		}
		if hasRadio && it.Role != "menuitemradio" && it.Role != "option" {
			dropped = append(dropped, text)
			continue
		}
		rows = append(rows, text)
	}
	return rows, dropped, nil
}

// ParseMenu turns page rows into catalog entries: known rows keep the
// catalog's own value, a row this build has never seen gets a slug made
// from its name, and a locked row says so. Submenu rows are skipped.
func ParseMenu(site string, rows []string) []Entry {
	out := make([]Entry, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		lines := rowLines(row)
		if len(lines) == 0 {
			continue
		}
		full := strings.Join(lines, " ")
		if pseudoMenuRow(full) || junkMenuRow(full) {
			continue
		}
		// Gemini's rows read description first, name last ("everyday
		// help" over "Hydrogen"); every other site names the row first.
		nameLine := 0
		if site == "gemini" && len(lines) > 1 {
			nameLine = len(lines) - 1
		}
		name := cleanModelName(lines[nameLine])
		if name == "" {
			continue
		}
		value := ""
		if site == "chatgpt" && Normalize(name) == "instant" {
			value = "auto"
		}
		if value == "" {
			if v, ok := Match(full, site); ok {
				value = v
			}
		}
		if value == "" {
			if v, ok := Match(name, site); ok {
				value = v
			}
		}
		if value == "" {
			value = slugify(name)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		desc := ""
		rest := append(append([]string{}, lines[:nameLine]...), lines[nameLine+1:]...)
		if len(rest) > 0 {
			desc = strings.Join(rest, " ")
		}
		desc = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(desc), " Upgrade"))
		if Locked(full) && !strings.Contains(strings.ToLower(desc), "locked") {
			if desc != "" {
				desc += "; "
			}
			desc += "locked unless the plan allows it"
		}
		out = append(out, Entry{Value: value, Name: name, Description: desc})
	}
	return out
}

func rowLines(row string) []string {
	out := []string{}
	for _, line := range strings.Split(row, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// pseudoMenuRow is a row that opens another menu, never a model.
func pseudoMenuRow(text string) bool {
	key := Normalize(text)
	return strings.HasPrefix(key, "moremodels") || strings.HasPrefix(key, "oldermodels")
}

// junkMenuRow is a popup footer or link shaped like a row but never a
// model ("Managed by Mistral").
func junkMenuRow(text string) bool {
	key := Normalize(text)
	return strings.HasPrefix(key, "managedby") ||
		strings.HasPrefix(key, "poweredby") ||
		strings.HasPrefix(key, "termsof")
}

func hasSubmenuRow(rows []string) bool {
	for _, row := range rows {
		lines := rowLines(row)
		if len(lines) > 0 && pseudoMenuRow(strings.Join(lines, " ")) {
			return true
		}
	}
	return false
}

// cleanModelName strips the page's action word from a row's name line.
func cleanModelName(line string) string {
	name := strings.TrimSpace(line)
	for {
		trimmed := strings.TrimSpace(strings.TrimSuffix(name, " Upgrade"))
		if trimmed == name {
			break
		}
		name = trimmed
	}
	return strings.TrimSpace(strings.TrimRight(name, "·—–- "))
}

// slugify makes a stable value from a name this build has never seen:
// "GPT-7 Nova" becomes "gpt-7-nova". Two rows that slug the same keep the
// first, so a duplicate page row cannot hide a real one.
func slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "model"
	}
	return out
}

// mergeCatalog serves a site's cache over its built-in list: the page's
// order first, the catalog's curated name and line for any row it already
// knows, then every built-in row the menu did not show. The list is a
// union on purpose: a fresh page, a plan gate or a half-open submenu can
// hide a row, and hiding it here would remove a model Jay may still pick.
func mergeCatalog(site string, static []Entry, c SiteCache) []Entry {
	known := make(map[string]Entry, len(static))
	for _, e := range static {
		known[e.Value] = e
	}
	out := make([]Entry, 0, len(static)+len(c.Entries))
	seen := map[string]bool{}
	for _, ce := range c.Entries {
		if ce.Value == "" || seen[ce.Value] {
			continue
		}
		seen[ce.Value] = true
		if st, ok := known[ce.Value]; ok {
			out = append(out, st)
			continue
		}
		out = append(out, Entry{Value: ce.Value, Name: ce.Name, Description: ce.Description})
	}
	for _, st := range static {
		if !seen[st.Value] {
			seen[st.Value] = true
			out = append(out, st)
		}
	}
	if def := DefaultModelFor(site); !seen[def] {
		if st, ok := known[def]; ok {
			out = append(out, st)
		}
	}
	return out
}
