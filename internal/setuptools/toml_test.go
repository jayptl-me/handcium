package setuptools

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseTOMLQuotedBracketHeader(t *testing.T) {
	cases := []struct {
		name string
		text string
		key  string
	}{
		{
			name: "basic quoted key with closing bracket",
			text: "[mcp_servers.\"a]b\"]\ncommand = \"/bin/dia\"\n",
			key:  "a]b",
		},
		{
			name: "literal quoted key with closing bracket",
			text: "[mcp_servers.'c]d']\ncommand = \"/bin/dia\"\n",
			key:  "c]d",
		},
		{
			name: "basic quoted key with escaped quote and bracket",
			text: "[mcp_servers.\"e\\\"]f\"]\ncommand = \"/bin/dia\"\n",
			key:  `e"]f`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := parseTOML(tc.text)
			if err != nil {
				t.Fatalf("parseTOML failed: %v", err)
			}
			servers, ok := doc["mcp_servers"].(map[string]any)
			if !ok {
				t.Fatalf("mcp_servers missing or wrong type: %#v", doc)
			}
			entry, ok := servers[tc.key].(map[string]any)
			if !ok {
				t.Fatalf("key %q missing in %#v", tc.key, servers)
			}
			if entry["command"] != "/bin/dia" {
				t.Fatalf("command = %v, want /bin/dia", entry["command"])
			}
		})
	}
}

func TestParseTOMLScalarAndNonTableCollisions(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{
			name: "table header collides with scalar int",
			text: "a = 1\n[a]\nb = 2\n",
		},
		{
			name: "nested table header collides with scalar string",
			text: "a = \"hello\"\n[a.b]\nc = 1\n",
		},
		{
			name: "table header collides with array of scalars",
			text: "a = [1, 2]\n[a.b]\nc = 1\n",
		},
		{
			name: "table header collides with empty array",
			text: "a = []\n[a.b]\nc = 1\n",
		},
		{
			name: "table array header collides with scalar",
			text: "a = \"x\"\n[[a]]\nb = 1\n",
		},
		{
			name: "table array header collides with array of scalars",
			text: "a = [1, 2]\n[[a]]\nb = 1\n",
		},
		{
			name: "nested table array header parent collides with scalar",
			text: "a = 1\n[[a.b]]\nc = 2\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := parseTOML(tc.text)
			if err == nil {
				t.Fatalf("expected collision error, got doc=%#v", doc)
			}
		})
	}
}

func TestParseTOMLTableArraysAndErrors(t *testing.T) {
	text := `
[[mcp_servers]]
name = "other"
command = "/bin/other"

[[mcp_servers]]
name = "dia"
command = "/bin/dia"
args = ["serve"]
`
	doc, err := parseTOML(text)
	if err != nil {
		t.Fatalf("parseTOML: %v", err)
	}
	arr, ok := doc["mcp_servers"].([]any)
	if !ok || len(arr) != 2 {
		t.Fatalf("mcp_servers = %#v, want 2 elements", doc["mcp_servers"])
	}
	second, _ := arr[1].(map[string]any)
	if second["name"] != "dia" || second["command"] != "/bin/dia" {
		t.Fatalf("second = %#v", second)
	}

	if _, err := navigateTOMLArray(map[string]any{}, nil); err == nil {
		t.Fatal("empty segs must fail")
	}
	if _, err := parseTOML("a = 1\nb = 2\n[bad\n"); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("errAt should report line 3, got: %v", err)
	}
}

func TestParseTOMLStringsAndInlineTables(t *testing.T) {
	text := `
escaped = "a\nb\tc\rd\be\ff\"g\\h\u0041\U00000042\z"
literal = 'C:\Users\name\file'
inline = { a = 1, b.c = "hi", d = [true, false, 3.5, 1_000] }
empty_inline = {}
`
	doc, err := parseTOML(text)
	if err != nil {
		t.Fatalf("parseTOML: %v", err)
	}
	wantEscaped := "a\nb\tc\rd\be\ff\"g\\hABz"
	if doc["escaped"] != wantEscaped {
		t.Fatalf("escaped = %q, want %q", doc["escaped"], wantEscaped)
	}
	if doc["literal"] != `C:\Users\name\file` {
		t.Fatalf("literal = %q", doc["literal"])
	}
	inline, ok := doc["inline"].(map[string]any)
	if !ok {
		t.Fatalf("inline = %#v", doc["inline"])
	}
	if inline["a"] != int64(1) {
		t.Fatalf("inline.a = %#v", inline["a"])
	}
	bMap, _ := inline["b"].(map[string]any)
	if bMap["c"] != "hi" {
		t.Fatalf("inline.b = %#v", inline["b"])
	}
	wantD := []any{true, false, 3.5, int64(1000)}
	if !reflect.DeepEqual(inline["d"], wantD) {
		t.Fatalf("inline.d = %#v, want %#v", inline["d"], wantD)
	}
	empty, ok := doc["empty_inline"].(map[string]any)
	if !ok || len(empty) != 0 {
		t.Fatalf("empty_inline = %#v", doc["empty_inline"])
	}

	badInputs := []string{
		`a = "unterminated`,
		"a = \"line1\nline2\"",
		`a = "bad \u12"`,
		`a = "bad \uZZZZ"`,
		`a = "trailing \`,
		`a = 'unterminated`,
		"a = 'line1\nline2'",
		`a = { x = 1`,
		`a = { x = 1 y = 2 }`,
		`a = { x = 1, x = 2 }`,
	}
	for _, bad := range badInputs {
		if _, err := parseTOML(bad); err == nil {
			t.Errorf("expected error for %q, got nil", bad)
		}
	}
}

