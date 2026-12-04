package build

// The freshest main and bringing a branch up to date, against build.py on real local Git repositories with a remote:
// freshest_main, bring_up_to_date (with changed_files and write_json stood in), main_tips, main_words and merge_note.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mach/station/internal/pyjson"
)

const specText = "# Slice\n\nThe spec.\n"

// remoteProject makes <dir>/origin.git (bare), <dir>/project (a clone whose main tracks origin/main, with a ticket T-1's
// cell.json) and <dir>/other (a second clone that can push).
func remoteProject(t *testing.T, dir string, buildJSON string) (project, other string) {
	t.Helper()
	origin := filepath.Join(dir, "origin.git")
	seed := filepath.Join(dir, "seed")
	gitT(t, dir, "init", "-q", "-b", "main", seed)
	putFiles(t, seed, map[string]string{"README.md": "# Sample\n", "specs/s.md": specText, ".gitignore": ".factory/\n"})
	gitT(t, seed, "add", "-A")
	gitT(t, seed, "commit", "-qm", "first")
	gitT(t, dir, "clone", "-q", "--bare", seed, origin)
	project, other = filepath.Join(dir, "project"), filepath.Join(dir, "other")
	gitT(t, dir, "clone", "-q", origin, project)
	gitT(t, dir, "clone", "-q", origin, other)
	if err := os.RemoveAll(seed); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(specText))
	cell := pyjson.M("ticket_id", "T-1", "stage", "building", "spec_path", "specs/s.md", "spec_sha256", hex.EncodeToString(sum[:]))
	files := map[string]string{".factory/worktrees/T-1/cell.json": pyjson.Pretty(cell) + "\n"}
	if buildJSON != "" {
		files[".factory/worktrees/T-1/build.json"] = buildJSON
	}
	putFiles(t, project, files)
	return project, other
}

func commitIn(t *testing.T, repo string, files map[string]string, message string) {
	t.Helper()
	putFiles(t, repo, files)
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-qm", message)
}

func push(t *testing.T, other string, commits int) {
	t.Helper()
	for i := 0; i < commits; i++ {
		commitIn(t, other, map[string]string{"remote.txt": string(rune('a'+i)) + "\n"}, "remote work")
	}
	gitT(t, other, "push", "-q", "origin", "main")
}

func agoISO(d time.Duration) string {
	return time.Now().UTC().Add(-d).Format("2006-01-02T15:04:05") + "+00:00"
}

