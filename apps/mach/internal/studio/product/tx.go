package product

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"mach/internal/refusal"
	"mach/internal/store"
)

// Tx is one change to the product records, made under the memory's lock. Records are read through it and staged with
// its Put methods; Memory.Commit writes them, checks the whole memory, and puts every file back when the change would
// leave the records inconsistent.
type Tx struct {
	m      *Memory
	staged []staged
}

type staged struct {
	path   string
	record any
	bump   *int // the record's revision, raised by one when the file existed and changed
}

// Memory is the memory the change is made to.
func (tx *Tx) Memory() *Memory { return tx.m }

// PutProject stages the project. A changed project gets the next revision.
func (tx *Tx) PutProject(p *Project) {
	tx.staged = append(tx.staged, staged{path: tx.m.ProjectPath(), record: p, bump: &p.Revision})
}

// PutEpic stages an epic. A changed epic gets the next revision.
func (tx *Tx) PutEpic(e *Epic) error {
	path, err := tx.m.EpicPath(e.EpicID)
	if err != nil {
		return err
	}
	tx.staged = append(tx.staged, staged{path: path, record: e, bump: &e.Revision})
	return nil
}

// PutSlice stages a slice's work order. A changed slice gets the next revision.
func (tx *Tx) PutSlice(s *Slice) error {
	path, err := tx.m.SlicePath(s.SliceID)
	if err != nil {
		return err
	}
	tx.staged = append(tx.staged, staged{path: path, record: s, bump: &s.Revision})
	return nil
}

// PutPrinciples stages the principles file.
func (tx *Tx) PutPrinciples(items []Principle) error {
	id, err := tx.m.ProjectID()
	if err != nil {
		return err
	}
	if items == nil {
		items = []Principle{}
	}
	tx.staged = append(tx.staged, staged{path: tx.m.PrinciplesPath(), record: &Principles{Principles: items, ProjectID: id, SchemaVersion: SchemaVersion}})
	return nil
}

// PutNeeds stages the technical needs file; the kinds with nothing to say are kept in the kinds' own order.
func (tx *Tx) PutNeeds(items []Need, none []string) error {
	id, err := tx.m.ProjectID()
	if err != nil {
		return err
	}
	if items == nil {
		items = []Need{}
	}
	ordered := []string{}
	for _, kind := range NeedKinds {
		if slices.Contains(none, kind) {
			ordered = append(ordered, kind)
		}
	}
	tx.staged = append(tx.staged, staged{path: tx.m.NeedsPath(), record: &Needs{Needs: items, None: ordered, ProjectID: id, SchemaVersion: SchemaVersion}})
	return nil
}

// Commit makes one change to the product records: change stages records on the Tx, then each is written (when it
// changed), and the whole memory is checked. When the change introduces a structural problem that was not there
// before, every file is put back and the change is refused (studio-inconsistent), naming the problems; a problem
// elsewhere never blocks an unrelated change. what names the change for a person ("Adding the epic").
// 0.38.1: studio.py commit_or_restore and save_product_file.
func (m *Memory) Commit(what string, change func(tx *Tx) error) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	tx := &Tx{m: m}
	if err := change(tx); err != nil {
		return err
	}
	before := map[string]bool{}
	for _, e := range Validate(m.Draft).Errors {
		before[e] = true
	}
	type kept struct {
		path string
		data []byte
		had  bool
	}
	var saved []kept
	restore := func() {
		for i := len(saved) - 1; i >= 0; i-- {
			k := saved[i]
			if k.had {
				_ = os.WriteFile(k.path, k.data, 0o644)
			} else {
				_ = os.Remove(k.path)
			}
		}
	}
	for _, s := range tx.staged {
		data, readErr := os.ReadFile(s.path)
		saved = append(saved, kept{path: s.path, data: data, had: readErr == nil})
		if _, err := tx.save(s, readErr == nil); err != nil {
			restore()
			return err
		}
	}
	var introduced []string
	for _, e := range Validate(m.Draft).Errors {
		if !before[e] {
			introduced = append(introduced, e)
		}
	}
	if len(introduced) > 0 {
		restore()
		return refusal.Newf(CodeInconsistent, "%s would leave the product records inconsistent, so nothing was changed:\n  %s", what,
			strings.Join(introduced, "\n  ")).Then("Fix what it names, then try again.")
	}
	return nil
}

// save writes one staged record when its bytes changed, raising its revision first when the file existed.
func (tx *Tx) save(s staged, existed bool) (bool, error) {
	if s.bump == nil || !existed {
		return write(s.path, s.record)
	}
	unchanged, err := sameAsFile(s.path, s.record)
	if err != nil || unchanged {
		return false, err
	}
	*s.bump++
	return write(s.path, s.record)
}

func sameAsFile(path string, v any) (bool, error) {
	before, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	data, err := store.Marshal(v)
	if err != nil {
		return false, err
	}
	return string(before) == string(data), nil
}

// Locked runs do under the memory's lock, for a change that moves records between files rather than staging them
// (renumbering a draft: a record written under its new ID and the old file removed). Nothing is checked afterwards;
// the caller reports the memory's structural state. 0.38.1: studio.py renumber wrote its files directly.
func (m *Memory) Locked(do func() error) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return do()
}

// Record writes a record as bookkeeping: no new revision and no structural check (a slice check's result, a resumed
// slice's state, a widening found by a check). 0.38.1: studio.py save(..., bump=False).
func (m *Memory) Record(s *Slice) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	path, err := m.SlicePath(s.SliceID)
	if err != nil {
		return err
	}
	if _, err := write(path, s); err != nil {
		return fmt.Errorf("recording %s: %w", s.SliceID, err)
	}
	return nil
}
