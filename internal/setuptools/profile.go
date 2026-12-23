package setuptools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/jayptl-me/handcium/internal/sysutil"
)

const profileEnvVar = "HANDCIUM_TARGET_PROFILE"

// profilePath is one small file beside the retired tokens under the state
// directory Handcium already keeps (~/.local/state/handcium).
func profilePath(c Config) string {
	if c.ProfileFile != "" {
		return c.ProfileFile
	}
	return filepath.Join(c.Home, ".local", "state", "handcium", "profile")
}

func cleanProfileName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("profile name cannot be empty")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("profile name cannot contain control characters or newlines")
		}
	}
	return name, nil
}

func storedProfile(c Config) (string, error) {
	data, err := os.ReadFile(profilePath(c))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func writeStoredProfile(c Config, name string) error {
	clean, err := cleanProfileName(name)
	if err != nil {
		return err
	}
	path := profilePath(c)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return sysutil.WriteFileAtomic(path, []byte(clean+"\n"), 0o600)
}

func (h Harness) envKey() string {
	if h.EnvKey != "" {
		return h.EnvKey
	}
	return "env"
}

// entryProfile reads HANDCIUM_TARGET_PROFILE from the entry's own env shape.
func entryProfile(h Harness, entry map[string]any) (string, bool) {
	if entry == nil {
		return "", false
	}
	env, ok := entry[h.envKey()].(map[string]any)
	if !ok {
		return "", false
	}
	v, ok := env[profileEnvVar].(string)
	return v, ok
}

// findExistingProfile scans every known app's existing entry, in table order,
// for a profile already set there. It is used only when nothing is stored yet.
func findExistingProfile(c Config) (value, key, where string) {
	c = c.withDefaults()
	for _, h := range Harnesses(c) {
		if h.Format == "cli" || h.Format == "none" || h.Format == "yaml" {
			continue
		}
		for _, p := range h.absPaths(c) {
			if !fileExists(p) {
				continue
			}
			entry := entryAt(p, h.Format, h.Parent)
			if entry == nil {
				continue
			}
			if v, ok := entryProfile(h, entry); ok {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					return trimmed, h.Key, p
				}
			}
		}
	}
	return "", "", ""
}

// effectiveProfile is the stored value when present, else an adopted value from
// an existing entry. It never writes the stored file.
func effectiveProfile(c Config) string {
	if c.Profile != "" {
		return c.Profile
	}
	if v, err := storedProfile(c); err == nil && v != "" {
		return v
	}
	if v, _, _ := findExistingProfile(c); v != "" {
		return v
	}
	return ""
}

func profileDrift(h Harness, entry map[string]any, want string) (why string, drifted bool) {
	got, has := entryProfile(h, entry)
	if !has || strings.TrimSpace(got) == "" {
		return fmt.Sprintf("entry is missing %s (want %q)", profileEnvVar, want), true
	}
	if got != want {
		return fmt.Sprintf("entry has %s=%q, want %q", profileEnvVar, got, want), true
	}
	return "", false
}

// updateEntryProfileText edits the existing entry in place so it carries the
// wanted profile in that app's own shape, leaving every other byte alone where
// possible.
func updateEntryProfileText(h Harness, text, profile string) (string, error) {
	switch h.Format {
	case "json", "jsonc":
		return updateJSONProfileText(h, text, profile)
	case "toml":
		return updateTOMLTableProfileText(h, text, profile)
	case "toml-array":
		return updateTOMLArrayProfileText(h, text, profile)
	}
	return text, fmt.Errorf("cannot write a profile into %s configs", h.Format)
}

func jsonValueStartEnd(seg string, keyStart, valEnd int) (int, int, error) {
	keyEnd, err := jsonStringEnd(seg, keyStart)
	if err != nil {
		return 0, 0, err
	}
	colon := strings.IndexByte(seg[keyEnd:valEnd], ':')
	if colon < 0 {
		return 0, 0, errors.New("no colon after key")
	}
	vStart := keyEnd + colon + 1
	for vStart < valEnd && strings.ContainsRune(" \t\r\n", rune(seg[vStart])) {
		vStart++
	}
	return vStart, valEnd, nil
}

func setProfileInJSONEnv(obj, profile string) (string, error) {
	trimmed := strings.TrimSpace(obj)
	if !strings.HasPrefix(trimmed, "{") {
		return "", errors.New("env is not an object")
	}
	desired := marshalNoEscape(profile)
	if keyStart, valEnd, ok := RootKeySpan(obj, profileEnvVar); ok {
		vStart, vEnd, err := jsonValueStartEnd(obj, keyStart, valEnd)
		if err != nil {
			return "", err
		}
		cur := obj[vStart:vEnd]
		var existing string
		if json.Unmarshal([]byte(cur), &existing) == nil && existing == profile {
			return obj, nil
		}
		return obj[:vStart] + desired + obj[vEnd:], nil
	}
	body := fmt.Sprintf("%q: %s", profileEnvVar, desired)
	return insertAfterBrace(obj, 1, body, "  "), nil
}

