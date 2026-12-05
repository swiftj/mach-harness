package baseline

import (
	"strings"
)

// readTOML reads the part of TOML the baseline needs from a manifest: tables ([a.b]), keys with string, array and inline
// table values, arrays across lines. Anything else (numbers, dates, arrays of tables) is kept as its raw text or left
// out. A file it cannot read gives what it read so far: the baseline lists the file either way. 0.38.1 used tomllib
// where the Python had it.
func readTOML(text string) map[string]any {
	root := map[string]any{}
	table := root
	p := &tomlParser{s: text}
	for p.skipBlankLines(); !p.done(); p.skipBlankLines() {
		switch {
		case p.peek() == '[' && p.peekAt(1) == '[':
			p.skipLine() // an array of tables: not read
			table = map[string]any{}
		case p.peek() == '[':
			p.i++
			keys := p.keyPath(']')
			p.i++
			p.skipLine()
			table = descend(root, keys)
		default:
			keys := p.keyPath('=')
			if p.done() || p.peek() != '=' || len(keys) == 0 {
				p.skipLine()
				continue
			}
			p.i++
			value, ok := p.value()
			if !ok {
				p.skipLine()
				continue
			}
			t := descend(table, keys[:len(keys)-1])
			t[keys[len(keys)-1]] = value
			p.skipLine()
		}
	}
	return root
}

func descend(t map[string]any, keys []string) map[string]any {
	for _, k := range keys {
		next, ok := t[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			t[k] = next
		}
		t = next
	}
	return t
}

type tomlParser struct {
	s string
	i int
}

func (p *tomlParser) done() bool { return p.i >= len(p.s) }
func (p *tomlParser) peek() byte { return p.peekAt(0) }
func (p *tomlParser) peekAt(n int) byte {
	if p.i+n < len(p.s) {
		return p.s[p.i+n]
	}
	return 0
}

func (p *tomlParser) skipSpace() {
	for !p.done() && (p.peek() == ' ' || p.peek() == '\t') {
		p.i++
	}
}

// skipWhite skips spaces, new lines and comments (inside arrays).
func (p *tomlParser) skipWhite() {
	for !p.done() {
		switch p.peek() {
		case ' ', '\t', '\n', '\r':
			p.i++
		case '#':
			p.skipLine()
		default:
			return
		}
	}
}

func (p *tomlParser) skipLine() {
	for !p.done() && p.peek() != '\n' {
		p.i++
	}
	if !p.done() {
		p.i++
	}
}

func (p *tomlParser) skipBlankLines() {
	for !p.done() {
		p.skipSpace()
		if p.done() {
			return
		}
		if c := p.peek(); c == '\n' || c == '\r' || c == '#' {
			p.skipLine()
			continue
		}
		return
	}
}

// keyPath reads dotted keys up to stop (not consumed).
func (p *tomlParser) keyPath(stop byte) []string {
	var keys []string
	for {
		p.skipSpace()
		if p.done() || p.peek() == stop || p.peek() == '\n' {
			return keys
		}
		var k string
		switch p.peek() {
		case '"', '\'':
			s, ok := p.str()
			if !ok {
				return nil
			}
			k = s
		default:
			start := p.i
			for !p.done() && !strings.ContainsRune(" \t.=]\n", rune(p.peek())) {
				p.i++
			}
			k = p.s[start:p.i]
		}
		keys = append(keys, k)
		p.skipSpace()
		if p.peek() == '.' {
			p.i++
		}
	}
}

func (p *tomlParser) str() (string, bool) {
	quote := p.peek()
	if strings.HasPrefix(p.s[p.i:], strings.Repeat(string(quote), 3)) {
		p.i += 3
		end := strings.Index(p.s[p.i:], strings.Repeat(string(quote), 3))
		if end < 0 {
			return "", false
		}
		s := strings.TrimPrefix(p.s[p.i:p.i+end], "\n")
		p.i += end + 3
		return s, true
	}
	p.i++
	var b strings.Builder
	for !p.done() {
		c := p.peek()
		switch {
		case c == quote:
			p.i++
			return b.String(), true
		case c == '\n':
			return "", false
		case c == '\\' && quote == '"' && p.i+1 < len(p.s):
			p.i++
			switch e := p.peek(); e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(e)
			}
			p.i++
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", false
}

func (p *tomlParser) value() (any, bool) {
	p.skipSpace()
	switch p.peek() {
	case '"', '\'':
		return p.str()
	case '[':
		p.i++
		var items []any
		for {
			p.skipWhite()
			if p.done() {
				return nil, false
			}
			if p.peek() == ']' {
				p.i++
				return items, true
			}
			v, ok := p.value()
			if !ok {
				return nil, false
			}
			items = append(items, v)
			p.skipWhite()
			if p.peek() == ',' {
				p.i++
			}
		}
	case '{':
		p.i++
		t := map[string]any{}
		for {
			p.skipSpace()
			if p.done() || p.peek() == '\n' {
				return nil, false
			}
			if p.peek() == '}' {
				p.i++
				return t, true
			}
			keys := p.keyPath('=')
			if p.peek() != '=' || len(keys) == 0 {
				return nil, false
			}
			p.i++
			v, ok := p.value()
			if !ok {
				return nil, false
			}
			descend(t, keys[:len(keys)-1])[keys[len(keys)-1]] = v
			p.skipSpace()
			if p.peek() == ',' {
				p.i++
			}
		}
	}
	start := p.i
	for !p.done() && !strings.ContainsRune(",]}\n#", rune(p.peek())) {
		p.i++
	}
	raw := strings.TrimSpace(p.s[start:p.i])
	return raw, raw != ""
}
