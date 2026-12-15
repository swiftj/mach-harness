package changesize_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"mach/internal/changesize"
	"mach/internal/testkit"
)

var rules = changesize.Rules{Specs: []string{"specs/slices/SLICE-009-orders.md"}, RecordsDir: "docs/changes", ADRDir: "docs/adr"}

func TestEachFileFallsInTheGroupItsPathSays(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		// Java with Gradle or Maven
		"src/main/java/com/shop/orders/OrderService.java":             changesize.Product,
		"src/main/resources/application.yml":                          changesize.Product,
		"src/test/java/com/shop/orders/OrderServiceTest.java":         changesize.Tests,
		"src/test/java/com/shop/orders/OrderFixtures.java":            changesize.Tests,
		"src/integrationTest/java/com/shop/orders/OrdersApiIT.java":   changesize.Tests,
		"src/integrationTest/java/com/shop/orders/support/Stubs.java": changesize.Tests,
		"src/main/resources/db/migration/V12__orders.sql":             changesize.Migrations,
		"db/migrate/20261201_create_orders.rb":                        changesize.Migrations,
		"api/openapi.yaml":                                            changesize.Contracts,
		"contracts/orders.yaml":                                       changesize.Contracts,
		"proto/orders.proto":                                          changesize.Contracts,
		"build.gradle.kts":                                            changesize.Config,
		"pom.xml":                                                     changesize.Config,
		"gradle/libs.versions.toml":                                   changesize.Config,
		"gradle.lockfile":                                             changesize.Generated,
		// JavaScript and TypeScript
		"web/src/components/OrderList.tsx":         changesize.Product,
		"web/src/components/OrderList.test.tsx":    changesize.Tests,
		"web/src/__tests__/orders.ts":              changesize.Tests,
		"e2e/checkout.ts":                          changesize.Tests,
		"web/src/__snapshots__/List.test.tsx.snap": changesize.Generated,
		"package-lock.json":                        changesize.Generated,
		"package.json":                             changesize.Config,
		"tsconfig.json":                            changesize.Config,
		"dist/bundle.js":                           changesize.Generated,
		"src/api/generated/client.ts":              changesize.Generated,
		// Go, Python, Rust, C#, Ruby
		"internal/orders/orders.go":       changesize.Product,
		"internal/orders/orders_test.go":  changesize.Tests,
		"vendor/github.com/x/y/y.go":      changesize.Generated,
		"orders/service.py":               changesize.Product,
		"tests/test_orders.py":            changesize.Tests,
		"tests/conftest.py":               changesize.Tests,
		"src/lib.rs":                      changesize.Product,
		"tests/orders.rs":                 changesize.Tests,
		"Cargo.lock":                      changesize.Generated,
		"Shop.Orders/OrderService.cs":     changesize.Product,
		"Shop.Orders.Tests/OrderTests.cs": changesize.Tests,
		"app/models/order.rb":             changesize.Product,
		"spec/models/order_spec.rb":       changesize.Tests,
		// MACH's own records, and docs
		"specs/slices/SLICE-009-orders.md":   changesize.Records,
		"specs/slices/SLICE-009-orders.json": changesize.Records,
		"docs/changes/LOCAL-014.md":          changesize.Records,
		"docs/adr/ADR-0007-queues.md":        changesize.Records,
		".factory/config.json":               changesize.Records,
		"README.md":                          changesize.Docs,
		"docs/guide/orders.md":               changesize.Docs,
		"Makefile":                           changesize.Config,
		".github/workflows/ci.yml":           changesize.Config,
		"design/logo.png":                    changesize.Other,
	}
	for p, want := range cases {
		if got := changesize.Classify(p, rules); got != want {
			t.Errorf("%s is %s, want %s", p, got, want)
		}
	}
}

