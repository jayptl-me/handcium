package setuptools

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testBlock = map[string]any{"type": "local", "command": []any{"/x/.venv/bin/python", "/x/mcp_server.py"}}

// testConfig is a temp checkout + temp HOME with a real binary file and a
// go.mod, so the real Verify passes.
func testConfig(t *testing.T) (Config, string, string) {
	t.Helper()
	root := t.TempDir()
	home := t.TempDir()
	binary := filepath.Join(root, "handcium")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/jayptl-me/handcium\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Root: root, Home: home, Binary: binary, Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	return cfg, root, home
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAlreadyIsStructural(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.jsonc")
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"broken value is not already", `{ "mcp": { "servers": { "dia": BROKEN } } }`, false},
		{"real entry is already", `{ "mcp": { "servers": { "dia": ` + marshalNoEscape(testBlock) + ` } } }`, true},
		{"comment kept and still already", "{\n  // mine\n  \"mcp\": { \"servers\": { \"dia\": " + marshalNoEscape(testBlock) + " } }\n}\n", true},
		{"wrong key is not already", `{ "mcp": { "servers": { "other": ` + marshalNoEscape(testBlock) + ` } } }`, false},
		{"dia without command is not already", `{ "mcp": { "servers": { "dia": { "type": "local" } } } }`, false},
	}
	for _, tc := range cases {
		writeFile(t, p, tc.text)
		if got := Already(p, nil); got != tc.want {
			t.Errorf("%s: Already = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTomlAlready(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	writeFile(t, p, "[mcp_servers.dia]\ncommand = \"/x/py\"\nargs = [\"/x/mcp_server.py\"]\n")
	if !Already(p, nil) {
		t.Error("table with command must be already")
	}
	writeFile(t, p, "[mcp_servers.dia]\nenabled = true\n")
	if Already(p, nil) {
		t.Error("table without command must not be already")
	}
}

func TestSpliceCreatesTheChain(t *testing.T) {
	out, err := SpliceJSON(`{"theme":"dark"}`, []string{"mcp", "servers"}, "dia", testBlock)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate("jsonc", out); err != nil {
		t.Fatalf("spliced output must validate: %v\n%s", err, out)
	}
	if !strings.Contains(out, `"theme":"dark"`) {
		t.Fatalf("other keys must survive: %s", out)
	}
	obj, err := parseJSONAny(stripJSONC(out))
	if err != nil || !hasDiaAnyDepth(obj) {
		t.Fatalf("dia entry missing after splice: %v %v", obj, err)
	}

	out, err = SpliceJSON("{}", []string{"mcp", "servers"}, "dia", testBlock)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate("jsonc", out); err != nil || !strings.Contains(out, `"dia"`) {
		t.Fatalf("empty root: err=%v out=%s", err, out)
	}

	out, err = SpliceJSON("{\n  // mine\n  \"theme\": \"dark\"\n}\n", []string{"mcp", "servers"}, "dia", testBlock)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate("jsonc", out); err != nil {
		t.Fatalf("comment case must validate: %v", err)
	}
	if !strings.Contains(out, "// mine") {
		t.Fatalf("comment must survive: %s", out)
	}
}

func TestSpliceRefusesWhenParentExistsWithoutChild(t *testing.T) {
	_, err := SpliceJSON(`{ "mcp": { } }`, []string{"mcp", "servers"}, "dia", testBlock)
	if err == nil || !strings.Contains(err.Error(), "servers") {
		t.Fatalf("err = %v, want a refusal naming servers", err)
	}
}

func TestValidateRaisesOnePlainError(t *testing.T) {
	err := Validate("jsonc", `{ "dia": BROKEN }`)
	if err == nil || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("err = %v", err)
	}
}

func doctorCfg(t *testing.T, token bool, health func() (map[string]any, error)) (Config, *bytes.Buffer) {
	t.Helper()
	cfg, root, _ := testConfig(t)
	if token {
		writeFile(t, filepath.Join(root, ".bridge-token"), strings.Repeat("x", 48)+"\n")
	}
	cfg.Health = health
	return cfg, cfg.Out.(*bytes.Buffer)
}

func TestDoctorExitCodes(t *testing.T) {
	health := func(m map[string]any) func() (map[string]any, error) {
		return func() (map[string]any, error) { return m, nil }
	}
	// Bridge down is a fault.
	cfg, out := doctorCfg(t, true, func() (map[string]any, error) {
		return nil, errors.New("connection refused")
	})
	if rc := Doctor(cfg); rc != 1 || !strings.Contains(out.String(), "DOWN") {
		t.Fatalf("down: rc=%d out=%s", rc, out.String())
	}
	// Extension not polling yet is not a fault.
	cfg, out = doctorCfg(t, true, health(map[string]any{
		"ok": true, "polls": float64(1), "pollers": float64(0), "last_poll_seconds_ago": nil}))
	if rc := Doctor(cfg); rc != 0 || !strings.Contains(out.String(), "WAIT") {
		t.Fatalf("wait: rc=%d out=%s", rc, out.String())
	}
	// Polling is ok.
	cfg, out = doctorCfg(t, true, health(map[string]any{
		"ok": true, "polls": float64(1), "pollers": float64(1), "last_poll_seconds_ago": float64(1)}))
	if rc := Doctor(cfg); rc != 0 || !strings.Contains(out.String(), "OK  the extension is polling") {
		t.Fatalf("polling: rc=%d out=%s", rc, out.String())
	}
	// Missing token is a fault.
	cfg, out = doctorCfg(t, false, health(map[string]any{
		"ok": true, "polls": float64(1), "pollers": float64(1), "last_poll_seconds_ago": float64(1)}))
	if rc := Doctor(cfg); rc != 1 || !strings.Contains(out.String(), "MISSING") {
		t.Fatalf("missing token: rc=%d out=%s", rc, out.String())
	}
}

