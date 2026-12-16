package projects

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/studio/shape"
	"mach/internal/studio/shape/handoff"
	"mach/internal/studio/shape/replaced"
)

// Taking the project from GitHub (join.py): everything GitHub holds for this repository's project, written into this
// workspace. A product manager who clones a repository someone else defined a product in never types it again: the
// project's record, every epic, every slice through `slice take`'s own writer in the state GitHub holds it, and the
// published ideas, listed. It never writes to GitHub, and never overwrites or renumbers what is here except by the
// rules `slice take` and export apply: a draft changed here wins; an unchanged copy here is brought to the newer
// version on GitHub (the copy here is kept first); a different draft of this person's under the same number gets
// the next free number. Run again, it brings only what is new or changed.

var stateOrder = []string{"ready", "being_built", "question", "shipped", "to_approve", "shared", "draft"}

var stateWords = map[string]string{"ready": "ready", "being_built": "being built", "question": "with a question from the builders", "shipped": "shipped",
	"to_approve": "to approve again", "shared": "shared drafts", "draft": "not marked ready"}

const ideaLacks = "Its brief is on GitHub. Its exploring, lookups, case and verdict are kept only on the computer where it was written, so it is " +
	"listed here to read and is not in your ideas."

const severalPrefix = "This repository has more than one project issue on GitHub"

var whatToDo = map[string][2]string{
	"no_gh": {"Install the GitHub tool (gh, from cli.github.com) and sign in with gh auth login; MACH then brings in this repository's project by itself. " +
		"To start a product of your own here instead, say so (project init --anyway).",
		"Install the GitHub tool (gh, from cli.github.com) on this computer and sign in to it; MACH then brings in this repository's project by itself. " +
			"You can also start a product of your own here instead."},
	"auth": {"Sign in to GitHub with gh auth login; MACH then brings in this repository's project by itself. To start a product of your own here " +
		"instead, say so (project init --anyway).",
		"Sign in to GitHub with the GitHub tool on this computer; MACH then brings in this repository's project by itself. You can also start a " +
			"product of your own here instead."},
}

// Joined is what `project join` answers (and refresh's `joined`).
type Joined struct {
	Joined             bool                   `json:"joined"`
	GitHub             JoinGitHub             `json:"github"`
	Project            *JoinedProject         `json:"project"`
	ProjectOnGitHub    Shown[ProjectOnGitHub] `json:"project_on_github,omitzero"`
	Taken              Taken                  `json:"taken"`
	Updated            []JoinedSlice          `json:"updated,omitzero"`
	AlreadyHere        *AlreadyHere           `json:"already_here,omitzero"`
	NotTaken           []NotIncluded          `json:"not_taken,omitzero"`
	Renumbered         []JoinRenumbered       `json:"renumbered,omitzero"`
	Warned             []string               `json:"warned,omitzero"`
	KeptChanged        []LastingRow           `json:"kept_changed,omitzero"`
	WaitingForImport   []string               `json:"waiting_for_import,omitzero"`
	Undecided          []LastingRow           `json:"undecided,omitzero"`
	Withdrawn          []LastingRow           `json:"withdrawn,omitzero"` // 0.53.0: shared drafts the person who shared them took off GitHub
	ExtraIssues        []int                  `json:"extra_issues,omitzero"`
	ReplacedProject    *ReplacedProject       `json:"replaced_project,omitzero"`
	MocksBrought       []string               `json:"mocks_brought,omitzero"`
	Remaining          *int                   `json:"remaining"`
	OnlyOnTheirMachine string                 `json:"only_on_their_computer,omitzero"`
	ProjectWords       string                 `json:"project_words,omitzero"`
	InWords            []string               `json:"in_words,omitzero"`
	FactoryAuthorized  bool                   `json:"factory_authorized"`
	Note               string                 `json:"note"`
}

func (j *Joined) Words() string { return j.Note }

// Shown is a key that is either left out or written, null included: 0.38.1 wrote some keys as null on one path of an
// answer and left them out on the others.
type Shown[T any] struct {
	Set   bool
	Value *T
}

// Show is v written, null when nil.
func Show[T any](v *T) Shown[T] { return Shown[T]{Set: true, Value: v} }

func (s Shown[T]) IsZero() bool { return !s.Set }

func (s Shown[T]) MarshalJSON() ([]byte, error) { return json.Marshal(s.Value) }

func (s *Shown[T]) UnmarshalJSON(data []byte) error {
	s.Set = true
	return json.Unmarshal(data, &s.Value)
}

// JoinGitHub is whether and how GitHub was read.
type JoinGitHub struct {
	Connected  bool          `json:"connected"`
	Checked    bool          `json:"checked"`
	Problem    *string       `json:"problem"`
	Kind       Shown[string] `json:"kind,omitzero"`   // on a failure only, null included
	Advice     Shown[string] `json:"advice,omitzero"` // on a failure only, null included
	Repository string        `json:"repository,omitzero"`
}

// JoinedProject is the project this workspace now holds.
type JoinedProject struct {
	ProjectID string  `json:"project_id"`
	Name      *string `json:"name"`
	Issue     *int    `json:"issue"`
	URL       *string `json:"url"`
}

// ProjectOnGitHub is a project issue whose text MACH cannot read.
type ProjectOnGitHub struct {
	Issue    int     `json:"issue"`
	Readable bool    `json:"readable"`
	URL      *string `json:"url"`
}

// Taken is what was taken.
type Taken struct {
	Project    bool          `json:"project"`
	Principles bool          `json:"principles"`
	Needs      bool          `json:"needs"`
	Epics      []TakenEpic   `json:"epics"`
	Slices     []JoinedSlice `json:"slices"`
	Ideas      []TakenIdea   `json:"ideas"`
}

// TakenEpic is an epic taken from GitHub.
type TakenEpic struct {
	EpicID string `json:"epic_id"`
	Issue  int    `json:"issue"`
	Title  string `json:"title"`
}

// TakenIdea is a published idea listed to read.
type TakenIdea struct {
	shape.IdeaOnGitHub
	Lacks string `json:"lacks"`
}

// JoinedSlice is a slice taken from GitHub, and where it stands.
type JoinedSlice struct {
	SliceID      string               `json:"slice_id"`
	Issue        *int                 `json:"issue"`
	Title        *string              `json:"title,omitzero"`
	State        string               `json:"state"`
	ApprovedBy   *string              `json:"approved_by,omitzero"`
	EpicID       string               `json:"epic_id,omitzero"`
	DependencyOf string               `json:"dependency_of,omitzero"`
	NotApproved  *handoff.NotApproved `json:"not_approved,omitzero"`
	Warned       []string             `json:"warned,omitzero"`
	WasVersion   *int                 `json:"was_version,omitzero"`
	Why          string               `json:"why,omitzero"`
	KeptYours    *string              `json:"kept_yours,omitzero"`
}

// AlreadyHere is what this workspace already held.
type AlreadyHere struct {
	Project bool     `json:"project"`
	Epics   []string `json:"epics"`
	Slices  []string `json:"slices"`
}

// JoinRenumbered is a draft or epic of this person's that moved so GitHub's could come in under its own number.
type JoinRenumbered struct {
	What string `json:"what"`
	From string `json:"from"`
	To   string `json:"to"`
}

// LastingRow is a slice here that a join left as it is, and why: changed here without being reopened, or one MACH
// cannot tell apart from GitHub's version.
type LastingRow struct {
	SliceID string `json:"slice_id"`
	Issue   int    `json:"issue"`
	Words   string `json:"words"`
}

