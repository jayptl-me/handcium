package sites

import (
	"strings"
	"testing"
)

// Ported cases from dia-agent tests/test_model_catalogs.py (Gemini site)
// and test_probe_sites.py (site resolution), plus descriptor basics.

func TestGetDefaultsAndUnknown(t *testing.T) {
	t.Setenv("DIA_SITE", "")
	got, err := Get("")
	if err != nil || got.ID != "chatgpt" {
		t.Fatalf("Get(\"\") = %v, %v; want chatgpt", got, err)
	}
	got, err = Get("CLAUDE")
	if err != nil || got.ID != "claude" {
		t.Fatalf("Get(CLAUDE) = %v, %v", got, err)
	}
	if _, err := Get("nosuchsite"); err == nil ||
		!strings.Contains(err.Error(), "chatgpt") || !strings.Contains(err.Error(), "gemini") {
		t.Fatalf("unknown site error = %v, want it naming the known sites", err)
	}
	t.Setenv("DIA_SITE", "mistral")
	got, err = Get("")
	if err != nil || got.ID != "mistral" {
		t.Fatalf("DIA_SITE mistral: %v %v", got, err)
	}
}

func TestEnabledGating(t *testing.T) {
	t.Setenv("DIA_SITES", "")
	ids := []string{}
	for _, s := range Enabled() {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "chatgpt" {
		t.Fatalf("enabled by default = %v, want [chatgpt]", ids)
	}
	t.Setenv("DIA_SITES", "claude, gemini, nosuch, chatgpt")
	ids = ids[:0]
	for _, s := range Enabled() {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "chatgpt,claude,gemini" {
		t.Fatalf("enabled = %v, want [chatgpt claude gemini]", ids)
	}
}

func TestGeminiSite(t *testing.T) {
	got, err := Get("gemini")
	if err != nil || got.ID != "gemini" {
		t.Fatalf("gemini: %v %v", got, err)
	}
	if !RecordCoherent(Gemini) {
		t.Fatal("gemini must be coherent: no record, no kind")
	}
	if Gemini.StatesCompletion {
		t.Fatal("gemini states no completion (no record script)")
	}
	if Gemini.Record != "" || Gemini.RecordKind != "" {
		t.Fatal("gemini has no record script by design")
	}
}

func TestDescriptorBasics(t *testing.T) {
	for _, id := range []string{"chatgpt", "claude", "mistral", "gemini"} {
		s := Sites[id]
		if s == nil {
			t.Fatalf("missing site %s", id)
		}
		if !RecordCoherent(s) {
			t.Fatalf("%s record half-declared", id)
		}
		for name, script := range map[string]string{
			"Composer": s.Composer, "Sample": s.Sample, "Type": s.Type,
			"Send": s.Send, "Stop": s.Stop, "Clear": s.Clear,
		} {
			if script == "" {
				t.Fatalf("%s %s script empty", id, name)
			}
			if strings.Contains(script, "__STOP__") || strings.Contains(script, "__SEND__") {
				t.Fatalf("%s %s script still has a placeholder", id, name)
			}
		}
		if s.Sample == ChatGPT.Sample && id != "chatgpt" {
			t.Fatalf("%s sample identical to chatgpt's", id)
		}
	}
	if got := ChatGPT.Host(); got != "chatgpt.com" {
		t.Fatalf("chatgpt host = %q", got)
	}
	if got := ChatGPT.Description(); got != "chatgpt (chatgpt.com)" {
		t.Fatalf("description = %q", got)
	}
	if got := ChatGPT.ConversationIn("https://chatgpt.com/c/6b0a126d-1234-abcd"); got != "6b0a126d-1234-abcd" {
		t.Fatalf("conversation = %q", got)
	}
	if got := Claude.ConversationIn("https://claude.ai/chat/abcdef01-2345"); got != "abcdef01-2345" {
		t.Fatalf("claude conversation = %q", got)
	}
	if got := Gemini.ConversationIn("https://gemini.google.com/app/abcdef01"); got != "abcdef01" {
		t.Fatalf("gemini conversation = %q", got)
	}
	if got := Claude.StripTitle("My chat - Claude"); got != "My chat" {
		t.Fatalf("strip title = %q", got)
	}
}

func TestNormalise(t *testing.T) {
	got := ChatGPT.Normalise(map[string]any{
		"ok": true, "status": "finished_successfully", "endTurn": true, "text": "hi",
	})
	if got["done"] != true || got["completion"] != "stated" {
		t.Fatalf("chatgpt finished: %v", got)
	}
	got = ChatGPT.Normalise(map[string]any{
		"ok": true, "status": "finished_successfully", "endTurn": false,
	})
	if got["done"] != false {
		t.Fatalf("chatgpt endTurn false must not be done: %v", got)
	}
	got = Claude.Normalise(map[string]any{
		"ok": true, "status": "end_turn", "text": "answer", "streaming": true,
	})
	if got["done"] != false {
		t.Fatalf("claude streaming must not be done: %v", got)
	}
	got = Claude.Normalise(map[string]any{
		"ok": true, "status": "end_turn", "text": "answer",
	})
	if got["done"] != true {
		t.Fatalf("claude end_turn with text must be done: %v", got)
	}
	got = Mistral.Normalise(map[string]any{"ok": true, "text": "salut"})
	if got["done"] != true || got["completion"] != "unstated" {
		t.Fatalf("mistral page-gated done: %v", got)
	}
	got = Mistral.Normalise(map[string]any{
		"ok": true, "text": "salut", "flag": map[string]any{"key": "status"},
	})
	if got["done"] != false {
		t.Fatalf("mistral flag must never read as finished: %v", got)
	}
	got = ChatGPT.Normalise(nil)
	if got["ok"] != false || got["done"] != false || got["completion"] != "stated" {
		t.Fatalf("nil record refusal: %v", got)
	}
	if why, _ := got["why"].(string); !strings.Contains(why, "not an object") {
		t.Fatalf("nil record why = %v", got["why"])
	}
}
