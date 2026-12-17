package setuptools

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// parseTOML is the smallest TOML reader that can check a harness config:
// headers, dotted keys, strings, numbers, bools, arrays and inline tables.
// The standard library has no TOML reader, and validate() must never write
// a file it cannot parse back.
func parseTOML(text string) (map[string]any, error) {
	p := &tomlParser{s: text}
	root := map[string]any{}
	current := root
	for {
		p.skipWSComments(true)
		if p.eof() {
			return root, nil
		}
		if p.peek() == '[' {
			var err error
			current, err = p.parseHeader(root)
			if err != nil {
				return nil, err
			}
			if err := p.expectLineEnd(); err != nil {
				return nil, err
			}
			continue
		}
		key, err := p.parseDottedKey()
		if err != nil {
			return nil, err
		}
		p.skipInlineWS()
		if err := p.expect('='); err != nil {
			return nil, err
		}
		p.skipInlineWS()
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		if err := assignTOML(current, key, val); err != nil {
			return nil, p.errAt(err.Error())
		}
		if err := p.expectLineEnd(); err != nil {
			return nil, err
		}
	}
}

type tomlParser struct {
	s   string
	pos int
}

func (p *tomlParser) eof() bool { return p.pos >= len(p.s) }

func (p *tomlParser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.s[p.pos]
}

func (p *tomlParser) errAt(msg string) error {
	return fmt.Errorf("toml: line %d: %s", 1+strings.Count(p.s[:min(p.pos, len(p.s))], "\n"), msg)
}

