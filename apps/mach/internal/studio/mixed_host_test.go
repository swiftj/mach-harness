package studio

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/studio/shape/tracker"
)

// Product Studio's host (apps/studio) runs the engine with a fixed argument vector per operation of its allowlist
// (apps/studio/internal/engine/ops*.go: each Args type's Argv). 0.38.1's tests/test_mach_product_host.py ran the host
// against studio.py and compared the files both left. Here the same contract is read from the host's own source: every
// operation names a verb `mach studio` has, and every flag it passes is one that verb declares. The host is another
// Go module whose engine package is internal to it, so its source is read, not imported.

// hostOp is one operation of the host's allowlist: its name, its Args type and the fixed fields its constructor sets
// (verb, kind: one word; words: the verb's words).
type hostOp struct {
	name   string
	typ    string
	fields map[string][]string
}

// hostEngine is the host's engine package, parsed.
type hostEngine struct {
	ops   []hostOp
	argv  map[string]*ast.FuncDecl   // Args type -> its Argv method
	funcs map[string][]*ast.FuncDecl // function or method name -> its declarations (helpers an Argv calls)
}

func readHostEngine(t *testing.T) *hostEngine {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "studio", "internal", "engine")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("the host's engine is not beside mach: %v", err)
	}
	e := &hostEngine{argv: map[string]*ast.FuncDecl{}, funcs: map[string][]*ast.FuncDecl{}}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, isFunc := d.(*ast.FuncDecl)
			if !isFunc {
				continue
			}
			if fn.Name.Name == "Argv" && fn.Recv != nil {
				e.argv[receiverType(fn)] = fn
				continue
			}
			e.funcs[fn.Name.Name] = append(e.funcs[fn.Name.Name], fn)
			if fn.Name.Name == "init" {
				e.ops = append(e.ops, registered(t, fn)...)
			}
		}
	}
	return e
}

func receiverType(fn *ast.FuncDecl) string {
	typ := fn.Recv.List[0].Type
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// registered is the operations an init function registers: register(Operation{Name: "x", New: ...}).
func registered(t *testing.T, fn *ast.FuncDecl) []hostOp {
	var ops []hostOp
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "register" {
			return true
		}
		lit, ok := call.Args[0].(*ast.CompositeLit)
		if !ok {
			t.Fatalf("a register call not of an Operation literal at %v", call.Pos())
		}
		op := hostOp{fields: map[string][]string{}}
		for _, el := range lit.Elts {
			kv := el.(*ast.KeyValueExpr)
			switch kv.Key.(*ast.Ident).Name {
			case "Name":
				op.name, _ = stringLit(kv.Value)
			case "New":
				op.typ, op.fields = constructed(kv.Value)
			}
		}
		if op.name == "" || op.typ == "" {
			t.Fatalf("an operation whose name or arguments could not be read: %+v", op)
		}
		ops = append(ops, op)
		return false
	})
	return ops
}

// constructed is the Args type a New function returns and the fixed fields it sets: func() Args { return &T{verb:
// "x"} }, or ideaOp("idea", "show") (an IdeaIDArgs with those words).
func constructed(e ast.Expr) (string, map[string][]string) {
	fields := map[string][]string{}
	if call, ok := e.(*ast.CallExpr); ok {
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "ideaOp" {
			for _, a := range call.Args {
				s, _ := stringLit(a)
				fields["words"] = append(fields["words"], s)
			}
			return "IdeaIDArgs", fields
		}
		return "", nil
	}
	fn, ok := e.(*ast.FuncLit)
	if !ok || len(fn.Body.List) != 1 {
		return "", nil
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return "", nil
	}
	u, ok := ret.Results[0].(*ast.UnaryExpr)
	if !ok {
		return "", nil
	}
	lit, ok := u.X.(*ast.CompositeLit)
	if !ok {
		return "", nil
	}
	for _, el := range lit.Elts {
		kv := el.(*ast.KeyValueExpr)
		if s, ok := stringLit(kv.Value); ok {
			fields[kv.Key.(*ast.Ident).Name] = []string{s}
		}
	}
	return lit.Type.(*ast.Ident).Name, fields
}