func TestWriteRefusalPointsTheWay(t *testing.T) {
	cfg, _, home := testConfig(t)
	looked := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	rc := Write(cfg, []string{"opencode"}, false, false)
	text := cfg.Out.(*bytes.Buffer).String()
	if rc != 1 {
		t.Fatalf("rc=%d out=%s", rc, text)
	}
	if !strings.Contains(text, looked) || !strings.Contains(text, "Run opencode once") {
		t.Fatalf("refusal must name the path and next step:\n%s", text)
	}
	if strings.Contains(text, "is opencode installed") {
		t.Fatalf("refusal must not ask a dead-end question:\n%s", text)
	}
}

func TestClaudeWritesWhereClaudeReads(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".claude.json")
	writeFile(t, p, "{\"theme\":\"dark\"}\n")
	if rc := Write(cfg, []string{"claude"}, false, false); rc != 0 {
		t.Fatalf("rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	afterText := mustRead(t, p)
	var after map[string]any
	if err := json.Unmarshal([]byte(afterText), &after); err != nil {
		t.Fatal(err)
	}
	servers, ok := after["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("Claude Code reads mcpServers.handcium, got %s", afterText)
	}
	entry, ok := servers["handcium"].(map[string]any)
	if !ok || entry["command"] != cfg.Binary {
		t.Fatalf("handcium entry = %v", servers["handcium"])
	}
	if _, root := after["dia"]; root {
		t.Fatal("a root-level dia is invisible to Claude Code - never write one")
	}
	if !strings.Contains(afterText, `"theme":"dark"`) {
		t.Fatalf("other keys survive byte-identically: %s", afterText)
	}
}

func TestStrayRootDiaIsMigrated(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".claude.json")
	initial := "{\"theme\":\"dark\",\"dia\":{\"type\":\"stdio\"," +
		"\"command\":\"/old/py\",\"args\":[\"/old/mcp_server.py\"]},\"editor\":\"vim\"}\n"
	writeFile(t, p, initial)
	if rc := Write(cfg, []string{"claude"}, false, false); rc != 0 {
		t.Fatalf("rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	afterText := mustRead(t, p)
	var after map[string]any
	if err := json.Unmarshal([]byte(afterText), &after); err != nil {
		t.Fatal(err)
	}
	if _, root := after["dia"]; root {
		t.Fatal("the stray root entry is migrated away, not duplicated")
	}
	servers := after["mcpServers"].(map[string]any)
	want := blockStdio(cfg)
	gotEntry, _ := servers["handcium"].(map[string]any)
	if gotEntry["command"] != want["command"] || gotEntry["type"] != "stdio" {
		t.Fatalf("handcium = %v, want %v", gotEntry, want)
	}
	if !strings.Contains(afterText, `"theme":"dark"`) || !strings.Contains(afterText, `"editor":"vim"`) {
		t.Fatalf("other keys survive byte-identically: %s", afterText)
	}
	backups, err := filepath.Glob(p + ".bak-dia-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v err=%v", backups, err)
	}
	var before, bakObj map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, backups[0])), &bakObj); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(initial), &before); err != nil {
		t.Fatal(err)
	}
	if marshalNoEscape(bakObj) != marshalNoEscape(before) {
		t.Fatal("the backup is the exact pre-write file")
	}
	if !strings.Contains(cfg.Out.(*bytes.Buffer).String(), "removed a stray root-level") {
		t.Fatalf("the write says what it did:\n%s", cfg.Out.(*bytes.Buffer).String())
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCheckReadsThePathTheHarnessReads(t *testing.T) {
	run := func(body string) string {
		cfg, _, home := testConfig(t)
		writeFile(t, filepath.Join(home, ".claude.json"), body)
		if rc := Check(cfg); rc != 0 {
			t.Fatalf("check rc=%d, only verify faults redden it", rc)
		}
		for _, line := range strings.Split(cfg.Out.(*bytes.Buffer).String(), "\n") {
			if strings.HasPrefix(line, "claude ") {
				return line
			}
		}
		t.Fatalf("no claude line in:\n%s", cfg.Out.(*bytes.Buffer).String())
		return ""
	}
	rootOnly := run(`{"dia":{"type":"stdio","command":"/x/py","args":["/x/s.py"]}}`)
	if !strings.Contains(rootOnly, "NO dia entry") {
		t.Fatalf("root-only dia must fail the check: %s", rootOnly)
	}
	nested := run(`{"mcpServers":{"dia":{"type":"stdio","command":"/x/py","args":["/x/s.py"]}}}`)
	if !strings.Contains(nested, "dia present") {
		t.Fatalf("mcpServers dia must pass: %s", nested)
	}
}

func TestOtherHarnessPathsUnchanged(t *testing.T) {
	cfg, _, _ := testConfig(t)
	want := map[string][]string{
		"opencode":       {"mcp", "servers"},
		"kilo":           {"mcp"},
		"codex":          {"mcp_servers"},
		"claude":         {"mcpServers"},
		"antigravity":    {"mcpServers"},
		"grok":           {"mcp_servers"},
		"gemini-cli":     {"mcpServers"},
		"kiro":           {"mcpServers"},
		"hermes":         {},
		"zed":            {"context_servers"},
		"vibe":           {"mcp_servers"},
		"cursor":         {"mcpServers"},
		"sixth":          {"mcpServers"},
		"muse":           {"mcpServers"},
		"claude-desktop": {"mcpServers"},
		"devin":          {},
		"goose":          {},
	}
	for _, h := range Harnesses(cfg) {
		w, ok := want[h.Key]
		if !ok {
			t.Fatalf("unexpected harness %s", h.Key)
		}
		if strings.Join(h.Parent, "\x00") != strings.Join(w, "\x00") {
			t.Errorf("%s parent = %v, want %v", h.Key, h.Parent, w)
		}
	}
	if len(Harnesses(cfg)) != len(want) {
		t.Fatalf("harness count changed: %d", len(Harnesses(cfg)))
	}
}

func TestNewHarnessesShapeFreshWriteAndKeepOther(t *testing.T) {
	cfg, _, _ := testConfig(t)
	antigravity, ok := harnessByKey(cfg, "antigravity")
	if !ok {
		t.Fatal("antigravity missing from Harnesses()")
	}
	antigravityIde := filepath.Join(".gemini", "antigravity-ide", "mcp_config.json")
	foundPath := false
	for _, p := range antigravity.Paths {
		if p == antigravityIde {
			foundPath = true
		}
	}
	if !foundPath {
		t.Fatalf("antigravity paths %v do not include %s", antigravity.Paths, antigravityIde)
	}

	cases := []struct {
		key     string
		rel     string
		format  string
		parent  []string
		initial string
	}{
		{
			key:    "grok",
			rel:    filepath.Join(".grok", "config.toml"),
			format: "toml",
			parent: []string{"mcp_servers"},
			initial: "[cli]\ntheme = \"dark\"\n\n[mcp_servers.other]\n" +
				"command = \"/bin/other\"\nargs = [\"/x/other\"]\n",
		},
		{
			key:     "gemini-cli",
			rel:     filepath.Join(".gemini", "settings.json"),
			format:  "json",
			parent:  []string{"mcpServers"},
			initial: `{"theme":"dark","mcpServers":{"other":{"command":"/bin/other","args":["/x/other"]}}}`,
		},
		{
			key:     "kiro",
			rel:     filepath.Join(".kiro", "settings", "mcp.json"),
			format:  "json",
			parent:  []string{"mcpServers"},
			initial: `{"theme":"dark","mcpServers":{"other":{"command":"/bin/other","args":["/x/other"],"timeout":1234}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			cfg, _, home := testConfig(t)
			h, ok := harnessByKey(cfg, tc.key)
			if !ok {
				t.Fatalf("%s missing from Harnesses()", tc.key)
			}
			if h.Format != tc.format {
				t.Errorf("%s format = %q, want %q", tc.key, h.Format, tc.format)
			}
			if len(h.Paths) != 1 || h.Paths[0] != tc.rel {
				t.Errorf("%s paths = %v, want [%s]", tc.key, h.Paths, tc.rel)
			}
			if strings.Join(h.Parent, "\x00") != strings.Join(tc.parent, "\x00") {
				t.Errorf("%s parent = %v, want %v", tc.key, h.Parent, tc.parent)
			}
			if h.Note == "" {
				t.Errorf("%s has no source note", tc.key)
			}
			path := filepath.Join(home, tc.rel)
			writeFile(t, path, tc.initial)
			if rc := Write(cfg, []string{tc.key}, false, false); rc != 0 {
				t.Fatalf("%s write rc=%d out=%s", tc.key, rc, cfg.Out.(*bytes.Buffer).String())
			}
			doc, err := parseForFormat(mustRead(t, path), h.Format)
			if err != nil {
				t.Fatalf("%s output does not parse: %v", tc.key, err)
			}
			root, ok := doc.(map[string]any)
			if !ok {
				t.Fatalf("%s root is not an object", tc.key)
			}
			servers, ok := root[h.Parent[0]].(map[string]any)
			if !ok {
				t.Fatalf("%s parent %s missing: %s", tc.key, h.Parent[0], mustRead(t, path))
			}
			entry, ok := servers["handcium"].(map[string]any)
			if !ok || !pointsHere(cfg, entry) {
				t.Fatalf("%s handcium entry = %#v", tc.key, servers["handcium"])
			}
			other, ok := servers["other"].(map[string]any)
			if !ok || other["command"] != "/bin/other" {
				t.Fatalf("%s existing other entry did not survive: %#v", tc.key, servers["other"])
			}
			if tc.key == "grok" && entry["enabled"] != true {
				t.Fatalf("grok entry must carry enabled = true: %#v", entry)
			}
			if tc.key == "kiro" && entry["timeout"] != float64(90000) {
				t.Fatalf("kiro entry must carry timeout 90000: %#v", entry)
			}
			if tc.key == "gemini-cli" {
				if _, has := entry["type"]; has {
					t.Fatalf("gemini-cli entry must match the real file (no type): %#v", entry)
				}
			}
		})
	}
}

func TestMaskRedactsSecretsKeepsKeys(t *testing.T) {
	in := `{"api_token": "supersecretvalue", "theme": "darkmode"}`
	out := Mask(in)
	if strings.Contains(out, "supersecretvalue") || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("mask leaked: %s", out)
	}
	if !strings.Contains(out, `"api_token"`) || !strings.Contains(out, `"darkmode"`) {
		t.Fatalf("mask must keep keys and plain values readable: %s", out)
	}
}

func TestFetchHealthSendsTokenAndRefusesRedirect(t *testing.T) {
	targetHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit = true
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer target.Close()

	var seenToken string
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenToken = r.Header.Get("x-bridge-token")
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	cfg, root, _ := testConfig(t)
	cfg.Health = nil
	cfg.BridgeURL = redirector.URL
	writeFile(t, filepath.Join(root, ".bridge-token"), "setuptools-secret\n")

	if _, err := fetchHealth(cfg); err == nil {
		t.Fatal("fetchHealth must fail on HTTP 302 redirect")
	}
	if seenToken != "setuptools-secret" {
		t.Fatalf("fetchHealth x-bridge-token = %q, want setuptools-secret", seenToken)
	}
	if targetHit {
		t.Fatal("fetchHealth followed HTTP 302 redirect")
	}
}

func TestMaskRedactsTOMLDoubleAndSingleQuotedSecrets(t *testing.T) {
	in := strings.Join([]string{
		`[mcp_servers.other]`,
		`api_token = "toml-double-secret-value"`,
		`auth_secret = 'toml-single-secret-value'`,
		`"bearer_key" = "quoted-key-secret-value"`,
		`theme = "darkmode"`,
		`mode = 'readonly'`,
		`+{"password": "json-secret-value"}`,
	}, "\n")
	out := Mask(in)
	for _, leaked := range []string{
		"toml-double-secret-value",
		"toml-single-secret-value",
		"quoted-key-secret-value",
		"json-secret-value",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("mask leaked %q in:\n%s", leaked, out)
		}
	}
	for _, want := range []string{
		`api_token = "[REDACTED]"`,
		`auth_secret = '[REDACTED]'`,
		`"bearer_key" = "[REDACTED]"`,
		`theme = "darkmode"`,
		`mode = 'readonly'`,
		`"password": "[REDACTED]"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("mask missing %q in:\n%s", want, out)
		}
	}
}

func TestJSONCStrippingPreservesStringsAndInlineComments(t *testing.T) {
	// Strings containing //, /* */, and trailing-comma-like sequences must survive,
	// and inline // comments must be accepted by Validate, Already, and parseForFormat.
	text := "{\n" +
		"  \"url\": \"https://example.com/*keep*/path\", // inline comment\n" +
		"  \"pattern\": \"a, } /* not a comment */\",\n" +
		"  /* block\n" +
		"     comment */\n" +
		"  \"mcp\": {\n" +
		"    \"servers\": {\n" +
		"      \"dia\": { \"command\": [\"/bin/handcium\", \"serve\"], }, // trailing comma + inline\n" +
		"    },\n" +
		"  },\n" +
		"}\n"

	if err := Validate("jsonc", text); err != nil {
		t.Fatalf("Validate(jsonc) rejected valid JSONC: %v", err)
	}

	obj, err := parseForFormat(text, "jsonc")
	if err != nil {
		t.Fatalf("parseForFormat(jsonc) failed: %v", err)
	}
	m := obj.(map[string]any)
	if m["url"] != "https://example.com/*keep*/path" {
		t.Fatalf("url altered: %q", m["url"])
	}
	if m["pattern"] != "a, } /* not a comment */" {
		t.Fatalf("pattern altered: %q", m["pattern"])
	}

	p := filepath.Join(t.TempDir(), "opencode.jsonc")
	writeFile(t, p, text)
	if !Already(p, []string{"mcp", "servers"}) {
		t.Fatal("Already must find dia in valid JSONC with inline comments")
	}

	// Unterminated block comment must be rejected cleanly.
	unterminated := "{\n  \"a\": 1 /* unterminated\n}\n"
	if err := Validate("jsonc", unterminated); err == nil {
		t.Fatal("Validate(jsonc) must reject unterminated /* comment")
	}
}

func TestRegisterMainWriteAllFiltersUnproved(t *testing.T) {
	cfg, _, home := testConfig(t)
	claudePath := filepath.Join(home, ".claude.json")
	cursorPath := filepath.Join(home, ".cursor", "mcp.json")
	writeFile(t, claudePath, `{"theme":"dark"}`+"\n")
	writeFile(t, cursorPath, `{"theme":"dark"}`+"\n")

	// --write-all without --force-unproved must write proved harnesses and exit 0.
	if rc := RegisterMain([]string{"--write-all"}, cfg); rc != 0 {
		t.Fatalf("--write-all with unproved present: rc=%d, want 0\nout:\n%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	if !Already(claudePath, []string{"mcpServers"}) {
		t.Fatal("proved harness claude should have been written")
	}
	if Already(cursorPath, []string{"mcpServers"}) {
		t.Fatal("unproved harness cursor must not be written without --force-unproved")
	}

	// Explicit --write cursor without --force-unproved must still refuse (exit 1).
	cfg.Out = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--write", "cursor"}, cfg); rc != 1 {
		t.Fatalf("--write cursor without force: rc=%d, want 1", rc)
	}

	// --write-all --force-unproved writes unproved harnesses too.
	cfg.Out = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--write-all", "--force-unproved"}, cfg); rc != 0 {
		t.Fatalf("--write-all --force-unproved: rc=%d\nout:\n%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	if !Already(cursorPath, []string{"mcpServers"}) {
		t.Fatal("cursor should have been written with --force-unproved")
	}
}

func TestStripJSONC(t *testing.T) {
	t.Run("preserves newlines in block comments", func(t *testing.T) {
		in := "{\n/* line 1\nline 2\nline 3 */\n\"a\": 1,\n}\n"
		got := stripJSONC(in)
		if strings.Count(got, "\n") != strings.Count(in, "\n") {
			t.Fatalf("newline count changed: got %d, want %d\n%q", strings.Count(got, "\n"), strings.Count(in, "\n"), got)
		}
		if _, err := parseJSONAny(got); err != nil {
			t.Fatalf("parseJSONAny failed: %v\n%q", err, got)
		}
	})

	t.Run("preserves escaped quotes and slashes inside strings", func(t *testing.T) {
		in := `{"a": "quote \" // not comment", "b": "end \\", "arr": [1, 2,],}`
		got := stripJSONC(in)
		obj, err := parseJSONAny(got)
		if err != nil {
			t.Fatalf("parseJSONAny failed: %v\n%q", err, got)
		}
		m := obj.(map[string]any)
		if m["a"] != `quote " // not comment` || m["b"] != `end \` {
			t.Fatalf("strings altered: %#v", m)
		}
	})

	t.Run("leaves unterminated block comment intact", func(t *testing.T) {
		in := `{"a": 1 /* unterminated`
		got := stripJSONC(in)
		if !strings.Contains(got, "/* unterminated") {
			t.Fatalf("unterminated block comment was stripped: %q", got)
		}
		if _, err := parseJSONAny(got); err == nil {
			t.Fatal("expected parse error for unterminated block comment")
		}
	})

	t.Run("strips trailing comma separated by comment", func(t *testing.T) {
		in := "{\"a\": 1, /* comment */ }"
		got := stripJSONC(in)
		if _, err := parseJSONAny(got); err != nil {
			t.Fatalf("parseJSONAny failed: %v\n%q", err, got)
		}
	})
}

func TestDiffHelpers(t *testing.T) {
	if got := formatRange(0, 1); got != "1" {
		t.Fatalf("formatRange(0, 1) = %q, want 1", got)
	}
	if got := formatRange(3, 0); got != "3,0" {
		t.Fatalf("formatRange(3, 0) = %q, want 3,0", got)
	}
	if got := formatRange(2, 4); got != "3,4" {
		t.Fatalf("formatRange(2, 4) = %q, want 3,4", got)
	}

	if got := splitLines(""); len(got) != 0 {
		t.Fatalf("splitLines empty = %#v", got)
	}
	if got := splitLines("a\r\nb\r\n"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("splitLines CRLF = %#v", got)
	}
	if got := splitLines("a\nb"); len(got) != 2 || got[1] != "b" {
		t.Fatalf("splitLines no trailing newline = %#v", got)
	}

	diff := unifiedDiff("line1\nline2\nline3\n", "line1\nchanged\nline3\n")
	for _, want := range []string{"--- before", "+++ after", "@@ -1,3 +1,3 @@", " line1", "-line2", "+changed", " line3"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("unifiedDiff missing %q:\n%s", want, diff)
		}
	}
	same := unifiedDiff("a\n", "a\n")
	if strings.Contains(same, "@@") {
		t.Fatalf("identical inputs should produce no hunks:\n%s", same)
	}
}

