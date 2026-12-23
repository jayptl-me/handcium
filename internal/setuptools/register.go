package setuptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
	"github.com/jayptl-me/handcium/internal/envcompat"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

// Config controls every setuptool. Zero fields take local defaults:
// Root is the checkout (cwd), Home the user home, Binary the handcium
// binary of this checkout (Root/handcium when present, else this process).
type Config struct {
	Root   string
	Home   string
	Binary string

	BridgeURL string // default $HANDCIUM_BRIDGE_URL (legacy $DIA_BRIDGE_URL), else http://127.0.0.1:9777
	Out       io.Writer
	Err       io.Writer

	ArchiveDir     string // rotate-token archive; default ~/.local/state/handcium/retired-tokens
	Profile        string // effective HANDCIUM_TARGET_PROFILE; empty means none
	ProfileFile    string // stored profile; default ~/.local/state/handcium/profile
	Now            func() time.Time
	Verify         func(Config) []string
	Health         func() (map[string]any, error)
	Sleep          func(time.Duration)
	Call           func(cmd map[string]any, timeout time.Duration) (map[string]any, *CannotRun)
	ScreenshotPath string
}

const handciumModule = "github.com/jayptl-me/handcium"

var (
	osExecutable = os.Executable
	osGetwd      = os.Getwd
)

func resolvedExecutable() (string, error) {
	exe, err := osExecutable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func isHandciumGoMod(path string) bool {
	if filepath.Base(path) != "go.mod" {
		return false
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer root.Close()
	data, err := root.ReadFile("go.mod")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "module" {
			if len(fields) != 2 {
				return false
			}
			return strings.Trim(fields[1], "\"`") == handciumModule
		}
	}
	return false
}

// isInstallRoot recognises an unpacked release bundle, which has no go.mod.
func isInstallRoot(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "extension", "manifest.json"))
	if err != nil {
		return false
	}
	var manifest struct {
		Name string `json:"name"`
	}
	return json.Unmarshal(data, &manifest) == nil && manifest.Name == "Handcium"
}

func isHandciumCheckout(dir string) bool {
	return isInstallRoot(dir) || isHandciumGoMod(filepath.Join(dir, "go.mod"))
}

