package act

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary plays mach: a link named mach to it, in a folder of its own, runs fakeMach
// instead of the tests. It records its arguments, environment and working folder beside itself
// (calls.jsonl), prints what mode.json there says, and exits with the code it says. It never
// touches the project.
func TestMain(m *testing.M) {
	if seconds := os.Getenv("ACT_FAKE_SLEEP"); seconds != "" {
		n, _ := strconv.Atoi(seconds)
		time.Sleep(time.Duration(n) * time.Second)
		os.Exit(0)
	}
	if filepath.Base(os.Args[0]) == ProgramName() {
		os.Exit(fakeMach(os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakeMode struct {
	Stdout string  `json:"stdout"`
	Stderr string  `json:"stderr"`
	Code   int     `json:"code"`
	Sleep  float64 `json:"sleep"`
	Flood  int     `json:"flood"`
	Child  string  `json:"child"` // start a child that sleeps, write its process ID here, and sleep
}

func fakeMach(args []string) int {
	here := filepath.Dir(os.Args[0])
	var answers any
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--answers-file="); ok {
			b, _ := os.ReadFile(v)
			json.Unmarshal(b, &answers)
		}
	}
	var git []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") {
			git = append(git, kv)
		}
	}
	cwd, _ := os.Getwd()
	_, inExec := os.LookupEnv("MACH_EXECUTION_ID")
	line, _ := json.Marshal(call{Argv: args, Cwd: cwd, Git: git, Exec: inExec, Answers: answers})
	if f, err := os.OpenFile(filepath.Join(here, "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.Write(append(line, '\n'))
		f.Close()
	}
	var mode fakeMode
	b, _ := os.ReadFile(filepath.Join(here, "mode.json"))
	json.Unmarshal(b, &mode)
	if mode.Child != "" {
		self, _ := os.Executable()
		child := exec.Command(self)
		child.Env = append(os.Environ(), "ACT_FAKE_SLEEP=30")
		if child.Start() == nil {
			os.WriteFile(mode.Child, []byte(strconv.Itoa(child.Process.Pid)), 0o644)
		}
		time.Sleep(30 * time.Second)
	}
	if mode.Sleep > 0 {
		time.Sleep(time.Duration(mode.Sleep * float64(time.Second)))
	}
	if mode.Flood > 0 {
		os.Stdout.WriteString(strings.Repeat("x", mode.Flood))
	}
	if mode.Stdout == "" {
		mode.Stdout = "{}"
	}
	os.Stdout.WriteString(mode.Stdout)
	os.Stderr.WriteString(mode.Stderr)
	return mode.Code
}