func TestListAndRegisterMainFlags(t *testing.T) {
	cfg, _, home := testConfig(t)
	claudePath := filepath.Join(home, ".claude.json")
	writeFile(t, claudePath, `{"theme":"dark"}`+"\n")

	// List output includes binary, root, PROVED, unproved, and found path.
	if rc := List(cfg); rc != 0 {
		t.Fatalf("List rc=%d", rc)
	}
	listOut := cfg.Out.(*bytes.Buffer).String()
	for _, want := range []string{"binary:", "root:", "PROVED", "unproved", "found " + claudePath, "--force-unproved"} {
		if !strings.Contains(listOut, want) {
			t.Fatalf("List missing %q:\n%s", want, listOut)
		}
	}

	// --list via RegisterMain
	cfg.Out = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--list"}, cfg); rc != 0 || !strings.Contains(cfg.Out.(*bytes.Buffer).String(), "claude") {
		t.Fatalf("--list rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}

	// --check via RegisterMain
	cfg.Out = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--check"}, cfg); rc != 0 || !strings.Contains(cfg.Out.(*bytes.Buffer).String(), "NO dia entry") {
		t.Fatalf("--check rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}

	// --dry-run via RegisterMain writes nothing and prints diff.
	cfg.Out = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--write", "claude", "--dry-run"}, cfg); rc != 0 {
		t.Fatalf("--dry-run rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	dryOut := cfg.Out.(*bytes.Buffer).String()
	if !strings.Contains(dryOut, "would write") || !strings.Contains(dryOut, "+++ after") {
		t.Fatalf("--dry-run output unexpected:\n%s", dryOut)
	}
	if Already(claudePath, []string{"mcpServers"}) {
		t.Fatal("--dry-run must not modify file")
	}

	// No args prints usage and exits 0.
	cfg.Out = &bytes.Buffer{}
	if rc := RegisterMain(nil, cfg); rc != 0 || !strings.Contains(cfg.Out.(*bytes.Buffer).String(), "usage: register") {
		t.Fatalf("no-args rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}

	// --help exits 0.
	cfg.Out = &bytes.Buffer{}
	cfg.Err = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--help"}, cfg); rc != 0 {
		t.Fatalf("--help rc=%d, want 0", rc)
	}

	// Unknown flag exits 2.
	cfg.Out = &bytes.Buffer{}
	cfg.Err = &bytes.Buffer{}
	if rc := RegisterMain([]string{"--not-a-real-flag"}, cfg); rc != 2 {
		t.Fatalf("unknown flag rc=%d, want 2", rc)
	}
}

func TestSpliceJSONEmptyObjectsProduceValidStrictJSON(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		parent []string
	}{
		{"empty root with parent chain", `{}`, []string{"mcpServers"}},
		{"empty parent object", `{"mcpServers":{}}`, []string{"mcpServers"}},
		{"empty root with no parent", `{}`, nil},
		{"empty parent with whitespace", "{\n  \"mcpServers\": {\n  }\n}\n", []string{"mcpServers"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := SpliceJSON(tc.text, tc.parent, "dia", testBlock)
			if err != nil {
				t.Fatalf("SpliceJSON failed: %v", err)
			}
			if err := Validate("json", out); err != nil {
				t.Fatalf("Validate(json) rejected spliced output: %v\n%s", err, out)
			}
		})
	}
}

func TestParseJSONAnyRejectsTrailingTokens(t *testing.T) {
	badInputs := []struct {
		name string
		text string
	}{
		{"trailing garbage", `{"a": 1} garbage`},
		{"second json object", `{"a": 1} {"b": 2}`},
		{"trailing number", `{"a": 1} 42`},
	}
	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseJSONAny(tc.text); err == nil {
				t.Fatalf("parseJSONAny(%q) succeeded, want error", tc.text)
			}
			if err := Validate("json", tc.text); err == nil {
				t.Fatalf("Validate(json, %q) succeeded, want error", tc.text)
			}
		})
	}
}

