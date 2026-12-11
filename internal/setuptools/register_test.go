package setuptools

import (
	"bytes"
	"encoding/json"
	"errors"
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
	obj, err := parseJSONAny(stripLineBlock(out))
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
		t.Fatalf("Claude Code reads mcpServers.dia, got %s", afterText)
	}
	dia, ok := servers["dia"].(map[string]any)
	if !ok || dia["command"] != cfg.Binary {
		t.Fatalf("dia entry = %v", servers["dia"])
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
	gotdia, _ := servers["dia"].(map[string]any)
	if gotdia["command"] != want["command"] || gotdia["type"] != "stdio" {
		t.Fatalf("dia = %v, want %v", gotdia, want)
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
		exeRepo := t.TempDir()
		writeFile(t, filepath.Join(exeRepo, "go.mod"), "module github.com/jayptl-me/handcium\n")
		exePath := filepath.Join(exeRepo, "bin", "handcium")
		writeFile(t, exePath, "#!/bin/sh\n")

		cwdRepo := t.TempDir()
		writeFile(t, filepath.Join(cwdRepo, "go.mod"), "module github.com/jayptl-me/handcium\n")

		withExecAndCwd(t, exePath, cwdRepo)
		if got := findRepoRoot(); got != exeRepo {
			t.Fatalf("findRepoRoot() = %q, want exe repo %q", got, exeRepo)
		}
	})

	t.Run("untrusted go repo in cwd is ignored", func(t *testing.T) {
		exeDir := t.TempDir()
		exePath := filepath.Join(exeDir, "handcium")
		writeFile(t, exePath, "#!/bin/sh\n")

		untrusted := t.TempDir()
		writeFile(t, filepath.Join(untrusted, "go.mod"), "module example.com/untrusted\n")

		withExecAndCwd(t, exePath, untrusted)
		if got := findRepoRoot(); got == untrusted {
			t.Fatalf("findRepoRoot() accepted untrusted Go repo %q", untrusted)
		} else if got != exeDir {
			t.Fatalf("findRepoRoot() = %q, want exe dir fallback %q", got, exeDir)
		}
	})

	t.Run("falls back to verified cwd checkout during go run", func(t *testing.T) {
		goRunDir := t.TempDir()
		exePath := filepath.Join(goRunDir, "handcium")
		writeFile(t, exePath, "#!/bin/sh\n")

		checkout := t.TempDir()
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
		checkout := t.TempDir()
		writeFile(t, filepath.Join(checkout, "go.mod"), "module github.com/jayptl-me/handcium\n")
		realExe := filepath.Join(checkout, "handcium")
		writeFile(t, realExe, "#!/bin/sh\n")

		linkDir := t.TempDir()
		linkExe := filepath.Join(linkDir, "handcium")
		if err := os.Symlink(realExe, linkExe); err != nil {
			t.Fatal(err)
		}

		untrusted := t.TempDir()
		writeFile(t, filepath.Join(untrusted, "go.mod"), "module example.com/other\n")

		withExecAndCwd(t, linkExe, untrusted)
		if got := findRepoRoot(); got != checkout {
			t.Fatalf("findRepoRoot() = %q, want symlink target checkout %q", got, checkout)
		}
	})
}

func TestPickBinaryAndVerifyRequireHandciumModule(t *testing.T) {
	realExeDir := t.TempDir()
	realExe := filepath.Join(realExeDir, "handcium")
	writeFile(t, realExe, "#!/bin/sh\n")

	untrusted := t.TempDir()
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

	legacyOnly := t.TempDir()
	writeFile(t, filepath.Join(legacyOnly, "mcp_server.py"), "# legacy\n")
	if probs := Verify(Config{Root: legacyOnly, Binary: realExe}); len(probs) == 0 {
		t.Fatalf("Verify(legacyOnly without verified go.mod) passed, want failure")
	}

	verified := t.TempDir()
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
