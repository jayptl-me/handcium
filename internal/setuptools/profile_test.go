package setuptools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileStoredWrittenAndReadBack(t *testing.T) {
	cfg, _, home := setupCfg(t)
	if rc := SetupMain([]string{"--profile", "Work"}, cfg); rc != 0 {
		t.Fatalf("--profile: exit %d\n%s", rc, outText(cfg))
	}
	stored, err := os.ReadFile(filepath.Join(home, ".local", "state", "handcium", "profile"))
	if err != nil {
		t.Fatalf("stored profile file missing: %v", err)
	}
	if strings.TrimSpace(string(stored)) != "Work" {
		t.Fatalf("stored profile = %q, want Work", stored)
	}
	if !strings.Contains(outText(cfg), "Work") {
		t.Fatalf("must say the stored profile:\n%s", outText(cfg))
	}

	cfg = resetOut(cfg)
	if rc := SetupMain([]string{"--check"}, cfg); rc != 0 {
		t.Fatalf("--check: exit %d\n%s", rc, outText(cfg))
	}
	if !strings.Contains(outText(cfg), "Work") {
		t.Fatalf("--check must show the current value:\n%s", outText(cfg))
	}
}

// embeddedPath renders a path for embedding inside a config file, escaped the
// way the writer escapes it, so a Windows path with backslashes lands intact
// instead of producing an entry that no longer points at the binary.
func embeddedPath(format, path string) string {
	switch format {
	case "toml", "toml-array":
		path = strings.ReplaceAll(path, `\`, `\\`)
		return strings.ReplaceAll(path, `"`, `\"`)
	default:
		b, err := json.Marshal(path)
		if err != nil {
			return path
		}
		return string(b[1 : len(b)-1])
	}
}

func TestProfileAdoptionFromExistingEntry(t *testing.T) {
	cfg, _, home := setupCfg(t)
	antiPath := filepath.Join(home, antigravityRel)
	initial := marshalNoEscape(map[string]any{
		"mcpServers": map[string]any{"handcium": map[string]any{
			"command": cfg.Binary,
			"args":    []any{"serve"},
			"env":     map[string]any{profileEnvVar: "Personal"},
		}},
	})
	writeFile(t, antiPath, initial)

	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("adopt: exit %d\n%s", rc, outText(cfg))
	}
	out := outText(cfg)
	if !strings.Contains(out, "adopted") || !strings.Contains(out, "Personal") {
		t.Fatalf("must say the profile was adopted:\n%s", out)
	}
	if got := mustRead(t, profilePath(cfg)); strings.TrimSpace(got) != "Personal" {
		t.Fatalf("stored adopted profile = %q, want Personal", got)
	}
	if got := mustRead(t, antiPath); got != initial {
		t.Fatalf("adoption must leave the entry unchanged:\n%s", got)
	}

	// --check adopts for display but writes nothing, not even the stored file.
	cfg2, _, home2 := setupCfg(t)
	anti2 := filepath.Join(home2, antigravityRel)
	initial2 := marshalNoEscape(map[string]any{
		"mcpServers": map[string]any{"handcium": map[string]any{
			"command": cfg2.Binary,
			"args":    []any{"serve"},
			"env":     map[string]any{profileEnvVar: "Personal"},
		}},
	})
	writeFile(t, anti2, initial2)
	if rc := SetupMain([]string{"--check"}, cfg2); rc != 0 {
		t.Fatalf("--check adopt: exit %d\n%s", rc, outText(cfg2))
	}
	if !strings.Contains(outText(cfg2), "adopted") || !strings.Contains(outText(cfg2), "Personal") {
		t.Fatalf("--check must show the adopted value:\n%s", outText(cfg2))
	}
	if _, err := os.Stat(profilePath(cfg2)); !os.IsNotExist(err) {
		t.Fatalf("--check must not write the stored profile, stat err = %v", err)
	}
}