func TestVerifyRejectsDirectoryBinary(t *testing.T) {
	cfg, root, _ := testConfig(t)
	dirBin := filepath.Join(root, "handcium-dir")
	if err := os.MkdirAll(dirBin, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Binary = dirBin
	problems := Verify(cfg)
	if len(problems) == 0 {
		t.Fatalf("Verify accepted directory %s as a binary", dirBin)
	}
}
func withExecAndCwd(t *testing.T, exe, cwd string) {
	t.Helper()
	oldExe, oldCwd := osExecutable, osGetwd
	osExecutable = func() (string, error) { return exe, nil }
	osGetwd = func() (string, error) { return cwd, nil }
	t.Cleanup(func() {
		osExecutable = oldExe
		osGetwd = oldCwd
	})
}

func TestFindRepoRootPrioritizesExeAndVerifiesModule(t *testing.T) {
	t.Run("exe checkout beats cwd checkout and untrusted cwd", func(t *testing.T) {
		exeRepo := realTempDir(t)
		writeFile(t, filepath.Join(exeRepo, "go.mod"), "module github.com/jayptl-me/handcium\n")
		exePath := filepath.Join(exeRepo, "bin", "handcium")
		writeFile(t, exePath, "#!/bin/sh\n")

		cwdRepo := realTempDir(t)
		writeFile(t, filepath.Join(cwdRepo, "go.mod"), "module github.com/jayptl-me/handcium\n")

		withExecAndCwd(t, exePath, cwdRepo)
		if got := findRepoRoot(); got != exeRepo {
			t.Fatalf("findRepoRoot() = %q, want exe repo %q", got, exeRepo)
		}
	})

	t.Run("untrusted go repo in cwd is ignored", func(t *testing.T) {
		exeDir := realTempDir(t)
		exePath := filepath.Join(exeDir, "handcium")
		writeFile(t, exePath, "#!/bin/sh\n")

		untrusted := realTempDir(t)
		writeFile(t, filepath.Join(untrusted, "go.mod"), "module example.com/untrusted\n")

		withExecAndCwd(t, exePath, untrusted)
		if got := findRepoRoot(); got == untrusted {
			t.Fatalf("findRepoRoot() accepted untrusted Go repo %q", untrusted)
		} else if got != exeDir {
			t.Fatalf("findRepoRoot() = %q, want exe dir fallback %q", got, exeDir)
		}
	})

	t.Run("falls back to verified cwd checkout during go run", func(t *testing.T) {
		goRunDir := realTempDir(t)
		exePath := filepath.Join(goRunDir, "handcium")
		writeFile(t, exePath, "#!/bin/sh\n")

		checkout := realTempDir(t)
		writeFile(t, filepath.Join(checkout, "go.mod"), "// comment\nmodule github.com/jayptl-me/handcium // inline\n")
		sub := filepath.Join(checkout, "cmd", "handcium")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}

		withExecAndCwd(t, exePath, sub)
		if got := findRepoRoot(); got != checkout {
			t.Fatalf("findRepoRoot() = %q, want verified cwd checkout %q", got, checkout)
		}
	})

	t.Run("resolves symlinked executable before walking up", func(t *testing.T) {
		checkout := realTempDir(t)
		writeFile(t, filepath.Join(checkout, "go.mod"), "module github.com/jayptl-me/handcium\n")
		realExe := filepath.Join(checkout, "handcium")
		writeFile(t, realExe, "#!/bin/sh\n")

		linkDir := realTempDir(t)
		linkExe := filepath.Join(linkDir, "handcium")
		if err := os.Symlink(realExe, linkExe); err != nil {
			t.Fatal(err)
		}

		untrusted := realTempDir(t)
		writeFile(t, filepath.Join(untrusted, "go.mod"), "module example.com/other\n")

		withExecAndCwd(t, linkExe, untrusted)
		if got := findRepoRoot(); got != checkout {
			t.Fatalf("findRepoRoot() = %q, want symlink target checkout %q", got, checkout)
		}
	})
}

