package setuptools

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const setupTestToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // 48 hex

var antigravityRel = filepath.Join(".gemini", "config", "mcp_config.json")
var cursorRel = filepath.Join(".cursor", "mcp.json")

// setupCfg is a throwaway checkout: real binary file, valid token pair, and
// a Health stub so bridgeState never touches the network.
func setupCfg(t *testing.T) (Config, string, string) {
	t.Helper()
	cfg, root, home := testConfig(t)
	writeFile(t, filepath.Join(root, ".bridge-token"), setupTestToken+"\n")
	writeFile(t, filepath.Join(root, "extension", "bridge-token.txt"), setupTestToken+"\n")
	cfg.Health = func() (map[string]any, error) { return nil, errors.New("down") }
	return cfg, root, home
}

func outText(cfg Config) string { return cfg.Out.(*bytes.Buffer).String() }

func resetOut(cfg Config) Config {
	cfg.Out = &bytes.Buffer{}
	cfg.Err = &bytes.Buffer{}
	return cfg
}

func backupsOf(configPath string) []string {
	matches, _ := filepath.Glob(configPath + ".bak-dia-*")
	return matches
}

func antigravityEntry(t *testing.T, home string) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(home, antigravityRel))), &data); err != nil {
		t.Fatal(err)
	}
	servers, _ := data["mcpServers"].(map[string]any)
	dia, _ := servers["dia"].(map[string]any)
	return dia
}

func pointsHereDot(cfg Config, entry map[string]any) bool { return pointsHere(cfg, entry) }

func TestSetupEmptyObjectWritten(t *testing.T) {
	cfg, _, home := setupCfg(t)
	configPath := filepath.Join(home, antigravityRel)
	writeFile(t, configPath, "{}")
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("empty {}: exit %d\n%s", rc, outText(cfg))
	}
	if entry := antigravityEntry(t, home); !pointsHereDot(cfg, entry) {
		t.Fatalf("empty {}: entry must name this checkout: %v", entry)
	}
	found := false
	for _, b := range backupsOf(configPath) {
		if mustRead(t, b) == "{}" {
			found = true
		}
	}
	if !found {
		t.Fatalf("empty {}: a backup must hold the original, got %v", backupsOf(configPath))
	}
	out := outText(cfg)
	if !strings.Contains(out, "ok, 1 harness entry(ies) written") || !strings.Contains(out, "Done.") {
		t.Fatalf("empty {}: must end in success and say Done:\n%s", out)
	}
	if strings.Contains(out, "refused") {
		t.Fatalf("empty {}: must not say refused:\n%s", out)
	}
}

func TestSetupKeepsExistingKeys(t *testing.T) {
	cfg, _, home := setupCfg(t)
	writeFile(t, filepath.Join(home, antigravityRel), `{"theme": "dark", "other": {"keep": 1}}`)
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("exit %d\n%s", rc, outText(cfg))
	}
	var kept map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(home, antigravityRel))), &kept); err != nil {
		t.Fatal(err)
	}
	if kept["theme"] != "dark" {
		t.Fatalf("theme lost: %v", kept)
	}
	other, _ := kept["other"].(map[string]any)
	if other["keep"] != float64(1) {
		t.Fatalf("other lost: %v", kept)
	}
}

func TestSetupRefusesNonJSONByteIdentical(t *testing.T) {
	cfg, _, home := setupCfg(t)
	configPath := filepath.Join(home, antigravityRel)
	raw := []byte("# my notes\nmcpServers = nothing here\n")
	writeFile(t, configPath, string(raw))
	if rc := SetupMain(nil, cfg); rc != 1 {
		t.Fatalf("not JSON: exit %d, want 1", rc)
	}
	if got := mustRead(t, configPath); got != string(raw) {
		t.Fatalf("not JSON: file changed:\n%q", got)
	}
	if b := backupsOf(configPath); len(b) != 0 {
		t.Fatalf("not JSON: no backup may be written, got %v", b)
	}
	out := outText(cfg)
	if !strings.Contains(out, "refusing:") || !strings.Contains(out, "nothing was written") {
		t.Fatalf("not JSON: must say refusing and nothing written:\n%s", out)
	}
	if strings.Contains(out, "Done.") {
		t.Fatal("not JSON: must not say Done")
	}
}

func TestSetupRefusesNonObjectServersByteIdentical(t *testing.T) {
	cfg, _, home := setupCfg(t)
	configPath := filepath.Join(home, antigravityRel)
	raw := `{"mcpServers": "nope", "theme": "dark"}`
	writeFile(t, configPath, raw)
	if rc := SetupMain(nil, cfg); rc != 1 {
		t.Fatalf("mcpServers string: exit %d, want 1", rc)
	}
	if got := mustRead(t, configPath); got != raw {
		t.Fatalf("file changed:\n%q", got)
	}
	if b := backupsOf(configPath); len(b) != 0 {
		t.Fatalf("no backup may be written, got %v", b)
	}
	if !regexp.MustCompile(`RESULT: 0 written, 1 refused and left untouched`).MatchString(outText(cfg)) {
		t.Fatalf("RESULT wording:\n%s", outText(cfg))
	}
}

