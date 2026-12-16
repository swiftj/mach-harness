package engine

import "regexp"

// 0.53.0: a product manager's plan shared with the team on GitHub before anything is ready (HOST.md section 12).
// Sharing, taking a shared draft off GitHub, assigning, making placeholder slices and bringing in a slice written
// before Product Studio are the product manager's acts, on their word; the interviewer can run none of them
// (interview/command.go). `status` with `mine` is in ops.go.

// LoginPattern bounds who a slice is assigned to before MACH sees it: "me", or something shaped like a GitHub login
// (letters, digits and single hyphens, at most 39 characters). Whether GitHub knows the login is MACH's to say, and
// GitHub's: a login it will not take is kept here with MACH's sentence saying what to do.
var LoginPattern = regexp.MustCompile(`^(?:me|[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?)$`)

// ShareArgs serves share and share.preview: the whole plan, one epic (epic_id) or one slice (slice_id), never both.
// Confirm is the product manager's word to make more than 20 issues; the preview says how many.
type ShareArgs struct {
	SliceID string `json:"slice_id"`
	EpicID  string `json:"epic_id"`
	Confirm bool   `json:"confirm"`
	preview bool
}

func (a *ShareArgs) Argv() ([]string, error) {
	argv := []string{"share"}
	switch {
	case a.SliceID != "" && a.EpicID != "":
		return nil, invalid("Give slice_id or epic_id, not both.")
	case a.SliceID != "":
		if err := checkID("slice_id", a.SliceID, SliceIDPattern, "SLICE-001"); err != nil {
			return nil, err
		}
		argv = append(argv, a.SliceID)
	case a.EpicID != "":
		if err := checkID("epic_id", a.EpicID, EpicIDPattern, "EPIC-001"); err != nil {
			return nil, err
		}
		argv = append(argv, flag("epic", a.EpicID))
	}
	if a.preview {
		if a.Confirm {
			return nil, invalid("A preview writes nothing; confirm is for share.")
		}
		return append(argv, "--dry-run"), nil
	}
	if a.Confirm {
		argv = append(argv, "--confirm")
	}
	return argv, nil
}

// UnshareArgs serves unshare: a shared draft taken off GitHub; it stays on this computer.
type UnshareArgs struct {
	SliceID string `json:"slice_id"`
}

func (a *UnshareArgs) Argv() ([]string, error) {
	if err := checkID("slice_id", a.SliceID, SliceIDPattern, "SLICE-001"); err != nil {
		return nil, err
	}
	return []string{"unshare", a.SliceID}, nil
}

// SliceAssignArgs serves slice.assign: who is refining a slice, by GitHub login or "me". Never a lock.
type SliceAssignArgs struct {
	SliceID string `json:"slice_id"`
	To      string `json:"to"`
}

func (a *SliceAssignArgs) Argv() ([]string, error) {
	if err := checkID("slice_id", a.SliceID, SliceIDPattern, "SLICE-001"); err != nil {
		return nil, err
	}
	if a.To == "" {
		return nil, invalid("to is required: a GitHub login, or me.")
	}
	if !LoginPattern.MatchString(a.To) {
		return nil, invalid("to must be a GitHub login, such as octocat, or me.")
	}
	return []string{"slice", "assign", a.SliceID, flag("to", a.To)}, nil
}

// SlicePlaceholderArgs serves slice.placeholder: the IDs earlier specs reserved that have no slice, listed; with
// confirm, a placeholder slice made for each.
type SlicePlaceholderArgs struct {
	Confirm bool `json:"confirm"`
}

func (a *SlicePlaceholderArgs) Argv() ([]string, error) {
	argv := []string{"slice", "placeholder", "--from-reserved"}
	if a.Confirm {
		argv = append(argv, "--confirm")
	}
	return argv, nil
}

// SliceAdoptArgs serves slice.adopt: a slice written before Product Studio, brought in under an epic.
type SliceAdoptArgs struct {
	SliceID string `json:"slice_id"`
	Epic    string `json:"epic"`
}

func (a *SliceAdoptArgs) Argv() ([]string, error) {
	if err := checkID("slice_id", a.SliceID, SliceIDPattern, "SLICE-001"); err != nil {
		return nil, err
	}
	if err := checkID("epic", a.Epic, EpicIDPattern, "EPIC-001"); err != nil {
		return nil, err
	}
	return []string{"slice", "adopt", a.SliceID, flag("epic", a.Epic)}, nil
}

func init() {
	// Reaching GitHub: sharing (its preview reads what GitHub holds and writes nothing), taking a draft off GitHub,
	// and assigning (a slice only on this computer is shared first).
	register(Operation{Name: "share.preview", New: func() Args { return &ShareArgs{preview: true} }, Network: true, ReadOnly: true})
	register(Operation{Name: "share", New: func() Args { return &ShareArgs{} }, Network: true})
	register(Operation{Name: "unshare", New: func() Args { return &UnshareArgs{} }, Network: true})
	register(Operation{Name: "slice.assign", New: func() Args { return &SliceAssignArgs{} }, Network: true})
	register(Operation{Name: "slice.unassign", New: func() Args { return &SliceIDArgs{verb: "unassign"} }, Network: true})
	// On this computer: placeholder slices from the reserved IDs, and a slice brought in from the repository's own
	// files (its integration branch or the project's folder).
	register(Operation{Name: "slice.placeholder", New: func() Args { return &SlicePlaceholderArgs{} }})
	register(Operation{Name: "slice.adopt", New: func() Args { return &SliceAdoptArgs{} }})
}
