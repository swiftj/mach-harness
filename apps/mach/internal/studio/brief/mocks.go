package brief

import (
	"fmt"
	"io"
	"mach/internal/work"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
)

// Design mocks (M14 C): up to four approved pictures on a slice, each tied to one of the spec's scenarios or to the
// slice as a whole, copied into the draft (product/mocks/SLICE-NNN/<sha256>.<ext>) and named in the work order by their
// SHA-256. A picture is always checked by its content, with the issue rules' shared checks. The scenarios stay the
// authority: a mock is never a requirement on its own. 0.38.1: mocks.py.

// CodeMock is the refusal of a mock that cannot be attached or found.
const CodeMock = "mock-refused"

func mockCommands(n Needs) []*cli.Command {
	c := n.command
	return []*cli.Command{
		c(verb{name: "add", summary: "attach a PNG or JPEG picture to a slice (only on the product manager's word)", args: "<SLICE-ID> <image>", min: 2, most: 2,
			changes: true, flags: []flagSpec{
				strFlag("for", "the scenario it shows (AC-NN); without it, the slice as a whole", func(o *Options) *text { return &o.For }),
				boolFlag("binding", "the built screen must match it for that scenario; a difference fails verification", func(o *Options) *bool { return &o.Binding }),
				strFlag("note", "one line for the builders, such as what the picture shows", func(o *Options) *text { return &o.Note })},
			run: cmdMockAdd}),
		c(verb{name: "remove", summary: "take a design mock off a slice (only on the product manager's word)", args: "<SLICE-ID> <SHA256-START>", min: 2, most: 2,
			changes: true, run: cmdMockRemove}),
		c(verb{name: "list", summary: "the slice's design mocks and whether each is still sound; changes nothing", args: "<SLICE-ID>", min: 1, most: 1, run: cmdMockList}),
	}
}

// scenarioIDs is the scenario IDs the slice's spec has now, as the validator reads them.
func (e *env) scenarioIDs(sliceID string) ([]string, error) {
	spec, err := e.m.SpecOf(sliceID)
	if err != nil || spec == "" {
		return nil, err
	}
	_, model, _, err := e.analyze(spec, false)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, s := range model.Scenarios {
		if s.ID != nil && *s.ID != "" {
			ids = append(ids, *s.ID)
		}
	}
	return ids, nil
}

