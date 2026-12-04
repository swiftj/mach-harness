package scan

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Every fake secret is joined at run time, so no file here holds one (TestThisFileHoldsNoSecret checks it).
var (
	j          = func(parts ...string) string { return strings.Join(parts, "") }
	github     = j("gh", "p_", "Zq7Lm2Xv9Tc4Rb8Nw1Ks6Jd3Hf5Gy0Pa1Qe2")
	githubPAT  = j("github", "_pat_", "11ABCDEFG0", "abcdefghijklmnopqrstuvwxyz0123456789")
	awsID      = j("AK", "IA", "QZ7RTY2WXCV4BNM8")
	awsSecret  = j("wJalr", "XUtnFEMI/K7MDENG/bPxRfiCYzq9Lm2Xv8T")
	slack      = j("xo", "xb-", "123456789012-", "abcdefghijklmnop")
	stripe     = j("sk", "_live_", "4eC39HqLyjWDarjtT1zdp7dc")
	google     = j("AI", "za", "SyD-9tSrke72PouQMnMX-a7eZSW0jkFMBWY")
	jwt        = j("ey", "JhbGciOiJIUzI1NiJ9", ".", "ey", "JzdWIiOiIxMjM0NTY3ODkwIn0", ".", "dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U")
	openai     = j("sk", "-proj-", "Qm4Zr8Lx2Vt7Nc1Pw9Bs3Kd6Hf0Gy5Ja")
	privateKey = j("-----BEGIN ", "RSA PRIVATE", " KEY-----")
	urlPass    = j("hunter", "2Secret")
	generic    = j("q8Zr4LmN2", "vX9tY7wP3kS")
	allValues  = []string{github, githubPAT, awsID, awsSecret, slack, stripe, google, jwt, openai, urlPass, generic}
)

// added is a unified diff that adds these lines to one file.
func added(path string, newFile bool, lines ...string) string {
	head := "diff --git a/" + path + " b/" + path + "\n"
	if newFile {
		head += "new file mode 100644\n--- /dev/null\n"
	} else {
		head += "--- a/" + path + "\n"
	}
	head += "+++ b/" + path + "\n" + fmt.Sprintf("@@ -0,0 +1,%d @@\n", len(lines))
	for _, l := range lines {
		head += "+" + l + "\n"
	}
	return head
}

// changed is a whole-file diff of a manifest from one text to another: every old line removed, every new one added.
// Each side read alone is the whole file, as with full context.
func changed(path, before, after string) string {
	old, new := lines(before), lines(after)
	start := func(n int) int {
		if n == 0 {
			return 0
		}
		return 1
	}
	out := fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,%d @@\n", path, path, path, path, start(len(old)), len(old), start(len(new)), len(new))
	for _, l := range old {
		out += "-" + l + "\n"
	}
	for _, l := range new {
		out += "+" + l + "\n"
	}
	return out
}

type place struct {
	file string
	line int
	kind string
}

func kinds(s Secrets) []place {
	out := []place{}
	for _, c := range s.Candidates {
		out = append(out, place{c.File, c.Line, c.Kind})
	}
	return out
}

func TestEachWellKnownShapeIsFound(t *testing.T) {
	t.Parallel()
	cases := []struct{ line, kind string }{
		{`token = "` + github + `"`, "github-token"}, {"key = '" + githubPAT + "'", "github-token"}, {"id: " + awsID, "aws-access-key-id"},
		{"aws_secret_access_key = " + awsSecret, "aws-secret-access-key"}, {"SLACK=" + slack, "slack-token"},
		{"stripe.api_key = '" + stripe + "'", "stripe-live-key"}, {"maps('" + google + "')", "google-api-key"}, {"auth: Bearer " + jwt, "jwt"},
		{"client = OpenAI(api_key='" + openai + "')", "api-key"}, {privateKey, "private-key"},
		{"DATABASE_URL = 'postgres://app:" + urlPass + "@db.internal:5432/app'", "url-password"},
		{`client_secret = "` + generic + `"`, "assigned-secret"},
	}
	for _, c := range cases {
		got := kinds(FindSecrets(added("src/settings.py", true, "import os", c.line)))
		if !slices.Contains(got, place{"src/settings.py", 2, c.kind}) {
			t.Errorf("%s: %q found %v", c.kind, c.line, got)
		}
	}
}