func TestPickBinaryAndVerifyRequireHandciumModule(t *testing.T) {
	realExeDir := realTempDir(t)
	realExe := filepath.Join(realExeDir, "handcium")
	writeFile(t, realExe, "#!/bin/sh\n")

	untrusted := realTempDir(t)
	writeFile(t, filepath.Join(untrusted, "go.mod"), "module example.com/other\n")
	planted := filepath.Join(untrusted, "handcium")
	writeFile(t, planted, "#!/bin/sh\n")

	withExecAndCwd(t, realExe, untrusted)

	if got := pickBinary(Config{Root: untrusted}); got != realExe {
		t.Fatalf("pickBinary(untrusted) = %q, want %q (must not select planted %q)", got, realExe, planted)
	}

	problems := Verify(Config{Root: untrusted, Binary: realExe})
	if len(problems) == 0 {
		t.Fatalf("Verify(untrusted) passed, want module verification failure")
	}

	legacyOnly := realTempDir(t)
	writeFile(t, filepath.Join(legacyOnly, "mcp_server.py"), "# legacy\n")
	if probs := Verify(Config{Root: legacyOnly, Binary: realExe}); len(probs) == 0 {
		t.Fatalf("Verify(legacyOnly without verified go.mod) passed, want failure")
	}

	verified := realTempDir(t)
	writeFile(t, filepath.Join(verified, "go.mod"), "module github.com/jayptl-me/handcium\n")
	verifiedBin := filepath.Join(verified, "handcium")
	writeFile(t, verifiedBin, "#!/bin/sh\n")

	if got := pickBinary(Config{Root: verified}); got != verifiedBin {
		t.Fatalf("pickBinary(verified) = %q, want %q", got, verifiedBin)
	}
	if probs := Verify(Config{Root: verified, Binary: verifiedBin}); len(probs) != 0 {
		t.Fatalf("Verify(verified) = %v, want no problems", probs)
	}
}

