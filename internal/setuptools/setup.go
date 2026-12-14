package setuptools

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const setupTotal = 4

func say(c Config, n int, text string) {
	fmt.Fprintf(c.Out, "[%d/%d] %s\n", n, setupTotal, text)
}

var hex48Re = regexp.MustCompile(`^[0-9a-f]{48}$`)

// TokenState is "ok" only when both files hold the same 48-hex value
// rotate-token writes; "missing" when neither holds anything, else "bad".
// The bridge reads .bridge-token, the extension reads
// extension/bridge-token.txt, and a missing one reads as blank.
func TokenState(c Config) string {
	c = c.withDefaults()
	targets := RotateTargets(c.Root)
	values := make([]string, 2)
	for i, p := range targets {
		if data, err := os.ReadFile(p); err == nil {
			values[i] = strings.TrimSpace(string(data))
		}
	}
	if values[0] == values[1] && hex48Re.MatchString(values[0]) {
		return "ok"
	}
	if values[0] == "" && values[1] == "" {
		return "missing"
	}
	return "bad"
}

func binaryStep(c Config, dry bool) bool {
	if regularFileExists(c.Binary) {
		say(c, 1, fmt.Sprintf("binary          already there: %s", c.Binary))
		return true
	}
	if dry {
		say(c, 1, fmt.Sprintf("binary          would use %s", c.Binary))
		return true
	}
	say(c, 1, fmt.Sprintf("binary          looking for %s", c.Binary))
	fmt.Fprintf(c.Out, "              FAILED: the binary %s is missing - build handcium first\n", c.Binary)
	return false
}

// TokenStep writes both token copies when they are not already a matching
// pair. The value is never printed.
func TokenStep(c Config, dry bool) bool {
	c = c.withDefaults()
	state := TokenState(c)
	if state == "ok" {
		say(c, 2, "token         already there (both files, the same 48-hex value)")
		return true
	}
	why := "no token yet"
	if state == "bad" {
		why = "a stub or a mismatched pair"
	}
	if dry {
		say(c, 2, fmt.Sprintf("token         %s: would create both copies "+
			"(.bridge-token and extension/bridge-token.txt)", why))
		return true
	}
	say(c, 2, fmt.Sprintf("token         %s: writing both copies (value never printed)", why))
	if err := rotateToken(c); err != nil {
		fmt.Fprintln(c.Out, "              FAILED to create the token")
		return false
	}
	if TokenState(c) != "ok" {
		fmt.Fprintln(c.Out, "              FAILED to create the token")
		return false
	}
	return true
}

func parseForFormat(text, format string) (any, error) {
	switch format {
	case "json":
		return parseJSONAny(text)
	case "jsonc":
		return parseJSONAny(stripJSONC(text))
	case "toml", "toml-array":
		return parseTOML(text)
	}
	return nil, fmt.Errorf("cannot parse %s", format)
}

func pythonTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	case float64, int, int64, json.Number:
		return "float"
	}
	return fmt.Sprintf("%T", v)
}

// unmergeableWhy says why a file cannot be merged into, or "" when it can:
// not readable in its format, a non-object top level, or the parent chain
// the entry merges into holding a non-object. An empty object, or one
// without the parent key, costs nothing and is written.
func unmergeableWhy(path, format string, parent []string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("cannot read it (%v)", err)
	}
	obj, err := parseForFormat(string(data), format)
	if err != nil {
		return fmt.Sprintf("it is not readable %s (%v)", strings.ToUpper(format), err)
	}
	node, isMap := obj.(map[string]any)
	if !isMap {
		return fmt.Sprintf("its top level is a %s, not an object", pythonTypeName(obj))
	}
	for i, key := range parent {
		next, present := node[key]
		if !present {
			return ""
		}
		if format == "toml-array" && i == len(parent)-1 {
			arr, isArr := next.([]any)
			if !isArr || len(arr) == 0 {
				return fmt.Sprintf("%q holds a %s, not an array of tables, so there is nothing "+
					"safe to merge into", key, pythonTypeName(next))
			}
			for _, elem := range arr {
				if _, ok := elem.(map[string]any); !ok {
					return fmt.Sprintf("%q holds a %s element, not a table, so there is nothing "+
						"safe to merge into", key, pythonTypeName(elem))
				}
			}
			return ""
		}
		nextMap, isMap := next.(map[string]any)
		if !isMap {
			return fmt.Sprintf("%q holds a %s, not an object, so there is nothing "+
				"safe to merge into", key, pythonTypeName(next))
		}
		node = nextMap
	}
	return ""
}