func TestSetupMovedEntryAndReplace(t *testing.T) {
	cfg, _, home := setupCfg(t)
	configPath := filepath.Join(home, antigravityRel)
	oldPy, oldServer := "/old/clone/.venv/bin/python", "/old/clone/mcp_server.py"
	initial := `{"mcpServers": {"dia": {"type": "stdio", "command": "` + oldPy +
		`", "args": ["` + oldServer + `"], "env": {"KEEP": "me"}}}}`
	writeFile(t, configPath, initial)
	if rc := SetupMain(nil, cfg); rc != 1 {
		t.Fatalf("moved folder: exit %d, want 1\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	if !strings.Contains(out, "already, but it points at "+oldServer) {
		t.Fatalf("must say where it points:\n%s", out)
	}
	if !strings.Contains(out, "setup --replace") {
		t.Fatalf("must name the one command that repoints it:\n%s", out)
	}
	if got := mustRead(t, configPath); got != initial {
		t.Fatal("moved folder: file must be byte-identical")
	}
	if b := backupsOf(configPath); len(b) != 0 {
		t.Fatalf("moved folder: no backup, got %v", b)
	}
	if strings.Contains(out, "Done.") {
		t.Fatal("moved folder: must not say Done")
	}

	cfg = resetOut(cfg)
	if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
		t.Fatalf("--replace: exit %d\n%s", rc, outText(cfg))
	}
	entry := antigravityEntry(t, home)
	if !pointsHereDot(cfg, entry) {
		t.Fatalf("--replace: entry must name this checkout: %v", entry)
	}
	env, _ := entry["env"].(map[string]any)
	if env["KEEP"] != "me" {
		t.Fatalf("--replace: the rest of the entry survives: %v", entry)
	}
	baks := backupsOf(configPath)
	if len(baks) != 1 || !strings.Contains(mustRead(t, baks[0]), oldServer) {
		t.Fatalf("--replace: one backup holding the old entry, got %v", baks)
	}
	replaced := mustRead(t, configPath)

	cfg = resetOut(cfg)
	if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
		t.Fatalf("--replace twice: exit %d", rc)
	}
	if got := mustRead(t, configPath); got != replaced {
		t.Fatal("--replace twice: file must be unchanged")
	}
	if b := backupsOf(configPath); len(b) != 1 {
		t.Fatalf("--replace twice: no second backup, got %v", b)
	}
	if !strings.Contains(outText(cfg), "already") {
		t.Fatalf("--replace twice: must say already right:\n%s", outText(cfg))
	}
}

func TestSetupNoHarnessNothingWired(t *testing.T) {
	cfg, _, home := setupCfg(t) // HOME has no harness config at all
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("no harness: exit %d\n%s", rc, outText(cfg))
	}
	lines := strings.Split(strings.TrimSpace(outText(cfg)), "\n")
	final := lines[len(lines)-1]
	if strings.Contains(final, "RESULT: ok") || !strings.Contains(final, "nothing wired") {
		t.Fatalf("last line must not read as success: %s", final)
	}
	if !strings.Contains(final, "register --list") {
		t.Fatalf("last line keeps the register --list pointer: %s", final)
	}
	if strings.Contains(outText(cfg), "Done.") {
		t.Fatal("no harness: must not say Done")
	}
	var left []string
	_ = filepath.Walk(home, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			left = append(left, p)
		}
		return nil
	})
	if len(left) != 0 {
		t.Fatalf("no harness: wrote into HOME: %v", left)
	}
}

func TestSetupSecondRunAlreadyCorrect(t *testing.T) {
	cfg, _, home := setupCfg(t)
	writeFile(t, filepath.Join(home, antigravityRel), "{}")
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("first run exit %d", rc)
	}
	cfg = resetOut(cfg)
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("second run exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	if !strings.Contains(out, "RESULT: ok") || !strings.Contains(out, "Done.") || !strings.Contains(out, "already") {
		t.Fatalf("second run must still read as done:\n%s", out)
	}
}

