package studio

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/tracker"
)

// joinBrief supplies the brief side's needs: the calls up the packages' order (shaping, moving a project) and the
// needs from outside Product Studio. The hand-off, GitHub and the request cache sit below brief, which calls them
// itself.
func joinBrief(n Needs, j *joined) brief.Needs {
	return brief.Needs{
		Shipped:     n.Shipped,
		EpicCurrent: n.EpicCurrent,
		GitHub:      n.GitHub,

		ProjectOnGitHub: func(c *cli.Call, app bool) (*brief.ProjectRead, error) {
			return projectOnGitHub(c, j, n.GitHub, app)
		},
		IdeaField: func(c *cli.Call, s *product.Slice, app bool) (jsontext.Value, error) {
			if s.Serves == nil {
				return nil, nil
			}
			return shape.Open(c, j.shape, n.GitHub, app).ResumeField(c, s.SliceID, s.Serves.Idea, s.Serves.Outcomes)
		},
		IdeaProblems: func(c *cli.Call, s *product.Slice) ([]string, error) {
			if s.Serves == nil {
				return []string{}, nil
			}
			m, err := product.Open(c.Project)
			if err != nil {
				return nil, err
			}
			return shape.SliceProblems(m.IntentPath(s.SliceID), s.Serves.Idea, s.Serves.Outcomes), nil
		},
		Import: brief.ImportNeeds{
			Pending: projects.PendingRules,
			NotAssessedProblems: func(project, sliceID string, rows []brief.NotAssessedRow) []string {
				checked := make([]projects.RowToCheck, len(rows))
				for i, r := range rows {
					checked[i] = projects.RowToCheck{ID: r.ID, How: r.How, Project: r.Project, Day: r.Day}
				}
				return projects.NotAssessedProblems(project, sliceID, checked)
			},
			NotAssessedReady: projects.NotAssessedReady,
			WaitingOn:        projects.WaitingOn,
		},
		StatusParts: func(c *cli.Call, app bool) (*brief.StatusParts, error) {
			return statusParts(c, j, n.GitHub, app)
		},
	}
}

func gitHubOf(c *cli.Call, gh tracker.GitHub) tracker.GitHub {
	if gh != nil {
		return gh
	}
	return tracker.NewGH(c.Project, c.Environ, c.Env)
}

// projectOnGitHub is from_github.read for project init, and, when GitHub holds a project MACH can read, the whole of it
// brought in by joining (0.38.1: studio.py cmd_project_init's read_now and join.join). Joining takes each slice with
// shaping's own `slice take`, so it is given the joined needs.
func projectOnGitHub(c *cli.Call, j *joined, gh tracker.GitHub, app bool) (*brief.ProjectRead, error) {
	h, err := handoff.New(c.Project, gitHubOf(c, gh), c.Now)
	if err != nil {
		return nil, err
	}
	h.App = app
	found := shape.ReadGitHub(c, h, c.Now().UTC().Format("2006-01-02T15:04:05Z"))
	// Not read and nothing went wrong: studio.handoff sends the hand-off to the ready folder, so GitHub is not asked. As with no
	// gh, project init then starts the project here rather than refuse (0.38.1: from_github.read named it no_gh).
	notAsked := !found.Checked && found.Problem == ""
	read := &brief.ProjectRead{Checked: found.Checked, Connected: found.Connected, NoGH: found.Kind == "no_gh" || notAsked, Problem: found.Problem,
		Repository: found.Repository}
	if !found.Checked {
		return read, nil
	}
	read.Projects = found.OpenProjects()
	if chosen, _ := found.ProjectToTake(0); chosen != nil && shape.Readable(*chosen) {
		// The whole of a refresh, as 0.38.1's refreshed(studio, read_now, join.join(...)): the join, then what the refresh
		// records (when GitHub was last read, the project issue, the order), so status after it is status after a refresh.
		refreshed, err := shape.Open(c, j.shape, gh, app).RefreshFound(c, found)
		if err != nil {
			return nil, err
		}
		taken, err := joinedWithTaken(refreshed)
		if err != nil {
			return nil, err
		}
		read.Taken, read.TakenIssue = taken, chosen.Number
	}
	return read, nil
}

// joinedWithTaken is a refresh's `joined` with the principles and technical needs that refresh took beside it
// (0.38.1: cmd_project_init's {**whole["joined"], principles_taken, needs_taken}).
func joinedWithTaken(refreshed shape.Answer) (jsontext.Value, error) {
	var joined map[string]any
	switch v := refreshed["joined"].(type) {
	case jsontext.Value:
		if err := json.Unmarshal(v, &joined); err != nil {
			return nil, fmt.Errorf("reading what joining took: %w", err)
		}
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &joined); err != nil {
			return nil, fmt.Errorf("reading what joining took: %w", err)
		}
	}
	for _, key := range []string{"principles_taken", "needs_taken"} {
		if v, ok := refreshed[key]; ok && v != nil {
			joined[key] = v
		}
	}
	return json.Marshal(joined)
}