func TestProfileWrittenInEachShape(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		rel      string
		initial  string
		envKey   string
		marker   string
		format   string
		parent   []string
		parseArr bool
	}{
		{
			name:    "json",
			key:     "claude",
			rel:     ".claude.json",
			initial: `{"mcpServers":{"other":{"command":"/bin/other"}}}`,
			envKey:  "env",
			format:  "json",
			parent:  []string{"mcpServers"},
		},
		{
			name:    "opencode",
			key:     "opencode",
			rel:     filepath.Join(".config", "opencode", "opencode.jsonc"),
			initial: `{ "mcp": { "servers": { "other": {"type":"local","command":["/bin/other"]} } } }`,
			envKey:  "environment",
			format:  "jsonc",
			parent:  []string{"mcp", "servers"},
		},
		{
			name:    "toml",
			key:     "codex",
			rel:     filepath.Join(".codex", "config.toml"),
			initial: "[mcp_servers.other]\ncommand = \"/bin/other\"\n",
			envKey:  "env",
			marker:  `env = { HANDCIUM_TARGET_PROFILE = "Work" }`,
			format:  "toml",
			parent:  []string{"mcp_servers"},
		},
		{
			name:    "array",
			key:     "vibe",
			rel:     filepath.Join(".vibe", "config.toml"),
			initial: "[[mcp_servers]]\nname = \"other\"\ncommand = \"/bin/other\"\n",
			envKey:  "env",
			marker:  "[mcp_servers.env]",
			format:  "toml-array",
			parent:  []string{"mcp_servers"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, home := setupCfg(t)
			if err := writeStoredProfile(cfg, "Work"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, tc.rel)
			writeFile(t, path, tc.initial)
			if tc.key == "vibe" {
				// Vibe's shape is unproved, so only register --write --force-unproved writes it.
				if rc := Write(cfg, []string{tc.key}, false, true); rc != 0 {
					t.Fatalf("%s register: exit %d\n%s", tc.name, rc, outText(cfg))
				}
			} else if rc := SetupMain(nil, cfg); rc != 0 {
				t.Fatalf("%s setup: exit %d\n%s", tc.name, rc, outText(cfg))
			}
			text := mustRead(t, path)
			if tc.marker != "" && !strings.Contains(text, tc.marker) {
				t.Fatalf("%s missing shape marker %q:\n%s", tc.name, tc.marker, text)
			}
			entry := entryAt(path, tc.format, tc.parent)
			if entry == nil {
				t.Fatalf("%s entry not found:\n%s", tc.name, text)
			}
			env, ok := entry[tc.envKey].(map[string]any)
			if !ok || env[profileEnvVar] != "Work" {
				t.Fatalf("%s %s shape = %#v, want %s Work", tc.name, tc.envKey, entry[tc.envKey], profileEnvVar)
			}
			if tc.format == "json" || tc.format == "jsonc" {
				var doc map[string]any
				data := text
				if tc.format == "jsonc" {
					data = stripJSONC(text)
				}
				if err := json.Unmarshal([]byte(data), &doc); err != nil {
					t.Fatalf("%s produced invalid JSON: %v\n%s", tc.name, err, text)
				}
			}
		})
	}
}

func TestSetupCheckReportsProfileDriftWithoutWriting(t *testing.T) {
	cfg, _, home := setupCfg(t)
	if err := writeStoredProfile(cfg, "Work"); err != nil {
		t.Fatal(err)
	}
	antiPath := filepath.Join(home, antigravityRel)
	claudePath := filepath.Join(home, ".claude.json")
	writeFile(t, antiPath, marshalNoEscape(map[string]any{
		"mcpServers": map[string]any{"handcium": map[string]any{
			"command": cfg.Binary, "args": []any{"serve"}}}}))
	writeFile(t, claudePath, marshalNoEscape(map[string]any{
		"mcpServers": map[string]any{"handcium": map[string]any{
			"command": cfg.Binary, "args": []any{"serve"},
			"env": map[string]any{profileEnvVar: "Personal", "KEEP": "me"}}}}))
	antiBefore, claudeBefore := mustRead(t, antiPath), mustRead(t, claudePath)

	rc := SetupMain([]string{"--check"}, cfg)
	out := outText(cfg)
	if !strings.Contains(out, "antigravity (profile missing)") ||
		!strings.Contains(out, "missing "+profileEnvVar) {
		t.Fatalf("--check must name the missing profile app:\n%s", out)
	}
	if !strings.Contains(out, "claude (profile \"Personal\", want \"Work\")") {
		t.Fatalf("--check must name the mismatched profile app:\n%s", out)
	}
	if !strings.Contains(out, "checked only, nothing changed") {
		t.Fatalf("--check must say nothing changed:\n%s", out)
	}
	if strings.Contains(out, "Done.") {
		t.Fatalf("--check with drift must not say Done:\n%s", out)
	}
	if rc != 0 {
		// A dry check reports drift without failing like a refusal does.
		t.Fatalf("--check drift exit = %d, want 0\n%s", rc, out)
	}
	if mustRead(t, antiPath) != antiBefore || mustRead(t, claudePath) != claudeBefore {
		t.Fatal("--check wrote a config file")
	}
	if len(backupsOf(antiPath)) != 0 || len(backupsOf(claudePath)) != 0 {
		t.Fatal("--check wrote a backup")
	}

	// Running setup for real fixes the drift and keeps the other env keys.
	cfg = resetOut(cfg)
	if rc := SetupMain(nil, cfg); rc != 0 {
		t.Fatalf("setup fix: exit %d\n%s", rc, outText(cfg))
	}
	if got, _ := entryProfile(mustHarness(t, cfg, "antigravity"), entryAt(antiPath, "json", []string{"mcpServers"})); got != "Work" {
		t.Fatalf("antigravity profile after fix = %q, want Work", got)
	}
	claudeEntry := entryAt(claudePath, "json", []string{"mcpServers"})
	if got, _ := entryProfile(mustHarness(t, cfg, "claude"), claudeEntry); got != "Work" {
		t.Fatalf("claude profile after fix = %q, want Work", got)
	}
	env, _ := claudeEntry["env"].(map[string]any)
	if env["KEEP"] != "me" {
		t.Fatalf("other env keys must survive the fix: %#v", claudeEntry)
	}
}

