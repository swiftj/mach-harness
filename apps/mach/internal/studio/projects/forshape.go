package projects

import (
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/refusal"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/tracker"
)

// What shaping and handing off (internal/studio/shape) call of joining (0.38.1: join.py), wired in
// internal/studio/join_shape.go. Their signatures are fixed; their bodies are joining's.

// CodeReadyWithoutMocks is the refusal of marking ready a slice brought in from GitHub without the design mock
// pictures its issue carries (0.38.1's hint ready_without_mocks): the app offers to mark it ready without them.
const CodeReadyWithoutMocks = "ready-without-mocks"

// JoinFound is join.join as a refresh calls it: what GitHub holds (found, as shape.ReadGitHub read it) and this
// workspace lacks, taken in; the join's answer as JSON. app words it for Product Studio's app.
//
// Taking a slice runs shaping's own `slice take` with shaping's needs, which this signature cannot carry: JoinFound
// takes the project, its epics and its ideas, and refuses under not-joined when a slice is to be taken. A refresh
// joined to this package calls JoinFoundWith with joining's needs instead.
func JoinFound(c *cli.Call, found *shape.Found, app bool) (jsontext.Value, error) {
	return JoinFoundWith(c, Needs{}, found, app)
}

// AfterRefresh is what a join says of itself once the refresh after it is done (0.38.1: studio.refreshed's part for
// joined), for shaping's `refresh`: joined is the join's answer, refreshed the refresh's. A join that took nothing is
// answered as it is.
func AfterRefresh(c *cli.Call, gh tracker.GitHub, joined jsontext.Value, refreshed map[string]any, app bool) (jsontext.Value, error) {
	var j Joined
	if err := jsonUnmarshal(joined, &j); err != nil || !j.Joined {
		return joined, nil
	}
	s, err := newStudio(c, app, gh)
	if err != nil {
		return nil, err
	}
	if err := s.afterRefresh(&j, refreshed); err != nil {
		return nil, err
	}
	return toValue(&j), nil
}

// BeforeReady is join.before_ready: `slice ready` on a slice brought in from GitHub without an approval for its text
// says first what the person is approving ("" for nothing to say). One brought in without the design mock pictures its
// issue carries is not marked ready without them unless the person says so (withoutMocks): it refuses under
// ready-without-mocks.
func BeforeReady(c *cli.Call, sliceID string, withoutMocks bool, app bool) (string, error) {
	s, err := newStudio(c, app, nil)
	if err != nil {
		return "", err
	}
	entry := s.ledger().Slices[sliceID]
	if entry == nil || entry.NotApproved == nil {
		return "", nil
	}
	record := entry.NotApproved
	work, _ := readObj(s.draftPath(relSlice(sliceID)))
	if record.Why == "mocks" && len(mocksOf(work)) == 0 && !withoutMocks {
		count := record.Mocks
		if count < 1 {
			count = 1
		}
		is, it := "are", "them"
		if count == 1 {
			is, it = "is", "it"
		}
		lead := sprintf("%s's issue on GitHub carries %s that %s not on the main branch here yet. Marking it ready now would save it without %s, so "+
			"nothing was changed. They come at the first refresh after this computer has the main branch with them (after a pull or fetch).",
			sliceID, plural(count, "design mock picture"), is, it)
		return "", refusal.New(CodeReadyWithoutMocks, lead+s.say(" To mark it ready without them, say so (slice ready "+sliceID+" --without-mocks).",
			" You can also mark it ready without them."))
	}
	switch record.Why {
	case "mocks":
		return sliceID + " is marked ready without the design mock pictures its issue carried on GitHub, as you asked.", nil
	case "edited":
		who := "someone"
		if record.ApprovedBy != nil && *record.ApprovedBy != "" {
			who = "@" + *record.ApprovedBy
		}
		return sprintf("%s approved a different text of %s (version %d); the text on GitHub was changed after that. You marked this text ready, so it "+
			"is approved as yours.", who, sliceID, record.Revision), nil
	}
	return "", nil
}

// SetSliceAside is join.set_aside: the product manager's copy of a slice kept (under .factory/studio/replaced/) and taken
// off before GitHub's version is taken. restore puts it back if taking GitHub's version fails; where is the kept
// folder, relative to the project ("" when there was nothing to keep).
func SetSliceAside(c *cli.Call, sliceID string) (restore func() error, where string, err error) {
	s, err := newStudio(c, false, nil)
	if err != nil {
		return nil, "", err
	}
	h, err := s.hand()
	if err != nil {
		return nil, "", err
	}
	kept, err := s.setSliceAside(h, sliceID)
	if err != nil {
		return nil, "", err
	}
	return kept.restore, kept.where, nil
}