func TestSetupUnprovedOnly(t *testing.T) {
	cfg, _, home := setupCfg(t)
	cursorPath := filepath.Join(home, cursorRel)
	writeFile(t, cursorPath, "{}")
	before := mustRead(t, cursorPath)
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("unproved only: exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	final := lines[len(lines)-1]
	if strings.Contains(final, "RESULT: ok") {
		t.Fatalf("last line must not read as success: %s", final)
	}
	if !strings.Contains(out, "cursor") || !strings.Contains(final, "unproved") ||
		!strings.Contains(out, "--force-unproved") {
		t.Fatalf("must name cursor, unproved shape and the write command:\n%s", out)
	}
	if got := mustRead(t, cursorPath); got != before {
		t.Fatal("unproved only: config must be byte-identical")
	}
	if strings.Contains(out, "Done.") {
		t.Fatal("unproved only: must not say Done")
	}
}

func TestSetupProvedBesideUnproved(t *testing.T) {
	cfg, _, home := setupCfg(t)
	writeFile(t, filepath.Join(home, cursorRel), "{}")
	writeFile(t, filepath.Join(home, antigravityRel), "{}")
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	if entry := antigravityEntry(t, home); !pointsHereDot(cfg, entry) {
		t.Fatalf("the proved one is written: %v", entry)
	}
	if !strings.Contains(out, "RESULT: ok") {
		t.Fatalf("last line still reads as success:\n%s", out)
	}
	if !strings.Contains(out, "cursor") || !strings.Contains(out, "unproved") {
		t.Fatalf("unproved one still named as skipped:\n%s", out)
	}
}

func TestSetupDryMixedMachine(t *testing.T) {
	cfg, _, home := setupCfg(t)
	antiPath := filepath.Join(home, antigravityRel)
	cursorPath := filepath.Join(home, cursorRel)
	writeFile(t, antiPath, "{}")
	writeFile(t, cursorPath, "{}")
	antiBefore, cursorBefore := mustRead(t, antiPath), mustRead(t, cursorPath)
	if rc := SetupMain([]string{"--check"}, cfg); rc != 0 {
		t.Fatalf("dry mixed: exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	final := lines[len(lines)-1]
	if !strings.Contains(out, "antigravity (would write)") {
		t.Fatalf("names the proved one as would-write:\n%s", out)
	}
	if strings.Contains(out, "nothing was wired") {
		t.Fatalf("must not claim nothing was wired:\n%s", out)
	}
	if !strings.Contains(final, "checked only") {
		t.Fatalf("last line says checked only: %s", final)
	}
	if mustRead(t, antiPath) != antiBefore || mustRead(t, cursorPath) != cursorBefore {
		t.Fatal("dry run wrote something")
	}
}

func TestSetupStrayRootDiaMigrated(t *testing.T) {
	cfg, root, home := setupCfg(t)
	here := map[string]any{"type": "stdio", "command": cfg.Binary, "args": []any{"serve"}}
	writeFile(t, filepath.Join(home, antigravityRel),
		marshalNoEscape(map[string]any{"dia": here}))
	_ = root
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("stray root dia: exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	if entry := antigravityEntry(t, home); !pointsHereDot(cfg, entry) {
		t.Fatalf("the entry the harness reads is written: %v", entry)
	}
	if !strings.Contains(out, "does not read it") {
		t.Fatalf("says the stray one was found where it is not read:\n%s", out)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(home, antigravityRel))), &data); err != nil {
		t.Fatal(err)
	}
	if _, root := data["dia"]; root {
		t.Fatal("the entry is MIGRATED, not duplicated")
	}
	if strings.Contains(out, "antigravity (already") {
		t.Fatalf("must not report already:\n%s", out)
	}
}

func TestSetupUnprovedAlreadyWired(t *testing.T) {
	cfg, _, home := setupCfg(t)
	cursorPath := filepath.Join(home, cursorRel)
	writeFile(t, cursorPath, marshalNoEscape(map[string]any{
		"mcpServers": map[string]any{"dia": map[string]any{
			"command": cfg.Binary, "args": []any{"serve"}}}}))
	before := mustRead(t, cursorPath)
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	final := lines[len(lines)-1]
	if !strings.Contains(final, "RESULT: ok") {
		t.Fatalf("last line reads as success: %s", final)
	}
	if !strings.Contains(out, "already, unproved shape") || strings.Contains(out, "nothing was wired") {
		t.Fatalf("names it as already right, unproved shape:\n%s", out)
	}
	if got := mustRead(t, cursorPath); got != before {
		t.Fatal("config must be byte-identical")
	}
}

var hex48TestRe = regexp.MustCompile(`^[0-9a-f]{48}$`)

func readTokenFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func assertTokenPair(t *testing.T, root, label string) {
	t.Helper()
	repo := readTokenFile(filepath.Join(root, ".bridge-token"))
	ext := readTokenFile(filepath.Join(root, "extension", "bridge-token.txt"))
	if !hex48TestRe.MatchString(repo) || !hex48TestRe.MatchString(ext) {
		t.Fatalf("%s: both copies must be 48-hex: %q %q", label, repo, ext)
	}
	if repo != ext || repo == "" {
		t.Fatalf("%s: the two files must hold the same value", label)
	}
}

func tokenCfg(t *testing.T) (Config, string) {
	t.Helper()
	cfg, root, _ := setupCfg(t)
	// Start from no pair; each case writes what it needs.
	_ = os.Remove(filepath.Join(root, ".bridge-token"))
	_ = os.Remove(filepath.Join(root, "extension", "bridge-token.txt"))
	cfg = resetOut(cfg)
	return cfg, root
}

func TestTokenStepStubReplaced(t *testing.T) {
	cfg, root := tokenCfg(t)
	writeFile(t, filepath.Join(root, ".bridge-token"), "test-token\n")
	if !TokenStep(cfg, false) {
		t.Fatalf("stub: step must report success:\n%s", outText(cfg))
	}
	assertTokenPair(t, root, "stub")
	out := outText(cfg)
	if !strings.Contains(out, "writing both copies") {
		t.Fatalf("stub: run says it replaced something:\n%s", out)
	}
	if strings.Contains(out, readTokenFile(filepath.Join(root, ".bridge-token"))) &&
		readTokenFile(filepath.Join(root, ".bridge-token")) != "" {
		t.Fatal("stub: the run must never print the value")
	}
}

func TestTokenStepDryOnStub(t *testing.T) {
	cfg, root := tokenCfg(t)
	writeFile(t, filepath.Join(root, ".bridge-token"), "test-token\n")
	if !TokenStep(cfg, true) {
		t.Fatal("dry on a stub: must report success")
	}
	if got := readTokenFile(filepath.Join(root, ".bridge-token")); got != "test-token" {
		t.Fatalf("dry on a stub: changed %q", got)
	}
	if !strings.Contains(outText(cfg), "would create both copies") {
		t.Fatalf("dry on a stub: says it would write both:\n%s", outText(cfg))
	}
}

func TestTokenStepCleanAndGoodPairAndDrifted(t *testing.T) {
	cfg, root := tokenCfg(t)
	if !TokenStep(cfg, false) {
		t.Fatal("clean: step must report success")
	}
	assertTokenPair(t, root, "clean")

	good := strings.Repeat("b", 48)
	writeFile(t, filepath.Join(root, ".bridge-token"), good+"\n")
	writeFile(t, filepath.Join(root, "extension", "bridge-token.txt"), good+"\n")
	path := filepath.Join(root, ".bridge-token")
	info1, _ := os.Stat(path)
	cfg = resetOut(cfg)
	if !TokenStep(cfg, false) {
		t.Fatal("good pair: step must report success")
	}
	info2, _ := os.Stat(path)
	if got := readTokenFile(path); got != good {
		t.Fatalf("good pair: value touched: %q", got)
	}
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatal("good pair: file must not be rewritten")
	}
	if !strings.Contains(outText(cfg), "already there") {
		t.Fatalf("good pair: run says already there:\n%s", outText(cfg))
	}

	writeFile(t, filepath.Join(root, ".bridge-token"), strings.Repeat("c", 48)+"\n")
	writeFile(t, filepath.Join(root, "extension", "bridge-token.txt"), strings.Repeat("d", 48)+"\n")
	cfg = resetOut(cfg)
	if !TokenStep(cfg, false) {
		t.Fatal("drifted pair: step must report success")
	}
	assertTokenPair(t, root, "drifted")
}

