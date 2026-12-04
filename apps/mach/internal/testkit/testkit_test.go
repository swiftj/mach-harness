package testkit

import (
	"context"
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
