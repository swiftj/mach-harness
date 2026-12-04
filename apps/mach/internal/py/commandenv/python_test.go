package commandenv

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// scripts is skills/intent/scripts, where the real command_env.py is.
func scripts(t *testing.T) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..", "skills", "intent", "scripts")
}

// python runs code with the real module importable, `input` as JSON on stdin, and decodes its JSON answer into out.
func python(t *testing.T, code string, input any, out any) {
	t.Helper()
	pythonEnv(t, nil, code, input, out)
}

// pythonEnv is python with these environment variables added to the process's own.
func pythonEnv(t *testing.T, extra []string, code string, input any, out any) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not here")
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	prelude := "import sys, json\nsys.path.insert(0, " + pyStr(scripts(t)) + ")\nsys.stdout.reconfigure(encoding='utf-8')\n"
	cmd := exec.Command("python3", "-I", "-B", "-c", prelude+code)
	cmd.Stdin = bytes.NewReader(data)
	if extra != nil {
		cmd.Env = append(os.Environ(), extra...)
	}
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

func pyStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
