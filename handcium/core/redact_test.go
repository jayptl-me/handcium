package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ported from dia-agent/tests/test_redact.py. Every value is invented here
// (built by repetition) to keep each real shape and length.

func rep(s string, n int) string { return strings.Repeat(s, n) }

func TestRedactSecrets(t *testing.T) {
	secrets := []struct {
		name        string
		value       string
		distinctive string
	}{
		{"anthropic-key", "sk-ant-" + rep("Ab1-", 8), rep("Ab1-", 8)},
		{"openai-key", "sk-" + rep("Ab1", 10), rep("Ab1", 10)},
		{"github-token", "ghp_" + rep("aB1", 10), rep("aB1", 10)},
		{"slack-token", "xoxb-" + rep("a1-", 8), "xoxb-" + rep("a1-", 8)},
		{"google-api-key", "AIza" + rep("Ab1", 14), "AIza" + rep("Ab1", 14)},
		{"aws-key", "AKIA" + "ABCDEFGHIJKLMNOP", "AKIAABCDEFGHIJKLMNOP"},
		{"jwt", "eyJ" + rep("a", 12) + "." + rep("b", 12) + "." + rep("c", 12),
			"eyJ" + rep("a", 12)},
		{"private-key-block",
			"-----BEGIN RSA PRIVATE KEY-----\n" + rep("Ab1", 20) + "\n-----END RSA PRIVATE KEY-----",
			rep("Ab1", 20)},
		{"long-token", rep("Zm9v", 12), rep("Zm9v", 12)},
	}
	for _, tc := range secrets {
		out := Redact("before " + tc.value + " after")
		if strings.Contains(out, tc.distinctive) {
			t.Fatalf("%s leaked: %q", tc.name, out)
		}
		if !strings.Contains(out, "<redacted: "+tc.name+">") {
			t.Fatalf("%s marker missing: %q", tc.name, out)
		}
		if !LooksLikeSecret(tc.value) {
			t.Fatalf("%s not detected", tc.name)
		}
		if !strings.HasPrefix(out, "before ") || !strings.HasSuffix(out, " after") {
			t.Fatalf("%s shape broken: %q", tc.name, out)
		}
	}
	// An anthropic key is never relabelled as an openai one.
	out := Redact("k sk-ant-" + rep("Ab1-", 8) + " x")
	if strings.Contains(out, "openai-key") {
		t.Fatalf("anthropic relabelled: %q", out)
	}
	// A URL token value is redacted but the URL still reads as a URL.
	out = Redact("see https://example.com/a?token=" + rep("Ab1", 12) + " now")
	if strings.Contains(out, rep("Ab1", 12)) || !strings.Contains(out, "?token=<redacted: long-token>") {
		t.Fatalf("url token: %q", out)
	}
}

func TestRedactSurvivors(t *testing.T) {
	survive := []string{
		"The quick brown fox jumped over the lazy dog, twice.",
		"Read the notes at https://example.com/2026/12/03/long-article-slug-here before you start.",
		"https://cdn.example.com/a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6/sprite.png",
		"/Users/jay/Development/Projects/PersonalProjects/dia-agent/read_web.py",
		"#aabbcc",
		"commit a1b2c3d on the lane branch",
		"pneumonoultramicroscopicsilicovolcanoconiosis",
		`print("hello")`,
		"$ rsync -av --exclude .git ./src/ box:~/work/",
		"Mail someone.long@example.com about the build.",
		"```python\ndef add(a, b):\n    return a + b\n```",
	}
	for _, text := range survive {
		if got := Redact(text); got != text {
			t.Fatalf("survivor changed:\n in: %q\nout: %q", text, got)
		}
		if LooksLikeSecret(text) {
			t.Fatalf("survivor flagged: %q", text)
		}
	}
}

func TestSnippetRedactsBeforeCut(t *testing.T) {
	key := "AIza" + rep("Ab1", 14)
	text := "the deploy key is " + key + " and it is new."
	out := Snippet(text, 44)
	if out != "the deploy key is <redacted: google-api-key>..." {
		t.Fatalf("snippet = %q", out)
	}
	if strings.Contains(out, "AIza") {
		t.Fatalf("snippet leaked a key half: %q", out)
	}
	// Ellipsis only when the text is actually cut.
	short := "Reply noted, thanks."
	if got := Snippet(short, 80); got != short || strings.Contains(got, "...") {
		t.Fatalf("short snippet = %q", got)
	}
	if got := Snippet(short, len(short)); got != short {
		t.Fatalf("exact-fit snippet = %q", got)
	}
	if got := Snippet(rep("x", 40), 20); got != rep("x", 20)+"..." {
		t.Fatalf("cut snippet = %q", got)
	}
	if got := Snippet("", 20); got != "" {
		t.Fatalf("empty snippet = %q", got)
	}
}

func TestRedactMainCheckCodes(t *testing.T) {
	dir := t.TempDir()
	dirty := filepath.Join(dir, "dirty.txt")
	clean := filepath.Join(dir, "clean.txt")
	if err := os.WriteFile(dirty, []byte("the deploy key is sk-ant-"+rep("Ab1-", 8)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clean, []byte("The quick brown fox jumped over the lazy dog.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr strings.Builder
	if code := RedactMain([]string{"--check", dirty}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("dirty check = %d want 1 (stderr %q)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := RedactMain([]string{"--check", clean}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("clean check = %d want 0", code)
	}
	if code := RedactMain([]string{"--bogus"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Fatalf("bad option = %d want 2", code)
	}
}
