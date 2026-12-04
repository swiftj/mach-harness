package build

// Reading Python source without Python, for tests_in (build.py "the setup command"): Python's tokenizer, enough of it to
// tell whether ast.parse would accept a test file and to read every statement in it. This file is the tokenizer;
// pysource_parse.go is the parser, and pysource_tests.go is tests_in itself.

import (
	"errors"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// errPySyntax is a SyntaxError (or the ValueError of a null byte): ast.parse refuses the source.
var errPySyntax = errors.New("SyntaxError")

type pyTokKind int

const (
	ptName pyTokKind = iota
	ptNumber
	ptString
	ptOp
	ptNewline
	ptIndent
	ptDedent
	ptEnd
)

// pyTok is one token. For a string, str holds its reading; for a number, num its value.
type pyTok struct {
	kind pyTokKind
	val  string
	str  *pyStrTok
	num  string // "i:<int>", "f:<float>" or "c:<imaginary>"
}

// pyStrTok is a string literal: its prefix letters and either its value (a plain or bytes literal) or its parts (an f- or
// t-string).
type pyStrTok struct {
	bytes, raw, fmt, tmpl, u bool
	value                    string
	parts                    []*pyNode // literal Const parts and FormattedValue / Interpolation nodes
}

type pyTokenizer struct {
	src     []rune
	pos     int
	toks    []pyTok
	indents []int
	alts    []int
	parens  []rune
	lineHas bool // the logical line has a token
}

// pyTokenize is Python's tokenizer on source text: the tokens, or errPySyntax.
func pyTokenize(source string) (toks []pyTok, err error) {
	if strings.ContainsRune(source, 0) {
		return nil, errPySyntax // "source code string cannot contain null bytes" (a ValueError ast.parse's callers catch alike)
	}
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	t := &pyTokenizer{src: []rune(source), indents: []int{0}, alts: []int{0}}
	defer func() {
		if r := recover(); r != nil {
			if r == errPySyntax {
				toks, err = nil, errPySyntax
				return
			}
			panic(r)
		}
	}()
	t.run()
	return t.toks, nil
}

func pyFail() { panic(errPySyntax) }

func (t *pyTokenizer) at(i int) rune {
	if i < len(t.src) {
		return t.src[i]
	}
	return -1
}

func (t *pyTokenizer) emit(tok pyTok) {
	t.toks = append(t.toks, tok)
	t.lineHas = true
}

func (t *pyTokenizer) run() {
	atLineStart := true
	for {
		if atLineStart && len(t.parens) == 0 {
			atLineStart = false
			if t.indentation() {
				atLineStart = true
				continue // a blank or comment-only line
			}
		}
		for c := t.at(t.pos); c == ' ' || c == '\t' || c == '\f'; c = t.at(t.pos) {
			t.pos++
		}
		c := t.at(t.pos)
		switch {
		case c == -1:
			t.finish()
			return
		case c == '#':
			for t.at(t.pos) != '\n' && t.at(t.pos) != -1 {
				t.pos++
			}
		case c == '\n':
			t.pos++
			if len(t.parens) == 0 {
				if t.lineHas {
					t.toks = append(t.toks, pyTok{kind: ptNewline})
					t.lineHas = false
				}
				atLineStart = true
			}
		case c == '\\':
			if t.at(t.pos+1) != '\n' {
				pyFail() // "unexpected character after line continuation character"
			}
			t.pos += 2
			if t.at(t.pos) == -1 {
				pyFail() // "unexpected EOF while parsing"
			}
		case isPyIdentStart(c):
			start := t.pos
			for isPyIdentChar(t.at(t.pos)) {
				t.pos++
			}
			word := string(t.src[start:t.pos])
			if q := t.at(t.pos); (q == '"' || q == '\'') && isPyStringPrefix(word) {
				t.stringToken(strings.ToLower(word))
				continue
			}
			t.emit(pyTok{kind: ptName, val: word})
		case c >= '0' && c <= '9' || c == '.' && t.at(t.pos+1) >= '0' && t.at(t.pos+1) <= '9':
			t.number()
		case c == '"' || c == '\'':
			t.stringToken("")
		default:
			t.operator()
		}
	}
}

// indentation reads a line's leading white space at the start of a logical line: true when the line is blank (or only a
// comment), which makes no tokens; else the INDENT or DEDENT tokens it makes.
func (t *pyTokenizer) indentation() bool {
	col, alt := 0, 0
	for {
		switch t.at(t.pos) {
		case ' ':
			col++
			alt++
		case '\t':
			col = (col/8 + 1) * 8
			alt++
		case '\f':
			col, alt = 0, 0
		default:
			goto measured
		}
		t.pos++
	}
measured:
	switch c := t.at(t.pos); c {
	case '#':
		for t.at(t.pos) != '\n' && t.at(t.pos) != -1 {
			t.pos++
		}
		if t.at(t.pos) == '\n' {
			t.pos++
		}
		return t.at(t.pos-1) == '\n'
	case '\n':
		t.pos++
		return true
	case -1:
		return false
	case '\\':
		// a continuation line's own indentation does not count; Python reads the line as if joined
		return false
	}
	top := t.indents[len(t.indents)-1]
	switch {
	case col > top:
		if alt <= t.alts[len(t.alts)-1] {
			pyFail() // TabError: inconsistent use of tabs and spaces
		}
		if len(t.indents) >= 100 {
			pyFail() // "too many levels of indentation"
		}
		t.indents = append(t.indents, col)
		t.alts = append(t.alts, alt)
		t.toks = append(t.toks, pyTok{kind: ptIndent})
	case col < top:
		for len(t.indents) > 1 && col < t.indents[len(t.indents)-1] {
			t.indents = t.indents[:len(t.indents)-1]
			t.alts = t.alts[:len(t.alts)-1]
			t.toks = append(t.toks, pyTok{kind: ptDedent})
		}
		if col != t.indents[len(t.indents)-1] || alt != t.alts[len(t.alts)-1] {
			pyFail() // "unindent does not match any outer indentation level"
		}
	default:
		if alt != t.alts[len(t.alts)-1] {
			pyFail()
		}
	}
	return false
}

func (t *pyTokenizer) finish() {
	if len(t.parens) > 0 {
		pyFail() // "'(' was never closed"
	}
	if t.lineHas {
		t.toks = append(t.toks, pyTok{kind: ptNewline})
	}
	for len(t.indents) > 1 {
		t.indents = t.indents[:len(t.indents)-1]
		t.toks = append(t.toks, pyTok{kind: ptDedent})
	}
	t.toks = append(t.toks, pyTok{kind: ptEnd})
}

var pyOperators = []string{"**=", "//=", ">>=", "<<=", "...", "->", ":=", "**", "//", "<<", ">>", "<=", ">=", "==", "!=",
	"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "@=", "+", "-", "*", "/", "%", "@", "&", "|", "^", "~", "<", ">", "(",
	")", "[", "]", "{", "}", ",", ":", ";", ".", "="}

func (t *pyTokenizer) operator() {
	for _, op := range pyOperators {
		if t.hasPrefix(op) {
			t.pos += len(op)
			switch op {
			case "(", "[", "{":
				if len(t.parens) >= 200 {
					pyFail() // "too many nested parentheses"
				}
				t.parens = append(t.parens, rune(op[0]))
			case ")", "]", "}":
				open := map[string]rune{")": '(', "]": '[', "}": '{'}[op]
				if len(t.parens) == 0 || t.parens[len(t.parens)-1] != open {
					pyFail() // "unmatched ')'" / "closing parenthesis ... does not match"
				}
				t.parens = t.parens[:len(t.parens)-1]
			}
			t.emit(pyTok{kind: ptOp, val: op})
			return
		}
	}
	pyFail() // "invalid character" ($, ?, !, `, a non-ASCII symbol)
}

func (t *pyTokenizer) hasPrefix(s string) bool {
	for i, r := range s {
		if t.at(t.pos+i) != r {
			return false
		}
	}
	return true
}

// isPyIdentStart and isPyIdentChar are Python's XID_Start and XID_Continue (with "_"), as near as Go's tables give them.
func isPyIdentStart(c rune) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c > 127 && (unicode.IsLetter(c) || unicode.Is(unicode.Nl, c) || unicode.Is(unicode.Other_ID_Start, c))
}

func isPyIdentChar(c rune) bool {
	return isPyIdentStart(c) || c >= '0' && c <= '9' ||
		c > 127 && (unicode.In(c, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc) || unicode.Is(unicode.Other_ID_Continue, c))
}

func isPyStringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "r", "u", "b", "f", "t", "br", "rb", "fr", "rf", "tr", "rt":
		return true
	}
	return false
}