func TestSpliceTOML(t *testing.T) {
	now := time.Date(2026, 4, 5, 14, 30, 0, 0, time.UTC)
	block := map[string]any{
		"command": "/usr/local/bin/handcium",
		"args":    []any{"serve"},
	}

	tableOut := SpliceTOML("theme = \"dark\"\n", "dia", block, false, now)
	if !strings.Contains(tableOut, "[mcp_servers.dia]") {
		t.Fatalf("table header missing:\n%s", tableOut)
	}
	if err := Validate("toml", tableOut); err != nil {
		t.Fatalf("table output must validate: %v\n%s", err, tableOut)
	}
	if strings.Index(tableOut, "command =") > strings.Index(tableOut, "args =") {
		t.Fatalf("scalars should precede lists:\n%s", tableOut)
	}

	arrOut := SpliceTOML("theme = \"dark\"\n", "dia", block, true, now)
	if !strings.Contains(arrOut, "[[mcp_servers]]\nname = \"dia\"") {
		t.Fatalf("table-array header missing:\n%s", arrOut)
	}
	if err := Validate("toml-array", arrOut); err != nil {
		t.Fatalf("array output must validate: %v\n%s", err, arrOut)
	}
	doc, err := parseTOML(arrOut)
	if err != nil {
		t.Fatalf("parseTOML(arrOut): %v", err)
	}
	servers, _ := doc["mcp_servers"].([]any)
	if len(servers) != 1 {
		t.Fatalf("servers = %#v", servers)
	}
}

func TestParseTOMLMultilineStrings(t *testing.T) {
	text := "basic_trim = \"\"\"\nline 1\nline 2\"\"\"\n" +
		"basic_crlf = \"\"\"\r\nfirst\r\nsecond\"\"\"\n" +
		"basic_cont = \"\"\"\nThe quick brown \\\n  \t fox jumps\"\"\"\n" +
		"basic_quotes = \"\"\"say \"hi\" and \"\"bye\"\"\"\"\"\n" +
		"basic_one_quote = \"\"\"end with quote\"\"\"\"\n" +
		"basic_empty = \"\"\"\"\"\"\n" +
		"lit_trim = '''\nC:\\Users\\dia\n[not_a_table]\n'''\n" +
		"lit_quotes = '''here are 'one' and ''two'''''\n" +
		"lit_empty = ''''''\n"

	doc, err := parseTOML(text)
	if err != nil {
		t.Fatalf("parseTOML failed on multiline strings: %v", err)
	}
	checks := map[string]string{
		"basic_trim":      "line 1\nline 2",
		"basic_crlf":      "first\r\nsecond",
		"basic_cont":      "The quick brown fox jumps",
		"basic_quotes":    `say "hi" and ""bye""`,
		"basic_one_quote": `end with quote"`,
		"basic_empty":     "",
		"lit_trim":        "C:\\Users\\dia\n[not_a_table]\n",
		"lit_quotes":      "here are 'one' and ''two''",
		"lit_empty":       "",
	}
	for k, want := range checks {
		if got, ok := doc[k].(string); !ok || got != want {
			t.Errorf("%s = %#v, want %q", k, doc[k], want)
		}
	}

	badInputs := []struct {
		name string
		text string
	}{
		{"unterminated multiline basic", "a = \"\"\"\nhello"},
		{"unterminated multiline literal", "a = '''\nhello"},
		{"multiline basic key rejected", "\"\"\"a\"\"\" = 1\n"},
		{"multiline literal key rejected", "'''a''' = 1\n"},
		{"too many closing quotes basic", "a = \"\"\"hello\"\"\"\"\"\"\n"},
		{"too many closing quotes literal", "a = '''hello''''''\n"},
	}
	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseTOML(tc.text); err == nil {
				t.Errorf("expected error for %q, got nil", tc.text)
			}
		})
	}
}

func TestParseTOMLQuotedCRLFHeaders(t *testing.T) {
	text := "[mcp_servers.\"a]b\"] # comment\r\ncommand = \"/bin/other\"\r\n" +
		"[mcp_servers.\"dia\"]\r\ncommand = \"/old/python\"\r\n" +
		"[mcp_servers.'c]d']\r\ncommand = \"/bin/third\"\r\n"

	doc, err := parseTOML(text)
	if err != nil {
		t.Fatalf("parseTOML failed on CRLF quoted headers: %v", err)
	}
	servers, ok := doc["mcp_servers"].(map[string]any)
	if !ok {
		t.Fatalf("mcp_servers = %#v", doc["mcp_servers"])
	}
	for _, k := range []string{"a]b", "dia", "c]d"} {
		if _, ok := servers[k].(map[string]any); !ok {
			t.Fatalf("missing key %q in %#v", k, servers)
		}
	}

	segs, isArray, headerEnd, ok := parseTOMLHeaderAt(text, 0)
	if !ok || isArray || !reflect.DeepEqual(segs, []string{"mcp_servers", "a]b"}) {
		t.Fatalf("parseTOMLHeaderAt = (%#v, %v, %d, %v)", segs, isArray, headerEnd, ok)
	}
	wantEnd := strings.Index(text, "\r\n") + 2
	if headerEnd != wantEnd {
		t.Fatalf("headerEnd = %d, want %d (past CRLF)", headerEnd, wantEnd)
	}

	start, end, ok := tomlSpan(text)
	if !ok {
		t.Fatal("tomlSpan must match quoted [mcp_servers.\"dia\"] with CRLF")
	}
	got := text[start:end]
	if !strings.Contains(got, `command = "/old/python"`) || strings.Contains(got, "c]d") || strings.Contains(got, "a]b") {
		t.Fatalf("unexpected CRLF span: %q", got)
	}
}