// findDia finds our entry structurally: a name=dia object with a command,
// or a dia object carrying a command (or a type).
func findDia(obj any) map[string]any {
	switch o := obj.(type) {
	case map[string]any:
		if o["name"] == "dia" {
			switch o["command"].(type) {
			case string, []any:
				return o
			}
		}
		if dia, ok := o["dia"].(map[string]any); ok {
			if _, has := dia["command"]; has {
				return dia
			}
			if _, has := dia["type"]; has {
				return dia
			}
		}
		for _, v := range o {
			if found := findDia(v); found != nil {
				return found
			}
		}
	case []any:
		for _, v := range o {
			if found := findDia(v); found != nil {
				return found
			}
		}
	}
	return nil
}

func diaEntryAnywhere(path, format string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	obj, err := parseForFormat(string(data), format)
	if err != nil {
		return nil
	}
	return findDia(obj)
}

// entryAt is the dia entry where the harness actually reads it, or nil.
// A stray root-level "dia" does not count: the harness reads parent.dia.
func entryAt(path, format string, parent []string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	obj, err := parseForFormat(string(data), format)
	if err != nil {
		return nil
	}
	node := obj
	for _, key := range parent {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = m[key]
	}
	if format == "toml-array" {
		arr, ok := node.([]any)
		if !ok {
			return nil
		}
		for _, elem := range arr {
			m, ok := elem.(map[string]any)
			if !ok || m["name"] != "dia" {
				continue
			}
			if _, has := m["command"]; has {
				return m
			}
			if _, has := m["type"]; has {
				return m
			}
		}
		return nil
	}
	m, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	dia, ok := m["dia"].(map[string]any)
	if !ok {
		return nil
	}
	if _, has := dia["command"]; has {
		return dia
	}
	if _, has := dia["type"]; has {
		return dia
	}
	return nil
}

