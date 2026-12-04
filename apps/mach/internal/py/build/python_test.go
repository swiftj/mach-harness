package build

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// repoRoot is the MACH checkout this package is in.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// python runs code with build.py importable as `build` (sys.argv[0] "build.py", COLUMNS=80), `data` read from the JSON
// input, and decodes its JSON answer (the last line of stdout) into out.
func python(t *testing.T, code string, input any, out any) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	in, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	prelude := "import sys, json, io, contextlib\nsys.argv = ['build.py']\nsys.path.insert(0, " + quote(filepath.Join(repoRoot(t), "skills", "build", "scripts")) +
		")\nimport build\nsys.stdout.reconfigure(encoding='utf-8')\ndata = json.loads(sys.stdin.read())\n"
	cmd := exec.Command("python3", "-B", "-c", prelude+code)
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = append(os.Environ(), "COLUMNS=80", "PYTHONDONTWRITEBYTECODE=1", "NO_COLOR=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	got, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v\n%s", err, stderr.String())
	}
	if err := json.Unmarshal(got, out); err != nil {
		t.Fatalf("python's answer: %v\n%s", err, got)
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// capture runs f with Stdout and Stderr in buffers.
func capture(f func()) (string, string) {
	var out, errs bytes.Buffer
	savedOut, savedErr := Stdout, Stderr
	Stdout, Stderr = &out, &errs
	defer func() { Stdout, Stderr = savedOut, savedErr }()
	f()
	return out.String(), errs.String()
}