func TestProfileDriftFixedInEachShape(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		rel     string
		initial string
		format  string
		parent  []string
		envKey  string
		marker  string
	}{
		{
			name:    "opencode-environment",
			key:     "opencode",
			rel:     filepath.Join(".config", "opencode", "opencode.jsonc"),
			initial: `{ "mcp": { "servers": { "handcium": { "type": "local", "command": ["/old", "serve"], "environment": { "HANDCIUM_TARGET_PROFILE": "Personal", "KEEP": "me" } } } } }`,
			format:  "jsonc",
			parent:  []string{"mcp", "servers"},
			envKey:  "environment",
		},
		{
			name:    "toml-inline-env",
			key:     "codex",
			rel:     filepath.Join(".codex", "config.toml"),
			initial: "[mcp_servers.handcium]\nenv = { HANDCIUM_TARGET_PROFILE = \"Personal\", KEEP = \"me\" }\ncommand = \"/old\"\nargs = [\"serve\"]\n",
			format:  "toml",
			parent:  []string{"mcp_servers"},
			envKey:  "env",
		},
		{
			name:    "vibe-env-subtable",
			key:     "vibe",
			rel:     filepath.Join(".vibe", "config.toml"),
			initial: "[[mcp_servers]]\nname = \"handcium\"\ncommand = \"/old\"\nargs = [\"serve\"]\n\n[mcp_servers.env]\nHANDCIUM_TARGET_PROFILE = \"Personal\"\nKEEP = \"me\"\n\n[[mcp_servers]]\nname = \"other\"\ncommand = \"/bin/other\"\n",
			format:  "toml-array",
			parent:  []string{"mcp_servers"},
			envKey:  "env",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, home := setupCfg(t)
			if err := writeStoredProfile(cfg, "Work"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, tc.rel)
			writeFile(t, path, strings.ReplaceAll(tc.initial, "/old", embeddedPath(tc.format, cfg.Binary)))
			if rc := SetupMain(nil, cfg); rc != 0 {
				t.Fatalf("%s setup: exit %d\n%s", tc.name, rc, outText(cfg))
			}
			text := mustRead(t, path)
			entry := entryAt(path, tc.format, tc.parent)
			if entry == nil {
				t.Fatalf("%s entry missing:\n%s", tc.name, text)
			}
			env, _ := entry[tc.envKey].(map[string]any)
			if env[profileEnvVar] != "Work" {
				t.Fatalf("%s profile = %#v, want Work\n%s", tc.name, env, text)
			}
			if env["KEEP"] != "me" {
				t.Fatalf("%s other env keys must survive: %#v", tc.name, env)
			}
			if tc.key == "vibe" && !strings.Contains(text, "name = \"other\"") {
				t.Fatalf("%s other array element must survive:\n%s", tc.name, text)
			}
		})
	}
}

func mustHarness(t *testing.T, cfg Config, key string) Harness {
	t.Helper()
	h, ok := harnessByKey(cfg, key)
	if !ok {
		t.Fatalf("harness %s missing", key)
	}
	return h
}
