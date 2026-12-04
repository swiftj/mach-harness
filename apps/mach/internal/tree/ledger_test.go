package tree

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The ledger, apps/mach/ported.txt, says for each Python test class of 0.38.1 which Go tests replace it, or why it
// was dropped. This test holds every line to its form and to what exists: the Python class in tests/, and each Go test
// function in the package it names. It does not fail while Python classes are not on any line yet (the rewrite is
// under way); it says how many, and where most of them are.

var (
	// tests/test_x.py::Class -> internal/pkg TestA, TestB[; internal/other TestC]   or   tests/test_x.py::Class -> dropped: why
	ledgerLineRE  = regexp.MustCompile(`^(tests/test_[A-Za-z0-9_]+\.py)::([A-Za-z_][A-Za-z0-9_]*) -> (?:dropped: (\S.*)|(` + ledgerGroup + `(?:; ` + ledgerGroup + `)*))$`)
	ledgerGroupRE = regexp.MustCompile(`^` + ledgerGroup + `$`)
	pyClassRE     = regexp.MustCompile(`^class ([A-Za-z_][A-Za-z0-9_]*)\s*[(:]`)
	pyTestRE      = regexp.MustCompile(`^\s+(?:async\s+)?def test`)
	goTestRE      = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]*)\(`)
)

// ledgerGroup is one package's tests on a ledger line: internal/pkg TestA, TestB.
const ledgerGroup = `internal/[a-z0-9_/]+ Test[A-Za-z0-9_]*(?:, Test[A-Za-z0-9_]*)*`

const (
	repoRoot   = "../../../.."
	ledgerPath = "../../ported.txt"
)

// pythonTestClasses is every top-level class of each tests/test_*.py, and which of them hold a test method.
func pythonTestClasses(t *testing.T) (all map[string]bool, withTests map[string]bool) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot, "tests", "test_*.py"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Python tests found under %s: %v", filepath.Join(repoRoot, "tests"), err)
	}
	all, withTests = map[string]bool{}, map[string]bool{}
	for _, file := range files {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		name := "tests/" + filepath.Base(file)
		current := ""
		lines := bufio.NewScanner(f)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			line := lines.Text()
			if m := pyClassRE.FindStringSubmatch(line); m != nil {
				current = name + "::" + m[1]
				all[current] = true
				continue
			}
			if strings.HasPrefix(line, "def ") || strings.HasPrefix(line, "async def ") {
				current = "" // the class ended at a function of the module (a string's lines may start at column 0 too)
			}
			if current != "" && pyTestRE.MatchString(line) {
				withTests[current] = true
			}
		}
		f.Close()
		if err := lines.Err(); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	return all, withTests
}

// goTests is the test functions of one package folder (not its sub-packages).
func goTests(t *testing.T, cache map[string]map[string]bool, pkg string) map[string]bool {
	t.Helper()
	if found, ok := cache[pkg]; ok {
		return found
	}
	found := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join("..", "..", pkg, "*_test.go"))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range goTestRE.FindAllStringSubmatch(string(data), -1) {
			found[m[1]] = true
		}
	}
	cache[pkg] = found
	return found
}

func TestLedger(t *testing.T) {
	data, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	all, withTests := pythonTestClasses(t)
	packages := map[string]map[string]bool{}
	accounted := map[string]bool{}
	for i, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		at := fmt.Sprintf("ported.txt:%d", i+1)
		if strings.TrimSpace(line) == "" {
			t.Errorf("%s: an empty line", at)
			continue
		}
		m := ledgerLineRE.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("%s: not 'tests/test_x.py::Class -> internal/pkg TestName[, TestOther][; internal/other TestName]' or '... -> dropped: why': %s", at, line)
			continue
		}
		class := m[1] + "::" + m[2]
		if !all[class] {
			t.Errorf("%s: %s is not a class in %s", at, m[2], m[1])
		}
		if accounted[class] {
			t.Errorf("%s: %s is on an earlier line too; one line per class", at, class)
		}
		accounted[class] = true
		if m[4] == "" {
			continue // dropped, with its reason
		}
		for _, group := range strings.Split(m[4], "; ") {
			if !ledgerGroupRE.MatchString(group) {
				t.Errorf("%s: cannot read %q", at, group)
				continue
			}
			pkg, names, _ := strings.Cut(group, " ")
			if _, err := os.Stat(filepath.Join("..", "..", pkg)); err != nil {
				t.Errorf("%s: there is no package %s", at, pkg)
				continue
			}
			have := goTests(t, packages, pkg)
			for _, name := range strings.Split(names, ", ") {
				if !have[name] {
					t.Errorf("%s: %s has no test %s", at, pkg, name)
				}
			}
		}
	}

	// Not a failure yet: the Python test classes no line accounts for.
	missing := map[string]int{}
	total := 0
	for class := range withTests {
		if !accounted[class] {
			file, _, _ := strings.Cut(class, "::")
			missing[file]++
			total++
		}
	}
	files := make([]string, 0, len(missing))
	for f := range missing {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool {
		if missing[files[i]] != missing[files[j]] {
			return missing[files[i]] > missing[files[j]]
		}
		return files[i] < files[j]
	})
	t.Logf("the ledger accounts for %d of %d Python test classes; %d are on no line yet, in %d files", len(withTests)-total, len(withTests), total, len(files))
	for i, f := range files {
		if i == 15 {
			t.Logf("  and %d more files", len(files)-15)
			break
		}
		t.Logf("  %4d  %s", missing[f], f)
	}
}
