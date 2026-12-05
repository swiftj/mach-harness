package projects

import (
	"flag"
	"path/filepath"
	"strings"

	"mach/internal/cli"
	"mach/internal/studio/product"
)

// The verbs of moving and sharing a project: `mach studio project export|import|imports|join`. 0.38.1: studio.py
// cmd_project_export, cmd_project_import, cmd_project_imports and cmd_project_join. Every answer carries
// factory_authorized false: nothing here starts Factory work.

type appFlag struct{ app *bool }

func addApp(fs *flag.FlagSet) *bool {
	return fs.Bool("app", false, "word refusals and answers for the local web app: no terminal commands")
}

type exportFlags struct {
	app      *bool
	out      *string
	onlyMine *bool
}

type importFlags struct {
	app     *bool
	plan    *bool
	abandon *bool
	ready   *bool
}

type joinFlags struct {
	app   *bool
	batch *int
}

// Commands is the `project` group holding this area's verbs. Product Studio's other `project` verbs (init, set,
// close-issue) belong to the product memory's area; the command tree puts them beside these.
func Commands(needs Needs) []*cli.Command {
	return []*cli.Command{{
		Name:    "project",
		Summary: "the project; moving it to another repository, and taking it from GitHub",
		Sub: []*cli.Command{
			{
				Name:    "export",
				Summary: "write the whole project to one archive file that names no repository (only on the product manager's word)",
				Flags: func(fs *flag.FlagSet) any {
					return &exportFlags{app: addApp(fs), out: fs.String("out", "", "the folder to write it in; left out, .factory/studio/export/"),
						onlyMine: fs.Bool("only-mine", false, "only what is in this workspace: leave out what is on GitHub but not here")}
				},
				Run: func(c *cli.Call) (any, error) {
					f := c.Flags.(*exportFlags)
					if len(c.Args) > 0 {
						return nil, cli.Usagef("project export takes no arguments")
					}
					s, err := newStudio(c, *f.app, needs.GitHub)
					if err != nil {
						return nil, err
					}
					return s.export(c, needs, *f.out, *f.onlyMine)
				},
			},
			{
				Name:    "import",
				Summary: "bring a project archive into this repository's workspace; every slice arrives as a draft",
				Args:    "[<archive>]",
				Flags: func(fs *flag.FlagSet) any {
					return &importFlags{app: addApp(fs), plan: fs.Bool("plan", false, "say what would be brought in and every new number; change nothing"),
						abandon: fs.Bool("abandon", false, "set aside the import that stopped part way: its numbers are freed, what it already brought in stays"),
						ready:   fs.Bool("ready", false, "then publish the principles and needs that came, and mark ready every slice that was ready in the old repository (on the product manager's word)")}
				},
				Run: func(c *cli.Call) (any, error) {
					f := c.Flags.(*importFlags)
					if len(c.Args) > 1 {
						return nil, cli.Usagef("project import takes one archive")
					}
					s, err := newStudio(c, *f.app, needs.GitHub)
					if err != nil {
						return nil, err
					}
					return s.importCommand(c, needs, c.Arg(0), *f.plan, *f.abandon, *f.ready)
				},
			},
			{
				Name:    "imports",
				Summary: "the projects brought in here, or what one of their IDs is called here; `imports ready [<which>]` marks ready what was ready in the old repository (on the product manager's word)",
				Args:    "[<ID>] | ready [<which>]",
				Flags:   func(fs *flag.FlagSet) any { return &appFlag{app: addApp(fs)} },
				Run: func(c *cli.Call) (any, error) {
					f := c.Flags.(*appFlag)
					s, err := newStudio(c, *f.app, needs.GitHub)
					if err != nil {
						return nil, err
					}
					if c.Arg(0) == "ready" {
						if len(c.Args) > 2 {
							return nil, cli.Usagef("project imports ready takes one import at most")
						}
						return s.readyAll(c, needs, c.Arg(1))
					}
					if len(c.Args) > 1 {
						return nil, refuse("Name one ID, such as SLICE-007, or nothing to list every project brought in here.")
					}
					return lookup(s.Project, c.Arg(0))
				},
			},
			{
				Name:    "join",
				Summary: "take the project from GitHub into this workspace: what is new or changed; writes nothing to GitHub",
				Flags: func(fs *flag.FlagSet) any {
					return &joinFlags{app: addApp(fs), batch: fs.Int("batch", 0, "take at most this many slices now; `remaining` says how many are left")}
				},
				Run: func(c *cli.Call) (any, error) {
					f := c.Flags.(*joinFlags)
					if len(c.Args) > 0 {
						return nil, cli.Usagef("project join takes no arguments")
					}
					s, err := newStudio(c, *f.app, needs.GitHub)
					if err != nil {
						return nil, err
					}
					if *f.batch != 0 && (*f.batch < 1 || *f.batch > 1000) {
						return nil, refuse(s.say("--batch takes a number from 1 to 1000.", "The batch size must be a number from 1 to 1000."))
					}
					return s.JoinProject(c, needs, *f.batch)
				},
			},
		},
	}}
}