// pathsIn lists every path an entry names: command (string or list) and args.
func pathsIn(entry map[string]any) []string {
	var out []string
	switch cmd := entry["command"].(type) {
	case string:
		out = append(out, cmd)
	case []any:
		for _, c := range cmd {
			if s, ok := c.(string); ok {
				out = append(out, s)
			}
		}
	}
	if args, ok := entry["args"].([]any); ok {
		for _, a := range args {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
	}
	// Nested command object (zed): {command:{path,args}}.
	if nested, ok := entry["command"].(map[string]any); ok {
		if p, ok := nested["path"].(string); ok {
			out = append(out, p)
		}
		if args, ok := nested["args"].([]any); ok {
			for _, a := range args {
				if s, ok := a.(string); ok {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func pointsHere(c Config, entry map[string]any) bool {
	paths := pathsIn(entry)
	hasBinary, hasServe := false, false
	for _, p := range paths {
		if p == c.Binary {
			hasBinary = true
		}
		if p == "serve" {
			hasServe = true
		}
	}
	return hasBinary && hasServe
}

func otherPath(entry map[string]any) string {
	for _, p := range pathsIn(entry) {
		if baseName(p) == "mcp_server.py" {
			return p
		}
	}
	if cmd, ok := entry["command"].(string); ok {
		return cmd
	}
	if joined := strings.Join(pathsIn(entry), " "); joined != "" {
		return joined
	}
	return "another path"
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// insertAfterBrace inserts body just after the { at idx-1, with no comma
// when that object is empty (a trailing comma would not parse as JSON).
func insertAfterBrace(text string, idx int, body, indent string) string {
	if strings.HasPrefix(strings.TrimLeft(text[idx:], " \t\r\n"), "}") {
		return text[:idx] + "\n" + indent + body + text[idx:]
	}
	return text[:idx] + "\n" + indent + body + "," + text[idx:]
}

// spliceSetupJSON is register's splice plus the empty-object and
// missing-inner-key cases register's version refuses.
func spliceSetupJSON(text string, parent []string, key string, block map[string]any) (string, error) {
	body := marshalNoEscape(block)
	firstBrace := strings.Index(text, "{")
	if firstBrace < 0 {
		return "", errors.New("refusing: the config has no object to insert into; nothing was written.")
	}
	if len(parent) == 0 {
		return insertAfterBrace(text, firstBrace+1, fmt.Sprintf("%q: %s", key, body), "  "), nil
	}
	anchor := regexp.MustCompile(`"` + regexp.QuoteMeta(parent[len(parent)-1]) + `"\s*:\s*\{`).FindStringIndex(text)
	if anchor != nil {
		return insertAfterBrace(text, anchor[1], fmt.Sprintf("%q: %s", key, body), "    "), nil
	}
	var node any = map[string]any{key: block}
	for i := len(parent[1:]) - 1; i >= 0; i-- {
		node = map[string]any{parent[1:][i]: node}
	}
	inner := marshalNoEscape(node)
	inner = inner[1 : len(inner)-1]
	rootAnchor := regexp.MustCompile(`"` + regexp.QuoteMeta(parent[0]) + `"\s*:\s*\{`).FindStringIndex(text)
	if rootAnchor != nil { // outer key there, rest of the chain is not
		return insertAfterBrace(text, rootAnchor[1], inner, "    "), nil
	}
	node = map[string]any{key: block}
	for i := len(parent) - 1; i >= 0; i-- {
		node = map[string]any{parent[i]: node}
	}
	full := marshalNoEscape(node)
	return insertAfterBrace(text, firstBrace+1, full[1:len(full)-1], "  "), nil
}

var diaObjectRe = regexp.MustCompile(`"dia"\s*:\s*\{`)

// jsonSpan returns the dia object's offsets: its { to the matching }.
func jsonSpan(text string) (int, int, bool) {
	loc := diaObjectRe.FindStringIndex(text)
	if loc == nil {
		return 0, 0, false
	}
	start := loc[1] - 1
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inString {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return start, i + 1, true
			}
		}
	}
	return 0, 0, false
}

type tomlSection struct {
	start     int
	headerEnd int
	isArray   bool
	segs      []string
}

func parseTOMLHeaderAt(text string, pos int) (segs []string, isArray bool, headerEnd int, ok bool) {
	p := &tomlParser{s: text, pos: pos}
	if p.eof() || p.s[p.pos] != '[' {
		return nil, false, 0, false
	}
	p.pos++ // [
	if !p.eof() && p.s[p.pos] == '[' {
		isArray = true
		p.pos++
	}
	start := p.pos
	inBasic, inLiteral, escaped := false, false, false
	for !p.eof() {
		c := p.s[p.pos]
		if c == '\n' {
			return nil, false, 0, false
		}
		if inBasic {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inBasic = false
			}
			p.pos++
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			p.pos++
			continue
		}
		if c == '"' {
			inBasic = true
			p.pos++
			continue
		}
		if c == '\'' {
			inLiteral = true
			p.pos++
			continue
		}
		if c == ']' {
			break
		}
		p.pos++
	}
	if p.eof() {
		return nil, false, 0, false
	}
	inner := p.s[start:p.pos]
	p.pos++ // ]
	if isArray {
		if p.eof() || p.s[p.pos] != ']' {
			return nil, false, 0, false
		}
		p.pos++
	}
	sub := &tomlParser{s: inner}
	segs, err := sub.parseDottedKey()
	if err != nil {
		return nil, false, 0, false
	}
	sub.skipInlineWS()
	if !sub.eof() {
		return nil, false, 0, false
	}
	if err := p.expectLineEnd(); err != nil {
		return nil, false, 0, false
	}
	end := p.pos
	if end < len(text) && text[end] == '\r' {
		end++
	}
	if end < len(text) && text[end] == '\n' {
		end++
	}
	return segs, isArray, end, true
}

func tomlSectionHasName(body, want string) bool {
	if doc, err := parseTOML(body); err == nil {
		name, _ := doc["name"].(string)
		return name == want
	}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "name") {
			continue
		}
		if doc, err := parseTOML(trimmed); err == nil {
			if name, _ := doc["name"].(string); name == want {
				return true
			}
		}
	}
	return false
}

// tomlSpan returns the [mcp_servers.dia] table's (or matching [[mcp_servers]]
// entry's) offsets to the next real table header.
func tomlSpan(text string) (int, int, bool) {
	var sections []tomlSection
	atLineStart := true
	lineStart := 0
	arrayDepth := 0
	braceDepth := 0
	inBasic := false
	inLiteral := false
	inMultiBasic := false
	inMultiLiteral := false
	escaped := false

	for i := 0; i < len(text); {
		if inMultiBasic {
			if escaped {
				escaped = false
				i++
			} else if text[i] == '\\' {
				escaped = true
				i++
			} else if strings.HasPrefix(text[i:], `"""`) {
				inMultiBasic = false
				i += 3
			} else {
				i++
			}
			continue
		}
		if inMultiLiteral {
			if strings.HasPrefix(text[i:], `'''`) {
				inMultiLiteral = false
				i += 3
			} else {
				i++
			}
			continue
		}
		if inBasic {
			if escaped {
				escaped = false
				i++
			} else if text[i] == '\\' {
				escaped = true
				i++
			} else if text[i] == '"' {
				inBasic = false
				i++
			} else if text[i] == '\n' {
				inBasic = false
				atLineStart = true
				lineStart = i + 1
				i++
			} else {
				i++
			}
			continue
		}
		if inLiteral {
			if text[i] == '\'' {
				inLiteral = false
				i++
			} else if text[i] == '\n' {
				inLiteral = false
				atLineStart = true
				lineStart = i + 1
				i++
			} else {
				i++
			}
			continue
		}

		c := text[i]
		if atLineStart {
			if c == ' ' || c == '\t' || c == '\r' {
				i++
				continue
			}
			if c == '\n' {
				i++
				lineStart = i
				continue
			}
			if c == '[' && arrayDepth == 0 && braceDepth == 0 {
				if segs, isArray, headerEnd, ok := parseTOMLHeaderAt(text, i); ok {
					sections = append(sections, tomlSection{
						start:     lineStart,
						headerEnd: headerEnd,
						isArray:   isArray,
						segs:      segs,
					})
					i = headerEnd
					atLineStart = true
					lineStart = i
					continue
				}
			}
			atLineStart = false
		}

		switch c {
		case '\n':
			i++
			atLineStart = true
			lineStart = i
		case '#':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case '"':
			if strings.HasPrefix(text[i:], `"""`) {
				inMultiBasic = true
				i += 3
			} else {
				inBasic = true
				i++
			}
		case '\'':
			if strings.HasPrefix(text[i:], `'''`) {
				inMultiLiteral = true
				i += 3
			} else {
				inLiteral = true
				i++
			}
		case '[':
			arrayDepth++
			i++
		case ']':
			if arrayDepth > 0 {
				arrayDepth--
			}
			i++
		case '{':
			braceDepth++
			i++
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			i++
		default:
			i++
		}
	}

	for idx, sec := range sections {
		end := len(text)
		if idx+1 < len(sections) {
			end = sections[idx+1].start
		}
		if !sec.isArray && len(sec.segs) == 2 && sec.segs[0] == "mcp_servers" && sec.segs[1] == "dia" {
			return sec.start, end, true
		}
		if sec.isArray && len(sec.segs) == 1 && sec.segs[0] == "mcp_servers" {
			if tomlSectionHasName(text[sec.headerEnd:end], "dia") {
				return sec.start, end, true
			}
		}
	}
	return 0, 0, false
}

// repointInSpan swaps the interpreter and server paths inside one entry,
// leaving every other byte alone. A legacy python path becomes the binary;
// a legacy mcp_server.py becomes the serve subcommand.
func repointInSpan(c Config, span string, entry map[string]any) (string, bool) {
	changed := false
	for _, old := range pathsIn(entry) {
		var repl string
		switch baseName(old) {
		case "python", "python.exe", "python3", "handcium", "handcium.exe":
			repl = c.Binary
		case "mcp_server.py":
			repl = "serve"
		default:
			continue
		}
		if old == repl {
			continue
		}
		quotedOld := marshalNoEscape(old)
		if strings.Contains(span, quotedOld) {
			span = strings.ReplaceAll(span, quotedOld, marshalNoEscape(repl))
			changed = true
		}
		if !strings.ContainsAny(old, "'\r\n") {
			litOld := "'" + old + "'"
			if strings.Contains(span, litOld) {
				litRepl := "'" + repl + "'"
				if strings.ContainsAny(repl, "'\r\n") {
					litRepl = marshalNoEscape(repl)
				}
				span = strings.ReplaceAll(span, litOld, litRepl)
				changed = true
			}
		}
	}
	return span, changed
}

func setupPlan(c Config, h Harness) (string, string, string, error) {
	path, ok := Find(c, h)
	if !ok {
		return "", "", "", fmt.Errorf("no config file for %s. Run %s once so it writes its own config, "+
			"then retry this command.", h.Key, h.Key)
	}
	if why := unmergeableWhy(path, h.Format, h.Parent); why != "" {
		return path, "", "", fmt.Errorf("refusing: %s; nothing was written.", why)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, "", "", err
	}
	old := string(data)
	var newText string
	if h.Format == "json" || h.Format == "jsonc" {
		newText, err = spliceSetupJSON(old, h.Parent, "dia", h.build(c))
		if err != nil {
			return path, old, "", err
		}
	} else {
		newText = SpliceTOML(old, "dia", h.build(c), h.Format == "toml-array", c.Now())
	}
	if h.Format == "json" && len(h.Parent) > 0 {
		newText, _ = StripRootKey(newText, "dia")
	}
	if newText == old {
		return path, old, old, nil
	}
	if err := Validate(h.Format, newText); err != nil {
		return path, old, "", err
	}
	return path, old, newText, nil
}

func setupReplace(c Config, h Harness) (string, string, string, error) {
	path, ok := Find(c, h)
	if !ok {
		return "", "", "", fmt.Errorf("no config file for %s. Run %s once so it writes its own config, "+
			"then retry this command.", h.Key, h.Key)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, "", "", err
	}
	old := string(data)
	var start, end int
	var found bool
	if strings.HasPrefix(h.Format, "toml") {
		start, end, found = tomlSpan(old)
	} else {
		start, end, found = jsonSpan(old)
	}
	if !found {
		return path, old, "", errors.New("refusing: its dia entry is not in a shape this reader can place, so " +
			"nothing was written; edit that entry by hand.")
	}
	entry := diaEntryAnywhere(path, h.Format)
	if entry == nil {
		entry = map[string]any{}
	}
	body, changed := repointInSpan(c, old[start:end], entry)
	if !changed {
		return path, old, "", errors.New("refusing: no interpreter or mcp_server.py path inside the dia entry could " +
			"be identified, so nothing was written; edit that entry by hand.")
	}
	newText := old[:start] + body + old[end:]
	if err := Validate(h.Format, newText); err != nil {
		return path, old, "", err
	}
	return path, old, newText, nil
}

// RegisterResult is setup's harness step tally.
type RegisterResult struct {
	Written      int
	Names        []string
	Refused      int
	Mismatched   int
	FoundAny     bool
	Skipped      []string
	AlreadyWired int
}

// SetupRegister writes the dia entry into every proved harness found here.
// An entry naming another checkout is counted, not rewritten: only
// --replace repoints it. Unproved shapes are never written automatically,
// but one already holding the right entry counts as wired.
func SetupRegister(c Config, dry, replace bool) RegisterResult {
	c = c.withDefaults()
	var found []Harness
	for _, h := range Harnesses(c) {
		if _, ok := Find(c, h); ok {
			found = append(found, h)
		}
	}
	if len(found) == 0 {
		say(c, 3, "harness       none found on this machine - add one by hand, `register --list` shows the shapes")
		return RegisterResult{}
	}
	res := RegisterResult{FoundAny: true}
	for _, h := range found {
		if h.Key == "hermes" || h.Key == "devin" || h.Key == "goose" ||
			h.Format == "cli" || h.Format == "none" || h.Format == "yaml" {
			continue
		}
		path, _ := Find(c, h)
		var entry map[string]any
		if path != "" {
			entry = entryAt(path, h.Format, h.Parent)
		}
		if !h.Proved {
			if entry != nil && pointsHere(c, entry) {
				res.AlreadyWired++
				res.Names = append(res.Names, h.Key+" (already, unproved shape)")
				continue
			}
			res.Skipped = append(res.Skipped, h.Key)
			fmt.Fprintf(c.Out, "              %s: shape unproved (%s), so nothing was written for it\n",
				h.Key, orNotRunYet(h.Note))
			fmt.Fprintf(c.Out, "              to write it anyway: %s register --write %s --force-unproved\n", c.Binary, h.Key)
			continue
		}
		if entry != nil && pointsHere(c, entry) {
			res.AlreadyWired++
			res.Names = append(res.Names, h.Key+" (already)")
			continue
		}
		if entry == nil && path != "" {
			if stray := diaEntryAnywhere(path, h.Format); stray != nil {
				fmt.Fprintf(c.Out, "              %s: a `dia` entry sits where this harness does not read it; "+
					"writing the one it does read, and not duplicating the stray one\n", h.Key)
			} else if Already(path, nil) {
				res.Refused++
				res.Names = append(res.Names, h.Key+" (refused)")
				fmt.Fprintf(c.Out, "              %s: refusing: it already holds a dia entry that cannot be read, "+
					"and a second one would duplicate it; nothing was written.\n", h.Key)
				continue
			}
		}
		if entry != nil && !replace {
			other := otherPath(entry)
			res.Mismatched++
			res.Names = append(res.Names, fmt.Sprintf("%s (already, but it points at %s)", h.Key, other))
			fmt.Fprintf(c.Out, "              %s: already registered, but it points at %s\n", h.Key, other)
			fmt.Fprintf(c.Out, "              to point it here instead: %s setup --replace\n", c.Binary)
			continue
		}
		if dry {
			verb := "write"
			if entry != nil {
				verb = "repoint"
			}
			res.Names = append(res.Names, fmt.Sprintf("%s (would %s)", h.Key, verb))
			continue
		}
		var p, old, newText string
		var err error
		if entry != nil {
			p, old, newText, err = setupReplace(c, h)
		} else {
			p, old, newText, err = setupPlan(c, h)
		}
		if err != nil {
			res.Refused++
			res.Names = append(res.Names, h.Key+" (refused)")
			fmt.Fprintf(c.Out, "              %s: %s\n", h.Key, err)
			continue
		}
		if old != newText {
			if _, werr := WriteWithBackup(c, p, newText); werr != nil {
				res.Refused++
				res.Names = append(res.Names, h.Key+" (refused)")
				fmt.Fprintf(c.Out, "              %s: %s\n", h.Key, werr)
				continue
			}
			res.Written++
			if entry != nil {
				res.Names = append(res.Names, h.Key+" (repointed)")
			} else {
				res.Names = append(res.Names, h.Key)
			}
		}
	}
	names := "nothing to change"
	if len(res.Names) > 0 {
		names = strings.Join(res.Names, ", ")
	}
	say(c, 3, "harness       "+names)
	return res
}

func orNotRunYet(note string) string {
	if note == "" {
		return "not run yet"
	}
	return note
}

func bridgeState(c Config, dry bool) {
	if dry {
		say(c, 4, "bridge        would report health")
		return
	}
	health, err := fetchHealth(c)
	if err != nil {
		say(c, 4, fmt.Sprintf("bridge        not running yet (it starts on first tool call, or: %s bridge serve)", c.Binary))
		return
	}
	when := "no poll since start"
	if ago, ok := numField(health, "last_poll_seconds_ago"); ok {
		when = fmt.Sprintf("last poll %.0fs ago", ago)
	}
	state := "polling"
	if pollers, _ := numField(health, "pollers"); pollers == 0 {
		state = fmt.Sprintf("parked (%s)", when)
	}
	say(c, 4, fmt.Sprintf("bridge        up, extension %s", state))
}

func humanStep(c Config) {
	ext := c.Root + string(os.PathSeparator) + "extension"
	fmt.Fprintln(c.Out)
	fmt.Fprintln(c.Out, "Done. Two things are yours to do, because a script cannot click inside an app:")
	fmt.Fprintln(c.Out)
	fmt.Fprintf(c.Out, "  1. Open your browser's extensions page (chrome://extensions), turn on Developer mode,\n")
	fmt.Fprintf(c.Out, "     click Load unpacked, and choose:  %s\n", ext)
	fmt.Fprintf(c.Out, "  2. Say `dia_status` (or `%s register --doctor`) in a new agent session.\n", c.Binary)
	fmt.Fprintln(c.Out)
	fmt.Fprintln(c.Out, "If you made the token just now and the extension was already loaded, press Reload on its card.")
}

const setupUsage = `usage: setup [--check] [--replace]`

// SetupMain is the setup CLI: every scriptable step, then the one click
// that is left. Exit 0 when every config is correct, 1 when hands are
// needed (a refusal, a moved entry, a missing binary or token failure).
func SetupMain(args []string, c Config) int {
	c = c.withDefaults()
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(c.Err)
	check := fs.Bool("check", false, "say what would happen; change nothing")
	replace := fs.Bool("replace", false, "repoint a dia entry that names another checkout (never done without this)")
	fs.Usage = func() { fmt.Fprintln(c.Out, setupUsage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fmt.Fprintf(c.Out, "repo %s\nbinary under test %s\n\n", c.Root, c.Binary)
	if !binaryStep(c, *check) {
		return 1
	}
	if !TokenStep(c, *check) {
		return 1
	}
	res := SetupRegister(c, *check, *replace)
	bridgeState(c, *check)
	if !res.FoundAny {
		fmt.Fprintln(c.Out, "\nRESULT: nothing wired - this machine has no harness config, so no entry was written; "+
			"`"+c.Binary+" register --list` shows the shapes, add one and run this again")
		return 0
	}
	would := 0
	for _, n := range res.Names {
		if strings.HasSuffix(n, "(would write)") || strings.HasSuffix(n, "(would repoint)") {
			would++
		}
	}
	wired := res.Written + res.AlreadyWired + would
	if len(res.Skipped) > 0 && wired == 0 && res.Refused == 0 && res.Mismatched == 0 {
		fate := "was wired"
		if *check {
			fate = "would be written"
		}
		fmt.Fprintf(c.Out, "\nRESULT: 0 written - the harness(es) here (%s) were found, but their "+
			"shape is unproved, so nothing %s\n", strings.Join(res.Skipped, ", "), fate)
		fmt.Fprintf(c.Out, "        write one anyway: %s register --write %s --force-unproved\n", c.Binary, res.Skipped[0])
		return 0
	}
	if res.Refused == 0 && res.Mismatched == 0 {
		humanStep(c)
	}
	if res.Refused > 0 {
		fmt.Fprintf(c.Out, "\nRESULT: %d written, %d refused and left untouched (see above)\n", res.Written, res.Refused)
	}
	if res.Mismatched > 0 {
		prefix := ""
		if res.Refused == 0 {
			prefix = "\n"
		}
		fmt.Fprintf(c.Out, "%sRESULT: %d written, %d already registered at another path "+
			"- repoint with: %s setup --replace\n", prefix, res.Written, res.Mismatched, c.Binary)
	}
	if res.Refused > 0 || res.Mismatched > 0 {
		return 1
	}
	result := fmt.Sprintf("ok, %d harness entry(ies) written", res.Written)
	if *check {
		result = "checked only, nothing changed"
	}
	fmt.Fprintf(c.Out, "\nRESULT: %s\n", result)
	return 0
}

// RunSetup is the cmd/handcium entry point for `setup`.
func RunSetup(args []string) int { return SetupMain(args, Config{}) }