func TestTomlSpanEdgeCases(t *testing.T) {
	t.Run("trailing comment on header", func(t *testing.T) {
		text := "[mcp_servers.dia] # added by hand\ncommand = \"/old/python\"\n[other]\nx = 1\n"
		start, end, ok := tomlSpan(text)
		if !ok {
			t.Fatal("tomlSpan must match header with trailing # comment")
		}
		got := text[start:end]
		if !strings.Contains(got, `command = "/old/python"`) || strings.Contains(got, "[other]") {
			t.Fatalf("unexpected span:\n%q", got)
		}
	})

	t.Run("table array entry for dia", func(t *testing.T) {
		text := "[[mcp_servers]]\nname = \"other\"\ncommand = \"/bin/other\"\n\n" +
			"[[mcp_servers]] # dia entry\nname = \"dia\"\ncommand = \"/old/python\"\nargs = [\"/old/mcp_server.py\"]\n\n" +
			"[[mcp_servers]]\nname = \"third\"\ncommand = \"/bin/third\"\n"
		start, end, ok := tomlSpan(text)
		if !ok {
			t.Fatal("tomlSpan must match [[mcp_servers]] entry with name = \"dia\"")
		}
		got := text[start:end]
		if !strings.Contains(got, `name = "dia"`) || strings.Contains(got, `name = "other"`) || strings.Contains(got, `name = "third"`) {
			t.Fatalf("unexpected span:\n%q", got)
		}
	})

	t.Run("ignores bracket inside multiline array value", func(t *testing.T) {
		text := "[mcp_servers.dia]\nargs = [\n  \"serve\",\n  [\"nested\"]\n]\ncommand = \"/old/python\"\n[next]\na = 1\n"
		start, end, ok := tomlSpan(text)
		if !ok {
			t.Fatal("tomlSpan failed")
		}
		got := text[start:end]
		if !strings.Contains(got, `command = "/old/python"`) || strings.Contains(got, "[next]") {
			t.Fatalf("span stopped early or overran:\n%q", got)
		}
	})

	t.Run("ignores bracket inside multiline string literal", func(t *testing.T) {
		text := "[mcp_servers.dia]\nnote = \"\"\"\n[not_a_table]\n\"\"\"\nlit = '''\n[also_not_a_table]\n'''\ncommand = \"/old/python\"\n[real_next]\na = 1\n"
		start, end, ok := tomlSpan(text)
		if !ok {
			t.Fatal("tomlSpan failed")
		}
		got := text[start:end]
		if !strings.Contains(got, `command = "/old/python"`) || strings.Contains(got, "[real_next]") {
			t.Fatalf("span stopped inside multiline string:\n%q", got)
		}
	})

	t.Run("setupReplace updates codex TOML with trailing comment", func(t *testing.T) {
		cfg, _, home := setupCfg(t)
		codexPath := filepath.Join(home, ".codex", "config.toml")
		initial := "[mcp_servers.dia] # managed\ncommand = \"/old/python\"\nargs = [\"/old/mcp_server.py\"]\n[other]\nkey = \"keep\"\n"
		writeFile(t, codexPath, initial)
		h, _ := harnessByKey(cfg, "codex")
		_, _, newText, err := setupReplace(cfg, h)
		if err != nil {
			t.Fatalf("setupReplace failed: %v", err)
		}
		if !strings.Contains(newText, strconv.Quote(cfg.Binary)) || !strings.Contains(newText, `"serve"`) || !strings.Contains(newText, `[other]`) {
			t.Fatalf("unexpected replaced TOML:\n%s", newText)
		}
	})

	t.Run("setupReplace updates vibe [[mcp_servers]] table array", func(t *testing.T) {
		cfg, _, home := setupCfg(t)
		vibePath := filepath.Join(home, ".vibe", "config.toml")
		initial := "[[mcp_servers]]\nname = \"other\"\ncommand = \"/old/python\"\n\n[[mcp_servers]]\nname = \"dia\"\ncommand = \"/old/python\"\nargs = [\"/old/mcp_server.py\"]\n"
		writeFile(t, vibePath, initial)
		h, _ := harnessByKey(cfg, "vibe")
		_, _, newText, err := setupReplace(cfg, h)
		if err != nil {
			t.Fatalf("setupReplace failed: %v", err)
		}
		if !strings.Contains(newText, "name = \"other\"\ncommand = \"/old/python\"") {
			t.Fatalf("other entry must remain untouched:\n%s", newText)
		}
		if !strings.Contains(newText, "name = \"dia\"\ncommand = "+marshalNoEscape(cfg.Binary)) {
			t.Fatalf("dia entry was not repointed:\n%s", newText)
		}
	})
}

