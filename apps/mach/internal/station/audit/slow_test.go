package audit

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mach/internal/config"
	"mach/internal/store"
)

func flagsOf(dir, command string) [][2]string {
	var out [][2]string
	for _, f := range Findings(command, dir) {
		out = append(out, [2]string{f.Flag, f.Tool})
	}
	return out
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEachFlagIsFoundWithWhatToWriteInstead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cases := map[string][3]string{
		"./gradlew :mock-range-service:test --rerun": {"--rerun", "Gradle", "./gradlew :mock-range-service:test"},
		"gradle test --rerun-tasks":                  {"--rerun-tasks", "Gradle", "gradle test"},
		"./gradlew build --no-build-cache":           {"--no-build-cache", "Gradle", "./gradlew build"},
		"./gradlew check --no-daemon":                {"--no-daemon", "Gradle", "./gradlew check"},
		"./gradlew clean test":                       {"clean", "Gradle", "./gradlew test"},
		"./gradlew :app:clean :app:build":            {"clean", "Gradle", "./gradlew :app:build"},
		"mvn -q clean test":                          {"clean", "Maven", "mvn -q test"},
		"./mvnw clean verify":                        {"clean", "Maven", "./mvnw verify"},
		"mvn clean install":                          {"clean", "Maven", "mvn install"},
		"go test -count=1 ./...":                     {"-count=1", "Go", "go test ./..."},
		"go test -count 1 ./...":                     {"-count=1", "Go", "go test ./..."},
		"npx jest --no-cache":                        {"--no-cache", "Jest", "npx jest"},
		"pnpm exec jest --no-cache --ci":             {"--no-cache", "Jest", "pnpm exec jest --ci"},
		"python3 -m pytest -q --cache-clear":         {"--cache-clear", "pytest", "python3 -m pytest -q"},
		"pytest --cache-clear":                       {"--cache-clear", "pytest", "pytest"},
		"cargo clean && cargo test":                  {"cargo clean", "Cargo", "cargo test"},
	}
	for command, want := range cases {
		found := Findings(command, dir)
		if len(found) != 1 || found[0].Flag != want[0] || found[0].Tool != want[1] || found[0].Instead != want[2] || found[0].Where != "" {
			t.Errorf("%s: %+v", command, found)
		}
	}
	found := Findings("./gradlew clean test --rerun --no-daemon", dir)
	var flags []string
	for _, f := range found {
		flags = append(flags, f.Flag)
		if f.Instead != "./gradlew test" {
			t.Errorf("the fix drops all three: %q", f.Instead)
		}
	}
	slices.Sort(flags)
	if !slices.Equal(flags, []string{"--no-daemon", "--rerun", "clean"}) {
		t.Error(flags)
	}
}

func TestWhatIsNotFlagged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, command := range []string{"./gradlew test", "./gradlew test clean", "./gradlew clean", "./gradlew clean assemble", "./gradlew cleanTest test",
		"mvn clean package -DskipTests", "mvn clean", "mvn test", "docker build --no-cache .", "npm ci --no-daemon", "go build -count=1",
		"go test -count=3 ./...", "echo --rerun", "make clean test", "cargo test", "eslint --no-cache .", "python3 -m unittest --cache-clear",
		"", "builtin:python-syntax", "unbalanced 'quote --rerun"} {
		if got := flagsOf(dir, command); len(got) != 0 {
			t.Errorf("%q: %v", command, got)
		}
	}
}

func TestTheSentence(t *testing.T) {
	t.Parallel()
	f := Findings("go test -count=1 ./...", t.TempDir())[0]
	says := Sentence("test", "go test -count=1 ./...", f)
	for _, s := range []string{"The test command `go test -count=1 ./...` uses -count=1", "Write `go test ./...` instead",
		"a test whose code changed always runs again, so MACH needs no such flag"} {
		if !strings.Contains(says, s) {
			t.Error(s)
		}
	}
	if strings.Contains(says, "—") {
		t.Error("an em dash")
	}
}