func (p *tomlParser) skipInlineWS() {
	for !p.eof() && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

// skipWSComments skips spaces, newlines and #-comments.
func (p *tomlParser) skipWSComments(newlines bool) {
	for !p.eof() {
		c := p.s[p.pos]
		if c == ' ' || c == '\t' || (newlines && (c == '\n' || c == '\r')) {
			p.pos++
			continue
		}
		if c == '#' {
			for !p.eof() && p.s[p.pos] != '\n' {
				p.pos++
			}
			continue
		}
		return
	}
}

func (p *tomlParser) expect(c byte) error {
	if p.eof() || p.s[p.pos] != c {
		return p.errAt(fmt.Sprintf("expected %q", string(c)))
	}
	p.pos++
	return nil
}

func (p *tomlParser) expectLineEnd() error {
	p.skipInlineWS()
	if p.eof() {
		return nil
	}
	if p.s[p.pos] == '#' {
		for !p.eof() && p.s[p.pos] != '\n' {
			p.pos++
		}
		return nil
	}
	if p.s[p.pos] == '\n' || p.s[p.pos] == '\r' {
		return nil
	}
	return p.errAt("unexpected trailing characters")
}

func (p *tomlParser) scanHeader() ([]string, bool, error) {
	if err := p.expect('['); err != nil {
		return nil, false, err
	}
	array := false
	if !p.eof() && p.s[p.pos] == '[' {
		array = true
		p.pos++
	}
	start := p.pos
	inBasic := false
	inLiteral := false
	escaped := false
	for !p.eof() {
		c := p.s[p.pos]
		if c == '\n' {
			return nil, false, p.errAt("unterminated table header")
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
		return nil, false, p.errAt("unterminated table header")
	}
	inner := p.s[start:p.pos]
	p.pos++ // ]
	if array {
		if err := p.expect(']'); err != nil {
			return nil, false, err
		}
	}
	sub := &tomlParser{s: inner}
	segs, err := sub.parseDottedKey()
	if err != nil {
		return nil, false, err
	}
	if !sub.eof() {
		sub.skipInlineWS()
		if !sub.eof() {
			return nil, false, p.errAt("bad table header")
		}
	}
	return segs, array, nil
}

func (p *tomlParser) parseHeader(root map[string]any) (map[string]any, error) {
	segs, array, err := p.scanHeader()
	if err != nil {
		return nil, err
	}
	if array {
		return navigateTOMLArray(root, segs)
	}
	return navigateTOML(root, segs)
}

func navigateTOML(root map[string]any, segs []string) (map[string]any, error) {
	node := root
	for _, seg := range segs {
		switch next := node[seg].(type) {
		case nil:
			m := map[string]any{}
			node[seg] = m
			node = m
		case map[string]any:
			node = next
		case []any:
			if len(next) > 0 {
				if m, ok := next[len(next)-1].(map[string]any); ok {
					node = m
					continue
				}
			}
			return nil, fmt.Errorf("toml: %q is not a table", seg)
		default:
			return nil, fmt.Errorf("toml: %q is not a table", seg)
		}
	}
	return node, nil
}

func navigateTOMLArray(root map[string]any, segs []string) (map[string]any, error) {
	if len(segs) == 0 {
		return nil, fmt.Errorf("toml: empty table array header")
	}
	parent, err := navigateTOML(root, segs[:len(segs)-1])
	if err != nil {
		return nil, err
	}
	last := segs[len(segs)-1]
	m := map[string]any{}
	switch existing := parent[last].(type) {
	case nil:
		parent[last] = []any{m}
	case []any:
		if len(existing) == 0 {
			return nil, fmt.Errorf("toml: %q is not a table array", last)
		}
		if _, ok := existing[len(existing)-1].(map[string]any); !ok {
			return nil, fmt.Errorf("toml: %q is not a table array", last)
		}
		parent[last] = append(existing, m)
	default:
		return nil, fmt.Errorf("toml: %q is not a table array", last)
	}
	return m, nil
}

func assignTOML(table map[string]any, key []string, val any) error {
	node := table
	for _, seg := range key[:len(key)-1] {
		switch next := node[seg].(type) {
		case map[string]any:
			node = next
		case nil:
			m := map[string]any{}
			node[seg] = m
			node = m
		default:
			return fmt.Errorf("%q is not a table", seg)
		}
	}
	last := key[len(key)-1]
	if _, dup := node[last]; dup {
		return fmt.Errorf("duplicate key %q", last)
	}
	node[last] = val
	return nil
}

func (p *tomlParser) parseDottedKey() ([]string, error) {
	var segs []string
	for {
		p.skipInlineWS()
		seg, err := p.parseKeySegment()
		if err != nil {
			return nil, err
		}
		segs = append(segs, seg)
		p.skipInlineWS()
		if !p.eof() && p.s[p.pos] == '.' {
			p.pos++
			continue
		}
		return segs, nil
	}
}

func (p *tomlParser) parseKeySegment() (string, error) {
	if p.eof() {
		return "", p.errAt("expected a key")
	}
	switch p.s[p.pos] {
	case '"':
		return p.parseBasicString()
	case '\'':
		return p.parseLiteralString()
	}
	start := p.pos
	for !p.eof() {
		c := p.s[p.pos]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			p.pos++
			continue
		}
		break
	}
	if p.pos == start {
		return "", p.errAt("expected a key")
	}
	return p.s[start:p.pos], nil
}

func (p *tomlParser) decodeBasicEscape(b *strings.Builder) error {
	if p.eof() {
		return p.errAt("unterminated string")
	}
	e := p.s[p.pos]
	p.pos++
	switch e {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case 'b':
		b.WriteByte('\b')
	case 'f':
		b.WriteByte('\f')
	case '"':
		b.WriteByte('"')
	case '\\':
		b.WriteByte('\\')
	case 'u', 'U':
		n := 4
		if e == 'U' {
			n = 8
		}
		if p.pos+n > len(p.s) {
			return p.errAt("bad unicode escape")
		}
		code, err := strconv.ParseInt(p.s[p.pos:p.pos+n], 16, 32)
		if err != nil {
			return p.errAt("bad unicode escape")
		}
		p.pos += n
		b.WriteRune(rune(code))
	default:
		b.WriteByte(e)
	}
	return nil
}

func (p *tomlParser) parseBasicString() (string, error) {
	p.pos++ // opening quote
	var b strings.Builder
	for !p.eof() {
		c := p.s[p.pos]
		p.pos++
		switch c {
		case '"':
			return b.String(), nil
		case '\\':
			if err := p.decodeBasicEscape(&b); err != nil {
				return "", err
			}
		case '\n':
			return "", p.errAt("newline in string")
		default:
			b.WriteByte(c)
		}
	}
	return "", p.errAt("unterminated string")
}

func (p *tomlParser) trimOpeningNewline() {
	if strings.HasPrefix(p.s[p.pos:], "\r\n") {
		p.pos += 2
	} else if !p.eof() && p.s[p.pos] == '\n' {
		p.pos++
	}
}

func (p *tomlParser) parseMultilineBasicString() (string, error) {
	p.pos += 3 // opening """
	p.trimOpeningNewline()
	var b strings.Builder
	for !p.eof() {
		c := p.s[p.pos]
		if c == '"' {
			q := 0
			for p.pos+q < len(p.s) && p.s[p.pos+q] == '"' {
				q++
			}
			if q < 3 {
				for range q {
					b.WriteByte('"')
				}
				p.pos += q
				continue
			}
			if q <= 5 {
				for range q - 3 {
					b.WriteByte('"')
				}
				p.pos += q
				return b.String(), nil
			}
			return "", p.errAt("invalid quotes in multiline string")
		}
		p.pos++
		if c == '\\' {
			if p.eof() {
				return "", p.errAt("unterminated string")
			}
			j := p.pos
			for j < len(p.s) && (p.s[j] == ' ' || p.s[j] == '\t') {
				j++
			}
			if j < len(p.s) && (p.s[j] == '\n' || (p.s[j] == '\r' && j+1 < len(p.s) && p.s[j+1] == '\n')) {
				p.pos = j
				for !p.eof() && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t' || p.s[p.pos] == '\r' || p.s[p.pos] == '\n') {
					p.pos++
				}
				continue
			}
			if err := p.decodeBasicEscape(&b); err != nil {
				return "", err
			}
			continue
		}
		b.WriteByte(c)
	}
	return "", p.errAt("unterminated string")
}