func TestBinaryStepRejectsDirectory(t *testing.T) {
	cfg, root, _ := setupCfg(t)
	dirBin := filepath.Join(root, "handcium-dir")
	if err := os.MkdirAll(dirBin, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Binary = dirBin
	if binaryStep(cfg, false) {
		t.Fatalf("binaryStep accepted directory %s as a binary:\n%s", dirBin, outText(cfg))
	}
}

func TestRepointInSpanHandciumAndSingleQuotedLiterals(t *testing.T) {
	t.Run("repoints moved handcium binary in JSON", func(t *testing.T) {
		cfg, _, _ := setupCfg(t)
		span := `{"type":"stdio","command":"/old/clone/handcium","args":["serve"]}`
		entry := map[string]any{"type": "stdio", "command": "/old/clone/handcium", "args": []any{"serve"}}
		got, changed := repointInSpan(cfg, span, entry)
		if !changed {
			t.Fatalf("repointInSpan did not repoint moved handcium binary: %s", got)
		}
		if !strings.Contains(got, marshalNoEscape(cfg.Binary)) || strings.Contains(got, "/old/clone/handcium") {
			t.Fatalf("unexpected repointed span: %s", got)
		}
	})

	t.Run("repoints moved handcium.exe in single-quoted TOML literal", func(t *testing.T) {
		cfg, _, _ := setupCfg(t)
		cfg.Binary = `C:\new\clone\handcium.exe`
		span := "[mcp_servers.dia]\ncommand = 'C:\\old\\clone\\handcium.exe'\nargs = ['serve']\n"
		entry := map[string]any{"command": `C:\old\clone\handcium.exe`, "args": []any{"serve"}}
		got, changed := repointInSpan(cfg, span, entry)
		if !changed {
			t.Fatalf("repointInSpan did not repoint single-quoted handcium.exe: %s", got)
		}
		doc, err := parseTOML(got)
		if err != nil {
			t.Fatalf("repointed TOML failed to parse: %v\n%s", err, got)
		}
		dia := doc["mcp_servers"].(map[string]any)["dia"].(map[string]any)
		if dia["command"] != cfg.Binary {
			t.Fatalf("command = %q, want %q\n%s", dia["command"], cfg.Binary, got)
		}
	})

	t.Run("repoints single-quoted literal when replacement contains single quote", func(t *testing.T) {
		cfg, _, _ := setupCfg(t)
		cfg.Binary = `/Users/o'reilly/handcium`
		span := "[mcp_servers.dia]\ncommand = '/old/clone/handcium'\nargs = ['serve']\n"
		entry := map[string]any{"command": "/old/clone/handcium", "args": []any{"serve"}}
		got, changed := repointInSpan(cfg, span, entry)
		if !changed {
			t.Fatalf("repointInSpan did not repoint single-quoted handcium: %s", got)
		}
		doc, err := parseTOML(got)
		if err != nil {
			t.Fatalf("repointed TOML with single quote in replacement failed to parse: %v\n%s", err, got)
		}
		dia := doc["mcp_servers"].(map[string]any)["dia"].(map[string]any)
		if dia["command"] != cfg.Binary {
			t.Fatalf("command = %q, want %q\n%s", dia["command"], cfg.Binary, got)
		}
	})
}

func TestJSONSpanNestedArraysAndMalformed(t *testing.T) {
	t.Run("valid object with nested arrays and escaped braces", func(t *testing.T) {
		text := `{"mcpServers":{"dia":{"command":"/old/py","args":["serve",["nested","}]"]],"env":{"NOTE":"a}b"}},"other":{"x":1}}}`
		start, end, ok := jsonSpan(text)
		if !ok {
			t.Fatal("jsonSpan must locate dia object with nested arrays")
		}
		got := text[start:end]
		want := `{"command":"/old/py","args":["serve",["nested","}]"]],"env":{"NOTE":"a}b"}}`
		if got != want {
			t.Fatalf("jsonSpan = %q, want %q", got, want)
		}
	})

	t.Run("malformed unbalanced array returns false", func(t *testing.T) {
		text := `{"dia":{"command":"/old/py","args":["serve","unclosed"}`
		if start, end, ok := jsonSpan(text); ok {
			t.Fatalf("expected unbalanced array to fail, got (%d, %d, %q)", start, end, text[start:end])
		}
	})
}

func TestVibeTomlArrayEntryAtAndUnmergeableWhy(t *testing.T) {
	dir := t.TempDir()
	vibePath := filepath.Join(dir, "config.toml")

	// Valid [[mcp_servers]] without dia must be mergeable and entryAt must be nil.
	writeFile(t, vibePath, "[[mcp_servers]]\nname = \"other\"\ncommand = \"/bin/other\"\nargs = [\"serve\"]\n")
	if why := unmergeableWhy(vibePath, "toml-array", []string{"mcp_servers"}); why != "" {
		t.Fatalf("unmergeableWhy rejected valid [[mcp_servers]] array: %s", why)
	}
	if entry := entryAt(vibePath, "toml-array", []string{"mcp_servers"}); entry != nil {
		t.Fatalf("entryAt found unexpected dia entry: %#v", entry)
	}

	// Valid [[mcp_servers]] with dia must be mergeable and entryAt must return the dia map.
	writeFile(t, vibePath, "[[mcp_servers]]\nname = \"other\"\ncommand = \"/bin/other\"\n\n[[mcp_servers]]\nname = \"dia\"\ncommand = \"/bin/handcium\"\nargs = [\"serve\"]\n")
	if why := unmergeableWhy(vibePath, "toml-array", []string{"mcp_servers"}); why != "" {
		t.Fatalf("unmergeableWhy rejected valid [[mcp_servers]] with dia: %s", why)
	}
	entry := entryAt(vibePath, "toml-array", []string{"mcp_servers"})
	if entry == nil || entry["command"] != "/bin/handcium" {
		t.Fatalf("entryAt = %#v, want dia entry with /bin/handcium", entry)
	}

	// Non-array or non-table elements must be rejected by unmergeableWhy.
	writeFile(t, vibePath, "mcp_servers = \"nope\"\n")
	if why := unmergeableWhy(vibePath, "toml-array", []string{"mcp_servers"}); why == "" {
		t.Fatal("unmergeableWhy must reject string mcp_servers for toml-array")
	}
	writeFile(t, vibePath, "mcp_servers = [1, 2]\n")
	if why := unmergeableWhy(vibePath, "toml-array", []string{"mcp_servers"}); why == "" {
		t.Fatal("unmergeableWhy must reject scalar array mcp_servers for toml-array")
	}
	writeFile(t, vibePath, "mcp_servers = []\n")
	if why := unmergeableWhy(vibePath, "toml-array", []string{"mcp_servers"}); why == "" {
		t.Fatal("unmergeableWhy must reject empty inline array mcp_servers for toml-array")
	}
}

func TestFindDiaAndEntryAtAcceptTypeAndSlices(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	writeFile(t, p, `{"mcpServers":{"dia":{"type":"stdio"}}}`)

	got := entryAt(p, "json", []string{"mcpServers"})
	if got == nil || got["type"] != "stdio" {
		t.Fatalf("entryAt must accept type-only dia entry, got %#v", got)
	}
	if got := diaEntryAnywhere(p, "json"); got == nil || got["type"] != "stdio" {
		t.Fatalf("diaEntryAnywhere must accept type-only dia entry, got %#v", got)
	}

	sliceDoc := map[string]any{
		"servers": []any{
			map[string]any{"name": "other", "command": "/bin/other"},
			map[string]any{"name": "dia", "command": "/bin/dia"},
		},
	}
	if found := findDia(sliceDoc); found == nil || found["command"] != "/bin/dia" {
		t.Fatalf("findDia must recurse into slices for name=dia, got %#v", found)
	}
}

func TestSetupPlanVsPlanRegisterBehavior(t *testing.T) {
	cfg, _, home := setupCfg(t)
	h, _ := harnessByKey(cfg, "opencode")

	// Missing-file wording differs: setupPlan uses "for <key>", planRegister includes abs path.
	if _, _, _, err := setupPlan(cfg, h); err == nil || !strings.Contains(err.Error(), "no config file for opencode.") {
		t.Fatalf("setupPlan missing err = %v", err)
	}
	wantPath := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	if _, _, _, err := planRegister(cfg, h); err == nil || !strings.Contains(err.Error(), "no config file at "+wantPath) {
		t.Fatalf("planRegister missing err = %v", err)
	}

	// Partial parent chain: setupPlan splices inner chain, planRegister refuses strictly.
	writeFile(t, wantPath, `{ "mcp": { } }`)
	if _, _, newText, err := setupPlan(cfg, h); err != nil || !strings.Contains(newText, `"servers"`) {
		t.Fatalf("setupPlan partial parent: err=%v out=%s", err, newText)
	}
	if _, _, _, err := planRegister(cfg, h); err == nil || !strings.Contains(err.Error(), "servers") {
		t.Fatalf("planRegister must refuse partial parent, got err=%v", err)
	}

	// Unmergeable parent: setupPlan reports unmergeableWhy error.
	writeFile(t, wantPath, `{ "mcp": "not-an-object" }`)
	if _, _, _, err := setupPlan(cfg, h); err == nil || !strings.Contains(err.Error(), `holds a str, not an object`) {
		t.Fatalf("setupPlan unmergeable err = %v", err)
	}
}

// setup writes only the name this version writes, and must read it back as
// readily as the legacy one: a config it just wrote is not a stranger to it.
const handciumArrayToml = "[[mcp_servers]]\nname = \"other\"\ncommand = \"/bin/other\"\n\n" +
	"[[mcp_servers]]\nname = \"handcium\"\ncommand = \"/bin/handcium\"\nargs = [\"serve\"]\n"

func TestEntryAtReadsEitherName(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")

	cases := []struct {
		label, text, wantCmd string
	}{
		{"handcium element", handciumArrayToml, "/bin/handcium"},
		{"legacy dia element", "[[mcp_servers]]\nname = \"dia\"\ncommand = \"/bin/dia\"\n", "/bin/dia"},
		{"handcium wins when both are there",
			"[[mcp_servers]]\nname = \"dia\"\ncommand = \"/bin/dia\"\n\n" +
				"[[mcp_servers]]\nname = \"handcium\"\ncommand = \"/bin/handcium\"\n", "/bin/handcium"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			writeFile(t, p, tc.text)
			entry := entryAt(p, "toml-array", []string{"mcp_servers"})
			if entry == nil || entry["command"] != tc.wantCmd {
				t.Fatalf("entryAt = %#v, want the element with command %q", entry, tc.wantCmd)
			}
		})
	}
}

