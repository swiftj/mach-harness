package proc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// 0.38.1's tests/test_m7_adversarial_injection.py::CommandConstructionTest (configured commands are split, never shelled): a
// project's test, build or merge command is split into words without a shell, so ';', '&&', '|' and '$(...)' in it are
// literal arguments of the one program it names.
func TestASettingsCommandIsSplitAndNeverShelled(t *testing.T) {
	t.Parallel()
	argv, err := Split("make test; touch PWNED $(id) && curl x")
	if err != nil || !reflect.DeepEqual(argv[:2], []string{"make", "test;"}) || len(argv) != 8 {
		t.Fatalf("%q %v", argv, err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("printf is a Unix program")
	}
	dir := t.TempDir()
	argv, err = Split(`printf '%s|' $(touch PWNED_SUBST) ';' touch PWNED_SEMI && touch PWNED_AND "| touch PWNED_PIPE" ` + "`touch PWNED_TICK`")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), Cmd{Argv: argv, Dir: dir})
	if err != nil || !res.OK() {
		t.Fatal(res, err)
	}
	if res.Stdout != "$(touch|PWNED_SUBST)|;|touch|PWNED_SEMI|&&|touch|PWNED_AND|| touch PWNED_PIPE|`touch|PWNED_TICK`|" {
		t.Fatalf("%q", res.Stdout)
	}
	for _, marker := range []string{"PWNED_SUBST", "PWNED_SEMI", "PWNED_AND", "PWNED_PIPE", "PWNED_TICK"} {
		if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
			t.Fatalf("%s was made: a shell ran the line", marker)
		}
	}
}

// shellLine is a shell started with a command line to read ("sh -c ...", "cmd /c ...", PowerShell): the one way text
// handed to a program could be read as shell syntax.
var shellLine = regexp.MustCompile(`"(?:sh|bash|zsh|dash|/bin/sh|/bin/bash)",\s*"-c"|"(?:cmd|cmd\.exe)",\s*"/[cCkK]"|"(?:powershell|pwsh)(?:\.exe)?"`)

// 0.38.1's tests/test_m7_adversarial_injection.py::CommandConstructionTest (no shell anywhere): every program MACH starts is
// an argument list; no part of the program hands a command line to a shell. A driver the verifier writes is run as a
// script file ("sh driver.sh"), not as a line of text, and is not this.
func TestNoPartOfMachHandsALineToAShell(t *testing.T) {
	t.Parallel()
	var found []string
	err := filepath.WalkDir(filepath.Join("..", ".."), func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) { // a file another writer just removed
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "fixtures") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			if shellLine.MatchString(line) {
				found = append(found, filepath.ToSlash(path)+":"+strconv.Itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("a command line handed to a shell: %v", found)
	}
}