// ideaLacks says why a published idea is listed to read and is not in the person's ideas (0.38.1: join.IDEA_LACKS).
const ideaLacks = "Its brief is on GitHub. Its exploring, lookups, case and verdict are kept only on the computer where it was written, " +
	"so it is listed here to read and is not in your ideas."

// statusParts is what shaping and moving a project add to status (0.38.1: studio.py describe's shape.status_field,
// shape.not_saved, import_not_saved, the import_waiting action, ideas_on_github and lasting_from_github).
func statusParts(c *cli.Call, j *joined, gh tracker.GitHub, app bool) (*brief.StatusParts, error) {
	say := func(terminal, inApp string) string {
		if app {
			return inApp
		}
		return terminal
	}
	m, err := product.Open(c.Project)
	if err != nil {
		return nil, err
	}
	session := m.ReadSession()
	st := shape.Open(c, j.shape, gh, app)
	parts := &brief.StatusParts{Fields: map[string]jsontext.Value{}}
	put := func(key string, v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		parts.Fields[key] = data
		return nil
	}

	// Ideas others published on GitHub that this workspace does not hold, as joining last read them.
	var published []map[string]jsontext.Value
	if len(session.GitHubIdeas) > 0 {
		_ = json.Unmarshal(session.GitHubIdeas, &published)
	}
	if len(published) > 0 {
		here := map[[2]string]bool{}
		if ideas, err := st.Ideas(); err == nil {
			for id, entry := range ideas.LoadLedger().Ideas {
				if entry != nil && entry.Number != nil && *entry.Number != 0 {
					here[[2]string{id, fmt.Sprint(*entry.Number)}] = true
				}
			}
		}
		rows := []map[string]jsontext.Value{}
		for _, item := range published {
			var id string
			_ = json.Unmarshal(item["idea_id"], &id)
			if here[[2]string{id, string(item["issue"])}] {
				continue
			}
			row := map[string]jsontext.Value{}
			for _, key := range []string{"idea_id", "issue", "url", "title", "state", "brief", "fenced"} {
				row[key] = item[key]
				if len(row[key]) == 0 {
					row[key] = jsontext.Value("null")
				}
			}
			rows = append(rows, row)
		}
		if len(rows) > 0 {
			if err := put("ideas_on_github", map[string]any{"items": rows, "lacks": ideaLacks}); err != nil {
				return nil, err
			}
		}
	}

	// What the last join could not take and why, what waits for an unfinished import, and copies changed here.
	lasting := map[string]jsontext.Value{}
	some := false
	for key, v := range map[string]jsontext.Value{"not_taken": session.GitHubNotTaken, "kept_changed": session.GitHubKeptChanged,
		"undecided": session.GitHubUndecided} {
		if len(v) == 0 || string(v) == "null" {
			v = jsontext.Value("[]")
		}
		some = some || string(v) != "[]"
		lasting[key] = v
	}
	waiting, _ := json.Marshal(nonNil(session.GitHubWaiting))
	lasting["waiting"] = waiting
	some = some || len(session.GitHubWaiting) > 0
	if some {
		if err := put("from_github", lasting); err != nil {
			return nil, err
		}
	}

	// Ideas by stage.
	for key, v := range st.IdeasStatus(c) {
		if err := put(key, v); err != nil {
			return nil, err
		}
	}

	// Not saved: an idea's save stopped part way or changed since; bringing in a project stopped part way.
	for _, row := range st.IdeasNotSaved() {
		kind, _ := row["kind"].(string)
		text, _ := row["text"].(string)
		var target *string
		if t, ok := row["target"].(string); ok {
			target = &t
		}
		parts.NotSaved = append(parts.NotSaved, brief.NotSaved{Kind: kind, Target: target, Text: text})
	}
	stopped := projects.UnfinishedImport(c.Project)
	if stopped != nil {
		name := stopped.File
		if name == "" {
			name = "the archive"
		}
		parts.NotSaved = append(parts.NotSaved, brief.NotSaved{Kind: "import_unfinished",
			Text: say(fmt.Sprintf("Bringing in the project from %s stopped part way. Run it again with the same file to finish, or set it aside.", name),
				fmt.Sprintf("Bringing in the project from %s stopped part way. Bring the same file in again to finish, or set it aside.", name))})
	}

	// Still true and needs the person: slices from GitHub wait for bringing in a project file to finish.
	if len(session.GitHubWaiting) > 0 && stopped != nil {
		names := strings.Join(session.GitHubWaiting, ", ")
		parts.First = append(parts.First, brief.Action{Kind: "import_waiting", Title: "Finish bringing in the project file",
			Reason:  names + " on GitHub wait while bringing in a project file is unfinished here. Finish it, or set it aside, and they come in.",
			Related: slices.Clone(session.GitHubWaiting),
			Sentence: names + " on GitHub wait while bringing in a project file is unfinished here: finish it (project import <file>), or set it aside " +
				"(project import --abandon), and they come in."})
	}
	return parts, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