func (p *tomlParser) parseLiteralString() (string, error) {
	p.pos++ // opening quote
	start := p.pos
	for !p.eof() && p.s[p.pos] != '\'' {
		if p.s[p.pos] == '\n' {
			return "", p.errAt("newline in string")
		}
		p.pos++
	}
	if p.eof() {
		return "", p.errAt("unterminated string")
	}
	s := p.s[start:p.pos]
	p.pos++
	return s, nil
}

func (p *tomlParser) parseMultilineLiteralString() (string, error) {
	p.pos += 3 // opening '''
	p.trimOpeningNewline()
	var b strings.Builder
	for !p.eof() {
		if p.s[p.pos] == '\'' {
			q := 0
			for p.pos+q < len(p.s) && p.s[p.pos+q] == '\'' {
				q++
			}
			if q < 3 {
				for range q {
					b.WriteByte('\'')
				}
				p.pos += q
				continue
			}
			if q <= 5 {
				for range q - 3 {
					b.WriteByte('\'')
				}
				p.pos += q
				return b.String(), nil
			}
			return "", p.errAt("invalid quotes in multiline string")
		}
		b.WriteByte(p.s[p.pos])
		p.pos++
	}
	return "", p.errAt("unterminated string")
}

func (p *tomlParser) parseValue() (any, error) {
	if p.eof() {
		return nil, p.errAt("expected a value")
	}
	switch p.s[p.pos] {
	case '"':
		if strings.HasPrefix(p.s[p.pos:], `"""`) {
			return p.parseMultilineBasicString()
		}
		return p.parseBasicString()
	case '\'':
		if strings.HasPrefix(p.s[p.pos:], `'''`) {
			return p.parseMultilineLiteralString()
		}
		return p.parseLiteralString()
	case '[':
		return p.parseArray()
	case '{':
		return p.parseInlineTable()
	}
	start := p.pos
	for !p.eof() {
		c := p.s[p.pos]
		if c == '\n' || c == '\r' || c == ',' || c == ']' || c == '}' || c == '#' {
			break
		}
		p.pos++
	}
	tok := strings.TrimSpace(p.s[start:p.pos])
	if tok == "" {
		return nil, p.errAt("expected a value")
	}
	for _, r := range tok {
		if unicode.IsSpace(r) {
			return nil, p.errAt("bad value " + strconv.Quote(tok))
		}
	}
	switch tok {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	clean := strings.ReplaceAll(tok, "_", "")
	if i, err := strconv.ParseInt(clean, 0, 64); err == nil {
		return i, nil
	}
	if f, err := strconv.ParseFloat(clean, 64); err == nil {
		return f, nil
	}
	return tok, nil // dates and other bare tokens: kept as text
}

func (p *tomlParser) parseArray() (any, error) {
	p.pos++ // [
	out := []any{}
	for {
		p.skipWSComments(true)
		if p.eof() {
			return nil, p.errAt("unterminated array")
		}
		if p.s[p.pos] == ']' {
			p.pos++
			return out, nil
		}
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out = append(out, val)
		p.skipWSComments(true)
		if p.eof() {
			return nil, p.errAt("unterminated array")
		}
		if p.s[p.pos] == ',' {
			p.pos++
			continue
		}
		if p.s[p.pos] == ']' {
			p.pos++
			return out, nil
		}
		return nil, p.errAt("expected ',' or ']' in array")
	}
}

func (p *tomlParser) parseInlineTable() (any, error) {
	p.pos++ // {
	out := map[string]any{}
	for {
		p.skipWSComments(true)
		if p.eof() {
			return nil, p.errAt("unterminated inline table")
		}
		if p.s[p.pos] == '}' {
			p.pos++
			return out, nil
		}
		key, err := p.parseDottedKey()
		if err != nil {
			return nil, err
		}
		p.skipInlineWS()
		if err := p.expect('='); err != nil {
			return nil, err
		}
		p.skipInlineWS()
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		if err := assignTOML(out, key, val); err != nil {
			return nil, p.errAt(err.Error())
		}
		p.skipWSComments(true)
		if p.eof() {
			return nil, p.errAt("unterminated inline table")
		}
		if p.s[p.pos] == ',' {
			p.pos++
			continue
		}
		if p.s[p.pos] == '}' {
			p.pos++
			return out, nil
		}
		return nil, p.errAt("expected ',' or '}' in inline table")
	}
}
