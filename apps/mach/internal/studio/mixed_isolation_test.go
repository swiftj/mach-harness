package studio

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// What Product Studio may reach, read from its own source: no network library, Git only to read, GitHub only through
// the tracker's fixed gh calls, the Factory's machine-local policy read in one place only, nothing of the Factory's
// stations imported, and the shared issue rules pure. 0.38.1 held the same of studio.py and its modules by reading their
// Python source (tests/test_mach_product_isolation.py NothingIsWiredInTest, tests/test_jira.py NoNetworkTest).

// sourceFile is one non-test Go file, parsed, with its path relative to apps/mach/internal.
type sourceFile struct {
	rel  string
	file *ast.File
}

func parsedSources(t *testing.T, dirs ...string) []sourceFile {
	t.Helper()
	var out []sourceFile
	fset := token.NewFileSet()
	for _, dir := range dirs {
		root := filepath.Join("..", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || d.Name() == "studiotest") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel("..", path)
			out = append(out, sourceFile{rel: filepath.ToSlash(rel), file: f})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no source read in %v", dirs)
	}
	return out
}

func imports(f *ast.File) []string {
	var out []string
	for _, spec := range f.Imports {
		p, _ := strconv.Unquote(spec.Path.Value)
		out = append(out, p)
	}
	return out
}

func literals(f *ast.File) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if s, ok := stringLit2(n); ok {
			out = append(out, s)
		}
		return true
	})
	return out
}

func stringLit2(n ast.Node) (string, bool) {
	lit, ok := n.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// TestStudioReachesNoNetworkAndNoStation: no package of Product Studio, nor the issue rules it shares with the
// Factory, imports a network library; only the tracker starts a program (gh, through proc); Product Studio imports none
// of the Factory's stations, uses the ticket station's package only to keep its records, and reads the Factory's
// machine-local policy in one place, to show it. (NoNetworkTest; NothingIsWiredInTest)
func TestStudioReachesNoNetworkAndNoStation(t *testing.T) {
	t.Parallel()
	allowed := []string{"mach/internal/adr", "mach/internal/cli", "mach/internal/config", "mach/internal/docread", "mach/internal/gitx", "mach/internal/issues",
		"mach/internal/issues/rules", "mach/internal/policies", "mach/internal/proc", "mach/internal/refusal", "mach/internal/scan",
		"mach/internal/slice", "mach/internal/store", "mach/internal/work"}
	for _, f := range parsedSources(t, "studio", "issues/rules") {
		for _, p := range imports(f.file) {
			switch {
			case p == "net" || strings.HasPrefix(p, "net/") || p == "crypto/tls":
				t.Errorf("%s imports %s", f.rel, p)
			case p == "mach/internal/proc" && f.rel == "studio/product/blob.go": // git cat-file blob, read as bytes
			case (p == "os/exec" || p == "mach/internal/proc") && !strings.HasPrefix(f.rel, "studio/shape/tracker/"):
				t.Errorf("%s starts programs (%s); only the tracker runs gh", f.rel, p)
			case strings.HasPrefix(p, "mach/") && !strings.HasPrefix(p, "mach/internal/studio") && !slices.Contains(allowed, p):
				t.Errorf("%s imports %s, outside what Product Studio may use", f.rel, p)
			}
		}
		for _, s := range literals(f.file) {
			if strings.Contains(s, "runner.json") && f.rel != "studio/product/validate.go" {
				t.Errorf("%s names the Factory's local policy", f.rel)
			}
		}
		// The ticket station's package only keeps Product Studio's records (0.38.1: keep_records.py).
		ast.Inspect(f.file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "issues" && sel.Sel.Name != "KeepRecords" && slices.Contains(imports(f.file), "mach/internal/issues") {
					t.Errorf("%s uses issues.%s", f.rel, sel.Sel.Name)
				}
			}
			return true
		})
	}
}

// TestTheIssueRulesArePure: the rules Product Studio and the Factory share decide and format; they read no file, run
// nothing and reach nothing. (NothingIsWiredInTest test_issue_rules_is_pure)
func TestTheIssueRulesArePure(t *testing.T) {
	t.Parallel()
	pure := []string{"bytes", "crypto/sha1", "crypto/sha256", "encoding/binary", "encoding/hex", "encoding/json/jsontext", "encoding/json/v2", "errors",
		"fmt", "regexp", "slices", "sort", "strconv", "strings", "unicode", "unicode/utf16", "unicode/utf8"}
	for _, f := range parsedSources(t, "issues/rules") {
		for _, p := range imports(f.file) {
			if !slices.Contains(pure, p) {
				t.Errorf("%s imports %s", f.rel, p)
			}
		}
	}
}