func TestAPreviewNeverHoldsTheValue(t *testing.T) {
	t.Parallel()
	var ls []string
	for n, v := range allValues {
		switch v {
		case urlPass:
			ls = append(ls, "url = 'https://user:"+urlPass+"@example.org/'")
		case awsSecret:
			ls = append(ls, "aws_secret_access_key = "+awsSecret)
		default:
			ls = append(ls, fmt.Sprintf(`secret_%d = "%s"`, n, v))
		}
	}
	result := FindSecrets(added("src/settings.py", true, append(ls, privateKey)...))
	if len(result.Candidates) < len(allValues) {
		t.Fatalf("found %d candidates: %v", len(result.Candidates), kinds(result))
	}
	text, _ := json.Marshal(result)
	for _, v := range allValues {
		if strings.Contains(string(text), v[:8]) {
			t.Errorf("more than four characters of %q are in the answer", v[:4])
		}
	}
	for _, c := range result.Candidates {
		if !strings.HasSuffix(c.Preview, Mask) || len([]rune(c.Preview)) > 4+len(Mask) {
			t.Errorf("preview %q", c.Preview)
		}
	}
}

func TestOnlyAddedLinesCount(t *testing.T) {
	t.Parallel()
	diff := "diff --git a/a.py b/a.py\n--- a/a.py\n+++ b/a.py\n@@ -1,2 +1,2 @@\n context = '" + github + "'\n-old = '" + stripe + "'\n+new = 1\n"
	if got := FindSecrets(diff).Candidates; len(got) != 0 {
		t.Fatal(got)
	}
}

func TestPlaceholdersAndEnvironmentReadsAreSkippedAndSayWhichRule(t *testing.T) {
	t.Parallel()
	result := FindSecrets(added("src/app.py", true, `password = "changeme-changeme-123"`, `api_key = "<your-api-key-goes-here>"`,
		`token = "${GITHUB_TOKEN_FROM_ENVIRONMENT}"`, `secret = os.environ["APP_SECRET_VALUE_LONG"]`, `secret_key = "xxxxxxxxxxxxxxxxxxxxxxxx"`,
		j("AK", "IA", "IOSFODNN7EXAMPLE"), `password = "short1"`, `auth_token = "aaaaaaaaaaaaaaaaaaaaaaaa"`))
	if len(result.Candidates) != 0 {
		t.Fatal(kinds(result))
	}
	rules := map[string]bool{}
	for _, s := range result.Skipped {
		rules[s.SkippedBy] = true
	}
	for _, want := range []string{"placeholder", "short-value", "low-entropy"} {
		if !rules[want] {
			t.Errorf("no candidate was skipped by %s: %v", want, rules)
		}
	}
}

func TestLockFilesAndTestPathsSkipOnlyTheGenericRule(t *testing.T) {
	t.Parallel()
	integrity := `integrity_token "sha512-Zq7Lm2Xv9Tc4Rb8Nw1Ks6Jd3Hf5Gy0Pa1Qe2"`
	lock := FindSecrets(added("package-lock.json", true, `"secret_token": "`+generic+`"`, integrity))
	if len(lock.Candidates) != 0 || len(lock.Skipped) == 0 || lock.Skipped[0].SkippedBy != "lockfile" {
		t.Fatalf("%+v", lock)
	}
	fixture := FindSecrets(added("tests/fixtures/keys.py", true, `secret = "`+generic+`"`, `token = "`+github+`"`))
	if got := kinds(fixture); !reflect.DeepEqual(got, []place{{"tests/fixtures/keys.py", 2, "github-token"}}) {
		t.Fatalf("a specific shape is never skipped for being in a test: %v", got)
	}
	if len(fixture.Skipped) != 1 || fixture.Skipped[0].SkippedBy != "test-path" {
		t.Fatal(fixture.Skipped)
	}
}