func TestJSONSpanReadsEitherName(t *testing.T) {
	t.Run("handcium object", func(t *testing.T) {
		text := `{"mcpServers":{"handcium":{"type":"stdio","command":"/old/py","args":["serve"]},"other":{"x":1}}}`
		start, end, ok := jsonSpan(text)
		if !ok {
			t.Fatal("jsonSpan must locate a \"handcium\" object")
		}
		got, want := text[start:end], `{"type":"stdio","command":"/old/py","args":["serve"]}`
		if got != want {
			t.Fatalf("jsonSpan = %q, want %q", got, want)
		}
	})

	t.Run("legacy dia object", func(t *testing.T) {
		text := `{"mcpServers":{"dia":{"command":"/old/py"}}}`
		start, end, ok := jsonSpan(text)
		if !ok {
			t.Fatal("jsonSpan must still locate a \"dia\" object")
		}
		if got, want := text[start:end], `{"command":"/old/py"}`; got != want {
			t.Fatalf("jsonSpan = %q, want %q", got, want)
		}
	})

	t.Run("handcium wins when both are there", func(t *testing.T) {
		text := `{"mcpServers":{"dia":{"command":"/old/dia"},"handcium":{"command":"/old/handcium"}}}`
		start, end, ok := jsonSpan(text)
		if !ok {
			t.Fatal("jsonSpan must locate the handcium object")
		}
		if got, want := text[start:end], `{"command":"/old/handcium"}`; got != want {
			t.Fatalf("jsonSpan = %q, want %q", got, want)
		}
	})

	t.Run("a commented-out or quoted name is not an object key", func(t *testing.T) {
		for _, text := range []string{
			`{"note": "# \"dia\"", "mcpServers": {"other": {"command": "/x"}}}`,
			`{"note": "# \"handcium\"", "mcpServers": {"other": {"command": "/x"}}}`,
			`{"servers": {"other": {"name": "dia", "command": "/x"}}}`,
		} {
			if start, end, ok := jsonSpan(text); ok {
				t.Fatalf("jsonSpan found an entry in %s: %q", text, text[start:end])
			}
		}
	})
}

