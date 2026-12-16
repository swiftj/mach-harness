package shape

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/gitx"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// A slice written before Product Studio (0.53.0): one that exists only as a spec file in the repository, on the
// integration branch (it has shipped) or in the project's own folder, with no work order here and no issue on GitHub.
// Bringing it into the workspace makes its work order at the state the repository shows and records where it came
// from. A shipped one is approved here, read only, and never built again.

// repoSpec is a slice's spec written before Product Studio: from the integration branch when its spec is there
// (shipped), else from the project's own folder. ok is false when the repository holds no spec for it.
type repoSpec struct {
	Text, Path, From string
	Commit           *string
	Shipped          bool
}

func (s *Studio) findRepoSpec(ctx context.Context, id string) (*repoSpec, bool) {
	if commit, _ := s.shipped(ctx); commit != "" {
		names, _ := gitx.At(s.Project).Lines(ctx, "ls-tree", "--name-only", commit, "--", "specs/slices/")
		slices.Sort(names)
		for _, name := range names {
			if m := product.SpecNameRE.FindStringSubmatch(filepath.Base(name)); m != nil && m[1] == id {
				if text, err := gitx.At(s.Project).Raw(ctx, "show", commit+":"+name); err == nil {
					c := commit
					return &repoSpec{Text: strings.TrimPrefix(text, "\ufeff"), Path: name, From: "integration_branch", Commit: &c, Shipped: true}, true
				}
			}
		}
	}
	paths, _ := filepath.Glob(filepath.Join(s.Project, "specs", "slices", id+"-*.md"))
	slices.Sort(paths)
	for _, path := range paths {
		if product.SpecNameRE.MatchString(filepath.Base(path)) {
			if data, err := os.ReadFile(path); err == nil {
				return &repoSpec{Text: strings.TrimPrefix(string(data), "\ufeff"), Path: "specs/slices/" + filepath.Base(path), From: "project_folder"}, true
			}
		}
	}
	return nil, false
}

// adoptable is a slice that can be brought in: not here, no issue on GitHub at the last refresh, and a spec in the
// repository.
func (s *Studio) adoptable(ctx context.Context, id string) (*repoSpec, bool) {
	if _, err := s.slice(id); err == nil {
		return nil, false
	}
	if h, err := s.Handoff(); err == nil {
		if l := h.Load(); len(l.Seen.Slices[id]) > 0 || (l.Slices[id] != nil && l.Slices[id].Number != nil) {
			return nil, false
		}
	}
	return s.findRepoSpec(ctx, id)
}

// adopt makes the work order of a slice written before Product Studio under epicID, and says what was done.
func (s *Studio) adopt(ctx context.Context, id, epicID string, found *repoSpec) (string, error) {
	w, err := s.brief()
	if err != nil {
		return "", err
	}
	m := w.Memory()
	title := id
	if _, model := slice.Analyze(found.Text, filepath.Base(found.Path), slice.Options{}); model != nil && strings.TrimSpace(model.Title) != "" {
		title = strings.TrimSpace(model.Title)
	}
	at := s.utcNow()
	adopted := &product.Adopted{At: at, Commit: found.Commit, From: found.From, Path: found.Path, Shipped: found.Shipped}
	specPath := filepath.Join(m.SpecsDir(), filepath.Base(found.Path))
	if err := brief.OpenSlice(s.call, m, brief.Opened{SliceID: id, EpicID: epicID, Title: title, Spec: found.Text, Why: "", SpecPath: specPath,
		Approved: found.Shipped, Adopted: adopted}); err != nil {
		return "", err
	}
	if !found.Shipped {
		if _, err := w.RecordCheck(id); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s was written before Product Studio, so MACH brought it into your workspace under %s from its spec in the project's own folder. "+
			"It is a draft here: carry on its interview, and mark it ready when it is done.", id, epicID), nil
	}
	return fmt.Sprintf("%s was written before Product Studio, so MACH brought it into your workspace under %s, as the project's shipped work holds it. "+
		"It has shipped, so it is read only here and the builders never build it again.", id, epicID), nil
}

// SliceAdopt is `slice adopt <SLICE-ID> --epic <EPIC-ID>`: a slice written before Product Studio brought into the
// workspace, under the epic named.
func (s *Studio) SliceAdopt(ctx context.Context, id, epicID string) (Answer, error) {
	if !sliceIDRE.MatchString(id) {
		return nil, refusal.Newf("not-a-slice", "'%s' is not a usable slice ID, such as SLICE-004.", work.Cut(id, 40)).Then("Name the slice by its ID.")
	}
	if !epicIDRE.MatchString(epicID) {
		return nil, refusal.Newf("not-an-epic", "'%s' is not an epic ID, such as EPIC-002.", work.Cut(epicID, 40)).Then("Name the epic by its ID.")
	}
	m, err := s.Memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(ctx); err != nil {
		return nil, err
	}
	if _, err := s.project(); err != nil {
		return nil, err
	}
	if _, err := s.epic(epicID); err != nil {
		return nil, refusal.Newf("no-epic", "No epic %s is in this workspace. Nothing was changed.", epicID).
			Then(s.say("Name one of your epics, or add it first (epic add).", "Choose one of your epics, or add it first."))
	}
	if _, err := s.slice(id); err == nil {
		return nil, refusal.Newf("already-here", "%s is already in your workspace. Nothing was changed.", id).
			Then(s.say(fmt.Sprintf("To put it under another epic, move it (slice move %s --to-epic %s).", id, epicID), "To put it under another epic, move it."))
	}
	if h, err := s.Handoff(); err == nil {
		if l := h.Load(); len(l.Seen.Slices[id]) > 0 {
			return nil, refusal.Newf("on-github", "%s is on GitHub, so it is not one written before Product Studio. Nothing was changed.", id).
				Then(s.say(fmt.Sprintf("Bring it in from GitHub instead (slice take %s).", id), "Refresh to bring it in from GitHub."))
		}
	}
	found, ok := s.findRepoSpec(ctx, id)
	if !ok {
		return nil, refusal.Newf("no-spec", "The repository holds no spec for %s, so there is nothing to bring in. Nothing was changed.", id).
			Then("Check the slice's ID.")
	}
	note, err := s.adopt(ctx, id, epicID, found)
	if err != nil {
		return nil, err
	}
	return Answer{"adopted": id, "epic_id": epicID, "slice": s.sliceJSON(id), "from": found.From, "path": found.Path, "commit": found.Commit,
		"shipped": found.Shipped, "factory_authorized": false, "note": note}, nil
}