func TestFreshestMainIsPythons(t *testing.T) {
	fixedGit(t)
	state := `{"tasks": [], "loop": 0}` + "\n"
	cases := []struct {
		name  string
		whens []string
		setup func(t *testing.T, dir string)
	}{
		{"no upstream", []string{"between tasks", "start"}, func(t *testing.T, dir string) {
			project := filepath.Join(dir, "project")
			gitT(t, dir, "init", "-q", "-b", "trunk", project)
			commitIn(t, project, map[string]string{"a": "a\n"}, "first")
			putFiles(t, project, map[string]string{".factory/worktrees/T-1/cell.json": `{"ticket_id": "T-1"}`, ".factory/worktrees/T-1/build.json": state})
		}},
		{"no commit yet", []string{"start"}, func(t *testing.T, dir string) {
			project := filepath.Join(dir, "project")
			gitT(t, dir, "init", "-q", "-b", "main", project)
			putFiles(t, project, map[string]string{".factory/worktrees/T-1/cell.json": `{"ticket_id": "T-1"}`})
		}},
		{"level with the remote", []string{"between tasks", "between tasks"}, func(t *testing.T, dir string) { remoteProject(t, dir, state) }},
		{"two behind", []string{"start"}, func(t *testing.T, dir string) {
			_, other := remoteProject(t, dir, state)
			push(t, other, 2)
		}},
		{"one behind, no build.json", []string{"revise"}, func(t *testing.T, dir string) {
			_, other := remoteProject(t, dir, "")
			push(t, other, 1)
		}},
		{"diverged", []string{"update"}, func(t *testing.T, dir string) {
			project, other := remoteProject(t, dir, state)
			push(t, other, 1)
			commitIn(t, project, map[string]string{"local.txt": "l\n"}, "local work")
		}},
		{"local ahead", []string{"update"}, func(t *testing.T, dir string) {
			project, _ := remoteProject(t, dir, state)
			commitIn(t, project, map[string]string{"local.txt": "l\n"}, "local work")
		}},
		{"unreachable", []string{"between tasks", "between tasks", "update", "start"}, func(t *testing.T, dir string) {
			project, _ := remoteProject(t, dir, state)
			gitT(t, project, "remote", "set-url", "origin", filepath.Join(dir, "missing.git"))
		}},
		{"fetch off", []string{"start"}, func(t *testing.T, dir string) {
			project, other := remoteProject(t, dir, state)
			push(t, other, 1)
			putFiles(t, project, map[string]string{".factory/config.json": `{"build": {"fetch_main": false}}`})
		}},
		{"fetched a minute ago", []string{"between tasks", "start"}, func(t *testing.T, dir string) {
			_, other := remoteProject(t, dir, `{"main_fetch": {"at": "`+agoISO(time.Minute)+`", "ok": true, "remote": "origin/main"}}`)
			push(t, other, 1)
		}},
		{"fetched eleven minutes ago", []string{"between tasks"}, func(t *testing.T, dir string) {
			_, other := remoteProject(t, dir, `{"main_fetch": {"at": "`+agoISO(11*time.Minute)+`", "ok": true, "remote": "origin/main"}}`)
			push(t, other, 1)
		}},
		{"failed five minutes ago", []string{"between tasks", "start", "update"}, func(t *testing.T, dir string) {
			_, other := remoteProject(t, dir, `{"main_fetch": {"at": "`+agoISO(5*time.Minute)+`", "ok": false, "remote": "origin/main", "said": true}}`)
			push(t, other, 1)
		}},
		{"unreachable, failed and said 29 minutes ago", []string{"between tasks"}, func(t *testing.T, dir string) {
			project, _ := remoteProject(t, dir, `{"main_fetch": {"at": "`+agoISO(29*time.Minute)+`", "ok": false, "remote": "origin/main", "said": true}}`)
			gitT(t, project, "remote", "set-url", "origin", filepath.Join(dir, "missing.git"))
		}},
		{"unreachable, failed and said 31 minutes ago", []string{"between tasks", "between tasks"}, func(t *testing.T, dir string) {
			project, _ := remoteProject(t, dir, `{"main_fetch": {"at": "`+agoISO(31*time.Minute)+`", "ok": false, "remote": "origin/main", "said": true}}`)
			gitT(t, project, "remote", "set-url", "origin", filepath.Join(dir, "missing.git"))
		}},
		{"failed long ago, unreadable moment", []string{"between tasks"}, func(t *testing.T, dir string) {
			_, other := remoteProject(t, dir, `{"main_fetch": {"at": "yesterday", "ok": false}}`)
			push(t, other, 1)
		}},
		{"tracks a local branch", []string{"start"}, func(t *testing.T, dir string) {
			project, _ := remoteProject(t, dir, state)
			gitT(t, project, "branch", "-q", "base")
			gitT(t, project, "branch", "-q", "--set-upstream-to=base", "main")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var python, golang map[string]any
			var pyTree, goTree map[string]string
			samePath(t, func(dir string) { c.setup(t, dir) }, func(dir string) {
				python = pyCall(t, `
cell = build.Cell(Path(data["project"]), "T-1")
result = [build.freshest_main(cell, when) for when in data["whens"]]
`, map[string]any{"project": filepath.Join(dir, "project"), "whens": c.whens})
				pyTree = bSnapshot(t, dir)
			}, func(dir string) {
				golang = goCall(t, func() (any, error) {
					cell, err := NewCell(filepath.Join(dir, "project"), "T-1")
					if err != nil {
						return nil, err
					}
					var out []any
					for _, when := range c.whens {
						fresh, err := FreshestMain(cell, when)
						if err != nil {
							return nil, err
						}
						out = append(out, fresh)
					}
					return out, nil
				})
				goTree = bSnapshot(t, dir)
			})
			sameJSON(t, "freshest_main", python, golang)
			sameTree(t, "files", pyTree, goTree)
		})
	}
}

