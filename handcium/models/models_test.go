package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Ported from dia-agent/tests/test_model_catalogs.py and the pure parts of
// test_effort_levels.py (the picker option and patience; session wiring
// belongs to the agent package, not ported here).

func TestChatGPTCatalogIsTodaysPage(t *testing.T) {
	want := []string{
		"auto", "think", "gpt-6-2-astra", "gpt-6-2-sol", "gpt-6-2", "gpt-6-1-terra",
		"gpt-6-luna", "gpt-6-1-sol", "gpt-6-astra", "gpt-6-sol", "gpt-6",
		"gpt-5-6-sol", "gpt-5-6", "gpt-5-6-terra", "gpt-5-6-luna",
	}
	got := Values("chatgpt")
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("chatgpt values = %v", got)
	}
}

func mustMatch(t *testing.T, label, site, want string) {
	t.Helper()
	got, ok := Match(label, site)
	if !ok || got != want {
		t.Fatalf("match(%q,%q) = %q,%v want %q", label, site, got, ok, want)
	}
}

func TestMatchCases(t *testing.T) {
	mustMatch(t, "6.2 High", "chatgpt", "gpt-6-2")
	mustMatch(t, "GPT-6.2", "chatgpt", "gpt-6-2") // exact beats prefix
	mustMatch(t, "GPT-6.2 Astra", "chatgpt", "gpt-6-2-astra")
	mustMatch(t, "GPT-5.6 Sol Leaving on December 23", "chatgpt", "gpt-5-6-sol")
	mustMatch(t, "GPT-5.6 Leaving on December 23", "chatgpt", "gpt-5-6")
	mustMatch(t, "Sonnet 5.5 Medium", "claude", "sonnet-5-5")
	mustMatch(t, "Haiku 5.5 Fastest for quick answers", "claude", "haiku-5-5")
	mustMatch(t, "Sonnet 5", "claude", "sonnet-5") // not sonnet-5-5
	mustMatch(t, "Fast", "mistral", "fast")
	mustMatch(t, "Think Handle complex tasks", "mistral", "think")
	mustMatch(t, "GLM 5.3 Flash Preview", "mistral", "glm-5-3-flash-preview")
	mustMatch(t, "Everyday help 4 Hydrogen", "gemini", "hydrogen")
	mustMatch(t, "Code and complex work 4 Carbon", "gemini", "carbon")
	mustMatch(t, "Auto Adapts to your needs", "gemini", "auto")
	mustMatch(t, "Instant", "chatgpt", "auto")
	mustMatch(t, "Think", "chatgpt", "think")
}

func TestUnofferedMatchesNothing(t *testing.T) {
	if got, ok := Match("GPT-9.9", "chatgpt"); ok || got != "" {
		t.Fatalf("GPT-9.9 matched %q,%v; want nothing", got, ok)
	}
	if got, ok := Match("", "chatgpt"); ok || got != "" {
		t.Fatalf("empty matched %q,%v", got, ok)
	}
}