func TestHasDiaStrictCommandAndNoSlices(t *testing.T) {
	// Type-only dia entry must be rejected by hasDiaAt and hasDiaAnyDepth.
	typeOnly := map[string]any{
		"mcpServers": map[string]any{
			"dia": map[string]any{"type": "stdio"},
		},
	}
	if hasDiaAt(typeOnly, []string{"mcpServers"}) {
		t.Fatal("hasDiaAt must require command, not type")
	}
	if hasDiaAnyDepth(typeOnly) {
		t.Fatal("hasDiaAnyDepth must require command, not type")
	}

	// Slice-nested dia entry must be ignored by hasDiaAnyDepth.
	sliceNested := map[string]any{
		"items": []any{
			map[string]any{
				"dia": map[string]any{"command": "/bin/dia"},
			},
			map[string]any{
				"name":    "dia",
				"command": "/bin/dia",
			},
		},
	}
	if hasDiaAnyDepth(sliceNested) {
		t.Fatal("hasDiaAnyDepth must not recurse into slices")
	}

	// Map-nested dia entry with command must be accepted.
	withCommand := map[string]any{
		"mcpServers": map[string]any{
			"dia": map[string]any{"command": "/bin/dia", "type": "stdio"},
		},
	}
	if !hasDiaAt(withCommand, []string{"mcpServers"}) {
		t.Fatal("hasDiaAt must accept dia entry with command")
	}
	if !hasDiaAnyDepth(withCommand) {
		t.Fatal("hasDiaAnyDepth must accept dia entry with command")
	}

	// Already with explicit parent rejects type-only entry.
	dir := t.TempDir()
	p := filepath.Join(dir, "claude.json")
	writeFile(t, p, `{"mcpServers":{"dia":{"type":"stdio"}}}`)
	if Already(p, []string{"mcpServers"}) {
		t.Fatal("Already must return false for type-only dia entry")
	}
}