func walkUpHandciumRoot(start string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		if isInstallRoot(dir) {
			return dir, true
		}
		modPath := filepath.Join(dir, "go.mod")
		if info, err := os.Stat(modPath); err == nil && !info.IsDir() {
			if isHandciumGoMod(modPath) {
				return dir, true
			}
			return "", false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// findRepoRoot walks up from the executable's directory (then the cwd)
// to a verified Handcium checkout root.
func findRepoRoot() string {
	exe, exeErr := resolvedExecutable()
	if exeErr == nil {
		if root, ok := walkUpHandciumRoot(filepath.Dir(exe)); ok {
			return root
		}
	}
	if cwd, err := osGetwd(); err == nil {
		if root, ok := walkUpHandciumRoot(cwd); ok {
			return root
		}
	}
	if exeErr == nil {
		return filepath.Dir(exe)
	}
	abs, err := filepath.Abs(".")
	if err != nil {
		return "."
	}
	return abs
}

func (c Config) withDefaults() Config {
	if c.Root == "" {
		c.Root = findRepoRoot()
	}
	if abs, err := filepath.Abs(c.Root); err == nil {
		c.Root = abs
	}
	if c.Home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			c.Home = h
		}
	}
	if c.Binary == "" {
		c.Binary = pickBinary(c)
	}
	if c.BridgeURL == "" {
		c.BridgeURL = bridgecommand.BridgeURL(envcompat.Names("BRIDGE_URL")...)
	}
	if c.Out == nil {
		c.Out = os.Stdout
	}
	if c.Err == nil {
		c.Err = os.Stderr
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Sleep == nil {
		c.Sleep = time.Sleep
	}
	return c
}

func pickBinary(c Config) string {
	if isHandciumCheckout(c.Root) {
		cand := filepath.Join(c.Root, "handcium")
		// The repo root also holds the handcium/ source directory; only a file counts.
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	if exe, err := resolvedExecutable(); err == nil {
		return exe
	}
	return "handcium"
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func regularFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Harness is one row of the register table: where it looks, in what format,
// the parent chain the harness reads, and whether the shape is proved.
type Harness struct {
	Key    string
	Paths  []string // relative to Home
	Format string
	Parent []string
	EnvKey string // "environment" where the app reads env there; default "env"
	Proved bool
	Note   string
	build  func(Config) map[string]any
}

func profileEnv(c Config) map[string]any {
	if c.Profile == "" {
		return nil
	}
	return map[string]any{profileEnvVar: c.Profile}
}

func blockStdio(c Config) map[string]any {
	b := map[string]any{"type": "stdio", "command": c.Binary, "args": []any{"serve"}}
	if env := profileEnv(c); env != nil {
		b["env"] = env
	}
	return b
}

func blockLocal(c Config) map[string]any {
	b := map[string]any{"type": "local", "command": []any{c.Binary, "serve"}}
	if env := profileEnv(c); env != nil {
		b["environment"] = env
	}
	return b
}

func blockCodex(c Config) map[string]any {
	b := map[string]any{"command": c.Binary, "args": []any{"serve"}}
	if env := profileEnv(c); env != nil {
		b["env"] = env
	}
	return b
}

func blockZed(c Config) map[string]any {
	b := map[string]any{"command": map[string]any{"path": c.Binary, "args": []any{"serve"}}}
	if env := profileEnv(c); env != nil {
		b["env"] = env
	}
	return b
}

func blockGrok(c Config) map[string]any {
	b := map[string]any{"command": c.Binary, "args": []any{"serve"}, "enabled": true}
	if env := profileEnv(c); env != nil {
		b["env"] = env
	}
	return b
}

func blockKiro(c Config) map[string]any {
	b := map[string]any{"command": c.Binary, "args": []any{"serve"}, "timeout": 90000}
	if env := profileEnv(c); env != nil {
		b["env"] = env
	}
	return b
}

// Harnesses is the register table, in the Python file's order.
func Harnesses(c Config) []Harness {
	j := func(parts ...string) string { return filepath.Join(parts...) }
	return []Harness{
		{Key: "opencode", Paths: []string{j(".config", "opencode", "opencode.jsonc")},
			Format: "jsonc", Parent: []string{"mcp", "servers"}, EnvKey: "environment", Proved: true, build: blockLocal},
		{Key: "kilo", Paths: []string{j(".config", "kilo", "kilo.jsonc")},
			Format: "jsonc", Parent: []string{"mcp"}, EnvKey: "environment", Proved: true, build: blockLocal},
		{Key: "codex", Paths: []string{j(".codex", "config.toml")},
			Format: "toml", Parent: []string{"mcp_servers"}, Proved: true, build: blockCodex},
		{Key: "claude", Paths: []string{".claude.json"},
			Format: "json", Parent: []string{"mcpServers"}, Proved: true, build: blockStdio,
			Note: "Claude Code; the file is large and one line - spliced, never re-serialised"},
		{Key: "antigravity", Paths: []string{j(".gemini", "config", "mcp_config.json"),
			j(".gemini", "antigravity", "mcp_config.json"),
			j(".gemini", "antigravity-ide", "mcp_config.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: true, build: blockStdio,
			Note: "the central file is the documented one; the app copy is written too"},
		{Key: "grok", Paths: []string{j(".grok", "config.toml")},
			Format: "toml", Parent: []string{"mcp_servers"}, Proved: true, build: blockGrok,
			Note: "read from this Mac's ~/.grok/config.toml on 2026-12-24"},
		{Key: "gemini-cli", Paths: []string{j(".gemini", "settings.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: true, build: blockCodex,
			Note: "read from this Mac's ~/.gemini/settings.json on 2026-12-24"},
		{Key: "kiro", Paths: []string{j(".kiro", "settings", "mcp.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: true, build: blockKiro,
			Note: "read from this Mac's ~/.kiro/settings/mcp.json on 2026-12-24"},
		{Key: "hermes", Paths: nil, Format: "cli", Parent: []string{}, Proved: true,
			Note: "delegate: `hermes mcp add dia --command <binary> --args serve` asks which tools to enable"},
		{Key: "zed", Paths: []string{j(".config", "zed", "settings.json")},
			Format: "json", Parent: []string{"context_servers"}, Proved: false, build: blockZed,
			Note: "nests command as {path,args} - read from Zed's docs, not yet run"},
		{Key: "vibe", Paths: []string{j(".vibe", "config.toml")},
			Format: "toml-array", Parent: []string{"mcp_servers"}, Proved: false, build: blockCodex,
			Note: "[[mcp_servers]] table array with name = \"dia\""},
		{Key: "cursor", Paths: []string{j(".cursor", "mcp.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: false, build: blockStdio},
		{Key: "sixth", Paths: []string{j(".config", "sixth", "mcp_config.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: false, build: blockStdio},
		{Key: "muse", Paths: []string{j(".config", "muse", "settings.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: false, build: blockStdio,
			Note: "entries carry a mode; the stdio mode's keys are unconfirmed"},
		{Key: "claude-desktop", Paths: []string{filepath.Join("Library", "Application Support", "Claude", "claude_desktop_config.json")},
			Format: "json", Parent: []string{"mcpServers"}, Proved: false, build: blockStdio},
		{Key: "devin", Paths: nil, Format: "none", Parent: []string{}, Proved: false,
			Note: "remote-oriented; a local command from Devin's side is unproved"},
		{Key: "goose", Paths: nil, Format: "yaml", Parent: []string{}, Proved: false,
			Note: "no stdlib YAML; use goose's own extension command"},
	}
}

func harnessByKey(c Config, key string) (Harness, bool) {
	for _, h := range Harnesses(c) {
		if h.Key == key {
			return h, true
		}
	}
	return Harness{}, false
}

func (h Harness) absPaths(c Config) []string {
	out := make([]string, len(h.Paths))
	for i, p := range h.Paths {
		out[i] = filepath.Join(c.Home, p)
	}
	return out
}

// Find returns the first existing config path for a harness.
func Find(c Config, h Harness) (string, bool) {
	c = c.withDefaults()
	if h.Format == "cli" || h.Format == "none" || h.Format == "yaml" {
		return "", false
	}
	for _, p := range h.absPaths(c) {
		if fileExists(p) {
			return p, true
		}
	}
	return "", false
}

func marshalNoEscape(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "null"
	}
	return strings.TrimRight(buf.String(), "\n")
}

var secretKeyRe = regexp.MustCompile(`(?i)(token|key|secret|password|auth|cookie|bearer)`)
var maskRe = regexp.MustCompile(`"([^"]{1,40})"\s*:\s*"(?:[^"\\]|\\.){6,}"`)
var tomlDoubleMaskRe = regexp.MustCompile(`([A-Za-z0-9_.\-]{1,40}|"[^"]{1,40}"|'[^']{1,40}')(\s*=\s*)"(?:[^"\\]|\\.){6,}"`)
var tomlSingleMaskRe = regexp.MustCompile(`([A-Za-z0-9_.\-]{1,40}|"[^"]{1,40}"|'[^']{1,40}')(\s*=\s*)'[^'\n]{6,}'`)

// Mask turns a secret's value into [REDACTED]; its key stays readable.
// Nothing setuptools prints may carry a secret value.
func Mask(text string) string {
	out := maskRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := maskRe.FindStringSubmatch(m)
		if len(sub) < 2 || !secretKeyRe.MatchString(sub[1]) {
			return m
		}
		return "\"" + sub[1] + "\": \"[REDACTED]\""
	})
	out = tomlDoubleMaskRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := tomlDoubleMaskRe.FindStringSubmatch(m)
		if len(sub) < 3 || !secretKeyRe.MatchString(sub[1]) {
			return m
		}
		return sub[1] + sub[2] + `"[REDACTED]"`
	})
	out = tomlSingleMaskRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := tomlSingleMaskRe.FindStringSubmatch(m)
		if len(sub) < 3 || !secretKeyRe.MatchString(sub[1]) {
			return m
		}
		return sub[1] + sub[2] + `'[REDACTED]'`
	})
	return out
}

// stripJSONC removes // line comments, /* ... */ block comments, and trailing
// commas outside double-quoted strings. Block comment newlines are preserved,
// and unterminated /* blocks are left intact so JSON decoding rejects them.
func stripJSONC(text string) string {
	// Pass 1: strip // and terminated /* ... */ comments outside strings.
	var noComments strings.Builder
	noComments.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] == '"' {
			noComments.WriteByte('"')
			i++
			for i < len(text) {
				ch := text[i]
				noComments.WriteByte(ch)
				i++
				if ch == '\\' && i < len(text) {
					noComments.WriteByte(text[i])
					i++
					continue
				}
				if ch == '"' {
					break
				}
			}
			continue
		}
		if i+1 < len(text) && text[i] == '/' && text[i+1] == '/' {
			i += 2
			for i < len(text) && text[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(text) && text[i] == '/' && text[i+1] == '*' {
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				// Leave unterminated block comment intact so parseJSONAny fails cleanly.
				noComments.WriteString(text[i:])
				break
			}
			body := text[i+2 : i+2+end]
			for j := 0; j < len(body); j++ {
				if body[j] == '\n' {
					noComments.WriteByte('\n')
				}
			}
			i = i + 2 + end + 2
			continue
		}
		noComments.WriteByte(text[i])
		i++
	}
	cleaned := noComments.String()

	// Pass 2: strip trailing commas before } or ] outside strings.
	var out strings.Builder
	out.Grow(len(cleaned))
	for i := 0; i < len(cleaned); {
		if cleaned[i] == '"' {
			out.WriteByte('"')
			i++
			for i < len(cleaned) {
				ch := cleaned[i]
				out.WriteByte(ch)
				i++
				if ch == '\\' && i < len(cleaned) {
					out.WriteByte(cleaned[i])
					i++
					continue
				}
				if ch == '"' {
					break
				}
			}
			continue
		}
		if cleaned[i] == ',' {
			j := i + 1
			for j < len(cleaned) && (cleaned[j] == ' ' || cleaned[j] == '\t' || cleaned[j] == '\r' || cleaned[j] == '\n') {
				j++
			}
			if j < len(cleaned) && (cleaned[j] == '}' || cleaned[j] == ']') {
				i++
				continue
			}
		}
		out.WriteByte(cleaned[i])
		i++
	}
	return out.String()
}

func parseJSONAny(text string) (any, error) {
	var v any
	dec := json.NewDecoder(strings.NewReader(text))
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("unexpected trailing JSON token")
		}
		return nil, err
	}
	return v, nil
}

// Validate proves text still parses as fmt before any write replaces it.
func Validate(format, text string) error {
	switch format {
	case "json":
		if _, err := parseJSONAny(text); err != nil {
			return fmt.Errorf("refusing: the file would not parse after the edit (%v); nothing was written", err)
		}
	case "jsonc":
		if _, err := parseJSONAny(stripJSONC(text)); err != nil {
			return fmt.Errorf("refusing: the file would not parse after the edit (%v); nothing was written", err)
		}
	case "toml", "toml-array":
		if _, err := parseTOML(text); err != nil {
			return fmt.Errorf("refusing: the file would not parse after the edit (%v); nothing was written", err)
		}
	default:
		return fmt.Errorf("refusing: cannot verify a %s file", format)
	}
	return nil
}

func wrapParentChain(parent []string, key string, block map[string]any) map[string]any {
	node := map[string]any{key: block}
	for i := len(parent) - 1; i >= 0; i-- {
		node = map[string]any{parent[i]: node}
	}
	return node
}

// SpliceJSON inserts one entry after the opening brace of the parent
// object, textually, so comments and formatting survive. It refuses when
// the first parent key exists without the rest of the chain.
func SpliceJSON(text string, parent []string, key string, block map[string]any) (string, error) {
	body := marshalNoEscape(block)
	idx := strings.Index(text, "{")
	if idx < 0 {
		return "", errors.New("refusing: the config has no object to insert into; nothing was written")
	}
	if len(parent) == 0 {
		return insertAfterBrace(text, idx+1, fmt.Sprintf("%q: %s", key, body), "  "), nil
	}
	anchor := regexp.MustCompile(`"` + regexp.QuoteMeta(parent[len(parent)-1]) + `"\s*:\s*\{`).FindStringIndex(text)
	if anchor == nil {
		if regexp.MustCompile(`"` + regexp.QuoteMeta(parent[0]) + `"\s*:`).MatchString(text) {
			chain := ""
			for _, k := range parent {
				chain += fmt.Sprintf("%q: { ", k)
			}
			chain += strings.Repeat(" }", len(parent))
			return "", fmt.Errorf("refusing: the file has a %q entry but no %q inside it. "+
				"Add this and run again:  %s", parent[0], parent[len(parent)-1], chain)
		}
		var node any = map[string]any{key: block}
		for i := len(parent) - 1; i >= 0; i-- {
			node = map[string]any{parent[i]: node}
		}
		rendered := marshalNoEscape(node)
		return insertAfterBrace(text, idx+1, rendered[1:len(rendered)-1], "  "), nil
	}
	return insertAfterBrace(text, anchor[1], fmt.Sprintf("%q: %s", key, body), "    "), nil
}

func jsonStringEnd(text string, i int) (int, error) {
	i++
	for i < len(text) {
		if text[i] == '\\' {
			i += 2
			continue
		}
		if text[i] == '"' {
			return i + 1, nil
		}
		i++
	}
	return 0, errors.New("refusing: an unterminated string in the config; nothing was written")
}

func jsonValueEnd(text string, start int) (int, error) {
	if start >= len(text) {
		return 0, errors.New("refusing: an unbalanced object in the config; nothing was written")
	}
	if text[start] == '{' || text[start] == '[' {
		depth := 0
		i := start
		for i < len(text) {
			switch text[i] {
			case '"':
				end, err := jsonStringEnd(text, i)
				if err != nil {
					return 0, err
				}
				i = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, nil
				}
			}
			i++
		}
		return 0, errors.New("refusing: an unbalanced object in the config; nothing was written")
	}
	if text[start] == '"' {
		return jsonStringEnd(text, start)
	}
	i := start
	for i < len(text) && !strings.ContainsRune(",}]", rune(text[i])) {
		i++
	}
	for i > start && strings.ContainsRune(" \t\r\n", rune(text[i-1])) {
		i--
	}
	return i, nil
}

// RootKeySpan finds key at the root object's own level (a scan, not a text
// search: a nested or commented "dia": is not the root entry).
func RootKeySpan(text, key string) (int, int, bool) {
	depth := 0
	i := 0
	for i < len(text) {
		c := text[i]
		if c == '"' {
			end, err := jsonStringEnd(text, i)
			if err != nil {
				return 0, 0, false
			}
			if depth == 1 {
				j := end
				for j < len(text) && strings.ContainsRune(" \t\r\n", rune(text[j])) {
					j++
				}
				if j < len(text) && text[j] == ':' {
					var name string
					if json.Unmarshal([]byte(text[i:end]), &name) == nil && name == key {
						v := j + 1
						for v < len(text) && strings.ContainsRune(" \t\r\n", rune(text[v])) {
							v++
						}
						vEnd, err := jsonValueEnd(text, v)
						if err == nil {
							return i, vEnd, true
						}
						return 0, 0, false
					}
				}
			}
			i = end
			continue
		}
		if c == '{' || c == '[' {
			depth++
		} else if c == '}' || c == ']' {
			depth--
		}
		i++
	}
	return 0, 0, false
}

// StripRootKey removes one root-level key textually; every other byte stays.
func StripRootKey(text, key string) (string, bool) {
	start, end, ok := RootKeySpan(text, key)
	if !ok {
		return text, false
	}
	j := end
	for j < len(text) && strings.ContainsRune(" \t\r\n", rune(text[j])) {
		j++
	}
	if j < len(text) && text[j] == ',' {
		return text[:start] + text[j+1:], true
	}
	k := start - 1
	for k >= 0 && strings.ContainsRune(" \t\r\n", rune(text[k])) {
		k--
	}
	if k >= 0 && text[k] == ',' {
		return text[:k] + text[end:], true
	}
	return text[:start] + text[end:], true
}

// SpliceTOML appends the entry table (or table-array element) to a TOML config.
func SpliceTOML(text, key string, block map[string]any, array bool, now time.Time) string {
	stamp := now.Format("2006-01-02 15:04")
	var head string
	if array {
		head = fmt.Sprintf("\n# %s - written by handcium register, %s\n[[mcp_servers]]\nname = %q\n", key, stamp, key)
	} else {
		head = fmt.Sprintf("\n# %s - written by handcium register, %s\n[mcp_servers.%s]\n", key, stamp, key)
	}
	keys := make([]string, 0, len(block))
	for k := range block {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var scalars, lists, subtables strings.Builder
	for _, k := range keys {
		v := block[k]
		switch val := v.(type) {
		case []any:
			fmt.Fprintf(&lists, "%s = %s\n", k, marshalNoEscape(v))
		case map[string]any:
			if array {
				fmt.Fprintf(&subtables, "\n[mcp_servers.%s]\n", k)
				subKeys := make([]string, 0, len(val))
				for sk := range val {
					subKeys = append(subKeys, sk)
				}
				sort.Strings(subKeys)
				for _, sk := range subKeys {
					fmt.Fprintf(&subtables, "%s = %s\n", sk, marshalNoEscape(val[sk]))
				}
			} else {
				fmt.Fprintf(&scalars, "%s = %s\n", k, tomlInlineValue(val))
			}
		default:
			fmt.Fprintf(&scalars, "%s = %s\n", k, marshalNoEscape(v))
		}
	}
	return strings.TrimRight(text, "\n") + "\n" + head + scalars.String() + lists.String() + subtables.String()
}

// A harness config holds one relay entry. Older versions wrote the legacy name;
// this version writes entryName, and adopts a legacy entry by renaming its key
// in place, so no config ends up holding both.
const (
	entryName       = "handcium"
	entryLegacyName = "dia"
)

// entryNames is the order entries are read in: what this version writes first,
// then the name a config written by an older version still holds.
var entryNames = []string{entryName, entryLegacyName}

// tomlNameLineRe matches one table-array element's own name line, never a
// commented or nested one.
var tomlNameLineRe = regexp.MustCompile(`^([ \t]*name[ \t]*=[ \t]*)"([^"\n]*)"([ \t]*)$`)

// adoptLegacyEntry renames a legacy entry to name in place, so a harness reads
// one entry and not two. Only the key token changes: the entry's own values,
// and every other byte of the file, stay.
func adoptLegacyEntry(text, format string, parent []string, name string) (string, bool) {
	if len(parent) == 0 {
		return text, false
	}
	switch format {
	case "json", "jsonc":
		return adoptLegacyJSONKey(text, parent, name)
	case "toml", "toml-array":
		return adoptLegacyTOMLKey(text, parent, name)
	}
	return text, false
}

// adoptLegacyJSONKey renames the entry's key inside the object the harness
// reads. The object is found the way SpliceJSON inserts: by the last name in
// the parent chain.
func adoptLegacyJSONKey(text string, parent []string, name string) (string, bool) {
	anchor := regexp.MustCompile(`"` + regexp.QuoteMeta(parent[len(parent)-1]) + `"\s*:\s*\{`).FindStringIndex(text)
	if anchor == nil {
		return text, false
	}
	brace := anchor[1] - 1
	sub := text[brace:]
	start, _, ok := RootKeySpan(sub, entryLegacyName)
	if !ok {
		return text, false
	}
	if _, _, has := RootKeySpan(sub, name); has {
		return text, false
	}
	end, err := jsonStringEnd(sub, start)
	if err != nil {
		return text, false
	}
	return text[:brace+start] + fmt.Sprintf("%q", name) + text[brace+end:], true
}

// adoptLegacyTOMLKey renames the legacy table with its sub-tables, or the one
// table-array element whose own name line is the legacy one.
func adoptLegacyTOMLKey(text string, parent []string, name string) (string, bool) {
	table := regexp.QuoteMeta(parent[0])
	header := regexp.MustCompile(`(?m)^([ \t]*\[` + table + `\.)` + entryLegacyName + `(\.|\][ \t]*$)`)
	if header.MatchString(text) {
		return header.ReplaceAllString(text, "${1}"+name+"${2}"), true
	}
	lines := strings.Split(text, "\n")
	renamed, inElement := false, false
	for i, line := range lines {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "[") {
			inElement = trimmed == "[["+parent[0]+"]]"
			continue
		}
		if !inElement {
			continue
		}
		if m := tomlNameLineRe.FindStringSubmatch(line); m != nil && m[2] == entryLegacyName {
			lines[i] = m[1] + fmt.Sprintf("%q", name) + m[3]
			renamed = true
		}
	}
	if !renamed {
		return text, false
	}
	return strings.Join(lines, "\n"), true
}

// WriteWithBackup copies the original beside itself (one backup per run),
// then replaces it atomically with the original's mode kept.
func WriteWithBackup(c Config, path, newText string) (string, error) {
	c = c.withDefaults()
	stamp := c.Now().Format("20060102-1504")
	bak := path + ".bak-dia-" + stamp
	if fileExists(bak) {
		bak = path + ".bak-dia-" + c.Now().Format("20060102-150405")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(bak, old, info.Mode().Perm()); err != nil {
		return "", err
	}
	_ = os.Chtimes(bak, info.ModTime(), info.ModTime())
	if err := sysutil.WriteFileAtomic(path, []byte(newText), info.Mode().Perm()); err != nil {
		return "", err
	}
	return bak, nil
}

type configWritePlanOptions struct {
	includeAbsPathsInMissing bool
	checkUnmergeable         bool
	spliceJSON               func(text string, parent []string, key string, block map[string]any) (string, error)
	entryName                string // "" keeps the legacy name
}

func planConfigWrite(c Config, h Harness, opts configWritePlanOptions) (path, old, newText string, err error) {
	c = c.withDefaults()
	if c.Profile == "" {
		c.Profile = effectiveProfile(c)
	}
	path, ok := Find(c, h)
	if !ok {
		if opts.includeAbsPathsInMissing {
			looked := strings.Join(h.absPaths(c), " or ")
			return "", "", "", fmt.Errorf("no config file at %s. Run %s once so it writes its own config, "+
				"then retry this command.", looked, h.Key)
		}
		return "", "", "", fmt.Errorf("no config file for %s. Run %s once so it writes its own config, "+
			"then retry this command.", h.Key, h.Key)
	}
	if opts.checkUnmergeable {
		if why := unmergeableWhy(path, h.Format, h.Parent); why != "" {
			return path, "", "", fmt.Errorf("refusing: %s; nothing was written.", why)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, "", "", err
	}
	old = string(data)
	key := opts.entryName
	if key == "" {
		key = entryLegacyName
	}
	// A config written by an older version is adopted: the legacy key is
	// renamed in place, so the harness reads one entry and not two.
	base := old
	if key != entryLegacyName {
		if renamed, changed := adoptLegacyEntry(old, h.Format, h.Parent, key); changed {
			base = renamed
		}
	}
	if base != old {
		newText = base
	} else if h.Format == "json" || h.Format == "jsonc" {
		splicer := opts.spliceJSON
		if splicer == nil {
			splicer = SpliceJSON
		}
		newText, err = splicer(base, h.Parent, key, h.build(c))
		if err != nil {
			return path, old, "", err
		}
	} else {
		newText = SpliceTOML(base, key, h.build(c), h.Format == "toml-array", c.Now())
	}
	if h.Format == "json" && len(h.Parent) > 0 {
		newText, _ = StripRootKey(newText, entryLegacyName)
	}
	if newText == old {
		return path, old, old, nil
	}
	if err := Validate(h.Format, newText); err != nil {
		return path, old, "", err
	}
	return path, old, newText, nil
}

func planRegister(c Config, h Harness) (path, old, newText string, err error) {
	return planConfigWrite(c, h, configWritePlanOptions{
		includeAbsPathsInMissing: true,
		spliceJSON:               SpliceJSON,
		entryName:                entryName,
	})
}

type diaSearchOptions struct {
	allowType   bool
	walkSlices  bool
	matchByName bool
}

func isDiaEntry(m map[string]any, allowType bool) bool {
	if _, has := m["command"]; has {
		return true
	}
	if allowType {
		if _, has := m["type"]; has {
			return true
		}
	}
	return false
}

// findDiaIn walks a parsed config for the relay entry. Both names count: a
// config written by an older version still holds the legacy one.
func findDiaIn(obj any, opts diaSearchOptions) map[string]any {
	return findEntryIn(obj, opts, entryNames)
}

func findEntryIn(obj any, opts diaSearchOptions, names []string) map[string]any {
	switch o := obj.(type) {
	case map[string]any:
		if opts.matchByName {
			for _, name := range names {
				if o["name"] == name {
					switch o["command"].(type) {
					case string, []any:
						return o
					}
				}
			}
		}
		for _, name := range names {
			if entry, ok := o[name].(map[string]any); ok && isDiaEntry(entry, opts.allowType) {
				return entry
			}
		}
		for _, v := range o {
			if found := findEntryIn(v, opts, names); found != nil {
				return found
			}
		}
	case []any:
		if opts.walkSlices {
			for _, v := range o {
				if found := findEntryIn(v, opts, names); found != nil {
					return found
				}
			}
		}
	}
	return nil
}

func lookupDiaAt(obj any, parent []string, allowType bool) map[string]any {
	return lookupEntryAt(obj, parent, allowType, entryNames)
}

func lookupEntryAt(obj any, parent []string, allowType bool, names []string) map[string]any {
	node := obj
	for _, key := range parent {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = m[key]
	}
	m, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	for _, name := range names {
		if entry, ok := m[name].(map[string]any); ok && isDiaEntry(entry, allowType) {
			return entry
		}
	}
	return nil
}

func hasDiaAnyDepth(obj any) bool {
	return findDiaIn(obj, diaSearchOptions{}) != nil
}

func hasDiaAt(obj any, parent []string) bool {
	return lookupDiaAt(obj, parent, false) != nil
}

var tomlServersRe = regexp.MustCompile(`(?m)^\[\[?mcp_servers`)

// Already reports whether the relay entry is really there, under either name,
// and the file still parses. A nil parent means the any-depth search; a
// non-nil parent (even empty) is the exact chain the harness reads. An
// unreadable file is never "already": that guard saying done is worse than no
// guard.
func Already(path string, parent []string) bool {
	return alreadyUnder(path, parent, entryNames)
}

// alreadyNamed answers the same question about one name: a read takes either
// name, a write takes the one it writes.
func alreadyNamed(path string, parent []string, name string) bool {
	return alreadyUnder(path, parent, []string{name})
}

func alreadyUnder(path string, parent []string, names []string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	text := string(data)
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if strings.HasPrefix(trimmed, "{") {
		obj, err := parseJSONAny(stripJSONC(text))
		if err != nil {
			return false
		}
		if parent != nil {
			return lookupEntryAt(obj, parent, false, names) != nil
		}
		return findEntryIn(obj, diaSearchOptions{}, names) != nil
	}
	if tomlServersRe.MatchString(text) {
		doc, err := parseTOML(text)
		if err != nil {
			return false
		}
		switch servers := doc["mcp_servers"].(type) {
		case map[string]any:
			for _, name := range names {
				entry, ok := servers[name].(map[string]any)
				if !ok {
					continue
				}
				if _, has := entry["command"]; has {
					return true
				}
			}
		case []any:
			for _, s := range servers {
				m, ok := s.(map[string]any)
				if !ok {
					continue
				}
				if _, has := m["command"]; !has {
					continue
				}
				for _, name := range names {
					if m["name"] == name {
						return true
					}
				}
			}
		}
		return false
	}
	for _, name := range names {
		if regexp.MustCompile(`"`+regexp.QuoteMeta(name)+`"\s*:`).MatchString(text) ||
			regexp.MustCompile(`name\s*=\s*"`+regexp.QuoteMeta(name)+`"`).MatchString(text) {
			return true
		}
	}
	return false
}

// Verify lists install faults (empty when healthy).
func Verify(c Config) []string {
	c = c.withDefaults()
	if c.Verify != nil {
		return c.Verify(c)
	}
	var problems []string
	marker := filepath.Join(c.Root, "go.mod")
	if !isHandciumCheckout(c.Root) {
		if !fileExists(marker) {
			problems = append(problems, fmt.Sprintf("%s is missing - this is not a handcium checkout", marker))
		} else {
			problems = append(problems, fmt.Sprintf("%s does not declare module %s - this is not a handcium checkout", marker, handciumModule))
		}
	}
	if !regularFileExists(c.Binary) {
		problems = append(problems, fmt.Sprintf("the binary %s is missing", c.Binary))
	}
	return problems
}

func fetchHealth(c Config) (map[string]any, error) {
	c = c.withDefaults()
	if c.Health != nil {
		return c.Health()
	}
	if !bridgecommand.IsLoopbackHTTP(c.BridgeURL) {
		return nil, fmt.Errorf("the bridge url %q is refused: loopback http only", c.BridgeURL)
	}
	res := bridgecommand.ProbeHealth(
		context.Background(),
		bridgecommand.ClientWithTimeout(4*time.Second),
		strings.TrimRight(c.BridgeURL, "/")+"/health",
		LoadToken(c),
	)
	if res.Status != bridgecommand.HealthOK {
		return nil, res.Err
	}
	return res.Data, nil
}

func errKind(err error) string {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return "URLError"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "URLError"
	}
	return fmt.Sprintf("%T", err)
}

// List prints what each harness needs and whether its file is found here.
func List(c Config) int {
	c = c.withDefaults()
	fmt.Fprintf(c.Out, "binary: %s\n", c.Binary)
	fmt.Fprintf(c.Out, "root:   %s\n\n", c.Root)
	for _, h := range Harnesses(c) {
		where, found := Find(c, h)
		state := "-"
		if found {
			state = "found " + where
		} else if h.Format != "cli" && h.Format != "none" && h.Format != "yaml" {
			state = "no file"
		}
		proved := "unproved"
		if h.Proved {
			proved = "PROVED"
		}
		fmt.Fprintf(c.Out, "%-15s %-10s %-9s %s\n", h.Key, h.Format, proved, state)
		if h.Note != "" {
			fmt.Fprintf(c.Out, "%-15s %s\n", "", h.Note)
		}
	}
	fmt.Fprintln(c.Out, "\nunproved shapes need --force-unproved; nothing is written without it.")
	return 0
}

// Check prints which harnesses are found and whether dia is in them. Only
// verify faults redden the exit code.
func Check(c Config) int {
	c = c.withDefaults()
	rc := 0
	for _, b := range Verify(c) {
		fmt.Fprintf(c.Out, "REFUSED %s\n", b)
		rc = 1
	}
	for _, h := range Harnesses(c) {
		where, found := Find(c, h)
		if !found {
			if h.Format == "cli" || h.Format == "none" || h.Format == "yaml" {
				fmt.Fprintf(c.Out, "%-15s skipped (%s)\n", h.Key, h.Format)
			} else {
				fmt.Fprintf(c.Out, "%-15s not installed\n", h.Key)
			}
			continue
		}
		state := "NO dia entry"
		if Already(where, h.Parent) {
			state = "dia present"
		}
		fmt.Fprintf(c.Out, "%-15s %s\n", h.Key, state)
	}
	return rc
}

// Doctor prints the install's state. OK and honest non-faults (extension
// not polling yet) are success; a real fault returns 1.
func Doctor(c Config) int {
	c = c.withDefaults()
	var faults []string
	fmt.Fprintln(c.Out, "interpreter")
	problems := Verify(c)
	status := "OK"
	if len(problems) > 0 {
		status = "PROBLEM"
	}
	fmt.Fprintf(c.Out, "  %s  %s\n", status, c.Binary)
	for _, b := range problems {
		fmt.Fprintf(c.Out, "    - %s\n", b)
	}
	faults = append(faults, problems...)

	fmt.Fprintln(c.Out, "bridge")
	tokenPath := filepath.Join(c.Root, ".bridge-token")
	tokState := "present"
	if !fileExists(tokenPath) {
		tokState = "MISSING"
	}
	fmt.Fprintf(c.Out, "  %s  token file .bridge-token\n", tokState)
	if !fileExists(tokenPath) {
		faults = append(faults, fmt.Sprintf("the bridge token is missing: %s", tokenPath))
		fmt.Fprintf(c.Out, "        create it first: %s rotate-token --apply\n", c.Binary)
	}
	health, herr := fetchHealth(c)
	if herr != nil {
		faults = append(faults, "the bridge is not running")
		fmt.Fprintf(c.Out, "  DOWN  no bridge on 127.0.0.1:9777 (%s)\n", errKind(herr))
		fmt.Fprintf(c.Out, "        start it: %s bridge serve\n", c.Binary)
	} else {
		polls := "?"
		if v, ok := sysutil.AsFloat(health["polls"]); ok {
			polls = fmt.Sprintf("%v", v)
			if v == float64(int64(v)) {
				polls = fmt.Sprintf("%d", int64(v))
			}
		}
		fmt.Fprintf(c.Out, "  OK  listening, %s polls so far\n", polls)
		ago, agoOK := sysutil.AsFloat(health["last_poll_seconds_ago"])
		if stale := bridgecommand.PollDiagnosis(health); stale != "" {
			fmt.Fprintf(c.Out, "  FAIL  %s\n", stale)
			faults = append(faults, stale)
		} else if pollers, _ := sysutil.AsFloat(health["pollers"]); pollers == 0 || (agoOK && ago > 30) {
			when := "no poll since it started"
			if agoOK {
				when = fmt.Sprintf("last poll %.0fs ago", ago)
			}
			fmt.Fprintf(c.Out, "  WAIT  the extension is not polling (%s).\n", when)
			fmt.Fprintln(c.Out, "        The browser must be open with the extension loaded; a parked worker wakes on use.")
		} else {
			fmt.Fprintln(c.Out, "  OK  the extension is polling")
		}
	}
	fmt.Fprintln(c.Out, "extension")
	fmt.Fprintln(c.Out, "  [--] not checked from here: it is a click in your browser's extension settings (Developer mode, Load unpacked)")
	fmt.Fprintln(c.Out, "harnesses")
	for _, h := range Harnesses(c) {
		where, found := Find(c, h)
		if !found {
			continue
		}
		state := "NONE"
		if Already(where, h.Parent) {
			state = "OK "
		}
		fmt.Fprintf(c.Out, "  %s  %s\n", state, h.Key)
	}
	if len(faults) > 0 {
		return 1
	}
	return 0
}

func formatRange(start, length int) string {
	// difflib's unified range: a single line omits the count.
	if length == 1 {
		return fmt.Sprintf("%d", start+1)
	}
	if length == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, length)
}

// unifiedDiff renders a difflib-style diff (1 context line) for --dry-run.
func unifiedDiff(oldText, newText string) string {
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)
	n, m := len(oldLines), len(newLines)
	if n*m > 4_000_000 {
		var b strings.Builder
		b.WriteString("--- before\n+++ after\n")
		for _, l := range oldLines {
			b.WriteString("-" + l + "\n")
		}
		for _, l := range newLines {
			b.WriteString("+" + l + "\n")
		}
		return b.String()
	}
	// LCS table, then an edit script.
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	type op struct {
		kind byte
		text string
	}
	var ops []op
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldLines[i] == newLines[j]:
			ops = append(ops, op{' ', oldLines[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, op{'-', oldLines[i]})
			i++
		default:
			ops = append(ops, op{'+', newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, op{'-', oldLines[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, op{'+', newLines[j]})
	}
	var b strings.Builder
	b.WriteString("--- before\n+++ after\n")
	// Group changes with 1 context line, like difflib n=1.
	oldPos, newPos := 0, 0
	pos := make([][2]int, len(ops)+1)
	for k, o := range ops {
		pos[k] = [2]int{oldPos, newPos}
		switch o.kind {
		case ' ':
			oldPos++
			newPos++
		case '-':
			oldPos++
		case '+':
			newPos++
		}
	}
	pos[len(ops)] = [2]int{oldPos, newPos}
	k := 0
	for k < len(ops) {
		if ops[k].kind == ' ' {
			k++
			continue
		}
		start := k - 1
		if start < 0 {
			start = 0
		}
		end := k
		lastChange := k
		for end < len(ops) {
			if ops[end].kind != ' ' {
				lastChange = end
			}
			if end-lastChange > 1 && ops[end].kind == ' ' {
				break
			}
			end++
		}
		hunkEnd := lastChange + 2
		if hunkEnd > len(ops) {
			hunkEnd = len(ops)
		}
		oldStart, newStart := pos[start][0], pos[start][1]
		oldLen := pos[hunkEnd][0] - oldStart
		newLen := pos[hunkEnd][1] - newStart
		fmt.Fprintf(&b, "@@ -%s +%s @@\n", formatRange(oldStart, oldLen), formatRange(newStart, newLen))
		for ; start < hunkEnd; start++ {
			b.WriteByte(ops[start].kind)
			b.WriteString(ops[start].text)
			b.WriteByte('\n')
		}
		k = hunkEnd
	}
	return b.String()
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// Write registers dia in the named harnesses (backup first, parse-checked).
func Write(c Config, keys []string, dry, force bool) int {
	c = c.withDefaults()
	if problems := Verify(c); len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(c.Out, "REFUSED %s\n", p)
		}
		return 1
	}
	rc := 0
	for _, key := range keys {
		h, known := harnessByKey(c, key)
		if !known {
			fmt.Fprintf(c.Out, "unknown harness %s; --list shows the names\n", key)
			rc = 2
			continue
		}
		if h.Format == "cli" {
			fmt.Fprintf(c.Out, "%s: run this yourself, it asks which tools to enable:\n", key)
			fmt.Fprintf(c.Out, "  hermes mcp add dia --command %s --args serve\n", c.Binary)
			continue
		}
		if h.Format == "none" || h.Format == "yaml" {
			fmt.Fprintf(c.Out, "%s: not writable from here - %s\n", key, h.Note)
			continue
		}
		if !h.Proved && !force {
			fmt.Fprintf(c.Out, "%s: shape unproved (%s); add --force-unproved if you want it anyway\n", key, h.Note)
			rc = 1
			continue
		}
		path, found := Find(c, h)
		if found && alreadyNamed(path, h.Parent, entryName) {
			fmt.Fprintf(c.Out, "%s: already registered in %s\n", key, path)
			continue
		}
		adopting := found && alreadyNamed(path, h.Parent, entryLegacyName)
		path, old, newText, err := planRegister(c, h)
		if err != nil {
			fmt.Fprintf(c.Out, "%s: %s\n", key, err)
			rc = 1
			continue
		}
		if old == newText {
			fmt.Fprintf(c.Out, "%s: already registered in %s\n", key, path)
			continue
		}
		migrated := h.Format == "json" && len(h.Parent) > 0
		if migrated {
			if _, _, has := RootKeySpan(old, "dia"); !has {
				migrated = false
			}
		}
		if dry {
			fmt.Fprintf(c.Out, "%s: would write %s\n", key, path)
			if adopting {
				fmt.Fprintf(c.Out, "%s: would rename the legacy %q entry to %q - the harness reads one entry\n",
					key, entryLegacyName, entryName)
			}
			if migrated {
				fmt.Fprintf(c.Out, "%s: would also remove a stray root-level \"dia\" - "+
					"this harness reads it under %s\n", key, strings.Join(h.Parent, "."))
			}
			for _, line := range strings.Split(strings.TrimSuffix(unifiedDiff(old, newText), "\n"), "\n") {
				fmt.Fprintf(c.Out, "  %s\n", Mask(line))
			}
			continue
		}
		bak, err := WriteWithBackup(c, path, newText)
		if err != nil {
			fmt.Fprintf(c.Out, "%s: %s\n", key, err)
			rc = 1
			continue
		}
		fmt.Fprintf(c.Out, "%s: registered in %s (backup %s)\n", key, path, filepath.Base(bak))
		if adopting {
			fmt.Fprintf(c.Out, "%s: renamed the legacy %q entry to %q in place - not duplicated\n",
				key, entryLegacyName, entryName)
		}
		if migrated {
			fmt.Fprintf(c.Out, "%s: removed a stray root-level \"dia\" - "+
				"this harness reads it under %s\n", key, strings.Join(h.Parent, "."))
		}
	}
	return rc
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

const registerUsage = `usage: register [--list|--check|--doctor] [--write HARNESS]... [--write-all] [--dry-run] [--force-unproved]`

// RegisterMain is the register CLI. Exit codes mirror the Python tool:
// 0 ok, 1 fault/refusal, 2 usage or unknown harness.
func RegisterMain(args []string, c Config) int {
	c = c.withDefaults()
	fs := flag.NewFlagSet("register", flag.ContinueOnError)
	fs.SetOutput(c.Err)
	var list, check, doctor, writeAll, dry, force bool
	var writes stringList
	fs.BoolVar(&list, "list", false, "what each harness needs, and its shape")
	fs.BoolVar(&check, "check", false, "which harnesses are found here, and whether dia is in them")
	fs.BoolVar(&doctor, "doctor", false, "bridge / extension / interpreter, in plain words")
	fs.Var(&writes, "write", "add the entry to HARNESS (repeatable)")
	fs.BoolVar(&writeAll, "write-all", false, "every harness found, proved ones only")
	fs.BoolVar(&dry, "dry-run", false, "show the diff, write nothing")
	fs.BoolVar(&force, "force-unproved", false, "write an unproved shape anyway")
	fs.Usage = func() { fmt.Fprintln(c.Out, registerUsage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	switch {
	case list:
		return List(c)
	case check:
		return Check(c)
	case doctor:
		return Doctor(c)
	case writeAll:
		var keys []string
		for _, h := range Harnesses(c) {
			if !h.Proved && !force {
				continue
			}
			if _, found := Find(c, h); found {
				keys = append(keys, h.Key)
			}
		}
		return Write(c, keys, dry, force)
	case len(writes) > 0:
		return Write(c, writes, dry, force)
	default:
		fs.Usage()
		return 0
	}
}

// RunRegister is the cmd/handcium entry point for `register`.
func RunRegister(args []string) int { return RegisterMain(args, Config{}) }