func TestBareAssignmentsCountInEnvAndConfigFilesOnly(t *testing.T) {
	t.Parallel()
	if got := kinds(FindSecrets(added(".env", true, "SESSION_SECRET="+generic))); !reflect.DeepEqual(got, []place{{".env", 1, "assigned-secret"}}) {
		t.Error(got)
	}
	if got := kinds(FindSecrets(added("config/app.yaml", true, "api_key: "+generic))); !reflect.DeepEqual(got, []place{{"config/app.yaml", 1, "assigned-secret"}}) {
		t.Error(got)
	}
	if got := kinds(FindSecrets(added("src/notes.md", true, "session_secret = "+generic))); len(got) != 0 {
		t.Error(got)
	}
}

func TestTheSameDiffGivesTheSameAnswerSorted(t *testing.T) {
	t.Parallel()
	diff := added("b.py", true, "t = '"+github+"'") + added("a.py", true, "k = '"+stripe+"'", privateKey)
	first := FindSecrets(diff)
	if !reflect.DeepEqual(first, FindSecrets(diff)) {
		t.Fatal("two scans of one diff differ")
	}
	var files []string
	for _, c := range first.Candidates {
		files = append(files, c.File)
	}
	if !reflect.DeepEqual(files, []string{"a.py", "a.py", "b.py"}) {
		t.Fatal(files)
	}
}

func TestBoundedAndSaysSo(t *testing.T) {
	t.Parallel()
	var ls []string
	for n := 0; n < MaxSecrets+5; n++ {
		ls = append(ls, fmt.Sprintf("t%d = '%s%02d'", n, github[:len(github)-2], n))
	}
	r := FindSecrets(added("many.py", true, ls...))
	if len(r.Candidates) != MaxSecrets || !r.Truncated || r.Total != MaxSecrets+5 {
		t.Fatalf("%d %v %d", len(r.Candidates), r.Truncated, r.Total)
	}
}

func TestFreeTextIsChecked(t *testing.T) {
	t.Parallel()
	if got := InText("It is only " + github + ", a test key."); !reflect.DeepEqual(got, []string{"github-token"}) {
		t.Error(got)
	}
	if got := InText("The token at src/a.py:3 (github-token, ghp_****) is real."); len(got) != 0 {
		t.Error(got)
	}
	if got := MaskText("say " + github + " twice " + github); strings.Contains(got, github) || !strings.Contains(got, "<redacted>") {
		t.Error(got)
	}
}

func TestPlainDiffsAndHunksWithSeveralFiles(t *testing.T) {
	t.Parallel()
	diff := "--- a/one.py\n+++ b/one.py\n@@ -1,1 +1,2 @@\n x = 1\n+t = '" + github + "'\n" +
		"--- a/two.py\n+++ b/two.py\n@@ -5,0 +6 @@\n+k = '" + stripe + "'\n"
	want := []place{{"one.py", 2, "github-token"}, {"two.py", 6, "stripe-live-key"}}
	if got := kinds(FindSecrets(diff)); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestThisFileHoldsNoSecret(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"scan_test.go"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := FindSecrets(added(name, true, lines(string(data))...)).Candidates; len(got) != 0 {
			t.Errorf("%s: %v", name, got)
		}
		for _, v := range allValues {
			if strings.Contains(string(data), v) {
				t.Errorf("%s holds a fake secret whole", name)
			}
		}
	}
}

func TestRiskFloorComesFromTheLabels(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		labels []string
		want   string
	}{
		{[]string{"bug", "risk-high"}, ""}, {nil, ""}, {[]string{"security-scan", "risk-medium"}, "Medium"},
		{[]string{"security-scan"}, "Medium"}, {[]string{"Security-Scan", "risk-high"}, "High"},
	} {
		if got := RiskFloor(c.labels); got != c.want {
			t.Errorf("%v: %q, want %q", c.labels, got, c.want)
		}
	}
}

// dep is a dependency as the Python tests compare them: name, version, change, old version, dev ("" for null).
type row struct{ name, version, change, old, dev string }

func rows(t *testing.T, path, before, after string) []row {
	t.Helper()
	return rowsOf(FindDependencies(changed(path, before, after)))
}

