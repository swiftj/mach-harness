package brief

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"mach/internal/gitx"
	"mach/internal/issues/rules"
	"mach/internal/store"
	"mach/internal/studio/product"
	"mach/internal/studio/shape/handoff"
)

// What crosses between the product memory and the hand-off when a slice is saved as an issue or taken from GitHub:
// its design mock pictures, and the technical needs another product manager published.

// Delivered is where a slice's design mocks were put for the product manager to commit (mocks.py deliver's answer).
type Delivered struct {
	Folder       string   `json:"folder"`
	CommitAs     string   `json:"commit_as"`
	Files        []string `json:"files"`
	FactoryWaits bool     `json:"factory_waits"`
	Note         string   `json:"note"`
}

// MocksDeliver puts the pictures of a slice saved as an issue where the product manager commits them, through the
// hand-off (the ready folder's one writer); nil for a slice without mocks. 0.38.1: mocks.py deliver.
func (w *Workspace) MocksDeliver(sliceID string, files map[string][]byte) (*Delivered, error) {
	m := w.e.m
	folder, err := handoff.DeliverMocks(m.Draft, sliceID, files)
	if err != nil || folder == "" {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	relative := "product/ready/" + sliceID + "/mocks/"
	return &Delivered{Folder: folder, CommitAs: relative, Files: names, FactoryWaits: true,
		Note: w.e.say(fmt.Sprintf("The builders hold %s until its design mocks are on the main branch. Commit the folder %s to the repository at %s, "+
			"with nothing else in it, or hand it to an engineer to commit.", sliceID, m.Relative(folder), relative),
			fmt.Sprintf("The builders hold %s until its design mocks are in the project's repository, at %s.", sliceID, relative))}, nil
}

var mainRefRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// mainRef is the shared remote's main branch as this copy last fetched it: origin/HEAD, else origin/main.
// 0.38.1: project_export._main_ref.
func (w *Workspace) mainRef() string {
	head, err := gitx.At(w.e.m.Project).Out(w.e.c, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD")
	if err == nil && mainRefRE.MatchString(head) {
		return head
	}
	return "origin/main"
}

// picture is a design mock's picture for a slice saved as an issue: this workspace's copy (the draft's, or its own
// ready folder's), else the file committed at product/ready/SLICE-NNN/mocks/ on the main branch, read with Git without
// touching the checkout. nil when there is none. 0.38.1: project_export._picture.
func (w *Workspace) picture(ref, sliceID, name string) []byte {
	m := w.e.m
	for _, path := range []string{filepath.Join(m.MocksDir(sliceID), name), handoff.ReadyPath(m.Project, sliceID, "mocks", name)} {
		if product.IsFile(path) {
			if data, err := os.ReadFile(path); err == nil && len(data) <= rules.MockMaxBytes {
				return data
			}
		}
	}
	repo := gitx.At(m.Project)
	where := ref + ":product/ready/" + sliceID + "/mocks/" + name
	size, err := repo.Out(w.e.c, "cat-file", "-s", where)
	if n, convErr := strconv.Atoi(size); err != nil || convErr != nil || n > rules.MockMaxBytes {
		return nil
	}
	data, err := repo.Raw(w.e.c, "cat-file", "blob", where)
	if err != nil {
		return nil
	}
	return []byte(data)
}

// MocksForTake brings the pictures of a slice taken from GitHub: each read as export reads it and checked against its
// approved SHA-256, then written into the draft's mocks folder of into ("" for sliceID). When one is missing or not
// the approved one, nothing is written, and the words say the slice opens without them and how they come.
// 0.38.1: mocks.py for_take.
func (w *Workspace) MocksForTake(sliceID string, number int, items []rules.Mock, into string) (bool, string, error) {
	ref := w.mainRef()
	files := map[string][]byte{}
	for _, item := range items {
		name := rules.MockFileName(item)
		data := w.picture(ref, sliceID, name)
		if data == nil || rules.CheckMockFile(item, data) != "" {
			return false, fmt.Sprintf("#%d has design mocks, and their pictures are not on the main branch here yet (or are not the approved ones). "+
				"So %s is open here without them, as a draft, not as approved. %s", number, sliceID, mocksCome), nil
		}
		files[name] = data
	}
	if into == "" {
		into = sliceID
	}
	for name, data := range files {
		if err := store.WriteFile(filepath.Join(w.e.m.MocksDir(into), name), data, 0o644); err != nil {
			return false, "", fmt.Errorf("writing the design mocks of %s: %w", into, err)
		}
	}
	return true, "", nil
}

// NeedsTaken is the technical needs taken at a refresh.
type NeedsTaken struct {
	Revision int    `json:"revision"`
	Note     string `json:"note"`
}

// TakeNeeds takes, after a refresh, the newer approved technical needs another product manager published, when
// nothing here is unpublished (as the principles are); nil when there is nothing to take. 0.38.1: needs.py
// take_at_refresh.
func TakeNeeds(m *product.Memory, h *handoff.Handoff) (*NeedsTaken, error) {
	l := h.Load()
	items, revision, digest, none, by, ok := handoff.Needs.SeenItems(l)
	if !ok || !handoff.Needs.View(l).NewerElsewhere || !m.HasProject() {
		return nil, nil
	}
	mine, mineNone, err := m.ReadNeeds()
	if err != nil {
		return nil, err
	}
	record := handoff.Needs.Record(l)
	same := record.SHA256 != nil && *record.SHA256 == rules.NeedsSHA256(product.NeedsForRules(mine)) &&
		slices.Equal(nonEmpty(record.None), nonEmpty(mineNone))
	if len(mine) > 0 && (record.Run != nil || !same) {
		return nil, nil
	}
	var theirs []rules.Need
	if err := json.Unmarshal(items, &theirs); err != nil {
		return nil, fmt.Errorf("reading the technical needs GitHub holds: %w", err)
	}
	list := make([]product.Need, len(theirs))
	for i, n := range theirs {
		list[i] = product.NeedFromRules(n)
	}
	err = m.Commit("Taking the technical needs from GitHub", func(tx *product.Tx) error { return tx.PutNeeds(list, none) })
	if err != nil {
		return nil, err
	}
	if err := h.TakeSet(handoff.Needs, revision, digest, items, none, by); err != nil {
		return nil, err
	}
	return &NeedsTaken{Revision: revision, Note: fmt.Sprintf("Another product manager published version %d of the technical needs; "+
		"it was taken, since you had no unpublished changes.", revision)}, nil
}

func nonEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
