package gitx

import (
	"os"
	"path/filepath"
	"testing"
)

// Git deletes .git/worktrees with the last worktree; a sandbox may then refuse to let it be made again, so Run puts it back.
func TestTheWorktreesFolderOutlivesTheLastWorktree(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	r := At(dir)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if err := r.Do(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	tree := filepath.Join(t.TempDir(), "tree")
	if err := r.Do(ctx, "worktree", "add", "-q", "--detach", tree); err != nil {
		t.Fatal(err)
	}
	if err := r.Do(ctx, "worktree", "remove", "--force", tree); err != nil {
		t.Fatal(err)
	}
	folder := r.WorktreesDir(ctx)
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		t.Fatalf("%s is gone after the last worktree was removed: %v", folder, err)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if err := r.Do(ctx, "worktree", "prune"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("%s was not put back after a prune: %v", folder, err)
	}
}