// Free-tier names researched 2026-12-11 (handcium-harness research report):
// ChatGPT Instant/Think are real free picker labels; Claude Sonnet 4.6 left
// the selector on 8 Dec 2026; Gemini Neon is Pro+, Carbon Ultra-only, and
// Argon/Pro/Flash are not current rows; Mistral Large/GLM free status is
// UNKNOWN, anticipated only if offered.
func TestFreeTierNames20261211(t *testing.T) {
	mustMatch(t, "Instant", "chatgpt", "auto")
	mustMatch(t, "Think", "chatgpt", "think")
	// Instant is the page's name for the auto row (the value agents and
	// refresh already pin), not a separate slug: refresh maps both the
	// Instant and Default rows to auto.
	if ChatGPTCatalog[0].Value != "auto" || ChatGPTCatalog[0].Name != "Instant" {
		t.Fatalf("chatgpt first row = %+v, want auto named Instant", ChatGPTCatalog[0])
	}
	if !Known("think", "chatgpt") {
		t.Fatalf("chatgpt think row missing: %v", Values("chatgpt"))
	}
	// Auto stays the recorded-only row (Switch refuses it as before).
	if DefaultModelFor("chatgpt") != "auto" {
		t.Fatalf("chatgpt default = %q, want auto", DefaultModelFor("chatgpt"))
	}
	if Known("sonnet-4-6", "claude") {
		t.Fatal("claude sonnet-4-6 row must be retired (removed upstream 8 Dec 2026)")
	}
	if got, ok := Match("Sonnet 4.6", "claude"); ok {
		t.Fatalf("Sonnet 4.6 matched %q, want nothing", got)
	}
	if DefaultModelFor("claude") != "sonnet-5-5" {
		t.Fatalf("claude default = %q, want sonnet-5-5", DefaultModelFor("claude"))
	}
	if !Known("opus-5-5", "claude") || !Known("fable-5-2", "claude") {
		t.Fatal("claude locked Opus/Fable rows must stay")
	}
	geminiDesc := map[string]string{}
	for _, e := range GeminiCatalog {
		geminiDesc[e.Value] = e.Description
	}
	if !strings.Contains(geminiDesc["neon"], "Pro") {
		t.Fatalf("gemini neon description = %q, want Pro tier named", geminiDesc["neon"])
	}
	if !strings.Contains(geminiDesc["carbon"], "Ultra") {
		t.Fatalf("gemini carbon description = %q, want Ultra tier named", geminiDesc["carbon"])
	}
	for _, v := range []string{"argon", "pro", "flash", "flash-lite"} {
		if Known(v, "gemini") {
			t.Fatalf("gemini %q must not be a catalog row", v)
		}
	}
	for _, e := range MistralCatalog {
		if e.Value == "mistral-large-4" || strings.HasPrefix(e.Value, "glm-") {
			if !strings.Contains(e.Description, "UNKNOWN") || !strings.Contains(e.Description, "only if") {
				t.Fatalf("mistral %s description = %q, want UNKNOWN free status, only-if-offered", e.Value, e.Description)
			}
		}
	}
	if DefaultModelFor("mistral") != "fast" {
		t.Fatalf("mistral default = %q, want fast", DefaultModelFor("mistral"))
	}
}

func TestLockedRows(t *testing.T) {
	if !Locked("Fable 5.2 Pro, Max, or Ultra Upgrade") {
		t.Fatal("upgrade row must be locked")
	}
	if Locked("Haiku 5.5 Fastest for quick answers") {
		t.Fatal("haiku row must not be locked")
	}
	// Locked rows stay in the catalog, labelled.
	for _, e := range ClaudeCatalog {
		if strings.Contains(e.Value, "opus") && !strings.Contains(strings.ToLower(e.Description), "locked") {
			t.Fatalf("opus row %s should say locked: %q", e.Value, e.Description)
		}
	}
}

func TestOptionPerSite(t *testing.T) {
	for site, count := range map[string]int{
		"chatgpt": 15, "claude": 12, "mistral": 5, "gemini": 4,
	} {
		opt := Option(DefaultModelFor(site), "", site)
		if len(opt.Options) != count {
			t.Fatalf("%s options = %d want %d", site, len(opt.Options), count)
		}
		if opt.CurrentValue != DefaultModelFor(site) {
			t.Fatalf("%s current = %q want default %q", site, opt.CurrentValue, DefaultModelFor(site))
		}
		if opt.Category != "model" || opt.Type != "select" || opt.ConfigID != ModelID {
			t.Fatalf("%s option shape: %+v", site, opt)
		}
	}
	// Unknown value falls back to the site default.
	if got := Option("gpt-6-2", "", "claude").CurrentValue; got != "sonnet-5-5" {
		t.Fatalf("unknown claude value current = %q", got)
	}
	// recorded_only says the page still decides.
	desc := Option("gpt-6-2", "recorded_only", "chatgpt").Description
	if !strings.Contains(desc, "was not changed") || !strings.Contains(desc, "still decides") {
		t.Fatalf("recorded_only description = %q", desc)
	}
}

func TestSessionValueFallback(t *testing.T) {
	if got := SessionValue(map[string]any{"model": "gpt-6-2"}, "claude"); got != "sonnet-5-5" {
		t.Fatalf("cross-site value = %q want sonnet-5-5", got)
	}
	if got := SessionValue(map[string]any{"model": "haiku-5-5"}, "claude"); got != "haiku-5-5" {
		t.Fatalf("valid value = %q", got)
	}
	if got := SessionValue(nil, "gemini"); got != "auto" {
		t.Fatalf("nil session = %q", got)
	}
}

// fakeTab answers only the read script; records clicks instead of making them.
type fakeTab struct {
	label  string
	clicks [][2]any
}