func TestTOMLSpanReadsEitherName(t *testing.T) {
	t.Run("table named handcium", func(t *testing.T) {
		text := "[mcp_servers.handcium] # added by hand\ncommand = \"/old/python\"\n[other]\nx = 1\n"
		start, end, ok := tomlSpan(text)
		if !ok {
			t.Fatal("tomlSpan must locate [mcp_servers.handcium]")
		}
		got := text[start:end]
		if !strings.Contains(got, `command = "/old/python"`) || strings.Contains(got, "[other]") {
			t.Fatalf("unexpected span:\n%q", got)
		}
	})

	t.Run("array element named handcium", func(t *testing.T) {
		text := handciumArrayToml + "\n[[mcp_servers]]\nname = \"third\"\ncommand = \"/bin/third\"\n"
		start, end, ok := tomlSpan(text)
		if !ok {
			t.Fatal("tomlSpan must match [[mcp_servers]] entry with name = \"handcium\"")
		}
		got := text[start:end]
		if !strings.Contains(got, `name = "handcium"`) || strings.Contains(got, `name = "other"`) ||
			strings.Contains(got, `name = "third"`) {
			t.Fatalf("unexpected span:\n%q", got)
		}
	})

	t.Run("legacy table named dia", func(t *testing.T) {
		text := "[mcp_servers.dia]\ncommand = \"/old/python\"\n[next]\na = 1\n"
		if _, _, ok := tomlSpan(text); !ok {
			t.Fatal("tomlSpan must still locate [mcp_servers.dia]")
		}
	})

	t.Run("commented-out headers are not entries", func(t *testing.T) {
		for _, text := range []string{
			"# [mcp_servers.dia]\n# command = \"/old/python\"\n[mcp_servers.other]\ncommand = \"/bin/other\"\n",
			"# [mcp_servers.handcium]\n# command = \"/old/python\"\n[mcp_servers.other]\ncommand = \"/bin/other\"\n",
		} {
			if start, end, ok := tomlSpan(text); ok {
				t.Fatalf("tomlSpan found an entry in a comment: %q", text[start:end])
			}
		}
	})
}