// JoinProject is `project join`: the join, then (once nothing more waits to be taken) the rest of a refresh, so
// principles, technical needs, the builders' progress and the requests come too; the join's own answer, with what the
// refresh took (studio.join_project).
func (s *Studio) JoinProject(c *cli.Call, needs Needs, batch int) (*Joined, error) {
	found, err := s.readGitHub(c)
	if err != nil {
		return nil, err
	}
	joined, err := s.join(c, needs, found, batch)
	if err != nil {
		return nil, err
	}
	if (joined.Remaining != nil && *joined.Remaining > 0) || !found.Checked {
		return joined, nil
	}
	if needs.Join.Refresh == nil {
		return nil, notJoined("refreshing the project from GitHub")
	}
	refreshed, err := needs.Join.Refresh(c, s.App, found, toValue(joined))
	if err != nil {
		return nil, err
	}
	return joined, s.afterRefresh(joined, refreshed)
}

// afterRefresh is what a refresh that followed a join says of it (studio.refreshed's part for `joined`): where each
// slice stands with the builders, said again from what the refresh read; the one note status carries, written whole
// now that everything has come; and whether the principles and technical needs came with it.
func (s *Studio) afterRefresh(joined *Joined, refreshed map[string]any) error {
	if !joined.Joined {
		return nil
	}
	name := "this project"
	if project, ok := s.projectRecord(); ok {
		if clean := hostClean(str(project, "name")); clean != nil && *clean != "" {
			name = *clean
		}
	}
	joined.ProjectWords = s.projectWords(name, false)
	if joined.Taken.Project && len(joined.InWords) > 0 {
		joined.InWords[0] = joined.ProjectWords
		joined.Note = strings.Join(append(append([]string{}, joined.Warned...), joined.InWords...), " ")
	}
	m, err := s.memory()
	if err != nil {
		return err
	}
	if err := m.UpdateSession(func(session *product.Session) error {
		var note JoinedNote
		if len(session.JoinedNote) == 0 || jsonUnmarshal(session.JoinedNote, &note) != nil || note.Text != nil {
			return nil
		}
		text := joined.ProjectWords + " " + onlyThere
		note.Text = &text
		session.JoinedNote = toValue(note)
		return nil
	}); err != nil {
		return err
	}
	if refreshed["principles_taken"] != nil {
		joined.Taken.Principles = true
	}
	if taken, ok := refreshed["needs_taken"]; ok && taken != nil {
		joined.Taken.Needs = true
	}
	return nil
}

func (s *Studio) importCommand(c *cli.Call, needs Needs, archive string, plan, abandon, ready bool) (any, error) {
	if abandon { // on the product manager's word: set aside the import that stopped part way; what it placed stays
		if ready {
			return nil, refuse("Setting aside an import marks nothing ready. Nothing was changed.")
		}
		if plan {
			return nil, refuse("Setting aside an import changes nothing to plan. Nothing was changed.")
		}
		return s.setAside(archive)
	}
	if archive == "" {
		return nil, refuse(s.say("Name the archive file to bring in (project import <file>). Nothing was changed.",
			"Choose the archive file to bring in. Nothing was changed."))
	}
	path := archive
	if strings.HasPrefix(path, "~/") && s.Env != nil && s.Env("HOME") != "" {
		path = filepath.Join(s.Env("HOME"), path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.Dir, path)
	}
	path = filepath.Clean(path)
	if plan {
		if ready {
			return nil, cli.Usagef("--plan changes nothing; --ready marks slices ready: give one")
		}
		return s.plan(c, needs, path)
	}
	if ready && s.unattended() { // refused before anything is brought in
		return nil, refuseCode(Unattended, "Marking slices ready is a product manager's act; a supervised execution does not do it. Nothing was changed.")
	}
	result, err := s.run(c, needs, path, ready)
	if err != nil || !ready {
		return result, err
	}
	// On the product manager's word: then every slice that was ready in the old repository, marked ready as slice
	// ready does. The import's own result is never lost: whatever happens while marking ready, both are said.
	var digest, lead string
	var after *[]string
	switch r := result.(type) {
	case *Imported:
		digest, lead, after = r.Archive.SHA256, r.Note, &r.After
	case *Already:
		digest, lead = r.Archive.SHA256, "Already brought in on "+first10(deref2(r.FinishedAt))+"; bringing it in again changed nothing."
	}
	readied, err := s.readyAll(c, needs, digest)
	if err != nil {
		words := failureWords(err)
		readied = &ReadyAll{PublishedFirst: []string{}, MarkedReady: []ReadyMarked{}, AlreadyReady: []string{}, StoppedAt: &Stopped{Reason: words},
			Left: []string{}, NotReadyInSource: []string{}, HeldBack: []string{}, Note: "Nothing was marked ready: " + words}
	}
	if after != nil { // what is left to do no longer says to publish what the ready step has just published
		var kept []string
		for _, line := range *after {
			if (strings.HasPrefix(line, "Publish the principles before") && containsString(readied.PublishedFirst, "principles")) ||
				(strings.HasPrefix(line, "Publish the technical needs") && containsString(readied.PublishedFirst, "needs")) {
				continue
			}
			kept = append(kept, line)
		}
		*after = nonNil(kept)
	}
	switch r := result.(type) {
	case *Imported:
		r.Ready, r.Note = readied, lead+" "+readied.Note
	case *Already:
		r.Ready, r.Note = readied, lead+" "+readied.Note
	}
	return result, nil
}

func deref2(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