func TestStrictSpliceJSONPartialParentAndWrap(t *testing.T) {
	// Partial parent chain is refused strictly by SpliceJSON.
	if _, err := SpliceJSON(`{"mcp":{"other":1}}`, []string{"mcp", "servers"}, "dia", testBlock); err == nil {
		t.Fatal("SpliceJSON must refuse when outer parent exists without inner key")
	}

	// Absent parent chain wraps all keys in order.
	out, err := SpliceJSON(`{"theme":"dark"}`, []string{"a", "b", "c"}, "dia", testBlock)
	if err != nil {
		t.Fatalf("SpliceJSON failed: %v", err)
	}
	if err := Validate("json", out); err != nil {
		t.Fatalf("SpliceJSON output invalid: %v\n%s", err, out)
	}
	obj, err := parseJSONAny(out)
	if err != nil || !hasDiaAt(obj, []string{"a", "b", "c"}) {
		t.Fatalf("wrapped chain missing dia at a.b.c: err=%v out=%s", err, out)
	}
}

// legacyClaudeConfig is what an older version wrote: one entry, under the
// legacy name, where Claude Code reads entries.
const legacyClaudeConfig = `{"theme":"dark","mcpServers":{"dia":{"type":"stdio",` +
	`"command":"/old/py","args":["/old/mcp_server.py"]}}}`

func claudeServers(t *testing.T, path string) map[string]any {
	t.Helper()
	obj, err := parseJSONAny(mustRead(t, path))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	root, ok := obj.(map[string]any)
	if !ok {
		t.Fatalf("%s: root is not an object", path)
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("%s: mcpServers missing: %s", path, mustRead(t, path))
	}
	return servers
}

// A config an older version wrote is adopted: the entry is renamed in place,
// so the file holds one entry and not two, and its own values stay.
func TestRegisterAdoptsALegacyDiaEntry(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".claude.json")
	writeFile(t, p, legacyClaudeConfig)

	if rc := Write(cfg, []string{"claude"}, false, false); rc != 0 {
		t.Fatalf("rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	servers := claudeServers(t, p)
	if _, left := servers["dia"]; left {
		t.Fatalf("the legacy entry is left behind: %v", servers)
	}
	entry, ok := servers["handcium"].(map[string]any)
	if !ok {
		t.Fatalf("no handcium entry after register: %v", servers)
	}
	if len(servers) != 1 {
		t.Fatalf("want exactly one entry, got %v", servers)
	}
	if entry["command"] != "/old/py" {
		t.Fatalf("renamed in place keeps the entry's own values, got %v", entry)
	}
	if after := mustRead(t, p); !strings.Contains(after, `"theme":"dark"`) {
		t.Fatalf("other keys survive byte-identically: %s", after)
	}
	if out := cfg.Out.(*bytes.Buffer).String(); !strings.Contains(out, "renamed the legacy") {
		t.Fatalf("the write says what it did:\n%s", out)
	}
}

// Register twice leaves exactly one entry: the second run has nothing to do.
func TestRegisterTwiceLeavesOneEntry(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".claude.json")
	writeFile(t, p, legacyClaudeConfig)
	for run := 1; run <= 2; run++ {
		cfg.Out = &bytes.Buffer{}
		if rc := Write(cfg, []string{"claude"}, false, false); rc != 0 {
			t.Fatalf("run %d: rc=%d out=%s", run, rc, cfg.Out.(*bytes.Buffer).String())
		}
		servers := claudeServers(t, p)
		if len(servers) != 1 {
			t.Fatalf("run %d leaves %d entries: %v", run, len(servers), servers)
		}
		if _, ok := servers["handcium"].(map[string]any); !ok {
			t.Fatalf("run %d leaves %v, want handcium", run, servers)
		}
	}
}

