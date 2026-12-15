// Package models knows which model answers a thread, per site.
//
// Port of dia-agent/models.py. Labels are the pages' own, read live
// 2026-12-09; free-tier names updated 2026-12-11 from the handcium-harness
// research report (official help/pricing pages, no sign-in). A model the
// account does not offer simply does not move the page, and Switch says so
// instead of claiming a move nobody saw.
package models

import (
	"fmt"
	"strings"
	"unicode"
)

// ModelID is T3's model config id; DefaultModel is each site's fallback
// value for chatgpt (see DefaultModelFor for per-site defaults).
const (
	ModelID      = "model"
	DefaultModel = "auto"
)

// Entry is one catalog row: opaque value, the label the page shows, one
// honest line. Claude locked rows stay in the catalog labelled locked.
type Entry struct {
	Value       string
	Name        string
	Description string
}

// Catalogs per site, in page order. Order is behaviour: matching walks it.
var (
	ChatGPTCatalog = []Entry{
		{"auto", "Instant", "the page default; fast responses for everyday questions; free (GPT-5.6 Luna)"},
		{"think", "Think", "ask ChatGPT to think longer; free (GPT-5.6 Luna)"},
		{"gpt-6-2-astra", "GPT-6.2 Astra", "top menu; only if the page offers it"},
		{"gpt-6-2-sol", "GPT-6.2 Sol", "top menu; only if the page offers it"},
		{"gpt-6-2", "GPT-6.2", "top menu; only if the page offers it"},
		{"gpt-6-1-terra", "GPT-6.1 Terra", "top menu; only if the page offers it"},
		{"gpt-6-luna", "GPT-6 Luna", "top menu; only if the page offers it"},
		{"gpt-6-1-sol", "GPT-6.1 Sol", "in Older models; only if the page offers it"},
		{"gpt-6-astra", "GPT-6 Astra", "in Older models; only if the page offers it"},
		{"gpt-6-sol", "GPT-6 Sol", "in Older models; only if the page offers it"},
		{"gpt-6", "GPT-6", "in Older models; only if the page offers it"},
		{"gpt-5-6-sol", "GPT-5.6 Sol", "leaving the page on December 23"},
		{"gpt-5-6", "GPT-5.6", "leaving the page on December 23"},
		{"gpt-5-6-terra", "GPT-5.6 Terra", "leaving the page on December 23"},
		{"gpt-5-6-luna", "GPT-5.6 Luna", "leaving the page on December 23"},
	}
	ClaudeCatalog = []Entry{
		{"sonnet-5-5", "Sonnet 5.5", "most efficient; the page default on this account"},
		{"haiku-5-5", "Haiku 5.5", "fastest for quick answers"},
		{"sonnet-5", "Sonnet 5", "in More models"},
		{"fable-5-2", "Fable 5.2", "locked unless Pro, Max, or Ultra"},
		{"opus-5-5", "Opus 5.5", "locked unless Pro"},
		{"fable-5-1", "Fable 5.1", "locked unless Pro, Max, or Ultra"},
		{"fable-5", "Fable 5", "locked unless Pro, Max, or Ultra"},
		{"opus-5", "Opus 5", "locked unless Pro"},
		{"opus-4-8", "Opus 4.8", "locked unless Pro"},
		{"opus-4-7", "Opus 4.7", "locked unless Pro"},
		{"opus-4-6", "Opus 4.6", "locked unless Pro"},
		{"opus-3", "Opus 3", "locked unless Pro"},
	}
	MistralCatalog = []Entry{
		{"fast", "Fast", "get answers fast (Work mode)"},
		{"think", "Think", "handle complex tasks (Work mode)"},
		{"mistral-large-4", "Mistral Large 4", "Work model; only if the page offers it; free status UNKNOWN"},
		{"glm-5-3", "GLM 5.3", "Work model; only if the page offers it; free status UNKNOWN"},
		{"glm-5-3-flash-preview", "GLM 5.3 Flash Preview", "Work model; only if the page offers it; free status UNKNOWN"},
	}
	GeminiCatalog = []Entry{
		{"auto", "Auto", "adapts to your needs"},
		{"hydrogen", "Hydrogen", "everyday help"},
		{"neon", "Neon", "deeper analysis; paid (Pro+)"},
		{"carbon", "Carbon", "code and complex work; paid (Ultra only)"},
	}
)