// ReplacedProject is what taking GitHub's project over this workspace's own did.
type ReplacedProject struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Issue int    `json:"issue"`
	Kept  string `json:"kept"`
	Words string `json:"words"`
}

// JoinedNote is the one note status carries about a project that came from GitHub.
type JoinedNote struct {
	At    string  `json:"at"`
	Issue int     `json:"issue"`
	URL   *string `json:"url"`
	Text  *string `json:"text"`
}

func emptyTaken() Taken {
	return Taken{Epics: []TakenEpic{}, Slices: []JoinedSlice{}, Ideas: []TakenIdea{}}
}

func stateOf(label string, approvedHere bool) string {
	if label == "mach:shipped" {
		return "shipped"
	}
	if label == "mach:proposed" {
		return "shared" // 0.53.0: a draft shared before it is ready
	}
	if !approvedHere {
		if label != "" {
			return "to_approve"
		}
		return "draft"
	}
	switch label {
	case "mach:building":
		return "being_built"
	case "mach:question":
		return "question"
	}
	return "ready"
}

func countsWords(states []string) string {
	var found []string
	for _, key := range stateOrder {
		n := 0
		for _, s := range states {
			if s == key {
				n++
			}
		}
		if n > 0 {
			found = append(found, sprintf("%d %s", n, stateWords[key]))
		}
	}
	return listing(found)
}

func issueURL(repository string, number int) *string {
	url, err := rules.IssueURL(repository, number)
	if err != nil {
		return nil
	}
	return &url
}

func hostClean(text string) *string {
	if text == "" {
		return nil
	}
	clean := rules.ListTitle(text)
	return &clean
}

// JoinFoundWith is join.join as a refresh calls it: what GitHub holds (found, as shape.ReadGitHub read it) and this
// workspace lacks, taken in; the join's answer as JSON. app words it for Product Studio's app. Taking a slice runs
// `slice take`, through needs.
func JoinFoundWith(c *cli.Call, needs Needs, found *shape.Found, app bool) (jsontext.Value, error) {
	s, err := newStudio(c, app, needs.GitHub)
	if err != nil {
		return nil, err
	}
	joined, err := s.join(c, needs, found, 0)
	if err != nil {
		return nil, err
	}
	return toValue(joined), nil
}