func rowsOf(d Dependencies) []row {
	out := []row{}
	for _, x := range d.Dependencies {
		dev := ""
		if x.Dev != nil {
			dev = fmt.Sprint(*x.Dev)
		}
		out = append(out, row{x.Name, deref(x.Version), x.Change, deref(x.OldVersion), dev})
	}
	return out
}

func same(t *testing.T, got, want []row, sorted bool) {
	t.Helper()
	if sorted {
		less := func(a, b row) int { return strings.Compare(a.name, b.name) }
		slices.SortFunc(got, less)
		slices.SortFunc(want, less)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestPackageJSONSections(t *testing.T) {
	t.Parallel()
	before := "{\n  \"dependencies\": {\n    \"left-pad\": \"1.0.0\"\n  },\n  \"devDependencies\": {\n  }\n}\n"
	after := "{\n  \"dependencies\": {\n    \"left-pad\": \"1.3.0\",\n    \"expresss\": \"^4.18.0\"\n  },\n  \"devDependencies\": {\n    \"jest\": \"29.7.0\"\n  },\n" +
		"  \"peerDependencies\": {\n    \"react\": \">=18\"\n  },\n  \"optionalDependencies\": {\n    \"fsevents\": \"2.3.3\"\n  }\n}\n"
	result := FindDependencies(changed("web/package.json", before, after))
	same(t, rowsOf(result), []row{{"expresss", "^4.18.0", "added", "", "false"}, {"fsevents", "2.3.3", "added", "", "false"},
		{"jest", "29.7.0", "added", "", "true"}, {"left-pad", "1.3.0", "changed", "1.0.0", "false"}, {"react", ">=18", "added", "", "false"}}, false)
	first := result.Dependencies[0]
	if first.Ecosystem != "npm" || first.Manifest != "web/package.json" || first.Scope != "dependencies" {
		t.Fatalf("%+v", first)
	}
	if len(result.Flagged()) != 4 {
		t.Fatalf("the development-only jest is not flagged: %v", result.Flagged())
	}
}

func TestRequirementsAndConstraints(t *testing.T) {
	t.Parallel()
	same(t, rows(t, "requirements.txt", "requests==2.30.0\n", "# pinned\nrequests==2.31.0\nDjango>=4.2,<5\n-r base.txt\nflask\n"),
		[]row{{"Django", ">=4.2,<5", "added", "", "false"}, {"flask", "", "added", "", "false"}, {"requests", "==2.31.0", "changed", "==2.30.0", "false"}}, false)
	same(t, rows(t, "requirements-dev.txt", "", "pytest==8.0.0\n"), []row{{"pytest", "==8.0.0", "added", "", "true"}}, false)
	same(t, rows(t, "constraints.txt", "", "urllib3<3\n"), []row{{"urllib3", "<3", "added", "", "false"}}, false)
}

func TestPyprojectPEP621PoetryAndGroups(t *testing.T) {
	t.Parallel()
	after := "[project]\nname = \"x\"\ndependencies = [\n  \"httpx>=0.27\",\n  \"pydantic==2.7.0\",\n]\n\n[project.optional-dependencies]\ndev = [\"ruff==0.4.0\"]\n" +
		"cli = [\"click\"]\n\n[dependency-groups]\ntest = [\"pytest>=8\"]\n\n[tool.poetry.dependencies]\npython = \"^3.11\"\nrich = \"^13.0\"\n" +
		"numpy = {version = \"1.26.4\", optional = true}\n\n[tool.poetry.group.dev.dependencies]\nmypy = \"^1.10\"\n"
	same(t, rows(t, "pyproject.toml", "[project]\nname = \"x\"\n", after), []row{{"click", "", "added", "", ""}, {"httpx", ">=0.27", "added", "", "false"},
		{"mypy", "^1.10", "added", "", "true"}, {"numpy", "1.26.4", "added", "", "false"}, {"pydantic", "==2.7.0", "added", "", "false"},
		{"pytest", ">=8", "added", "", "true"}, {"rich", "^13.0", "added", "", "false"}, {"ruff", "==0.4.0", "added", "", "true"}}, true)
}

func TestPipfileSetupCfgAndSetupPy(t *testing.T) {
	t.Parallel()
	same(t, rows(t, "Pipfile", "[packages]\n", "[packages]\nrequests = \"*\"\n\n[dev-packages]\npytest = {version = \"==8.0\"}\n"),
		[]row{{"pytest", "==8.0", "added", "", "true"}, {"requests", "*", "added", "", "false"}}, false)
	same(t, rows(t, "setup.cfg", "[options]\ninstall_requires =\n    attrs\n", "[options]\ninstall_requires =\n    attrs>=23\n    cattrs\ntests_require =\n    hypothesis\n"),
		[]row{{"attrs", ">=23", "changed", "", "false"}, {"cattrs", "", "added", "", "false"}, {"hypothesis", "", "added", "", "true"}}, false)
	same(t, rows(t, "setup.py", "setup(\n)\n", "setup(\n    install_requires=[\n        'six>=1.16',\n    ],\n    tests_require=['nose'],\n)\n"),
		[]row{{"nose", "", "added", "", "true"}, {"six", ">=1.16", "added", "", "false"}}, false)
}

func TestGoMod(t *testing.T) {
	t.Parallel()
	same(t, rows(t, "go.mod", "module x\n\nrequire (\n\tgithub.com/a/b v1.0.0\n)\n",
		"module x\n\nrequire (\n\tgithub.com/a/b v1.1.0\n\tgolang.org/x/text v0.14.0 // indirect\n)\n\nrequire github.com/c/d v2.0.0\n"),
		[]row{{"github.com/a/b", "v1.1.0", "changed", "v1.0.0", "false"}, {"github.com/c/d", "v2.0.0", "added", "", "false"},
			{"golang.org/x/text", "v0.14.0", "added", "", "false"}}, false)
}

func TestCargoToml(t *testing.T) {
	t.Parallel()
	after := "[package]\nname = \"x\"\n\n[dependencies]\nserde = { version = \"1.0.200\", features = [\"derive\"] }\nrand = \"0.8\"\n\n" +
		"[dev-dependencies]\nproptest = \"1\"\n\n[dependencies.tokio]\nversion = \"1.37\"\n"
	same(t, rows(t, "Cargo.toml", "[package]\nname = \"x\"\n", after), []row{{"proptest", "1", "added", "", "true"}, {"rand", "0.8", "added", "", "false"},
		{"serde", "1.0.200", "added", "", "false"}, {"tokio", "1.37", "added", "", "false"}}, true)
}

func TestGemfile(t *testing.T) {
	t.Parallel()
	same(t, rows(t, "Gemfile", "source 'https://rubygems.org'\n",
		"source 'https://rubygems.org'\ngem 'rails', '~> 7.1'\ngroup :development, :test do\n  gem 'rspec-rails'\nend\ngem 'pg'\n"),
		[]row{{"pg", "", "added", "", "false"}, {"rails", "~> 7.1", "added", "", "false"}, {"rspec-rails", "", "added", "", "true"}}, false)
}

func TestPomAndGradle(t *testing.T) {
	t.Parallel()
	pom := "<project>\n<dependencies>\n<dependency>\n  <groupId>org.slf4j</groupId>\n  <artifactId>slf4j-api</artifactId>\n  <version>2.0.13</version>\n</dependency>\n" +
		"<dependency>\n  <groupId>junit</groupId>\n  <artifactId>junit</artifactId>\n  <version>4.13.2</version>\n  <scope>test</scope>\n</dependency>\n" +
		"</dependencies>\n</project>\n"
	same(t, rows(t, "pom.xml", "<project>\n</project>\n", pom),
		[]row{{"junit:junit", "4.13.2", "added", "", "true"}, {"org.slf4j:slf4j-api", "2.0.13", "added", "", "false"}}, false)
	gradle := "dependencies {\n    implementation 'com.google.guava:guava:33.2.0-jre'\n    testImplementation(\"org.junit.jupiter:junit-jupiter:5.10.2\")\n" +
		"    api group: 'io.netty', name: 'netty-all', version: '4.1.110.Final'\n}\n"
	same(t, rows(t, "app/build.gradle.kts", "dependencies {\n}\n", gradle),
		[]row{{"com.google.guava:guava", "33.2.0-jre", "added", "", "false"}, {"io.netty:netty-all", "4.1.110.Final", "added", "", "false"},
			{"org.junit.jupiter:junit-jupiter", "5.10.2", "added", "", "true"}}, false)
}

func TestComposerAndCsproj(t *testing.T) {
	t.Parallel()
	same(t, rows(t, "composer.json", "{\n  \"require\": {\n    \"php\": \">=8.1\"\n  }\n}\n",
		"{\n  \"require\": {\n    \"php\": \">=8.2\",\n    \"guzzlehttp/guzzle\": \"^7.8\"\n  },\n  \"require-dev\": {\n    \"phpunit/phpunit\": \"^10\"\n  }\n}\n"),
		[]row{{"guzzlehttp/guzzle", "^7.8", "added", "", "false"}, {"phpunit/phpunit", "^10", "added", "", "true"}}, false)
	csproj := "<Project>\n  <ItemGroup>\n    <PackageReference Include=\"Newtonsoft.Json\" Version=\"13.0.3\" />\n" +
		"    <PackageReference Include=\"StyleCop.Analyzers\" Version=\"1.1.118\" PrivateAssets=\"all\" />\n" +
		"    <PackageReference Include=\"Serilog\">\n      <Version>3.1.1</Version>\n    </PackageReference>\n  </ItemGroup>\n</Project>\n"
	same(t, rows(t, "src/App/App.csproj", "<Project>\n</Project>\n", csproj),
		[]row{{"Newtonsoft.Json", "13.0.3", "added", "", "false"}, {"Serilog", "3.1.1", "added", "", "false"}, {"StyleCop.Analyzers", "1.1.118", "added", "", "true"}}, false)
}

func TestALockFileChangedAloneIsNamed(t *testing.T) {
	t.Parallel()
	diff := added("web/yarn.lock", false, "left-pad@1.3.0:") + added("go.sum", false, "x v1 h1:abc=") + changed("go.mod", "module x\n", "module x\ngo 1.22\n")
	r := FindDependencies(diff)
	if !reflect.DeepEqual(r.LockfileOnly, []string{"web/yarn.lock"}) || len(r.Dependencies) != 0 {
		t.Fatalf("go.sum moved with go.mod; yarn.lock alone: %+v", r)
	}
}

func TestRemovedDependenciesAndPartialContext(t *testing.T) {
	t.Parallel()
	same(t, rows(t, "requirements.txt", "requests==2.31.0\nsix\n", "requests==2.31.0\n"), []row{}, false)
	partial := "diff --git a/package.json b/package.json\n--- a/package.json\n+++ b/package.json\n@@ -40,2 +40,3 @@\n     \"a\": \"1\",\n+    \"b\": \"2\",\n     \"c\": \"3\"\n"
	if got := FindDependencies(partial).Dependencies; len(got) != 0 {
		t.Fatalf("with no section in sight nothing is guessed: %v", got)
	}
}

func TestDependenciesDeterministicAndBounded(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for n := 0; n < MaxDependencies+3; n++ {
		fmt.Fprintf(&b, "pkg%d==%d.0\n", n, n)
	}
	diff := changed("requirements.txt", "", b.String())
	first := FindDependencies(diff)
	if !reflect.DeepEqual(first, FindDependencies(diff)) {
		t.Fatal("two scans of one diff differ")
	}
	if len(first.Dependencies) != MaxDependencies || !first.Truncated || first.Total != MaxDependencies+3 {
		t.Fatalf("%d %v %d", len(first.Dependencies), first.Truncated, first.Total)
	}
}

func TestAnswersKeepTheirFieldNames(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(FindDependencies(changed("go.mod", "", "require x v1\n")))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"lockfile_only":[]`, `"old_version":null`, `"dev":false`, `"manifests":["go.mod"]`} {
		if !strings.Contains(string(data), field) {
			t.Errorf("%s not in %s", field, data)
		}
	}
	data, _ = json.Marshal(FindSecrets(""))
	if string(data) != `{"version":1,"candidates":[],"truncated":false,"total":0,"skipped":[],"skipped_total":0}` {
		t.Error(string(data))
	}
}