// worktreeProject is a project (main, a spec) with ticket T-1's checkout at .factory/worktrees/T-1/repo on feature/T-1.
func worktreeProject(t *testing.T, dir string, remote bool, cellExtra *pyjson.Map) (project, work, other string) {
	t.Helper()
	if remote {
		project, other = remoteProject(t, dir, `{"tasks": [], "loop": 2}`+"\n")
	} else {
		project = filepath.Join(dir, "project")
		gitT(t, dir, "init", "-q", "-b", "main", project)
		commitIn(t, project, map[string]string{"README.md": "# Sample\n", "specs/s.md": specText, ".gitignore": ".factory/\n"}, "first")
		putFiles(t, project, map[string]string{".factory/worktrees/T-1/build.json": `{"tasks": [], "loop": 2}` + "\n"})
	}
	root := filepath.Join(project, ".factory", "worktrees", "T-1")
	work = filepath.Join(root, "repo")
	gitT(t, project, "worktree", "add", "-q", "-b", "feature/T-1", work)
	sum := sha256.Sum256([]byte(specText))
	cell := pyjson.M("ticket_id", "T-1", "stage", "building", "isolation", "worktree", "branch", "feature/T-1", "checkout", "worktree",
		"spec_path", "specs/s.md", "spec_sha256", hex.EncodeToString(sum[:]))
	if cellExtra != nil {
		cell.Update(cellExtra)
	}
	putFiles(t, root, map[string]string{"cell.json": pyjson.Pretty(cell) + "\n"})
	return project, work, other
}