// number reads a numeric literal: its value as "i:", "f:" or "c:" and the canonical decimal of it.
func (t *pyTokenizer) number() {
	start := t.pos
	digits := func(ok func(rune) bool) string {
		var b strings.Builder
		if !ok(t.at(t.pos)) {
			pyFail()
		}
		for {
			c := t.at(t.pos)
			if ok(c) {
				b.WriteRune(c)
				t.pos++
				continue
			}
			if c == '_' && ok(t.at(t.pos+1)) {
				t.pos++
				continue
			}
			return b.String()
		}
	}
	dec := func(c rune) bool { return c >= '0' && c <= '9' }
	var value string
	if t.at(t.pos) == '0' && strings.ContainsRune("xXoObB", t.at(t.pos+1)) {
		base := map[rune]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[t.at(t.pos+1)]
		t.pos += 2
		if t.at(t.pos) == '_' {
			t.pos++
		}
		text := digits(func(c rune) bool {
			switch base {
			case 16:
				return dec(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
			case 8:
				return c >= '0' && c <= '7'
			}
			return c == '0' || c == '1'
		})
		n, _ := new(big.Int).SetString(text, base)
		value = "i:" + n.String()
	} else {
		var intPart, frac, exp string
		isFloat := false
		if t.at(t.pos) != '.' {
			intPart = digits(dec)
		}
		if t.at(t.pos) == '.' {
			isFloat = true
			t.pos++
			if dec(t.at(t.pos)) {
				frac = digits(dec)
			}
		}
		if c := t.at(t.pos); c == 'e' || c == 'E' {
			save := t.pos
			t.pos++
			sign := ""
			if c := t.at(t.pos); c == '+' || c == '-' {
				sign = string(c)
				t.pos++
			}
			if dec(t.at(t.pos)) {
				exp = sign + digits(dec)
				isFloat = true
			} else {
				t.pos = save
			}
		}
		imag := false
		if c := t.at(t.pos); c == 'j' || c == 'J' {
			imag = true
			t.pos++
		}
		if !isFloat && !imag && len(intPart) > 1 && intPart[0] == '0' && strings.Trim(intPart, "0") != "" {
			pyFail() // "leading zeros in decimal integer literals are not permitted"
		}
		switch {
		case isFloat || imag:
			text := intPart
			if text == "" {
				text = "0"
			}
			if frac != "" {
				text += "." + frac
			}
			if exp != "" {
				text += "e" + exp
			}
			f, _ := strconv.ParseFloat(text, 64)
			kind := "f:"
			if imag {
				kind = "c:"
			}
			value = kind + strconv.FormatFloat(f, 'g', -1, 64)
		default:
			n, _ := new(big.Int).SetString(intPart, 10)
			value = "i:" + n.String()
		}
	}
	// A number may run straight into a keyword (1if x else y) with only a warning; into any other name it is an error.
	if c := t.at(t.pos); isPyIdentChar(c) {
		rest := t.pos
		for isPyIdentChar(t.at(rest)) {
			rest++
		}
		word := string(t.src[t.pos:rest])
		ok := false
		for _, kw := range []string{"and", "else", "for", "if", "in", "is", "not", "or"} {
			if strings.HasPrefix(word, kw) {
				ok = true
			}
		}
		if !ok {
			pyFail() // "invalid decimal literal"
		}
	}
	t.emit(pyTok{kind: ptNumber, val: string(t.src[start:t.pos]), num: value})
}

// stringToken reads a string literal whose prefix (lower case) was just read; t.pos is at its opening quote.
func (t *pyTokenizer) stringToken(prefix string) {
	s := &pyStrTok{bytes: strings.ContainsRune(prefix, 'b'), raw: strings.ContainsRune(prefix, 'r'),
		fmt: strings.ContainsRune(prefix, 'f'), tmpl: strings.ContainsRune(prefix, 't'), u: prefix == "u"}
	quote := t.at(t.pos)
	triple := t.at(t.pos+1) == quote && t.at(t.pos+2) == quote
	if triple {
		t.pos += 3
	} else {
		t.pos++
	}
	closes := func() bool {
		if t.at(t.pos) != quote {
			return false
		}
		if !triple {
			t.pos++
			return true
		}
		if t.at(t.pos+1) == quote && t.at(t.pos+2) == quote {
			t.pos += 3
			return true
		}
		return false
	}
	if s.fmt || s.tmpl {
		s.parts = t.fstringBody(s, quote, triple, closes, 0)
		t.emit(pyTok{kind: ptString, str: s})
		return
	}
	var body []rune
	for {
		c := t.at(t.pos)
		switch {
		case c == -1:
			pyFail() // "unterminated string literal"
		case c == '\n' && !triple:
			pyFail()
		case c == '\\':
			body = append(body, c)
			t.pos++
			if t.at(t.pos) == -1 {
				pyFail()
			}
			body = append(body, t.at(t.pos))
			t.pos++
			continue
		case closes():
			s.value = pyDecodeLiteral(string(body), s.bytes, s.raw)
			t.emit(pyTok{kind: ptString, str: s})
			return
		}
		body = append(body, c)
		t.pos++
	}
}

// fstringBody reads an f- or t-string's body (or, at depth > 0, a format spec, which ends at its '}'): literal text and
// replacement fields, each field's expression read and parsed as Python does.
func (t *pyTokenizer) fstringBody(s *pyStrTok, quote rune, triple bool, closes func() bool, depth int) []*pyNode {
	var parts []*pyNode
	var lit []rune
	flush := func() {
		if len(lit) > 0 {
			parts = append(parts, &pyNode{kind: "Const", s: "s:" + pyDecodeLiteral(string(lit), false, s.raw)})
			lit = nil
		}
	}
	for {
		c := t.at(t.pos)
		switch {
		case c == -1:
			pyFail()
		case c == '\n' && !triple && depth == 0:
			pyFail()
		case depth == 0 && closes():
			flush()
			return parts
		case depth > 0 && c == quote && (!triple || t.at(t.pos+1) == quote && t.at(t.pos+2) == quote):
			pyFail() // the string ends inside a format spec: "expecting '}'"
		case c == '\\' && !s.raw:
			lit = append(lit, c)
			t.pos++
			if t.at(t.pos) == -1 {
				pyFail()
			}
			if n := t.at(t.pos); n == 'N' && t.at(t.pos+1) == '{' { // \N{NAME}: the braces are the escape's
				for t.at(t.pos) != '}' && t.at(t.pos) != -1 {
					lit = append(lit, t.at(t.pos))
					t.pos++
				}
			}
			lit = append(lit, t.at(t.pos))
			t.pos++
		case c == '\\' && s.raw && (t.at(t.pos+1) == quote || t.at(t.pos+1) == '\\'):
			lit = append(lit, c, t.at(t.pos+1)) // in a raw string the backslash stays, and keeps the quote from ending it
			t.pos += 2
		case c == '{' && t.at(t.pos+1) == '{' && depth == 0:
			lit = append(lit, '{')
			t.pos += 2
		case c == '}' && t.at(t.pos+1) == '}' && depth == 0:
			lit = append(lit, '}')
			t.pos += 2
		case c == '}':
			if depth > 0 {
				t.pos++
				flush()
				return parts
			}
			pyFail() // "single '}' is not allowed"
		case c == '{':
			t.pos++
			flush()
			parts = append(parts, t.fstringField(s, quote, triple, closes, depth)...)
		default:
			lit = append(lit, c)
			t.pos++
		}
	}
}

// fstringField reads one replacement field after its '{': the expression, an optional '=', '!conversion' and ':spec',
// and the closing '}'.
func (t *pyTokenizer) fstringField(s *pyStrTok, quote rune, triple bool, closes func() bool, depth int) []*pyNode {
	start := t.pos
	nest := 0
	end := -1
	debug := false
	for end < 0 {
		c := t.at(t.pos)
		switch {
		case c == -1:
			pyFail()
		case c == '"' || c == '\'':
			// a string inside the expression (any quote, the enclosing one too since Python 3.12)
			t.skipNestedString()
			continue
		case c == '#':
			pyFail() // a comment cannot end inside a replacement field on one line
		case strings.ContainsRune("([{", c):
			nest++
		case strings.ContainsRune(")]", c):
			nest--
		case c == '}' && nest > 0:
			nest--
		case nest == 0 && (c == '=' || c == '!' || c == '<' || c == '>') && t.at(t.pos+1) == '=':
			t.pos += 2
			continue
		case nest == 0 && c == '=':
			debug = true
			end = t.pos
			continue
		case nest == 0 && (c == '}' || c == '!' || c == ':'):
			end = t.pos
			continue
		}
		t.pos++
	}
	exprText := string(t.src[start:end])
	if strings.TrimSpace(exprText) == "" {
		pyFail() // "f-string: valid expression required before '}'"
	}
	value := pyParseFieldExpression(exprText)
	var parts []*pyNode
	if debug {
		t.pos++ // the '='
		for c := t.at(t.pos); c == ' ' || c == '\t' || c == '\n' || c == '\f'; c = t.at(t.pos) {
			t.pos++
		}
		parts = append(parts, &pyNode{kind: "Const", s: "s:" + string(t.src[start:t.pos])})
	}
	conversion := "-1"
	if t.at(t.pos) == '!' {
		t.pos++
		name := t.at(t.pos)
		if name != 's' && name != 'r' && name != 'a' || isPyIdentChar(t.at(t.pos+1)) {
			pyFail() // "f-string: invalid conversion character"
		}
		conversion = strconv.Itoa(int(name))
		t.pos++
	}
	var spec *pyNode
	if t.at(t.pos) == ':' {
		t.pos++
		specParts := t.fstringBody(s, quote, triple, closes, depth+1)
		spec = &pyNode{kind: "JoinedStr", kids: specParts}
		if t.at(t.pos-1) != '}' {
			pyFail()
		}
	} else {
		if t.at(t.pos) != '}' {
			pyFail() // "f-string: expecting '}'"
		}
		t.pos++
	}
	if debug && conversion == "-1" && spec == nil {
		conversion = strconv.Itoa('r')
	}
	kind := "FormattedValue"
	if s.tmpl {
		kind = "Interpolation"
	}
	field := &pyNode{kind: kind, s: conversion, kids: []*pyNode{value, spec}}
	if s.tmpl {
		field.s = conversion + "|" + strings.TrimSpace(exprText) // a t-string keeps the expression's text
	}
	return append(parts, field)
}

// skipNestedString steps over a string literal inside a replacement field (its prefix letters were read as part of
// the expression's text already).
func (t *pyTokenizer) skipNestedString() {
	quote := t.at(t.pos)
	triple := t.at(t.pos+1) == quote && t.at(t.pos+2) == quote
	if triple {
		t.pos += 3
	} else {
		t.pos++
	}
	for {
		c := t.at(t.pos)
		switch {
		case c == -1:
			pyFail()
		case c == '\\':
			t.pos += 2
			continue
		case c == quote && (!triple || t.at(t.pos+1) == quote && t.at(t.pos+2) == quote):
			if triple {
				t.pos += 3
			} else {
				t.pos++
			}
			return
		case c == '\n' && !triple:
			pyFail()
		}
		t.pos++
	}
}

// pyDecodeLiteral is the value of a string literal's body: escapes read unless raw, as Python reads them. A bytes literal
// must be ASCII. (\N{name} is kept as written: Go has no table of Unicode names.)
func pyDecodeLiteral(body string, isBytes, raw bool) string {
	if isBytes {
		for _, r := range body {
			if r > 127 {
				pyFail() // "bytes can only contain ASCII literal characters"
			}
		}
	}
	if raw || !strings.ContainsRune(body, '\\') {
		return body
	}
	src := []rune(body)
	var b strings.Builder
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c != '\\' || i+1 >= len(src) {
			b.WriteRune(c)
			continue
		}
		i++
		e := src[i]
		switch e {
		case '\n':
		case '\\', '\'', '"':
			b.WriteRune(e)
		case 'a':
			b.WriteRune('\a')
		case 'b':
			b.WriteRune('\b')
		case 'f':
			b.WriteRune('\f')
		case 'n':
			b.WriteRune('\n')
		case 'r':
			b.WriteRune('\r')
		case 't':
			b.WriteRune('\t')
		case 'v':
			b.WriteRune('\v')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			n := 0
			j := i
			for ; j < len(src) && j < i+3 && src[j] >= '0' && src[j] <= '7'; j++ {
				n = n*8 + int(src[j]-'0')
			}
			i = j - 1
			b.WriteRune(rune(n))
		case 'x':
			n, ok := pyHex(src, i+1, 2)
			if !ok {
				pyFail() // "truncated \xXX escape"
			}
			b.WriteRune(rune(n))
			i += 2
		case 'u', 'U':
			if isBytes {
				b.WriteRune('\\')
				b.WriteRune(e)
				continue
			}
			width := 4
			if e == 'U' {
				width = 8
			}
			n, ok := pyHex(src, i+1, width)
			if !ok || n > unicode.MaxRune {
				pyFail()
			}
			b.WriteRune(rune(n))
			i += width
		case 'N':
			if isBytes {
				b.WriteString(`\N`)
				continue
			}
			if i+1 >= len(src) || src[i+1] != '{' {
				pyFail()
			}
			j := i + 1
			for j < len(src) && src[j] != '}' {
				j++
			}
			if j >= len(src) || j == i+2 {
				pyFail()
			}
			b.WriteString(`\N` + string(src[i+1:j+1]))
			i = j
		default:
			b.WriteRune('\\')
			b.WriteRune(e)
		}
	}
	return b.String()
}

func pyHex(src []rune, at, width int) (int, bool) {
	if at+width > len(src) {
		return 0, false
	}
	n, err := strconv.ParseUint(string(src[at:at+width]), 16, 32)
	if err != nil {
		return 0, false
	}
	return int(n), true
}
