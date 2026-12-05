// Package tooling is the direct path for a change to a project's tooling: the files that say how the project is built,
// checked and tested, and none of its product. Such a change needs no ticket: `mach tooling land` checks that only
// tooling files are named, runs the project's lint and test commands, and commits. What counts is decided by the
// fixed rules in this file, never by a model or a person.
package tooling

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"path"
	"slices"
	"strings"

	"mach/internal/station/audit"
)

// Kinds are the kinds of tooling file, in the order they are tried.
var Kinds = []string{"ignore", "style", "version", "build", "ci", "package-scripts"}

var kindWords = map[string]string{
	"ignore":          "an ignore file",
	"style":           "a formatter's, linter's or editor's settings",
	"version":         "a tool's version",
	"build":           "a build script",
	"ci":              "a CI workflow",
	"package-scripts": "package.json's scripts and tool settings",
}

// KindWords says a kind in words.
func KindWords(kind string) string { return kindWords[kind] }

var (
	ignoreNames = []string{".gitignore", ".gitattributes", ".prettierignore", ".eslintignore", ".dockerignore", ".npmignore", ".stylelintignore",
		".markdownlintignore"}
	styleNames = []string{".editorconfig", "biome.json", "biome.jsonc", "ruff.toml", ".ruff.toml", ".flake8", ".pylintrc", "mypy.ini", ".golangci.yml",
		".golangci.yaml", "rustfmt.toml", ".rustfmt.toml", "clippy.toml", ".clippy.toml", ".clang-format", ".clang-tidy", ".rubocop.yml", ".shellcheckrc",
		".pre-commit-config.yaml", "lefthook.yml", "lefthook.yaml"}
	stylePrefixes = []string{".prettierrc", "prettier.config.", ".eslintrc", "eslint.config.", ".stylelintrc", "stylelint.config.", ".markdownlint",
		".yamllint", ".lintstagedrc", "lint-staged.config.", "commitlint.config.", ".commitlintrc"}
	versionNames = []string{".nvmrc", ".node-version", ".python-version", ".ruby-version", ".tool-versions", ".go-version", "rust-toolchain",
		"rust-toolchain.toml"}
	buildNames = []string{"Makefile", "makefile", "GNUmakefile", "justfile", "Justfile", ".justfile", "Taskfile.yml", "Taskfile.yaml"}
	ciNames    = []string{".gitlab-ci.yml", "Jenkinsfile", "azure-pipelines.yml", "bitbucket-pipelines.yml"}
	ciFolders  = []string{".github/workflows/", ".github/actions/", ".circleci/", ".buildkite/"}

	// PackageKeys are the parts of a package.json a tooling change may change: its scripts and the settings tools keep
	// there. Its dependencies, name, version and entry points are the product's.
	PackageKeys = []string{"scripts", "prettier", "eslintConfig", "eslintIgnore", "stylelint", "lint-staged", "husky", "commitlint"}
)

// KindOf is the kind of tooling file a path is, by its name alone; "" when it is not one. A path is relative to the
// project's own folder, with forward slashes. package.json answers "package-scripts": whether a change to it is one
// to its scripts only is for PackageChange.
func KindOf(name string) string {
	name = path.Clean(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
		return ""
	}
	// MACH's own files and a ticket's records are never the project's tooling; a contract is the product's boundary.
	if strings.HasPrefix(name, ".factory/") || strings.HasPrefix(name, ".claude/") || audit.IsContract(name) {
		return ""
	}
	base := path.Base(name)
	switch {
	case slices.Contains(ignoreNames, base):
		return "ignore"
	case slices.Contains(styleNames, base) || strings.HasPrefix(name, ".husky/"):
		return "style"
	case slices.Contains(versionNames, base):
		return "version"
	case slices.Contains(buildNames, base) || strings.HasSuffix(base, ".mk"):
		return "build"
	case slices.Contains(ciNames, base) || name == ".github/dependabot.yml":
		return "ci"
	case base == "package.json":
		return "package-scripts"
	}
	for _, p := range stylePrefixes {
		if strings.HasPrefix(base, p) {
			return "style"
		}
	}
	for _, f := range ciFolders {
		if strings.HasPrefix(name, f) {
			return "ci"
		}
	}
	return ""
}

// PackageChange is the top-level keys of a package.json that differ between two versions of it and are not
// PackageKeys, in order; empty when the change is to its scripts and tool settings only. ok is false when either
// version cannot be read as a JSON object (a new package.json has no earlier version: before is "").
func PackageChange(before, after string) (other []string, ok bool) {
	var a, b map[string]jsontext.Value
	if json.Unmarshal([]byte(before), &a) != nil || json.Unmarshal([]byte(after), &b) != nil {
		return nil, false
	}
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	for k := range keys {
		if slices.Contains(PackageKeys, k) {
			continue
		}
		x, y := a[k], b[k]
		_ = x.Canonicalize()
		_ = y.Canonicalize()
		if string(x) != string(y) {
			other = append(other, k)
		}
	}
	slices.Sort(other)
	return other, true
}