// Catalogs maps site id to its ordered catalog.
var Catalogs = map[string][]Entry{
	"chatgpt": ChatGPTCatalog,
	"claude":  ClaudeCatalog,
	"mistral": MistralCatalog,
	"gemini":  GeminiCatalog,
}

// staticCatalog returns a site's built-in catalog, falling back to
// chatgpt's.
func staticCatalog(site string) []Entry {
	if c, ok := Catalogs[site]; ok {
		return c
	}
	return ChatGPTCatalog
}

// Catalog returns a site's catalog with the dated refresh cache served
// over it (Jay's pick, 9 Dec 2026: "Refresh + cache"). A missing,
// unreadable or empty cache leaves the built-in list exactly as it was.
func Catalog(site string) []Entry {
	static := staticCatalog(site)
	c, ok := servedCache().Sites[site]
	if !ok || len(c.Entries) == 0 {
		return static
	}
	return mergeCatalog(site, static, c)
}

var defaults = map[string]string{
	"chatgpt": "auto",
	"claude":  "sonnet-5-5",
	"mistral": "fast",
	"gemini":  "auto",
}

// DefaultModelFor is a site's default model value.
func DefaultModelFor(site string) string {
	if v, ok := defaults[site]; ok {
		return v
	}
	return DefaultModel
}

// SiteNames names each site the way a person would.
var SiteNames = map[string]string{
	"chatgpt": "ChatGPT", "claude": "Claude", "mistral": "Mistral", "gemini": "Gemini",
}

func siteName(site string) string {
	if n, ok := SiteNames[site]; ok {
		return n
	}
	return "ChatGPT"
}

// Known reports whether value is in a site's catalog.
func Known(value, site string) bool {
	for _, e := range Catalog(site) {
		if e.Value == value {
			return true
		}
	}
	return false
}

// Values lists a site's catalog values in order.
func Values(site string) []string {
	cat := Catalog(site)
	out := make([]string, 0, len(cat))
	for _, e := range cat {
		out = append(out, e.Value)
	}
	return out
}