func TestBringUpToDateIsPythons(t *testing.T) {
	fixedGit(t)
	type call struct {
		when, fetchAs string
		loop          int64
		findings      *string
	}
	findings := "review-findings-2.md"
	cases := []struct {
		name  string
		calls []call
		setup func(t *testing.T, dir string)
	}{
		{"up to date", []call{{when: "start"}}, func(t *testing.T, dir string) { worktreeProject(t, dir, false, nil) }},
		{"main moved", []call{{when: "revise", loop: 2}, {when: "between tasks", loop: 2}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, work, map[string]string{"app/a.py": "a\n"}, "ticket work")
			commitIn(t, project, map[string]string{"docs/n.md": "n\n"}, "main work")
		}},
		{"a conflict", []call{{when: "revise", loop: 2, findings: &findings}, {when: "between tasks"}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, nil)
			for i := 0; i < 12; i++ {
				name := "f" + string(rune('a'+i)) + ".txt"
				commitIn(t, work, map[string]string{name: "ticket\n"}, "ticket "+name)
				commitIn(t, project, map[string]string{name: "main\n"}, "main "+name)
			}
		}},
		{"uncommitted", []call{{when: "start"}, {when: "revise"}, {when: "between tasks"}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, project, map[string]string{"docs/n.md": "n\n"}, "main work")
			putFiles(t, work, map[string]string{"stray.txt": "x", "b.txt": "b"})
		}},
		{"uncommitted while the builder resolves", []call{{when: "start"}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, pyjson.M("main_conflict", pyjson.M("during", "start", "branch_commit", "0000", "resolving", pyjson.M("by", "builder"))))
			commitIn(t, project, map[string]string{"docs/n.md": "n\n"}, "main work")
			putFiles(t, work, map[string]string{"stray.txt": "x"})
		}},
		{"main changes the spec", []call{{when: "start"}}, func(t *testing.T, dir string) {
			project, _, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, project, map[string]string{"specs/s.md": "# Slice\n\nChanged.\n"}, "main changes the spec")
		}},
		{"off", []call{{when: "start"}}, func(t *testing.T, dir string) {
			project, _, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, project, map[string]string{"docs/n.md": "n\n"}, "main work")
			putFiles(t, project, map[string]string{".factory/config.json": `{"build": {"update_from_main": false}}`})
		}},
		{"a recorded conflict, branch unchanged", []call{{when: "start"}}, func(t *testing.T, dir string) {
			_, work, _ := worktreeProject(t, dir, false, nil)
			head := gitT(t, work, "rev-parse", "HEAD")
			cellPath := filepath.Join(filepath.Dir(work), "cell.json")
			cell := pyjson.Dict(LoadJSON(cellPath, nil))
			cell.Set("main_conflict", pyjson.M("during", "start", "branch_commit", head, "files", []any{"a"}))
			putFiles(t, filepath.Dir(work), map[string]string{"cell.json": pyjson.Pretty(cell)})
		}},
		{"a person merged main", []call{{when: "start"}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, work, map[string]string{"x.txt": "ticket\n"}, "ticket work")
			before := gitT(t, work, "rev-parse", "HEAD")
			commitIn(t, project, map[string]string{"x.txt": "main\n"}, "main work")
			main := gitT(t, project, "rev-parse", "HEAD")
			gitT(t, work, "merge", "-q", "-s", "ours", "--no-edit", "main")
			cellPath := filepath.Join(filepath.Dir(work), "cell.json")
			cell := pyjson.Dict(LoadJSON(cellPath, nil))
			cell.Set("main_conflict", pyjson.M("during", "start", "main_commit", main, "branch_commit", before, "behind", 1, "files", []any{"x.txt"}))
			putFiles(t, filepath.Dir(work), map[string]string{"cell.json": pyjson.Pretty(cell)})
		}},
		{"a person merged main, markers left", []call{{when: "revise"}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, work, map[string]string{"x.txt": "ticket\n"}, "ticket work")
			before := gitT(t, work, "rev-parse", "HEAD")
			commitIn(t, project, map[string]string{"x.txt": "main\n"}, "main work")
			gitT(t, work, "merge", "-q", "-s", "ours", "--no-edit", "main")
			commitIn(t, work, map[string]string{"x.txt": "<<<<<<< HEAD\nticket\n=======\nmain\n>>>>>>> main\n"}, "half done")
			cellPath := filepath.Join(filepath.Dir(work), "cell.json")
			cell := pyjson.Dict(LoadJSON(cellPath, nil))
			cell.Set("main_conflict", pyjson.M("during", "revise", "branch_commit", before))
			putFiles(t, filepath.Dir(work), map[string]string{"cell.json": pyjson.Pretty(cell)})
		}},
		{"the builder resolved it", []call{{when: "start", loop: 1}}, func(t *testing.T, dir string) {
			project, work, _ := worktreeProject(t, dir, false, nil)
			commitIn(t, project, map[string]string{"docs/n.md": "n\n"}, "main work")
			gitT(t, work, "merge", "-q", "--no-edit", "main")
			merge := gitT(t, work, "rev-parse", "HEAD")
			cellPath := filepath.Join(filepath.Dir(work), "cell.json")
			cell := pyjson.Dict(LoadJSON(cellPath, nil))
			cell.Set("main_resolved", pyjson.M("when", "x", "by", "builder", "merge_commit", merge, "loop", 9, "findings", nil))
			putFiles(t, filepath.Dir(work), map[string]string{"cell.json": pyjson.Pretty(cell)})
		}},
		{"the remote is ahead", []call{{when: "between tasks", fetchAs: "update"}}, func(t *testing.T, dir string) {
			_, _, other := worktreeProject(t, dir, true, nil)
			push(t, other, 2)
		}},
		{"the remote is ahead and conflicts", []call{{when: "start"}}, func(t *testing.T, dir string) {
			_, work, other := worktreeProject(t, dir, true, nil)
			commitIn(t, work, map[string]string{"remote.txt": "ticket\n"}, "ticket work")
			push(t, other, 1)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var python, golang map[string]any
			var pyTree, goTree map[string]string
			var input []map[string]any
			for _, call := range c.calls {
				var f any
				if call.findings != nil {
					f = *call.findings
				}
				input = append(input, map[string]any{"when": call.when, "loop": call.loop, "findings": f, "fetch_as": call.fetchAs})
			}
			samePath(t, func(dir string) { c.setup(t, dir) }, func(dir string) {
				python = pyCall(t, `
cell = build.Cell(Path(data["project"]), "T-1")
result = []
for call in data["calls"]:
    try:
        result.append({"value": build.bring_up_to_date(cell, call["when"], call["loop"], call["findings"], call["fetch_as"] or None), "fresh": cell.fresh_main,
                       "words": build.main_words(cell, None), "tips": build.main_tips(cell)})
    except build.BuildError as exc:
        result.append({"refusal": exc.code, "message": str(exc), "fresh": cell.fresh_main})
`, map[string]any{"project": filepath.Join(dir, "project"), "calls": input})
				pyTree = bSnapshot(t, dir)
			}, func(dir string) {
				golang = goCall(t, func() (any, error) {
					cell, err := NewCell(filepath.Join(dir, "project"), "T-1")
					if err != nil {
						return nil, err
					}
					var out []any
					for _, call := range c.calls {
						value, err := BringUpToDate(cell, call.when, call.loop, call.findings, call.fetchAs)
						if err != nil {
							refusal, ok := AsBuildError(err)
							if !ok {
								return nil, err
							}
							out = append(out, pyjson.M("refusal", refusal.Code, "message", refusal.Message, "fresh", mapOrNone(cell.FreshMain)))
							continue
						}
						var v any
						if value != nil {
							v = value
						}
						out = append(out, pyjson.M("value", v, "fresh", mapOrNone(cell.FreshMain), "words", MainWords(cell, nil), "tips", bAnyList(MainTips(cell))))
					}
					return out, nil
				})
				goTree = bSnapshot(t, dir)
			})
			sameJSON(t, "bring_up_to_date", python, golang)
			sameTree(t, "files", pyTree, goTree)
		})
	}
}