func TestSetupNewHarnessesMismatchAndReplace(t *testing.T) {
	cases := []struct {
		key     string
		rel     string
		format  string
		initial string
	}{
		{
			key:    "grok",
			rel:    filepath.Join(".grok", "config.toml"),
			format: "toml",
			initial: "[cli]\ntheme = \"dark\"\n\n[mcp_servers.other]\ncommand = \"/bin/other\"\nargs = [\"/x/other\"]\n\n" +
				"[mcp_servers.handcium]\ncommand = \"/old/clone/handcium\"\nargs = [\"serve\"]\nenabled = true\n",
		},
		{
			key:     "gemini-cli",
			rel:     filepath.Join(".gemini", "settings.json"),
			format:  "json",
			initial: `{"theme":"dark","mcpServers":{"other":{"command":"/bin/other","args":["/x/other"]},"handcium":{"command":"/old/clone/handcium","args":["serve"]}}}`,
		},
		{
			key:     "kiro",
			rel:     filepath.Join(".kiro", "settings", "mcp.json"),
			format:  "json",
			initial: `{"theme":"dark","mcpServers":{"other":{"command":"/bin/other","args":["/x/other"],"timeout":1234},"handcium":{"command":"/old/clone/handcium","args":["serve"],"timeout":90000}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			cfg, _, home := setupCfg(t)
			path := filepath.Join(home, tc.rel)
			writeFile(t, path, tc.initial)
			if rc := SetupMain(nil, cfg); rc != 1 {
				t.Fatalf("%s mismatched: exit %d, want 1\n%s", tc.key, rc, outText(cfg))
			}
			out := outText(cfg)
			if !strings.Contains(out, "already, but it points at /old/clone/handcium") {
				t.Fatalf("%s must say where it points:\n%s", tc.key, out)
			}
			if !strings.Contains(out, "setup --replace") {
				t.Fatalf("%s must name the replace command:\n%s", tc.key, out)
			}
			if got := mustRead(t, path); got != tc.initial {
				t.Fatalf("%s must be byte-identical without --replace:\n%s", tc.key, got)
			}
			if b := backupsOf(path); len(b) != 0 {
				t.Fatalf("%s no backup without --replace, got %v", tc.key, b)
			}
			if strings.Contains(out, "RESULT: ok") {
				t.Fatalf("%s must not read as success:\n%s", tc.key, out)
			}

			cfg = resetOut(cfg)
			if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
				t.Fatalf("%s --replace: exit %d\n%s", tc.key, rc, outText(cfg))
			}
			doc, err := parseForFormat(mustRead(t, path), tc.format)
			if err != nil {
				t.Fatalf("%s replaced output does not parse: %v", tc.key, err)
			}
			root, ok := doc.(map[string]any)
			if !ok {
				t.Fatalf("%s root is not an object", tc.key)
			}
			servers, ok := root["mcpServers"].(map[string]any)
			if !ok {
				servers, ok = root["mcp_servers"].(map[string]any)
			}
			if !ok {
				t.Fatalf("%s parent missing after replace: %s", tc.key, mustRead(t, path))
			}
			entry, ok := servers["handcium"].(map[string]any)
			if !ok || !pointsHereDot(cfg, entry) {
				t.Fatalf("%s --replace must repoint the entry: %#v", tc.key, servers["handcium"])
			}
			other, ok := servers["other"].(map[string]any)
			if !ok || other["command"] != "/bin/other" {
				t.Fatalf("%s --replace must keep the other entry: %#v", tc.key, servers["other"])
			}
			if tc.key == "grok" && entry["enabled"] != true {
				t.Fatalf("grok --replace must keep enabled = true: %#v", entry)
			}
			if tc.key == "kiro" && entry["timeout"] != float64(90000) {
				t.Fatalf("kiro --replace must keep timeout 90000: %#v", entry)
			}
			baks := backupsOf(path)
			if len(baks) != 1 || !strings.Contains(mustRead(t, baks[0]), "/old/clone/handcium") {
				t.Fatalf("%s --replace must leave one backup with the old entry, got %v", tc.key, baks)
			}
			replaced := mustRead(t, path)

			cfg = resetOut(cfg)
			if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
				t.Fatalf("%s --replace twice: exit %d\n%s", tc.key, rc, outText(cfg))
			}
			if got := mustRead(t, path); got != replaced {
				t.Fatalf("%s --replace twice must not change the file", tc.key)
			}
			if b := backupsOf(path); len(b) != 1 {
				t.Fatalf("%s --replace twice must not write a second backup, got %v", tc.key, b)
			}
		})
	}
}

func TestSetupReplaceReadsEitherName(t *testing.T) {
	t.Run("json entry named handcium", func(t *testing.T) {
		cfg, _, home := setupCfg(t)
		path := filepath.Join(home, antigravityRel)
		writeFile(t, path, `{"mcpServers": {"handcium": {"type": "stdio", "command": `+
			`"/old/clone/.venv/bin/python", "args": ["/old/clone/mcp_server.py"], "env": {"KEEP": "me"}}}}`)
		if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
			t.Fatalf("--replace on a handcium entry: exit %d, want 0\n%s", rc, outText(cfg))
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(mustRead(t, path)), &data); err != nil {
			t.Fatal(err)
		}
		servers, _ := data["mcpServers"].(map[string]any)
		entry, _ := servers["handcium"].(map[string]any)
		if entry == nil || !pointsHereDot(cfg, entry) {
			t.Fatalf("the handcium entry must be repointed in place: %v", servers)
		}
		if env, _ := entry["env"].(map[string]any); env["KEEP"] != "me" {
			t.Fatalf("the rest of the entry survives: %v", entry)
		}
	})

	t.Run("toml table named handcium", func(t *testing.T) {
		cfg, _, home := setupCfg(t)
		path := filepath.Join(home, ".codex", "config.toml")
		writeFile(t, path, "[mcp_servers.handcium] # managed\ncommand = \"/old/python\"\n"+
			"args = [\"/old/mcp_server.py\"]\n[other]\nkey = \"keep\"\n")
		if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
			t.Fatalf("--replace on a handcium table: exit %d, want 0\n%s", rc, outText(cfg))
		}
		doc, err := parseTOML(mustRead(t, path))
		if err != nil {
			t.Fatal(err)
		}
		servers, _ := doc["mcp_servers"].(map[string]any)
		entry, _ := servers["handcium"].(map[string]any)
		if entry == nil || !pointsHereDot(cfg, entry) {
			t.Fatalf("the handcium table must be repointed in place: %v", doc["mcp_servers"])
		}
		if doc["other"] == nil {
			t.Fatalf("the next table must survive:\n%s", mustRead(t, path))
		}
	})

	t.Run("toml array element named handcium", func(t *testing.T) {
		cfg, _, home := setupCfg(t)
		path := filepath.Join(home, ".vibe", "config.toml")
		writeFile(t, path, "[[mcp_servers]]\nname = \"other\"\ncommand = \"/old/python\"\n\n"+
			"[[mcp_servers]]\nname = \"handcium\"\ncommand = \"/old/python\"\nargs = [\"/old/mcp_server.py\"]\n")
		h, _ := harnessByKey(cfg, "vibe")
		_, _, newText, err := setupReplace(cfg, h)
		if err != nil {
			t.Fatalf("setupReplace must find the handcium array element: %v", err)
		}
		if !strings.Contains(newText, "name = \"other\"\ncommand = \"/old/python\"") {
			t.Fatalf("the other entry must remain untouched:\n%s", newText)
		}
		if !strings.Contains(newText, "name = \"handcium\"\ncommand = "+marshalNoEscape(cfg.Binary)) {
			t.Fatalf("the handcium entry was not repointed:\n%s", newText)
		}
	})

	t.Run("legacy dia entry still repoints", func(t *testing.T) {
		cfg, _, home := setupCfg(t)
		path := filepath.Join(home, antigravityRel)
		writeFile(t, path, `{"mcpServers": {"dia": {"type": "stdio", "command": `+
			`"/old/clone/.venv/bin/python", "args": ["/old/clone/mcp_server.py"], "env": {"KEEP": "me"}}}}`)
		if rc := SetupMain([]string{"--replace"}, cfg); rc != 0 {
			t.Fatalf("--replace on a legacy dia entry: exit %d, want 0\n%s", rc, outText(cfg))
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(mustRead(t, path)), &data); err != nil {
			t.Fatal(err)
		}
		servers, _ := data["mcpServers"].(map[string]any)
		entry, _ := servers["dia"].(map[string]any)
		if entry == nil || !pointsHereDot(cfg, entry) {
			t.Fatalf("the legacy dia entry must still be repointed: %v", servers)
		}
	})
}