// Normalize lowercases and keeps letters and digits only: "GPT-5.5",
// "gpt-5-5" and "GPT 5.5" are the same model to a person.
func Normalize(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var effortWords = []string{"extrahigh", "veryhigh", "instant", "medium", "high", "low", "max"}

// stripEffort drops up to two trailing effort words, in fixed order.
func stripEffort(key string) string {
	for i := 0; i < 2; i++ {
		stripped := false
		for _, word := range effortWords {
			if strings.HasSuffix(key, word) && len(key) > len(word) {
				key = key[:len(key)-len(word)]
				stripped = true
				break
			}
		}
		if !stripped {
			break
		}
	}
	return key
}

// Match returns the catalog value a page label names, in fixed order:
// exact name or value, effort-stripped exact (trigger labels carry the
// effort), longest-name prefix (menu rows trail descriptions), then
// longest-name containment (Gemini rows put the description first). An
// unoffered name matches nothing.
func Match(label, site string) (string, bool) {
	key := Normalize(label)
	if key == "" {
		return "", false
	}
	cat := Catalog(site)
	for _, e := range cat {
		if key == Normalize(e.Name) || key == Normalize(e.Value) {
			return e.Value, true
		}
	}
	bare := stripEffort(key)
	// ChatGPT's trigger shorthand drops the family prefix ("6.2 High").
	keys := []string{key, bare}
	if site == "chatgpt" {
		keys = append(keys, "gpt"+key, "gpt"+bare)
	}
	for _, k := range keys {
		if k == key {
			continue
		}
		for _, e := range cat {
			if k == Normalize(e.Name) || k == Normalize(e.Value) {
				return e.Value, true
			}
		}
	}
	bestValue, bestLen := "", -1
	for _, e := range cat {
		n := Normalize(e.Name)
		for _, k := range keys {
			if strings.HasPrefix(k, n) && len(n) > bestLen {
				bestValue, bestLen = e.Value, len(n)
			}
		}
	}
	if bestLen >= 0 {
		return bestValue, true
	}
	for _, e := range cat {
		n := Normalize(e.Name)
		for _, k := range keys {
			if strings.Contains(k, n) && len(n) > bestLen {
				bestValue, bestLen = e.Value, len(n)
			}
		}
	}
	if bestLen >= 0 {
		return bestValue, true
	}
	return "", false
}

// Locked reports whether a menu row the account cannot pick: Claude's
// locked rows say Upgrade.
func Locked(text string) bool {
	t := strings.ToLower(text)
	return strings.Contains(t, "upgrade") || strings.Contains(t, "locked")
}

// SessionValue is a session's stored model if its site offers it, else the
// site default.
func SessionValue(session map[string]any, site string) string {
	value := ""
	if session != nil {
		if s, ok := session["model"].(string); ok {
			value = s
		}
	}
	if value == "" {
		value = DefaultModelFor(site)
	}
	if Known(value, site) {
		return value
	}
	return DefaultModelFor(site)
}

// OptionEntry is one picker option on the wire.
type OptionEntry struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ModelOption is the model entry T3's model picker reads.
type ModelOption struct {
	ConfigID     string        `json:"configId"`
	Name         string        `json:"name"`
	Description  string        `json:"description"`
	Category     string        `json:"category"`
	Type         string        `json:"type"`
	CurrentValue string        `json:"currentValue"`
	Options      []OptionEntry `json:"options"`
}

// Option builds the model select for a site. truth "recorded_only" says the
// page was not changed, so the page still decides.
func Option(value, truth, site string) ModelOption {
	cat := Catalog(site)
	if !Known(value, site) {
		value = DefaultModelFor(site)
	}
	who := siteName(site)
	description := fmt.Sprintf("Which %s model answers this thread. The %s page confirms it.", who, who)
	if truth == "recorded_only" {
		description = fmt.Sprintf("Which %s model answers this thread. This one is recorded here; the %s page was not changed, so the page still decides.", who, who)
	}
	opts := make([]OptionEntry, 0, len(cat))
	for _, e := range cat {
		opts = append(opts, OptionEntry{Value: e.Value, Name: e.Name, Description: e.Description})
	}
	return ModelOption{
		ConfigID: ModelID, Name: "Model", Description: description,
		Category: "model", Type: "select", CurrentValue: value, Options: opts,
	}
}

// ---- effort levels -------------------------------------------------------
// Ported from dia-agent/agent.py (T-013): the honest lever this provider
// owns is patience — how long a turn waits for a slow page. Category
// thought_level is what T3 renders as a composer option, not a model.

// Efforts are the three levels in order.
var Efforts = []Entry{
	{"quick", "Quick", "waits 20 s for an answer to stop changing before handing back what the page has; it does not change the model"},
	{"standard", "Standard", "waits 45 s, the timing measured on the live page; it does not change the model"},
	{"thorough", "Thorough", "waits 120 s for a slow model, then hands back what the page has; it does not change the model"},
}

// DefaultEffort is the measured clock.
const DefaultEffort = "standard"

// MeasuredSettleHardS is turn.py's SETTLE_HARD_S measurement (45 s), which
// the standard level leaves standing.
const MeasuredSettleHardS = 45.0

var effortPatience = map[string]map[string]float64{
	"quick":    {"settle_hard_s": 20.0},
	"standard": {},
	"thorough": {"settle_hard_s": 120.0},
}

// PatienceFor returns the timings a level overrides. Empty means the site's
// own measured value stands; an unknown level is never guessed.
func PatienceFor(effort string) map[string]float64 {
	src, ok := effortPatience[effort]
	out := make(map[string]float64, len(src))
	if !ok {
		return out
	}
	for k, v := range src {
		out[k] = v
	}
	return out
}

// EffortKnown reports whether level is one of the three.
func EffortKnown(level string) bool {
	for _, e := range Efforts {
		if e.Value == level {
			return true
		}
	}
	return false
}

// EffortValue is a session entry's chosen level if valid, else standard.
func EffortValue(entry map[string]any) string {
	if entry != nil {
		if s, ok := entry["effort"].(string); ok && EffortKnown(s) {
			return s
		}
	}
	return DefaultEffort
}

// EffortOption builds the effort select. Its category is thought_level, so
// T3 keeps it out of the model list.
func EffortOption(current string) ModelOption {
	if !EffortKnown(current) {
		current = DefaultEffort
	}
	opts := make([]OptionEntry, 0, len(Efforts))
	for _, e := range Efforts {
		opts = append(opts, OptionEntry{Value: e.Value, Name: e.Name, Description: e.Description})
	}
	return ModelOption{
		ConfigID: "effort", Name: "Effort",
		Description: "How long this lane waits for a slow page before it hands back what the page has. It does not change the model.",
		Category:    "thought_level", Type: "select",
		CurrentValue: current, Options: opts,
	}
}