// mapOrNone is a *pyjson.Map as a JSON value: nil is None.
func mapOrNone(m *pyjson.Map) any {
	if m == nil {
		return nil
	}
	return m
}

func TestMergeNoteAndWordsArePythons(t *testing.T) {
	records := []any{nil, map[string]any{}, map[string]any{"by": "person", "main": "main", "merge_commit": "0123456789abcdef"},
		map[string]any{"by": "a person", "merge_commit": nil},
		map[string]any{"by": "builder", "main": "trunk", "files": []any{"a", 1, "c", "d", "e", "f", "g", "h", "i", "j", "k"}, "merge_commit": "abc"},
		map[string]any{"by": "builder", "files": []any{}},
		map[string]any{"by": "build station", "behind": 1, "main": "main", "main_commit": "0123456789abcdef", "merge_commit": "fedcba9876543210"},
		map[string]any{"by": "build station", "behind": 3, "source": "origin/main", "note": "Your local main is 3 commits behind.", "main_commit": 5},
		map[string]any{"behind": 1.0, "main": "main"}}
	fresh := []any{nil, map[string]any{}, map[string]any{"said": "could not reach", "note": "diverged", "source": nil},
		map[string]any{"said": "", "note": "behind", "source": "origin/main"}, map[string]any{"note": "diverged"}}
	var python map[string]any
	python = pyCall(t, `
class C:
    fresh_main = None
cell = C()
result = {"notes": [build.merge_note(r) for r in data["records"]], "brought": [build.brought_in_words(r) for r in data["records"] if r],
          "words": [[build.main_words((lambda c: (setattr(c, "fresh_main", f), c)[1])(C()), r) for r in data["records"]] for f in data["fresh"]]}
`, map[string]any{"records": records, "fresh": fresh})
	golang := goCall(t, func() (any, error) {
		toMap := func(v any) *pyjson.Map {
			data := pyjson.Dumps(v)
			loaded, _ := pyjson.Loads([]byte(data))
			return pyjson.Dict(loaded)
		}
		var notes, brought, words []any
		for _, r := range records {
			notes = append(notes, MergeNote(toMap(r)))
			if m := toMap(r); pyjson.Truthy(m) {
				brought = append(brought, BroughtInWords(m))
			}
		}
		for _, f := range fresh {
			var row []any
			for _, r := range records {
				cell := &Cell{FreshMain: toMap(f)}
				row = append(row, MainWords(cell, toMap(r)))
			}
			words = append(words, row)
		}
		return pyjson.M("notes", notes, "brought", brought, "words", words), nil
	})
	sameJSON(t, "merge_note, brought_in_words, main_words", python["result"], golang["result"])
}