func setProfileInJSONEntry(seg, envKey, profile string) (string, error) {
	if !strings.HasPrefix(strings.TrimSpace(seg), "{") {
		return seg, errors.New("entry is not an object")
	}
	if keyStart, valEnd, ok := RootKeySpan(seg, envKey); ok {
		vStart, vEnd, err := jsonValueStartEnd(seg, keyStart, valEnd)
		if err == nil {
			newVal, verr := setProfileInJSONEnv(seg[vStart:vEnd], profile)
			if verr == nil {
				if newVal == seg[vStart:vEnd] {
					return seg, nil
				}
				return seg[:vStart] + newVal + seg[vEnd:], nil
			}
		}
		// The key exists but is not a readable object: replace its value.
		if err != nil {
			return seg, err
		}
		newVal := marshalNoEscape(map[string]any{profileEnvVar: profile})
		return seg[:vStart] + newVal + seg[vEnd:], nil
	}
	body := fmt.Sprintf("%q: %s", envKey, marshalNoEscape(map[string]any{profileEnvVar: profile}))
	return insertAfterBrace(seg, 1, body, "  "), nil
}

func updateJSONProfileText(h Harness, text, profile string) (string, error) {
	start, end, ok := jsonSpan(text)
	if !ok {
		return text, errors.New("refusing: its dia entry is not in a shape this reader can update")
	}
	seg := text[start:end]
	newSeg, err := setProfileInJSONEntry(seg, h.envKey(), profile)
	if err != nil {
		return text, err
	}
	if newSeg == seg {
		return text, nil
	}
	return text[:start] + newSeg + text[end:], nil
}

// lineTOMLHeaders lists section headers line by line. It is only used to place
// or update the profile env inside an existing entry; every change is parsed
// and validated before it is written.
func lineTOMLHeaders(text string) []tomlSection {
	var out []tomlSection
	for i := 0; i < len(text); {
		lineStart := i
		nl := strings.IndexByte(text[i:], '\n')
		lineEnd := len(text)
		if nl >= 0 {
			lineEnd = i + nl
		}
		j := lineStart
		for j < lineEnd && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r') {
			j++
		}
		if j < lineEnd && text[j] == '[' {
			if segs, isArray, headerEnd, ok := parseTOMLHeaderAt(text, j); ok {
				out = append(out, tomlSection{start: lineStart, headerEnd: headerEnd, isArray: isArray, segs: segs})
				i = headerEnd
				continue
			}
		}
		if lineEnd >= len(text) {
			break
		}
		i = lineEnd + 1
	}
	return out
}

func isEntryTOMLName(segs []string, n int) bool {
	if len(segs) != n {
		return false
	}
	if len(segs) < 2 || segs[0] != "mcp_servers" {
		return false
	}
	for _, name := range entryNames {
		if segs[1] == name {
			return true
		}
	}
	return false
}

func setTOMLKeyInRange(text string, bodyStart, bodyEnd int, profile string) (string, bool) {
	body := text[bodyStart:bodyEnd]
	val := marshalNoEscape(profile)
	lineRe := regexp.MustCompile(`(?m)^([ \t]*)` + profileEnvVar + `[ \t]*=[ \t]*(?:"(?:[^"\\]|\\.)*"|'[^']*')[ \t]*(?:#[^\n]*)?`)
	if loc := lineRe.FindStringIndex(body); loc != nil {
		line := body[loc[0]:loc[1]]
		indent := regexp.MustCompile(`^[ \t]*`).FindString(line)
		replacement := indent + profileEnvVar + " = " + val
		if line == replacement {
			return text, false
		}
		newBody := body[:loc[0]] + replacement + body[loc[1]:]
		return text[:bodyStart] + newBody + text[bodyEnd:], true
	}
	insert := profileEnvVar + " = " + val + "\n"
	if bodyStart > 0 && text[bodyStart-1] != '\n' {
		insert = "\n" + insert
	}
	return text[:bodyStart] + insert + text[bodyStart:], true
}

func setTOMLInlineEnvValue(envTbl, profile string) string {
	val := marshalNoEscape(profile)
	assignRe := regexp.MustCompile(profileEnvVar + `[ \t]*=[ \t]*("(?:[^"\\]|\\.)*"|'[^']*')`)
	if loc := assignRe.FindStringSubmatchIndex(envTbl); loc != nil {
		return envTbl[:loc[2]] + val + envTbl[loc[3]:]
	}
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(envTbl, "{"), "}"))
	line := profileEnvVar + " = " + val
	if inner != "" {
		line += ", " + inner
	}
	return "{ " + line + " }"
}