// TestStudioReadsGitAndWritesGitHubOnlyAsItMay: every Git command Product Studio runs is a read (no fetch, push,
// commit, worktree or merge, nothing that moves the product manager's checkout); its gh calls are the issue, label and
// repository verbs it is meant to use, and gh api writes only the sub-issue link and order; nothing deletes, locks,
// transfers or reopens an issue. (NothingIsWiredInTest test_studio_uses_only_the_git_and_gh_commands_it_is_meant_to,
// test_the_hand_off_uses_only_the_gh_calls_it_is_meant_to)
func TestStudioReadsGitAndWritesGitHubOnlyAsItMay(t *testing.T) {
	t.Parallel()
	reads := []string{"rev-parse", "check-ignore", "config", "remote", "symbolic-ref", "ls-tree", "show", "cat-file", "for-each-ref", "diff", "merge-base", "rev-list"}
	runs := map[string]bool{"Run": true, "Out": true, "Raw": true, "Do": true, "Lines": true, "Has": true}
	used := map[string]bool{}
	for _, f := range parsedSources(t, "studio") {
		if !slices.Contains(imports(f.file), "mach/internal/gitx") {
			continue
		}
		// Names holding a gitx.Repo: repo := gitx.At(dir).
		repos := map[string]bool{}
		isAt := func(e ast.Expr) bool {
			call, ok := e.(*ast.CallExpr)
			if !ok {
				return false
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			id, isID := sel.X.(*ast.Ident)
			return isID && id.Name == "gitx" && sel.Sel.Name == "At"
		}
		ast.Inspect(f.file, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
				for i, r := range as.Rhs {
					if id, ok := as.Lhs[i].(*ast.Ident); ok && isAt(r) {
						repos[id.Name] = true
					}
				}
			}
			return true
		})
		ast.Inspect(f.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !runs[sel.Sel.Name] {
				return true
			}
			id, isID := sel.X.(*ast.Ident)
			if !isAt(sel.X) && !(isID && repos[id.Name]) {
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			sub, ok := stringLit2(call.Args[1])
			if !ok {
				t.Errorf("%s runs a Git command named at run time", f.rel)
				return true
			}
			used[sub] = true
			if !slices.Contains(reads, sub) {
				t.Errorf("%s runs git %s, which is not a read Product Studio may make", f.rel, sub)
			}
			return true
		})
	}
	t.Logf("Git commands Product Studio runs: %v", used)
	if len(used) < 4 {
		t.Fatalf("only these Git commands were found, so the source was not read as meant: %v", used)
	}

	gh := parsedSources(t, "studio/shape/tracker")
	verbs := map[string][]string{"issue": {"list", "view", "create", "edit", "comment", "close", "pin"}, "label": {"list", "create"}, "repo": {"view"}}
	found := map[string]bool{}
	for _, f := range gh {
		if f.rel != "studio/shape/tracker/gh.go" {
			continue
		}
		ast.Inspect(f.file, func(n ast.Node) bool {
			var args []ast.Expr
			switch n := n.(type) {
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "read":
					if len(n.Args) > 3 {
						args = n.Args[3:]
					}
				case "write":
					args = n.Args[1:]
				}
			case *ast.CompositeLit:
				args = n.Elts
			}
			var words []string
			for _, a := range args {
				s, ok := stringLit2(a)
				if !ok {
					break
				}
				words = append(words, s)
			}
			if len(words) < 2 {
				return true
			}
			switch allowed, known := verbs[words[0]]; {
			case known:
				found[words[0]+" "+words[1]] = true
				if !slices.Contains(allowed, words[1]) {
					t.Errorf("gh %s %s is not a call Product Studio may make", words[0], words[1])
				}
			case words[0] == "api" && words[1] == "--method":
				if len(words) < 3 || words[2] != "POST" && words[2] != "PATCH" {
					t.Errorf("gh api %v writes more than the sub-issues", words)
					return true
				}
				found["api "+words[2]] = true
			}
			return true
		})
		for _, s := range literals(f.file) {
			for _, never := range []string{"delete", "lock", "transfer", "reopen", "--force", "DELETE", "PUT"} {
				if s == never {
					t.Errorf("gh.go names %q", s)
				}
			}
		}
	}
	for _, want := range []string{"issue create", "issue close", "label create", "repo view", "api POST", "api PATCH"} {
		if !found[want] {
			t.Errorf("gh %s was not found in the tracker's source, so it was not read as meant: %v", want, found)
		}
	}
}

// TestStudioNeverAuthorizesTheFactory: no answer of Product Studio says the Factory may start; the answers that say
// so at all say false. (NothingIsWiredInTest test_report_never_authorizes)
func TestStudioNeverAuthorizesTheFactory(t *testing.T) {
	t.Parallel()
	saidFalse := 0
	for _, f := range parsedSources(t, "studio") {
		ast.Inspect(f.file, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok {
				return true
			}
			key, ok := stringLit2(kv.Key)
			if !ok || key != "factory_authorized" {
				if id, isID := kv.Key.(*ast.Ident); !isID || id.Name != "FactoryAuthorized" {
					return true
				}
			}
			if v, isID := kv.Value.(*ast.Ident); !isID || v.Name != "false" {
				t.Errorf("%s says factory_authorized is not false", f.rel)
			}
			saidFalse++
			return true
		})
	}
	if saidFalse < 10 {
		t.Fatalf("only %d answers say factory_authorized", saidFalse)
	}
}