// argvOf is what one operation's Argv can pass: each sequence of words that starts an argument vector, and every flag
// name. It follows the helpers Argv calls (linkArgv, smallFlags and the argv method they reach), binding a helper's
// string parameters to the literals it is called with.
func (e *hostEngine) argvOf(op hostOp) (verbs [][]string, flags []string) {
	fn := e.argv[op.typ]
	if fn == nil {
		return nil, nil
	}
	if words := op.fields["words"]; len(words) > 0 {
		verbs = append(verbs, words)
	}
	seen := map[*ast.FuncDecl]bool{}
	var walk func(fn *ast.FuncDecl, env map[string]string)
	walk = func(fn *ast.FuncDecl, env map[string]string) {
		if seen[fn] {
			return
		}
		seen[fn] = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if arr, ok := n.Type.(*ast.ArrayType); ok {
					if id, ok := arr.Elt.(*ast.Ident); ok && id.Name == "string" {
						if words := leadingWords(n.Elts, op.fields, env); len(words) > 0 {
							verbs = append(verbs, words)
						}
					}
				}
			case *ast.BasicLit:
				if s, ok := stringLit(n); ok && strings.HasPrefix(s, "--") && len(s) > 2 {
					name, _, _ := strings.Cut(s[2:], "=")
					flags = append(flags, name)
				}
			case *ast.CallExpr:
				var name string
				switch f := n.Fun.(type) {
				case *ast.Ident:
					name = f.Name
				case *ast.SelectorExpr:
					name = f.Sel.Name
				}
				if slices.Contains([]string{"flag", "repeated", "optional"}, name) && len(n.Args) > 0 {
					if s, ok := stringLit(n.Args[0]); ok {
						flags = append(flags, s)
					}
					return true
				}
				for _, helper := range e.funcs[name] {
					bound := map[string]string{}
					var params []*ast.Ident
					for _, field := range helper.Type.Params.List {
						params = append(params, field.Names...)
					}
					for i, a := range n.Args {
						if s, ok := stringLit(a); ok && i < len(params) {
							bound[params[i].Name] = s
						}
					}
					walk(helper, bound)
				}
			}
			return true
		})
		delete(seen, fn) // a helper called twice with other literals is read again
	}
	walk(fn, map[string]string{})
	return verbs, flags
}

// leadingWords is the words an argument vector literal starts with: string literals that are not flags, a.verb and
// a.kind as the operation sets them, and a helper's parameter as it was called.
func leadingWords(elts []ast.Expr, fields map[string][]string, env map[string]string) []string {
	var words []string
	for _, el := range elts {
		switch el := el.(type) {
		case *ast.BasicLit:
			s, ok := stringLit(el)
			if !ok || strings.HasPrefix(s, "-") {
				return words
			}
			words = append(words, s)
		case *ast.SelectorExpr:
			v := fields[el.Sel.Name]
			if len(v) != 1 || el.Sel.Name == "words" {
				return words
			}
			words = append(words, v[0])
		case *ast.Ident:
			v, ok := env[el.Name]
			if !ok {
				return words
			}
			words = append(words, v)
		default:
			return words
		}
	}
	return words
}

// verbAt is the runnable command the words name in the tree, taking as many words as name a command; nil if they name
// none.
func verbAt(root *cli.Command, words []string) *cli.Command {
	at := root
	for _, w := range words {
		i := slices.IndexFunc(at.Sub, func(c *cli.Command) bool { return c.Name == w })
		if i < 0 {
			break
		}
		at = at.Sub[i]
	}
	if at.Run == nil {
		return nil
	}
	return at
}

func hasFlag(c *cli.Command, name string) bool {
	if name == "json" || name == "project" { // every command's, from cli
		return true
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	if c.Flags != nil {
		c.Flags(fs)
	}
	return fs.Lookup(name) != nil
}

// TestEveryHostOperationIsAVerbWithItsFlags: each operation of Product Studio's host names a verb of `mach studio`, and
// each flag it can pass is one that verb takes; --app, which the host passes on every call, is on every verb.
// (HostConformanceTest)
func TestEveryHostOperationIsAVerbWithItsFlags(t *testing.T) {
	t.Parallel()
	e := readHostEngine(t)
	if len(e.ops) < 90 {
		t.Fatalf("only %d operations read from the host's allowlist", len(e.ops))
	}
	// SliceIDArgs.Argv passes --without-mocks only for ready and refuses it for show and reopen, which the source
	// read here cannot tell.
	onlyFor := map[string]string{"without-mocks": "slice.ready"}
	root := Commands(Needs{GitHub: tracker.NewFake("acme/app", "pm")})[0]
	checked := map[string]bool{}
	for _, op := range e.ops {
		verbs, flags := e.argvOf(op)
		flags = slices.DeleteFunc(flags, func(f string) bool { return onlyFor[f] != "" && onlyFor[f] != op.name })
		slices.SortFunc(verbs, func(a, b []string) int { return strings.Compare(strings.Join(a, " "), strings.Join(b, " ")) })
		verbs = slices.CompactFunc(verbs, slices.Equal)
		if len(verbs) == 0 {
			t.Errorf("%s: no verb read from %s.Argv", op.name, op.typ)
			continue
		}
		for _, words := range verbs {
			c := verbAt(root, words)
			if c == nil {
				t.Errorf("%s passes `%s`, which is no verb of mach studio", op.name, strings.Join(words, " "))
				continue
			}
			for _, f := range append(flags, "app") {
				checked[strings.Join(words, " ")+" --"+f] = true
				if !hasFlag(c, f) {
					t.Errorf("%s passes --%s, which `mach studio %s` does not take", op.name, f, strings.Join(words, " "))
				}
			}
		}
	}
	// What the source is read for at all: a few flags only a helper passes.
	for _, want := range []string{"slice new --small", "slice new --rule", "request pick --change", "epic link --no-jira", "slice link --jira",
		"slice mock add --binding", "slice ready --without-mocks", "idea show --app"} {
		if !checked[want] {
			t.Errorf("%q was not read from the host's source", want)
		}
	}
}