// join takes into this workspace what GitHub holds for this repository's project and the workspace lacks, or holds
// an unchanged copy of that GitHub has changed since. With batch, at most that many slices are taken, and remaining
// says how many are left. Writes nothing to GitHub. GitHub's text is data: it is checked, never followed.
func (s *Studio) join(c *cli.Call, needs Needs, found *shape.Found, batch int) (*Joined, error) {
	m, err := s.memory()
	if err != nil {
		return nil, err
	}
	if err := m.Prepare(c); err != nil {
		return nil, err
	}
	h, err := s.hand()
	if err != nil {
		return nil, err
	}
	if found == nil {
		found = shape.ReadGitHub(c, h, s.stamp())
	}
	zero := 0
	if !found.Checked {
		if found.Connected && found.Problem != "" {
			return s.failure(h, found), nil
		}
		return &Joined{GitHub: JoinGitHub{}, Taken: emptyTaken(), Remaining: &zero,
			Note: "This repository is not on GitHub, so there is no project there to bring in."}, nil
	}
	repository := found.Repository
	result := &Joined{Joined: true, GitHub: JoinGitHub{Connected: true, Checked: true, Repository: repository}, Taken: emptyTaken(),
		Updated: []JoinedSlice{}, AlreadyHere: &AlreadyHere{Epics: []string{}, Slices: []string{}}, NotTaken: []NotIncluded{},
		Renumbered: []JoinRenumbered{}, Warned: []string{}, KeptChanged: []LastingRow{}, WaitingForImport: []string{}, Undecided: []LastingRow{},
		Remaining: &zero}
	remaining := 0
	// ---- the project ----
	if !s.hasProject() {
		ledger := h.Load()
		following := 0
		if ledger.Repo() == repository && ledger.Project != nil {
			following = ledger.Project.Number
		}
		chosen, numbers := found.ProjectToTake(following)
		if chosen == nil {
			result.Joined = false
			result.ProjectOnGitHub = Show[ProjectOnGitHub](nil)
			result.Note = "GitHub holds no project for this repository yet, so there is nothing to bring in."
			return result, nil
		}
		s.several(result, numbers, *chosen, following)
		if !shape.Readable(*chosen) {
			result.Joined = false
			result.ProjectOnGitHub = Show(&ProjectOnGitHub{Issue: chosen.Number, Readable: false, URL: issueURL(repository, chosen.Number)})
			result.Note = sprintf("This repository has a project issue on GitHub (#%d), but its text is not in the form MACH writes, so MACH cannot bring the "+
				"project in from it. Define the product here with your own words: the first slice you mark ready writes them to #%d.", chosen.Number, chosen.Number)
			return result, nil
		}
		if err := s.commitProject(m, *chosen, "Taking the project from GitHub"); err != nil {
			return nil, err
		}
		if err := h.LinkProject(repository, *chosen, false); err != nil {
			return nil, err
		}
		result.Taken.Project = true
		if err := s.noteJoined(m, chosen.Number, issueURL(repository, chosen.Number)); err != nil {
			return nil, err
		}
	} else {
		result.AlreadyHere.Project = true
	}
	project, _ := s.projectRecord()
	number, whyNot := projectIssueOf(found, h.Load(), str(project, "project_id"))
	if whyNot != "" && h.Load().NeverSaved() && UnfinishedImport(s.Project) == nil { // never over a project an unfinished import placed
		// This workspace's own project was never saved to GitHub, and the repository holds another: one project per
		// repository, so GitHub's is taken; this one's record is kept whole, its epics and drafts stay as drafts.
		took, err := s.takeOverProject(c, m, h, found, project)
		if err != nil {
			return nil, err
		}
		if took != nil {
			if err := s.noteJoined(m, took.Issue, issueURL(repository, took.Issue)); err != nil {
				return nil, err
			}
			result.Warned = append(result.Warned, took.Words)
			result.ReplacedProject = took
			result.Taken.Project = true
			result.AlreadyHere.Project = false
			project, _ = s.projectRecord()
			number, whyNot = projectIssueOf(found, h.Load(), str(project, "project_id"))
		}
	}
	result.Project = &JoinedProject{ProjectID: str(project, "project_id"), Name: hostClean(str(project, "name")), Issue: number}
	if number != nil {
		result.Project.URL = issueURL(repository, *number)
	}
	if whyNot != "" {
		result.Joined = false
		result.Note = whyNot
		return result, nil
	}
	if _, err := s.adoptBases(h, found); err != nil { // a workspace from before the base gets one, never guessed
		return nil, err
	}
	waiting := s.importWaiting()

	// ---- the epics ----
	elsewhere := map[string]string{} // epic IDs here that are a different epic from GitHub's: their slices are not taken
	chosenE := found.ChosenEpics()
	for _, epicID := range keys(chosenE) {
		item := chosenE[epicID]
		localEpics := s.epics()
		linked := 0
		if link := h.Load().Epics[epicID]; link != nil {
			linked = link.Number
		}
		if _, here := localEpics[epicID]; here && linked == item.Number {
			result.AlreadyHere.Epics = append(result.AlreadyHere.Epics, epicID)
			continue
		}
		if waiting != nil && waiting["EPIC"][number2(epicID)] {
			result.WaitingForImport = append(result.WaitingForImport, epicID)
			elsewhere[epicID] = ""
			continue
		}
		if local, here := localEpics[epicID]; here {
			sameTitle := rules.IssueTitle(str(local, "title")) == rules.IssueTitle(item.Title)
			if linked == 0 && sameTitle {
				if err := h.LinkEpic(epicID, item.Number); err != nil {
					return nil, err
				}
				result.AlreadyHere.Epics = append(result.AlreadyHere.Epics, epicID)
				continue
			}
			if linked != 0 {
				elsewhere[epicID] = sprintf("%s here is your own epic, already saved as #%d, and GitHub's %s (#%d) is a different epic, so its slices were not "+
					"brought in. The merge of the builders' work settles which stays.", epicID, linked, epicID, item.Number)
				n := item.Number
				result.NotTaken = append(result.NotTaken, NotIncluded{ID: epicID, What: "epic", Issue: &n, Reason: elsewhere[epicID]})
				continue
			}
			if needs.Join.RenumberEpic == nil {
				return nil, notJoined("giving an epic a new number (epic renumber)")
			}
			moved, err := needs.Join.RenumberEpic(c, epicID)
			if err != nil {
				return nil, err
			}
			result.Renumbered = append(result.Renumbered, JoinRenumbered{From: epicID, To: moved, What: "epic"})
			result.Warned = append(result.Warned, sprintf("Your epic %s is now %s, so GitHub's %s (#%d) could come in under its own number.", epicID, moved, epicID, item.Number))
		}
		record := epicRecordOf(epicID, str(project, "project_id"), item)
		if err := s.commitEpic(m, record, "Taking "+epicID+" from GitHub"); err != nil {
			if _, ok := refusal.As(err); !ok {
				return nil, err
			}
			n := item.Number
			result.NotTaken = append(result.NotTaken, NotIncluded{ID: epicID, What: "epic", Issue: &n, Reason: err.Error()})
			continue
		}
		if err := h.LinkEpic(epicID, item.Number); err != nil {
			return nil, err
		}
		result.Taken.Epics = append(result.Taken.Epics, TakenEpic{EpicID: epicID, Issue: item.Number, Title: str(record, "title")})
	}
	// ---- issues labelled as slices that Product Studio did not write ----
	for _, n := range found.Unmarked {
		issue := n
		result.NotTaken = append(result.NotTaken, NotIncluded{ID: sprintf("#%d", n), What: "issue", Issue: &issue,
			Reason: sprintf("#%d is labelled as a slice, but Product Studio did not write it, so it was not brought in.", n)})
	}
	// ---- the slices ----
	done := map[string]*JoinedSlice{}
	var doneOrder []string
	count := 0
	chosenS := found.ChosenSlices()
	for _, sliceID := range byNumber(keys(chosenS)) {
		item := chosenS[sliceID]
		if done[sliceID] != nil {
			continue
		}
		local := s.slices()
		entry := h.Load().Slices[sliceID]
		if entry == nil {
			entry = &handoff.Entry{}
		}
		shipped := item.HasLabel("mach:shipped")
		issue := item.Number
		_, here := local[sliceID]
		if item.State != "open" && !shipped {
			proposal := item.Marker.Stage == rules.StageProposed
			switch {
			case !here && proposal:
				result.NotTaken = append(result.NotTaken, NotIncluded{ID: sliceID, What: "slice", Issue: &issue,
					Reason: sprintf("%s (#%d) was a shared draft its author took off GitHub, so it was not brought in.", sliceID, issue)})
			case !here:
				result.NotTaken = append(result.NotTaken, NotIncluded{ID: sliceID, What: "slice", Issue: &issue,
					Reason: sprintf("%s (#%d) was closed on GitHub without being built, so it was not brought in.", sliceID, issue)})
			case proposal && entry.Number != nil && *entry.Number == issue && str(local[sliceID], "status") != product.Approved:
				// 0.53.0: the person who shared it took it off GitHub. The copy here stays, with any change of its own.
				changed := !s.unchangedHere(sliceID, entry, local[sliceID])
				if err := h.WithdrawnElsewhere(sliceID, issue, changed); err != nil {
					return nil, err
				}
				words := sprintf("%s was taken off GitHub by the person who shared it (#%d is closed). Your copy stays here, only on this computer", sliceID, issue)
				if changed {
					words += ", with your changes."
				} else {
					words += "; you had not changed it."
				}
				result.Withdrawn = append(result.Withdrawn, LastingRow{SliceID: sliceID, Issue: issue, Words: words})
				result.Warned = append(result.Warned, words)
			}
			continue
		}
		var epicIssue *handoff.ProductItem
		for i := range found.Snapshot.Epics {
			if found.Snapshot.Epics[i].Number == item.Marker.Epic {
				epicIssue = &found.Snapshot.Epics[i]
				break
			}
		}
		if epicIssue != nil {
			if reason, ok := elsewhere[epicIssue.ID]; ok {
				if reason != "" {
					result.NotTaken = append(result.NotTaken, NotIncluded{ID: sliceID, What: "slice", Issue: &issue, Reason: reason})
				} else if !here {
					result.WaitingForImport = append(result.WaitingForImport, sliceID)
				}
				continue
			}
		}
		if waiting != nil && !here && (waiting["SLICE"][number2(sliceID)] || dependsOnWaiting(found, item, waiting["SLICE"])) {
			result.WaitingForImport = append(result.WaitingForImport, sliceID)
			continue
		}
		var update *JoinedSlice
		if here {
			own := 0
			if entry.Number != nil {
				own = *entry.Number
			}
			if own != item.Number {
				if own != 0 || entry.TakenAt != nil || (entry.Saved != nil && *entry.Saved == "folder") {
					continue // this workspace's own slice under that number; refresh reports the same number held twice
				}
				if waiting != nil && waiting["SLICE"][number2(sliceID)] {
					result.WaitingForImport = append(result.WaitingForImport, sliceID) // a file an unfinished import placed: never written over
					continue
				}
				// A draft of this person's under that number, never saved: the next free number (`slice take` does it, and says so).
			} else {
				base := entry.BaseRevision
				if entry.Revision != nil && *entry.Revision != 0 {
					base = *entry.Revision
				}
				newer := item.Marker.Revision > base
				if item.Marker.Stage == rules.StageProposed {
					newer = false // 0.53.0: a shared draft keeps its revision while it is refined; a change there is "changed"
				}
				if needs.Join.TakeSlice != nil && s.waitingForMocks(c, local[sliceID], item) {
					// The issue carries design pictures this workspace lacks, and this copy's main branch has them as
					// approved: brought, whatever the copy's state (the pictures are not the person's text), as `slice take`
					// brings them.
					brought, err := needs.Join.TakeSlice(c, s.App, issue, found, false)
					if err == nil && brought["mocks_brought"] == true {
						result.MocksBrought = append(result.MocksBrought, sliceID)
						if note, ok := brought["note"].(string); ok {
							result.Warned = append(result.Warned, note)
						}
						local = s.slices()
						if entry = h.Load().Slices[sliceID]; entry == nil {
							entry = &handoff.Entry{}
						}
					} else if err != nil {
						if _, ok := refusal.As(err); !ok {
							return nil, err
						}
					}
				}
				changedOnGitHub := entry.Base != nil && entry.Base.GitHub != "" && handoff.GitHubSig(item.Marker, item.BodySHA256) != entry.Base.GitHub
				if len(entry.Undecided) > 0 && string(entry.Undecided) != "null" {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID)
					result.Undecided = append(result.Undecided, LastingRow{SliceID: sliceID, Issue: issue, Words: s.undecidedWords(sliceID, issue)})
					continue
				}
				if entry.Run != nil {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID) // marking it ready stopped part way here: its retry finishes it
					continue
				}
				approved := str(local[sliceID], "status") == product.Approved
				if !s.unchangedHere(sliceID, entry, local[sliceID]) {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID)
					if approved {
						result.KeptChanged = append(result.KeptChanged, LastingRow{SliceID: sliceID, Issue: issue,
							Words: sprintf("%s was changed here without being reopened, so it is not the version approved on GitHub (#%d). Your copy is kept as it "+
								"is and nothing was taken over it. ", sliceID, issue) + s.say("Reopen it to make your change a new version (slice reopen "+sliceID+").",
								"Reopen it to make your change a new version.")})
					}
					continue // changed here: yours stays; a newer version on GitHub is said by refresh (newer_elsewhere)
				}
				if !newer && changedOnGitHub && approved && !item.Marker.Intact {
					// Text changed on GitHub after its approval never replaces an approved copy here: refresh says
					// changed_on_github, and marking it ready again puts the approved version back.
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID)
					continue
				}
				if !newer && !changedOnGitHub {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID)
					continue
				}
				why := "changed"
				if newer {
					why = "newer"
				}
				b := base
				update = &JoinedSlice{WasVersion: &b, Why: why}
			}
		}
		if batch > 0 && count >= batch {
			remaining++
			continue
		}
		var kept *keptSlice
		if update != nil {
			if kept, err = s.setSliceAside(h, sliceID); err != nil {
				return nil, err
			}
		}
		if needs.Join.TakeSlice == nil {
			if kept != nil {
				_ = kept.restore()
			}
			return nil, notJoined("opening a slice from GitHub (slice take)")
		}
		opened, err := needs.Join.TakeSlice(c, s.App, issue, found, true)
		if err != nil {
			if kept != nil {
				if rerr := kept.restore(); rerr != nil {
					return nil, rerr
				}
			}
			if _, ok := refusal.As(err); !ok {
				return nil, err
			}
			result.NotTaken = append(result.NotTaken, NotIncluded{ID: sliceID, What: "slice", Issue: &issue, Reason: err.Error()})
			continue
		}
		taken := readTaken(opened)
		ledger := h.Load()
		for _, firstID := range taken.openedFirst {
			if done[firstID] != nil {
				continue
			}
			var n *int
			if e := ledger.Slices[firstID]; e != nil && e.Number != nil {
				number := *e.Number
				n = &number
			}
			label, approvedHere := s.dependencyView(ledger, firstID)
			done[firstID] = &JoinedSlice{SliceID: firstID, Issue: n, State: stateOf(label, approvedHere), DependencyOf: sliceID}
			doneOrder = append(doneOrder, firstID)
			count++
		}
		row := &JoinedSlice{SliceID: taken.sliceID, Issue: &issue, Title: hostClean(taken.title), State: stateOf(taken.stateLabel, taken.approvedHere),
			ApprovedBy: taken.approvedBy, EpicID: taken.epicID}
		if !taken.approvedHere {
			if e := ledger.Slices[row.SliceID]; e != nil {
				row.NotApproved = e.NotApproved
			}
		}
		if len(taken.warned) > 0 {
			row.Warned = taken.warned
			for _, line := range taken.warned {
				if slices.Contains(result.Warned, line) || strings.HasSuffix(line, "so MACH opened it here first.") || strings.HasSuffix(line, "so MACH opened them here first.") {
					continue
				}
				if strings.HasPrefix(line, severalPrefix) && anyPrefix(result.Warned, severalPrefix) {
					continue
				}
				result.Warned = append(result.Warned, line)
			}
		}
		if update != nil {
			row.WasVersion, row.Why = update.WasVersion, update.Why
			if kept != nil {
				row.KeptYours = &kept.where
			}
			result.Updated = append(result.Updated, *row)
		}
		if done[sliceID] == nil {
			doneOrder = append(doneOrder, sliceID)
		}
		done[sliceID] = row
		count++
	}
	for _, id := range doneOrder {
		row := done[id]
		isUpdate := false
		for _, u := range result.Updated {
			if u.SliceID == row.SliceID && u.Issue != nil && row.Issue != nil && *u.Issue == *row.Issue {
				isUpdate = true
			}
		}
		if !isUpdate {
			result.Taken.Slices = append(result.Taken.Slices, *row)
		}
	}
	result.Remaining = &remaining
	result.Warned = renumberedOnce(result.Warned, &result.Renumbered)
	// ---- the ideas ----
	linked := s.linkedIdeas()
	for _, item := range found.Ideas {
		if linked[item.IdeaID] == item.Issue && item.Issue != 0 {
			continue
		}
		result.Taken.Ideas = append(result.Taken.Ideas, TakenIdea{IdeaOnGitHub: item, Lacks: ideaLacks})
	}
	if err := m.UpdateSession(func(session *product.Session) error {
		session.GitHubIdeas = toValue(result.Taken.Ideas)
		return nil
	}); err != nil {
		return nil, err
	}
	result.OnlyOnTheirMachine = onlyThere
	name := str(project, "project_id")
	if clean := hostClean(str(project, "name")); clean != nil && *clean != "" {
		name = *clean
	}
	result.ProjectWords = s.projectWords(name, remaining > 0)
	said, err := s.inWords2(m, result)
	if err != nil {
		return nil, err
	}
	result.InWords = said
	result.Note = strings.Join(append(append([]string{}, result.Warned...), said...), " ")
	return result, nil
}

