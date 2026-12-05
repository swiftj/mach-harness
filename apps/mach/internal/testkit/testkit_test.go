package testkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/gitx"
	"mach/internal/proc"
	"mach/internal/refusal"
)

func TestAScratchProject(t *testing.T) {
	p := New(t)
	ctx := context.Background()
	repo := gitx.At(p.Dir)
	if repo.Branch(ctx) != "main" || len(repo.Head(ctx)) != 40 {
		t.Fatal(repo.Branch(ctx), repo.Head(ctx))
	}
	if changed, err := repo.Changed(ctx); err != nil || len(changed) != 0 {
		t.Fatal(changed, err)
	}
	first := repo.Head(ctx)
	p.Write("src/a.txt", "a\n")
	if changed, _ := repo.Changed(ctx); len(changed) != 1 || changed[0] != "?? src/a.txt" {
		t.Fatal(changed)
	}
	second := p.Commit("Add a")
	if !repo.IsAncestor(ctx, first, second) || repo.IsAncestor(ctx, second, first) {
		t.Fatal("ancestry")
	}
	if _, err := repo.Out(ctx, "rev-parse", "no-such-ref"); err == nil {
		t.Fatal("a failing Git command gave no error")
	}
	if common, err := repo.Common(ctx); err != nil || common != p.Path(".git") {
		t.Fatal(common, err)
	}

	p.Program("claude", `echo "stand-in $1"`)
	if res, err := proc.Run(ctx, proc.Cmd{Argv: []string{"claude", "-p"}}); err != nil || res.Stdout != "stand-in -p\n" {
		t.Fatal(res, err)
	}

	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "where", Run: func(c *cli.Call) (any, error) {
		if c.Arg(0) == "no" {
			return nil, refusal.New("said-no", "No.")
		}
		return map[string]string{"project": c.Project, "at": c.Now().Format("15:04:05")}, nil
	}}}}
	var got map[string]string
	p.Mach("where").OK().Into(&got)
	if got["project"] != p.Dir || got["at"] != "09:00:01" {
		t.Fatal(got)
	}
	if message, _ := p.Mach("where", "no").Refused("said-no"); message != "No." {
		t.Fatal(message)
	}
}

// --json goes before a "--", so the words after it stay arguments; and p.Env reaches the programs a command starts.
func TestMachPassesJSONAndTheEnvironment(t *testing.T) {
	t.Parallel()
	p := New(t)
	p.Env = map[string]string{"MACH_TESTKIT_SET": "yes", "MACH_TESTKIT_EMPTY": "", "HOME": "/elsewhere"}
	var environ []string
	p.Root = &cli.Command{Name: "mach", Sub: []*cli.Command{{Name: "args", Run: func(c *cli.Call) (any, error) {
		environ = c.Environ
		return map[string]any{"args": c.Args, "home": c.Env("HOME")}, nil
	}}}}
	var got struct {
		Args []string `json:"args"`
		Home string   `json:"home"`
	}
	p.Mach("args", "a", "--", "--b", "c").OK().Into(&got)
	if !slices.Equal(got.Args, []string{"a", "--b", "c"}) || got.Home != "/elsewhere" {
		t.Fatal(got)
	}
	for _, want := range []string{"MACH_TESTKIT_SET=yes", "MACH_TESTKIT_EMPTY=", "HOME=/elsewhere"} {
		if !slices.Contains(environ, want) {
			t.Fatalf("%s is not in %v", want, environ)
		}
	}
	homes := 0
	for _, kv := range environ {
		if strings.HasPrefix(kv, "HOME=") {
			homes++
		}
	}
	if homes != 1 || !slices.ContainsFunc(environ, func(kv string) bool { return strings.HasPrefix(kv, "PATH=") }) {
		t.Fatal("the process's own environment was not kept, or a setting was not replaced")
	}
	if !slices.Equal(withJSON([]string{"x"}), []string{"x", "--json"}) {
		t.Fatal(withJSON([]string{"x"}))
	}
}

// Redigest records a ticket's evidence digests again, from the files as they are, and changes nothing else.
func TestRedigest(t *testing.T) {
	t.Parallel()
	p := New(t)
	p.Write(".factory/worktrees/T-1/evidence/run.log", "changed\n")
	p.Write(".factory/worktrees/T-1/evidence/summary.json",
		`{"evidence_files": [{"file": "run.log", "sha256": "old", "bytes": 1}, {"file": "gone.log", "sha256": "kept"}], "verdict": "PASS"}`)
	p.Redigest("T-1")
	p.Redigest("T-NONE") // no evidence: nothing to do
	sum := sha256.Sum256([]byte("changed\n"))
	want := `{
  "evidence_files": [
    {
      "file": "run.log",
      "sha256": "` + hex.EncodeToString(sum[:]) + `",
      "bytes": 8
    },
    {
      "file": "gone.log",
      "sha256": "kept"
    }
  ],
  "verdict": "PASS"
}
`
	if got := p.Read(".factory/worktrees/T-1/evidence/summary.json"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
