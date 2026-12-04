package build

// Python's grammar (3.12 to 3.15), as a recursive-descent parser over pysource_tokens.go's tokens: it accepts what
// ast.parse accepts and builds a tree whose dump is equal for two pieces of code exactly when ast.dump's would be
// (parentheses, quoting, number spelling, comments, layout and line numbers make no difference; everything else does).

import (
	"strings"
)

// pyNode is one node of the tree: its kind (Python's node class), a scalar (a name, an operator, a constant), and its
// children in field order (nil for None; a "list" node for a list field).
type pyNode struct {
	kind   string
	s      string
	kids   []*pyNode
	parens bool // written inside parentheses (an annotated assignment's target is then not "simple")
}

func pyN(kind, s string, kids ...*pyNode) *pyNode { return &pyNode{kind: kind, s: s, kids: kids} }

func pyListN(items []*pyNode) *pyNode { return &pyNode{kind: "list", kids: items} }

// dump is the node's fingerprint, as ast.dump is.
func (n *pyNode) dump(b *strings.Builder) {
	if n == nil {
		b.WriteString("~")
		return
	}
	b.WriteString(n.kind)
	b.WriteByte('(')
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(n.s, `\`, `\\`), "|", `\|`))
	for _, kid := range n.kids {
		b.WriteByte('|')
		kid.dump(b)
	}
	b.WriteByte(')')
}

func (n *pyNode) Dump() string {
	var b strings.Builder
	n.dump(&b)
	return b.String()
}

var pyKeywords = map[string]bool{"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true,
	"async": true, "await": true, "break": true, "class": true, "continue": true, "def": true, "del": true, "elif": true,
	"else": true, "except": true, "finally": true, "for": true, "from": true, "global": true, "if": true, "import": true,
	"in": true, "is": true, "lambda": true, "nonlocal": true, "not": true, "or": true, "pass": true, "raise": true,
	"return": true, "try": true, "while": true, "with": true, "yield": true}

type pyParser struct {
	toks []pyTok
	pos  int
}

// pyParseModule is ast.parse(source).body: the module's statements, or errPySyntax.
func pyParseModule(source string) (body []*pyNode, err error) {
	toks, err := pyTokenize(source)
	if err != nil {
		return nil, err
	}
	p := &pyParser{toks: toks}
	defer func() {
		if r := recover(); r != nil {
			if r == errPySyntax {
				body, err = nil, errPySyntax
				return
			}
			panic(r)
		}
	}()
	for p.peek().kind != ptEnd {
		body = append(body, p.statement()...)
	}
	return body, nil
}

// pyParseFieldExpression parses an f-string replacement field's expression (Python reads it as `(<text>)`).
func pyParseFieldExpression(text string) *pyNode {
	toks, err := pyTokenize("(" + text + ")")
	if err != nil {
		pyFail()
	}
	p := &pyParser{toks: toks}
	p.expect("(")
	var value *pyNode
	if p.isName("yield") {
		value = p.yieldExpr()
	} else {
		value = p.starExpressions(false)
	}
	p.expect(")")
	if p.peek().kind == ptNewline {
		p.pos++
	}
	if p.peek().kind != ptEnd {
		pyFail()
	}
	return value
}

// ---- tokens

func (p *pyParser) peek() pyTok { return p.toks[p.pos] }

func (p *pyParser) peekAt(n int) pyTok {
	if p.pos+n < len(p.toks) {
		return p.toks[p.pos+n]
	}
	return p.toks[len(p.toks)-1]
}

func (p *pyParser) next() pyTok {
	tok := p.toks[p.pos]
	if tok.kind != ptEnd {
		p.pos++
	}
	return tok
}

func (p *pyParser) isOp(op string) bool {
	tok := p.peek()
	return tok.kind == ptOp && tok.val == op
}

func (p *pyParser) isName(word string) bool {
	tok := p.peek()
	return tok.kind == ptName && tok.val == word
}

func (p *pyParser) accept(op string) bool {
	if p.isOp(op) {
		p.pos++
		return true
	}
	return false
}

func (p *pyParser) acceptName(word string) bool {
	if p.isName(word) {
		p.pos++
		return true
	}
	return false
}

func (p *pyParser) expect(op string) {
	if !p.accept(op) {
		pyFail()
	}
}

func (p *pyParser) expectName(word string) {
	if !p.acceptName(word) {
		pyFail()
	}
}

// name reads an identifier that is not a keyword.
func (p *pyParser) name() string {
	tok := p.peek()
	if tok.kind != ptName || pyKeywords[tok.val] {
		pyFail()
	}
	p.pos++
	return tok.val
}

func (p *pyParser) newline() {
	if p.peek().kind != ptNewline {
		pyFail()
	}
	p.pos++
}

// try runs f; when it fails the position is put back and ok is false (Python's grammar tries alternatives so).
func (p *pyParser) try(f func()) (ok bool) {
	save := p.pos
	defer func() {
		if r := recover(); r != nil {
			if r != errPySyntax {
				panic(r)
			}
			p.pos = save
			ok = false
		}
	}()
	f()
	return true
}

// ---- statements

func (p *pyParser) statement() []*pyNode {
	tok := p.peek()
	if tok.kind == ptOp && tok.val == "@" {
		return []*pyNode{p.decorated()}
	}
	if tok.kind == ptName {
		switch tok.val {
		case "if":
			return []*pyNode{p.ifStmt()}
		case "while":
			return []*pyNode{p.whileStmt()}
		case "for":
			return []*pyNode{p.forStmt(false)}
		case "try":
			return []*pyNode{p.tryStmt()}
		case "with":
			return []*pyNode{p.withStmt(false)}
		case "def":
			return []*pyNode{p.funcDef(nil, false)}
		case "class":
			return []*pyNode{p.classDef(nil)}
		case "async":
			p.pos++
			switch {
			case p.isName("def"):
				return []*pyNode{p.funcDef(nil, true)}
			case p.isName("for"):
				return []*pyNode{p.forStmt(true)}
			case p.isName("with"):
				return []*pyNode{p.withStmt(true)}
			}
			pyFail()
		case "match":
			var stmt *pyNode
			if p.try(func() { stmt = p.matchStmt() }) {
				return []*pyNode{stmt}
			}
		}
	}
	return p.simpleStatements()
}

func (p *pyParser) block() *pyNode {
	p.expect(":")
	if p.peek().kind == ptNewline {
		p.pos++
		if p.peek().kind != ptIndent {
			pyFail() // "expected an indented block"
		}
		p.pos++
		var body []*pyNode
		for p.peek().kind != ptDedent && p.peek().kind != ptEnd {
			body = append(body, p.statement()...)
		}
		p.pos++
		return pyListN(body)
	}
	return pyListN(p.simpleStatements())
}

func (p *pyParser) simpleStatements() []*pyNode {
	var out []*pyNode
	for {
		out = append(out, p.simpleStatement())
		if p.accept(";") {
			if p.peek().kind == ptNewline {
				break
			}
			continue
		}
		break
	}
	p.newline()
	return out
}

func (p *pyParser) simpleStatement() *pyNode {
	tok := p.peek()
	if tok.kind == ptName {
		switch tok.val {
		case "pass", "break", "continue":
			p.pos++
			return pyN(strings.ToUpper(tok.val[:1])+tok.val[1:], "")
		case "return":
			p.pos++
			var value *pyNode
			if !p.endOfSimple() {
				value = p.starExpressions(true)
			}
			return pyN("Return", "", value)
		case "raise":
			p.pos++
			var exc, cause *pyNode
			if !p.endOfSimple() {
				exc = p.expression()
				if p.acceptName("from") {
					cause = p.expression()
				}
			}
			return pyN("Raise", "", exc, cause)
		case "global", "nonlocal":
			p.pos++
			names := []string{p.name()}
			for p.accept(",") {
				names = append(names, p.name())
			}
			return pyN(strings.ToUpper(tok.val[:1])+tok.val[1:], strings.Join(names, ","))
		case "del":
			p.pos++
			var targets []*pyNode
			for {
				target := p.bitwiseOr()
				pyCheckTarget(target, "del")
				targets = append(targets, target)
				if !p.accept(",") || p.endOfSimple() {
					break
				}
			}
			return pyN("Delete", "", pyListN(targets))
		case "assert":
			p.pos++
			test := p.expression()
			var msg *pyNode
			if p.accept(",") {
				msg = p.expression()
			}
			return pyN("Assert", "", test, msg)
		case "import":
			p.pos++
			var names []*pyNode
			for {
				names = append(names, p.alias(true))
				if !p.accept(",") {
					break
				}
			}
			return pyN("Import", "", pyListN(names))
		case "from":
			return p.importFrom()
		case "type":
			if next := p.peekAt(1); next.kind == ptName && !pyKeywords[next.val] {
				if after := p.peekAt(2); after.kind == ptOp && (after.val == "=" || after.val == "[") {
					p.pos++
					name := pyN("Name", p.name())
					params := p.typeParams()
					p.expect("=")
					return pyN("TypeAlias", "", name, params, p.expression())
				}
			}
		}
	}
	return p.expressionStatement()
}

func (p *pyParser) endOfSimple() bool {
	tok := p.peek()
	return tok.kind == ptNewline || tok.kind == ptEnd || tok.kind == ptOp && tok.val == ";"
}

func (p *pyParser) dottedName() string {
	parts := []string{p.name()}
	for p.accept(".") {
		parts = append(parts, p.name())
	}
	return strings.Join(parts, ".")
}

func (p *pyParser) alias(dotted bool) *pyNode {
	var name string
	if dotted {
		name = p.dottedName()
	} else {
		name = p.name()
	}
	as := ""
	if p.acceptName("as") {
		as = "=" + p.name()
	}
	return pyN("alias", name+as)
}

func (p *pyParser) importFrom() *pyNode {
	p.expectName("from")
	level := 0
	for {
		if p.accept(".") {
			level++
		} else if p.accept("...") {
			level += 3
		} else {
			break
		}
	}
	module := ""
	if !p.isName("import") {
		module = p.dottedName()
	} else if level == 0 {
		pyFail()
	}
	p.expectName("import")
	var names []*pyNode
	switch {
	case p.accept("*"):
		names = []*pyNode{pyN("alias", "*")}
	case p.accept("("):
		for {
			names = append(names, p.alias(false))
			if !p.accept(",") || p.isOp(")") {
				break
			}
		}
		p.expect(")")
	default:
		for {
			names = append(names, p.alias(false))
			if !p.accept(",") {
				break
			}
		}
	}
	return pyN("ImportFrom", module+"@"+string(rune('0'+level%10))+strings.Repeat("+", level/10), pyListN(names))
}

var pyAugOps = map[string]bool{"+=": true, "-=": true, "*=": true, "/=": true, "//=": true, "%=": true, "@=": true, "&=": true,
	"|=": true, "^=": true, ">>=": true, "<<=": true, "**=": true}

func (p *pyParser) expressionStatement() *pyNode {
	if p.isName("yield") {
		value := p.yieldExpr()
		return p.afterFirstExpression(value)
	}
	first := p.starExpressions(false)
	return p.afterFirstExpression(first)
}

func (p *pyParser) afterFirstExpression(first *pyNode) *pyNode {
	tok := p.peek()
	switch {
	case tok.kind == ptOp && tok.val == ":":
		p.pos++
		pyCheckTarget(first, "ann")
		annotation := p.expression()
		var value *pyNode
		if p.accept("=") {
			value = p.assignedValue()
		}
		simple := "0"
		if first.kind == "Name" && !first.parens {
			simple = "1"
		}
		return pyN("AnnAssign", simple, first, annotation, value)
	case tok.kind == ptOp && pyAugOps[tok.val]:
		p.pos++
		pyCheckTarget(first, "aug")
		return pyN("AugAssign", tok.val, first, p.assignedValue())
	case tok.kind == ptOp && tok.val == "=":
		targets := []*pyNode{first}
		var value *pyNode
		for p.accept("=") {
			value = p.assignedValue()
			targets = append(targets, value)
		}
		targets = targets[:len(targets)-1]
		for _, target := range targets {
			pyCheckTarget(target, "assign")
		}
		return pyN("Assign", "", pyListN(targets), value)
	}
	return pyN("Expr", "", first)
}

func (p *pyParser) assignedValue() *pyNode {
	if p.isName("yield") {
		return p.yieldExpr()
	}
	return p.starExpressions(false)
}

// pyCheckTarget refuses what cannot be assigned to (or deleted, or annotated, or augmented).
func pyCheckTarget(n *pyNode, how string) {
	switch n.kind {
	case "Name":
	case "Attribute", "Subscript":
	case "Tuple", "List":
		if how == "aug" || how == "ann" || n.parens && how == "ann" {
			pyFail()
		}
		for _, item := range n.kids[0].kids {
			if item.kind == "Starred" {
				if how == "del" {
					pyFail()
				}
				pyCheckTarget(item.kids[0], how)
				continue
			}
			pyCheckTarget(item, how)
		}
	case "Starred":
		if how == "del" || how == "aug" || how == "ann" {
			pyFail()
		}
		pyCheckTarget(n.kids[0], how)
	default:
		pyFail()
	}
}

func (p *pyParser) decorated() *pyNode {
	var decorators []*pyNode
	for p.accept("@") {
		decorators = append(decorators, p.namedExpression())
		p.newline()
	}
	switch {
	case p.isName("def"):
		return p.funcDef(decorators, false)
	case p.isName("class"):
		return p.classDef(decorators)
	case p.acceptName("async"):
		if p.isName("def") {
			return p.funcDef(decorators, true)
		}
	}
	pyFail()
	return nil
}

func (p *pyParser) funcDef(decorators []*pyNode, async bool) *pyNode {
	p.expectName("def")
	name := p.name()
	params := p.typeParams()
	p.expect("(")
	args := p.parameters(")", true)
	p.expect(")")
	var returns *pyNode
	if p.accept("->") {
		returns = p.expression()
	}
	body := p.block()
	kind := "FunctionDef"
	if async {
		kind = "AsyncFunctionDef"
	}
	return pyN(kind, name, args, body, pyListN(decorators), returns, params)
}

func (p *pyParser) classDef(decorators []*pyNode) *pyNode {
	p.expectName("class")
	name := p.name()
	params := p.typeParams()
	bases, keywords := pyListN(nil), pyListN(nil)
	if p.accept("(") {
		bases, keywords = p.arguments()
		p.expect(")")
	}
	body := p.block()
	return pyN("ClassDef", name, bases, keywords, body, pyListN(decorators), params)
}

// typeParams reads PEP 695's [T, *Ts, **P] (with bounds and defaults), or nothing.
func (p *pyParser) typeParams() *pyNode {
	if !p.accept("[") {
		return pyListN(nil)
	}
	var params []*pyNode
	for !p.isOp("]") {
		kind := "TypeVar"
		if p.accept("*") {
			kind = "TypeVarTuple"
		} else if p.accept("**") {
			kind = "ParamSpec"
		}
		name := p.name()
		var bound, def *pyNode
		if kind == "TypeVar" && p.accept(":") {
			bound = p.expression()
		}
		if p.accept("=") {
			if kind == "TypeVarTuple" && p.isOp("*") {
				p.pos++
				def = pyN("Starred", "", p.bitwiseOr())
			} else {
				def = p.expression()
			}
		}
		params = append(params, pyN(kind, name, bound, def))
		if !p.accept(",") {
			break
		}
	}
	p.expect("]")
	if len(params) == 0 {
		pyFail()
	}
	return pyListN(params)
}

// parameters reads a def's (annotations allowed) or a lambda's parameters up to the closing token.
func (p *pyParser) parameters(closing string, annotated bool) *pyNode {
	var posonly, args, kwonly, defaults, kwDefaults []*pyNode
	var vararg, kwarg *pyNode
	seenSlash, seenStar, seenDefault := false, false, false
	param := func(star bool) *pyNode {
		name := p.name()
		var annotation *pyNode
		if annotated && p.accept(":") {
			if star && p.isOp("*") {
				p.pos++
				annotation = pyN("Starred", "", p.bitwiseOr())
			} else {
				annotation = p.expression()
			}
		}
		return pyN("arg", name, annotation)
	}
	done := func() bool { return p.isOp(closing) }
	for !done() {
		switch {
		case p.accept("/"):
			if seenSlash || seenStar || len(args) == 0 {
				pyFail()
			}
			seenSlash = true
			posonly, args = args, nil
		case p.accept("**"):
			kwarg = param(false)
			p.accept(",")
			if !done() {
				pyFail()
			}
			continue
		case p.accept("*"):
			if seenStar {
				pyFail()
			}
			seenStar = true
			if !p.isOp(",") && !done() {
				vararg = param(true)
			} else if done() || p.peekAt(1).kind == ptOp && (p.peekAt(1).val == "**" || p.peekAt(1).val == closing) {
				pyFail() // "named arguments must follow bare *"
			}
		default:
			arg := param(false)
			var def *pyNode
			if p.accept("=") {
				def = p.expression()
			}
			if seenStar {
				kwonly = append(kwonly, arg)
				kwDefaults = append(kwDefaults, def)
			} else {
				if def != nil {
					seenDefault = true
					defaults = append(defaults, def)
				} else if seenDefault {
					pyFail() // "parameter without a default follows parameter with a default"
				}
				args = append(args, arg)
			}
		}
		if !p.accept(",") {
			break
		}
	}
	kw := make([]*pyNode, len(kwDefaults))
	copy(kw, kwDefaults)
	return pyN("arguments", "", pyListN(posonly), pyListN(args), vararg, pyListN(kwonly), &pyNode{kind: "list", kids: kw}, kwarg, pyListN(defaults))
}

func (p *pyParser) ifStmt() *pyNode {
	p.pos++ // if / elif
	test := p.namedExpression()
	body := p.block()
	orelse := pyListN(nil)
	switch {
	case p.isName("elif"):
		orelse = pyListN([]*pyNode{p.ifStmt()})
	case p.acceptName("else"):
		orelse = p.block()
	}
	return pyN("If", "", test, body, orelse)
}

func (p *pyParser) whileStmt() *pyNode {
	p.expectName("while")
	test := p.namedExpression()
	body := p.block()
	orelse := pyListN(nil)
	if p.acceptName("else") {
		orelse = p.block()
	}
	return pyN("While", "", test, body, orelse)
}

func (p *pyParser) forStmt(async bool) *pyNode {
	p.expectName("for")
	target := p.targets()
	p.expectName("in")
	iter := p.starExpressions(false)
	body := p.block()
	orelse := pyListN(nil)
	if p.acceptName("else") {
		orelse = p.block()
	}
	kind := "For"
	if async {
		kind = "AsyncFor"
	}
	return pyN(kind, "", target, iter, body, orelse)
}

// targets reads star_targets (a for's or a comprehension's), stopping before `in`.
func (p *pyParser) targets() *pyNode {
	var items []*pyNode
	comma := false
	for {
		var item *pyNode
		if p.accept("*") {
			item = pyN("Starred", "", p.bitwiseOr())
		} else {
			item = p.bitwiseOr()
		}
		items = append(items, item)
		if !p.accept(",") {
			break
		}
		comma = true
		if p.isName("in") || p.isOp("=") {
			break
		}
	}
	var target *pyNode
	if comma {
		target = pyN("Tuple", "", pyListN(items))
	} else {
		target = items[0]
	}
	pyCheckTarget(target, "assign")
	return target
}

func (p *pyParser) withStmt(async bool) *pyNode {
	p.expectName("with")
	var items []*pyNode
	parenthesized := p.isOp("(") && p.try(func() {
		p.expect("(")
		items = nil
		for !p.isOp(")") {
			items = append(items, p.withItem())
			if !p.accept(",") {
				break
			}
		}
		p.expect(")")
		if !p.isOp(":") || len(items) == 0 {
			pyFail()
		}
	})
	if !parenthesized {
		items = nil
		for {
			items = append(items, p.withItem())
			if !p.accept(",") {
				break
			}
		}
	}
	body := p.block()
	kind := "With"
	if async {
		kind = "AsyncWith"
	}
	return pyN(kind, "", pyListN(items), body)
}

func (p *pyParser) withItem() *pyNode {
	context := p.expression()
	var vars *pyNode
	if p.acceptName("as") {
		vars = p.singleTarget()
	}
	return pyN("withitem", "", context, vars)
}

// singleTarget is star_target: one target (a parenthesized tuple or a list of targets included).
func (p *pyParser) singleTarget() *pyNode {
	var target *pyNode
	if p.accept("*") {
		target = pyN("Starred", "", p.bitwiseOr())
	} else {
		target = p.bitwiseOr()
	}
	pyCheckTarget(target, "assign")
	return target
}

func (p *pyParser) tryStmt() *pyNode {
	p.expectName("try")
	body := p.block()
	var handlers []*pyNode
	star := -1
	for p.isName("except") {
		p.pos++
		isStar := p.accept("*")
		if star >= 0 && (star == 1) != isStar {
			pyFail() // "cannot have both 'except' and 'except*' on the same 'try'"
		}
		star = 0
		if isStar {
			star = 1
		}
		var typ *pyNode
		name := ""
		if !p.isOp(":") {
			typ = p.exceptType()
			if p.acceptName("as") {
				name = p.name()
			}
		} else if isStar {
			pyFail()
		}
		handlers = append(handlers, pyN("ExceptHandler", name, typ, p.block()))
	}
	orelse, final := pyListN(nil), pyListN(nil)
	if p.acceptName("else") {
		if len(handlers) == 0 {
			pyFail()
		}
		orelse = p.block()
	}
	if p.acceptName("finally") {
		final = p.block()
	}
	if len(handlers) == 0 && len(final.kids) == 0 {
		pyFail() // "expected 'except' or 'finally' block"
	}
	kind := "Try"
	if star == 1 {
		kind = "TryStar"
	}
	return pyN(kind, "", body, pyListN(handlers), orelse, final)
}

// exceptType is the expression after except: one, or (since 3.14) several separated by commas without parentheses.
func (p *pyParser) exceptType() *pyNode {
	first := p.expression()
	if !p.isOp(",") {
		return first
	}
	items := []*pyNode{first}
	for p.accept(",") {
		items = append(items, p.expression())
	}
	return pyN("Tuple", "", pyListN(items))
}

// ---- match

func (p *pyParser) matchStmt() *pyNode {
	p.expectName("match")
	var subject *pyNode
	first := p.starNamedExpression()
	if p.isOp(",") {
		items := []*pyNode{first}
		for p.accept(",") {
			if p.isOp(":") {
				break
			}
			items = append(items, p.starNamedExpression())
		}
		subject = pyN("Tuple", "", pyListN(items))
	} else {
		subject = first
	}
	p.expect(":")
	p.newline()
	if p.peek().kind != ptIndent {
		pyFail()
	}
	p.pos++
	var cases []*pyNode
	for p.isName("case") {
		p.pos++
		pattern := p.patterns()
		var guard *pyNode
		if p.acceptName("if") {
			guard = p.namedExpression()
		}
		cases = append(cases, pyN("match_case", "", pattern, guard, p.block()))
	}
	if len(cases) == 0 || p.peek().kind != ptDedent {
		pyFail()
	}
	p.pos++
	return pyN("Match", "", subject, pyListN(cases))
}

func (p *pyParser) patterns() *pyNode {
	first := p.maybeStarPattern()
	if !p.isOp(",") {
		if first.kind == "MatchStar" {
			pyFail()
		}
		return first
	}
	items := []*pyNode{first}
	for p.accept(",") {
		if p.isOp(":") || p.isName("if") {
			break
		}
		items = append(items, p.maybeStarPattern())
	}
	return pyN("MatchSequence", "", pyListN(items))
}

func (p *pyParser) maybeStarPattern() *pyNode {
	if p.accept("*") {
		name := p.name()
		if name == "_" {
			return pyN("MatchStar", "")
		}
		return pyN("MatchStar", "="+name)
	}
	return p.pattern()
}

func (p *pyParser) pattern() *pyNode {
	pattern := p.orPattern()
	if p.acceptName("as") {
		name := p.name()
		if name == "_" {
			pyFail()
		}
		return pyN("MatchAs", "="+name, pattern)
	}
	return pattern
}

func (p *pyParser) orPattern() *pyNode {
	items := []*pyNode{p.closedPattern()}
	for p.accept("|") {
		items = append(items, p.closedPattern())
	}
	if len(items) == 1 {
		return items[0]
	}
	return pyN("MatchOr", "", pyListN(items))
}

func (p *pyParser) closedPattern() *pyNode {
	tok := p.peek()
	switch {
	case tok.kind == ptNumber || tok.kind == ptOp && tok.val == "-":
		return pyN("MatchValue", "", p.signedNumberPattern())
	case tok.kind == ptString:
		value := p.strings()
		if value.kind != "Const" {
			pyFail() // no f-strings in patterns
		}
		return pyN("MatchValue", "", value)
	case tok.kind == ptName && (tok.val == "None" || tok.val == "True" || tok.val == "False"):
		p.pos++
		return pyN("MatchSingleton", tok.val)
	case tok.kind == ptName && !pyKeywords[tok.val]:
		p.pos++
		var value *pyNode = pyN("Name", tok.val)
		dotted := false
		for p.accept(".") {
			value = pyN("Attribute", p.name(), value)
			dotted = true
		}
		if p.isOp("(") {
			return p.classPattern(value)
		}
		if dotted {
			return pyN("MatchValue", "", value)
		}
		if tok.val == "_" {
			return pyN("MatchAs", "", nil)
		}
		return pyN("MatchAs", "="+tok.val, nil)
	case tok.kind == ptOp && tok.val == "(":
		p.pos++
		if p.accept(")") {
			return pyN("MatchSequence", "", pyListN(nil))
		}
		first := p.maybeStarPattern()
		if p.accept(")") {
			if first.kind == "MatchStar" {
				return pyN("MatchSequence", "", pyListN([]*pyNode{first}))
			}
			return first
		}
		items := []*pyNode{first}
		for p.accept(",") {
			if p.isOp(")") {
				break
			}
			items = append(items, p.maybeStarPattern())
		}
		p.expect(")")
		return pyN("MatchSequence", "", pyListN(items))
	case tok.kind == ptOp && tok.val == "[":
		p.pos++
		var items []*pyNode
		for !p.isOp("]") {
			items = append(items, p.maybeStarPattern())
			if !p.accept(",") {
				break
			}
		}
		p.expect("]")
		return pyN("MatchSequence", "", pyListN(items))
	case tok.kind == ptOp && tok.val == "{":
		p.pos++
		var keys, values []*pyNode
		rest := ""
		for !p.isOp("}") {
			if p.accept("**") {
				rest = "=" + p.name()
				p.accept(",")
				break
			}
			keys = append(keys, p.mappingKey())
			p.expect(":")
			values = append(values, p.pattern())
			if !p.accept(",") {
				break
			}
		}
		p.expect("}")
		return pyN("MatchMapping", rest, pyListN(keys), pyListN(values))
	}
	pyFail()
	return nil
}

func (p *pyParser) mappingKey() *pyNode {
	tok := p.peek()
	switch {
	case tok.kind == ptNumber || tok.kind == ptOp && tok.val == "-":
		return p.signedNumberPattern()
	case tok.kind == ptString:
		value := p.strings()
		if value.kind != "Const" {
			pyFail()
		}
		return value
	case tok.kind == ptName && (tok.val == "None" || tok.val == "True" || tok.val == "False"):
		p.pos++
		return pyN("Const", "k:"+tok.val)
	case tok.kind == ptName && !pyKeywords[tok.val]:
		p.pos++
		var value *pyNode = pyN("Name", tok.val)
		dotted := false
		for p.accept(".") {
			value = pyN("Attribute", p.name(), value)
			dotted = true
		}
		if !dotted {
			pyFail()
		}
		return value
	}
	pyFail()
	return nil
}

// signedNumberPattern is a literal number in a pattern: -1, 1.5, 1+2j, -1-2j.
func (p *pyParser) signedNumberPattern() *pyNode {
	number := func() *pyNode {
		tok := p.next()
		if tok.kind != ptNumber {
			pyFail()
		}
		return pyN("Const", tok.num)
	}
	var value *pyNode
	if p.accept("-") {
		value = pyN("UnaryOp", "-", number())
	} else {
		value = number()
	}
	if p.isOp("+") || p.isOp("-") {
		op := p.next().val
		imag := number()
		if !strings.HasPrefix(imag.s, "c:") {
			pyFail()
		}
		value = pyN("BinOp", op, value, imag)
	}
	return value
}

func (p *pyParser) classPattern(cls *pyNode) *pyNode {
	p.expect("(")
	var positional, kwNames, kwPatterns []*pyNode
	for !p.isOp(")") {
		if tok, next := p.peek(), p.peekAt(1); tok.kind == ptName && next.kind == ptOp && next.val == "=" {
			p.pos += 2
			kwNames = append(kwNames, pyN("Name", tok.val))
			kwPatterns = append(kwPatterns, p.pattern())
		} else {
			if len(kwNames) > 0 {
				pyFail() // "positional patterns follow keyword patterns"
			}
			positional = append(positional, p.pattern())
		}
		if !p.accept(",") {
			break
		}
	}
	p.expect(")")
	return pyN("MatchClass", "", cls, pyListN(positional), pyListN(kwNames), pyListN(kwPatterns))
}

// ---- expressions

// starExpressions is star_expressions: one expression, or a tuple of several (a starred item allowed). allowLoneStar is
// unused by callers that check a lone starred value themselves.
func (p *pyParser) starExpressions(_ bool) *pyNode {
	first := p.starExpression()
	if !p.isOp(",") {
		return first
	}
	items := []*pyNode{first}
	for p.accept(",") {
		if !p.startsExpression() {
			break
		}
		items = append(items, p.starExpression())
	}
	return pyN("Tuple", "", pyListN(items))
}

func (p *pyParser) starExpression() *pyNode {
	if p.accept("*") {
		return pyN("Starred", "", p.bitwiseOr())
	}
	return p.expression()
}

func (p *pyParser) starNamedExpression() *pyNode {
	if p.accept("*") {
		return pyN("Starred", "", p.bitwiseOr())
	}
	return p.namedExpression()
}

// startsExpression is whether the next token can begin an expression (after a trailing comma it cannot).
func (p *pyParser) startsExpression() bool {
	tok := p.peek()
	switch tok.kind {
	case ptName:
		return !pyKeywords[tok.val] || tok.val == "None" || tok.val == "True" || tok.val == "False" || tok.val == "not" ||
			tok.val == "lambda" || tok.val == "await" || tok.val == "yield"
	case ptNumber, ptString:
		return true
	case ptOp:
		switch tok.val {
		case "(", "[", "{", "-", "+", "~", "*", "...":
			return true
		}
	}
	return false
}

func (p *pyParser) namedExpression() *pyNode {
	if tok, next := p.peek(), p.peekAt(1); tok.kind == ptName && !pyKeywords[tok.val] && next.kind == ptOp && next.val == ":=" {
		p.pos += 2
		return pyN("NamedExpr", "", pyN("Name", tok.val), p.expression())
	}
	return p.expression()
}

func (p *pyParser) expression() *pyNode {
	if p.isName("lambda") {
		return p.lambda()
	}
	body := p.disjunction()
	if p.acceptName("if") {
		test := p.disjunction()
		p.expectName("else")
		return pyN("IfExp", "", test, body, p.expression())
	}
	return body
}

func (p *pyParser) lambda() *pyNode {
	p.expectName("lambda")
	args := p.parameters(":", false)
	p.expect(":")
	return pyN("Lambda", "", args, p.expression())
}

func (p *pyParser) disjunction() *pyNode {
	first := p.conjunction()
	if !p.isName("or") {
		return first
	}
	values := []*pyNode{first}
	for p.acceptName("or") {
		values = append(values, p.conjunction())
	}
	return pyN("BoolOp", "or", pyListN(values))
}

func (p *pyParser) conjunction() *pyNode {
	first := p.inversion()
	if !p.isName("and") {
		return first
	}
	values := []*pyNode{first}
	for p.acceptName("and") {
		values = append(values, p.inversion())
	}
	return pyN("BoolOp", "and", pyListN(values))
}

func (p *pyParser) inversion() *pyNode {
	if p.acceptName("not") {
		return pyN("UnaryOp", "not", p.inversion())
	}
	return p.comparison()
}

func (p *pyParser) comparison() *pyNode {
	left := p.bitwiseOr()
	var ops []string
	var rights []*pyNode
	for {
		tok := p.peek()
		op := ""
		switch {
		case tok.kind == ptOp && (tok.val == "==" || tok.val == "!=" || tok.val == "<" || tok.val == "<=" || tok.val == ">" || tok.val == ">="):
			p.pos++
			op = tok.val
		case tok.kind == ptName && tok.val == "in":
			p.pos++
			op = "in"
		case tok.kind == ptName && tok.val == "not" && p.peekAt(1).kind == ptName && p.peekAt(1).val == "in":
			p.pos += 2
			op = "not in"
		case tok.kind == ptName && tok.val == "is":
			p.pos++
			op = "is"
			if p.acceptName("not") {
				op = "is not"
			}
		}
		if op == "" {
			break
		}
		ops = append(ops, op)
		rights = append(rights, p.bitwiseOr())
	}
	if len(ops) == 0 {
		return left
	}
	return pyN("Compare", strings.Join(ops, ","), left, pyListN(rights))
}

// binary reads a left-associative level of binary operators.
func (p *pyParser) binary(ops []string, next func() *pyNode) *pyNode {
	left := next()
	for {
		tok := p.peek()
		matched := false
		if tok.kind == ptOp {
			for _, op := range ops {
				if tok.val == op {
					matched = true
				}
			}
		}
		if !matched {
			return left
		}
		p.pos++
		left = pyN("BinOp", tok.val, left, next())
	}
}

func (p *pyParser) bitwiseOr() *pyNode  { return p.binary([]string{"|"}, p.bitwiseXor) }
func (p *pyParser) bitwiseXor() *pyNode { return p.binary([]string{"^"}, p.bitwiseAnd) }
func (p *pyParser) bitwiseAnd() *pyNode { return p.binary([]string{"&"}, p.shift) }
func (p *pyParser) shift() *pyNode      { return p.binary([]string{"<<", ">>"}, p.sum) }
func (p *pyParser) sum() *pyNode        { return p.binary([]string{"+", "-"}, p.term) }
func (p *pyParser) term() *pyNode       { return p.binary([]string{"*", "/", "//", "%", "@"}, p.factor) }

func (p *pyParser) factor() *pyNode {
	if tok := p.peek(); tok.kind == ptOp && (tok.val == "+" || tok.val == "-" || tok.val == "~") {
		p.pos++
		return pyN("UnaryOp", tok.val, p.factor())
	}
	return p.power()
}

func (p *pyParser) power() *pyNode {
	var base *pyNode
	if p.acceptName("await") {
		base = pyN("Await", "", p.primary())
	} else {
		base = p.primary()
	}
	if p.accept("**") {
		return pyN("BinOp", "**", base, p.factor())
	}
	return base
}

func (p *pyParser) primary() *pyNode {
	value := p.atom()
	for {
		switch {
		case p.accept("."):
			value = pyN("Attribute", p.name(), value)
		case p.accept("("):
			args, keywords := p.arguments()
			p.expect(")")
			value = pyN("Call", "", value, args, keywords)
		case p.accept("["):
			value = pyN("Subscript", "", value, p.slices())
			p.expect("]")
		default:
			return value
		}
	}
}

func (p *pyParser) slices() *pyNode {
	first := p.slice()
	if !p.isOp(",") {
		return first
	}
	items := []*pyNode{first}
	for p.accept(",") {
		if p.isOp("]") {
			break
		}
		items = append(items, p.slice())
	}
	return pyN("Tuple", "", pyListN(items))
}

func (p *pyParser) slice() *pyNode {
	if p.accept("*") {
		return pyN("Starred", "", p.bitwiseOr())
	}
	var lower *pyNode
	if !p.isOp(":") {
		lower = p.namedExpression()
		if !p.isOp(":") {
			return lower
		}
		if lower.kind == "NamedExpr" {
			pyFail()
		}
	}
	p.expect(":")
	var upper, step *pyNode
	if !p.isOp(":") && !p.isOp("]") && !p.isOp(",") {
		upper = p.expression()
	}
	if p.accept(":") {
		if !p.isOp("]") && !p.isOp(",") {
			step = p.expression()
		}
	}
	return pyN("Slice", "", lower, upper, step)
}

// arguments reads a call's (or a class's) arguments up to its ')': the positional ones and the keywords.
func (p *pyParser) arguments() (*pyNode, *pyNode) {
	var args, keywords []*pyNode
	sawKeyword, sawDoubleStar := false, false
	for !p.isOp(")") {
		tok, next := p.peek(), p.peekAt(1)
		switch {
		case p.accept("**"):
			keywords = append(keywords, pyN("keyword", "", p.expression()))
			sawDoubleStar = true
		case p.isOp("*"):
			p.pos++
			if sawDoubleStar {
				pyFail() // "iterable argument unpacking follows keyword argument unpacking"
			}
			arg := pyN("Starred", "", p.expression())
			if p.isName("for") || p.isName("async") {
				arg = pyN("GeneratorExp", "", arg, p.comprehensions())
				if len(args) > 0 || len(keywords) > 0 || !p.isOp(")") {
					pyFail()
				}
			}
			args = append(args, arg)
		case tok.kind == ptName && next.kind == ptOp && next.val == "=" && !pyKeywords[tok.val]:
			p.pos += 2
			keywords = append(keywords, pyN("keyword", "="+tok.val, p.expression()))
			sawKeyword = true
		default:
			arg := p.namedExpression()
			if p.isName("for") || p.isName("async") {
				arg = pyN("GeneratorExp", "", arg, p.comprehensions())
				if len(args) > 0 || len(keywords) > 0 || !p.isOp(")") {
					pyFail() // "Generator expression must be parenthesized"
				}
			} else if p.isOp("=") {
				pyFail() // "expression cannot contain assignment"
			}
			if sawKeyword || sawDoubleStar {
				pyFail() // "positional argument follows keyword argument"
			}
			args = append(args, arg)
		}
		if !p.accept(",") {
			break
		}
	}
	return pyListN(args), pyListN(keywords)
}

func (p *pyParser) comprehensions() *pyNode {
	var gens []*pyNode
	for p.isName("for") || p.isName("async") && p.peekAt(1).kind == ptName && p.peekAt(1).val == "for" {
		async := "0"
		if p.acceptName("async") {
			async = "1"
		}
		p.expectName("for")
		target := p.targets()
		p.expectName("in")
		iter := p.disjunction()
		var ifs []*pyNode
		for p.acceptName("if") {
			ifs = append(ifs, p.disjunction())
		}
		gens = append(gens, pyN("comprehension", async, target, iter, pyListN(ifs)))
	}
	return pyListN(gens)
}

func (p *pyParser) yieldExpr() *pyNode {
	p.expectName("yield")
	if p.acceptName("from") {
		return pyN("YieldFrom", "", p.expression())
	}
	var value *pyNode
	if p.startsExpression() && !p.isName("yield") {
		value = p.starExpressions(false)
	}
	return pyN("Yield", "", value)
}

func (p *pyParser) atom() *pyNode {
	tok := p.peek()
	switch tok.kind {
	case ptName:
		switch tok.val {
		case "None", "True", "False":
			p.pos++
			return pyN("Const", "k:"+tok.val)
		}
		return pyN("Name", p.name())
	case ptNumber:
		p.pos++
		return pyN("Const", tok.num)
	case ptString:
		return p.strings()
	case ptOp:
		switch tok.val {
		case "...":
			p.pos++
			return pyN("Const", "k:...")
		case "(":
			return p.parenthesized()
		case "[":
			return p.listDisplay()
		case "{":
			return p.braceDisplay()
		}
	}
	pyFail()
	return nil
}

func (p *pyParser) parenthesized() *pyNode {
	p.expect("(")
	if p.accept(")") {
		return pyN("Tuple", "", pyListN(nil))
	}
	if p.isName("yield") {
		value := p.yieldExpr()
		p.expect(")")
		value.parens = true
		return value
	}
	first := p.starNamedExpression()
	if p.isName("for") || p.isName("async") {
		gen := pyN("GeneratorExp", "", first, p.comprehensions())
		p.expect(")")
		return gen
	}
	if p.accept(")") {
		if first.kind == "Starred" {
			pyFail()
		}
		marked := *first
		marked.parens = true
		return &marked
	}
	items := []*pyNode{first}
	for p.accept(",") {
		if p.isOp(")") {
			break
		}
		items = append(items, p.starNamedExpression())
	}
	p.expect(")")
	tuple := pyN("Tuple", "", pyListN(items))
	tuple.parens = true
	return tuple
}

func (p *pyParser) listDisplay() *pyNode {
	p.expect("[")
	if p.accept("]") {
		return pyN("List", "", pyListN(nil))
	}
	first := p.starNamedExpression()
	if p.isName("for") || p.isName("async") {
		comp := pyN("ListComp", "", first, p.comprehensions())
		p.expect("]")
		return comp
	}
	items := []*pyNode{first}
	for p.accept(",") {
		if p.isOp("]") {
			break
		}
		items = append(items, p.starNamedExpression())
	}
	p.expect("]")
	return pyN("List", "", pyListN(items))
}

func (p *pyParser) braceDisplay() *pyNode {
	p.expect("{")
	if p.accept("}") {
		return pyN("Dict", "", pyListN(nil), pyListN(nil))
	}
	// a dict: {**a, ...} or {k: v, ...}
	var firstKey *pyNode
	if p.accept("**") {
		unpacked := p.bitwiseOr()
		if p.isName("for") || p.isName("async") {
			comp := pyN("DictComp", "", unpacked, nil, p.comprehensions())
			p.expect("}")
			return comp
		}
		return p.dictRest(nil, unpacked)
	}
	first := p.starNamedExpression()
	if p.accept(":") {
		if first.kind == "Starred" || first.kind == "NamedExpr" && !first.parens {
			pyFail()
		}
		firstKey = first
		value := p.expression()
		if p.isName("for") || p.isName("async") {
			comp := pyN("DictComp", "", firstKey, value, p.comprehensions())
			p.expect("}")
			return comp
		}
		return p.dictRest(firstKey, value)
	}
	if p.isName("for") || p.isName("async") {
		comp := pyN("SetComp", "", first, p.comprehensions())
		p.expect("}")
		return comp
	}
	items := []*pyNode{first}
	for p.accept(",") {
		if p.isOp("}") {
			break
		}
		items = append(items, p.starNamedExpression())
	}
	p.expect("}")
	return pyN("Set", "", pyListN(items))
}

// dictRest reads a dict display after its first item (key nil for a ** item).
func (p *pyParser) dictRest(key, value *pyNode) *pyNode {
	keys := []*pyNode{key}
	values := []*pyNode{value}
	for p.accept(",") {
		if p.isOp("}") {
			break
		}
		if p.accept("**") {
			keys = append(keys, nil)
			values = append(values, p.bitwiseOr())
			continue
		}
		k := p.expression()
		p.expect(":")
		keys = append(keys, k)
		values = append(values, p.expression())
	}
	p.expect("}")
	return pyN("Dict", "", &pyNode{kind: "list", kids: keys}, pyListN(values))
}

// strings reads adjacent string literals as one: a Const (str or bytes) or a JoinedStr / TemplateStr.
func (p *pyParser) strings() *pyNode {
	var toks []*pyStrTok
	for p.peek().kind == ptString {
		toks = append(toks, p.next().str)
	}
	isBytes, formatted, template := toks[0].bytes, false, false
	for _, s := range toks {
		if s.bytes != isBytes {
			pyFail() // "cannot mix bytes and nonbytes literals"
		}
		formatted = formatted || s.fmt
		template = template || s.tmpl
	}
	if template {
		for _, s := range toks {
			if !s.tmpl {
				pyFail() // a t-string cannot be joined to a str literal
			}
		}
	}
	if !formatted && !template {
		var b strings.Builder
		for _, s := range toks {
			b.WriteString(s.value)
		}
		kind := "s:"
		if isBytes {
			kind = "b:"
		} else if toks[0].u {
			kind = "u:"
		}
		return pyN("Const", kind+b.String())
	}
	var parts []*pyNode
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, pyN("Const", "s:"+lit.String()))
			lit.Reset()
		}
	}
	for _, s := range toks {
		if !s.fmt && !s.tmpl {
			lit.WriteString(s.value)
			continue
		}
		for _, part := range s.parts {
			if part.kind == "Const" {
				lit.WriteString(strings.TrimPrefix(part.s, "s:"))
				continue
			}
			flush()
			parts = append(parts, part)
		}
	}
	flush()
	kind := "JoinedStr"
	if template {
		kind = "TemplateStr"
	}
	return pyN(kind, "", parts...)
}
