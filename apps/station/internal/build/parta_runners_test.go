package build

import (
	"encoding/json"
	"testing"

	"mach/station/internal/pyjson"
)

const junitSource = "package com.example.invite;\n\nimport org.junit.jupiter.api.Test;\n\nclass InviteServiceTest {\n    @Test\n    void sends() {}\n}\n"

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// runnerProject is one folder with every kind of test file the runners know, in several layouts.
func runnerProject(t *testing.T) string {
	return folderWith(t, map[string]string{
		"settings.gradle.kts": "include(\"service\")\n", "gradlew": "#!/bin/sh\n", "service/build.gradle.kts": "",
		"service/src/test/java/com/example/invite/InviteServiceTest.java": junitSource,
		"service/src/test/java/com/example/invite/Fixtures.java":          "package com.example.invite;\n\nclass Fixtures {}\n",
		"service/src/test/java/com/example/invite/BaseTest.java":          "package com.example.invite;\nabstract class BaseTest { @Test void x() {} }\n",
		"lib/build.gradle": "", "lib/src/test/kotlin/LibTest.kt": "class LibTest { @Test fun a() {} }\n",
		"mvn/pom.xml": "<project/>", "mvn/api/pom.xml": "<project/>", "mvn/api/src/test/java/com/example/ApiIT.java": "package com.example;\nclass ApiIT { @Test void a() {} }\n",
		"mvn/web/pom.xml": "<project/>", "mvn/web/src/test/java/WebTest.java": "class WebTest { @Test void a() {} }\n", "mvn/mvnw": "",
		"web/package.json": jsonText(map[string]any{"devDependencies": map[string]any{"vitest": "1.6.0"}}), "web/pnpm-lock.yaml": "", "web/src/a.test.ts": "",
		"web/src/b.spec.tsx": "",
		"app/package.json":   jsonText(map[string]any{"devDependencies": map[string]any{"jest": "29.0.0"}}), "app/__tests__/b.js": "", "app/yarn.lock": "",
		"e2e/package.json":  jsonText(map[string]any{"devDependencies": map[string]any{"@playwright/test": "1.0.0"}}),
		"e2e/login.spec.ts": "import { test } from '@playwright/test';\n", "loose/x.test.js": "",
		"mono/package.json": jsonText(map[string]any{"dependencies": map[string]any{"jest": "1"}}), "mono/package-lock.json": "", "mono/pkgs/p/package.json": "{}",
		"mono/pkgs/p/t.test.cjs": "",
		"go.mod":                 "module example.com/m\n", "a_test.go": "", "pkg/b_test.go": "", "pkg/c_test.go": "", "sub/go.mod": "module other\n", "sub/x/y_test.go": "",
		"crate/Cargo.toml": "", "crate/tests/api.rs": "", "crate/tests/more.rs": "", "crate/src/lib.rs": "", "tests/it.rs": "",
		"spec/invite_spec.rb": "", "tests/test_x.py": "", "tests/helpers.py": "", "pkg/thing_test.py": "", "Foo.cs": "", "FooTest.swift": "",
	})
}

var runnerNamesCorpus = []string{"service/src/test/java/com/example/invite/InviteServiceTest.java", "service/src/test/java/com/example/invite/Fixtures.java",
	"service/src/test/java/com/example/invite/BaseTest.java", "lib/src/test/kotlin/LibTest.kt", "mvn/api/src/test/java/com/example/ApiIT.java",
	"mvn/web/src/test/java/WebTest.java", "web/src/a.test.ts", "web/src/b.spec.tsx", "app/__tests__/b.js", "e2e/login.spec.ts", "loose/x.test.js",
	"mono/pkgs/p/t.test.cjs", "a_test.go", "pkg/b_test.go", "pkg/c_test.go", "sub/x/y_test.go", "crate/tests/api.rs", "crate/tests/more.rs",
	"crate/src/lib.rs", "tests/it.rs", "spec/invite_spec.rb", "tests/test_x.py", "tests/helpers.py", "pkg/thing_test.py", "Foo.cs", "FooTest.swift",
	"gone/OtherTest.java", "nothing.txt"}