func anyPrefix(items []string, p string) bool {
	for _, i := range items {
		if strings.HasPrefix(i, p) {
			return true
		}
	}
	return false
}

func number2(id string) int { return number(id) }

// dependsOnWaiting: a slice issue that depends on a slice an unfinished import holds the number of.
func dependsOnWaiting(found *shape.Found, item handoff.SliceItem, waiting map[int]bool) bool {
	byIssue := map[int]string{}
	for _, other := range found.Snapshot.Slices {
		byIssue[other.Number] = other.Marker.SliceID
	}
	for _, dep := range item.Marker.Depends {
		if id, ok := byIssue[dep]; ok && waiting[number(id)] {
			return true
		}
	}
	return false
}

// importWaiting is, while bringing in a project stands unfinished, the numbers it holds; nil otherwise.
func (s *Studio) importWaiting() map[string]map[int]bool {
	if UnfinishedImport(s.Project) == nil {
		return nil
	}
	out := map[string]map[int]bool{"SLICE": {}, "EPIC": {}}
	for _, kind := range []string{"SLICE", "EPIC"} {
		for _, n := range ReservedNumbers(s.Project, kind) {
			out[kind][n] = true
		}
	}
	return out
}

// failure: GitHub could not be read, so nothing here changes. Said with the tool's own words, as a failed check is,
// and kept, so status says it and the app tries again by itself.
func (s *Studio) failure(h *handoff.Handoff, found *shape.Found) *Joined {
	h.KeepFailed(found.Problem)
	text := h.Load().CheckFailed()
	if text == "" {
		text = "MACH could not check GitHub: " + found.Problem + " Nothing of yours is lost; MACH checks again when you refresh."
	}
	var advice *string
	if words, ok := whatToDo[found.Kind]; ok {
		said := s.say(words[0], words[1])
		advice = &said
	}
	parts := []string{text, "Nothing here was changed."}
	if advice != nil {
		parts = append(parts, *advice)
	}
	problem := found.Problem
	return &Joined{GitHub: JoinGitHub{Connected: true, Problem: &problem, Kind: Show(optional(found.Kind)), Advice: Show(advice)}, Taken: emptyTaken(),
		Note: strings.Join(parts, " ")}
}