var tomlInlineEnvRe = regexp.MustCompile(`(?m)^([ \t]*)env[ \t]*=[ \t]*(\{[^\n]*\})[ \t]*(?:#.*)?$`)

func updateTOMLTableProfileText(h Harness, text, profile string) (string, error) {
	start, end, ok := tomlSpan(text)
	if !ok {
		return text, errors.New("refusing: its dia table is not in a shape this reader can update")
	}
	span := text[start:end]
	if loc := tomlInlineEnvRe.FindStringSubmatchIndex(span); loc != nil {
		envStart, envEnd := loc[4], loc[5]
		oldEnv := span[envStart:envEnd]
		newEnv := setTOMLInlineEnvValue(oldEnv, profile)
		if newEnv == oldEnv {
			return text, nil
		}
		return text[:start] + span[:envStart] + newEnv + span[envEnd:] + text[end:], nil
	}
	headers := lineTOMLHeaders(text)
	for idx, sec := range headers {
		if sec.isArray || !isEntryTOMLName(sec.segs, 3) || sec.segs[2] != "env" {
			continue
		}
		bodyEnd := len(text)
		if idx+1 < len(headers) {
			bodyEnd = headers[idx+1].start
		}
		newText, _ := setTOMLKeyInRange(text, sec.headerEnd, bodyEnd, profile)
		return newText, nil
	}
	// No env yet: add the inline env line right under our table header, the way
	// the real Codex and Grok files write it.
	headerEnd := -1
	for _, sec := range headers {
		if !sec.isArray && isEntryTOMLName(sec.segs, 2) {
			headerEnd = sec.headerEnd
			break
		}
	}
	if headerEnd < 0 {
		return text, errors.New("refusing: its dia table header could not be located")
	}
	insert := "env = { " + profileEnvVar + " = " + marshalNoEscape(profile) + " }\n"
	if headerEnd > 0 && text[headerEnd-1] != '\n' {
		insert = "\n" + insert
	}
	return text[:headerEnd] + insert + text[headerEnd:], nil
}

func updateTOMLArrayProfileText(h Harness, text, profile string) (string, error) {
	headers := lineTOMLHeaders(text)
	entryIdx := -1
	for idx, sec := range headers {
		if !sec.isArray || len(sec.segs) != 1 || sec.segs[0] != "mcp_servers" {
			continue
		}
		bodyEnd := len(text)
		if idx+1 < len(headers) {
			bodyEnd = headers[idx+1].start
		}
		body := text[sec.headerEnd:bodyEnd]
		for _, name := range entryNames {
			if tomlSectionHasName(body, name) {
				entryIdx = idx
				break
			}
		}
		if entryIdx >= 0 {
			break
		}
	}
	if entryIdx < 0 {
		return text, errors.New("refusing: its dia array element could not be located")
	}
	// Find where this element's own sub-tables stop: the next array element or
	// an unrelated table.
	regionEnd := len(text)
	for idx := entryIdx + 1; idx < len(headers); idx++ {
		sec := headers[idx]
		if sec.isArray || len(sec.segs) == 0 || sec.segs[0] != "mcp_servers" {
			regionEnd = sec.start
			break
		}
	}
	for idx := entryIdx + 1; idx < len(headers) && headers[idx].start < regionEnd; idx++ {
		sec := headers[idx]
		if sec.isArray || len(sec.segs) != 2 || sec.segs[0] != "mcp_servers" || sec.segs[1] != "env" {
			continue
		}
		bodyEnd := regionEnd
		if idx+1 < len(headers) && headers[idx+1].start < regionEnd {
			bodyEnd = headers[idx+1].start
		}
		newText, _ := setTOMLKeyInRange(text, sec.headerEnd, bodyEnd, profile)
		return newText, nil
	}
	// No [mcp_servers.env] yet: add it at the end of our element's main table,
	// the way the real Vibe file writes it.
	mainEnd := len(text)
	if entryIdx+1 < len(headers) {
		mainEnd = headers[entryIdx+1].start
	}
	prefix, suffix := text[:mainEnd], text[mainEnd:]
	block := "[mcp_servers.env]\n" + profileEnvVar + " = " + marshalNoEscape(profile) + "\n"
	if prefix != "" && !strings.HasSuffix(prefix, "\n") {
		prefix += "\n"
	}
	if prefix != "" && !strings.HasSuffix(prefix, "\n\n") {
		prefix += "\n"
	}
	if suffix != "" {
		block += "\n"
	}
	return prefix + block + suffix, nil
}

// tomlInlineValue renders a small TOML table on one line, as Codex and Grok
// hold env for an entry.
func tomlInlineValue(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s = %s", k, marshalNoEscape(m[k])))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}