func (e *env) readPicture(path string) ([]byte, *rules.ImageFacts, error) {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if product.IsLink(path) || !product.IsFile(path) {
		return nil, nil, refusal.Newf(CodeMock, "%s is not a file on this computer.", path).Then("Name the picture's file, such as ~/Desktop/invite-screen.png.")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, rules.MockMaxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	facts, problem := rules.ImageFactsOf(data)
	if facts == nil {
		return nil, nil, refusal.Newf(CodeMock, "%s cannot be a design mock: %s. A design mock is a PNG or JPEG picture of at most %d MB and %d pixels a side.",
			filepath.Base(path), problem, rules.MockMaxBytes/(1024*1024), rules.MockMaxSide)
	}
	return data, facts, nil
}

// dropUnused removes pictures in the workspace that the work order no longer lists.
func (e *env) dropUnused(sliceID string, keep []product.Mock) {
	names := map[string]bool{}
	for _, m := range keep {
		names[rules.MockFileName(m.Rules())] = true
	}
	folder := e.m.MocksDir(sliceID)
	if product.IsLink(folder) {
		return
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && !names[entry.Name()] {
			_ = os.Remove(filepath.Join(folder, entry.Name()))
		}
	}
	if left, _ := os.ReadDir(folder); len(left) == 0 {
		_ = os.Remove(folder)
	}
}

func cmdMockAdd(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	id := e.c.Arg(0)
	s, err := e.m.EditableSlice(id)
	if err != nil {
		return nil, err
	}
	if len(s.Mocks) >= rules.MockLimit {
		return nil, refusal.Newf(CodeMock, "%s already has %d design mocks, the most a slice can have.", id, rules.MockLimit).Then("Remove one first.")
	}
	picture, facts, err := e.readPicture(e.c.Arg(1))
	if err != nil {
		return nil, err
	}
	for _, m := range s.Mocks {
		if m.SHA256 == facts.SHA256 {
			return nil, refusal.Newf(CodeMock, "That picture is already attached to %s.", id)
		}
	}
	var scenario *string
	if e.o.For.set {
		known, err := e.scenarioIDs(id)
		if err != nil {
			return nil, err
		}
		if !product.ScenarioRE.MatchString(e.o.For.v) || !contains(known, e.o.For.v) {
			next := "Write the spec's scenarios first."
			if len(known) > 0 {
				next = fmt.Sprintf("Its scenarios are %s.", strings.Join(known, ", "))
			}
			return nil, refusal.Newf(CodeMock, "'%s' is not a scenario in %s's spec.", work.Cut(e.o.For.v, 20), id).Then(next)
		}
		v := e.o.For.v
		scenario = &v
	}
	if e.o.Binding && scenario == nil {
		return nil, refusal.New(CodeMock, e.say("A binding mock is binding for one scenario: name it with --for AC-NN.",
			"A binding mock is binding for one scenario: choose the scenario it shows."))
	}
	var note *string
	if e.o.Note.set {
		n := strings.Join(strings.Fields(e.o.Note.v), " ")
		if !rules.IsMockNote(n) {
			return nil, refusal.Newf(CodeMock, "The note must be one line of plain text, at most %d characters, without ` < or >.", rules.MockNoteLimit)
		}
		note = &n
	}
	item := product.Mock{SHA256: facts.SHA256, Format: facts.Format, Width: facts.Width, Height: facts.Height, Bytes: facts.Bytes, For: scenario,
		Binding: e.o.Binding, Note: note}
	if err := store.WriteFile(filepath.Join(e.m.MocksDir(id), rules.MockFileName(item.Rules())), picture, 0o644); err != nil {
		return nil, err
	}
	err = e.m.Commit("Adding the design mock", func(tx *product.Tx) error {
		s.Mocks = append(s.Mocks, item)
		sort.Slice(s.Mocks, func(i, j int) bool { return s.Mocks[i].SHA256 < s.Mocks[j].SHA256 })
		return tx.PutSlice(s)
	})
	if after, readErr := e.m.ReadSlice(id); readErr == nil {
		e.dropUnused(id, after.Mocks)
	}
	if err != nil {
		return nil, err
	}
	words := " as a whole"
	if scenario != nil {
		words = " for " + *scenario
		if e.o.Binding {
			words += ", binding"
		}
	}
	return Answer{"slice": s, "mock": item, "factory_authorized": false,
		"note": e.say("Attached to "+id+words+". It goes to the builders with the slice when you mark it ready; the scenarios stay the authority.",
			"Attached to "+id+". It goes to the builders with the slice when you mark it ready.")}, nil
}

func (e *env) findMock(items []product.Mock, sliceID, given string) (product.Mock, error) {
	wanted := strings.ToLower(strings.TrimSpace(given))
	for _, suffix := range []string{".png", ".jpg"} {
		wanted = strings.TrimSuffix(wanted, suffix)
	}
	var matches []product.Mock
	for _, m := range items {
		if len(wanted) >= 8 && strings.HasPrefix(m.SHA256, wanted) {
			matches = append(matches, m)
		}
	}
	if len(matches) != 1 {
		return product.Mock{}, refusal.Newf(CodeMock, "No single design mock of %s starts with '%s'.", sliceID, work.Cut(given, 70)).
			Then(e.say("Name it by the start of its SHA-256 (at least 8 characters), as `slice mock list` shows it.",
				"It may have been removed already; the slice's Design mocks page lists the ones it has."))
	}
	return matches[0], nil
}

func cmdMockRemove(e *env) (any, error) {
	if err := e.prepare(); err != nil {
		return nil, err
	}
	id := e.c.Arg(0)
	var gone product.Mock
	var s *product.Slice
	err := e.m.Commit("Removing the design mock", func(tx *product.Tx) error {
		var err error
		if s, err = e.m.EditableSlice(id); err != nil {
			return err
		}
		if gone, err = e.findMock(s.Mocks, id, e.c.Arg(1)); err != nil {
			return err
		}
		var kept []product.Mock
		for _, m := range s.Mocks {
			if m.SHA256 != gone.SHA256 {
				kept = append(kept, m)
			}
		}
		s.Mocks = kept // nil when the last is removed: the field goes
		return tx.PutSlice(s)
	})
	if err != nil {
		return nil, err
	}
	e.dropUnused(id, s.Mocks)
	return Answer{"slice": s, "removed": gone, "factory_authorized": false, "note": fmt.Sprintf("Removed from %s. Nothing was sent anywhere.", id)}, nil
}

// mockProblem is what is wrong with one mock now: its picture missing or changed, or its scenario gone from the spec.
func (e *env) mockProblem(sliceID string, m product.Mock, scenarios []string, gone string) *string {
	path := filepath.Join(e.m.MocksDir(sliceID), rules.MockFileName(m.Rules()))
	var problem string
	if product.IsLink(path) || !product.IsFile(path) {
		problem = "its picture is missing from the workspace"
	} else if data, err := os.ReadFile(path); err != nil {
		problem = "its picture is missing from the workspace"
	} else if p := rules.CheckMockFile(m.Rules(), data); p != "" {
		problem = p
	} else if m.For != nil && !contains(scenarios, *m.For) {
		problem = fmt.Sprintf(gone, *m.For)
	}
	if problem == "" {
		return nil
	}
	return &problem
}

func cmdMockList(e *env) (any, error) {
	id := e.c.Arg(0)
	s, err := e.m.ReadSlice(id)
	if err != nil {
		return nil, err
	}
	scenarios, err := e.scenarioIDs(id)
	if err != nil {
		return nil, err
	}
	rows := []Answer{}
	for _, m := range s.Mocks {
		file := filepath.Join(e.m.MocksDir(id), rules.MockFileName(m.Rules()))
		rows = append(rows, Answer{"sha256": m.SHA256, "format": m.Format, "width": m.Width, "height": m.Height, "bytes": m.Bytes, "for": m.For,
			"binding": m.Binding, "note": m.Note, "file": e.say(file, rules.MockFileName(m.Rules())),
			"problem": e.mockProblem(id, m, scenarios, "the spec no longer has %s")})
	}
	return Answer{"slice_id": id, "mocks": rows, "limit": rules.MockLimit, "factory_authorized": false}, nil
}

// MocksForReady is the mocks a slice is marked ready with, and their bytes by file name, each checked again; refused
// when one is not sound. Nothing for a slice without mocks. For the handoff (`slice ready`).
func MocksForReady(c *cli.Call, m *product.Memory, n Needs, s *product.Slice) ([]product.Mock, map[string][]byte, error) {
	if len(s.Mocks) == 0 {
		return nil, map[string][]byte{}, nil
	}
	e := &env{c: c, m: m, n: n}
	var problems []string
	for _, p := range rules.MockProblems(product.MocksForRules(s.Mocks)) {
		problems = append(problems, "design mocks: "+p)
	}
	files := map[string][]byte{}
	if len(problems) == 0 {
		scenarios, err := e.scenarioIDs(s.SliceID)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range s.Mocks {
			name := rules.MockFileName(item.Rules())
			if p := e.mockProblem(s.SliceID, item, scenarios, "it is for %s, which the spec no longer has"); p != nil {
				problems = append(problems, fmt.Sprintf("design mock %s: %s; remove it and attach it again", item.SHA256[:12], *p))
				continue
			}
			data, _ := os.ReadFile(filepath.Join(m.MocksDir(s.SliceID), name))
			files[name] = data
		}
	}
	if len(problems) > 0 {
		return nil, nil, refusal.Newf(CodeMock, "%s cannot be marked ready yet:\n  %s", s.SliceID, strings.Join(problems, "\n  "))
	}
	return s.Mocks, files, nil
}