func (s *Studio) several(result *Joined, numbers []int, chosen handoff.ProductItem, following int) {
	if len(numbers) <= 1 {
		return
	}
	why := "the oldest"
	switch {
	case chosen.Number == following:
		why = "the one this workspace already follows"
	case shape.Readable(chosen):
		why = "the oldest one MACH can read"
	}
	for _, n := range numbers {
		if n != chosen.Number {
			result.ExtraIssues = append(result.ExtraIssues, n)
		}
	}
	result.Warned = append(result.Warned, handoff.SeveralProjects(numbers, chosen.Number, why, s.App))
}

func (s *Studio) undecidedWords(sliceID string, issue int) string {
	return sprintf("%s here differs from GitHub (#%d), and MACH cannot tell whether you changed it. Keep yours, or take GitHub's", sliceID, issue) +
		s.say(" (reconcile "+sliceID+" --take mine, or --take theirs; yours is kept first).", " (yours is kept first).")
}

var (
	renumberedSliceRE = regexpOf(`^Your draft (SLICE-\d+) is now (SLICE-\d+), so #\d+ could open as (SLICE-\d+)\.$`)
	renumberedEpicRE  = regexpOf(`^Your epic (EPIC-\d+) is now (EPIC-\d+), so GitHub's (EPIC-\d+) \(#\d+\) could come in under its own number\.$`)
)

// renumberedOnce: each draft or epic of the person's that moved, said once with where it ended, however many steps
// it took.
func renumberedOnce(warned []string, renumbered *[]JoinRenumbered) []string {
	var kept []string
	for _, line := range warned {
		if !matchesBack(renumberedSliceRE, line) && !matchesBack(renumberedEpicRE, line) {
			kept = append(kept, line)
		}
	}
	for _, kind := range []struct {
		re    *regexpT
		what  string
		words string
	}{{renumberedEpicRE, "epic", "Your epic %s is now %s, so the epics on GitHub could come in under their own numbers."},
		{renumberedSliceRE, "slice", "Your draft %s is now %s, so the slices on GitHub could come in under their own numbers."}} {
		var steps [][2]string
		for _, line := range warned {
			if m := kind.re.FindStringSubmatch(line); m != nil && m[1] == m[3] {
				steps = append(steps, [2]string{m[1], m[2]})
			}
		}
		if len(steps) == 0 {
			continue
		}
		ends := map[string]string{}
		var origins []string
		for _, step := range steps {
			origin := step[0]
			for start, end := range ends {
				if end == step[0] {
					origin = start
				}
			}
			if _, ok := ends[origin]; !ok {
				origins = append(origins, origin)
			}
			ends[origin] = step[1]
		}
		var others []JoinRenumbered
		for _, r := range *renumbered {
			if r.What != kind.what {
				others = append(others, r)
			}
		}
		*renumbered = others
		for _, origin := range origins {
			*renumbered = append(*renumbered, JoinRenumbered{What: kind.what, From: origin, To: ends[origin]})
			kept = append(kept, sprintf(kind.words, origin, ends[origin]))
		}
	}
	if kept == nil {
		kept = []string{}
	}
	return kept
}

func matchesBack(re *regexpT, line string) bool {
	m := re.FindStringSubmatch(line)
	return m != nil && m[1] == m[3]
}

// projectWords is the project as it now is in this workspace, in one sentence: its epics and slices linked to their
// issues (drafts of this person's are theirs, not counted), and where each slice stands.
func (s *Studio) projectWords(name string, soFar bool) string {
	ledger := s.ledger()
	var epics, slices []string
	for id := range s.epics() {
		if link := ledger.Epics[id]; link != nil && link.Number != 0 {
			epics = append(epics, id)
		}
	}
	var states []string
	for _, id := range keys(s.slices()) {
		if e := ledger.Slices[id]; e != nil && e.Number != nil && *e.Number != 0 {
			slices = append(slices, id)
			label, approved := s.dependencyView(ledger, id)
			states = append(states, stateOf(label, approved))
		}
	}
	var parts []string
	if len(epics) > 0 {
		parts = append(parts, plural(len(epics), "epic"))
	}
	if len(slices) > 0 {
		parts = append(parts, plural(len(slices), "slice"))
	}
	what := listing(parts)
	if soFar {
		if what == "" {
			what = "nothing"
		}
		return "This repository's project is " + name + ". MACH is bringing it in from GitHub: " + what + " so far."
	}
	if what == "" {
		return "This repository's project is " + name + ". MACH brought it in from GitHub, with no epics or slices yet."
	}
	line := "This repository's project is " + name + ". MACH brought it in from GitHub: " + what
	if len(states) > 0 {
		return line + ", " + countsWords(states) + "."
	}
	return line + "."
}

// inWords2 is what joining did, in plain sentences; lasting facts are said the first time only, and kept for status.
func (s *Studio) inWords2(m *product.Memory, result *Joined) ([]string, error) {
	taken := result.Taken
	var said []string
	var states []string
	for _, row := range taken.Slices {
		states = append(states, row.State)
	}
	if taken.Project {
		said = append(said, result.ProjectWords)
	} else if len(taken.Slices) > 0 || len(taken.Epics) > 0 {
		var parts []string
		if len(taken.Epics) > 0 {
			parts = append(parts, plural(len(taken.Epics), "epic"))
		}
		if len(taken.Slices) > 0 {
			parts = append(parts, plural(len(taken.Slices), "slice"))
		}
		line := "MACH brought in what is new on GitHub: " + listing(parts)
		if len(taken.Slices) > 0 {
			var ids []string
			for _, row := range taken.Slices {
				ids = append(ids, row.SliceID)
			}
			line += " (" + strings.Join(ids, ", ") + "; " + countsWords(states) + ")"
		}
		said = append(said, line+".")
	}
	for _, row := range result.Updated {
		where := ""
		if row.KeptYours != nil {
			where = *row.KeptYours
		}
		if row.Why == "changed" {
			said = append(said, sprintf("%s changed on GitHub since it came here (#%d), and your copy was unchanged, so it now holds what GitHub holds. Your "+
				"earlier copy is kept at %s.", row.SliceID, deref(row.Issue), where))
		} else {
			said = append(said, sprintf("%s is now the newer version someone else marked ready on GitHub (#%d); your earlier copy was unchanged and is kept at %s.",
				row.SliceID, deref(row.Issue), where))
		}
	}
	var lasting []string
	for _, row := range append(append([]LastingRow{}, result.KeptChanged...), result.Undecided...) {
		lasting = append(lasting, row.Words)
	}
	if len(taken.Ideas) > 0 {
		var named []string
		for _, item := range taken.Ideas {
			named = append(named, sprintf("%s (#%d)", item.IdeaID, item.Issue))
		}
		verb := "are"
		if len(taken.Ideas) == 1 {
			verb = "is"
		}
		lasting = append(lasting, plural(len(taken.Ideas), "idea")+" published on GitHub "+verb+" listed to read: "+strings.Join(named, ", ")+". "+
			strings.Replace(ideaLacks, "Its ", "Each one's ", 1))
	}
	for _, row := range result.NotTaken {
		lasting = append(lasting, row.Reason)
	}
	if w := result.WaitingForImport; len(w) > 0 {
		verb, comes := "wait", "they come"
		if len(w) == 1 {
			verb, comes = "waits", "it comes"
		}
		lasting = append(lasting, listing(w)+" on GitHub "+verb+" while bringing in a project file is unfinished here: finish bringing it in, or set it aside, and "+comes+" in.")
	}
	// said_once and remember_lasting: the sentences about lasting facts the first time only, and the facts kept for
	// status as the last join found them.
	var fresh []string
	err := m.UpdateSession(func(session *product.Session) error {
		var already []string
		if len(session.JoinSaid) > 0 {
			_ = jsonUnmarshal(session.JoinSaid, &already)
		}
		for _, line := range lasting {
			if !slices.Contains(already, line) && !slices.Contains(fresh, line) {
				fresh = append(fresh, line)
			}
		}
		if len(fresh) > 0 {
			all := append(already, fresh...)
			if len(all) > 500 {
				all = all[len(all)-500:]
			}
			session.JoinSaid = toValue(all)
		}
		session.GitHubNotTaken = toValue(orEmpty(result.NotTaken))
		session.GitHubWaiting = nonNil(result.WaitingForImport)
		session.GitHubKeptChanged = toValue(orEmpty(result.KeptChanged))
		session.GitHubUndecided = toValue(orEmpty(result.Undecided))
		return nil
	})
	if err != nil {
		return nil, err
	}
	said = append(said, fresh...)
	if *result.Remaining > 0 {
		said = append(said, plural(*result.Remaining, "slice")+" still to bring in; MACH carries on.")
	}
	if taken.Project {
		said = append(said, onlyThere)
	}
	if said == nil {
		said = []string{}
	}
	return said, nil
}

