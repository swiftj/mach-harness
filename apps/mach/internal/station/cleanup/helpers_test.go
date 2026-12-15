package cleanup

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/proc"
	"mach/internal/testkit"
)

const branch = "feature/LOCAL-001"

// scene is a project with one ticket, LOCAL-001, whose checkout is a worktree on feature/LOCAL-001.
type scene struct {
	*testkit.Project
	t    *testing.T
	root string // the ticket's folder
	work string // its checkout
}

func newScene(t *testing.T) *scene {
	t.Helper()
	p := testkit.New(t)
	p.Root = &cli.Command{Name: "mach", Sub: Commands()}
	p.Write(".gitignore", ".factory/\n")
	p.Commit("Ignore MACH's records")
	s := &scene{Project: p, t: t, root: p.Path(".factory/worktrees/LOCAL-001"), work: p.Path(".factory/worktrees/LOCAL-001/repo")}
	p.Git("worktree", "add", "-q", "-b", branch, s.work)
	s.cell(map[string]any{"ticket_id": "LOCAL-001", "title": "Invite a teammate by email", "mode": "interactive", "stage": "planned",
		"isolation": "worktree", "branch": branch, "slice_id": "SLICE-001", "spec_path": nil, "risk": "Medium", "app_type": "library", "contracts": []any{},
		"created_at": "2026-12-01T09:00:00+00:00"})
	p.Write(".factory/worktrees/LOCAL-001/intent.md", "# Intent\n")
	return s
}

// cell replaces cell.json's fields with these (nil removes one).
func (s *scene) cell(changes map[string]any) {
	s.t.Helper()
	info := map[string]any{}
	if data, err := os.ReadFile(filepath.Join(s.root, "cell.json")); err == nil {
		_ = json.Unmarshal(data, &info)
	}
	for k, v := range changes {
		info[k] = v
	}
	s.Record(".factory/worktrees/LOCAL-001/cell.json", info)
}

func (s *scene) inWork(name, text string) {
	s.t.Helper()
	path := filepath.Join(s.work, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// worked is the ticket with one commit of work on its branch.
func (s *scene) worked() {
	s.t.Helper()
	s.inWork("app/invite.py", "def invite(email):\n    return 'sent'\n")
	s.GitIn(s.work, "add", "-A")
	s.GitIn(s.work, "commit", "-q", "-m", "work in the ticket")
}

func (s *scene) merge() {
	s.t.Helper()
	s.Git("merge", "--no-ff", "-q", "-m", "Merge LOCAL-001", branch)
}

func (s *scene) mergedAndApproved() {
	s.t.Helper()
	s.worked()
	s.merge()
	s.cell(map[string]any{"stage": "approved"})
}

// mergedByTheLine is a ticket the merge station landed with no person's part.
func (s *scene) mergedByTheLine() {
	s.t.Helper()
	s.worked()
	s.merge()
	tip := s.Git("rev-parse", branch)
	s.cell(map[string]any{"stage": "merged", "merged": map[string]any{"commit": s.Git("rev-parse", "main"), "at": "2026-11-20T10:00:00+00:00", "method": "local",
		"landed_commit": tip}})
}

func (s *scene) configure(cfg string) { s.Write(".factory/config.json", cfg) }

func (s *scene) handmade(id string, info map[string]any) string {
	s.t.Helper()
	cell := map[string]any{"ticket_id": id, "title": "Handmade", "mode": "headless", "stage": "approved", "isolation": "none", "branch": nil,
		"slice_id": nil, "risk": "Low", "app_type": "cli", "created_at": "2026-01-01T00:00:00+00:00"}
	for k, v := range info {
		cell[k] = v
	}
	s.Record(".factory/worktrees/"+id+"/cell.json", cell)
	s.Write(".factory/worktrees/"+id+"/intent.md", "# Intent: Handmade\n")
	return s.Path(".factory/worktrees", id)
}

type answer map[string]any

func (a answer) get(path string) any {
	var v any = map[string]any(a)
	for _, key := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[key]
	}
	return v
}

func (a answer) str(path string) string { s, _ := a.get(path).(string); return s }

func (a answer) list(path string) []any { l, _ := a.get(path).([]any); return l }

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func (s *scene) ok(args ...string) answer {
	s.t.Helper()
	var a answer
	s.Mach(append([]string{"cleanup"}, args...)...).OK().Into(&a)
	return a
}

func (s *scene) refused(code string, args ...string) string {
	s.t.Helper()
	msg, next := s.Mach(append([]string{"cleanup"}, args...)...).Refused(code)
	return msg + " " + next
}

func (s *scene) branches() string { return s.Git("branch", "--format=%(refname:short)") }

func (s *scene) refs() []string {
	out := s.Git("for-each-ref", "--format=%(refname)", "refs/mach/")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// setAsideRefs are the refs under refs/mach/ but the way back a merged ticket's cleanup keeps (refs/mach/landed/).
func (s *scene) setAsideRefs() []string {
	var out []string
	for _, ref := range s.refs() {
		if !strings.HasPrefix(ref, "refs/mach/landed/") {
			out = append(out, ref)
		}
	}
	return out
}

func (s *scene) archive(name ...string) string {
	return s.Path(append([]string{".factory/archive"}, name...)...)
}

func (s *scene) tarballs() []string {
	m, _ := filepath.Glob(s.archive("*.tar.gz"))
	var out []string
	for _, p := range m {
		out = append(out, filepath.Base(p))
	}
	return out
}

func (s *scene) members(name string) []string {
	s.t.Helper()
	m, err := ArchiveMembers(s.archive(name))
	if err != nil {
		s.t.Fatal(err)
	}
	return m
}

func (s *scene) member(archive, member string) string {
	s.t.Helper()
	data, err := ReadMember(s.archive(archive), member)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}

func (s *scene) records() []answer {
	s.t.Helper()
	data, err := os.ReadFile(s.archive(RunLog))
	if err != nil {
		return nil
	}
	var out []answer
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var a answer
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			s.t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func (s *scene) shell(command string) proc.Result {
	s.t.Helper()
	argv, err := proc.Split(command)
	if err != nil {
		s.t.Fatal(err)
	}
	res, err := proc.Run(s.t.Context(), proc.Cmd{Argv: argv})
	if err != nil {
		s.t.Fatal(err)
	}
	return res
}

func has(list []string, item string) bool {
	for _, x := range list {
		if x == item {
			return true
		}
	}
	return false
}

func keys(m any) []string {
	var out []string
	for k := range m.(map[string]any) {
		out = append(out, k)
	}
	return out
}