// A config that already holds the new name is left alone, byte for byte.
func TestRegisterLeavesAnExistingHandciumEntryAlone(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".claude.json")
	initial := `{"theme":"dark","mcpServers":{"handcium":{"type":"stdio",` +
		`"command":"/already/here","args":["serve"]}}}`
	writeFile(t, p, initial)

	if rc := Write(cfg, []string{"claude"}, false, false); rc != 0 {
		t.Fatalf("rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	if after := mustRead(t, p); after != initial {
		t.Fatalf("the file must be untouched:\nbefore %s\nafter  %s", initial, after)
	}
	if backups, _ := filepath.Glob(p + ".bak-dia-*"); len(backups) != 0 {
		t.Fatalf("nothing was written, so there is no backup: %v", backups)
	}
}

// The name = "dia" list form (vibe's config) is adopted the same way.
func TestRegisterAdoptsALegacyDiaNameInTOMLArray(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".vibe", "config.toml")
	writeFile(t, p, "theme = \"dark\"\n\n[[mcp_servers]]\nname = \"dia\"\n"+
		"command = \"/old/py\"\nargs = [\"/old/mcp_server.py\"]\n")

	if rc := Write(cfg, []string{"vibe"}, false, true); rc != 0 {
		t.Fatalf("rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	if err := Validate("toml-array", mustRead(t, p)); err != nil {
		t.Fatalf("output must still parse: %v", err)
	}
	doc, err := parseTOML(mustRead(t, p))
	if err != nil {
		t.Fatal(err)
	}
	servers, ok := doc["mcp_servers"].([]any)
	if !ok || len(servers) != 1 {
		t.Fatalf("want exactly one mcp_servers element, got %#v", doc["mcp_servers"])
	}
	element, ok := servers[0].(map[string]any)
	if !ok || element["name"] != "handcium" {
		t.Fatalf("element = %#v, want name = handcium", servers[0])
	}
	if element["command"] != "/old/py" {
		t.Fatalf("renamed in place keeps the element's own values, got %#v", element)
	}
}

// The [mcp_servers.dia] map form (codex's config) is adopted too.
func TestRegisterAdoptsALegacyDiaTableInTOML(t *testing.T) {
	cfg, _, home := testConfig(t)
	p := filepath.Join(home, ".codex", "config.toml")
	writeFile(t, p, "theme = \"dark\"\n\n[mcp_servers.dia]\ncommand = \"/old/py\"\n"+
		"args = [\"/old/mcp_server.py\"]\n")

	if rc := Write(cfg, []string{"codex"}, false, false); rc != 0 {
		t.Fatalf("rc=%d out=%s", rc, cfg.Out.(*bytes.Buffer).String())
	}
	doc, err := parseTOML(mustRead(t, p))
	if err != nil {
		t.Fatal(err)
	}
	servers, ok := doc["mcp_servers"].(map[string]any)
	if !ok || len(servers) != 1 {
		t.Fatalf("want exactly one mcp_servers table, got %#v", doc["mcp_servers"])
	}
	entry, ok := servers["handcium"].(map[string]any)
	if !ok {
		t.Fatalf("the table is renamed, not left beside a new one: %#v", servers)
	}
	if entry["command"] != "/old/py" {
		t.Fatalf("renamed in place keeps the table's own values, got %#v", entry)
	}
}

// The documented rule holds: a nested or commented "dia" is not the root entry.
func TestNestedOrCommentedDiaIsNotTheRootEntry(t *testing.T) {
	if _, _, ok := RootKeySpan(`{"mcpServers":{"dia":{"command":"/x/py"}}}`, "dia"); ok {
		t.Error("a nested dia is not the root entry")
	}
	if _, _, ok := RootKeySpan(`{"dia":{"command":"/x/py"}}`, "dia"); !ok {
		t.Error("a real root dia must be found")
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "opencode.jsonc")
	writeFile(t, p, "{\n  // \"dia\": {\"command\": \"/x/py\"}, // the old shape\n  \"theme\": \"dark\"\n}\n")
	if Already(p, []string{"mcp", "servers"}) {
		t.Error("a commented dia is not an entry the harness reads")
	}
	if Already(p, nil) {
		t.Error("a commented dia is not an entry at any depth")
	}
}

func TestReleaseBundleIsAnInstallRoot(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "bundle")
	writeFile(t, filepath.Join(bundle, "extension", "manifest.json"), `{"name":"Handcium"}`)
	nested := filepath.Join(bundle, "bin")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := walkUpHandciumRoot(nested); !ok || got != bundle {
		t.Fatalf("bundle root = %q, %v; want %q", got, ok, bundle)
	}
	other := filepath.Join(t.TempDir(), "other")
	writeFile(t, filepath.Join(other, "extension", "manifest.json"), `{"name":"Something else"}`)
	if _, ok := walkUpHandciumRoot(other); ok {
		t.Fatal("another extension's folder treated as Handcium")
	}
}

// realTempDir is t.TempDir without links or short names. macOS and Windows hand
// out a second name for the same folder, and the code under test returns the real one.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