func TestAChangeIsMeasuredByGroupWithBinaryFilesAsFilesWithNoLines(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	base := p.Git("rev-parse", "HEAD")
	p.Write("src/main/java/Orders.java", lines(30))
	p.Write("src/test/java/OrdersTest.java", lines(50))
	p.Write("specs/slices/SLICE-009-orders.md", lines(20))
	p.Write("api/openapi.yaml", lines(10))
	p.Write("design/logo.png", "\x89PNG\x00\x00binary\x00")
	p.Write("README.md", "# A scratch project\nmore\n") // one line added, none deleted
	head := p.Commit("The change")

	s, err := changesize.Measure(context.Background(), p.Dir, base, head, rules)
	if err != nil {
		t.Fatal(err)
	}
	if s.Totals.Files != 6 || s.Totals.Added != 111 || s.Totals.Deleted != 0 || s.Totals.Lines != 111 {
		t.Fatalf("totals = %+v", s.Totals)
	}
	want := map[string]changesize.Count{
		changesize.Product:   {Files: 1, Added: 30, Lines: 30},
		changesize.Tests:     {Files: 1, Added: 50, Lines: 50},
		changesize.Records:   {Files: 1, Added: 20, Lines: 20},
		changesize.Contracts: {Files: 1, Added: 10, Lines: 10},
		changesize.Docs:      {Files: 1, Added: 1, Lines: 1},
		changesize.Other:     {Files: 1},
	}
	for _, g := range changesize.Groups {
		if got := s.Totals.Of(g); got != want[g] {
			t.Errorf("%s = %+v, want %+v", g, got, want[g])
		}
	}
	if other := s.Group(changesize.Other).Files; len(other) != 1 || !other[0].Binary {
		t.Errorf("the picture is listed as %+v, want one binary file", other)
	}
	if s.Totals.Sentence() != "30 lines of product code in 1 file. The other 81 lines are tests (50), API contracts and schemas (10), "+
		"this slice's spec and MACH's records (20) and docs (1)." {
		t.Errorf("sentence = %q", s.Totals.Sentence())
	}
}

func TestARenameCountsOnceAtItsNewPath(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	p.Write("src/Old.java", lines(40))
	base := p.Commit("Before")
	p.Git("mv", "src/Old.java", "src/New.java")
	head := p.Commit("Renamed")
	s, err := changesize.Measure(context.Background(), p.Dir, base, head, rules)
	if err != nil {
		t.Fatal(err)
	}
	files := s.Group(changesize.Product).Files
	if s.Totals.Files != 1 || len(files) != 1 || files[0].Path != "src/New.java" {
		t.Fatalf("a rename was measured as %+v", s.Groups)
	}
}

func TestAGroupListsAtMostMaxListedFilesAndCountsTheRest(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	for i := range changesize.MaxListed + 7 {
		fmt.Fprintf(&out, "2\t0\tsrc/f%03d.go\x00", i)
	}
	s := changesize.FromNumstat([]byte(out.String()), "a", "b", rules)
	g := s.Group(changesize.Product)
	if len(g.Files) != changesize.MaxListed || g.NotListed != 7 || g.Count.Files != changesize.MaxListed+7 {
		t.Fatalf("listed %d, not listed %d, counted %d", len(g.Files), g.NotListed, g.Count.Files)
	}
}

func TestProductFilesAreReadInTheOrderOfThePlansTasks(t *testing.T) {
	t.Parallel()
	plan := "## Tasks\n\n- [ ] T1 [test] Tests for the order total (FR-1)\n- [ ] T2 [impl] The order total `src/Total.java` (FR-1)\n" +
		"- [ ] T3 [impl] The order list (FR-2)\n\n## File touch map\n\n| File | Change | Tasks |\n|---|---|---|\n" +
		"| `src/List.java` | new | T3 |\n| `src/Total.java` | change | T2, T3 |\n"
	numstat := "5\t1\tsrc/List.java\x00" + "9\t0\tsrc/Total.java\x00" + "3\t0\tsrc/Extra.java\x00" + "20\t0\tsrc/test/TotalTest.java\x00"
	s := changesize.FromNumstat([]byte(numstat), "a", "b", rules)
	got := s.ByTask(changesize.PlanTasks(plan))
	var shape []string
	for _, tf := range got {
		var names []string
		for _, f := range tf.Files {
			names = append(names, f.Path)
		}
		shape = append(shape, tf.Task+":"+strings.Join(names, ","))
	}
	if want := "T2:src/Total.java T3:src/List.java :src/Extra.java"; strings.Join(shape, " ") != want {
		t.Fatalf("reading order = %q, want %q", strings.Join(shape, " "), want)
	}
	if got[len(got)-1].Title != changesize.NotInPlan {
		t.Errorf("the files the plan does not name are titled %q", got[len(got)-1].Title)
	}
}

func TestNumbersHaveThousandsSeparators(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 39000: "39,000", 1234567: "1,234,567", -4500: "-4,500"} {
		if got := changesize.Thousands(n); got != want {
			t.Errorf("Thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

func lines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}