// noteJoined: the project came from GitHub; status carries one note about it, written whole once everything has come,
// which the app shows once per browser until it is closed.
func (s *Studio) noteJoined(m *product.Memory, issue int, url *string) error {
	return m.UpdateSession(func(session *product.Session) error {
		session.JoinedNote = toValue(JoinedNote{At: s.stamp(), Issue: issue, URL: url})
		return nil
	})
}

// commitProject writes the project's record from its issue (studio.commit_or_restore).
func (s *Studio) commitProject(m *product.Memory, item handoff.ProductItem, what string) error {
	var p product.Project
	if err := jsonUnmarshal(canonical(projectRecordOf(item)), &p); err != nil {
		return err
	}
	return m.Commit(what, func(tx *product.Tx) error {
		tx.PutProject(&p)
		return nil
	})
}

// commitEpic writes an epic's record from its issue (studio.commit_or_restore).
func (s *Studio) commitEpic(m *product.Memory, record obj, what string) error {
	var e product.Epic
	if err := jsonUnmarshal(canonical(record), &e); err != nil {
		return err
	}
	return m.Commit(what, func(tx *product.Tx) error { return tx.PutEpic(&e) })
}

// takeOverProject: the repository's project on GitHub replaces this workspace's own, which was never saved there. Its
// record is kept whole under .factory/studio/replaced/ first; the epics and drafts here stay, moved to GitHub's
// project. nil when GitHub holds none MACH can read. 0.38.1: join.take_over_project.
func (s *Studio) takeOverProject(c *cli.Call, m *product.Memory, h *handoff.Handoff, found *shape.Found, project obj) (*ReplacedProject, error) {
	chosen, _ := found.ProjectToTake(0)
	if chosen == nil || !shape.Readable(*chosen) {
		return nil, nil
	}
	path := m.ProjectPath()
	mine, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	kept, err := h.KeepReplaced("project-yours", map[string]string{"project.json": string(mine)},
		replaced.Meta{What: "project", ProjectID: str(project, "project_id"), From: "yours"})
	if err != nil {
		return nil, err
	}
	record := projectRecordOf(*chosen)
	newID := str(record, "project_id")
	// The sets name the project too; they are rewritten in place first (0.38.1 wrote them before the change).
	for _, set := range []string{m.PrinciplesPath(), m.NeedsPath()} {
		if !isFile(set) || isLink(set) {
			continue
		}
		data, ok := readObj(set)
		if !ok {
			continue
		}
		if id, has := data["project_id"]; has && id != nil && id != newID {
			data["project_id"] = newID
			if err := writeWhole(set, canonical(data)); err != nil {
				return nil, err
			}
		}
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}
	var p product.Project
	if err := jsonUnmarshal(canonical(record), &p); err != nil {
		return nil, err
	}
	err = m.Commit("Taking the project from GitHub", func(tx *product.Tx) error {
		tx.PutProject(&p)
		for _, e := range m.Epics() {
			if e.ProjectID != newID {
				e.ProjectID = newID
				if err := tx.PutEpic(e); err != nil {
					return err
				}
			}
		}
		for _, sl := range m.Slices() {
			if sl.ProjectID != newID {
				sl.ProjectID = newID
				if err := tx.PutSlice(sl); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		_ = writeWhole(path, mine)
		return nil, err
	}
	if err := h.LinkProject(found.Repository, *chosen, false); err != nil {
		return nil, err
	}
	setsWords, err := s.takePublishedSets(c, m, h, found, chosen.Number)
	if err != nil {
		return nil, err
	}
	old := str(project, "project_id")
	if clean := hostClean(str(project, "name")); clean != nil && *clean != "" {
		old = *clean
	}
	now := newID
	if clean := hostClean(str(record, "name")); clean != nil && *clean != "" {
		now = *clean
	}
	words := sprintf("This workspace had its own project, %s, which was never saved to GitHub, and this repository's project on GitHub is %s (#%d). "+
		"A repository holds one project, so MACH brought %s in. Your project's own words are kept at %s; your epics and drafts stay here as drafts.",
		old, now, chosen.Number, now, kept)
	for _, line := range setsWords {
		words += " " + line
	}
	return &ReplacedProject{From: str(project, "project_id"), To: newID, Issue: chosen.Number, Kept: kept, Words: words}, nil
}

// takePublishedSets: with GitHub's project taken over this workspace's own (never published), the principles and
// technical needs published on its issue come in under their own IDs and versions. The person's own, never
// published, are drafts: one that says the same as a published one (after normalising) becomes it; the others are
// renumbered after GitHub's and stay drafts. What to say. 0.38.1: join.take_published_sets.
func (s *Studio) takePublishedSets(c *cli.Call, m *product.Memory, h *handoff.Handoff, found *shape.Found, issue int) ([]string, error) {
	published, _, err := h.PublishedSets(c, found.Repository, found.Snapshot, issue)
	if err != nil {
		return nil, nil // GitHub could not be read: the sets come at the next refresh
	}
	same := func(text string) string { return strings.Join(strings.Fields(strings.ToLower(text)), " ") }
	var said []string
	if theirs, ok := published["principles"]; ok && theirs.Approved {
		var items []rules.Principle
		if err := jsonUnmarshal(theirs.Items, &items); err == nil {
			mine, err := m.ReadPrinciples()
			if err != nil {
				return nil, err
			}
			statements := map[string]string{}
			top := 0
			for _, p := range items {
				statements[same(p.Statement)] = p.ID
				top = max(top, number(p.ID))
			}
			var moved []string
			renamed := map[string]string{}
			for _, p := range mine {
				if id, ok := statements[same(p.Statement)]; ok {
					renamed[p.ID] = id
					moved = append(moved, p.ID+" is now "+id+", which says the same")
					continue
				}
				top++
				id := sprintf("PP-%02d", top)
				renamed[p.ID] = id
				moved = append(moved, p.ID+" is now "+id)
				r := p.Rules()
				r.ID, r.Revision = id, 1
				items = append(items, r)
			}
			if changed, err := s.rewriteOwnDrafts(h, "PP", renamed); err != nil {
				return nil, err
			} else if changed {
				moved = append(moved, "your drafts' answers name them by their new numbers")
			}
			all := make([]product.Principle, 0, len(items))
			for _, p := range items {
				all = append(all, product.PrincipleFromRules(p))
			}
			if err := m.Commit("Taking the principles from GitHub", func(tx *product.Tx) error { return tx.PutPrinciples(all) }); err != nil {
				return nil, err
			}
			var originals []rules.Principle
			_ = jsonUnmarshal(theirs.Items, &originals)
			if err := h.TakeSet(handoff.Principles, theirs.Revision, rules.PrinciplesSHA256(originals), jsontext.Value(theirs.Items), nil, theirs.ApprovedBy); err != nil {
				return nil, err
			}
			if len(mine) > 0 {
				said = append(said, "The principles published on GitHub came in under their own numbers. Yours were never published, so they stay drafts: "+
					strings.Join(moved, "; ")+".")
			}
		}
	}
	if theirs, ok := published["needs"]; ok && theirs.Approved {
		var items []rules.Need
		if err := jsonUnmarshal(theirs.Items, &items); err == nil {
			mine, none, err := m.ReadNeeds()
			if err != nil {
				return nil, err
			}
			statements := map[string]string{}
			top := 0
			for _, n := range items {
				statements[same(n.Statement)] = n.NeedID
				top = max(top, number(n.NeedID))
			}
			var moved []string
			renamed := map[string]string{}
			for _, n := range mine {
				if id, ok := statements[same(n.Statement)]; ok {
					renamed[n.NeedID] = id
					moved = append(moved, n.NeedID+" is now "+id+", which says the same")
					continue
				}
				top++
				id := sprintf("TN-%02d", top)
				renamed[n.NeedID] = id
				moved = append(moved, n.NeedID+" is now "+id)
				r := n.Rules()
				r.NeedID, r.Revision = id, 1
				items = append(items, r)
			}
			if changed, err := s.rewriteOwnDrafts(h, "TN", renamed); err != nil {
				return nil, err
			} else if changed {
				moved = append(moved, "your drafts' answers name them by their new numbers")
			}
			all := make([]product.Need, 0, len(items))
			for _, n := range items {
				all = append(all, product.NeedFromRules(n))
			}
			kinds := append(append([]string{}, none...), theirs.Extra...)
			slices.Sort(kinds)
			kinds = slices.Compact(kinds)
			if err := m.Commit("Taking the technical needs from GitHub", func(tx *product.Tx) error { return tx.PutNeeds(all, kinds) }); err != nil {
				return nil, err
			}
			var originals []rules.Need
			_ = jsonUnmarshal(theirs.Items, &originals)
			if err := h.TakeSet(handoff.Needs, theirs.Revision, rules.NeedsSHA256(originals), jsontext.Value(theirs.Items), theirs.Extra, theirs.ApprovedBy); err != nil {
				return nil, err
			}
			if len(mine) > 0 {
				said = append(said, "The technical needs published on GitHub came in under their own numbers. Yours were never published, so they stay drafts: "+
					strings.Join(moved, "; ")+".")
			}
		}
	}
	return said, nil
}

// rewriteOwnDrafts: the person's own drafts (never saved to GitHub) answer their principles or needs by ID; each ID
// that moved is rewritten in their specs and whys, all at once. True when any text changed. 0.38.1:
// join.rewrite_own_drafts.
func (s *Studio) rewriteOwnDrafts(h *handoff.Handoff, prefix string, renamed map[string]string) (bool, error) {
	moving := map[string]string{}
	for old, now := range renamed {
		if old != now {
			moving[old] = now
		}
	}
	if len(moving) == 0 {
		return false, nil
	}
	pattern := regexpOf(`\b` + prefix + `-\d+\b`)
	ledger := h.Load()
	changed := false
	for _, id := range keys(s.slices()) {
		if e := ledger.Slices[id]; e != nil && e.Number != nil && *e.Number != 0 {
			continue // saved to GitHub: answered under the published set already
		}
		spec, _ := s.specOf(id)
		for _, path := range []string{spec, s.intentPath(id)} {
			if path == "" || !isFile(path) {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return false, err
			}
			text := string(data)
			now := pattern.ReplaceAllStringFunc(text, func(found string) string {
				if to, ok := moving[found]; ok {
					return to
				}
				return found
			})
			if now != text {
				if err := writeWhole(path, []byte(now)); err != nil {
					return false, err
				}
				changed = true
			}
		}
	}
	return changed, nil
}

// localDigests are the SHA-256 of the spec and why as they are here now, and the digest of the design mocks the work
// order lists; ok false when they cannot be read. 0.38.1: join.local_digests.
func (s *Studio) localDigests(sliceID string, work obj) (spec, why, mocks *string, ok bool) {
	path, err := s.specOf(sliceID)
	if err != nil {
		return nil, nil, nil, false
	}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, nil, false
		}
		sum := rules.SHA256Hex(string(data))
		spec = &sum
	}
	if intent := s.intentPath(sliceID); isFile(intent) {
		data, err := os.ReadFile(intent)
		if err != nil {
			return nil, nil, nil, false
		}
		sum := rules.SHA256Hex(string(data))
		why = &sum
	}
	if items := mocksOf(work); len(items) > 0 {
		sum := rules.MocksSHA256(items)
		mocks = &sum
	}
	return spec, why, mocks, true
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// unchangedHere reports whether this workspace still holds exactly the version it last agreed on with GitHub (its
// base): taken, marked ready here, or settled. Its approval state does not decide it. 0.38.1: join.unchanged_here.
func (s *Studio) unchangedHere(sliceID string, entry *handoff.Entry, work obj) bool {
	spec, why, mocks, ok := s.localDigests(sliceID, work)
	base := entry.Base
	return base != nil && ok && sameText(spec, base.Spec) && sameText(why, base.Why) && sameText(mocks, base.Mocks)
}

// githubText is the SHA-256 of the spec and why a slice issue holds now, approved or not (from the listing; nothing is
// read). 0.38.1: join.github_text.
func githubText(item handoff.SliceItem) (spec, why *string) {
	if item.Marker.Intact {
		return &item.Marker.SpecSHA256, &item.Marker.WhySHA256
	}
	held, heldWhy := heldText(item.Body)
	if held == nil || heldWhy == nil {
		return nil, nil
	}
	a, b := rules.SHA256Hex(*held), rules.SHA256Hex(*heldWhy)
	return &a, &b
}

// heldText is the spec and why an issue's body holds now, approved or not; nil when none is found. 0.38.1:
// studio.held_text's text (the same reading as shape's).
func heldText(body string) (spec, why *string) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if parsed := rules.ParseSliceBody(body); parsed != nil && parsed.Intact {
		return parsed.Spec, parsed.Why
	}
	start := strings.Index(body, rules.WhyHeading)
	if start < 0 {
		return nil, nil
	}
	rest := body[start+len(rules.WhyHeading):]
	at := strings.Index(rest, rules.SpecHeading)
	if at < 0 {
		return nil, nil
	}
	w, sp := rest[:at], rest[at+len(rules.SpecHeading):]
	if !strings.HasSuffix(sp, "\n") {
		sp += "\n"
	}
	return &sp, &w
}

// approvedMocks is the design mocks' digest an approved slice's base records, for a ledger written before the base:
// the work order's own mocks when the approval names them or names none; otherwise the approval's. 0.38.1:
// join.approved_mocks.
func approvedMocks(entry *handoff.Entry, item *handoff.SliceItem, here *string) *string {
	var named []string
	if entry.MocksSHA256 != nil && *entry.MocksSHA256 != "" {
		named = append(named, *entry.MocksSHA256)
	}
	if item != nil && item.Marker.MocksSHA256 != "" {
		named = append(named, item.Marker.MocksSHA256)
	}
	if here != nil && (len(named) == 0 || slices.Contains(named, *here)) {
		return here
	}
	if len(named) > 0 {
		return &named[0]
	}
	return here
}

// adoptBases: a workspace from before the base (0.26.0 to 0.27.x) gets one for every slice linked to an issue, without
// guessing. An approved slice whose files match its approval has that as its base; one whose files match what GitHub
// holds now has GitHub's version; one that matches neither and is not approved cannot be told apart, so it is marked
// undecided and the person chooses. The undecided slice IDs. 0.38.1: join.adopt_bases.
func (s *Studio) adoptBases(h *handoff.Handoff, found *shape.Found) ([]string, error) {
	byNumber := map[int]*handoff.SliceItem{}
	for i := range found.Snapshot.Slices {
		byNumber[found.Snapshot.Slices[i].Number] = &found.Snapshot.Slices[i]
	}
	local := s.slices()
	var undecided []string
	err := h.Exclusive(func() error {
		l := h.Load()
		changed := false
		for _, id := range keys(l.Slices) {
			entry := l.Slices[id]
			work, here := local[id]
			if entry == nil || entry.Base != nil || entry.Number == nil || !here {
				continue
			}
			item := byNumber[*entry.Number]
			spec, why, mocks, ok := s.localDigests(id, work)
			if !ok {
				continue
			}
			var agreed *handoff.Base
			switch {
			case str(work, "status") == product.Approved && entry.SpecSHA256 != nil && *entry.SpecSHA256 != "":
				revision := 0
				if entry.Revision != nil {
					revision = *entry.Revision
				}
				agreed = handoff.AgreedBase(revision, entry.SpecSHA256, entry.WhySHA256, approvedMocks(entry, item, mocks), "")
			case item != nil:
				theirSpec, theirWhy := githubText(*item)
				if theirSpec != nil && sameText(theirSpec, spec) && sameText(theirWhy, why) {
					agreed = handoff.AgreedBase(item.Marker.Revision, spec, why, mocks, handoff.GitHubSig(item.Marker, item.BodySHA256))
				}
			}
			if agreed == nil {
				if len(entry.Undecided) == 0 || string(entry.Undecided) == "null" {
					entry.Undecided = toValue(map[string]any{"issue": *entry.Number, "since": s.stamp()})
					changed = true
				}
				undecided = append(undecided, id)
				continue
			}
			handoff.RecordVersion(entry, agreed, nil)
			changed = true
		}
		if changed {
			return h.Save(l)
		}
		return nil
	})
	return undecided, err
}

// waitingForMocks: a slice opened here without its design mocks whose approved pictures are all on the main branch of
// this copy now. Read from Git alone, so a refresh reads GitHub for it only when there is something to bring. 0.38.1:
// join.waiting_for_mocks.
func (s *Studio) waitingForMocks(c *cli.Call, work obj, item handoff.SliceItem) bool {
	if len(item.Marker.Mocks) == 0 || len(mocksOf(work)) > 0 {
		return false
	}
	return s.mocksOnMain(c, str(work, "slice_id"), item.Marker.Mocks)
}

// keptSlice is a copy set aside before a newer version replaced it, and how to put it back.
type keptSlice struct {
	files map[string][]byte
	where string
}

func (k *keptSlice) restore() error {
	for path, data := range k.files {
		if err := writeWhole(path, data); err != nil {
			return err
		}
	}
	return nil
}

// setAside: an unchanged copy here of a slice someone else saved a newer version of is kept whole first, then taken
// off so the newer version opens in its place. 0.38.1: join.set_aside.
func (s *Studio) setSliceAside(h *handoff.Handoff, sliceID string) (*keptSlice, error) {
	spec, _ := s.specOf(sliceID)
	files := map[string][]byte{}
	texts := map[string]string{}
	for _, path := range []string{spec, s.intentPath(sliceID), s.draftPath(relSlice(sliceID))} {
		if path == "" || !isFile(path) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		files[path] = data
		texts[filepath.Base(path)] = strings.ToValidUTF8(string(data), "\uFFFD")
	}
	if len(files) == 0 {
		return &keptSlice{files: files}, nil
	}
	where, err := h.KeepReplaced(sliceID+"-yours", texts, replaced.Meta{What: "slice", SliceID: sliceID, From: "yours"})
	if err != nil {
		return nil, err
	}
	for path := range files {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	return &keptSlice{files: files, where: where}, nil
}

// dependencyView is where a slice stands for state_of: the state label GitHub held at the last refresh, and whether
// it is approved here. 0.38.1: join.dependency_view.
func (s *Studio) dependencyView(ledger *handoff.Ledger, sliceID string) (label string, approvedHere bool) {
	if rows := ledger.Seen.Slices[sliceID]; len(rows) > 0 && rows[len(rows)-1].StateLabel != nil {
		label = *rows[len(rows)-1].StateLabel
	}
	work, _ := readObj(s.draftPath(relSlice(sliceID)))
	return label, str(work, "status") == product.Approved
}

// linkedIdeas is, for every idea here saved as an issue, its issue: a published idea is in the workspace only when it
// is that issue. 0.38.1: join.linked_ideas.
func (s *Studio) linkedIdeas() map[string]int {
	out := map[string]int{}
	ideas, err := s.shaping().Ideas()
	if err != nil {
		return out
	}
	for id, e := range ideas.LoadLedger().Ideas {
		if e != nil && e.Number != nil && *e.Number != 0 {
			out[id] = *e.Number
		}
	}
	return out
}

// taken is what `slice take` answered, as joining reads it.
type takenSlice struct {
	sliceID, title, epicID, stateLabel string
	approvedHere                       bool
	approvedBy                         *string
	openedFirst, warned                []string
}

func readTaken(a shape.Answer) takenSlice {
	var t takenSlice
	var work obj
	switch v := a["slice"].(type) {
	case jsontext.Value:
		work, _ = decode(v)
	case map[string]any:
		work = v
	case *product.Slice: // slice take's own answer: the work order as the memory holds it
		if v != nil {
			work = obj{"slice_id": v.SliceID, "title": v.Title, "epic_id": v.EpicID}
		}
	}
	t.sliceID, t.title = str(work, "slice_id"), str(work, "title")
	if t.sliceID == "" {
		t.sliceID, _ = a["slice_id"].(string)
	}
	if epic, ok := a["epic"].(map[string]any); ok {
		t.epicID, _ = epic["epic_id"].(string)
	}
	if t.epicID == "" {
		t.epicID = str(work, "epic_id")
	}
	switch v := a["state_label"].(type) {
	case *string:
		if v != nil {
			t.stateLabel = *v
		}
	case string:
		t.stateLabel = v
	}
	t.approvedHere, _ = a["approved_here"].(bool)
	if by, ok := a["approved_by"].(string); ok && by != "" {
		t.approvedBy = &by
	}
	t.openedFirst, _ = a["opened_first"].([]string)
	t.warned, _ = a["warned"].([]string)
	return t
}