func (f *fakeTab) JS(script string) (any, error) {
	if strings.Contains(script, "More models") {
		return `{"ok":true}`, nil
	}
	if strings.Contains(script, "menuitemradio") {
		return `{"ok":true,"items":[]}`, nil
	}
	return jsonString(map[string]any{"ok": true, "label": f.label, "x": 10, "y": 20}), nil
}

func (f *fakeTab) CDP(method string, params map[string]any) (any, error) {
	f.clicks = append(f.clicks, [2]any{params["x"], params["y"]})
	return nil, nil
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSwitchStaysHonest(t *testing.T) {
	SwitchSleep = func(time.Duration) {}

	got := Switch("gpt-6-2", nil, "chatgpt")
	if got.Truth != "recorded_only" || !strings.Contains(got.Why, "no ChatGPT tab") {
		t.Fatalf("no tab: %+v", got)
	}

	tab := &fakeTab{label: "6.2 High"}
	got = Switch("auto", tab, "chatgpt")
	if got.Applied || !strings.Contains(got.Why, "no Auto entry") {
		t.Fatalf("chatgpt auto: %+v", got)
	}

	tab = &fakeTab{label: "6.2 High"}
	got = Switch("gpt-6-2", tab, "chatgpt")
	if !got.Applied || got.Truth != "page" || len(tab.clicks) != 0 {
		t.Fatalf("already showing: %+v clicks=%v", got, tab.clicks)
	}

	// Locked Claude model refused before any click.
	tab = &fakeTab{label: "Sonnet 5.5 Medium"}
	got = Switch("opus-5-5", tab, "claude")
	if got.Applied || !strings.Contains(got.Why, "locked") || len(tab.clicks) != 0 {
		t.Fatalf("locked switch: %+v clicks=%v", got, tab.clicks)
	}

	// Unknown value for the site.
	got = Switch("gpt-6-2", tab, "claude")
	if got.Applied || !strings.Contains(got.Why, "no such model for Claude") {
		t.Fatalf("unknown value: %+v", got)
	}
}

// ---- effort levels (pure parts of test_effort_levels.py) ----------------

func TestEffortOptionShape(t *testing.T) {
	opt := EffortOption("standard")
	if opt.Category != "thought_level" {
		t.Fatalf("effort category = %q, want thought_level (not model)", opt.Category)
	}
	if opt.Type != "select" || opt.ConfigID != "effort" {
		t.Fatalf("effort shape: %+v", opt)
	}
	if opt.CurrentValue != "standard" {
		t.Fatalf("effort current = %q want standard", opt.CurrentValue)
	}
	low := strings.ToLower(opt.Description)
	if !strings.Contains(low, "does not change the model") || !strings.Contains(low, "wait") {
		t.Fatalf("effort description = %q", opt.Description)
	}
	if got := EffortOption("turbo").CurrentValue; got != "standard" {
		t.Fatalf("unknown effort current = %q want standard", got)
	}
}

func TestEffortLevelsOrdered(t *testing.T) {
	names := []string{}
	for _, e := range Efforts {
		names = append(names, e.Value)
	}
	if strings.Join(names, ",") != "quick,standard,thorough" {
		t.Fatalf("efforts = %v", names)
	}
	quick := PatienceFor("quick")["settle_hard_s"]
	standard := PatienceFor("standard")
	thorough := PatienceFor("thorough")["settle_hard_s"]
	if len(standard) != 0 {
		t.Fatalf("standard patience = %v, want empty (measured clock stands)", standard)
	}
	if MeasuredSettleHardS != 45.0 {
		t.Fatalf("measured settle hard = %v want 45", MeasuredSettleHardS)
	}
	if !(quick < MeasuredSettleHardS) {
		t.Fatalf("quick %v must be below measured %v", quick, MeasuredSettleHardS)
	}
	if !(thorough > MeasuredSettleHardS) {
		t.Fatalf("thorough %v must exceed measured %v", thorough, MeasuredSettleHardS)
	}
	// A typo is never guessed into the standard clock silently by callers:
	// patience is empty AND the value is refused by EffortKnown, so the
	// agent layer can refuse instead of storing it.
	if len(PatienceFor("turbo")) != 0 || EffortKnown("turbo") {
		t.Fatal("turbo must be unknown with empty patience")
	}
	if got := EffortValue(map[string]any{"effort": "turbo"}); got != "standard" {
		t.Fatalf("effort value turbo = %q want standard fallback", got)
	}
	if got := EffortValue(map[string]any{"effort": "thorough"}); got != "thorough" {
		t.Fatalf("effort value thorough = %q", got)
	}
}