func TestRunnersArePythons(t *testing.T) {
	dir := runnerProject(t)
	configs := []*pyjson.Map{pyjson.NewMap(),
		mapOf(t, `{"build": {"commands": {"test_file": "make test-files FILES='{files}'"}, "test_file_pattern": "_spec\\.rb$"}}`),
		mapOf(t, `{"build": {"test_file_pattern": "_spec\\.rb$"}}`),
		mapOf(t, `{"audit": {"commands": {"test_file": "  run {files}  "}}, "build": {"test_file_pattern": "(?<=x)y["}}`)}
	groups := [][]any{
		{"gradle", runnerNamesCorpus[0:1]}, {"gradle", []string{runnerNamesCorpus[0], runnerNamesCorpus[3], runnerNamesCorpus[0]}}, {"gradle", []string{"gone/OtherTest.java"}},
		{"maven", runnerNamesCorpus[4:6]}, {"maven", []string{"nowhere/XTest.java"}},
		{"javascript", runnerNamesCorpus[6:9]}, {"javascript", []string{"e2e/login.spec.ts"}}, {"javascript", []string{"loose/x.test.js"}}, {"javascript", []string{"mono/pkgs/p/t.test.cjs"}},
		{"go", runnerNamesCorpus[12:16]}, {"go", []string{"nowhere/z_test.go"}}, {"rust", runnerNamesCorpus[16:18]}, {"rust", []string{"tests/it.rs"}},
		{"python", []string{"tests/test_x.py"}}, {"other", []string{"a", "b", "c", "d"}}, {"unknown", []string{"Foo.cs"}},
	}
	states := []*pyjson.Map{pyjson.NewMap(), pyjson.M("test_file_cmd", "python3 -m unittest {files}")}
	var got []any
	for _, config := range configs {
		cell := fakeCell(dir, config, nil)
		for _, name := range runnerNamesCorpus {
			got = append(got, TestKind(cell, name, true), TestKind(cell, name, false))
		}
		for _, state := range states {
			cell.State = state
			for _, group := range groups {
				commands, why := RunnerCommands(cell, group[0].(string), group[1].([]string))
				if commands == nil {
					got = append(got, []any{nil, why})
				} else {
					list := []any{}
					for _, c := range commands {
						list = append(list, c)
					}
					got = append(got, []any{list, why})
				}
			}
		}
		for _, folder := range []string{"", "web", "web/src", "app", "mono/pkgs/p", "e2e", "nowhere/deep"} {
			got = append(got, JsTool(cell, folder), JsExec(cell, folder))
		}
	}
	py := pyAnswer(t, `
res = []
for config in data["configs"]:
    cell = FakeCell(data["dir"], config)
    for name in data["names"]:
        res += [build.test_kind(cell, name) or "", build.test_kind(cell, name, read=False) or ""]
    for state in data["states"]:
        cell.state = state
        for kind, files in data["groups"]:
            commands, why = build.runner_commands(cell, kind, files)
            res.append([commands, why])
    for folder in ["", "web", "web/src", "app", "mono/pkgs/p", "e2e", "nowhere/deep"]:
        res += [build.js_tool(cell, folder) or "", build.js_exec(cell, folder)]
out(res)
`, map[string]any{"dir": dir, "configs": configs, "names": runnerNamesCorpus, "groups": groups, "states": states})
	same(t, "test_kind, runner_commands, js_tool, js_exec", got, py)
}