func TestAMakeTargetIsReadOneLevelIn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, "Makefile", "GRADLE ?= ./gradlew\n\n.PHONY: test\ntest: deps\n\t@$(GRADLE) :mock-range-service:test --rerun\n\nbuild: ; ./gradlew clean build\n"+
		"inner:\n\t$(MAKE) test\n")
	found := Findings("make test", dir)
	if len(found) != 1 || found[0].Flag != "--rerun" || found[0].Where != "the Makefile's 'test' target" ||
		found[0].Line != "$(GRADLE) :mock-range-service:test --rerun" || found[0].Instead != "$(GRADLE) :mock-range-service:test" {
		t.Fatalf("%+v", found)
	}
	if says := Sentence("test", "make test", found[0]); !strings.Contains(says,
		"The test command `make test` runs `$(GRADLE) :mock-range-service:test --rerun` (the Makefile's 'test' target), and --rerun there") {
		t.Error(says)
	}
	if got := flagsOf(dir, "make build"); !slices.Equal(got, [][2]string{{"clean", "Gradle"}}) {
		t.Error("a recipe after ';' counts", got)
	}
	if got := flagsOf(dir, "make inner"); len(got) != 0 {
		t.Error("only one level", got)
	}
	if got := flagsOf(dir, "make -s test"); !slices.Equal(got, [][2]string{{"--rerun", "Gradle"}}) {
		t.Error(got)
	}
}

func TestMakeWithNoTargetReadsTheFirst(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if got := flagsOf(dir, "make test"); len(got) != 0 {
		t.Error("no Makefile, nothing found")
	}
	write(t, dir, "Makefile", ".PHONY: all\nall:\n\tgo test -count=1 ./...\nother:\n\t./gradlew test --rerun\n")
	if got := flagsOf(dir, "make"); !slices.Equal(got, [][2]string{{"-count=1", "Go"}}) {
		t.Error(got)
	}
}

func TestAPackageScriptIsReadOneLevelIn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, "package.json", `{"scripts": {"test": "jest --no-cache", "test:unit": "jest --no-cache --selectProjects unit", "lint": "eslint ."}}`)
	for _, command := range []string{"npm test", "npm run test", "pnpm test", "yarn test", "yarn run test:unit", "pnpm test:unit", "bun run test"} {
		if got := flagsOf(dir, command); !slices.Equal(got, [][2]string{{"--no-cache", "Jest"}}) {
			t.Errorf("%s: %v", command, got)
		}
	}
	f := Findings("npm test", dir)[0]
	if f.Where != `the package.json script "test"` || f.Instead != "jest" {
		t.Errorf("%+v", f)
	}
	if len(flagsOf(dir, "npm run lint"))+len(flagsOf(dir, "npm install --no-cache")) != 0 {
		t.Error("flagged what is not slow")
	}
}

func TestTheProjectCommandsAreFoundAsTheBuildStationFindsThem(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Build.Commands = map[string]string{"test": "make test"}
	cfg.Audit.Rest = store.Rest{"commands": jsontext.Value(`{"test": "ignored", "lint": "ruff check ."}`)}
	b, x, y := "./gradlew assemble", "x", "y"
	report := &Report{Commands: map[string]CommandRun{"build": {Command: &b}, "test": {Command: &x}, "lint": {Command: &y}}}
	got := ProjectCommands(cfg, report)
	if got["build"] != "./gradlew assemble" || got["test"] != "make test" || got["lint"] != "ruff check ." || len(got) != 3 {
		t.Fatal(got)
	}
	builtin := "builtin:python-syntax"
	if got := ProjectCommands(nil, &Report{Commands: map[string]CommandRun{"build": {Command: &builtin}}}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestContracts(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{"proto/a.proto": true, "api/openapi.yaml": true, "x.schema.json": true, "types.d.ts": true,
		"src/app.ts": false, "docs/swagger-notes.md": false} {
		if IsContract(path) != want {
			t.Errorf("%s", path)
		}
	}
}