func TestCommandShapesArePythons(t *testing.T) {
	commands := []string{"npm test", "pnpm test", "yarn test", "npm run test", "npm t", "npx vitest run", "pnpm exec vitest run", "npx --yes jest",
		"bunx jest -i", "yarn vitest", "pnpm exec x vitest", "vitest", "jest --ci", "./node_modules/.bin/jest", "pytest -q", "py.test", "python3 -m pytest -x",
		"python -m unittest discover -s tests", "python3.12 -m unittest", "CI=1 FOO=bar python -m unittest discover tests 'test_*.py'", "./gradlew test",
		"gradle test", "mvn -q test", "./mvnw verify", "go test ./...", "go vet", "cargo test", "cargo build", "make test", "", "'unclosed", "npm test -- --x",
		"python -m unittest tests.test_x", "python -m unittest -k thing", "python -m unittest discover -p '*_test.py' -s src/", "python -m unittest discover -t .",
		"python -m unittest -v", "python -m unittest discover ./tests", "jest --json", "vitest --reporter=dot", "pytest --junitxml=x.xml", "pytest -o junit_family=x"}
	packages := []string{
		jsonText(map[string]any{"scripts": map[string]any{"test": "vitest run"}}),
		jsonText(map[string]any{"scripts": map[string]any{"test": "jest"}, "jest": map[string]any{"testPathIgnorePatterns": []any{"/node_modules/", "/e2e/", 5}}}),
		jsonText(map[string]any{"scripts": map[string]any{"test": "tsc && vitest run"}}),
		jsonText(map[string]any{"scripts": map[string]any{"test": "'bad"}}),
	}
	var got []any
	var pyCases []any
	for i, pkg := range packages {
		files := map[string]string{"package.json": pkg, "tests/__init__.py": "", "tests/test_a.py": "", "tests/sub/__init__.py": "", "tests/sub/test_b.py": "",
			"tests/nopkg/test_c.py": "", "src/x_test.py": "", "test_top.py": "", "scripts/a.test.ts": ""}
		switch i {
		case 1:
			files["jest.config.js"] = "module.exports = {};\n"
			files["pytest.ini"] = "[pytest]\njunit_family = xunit2\n"
		case 2:
			files["jest.config.ts"] = "export default { testPathIgnorePatterns: ['/x/'] };\n"
			files["vitest.config.ts"] = "export default { test: { reporters: ['verbose'] } };\n"
		case 3:
			files["vite.config.mjs"] = "export default { test: { outputFile: 'x' } };\n"
		}
		dir := folderWith(t, files)
		gitInit(t, dir)
		for _, state := range []*pyjson.Map{pyjson.NewMap(), pyjson.M("test_file_cmd", "python3 -m unittest {files}"), pyjson.M("test_file_cmd", "pytest {files}")} {
			for _, command := range commands {
				st := state.Copy()
				st.Set("test_cmd", command)
				cell := fakeCell(dir, nil, st)
				info := SuiteRunner(cell, command)
				runner := pyjson.M("runner", nilIfEmpty(info.Runner))
				if info.Via != "" {
					runner.Set("via", info.Via)
				}
				if info.HasArgs {
					runner.Set("args", anyStrings(info.Args))
				}
				leaveOut, ok, why := CheckpointCommand(cell, []string{"scripts/a.test.ts", "tests/test_a.py"})
				var light any = leaveOut
				if !ok {
					light = nil
				}
				ran, report := ReportFlags(cell, command)
				discovered, readable := UnittestFiles(cell, info.Args)
				var found any = anyStrings(discovered)
				if !readable {
					found = nil
				}
				got = append(got, []any{runner, []any{light, why}, []any{ran, report}, found, TestFileTemplate(cell)})
				pyCases = append(pyCases, []any{dir, st})
			}
		}
	}
	py := pyAnswer(t, `
res = []
for folder, state in data:
    cell = FakeCell(folder, state=state)
    command = state["test_cmd"]
    runner = build.suite_runner(cell, command)
    files = build.unittest_files(cell, runner.get("args") or [])
    res.append([runner, list(build.checkpoint_command(cell, ["scripts/a.test.ts", "tests/test_a.py"])), list(build.report_flags(cell, command)),
                files, build.test_file_template(cell) or ""])
out(res)
`, pyCases)
	same(t, "suite_runner, checkpoint_command, report_flags, unittest_files, test_file_template", got, py)
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
