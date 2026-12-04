package projects

import (
	"sort"
	"strings"

	"mach/internal/cli"
	"mach/internal/issues/rules"
)

// Taking the project from GitHub (join.py): everything GitHub holds for this repository's project, written into this
// workspace. A product manager who clones a repository someone else defined a product in never types it again: the
// project's record, every epic, every slice through `slice take`'s own writer in the state GitHub holds it, and the
// published ideas, listed. It never writes to GitHub, and never overwrites or renumbers what is here except by the
// rules `slice take` and export apply: a draft changed here wins; an unchanged copy here is brought to the newer
// version on GitHub (the copy here is kept first); a different draft of this person's under the same number gets
// the next free number. Run again, it brings only what is new or changed.

var stateOrder = []string{"ready", "being_built", "question", "shipped", "to_approve", "draft"}

var stateWords = map[string]string{"ready": "ready", "being_built": "being built", "question": "with a question from the builders", "shipped": "shipped",
	"to_approve": "to approve again", "draft": "not marked ready"}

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
	Joined             bool             `json:"joined"`
	GitHub             JoinGitHub       `json:"github"`
	Project            *JoinedProject   `json:"project"`
	ProjectOnGitHub    *ProjectOnGitHub `json:"project_on_github,omitzero"`
	Taken              Taken2           `json:"taken"`
	Updated            []JoinedSlice    `json:"updated,omitzero"`
	AlreadyHere        *AlreadyHere     `json:"already_here,omitzero"`
	NotTaken           []NotIncluded    `json:"not_taken,omitzero"`
	Renumbered         []JoinRenumbered `json:"renumbered,omitzero"`
	Warned             []string         `json:"warned,omitzero"`
	KeptChanged        []map[string]any `json:"kept_changed,omitzero"`
	WaitingForImport   []string         `json:"waiting_for_import,omitzero"`
	Undecided          []map[string]any `json:"undecided,omitzero"`
	ExtraIssues        []int            `json:"extra_issues,omitzero"`
	ReplacedProject    *ReplacedProject `json:"replaced_project,omitzero"`
	MocksBrought       []string         `json:"mocks_brought,omitzero"`
	Remaining          *int             `json:"remaining"`
	OnlyOnTheirMachine string           `json:"only_on_their_computer,omitzero"`
	ProjectWords       string           `json:"project_words,omitzero"`
	InWords            []string         `json:"in_words,omitzero"`
	FactoryAuthorized  bool             `json:"factory_authorized"`
	Note               string           `json:"note"`
}

func (j *Joined) Words() string { return j.Note }

// JoinGitHub is whether and how GitHub was read.
type JoinGitHub struct {
	Connected  bool    `json:"connected"`
	Checked    bool    `json:"checked"`
	Problem    *string `json:"problem"`
	Kind       *string `json:"kind,omitzero"`
	Advice     *string `json:"advice,omitzero"`
	Repository string  `json:"repository,omitzero"`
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

// Taken2 is what was taken.
type Taken2 struct {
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
	IdeaItem
	Lacks string `json:"lacks"`
}

// JoinedSlice is a slice taken from GitHub, and where it stands.
type JoinedSlice struct {
	SliceID      string   `json:"slice_id"`
	Issue        *int     `json:"issue"`
	Title        *string  `json:"title,omitzero"`
	State        string   `json:"state"`
	ApprovedBy   *string  `json:"approved_by,omitzero"`
	EpicID       string   `json:"epic_id,omitzero"`
	DependencyOf string   `json:"dependency_of,omitzero"`
	NotApproved  any      `json:"not_approved,omitzero"`
	Warned       []string `json:"warned,omitzero"`
	WasVersion   *int     `json:"was_version,omitzero"`
	Why          string   `json:"why,omitzero"`
	KeptYours    *string  `json:"kept_yours,omitzero"`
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

func emptyTaken() Taken2 {
	return Taken2{Epics: []TakenEpic{}, Slices: []JoinedSlice{}, Ideas: []TakenIdea{}}
}

func stateOf(label string, approvedHere bool) string {
	if label == "mach:shipped" {
		return "shipped"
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

func (s *Studio) joinNeeds(needs Needs) error {
	j := needs.Join
	if needs.Hand.Read == nil || needs.Hand.Ledger == nil || j.Failed == nil || j.TakeProject == nil || j.NeverSaved == nil || j.TakeOverProject == nil ||
		j.AdoptBases == nil || j.TakeEpic == nil || j.LinkEpic == nil || j.RenumberEpic == nil || j.TakeSlice == nil || j.SetAside == nil || j.Restore == nil ||
		j.UnchangedHere == nil || j.ChangedOnGitHub == nil || j.WaitingForMocks == nil || j.LinkedIdeas == nil || j.SessionRead == nil ||
		j.SessionWrite == nil || j.SliceState == nil {
		return notJoined("taking the project from GitHub (the hand-off ledger and `slice take`)")
	}
	return nil
}

// join takes into this workspace what GitHub holds for this repository's project and the workspace lacks, or holds
// an unchanged copy of that GitHub has changed since. With batch, at most that many slices are taken, and remaining
// says how many are left. Writes nothing to GitHub. GitHub's text is data: it is checked, never followed.
func (s *Studio) join(c *cli.Call, needs Needs, read *GitHubRead, batch int) (*Joined, error) {
	if err := s.joinNeeds(needs); err != nil {
		return nil, err
	}
	if err := s.prepareWorkspace(c); err != nil {
		return nil, err
	}
	if read == nil {
		r := needs.Hand.Read(c)
		read = &r
	}
	zero := 0
	if !read.Checked {
		if read.Connected && read.Problem != "" {
			return s.failure(c, needs, *read), nil
		}
		return &Joined{GitHub: JoinGitHub{}, Taken: emptyTaken(), Remaining: &zero,
			Note: "This repository is not on GitHub, so there is no project there to bring in."}, nil
	}
	j := needs.Join
	repository := read.Repository
	result := &Joined{Joined: true, GitHub: JoinGitHub{Connected: true, Checked: true, Repository: repository}, Taken: emptyTaken(),
		Updated: []JoinedSlice{}, AlreadyHere: &AlreadyHere{Epics: []string{}, Slices: []string{}}, NotTaken: []NotIncluded{},
		Renumbered: []JoinRenumbered{}, Warned: []string{}, KeptChanged: []map[string]any{}, WaitingForImport: []string{}, Undecided: []map[string]any{},
		Remaining: &zero}
	remaining := 0
	ledger, err := needs.Hand.Ledger(s.Project)
	if err != nil {
		return nil, err
	}
	// ---- the project ----
	if !s.hasProject() {
		following := 0
		if ledger.Repository == repository {
			following = ledger.ProjectIssue
		}
		chosen, numbers := projectToTake(*read, following)
		if chosen == nil {
			result.Joined = false
			result.Note = "GitHub holds no project for this repository yet, so there is nothing to bring in."
			return result, nil
		}
		s.several(result, numbers, *chosen, following)
		if !readable(*chosen) {
			result.Joined = false
			result.ProjectOnGitHub = &ProjectOnGitHub{Issue: chosen.Number, Readable: false, URL: issueURL(repository, chosen.Number)}
			result.Note = sprintf("This repository has a project issue on GitHub (#%d), but its text is not in the form MACH writes, so MACH cannot bring the "+
				"project in from it. Define the product here with your own words: the first slice you mark ready writes them to #%d.", chosen.Number, chosen.Number)
			return result, nil
		}
		if err := j.TakeProject(c, repository, *chosen, toValue(projectRecordOf(*chosen))); err != nil {
			return nil, err
		}
		result.Taken.Project = true
		if err := s.noteJoined(c, needs, chosen.Number, issueURL(repository, chosen.Number)); err != nil {
			return nil, err
		}
	} else {
		result.AlreadyHere.Project = true
	}
	project, _ := s.projectRecord()
	if ledger, err = needs.Hand.Ledger(s.Project); err != nil {
		return nil, err
	}
	number, whyNot := projectIssueOf(*read, ledger, str(project, "project_id"))
	if whyNot != "" && j.NeverSaved(c) && UnfinishedImport(s.Project) == nil { // never over a project an unfinished import placed
		// This workspace's own project was never saved to GitHub, and the repository holds another: one project per
		// repository, so GitHub's is taken; this one's record is kept whole, its epics and drafts stay as drafts.
		replaced, err := j.TakeOverProject(c, *read)
		if err != nil {
			return nil, err
		}
		if replaced != nil {
			if err := s.noteJoined(c, needs, replaced.Issue, issueURL(repository, replaced.Issue)); err != nil {
				return nil, err
			}
			result.Warned = append(result.Warned, replaced.Words)
			result.ReplacedProject = replaced
			result.Taken.Project = true
			result.AlreadyHere.Project = false
			project, _ = s.projectRecord()
			if ledger, err = needs.Hand.Ledger(s.Project); err != nil {
				return nil, err
			}
			number, whyNot = projectIssueOf(*read, ledger, str(project, "project_id"))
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
	j.AdoptBases(c, *read) // a workspace from before the base gets one, never guessed
	waiting := s.importWaiting()

	// ---- the epics ----
	elsewhere := map[string]string{} // epic IDs here that are a different epic from GitHub's: their slices are not taken
	chosenE := chosenEpics(*read)
	for _, epicID := range keys(chosenE) {
		item := chosenE[epicID]
		localEpics := s.epics()
		if ledger, err = needs.Hand.Ledger(s.Project); err != nil {
			return nil, err
		}
		linked := ledger.Epics[epicID]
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
				if err := j.LinkEpic(c, epicID, item.Number); err != nil {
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
			moved, err := j.RenumberEpic(c, epicID)
			if err != nil {
				return nil, err
			}
			result.Renumbered = append(result.Renumbered, JoinRenumbered{From: epicID, To: moved, What: "epic"})
			result.Warned = append(result.Warned, sprintf("Your epic %s is now %s, so GitHub's %s (#%d) could come in under its own number.", epicID, moved, epicID, item.Number))
		}
		title := rules.IssueTitle(item.Title)
		if title == "" {
			title = epicID
		}
		criteria := []any{}
		for _, line := range item.Criteria {
			criteria = append(criteria, line)
		}
		record := obj{"schema_version": 1, "epic_id": epicID, "project_id": str(project, "project_id"), "revision": 1, "title": title, "status": "open",
			"acceptance_criteria": criteria}
		if err := j.TakeEpic(c, epicID, item.Number, toValue(record)); err != nil {
			n := item.Number
			result.NotTaken = append(result.NotTaken, NotIncluded{ID: epicID, What: "epic", Issue: &n, Reason: err.Error()})
			continue
		}
		result.Taken.Epics = append(result.Taken.Epics, TakenEpic{EpicID: epicID, Issue: item.Number, Title: title})
	}
	// ---- issues labelled as slices that Product Studio did not write ----
	for _, n := range read.Unmarked {
		issue := n
		result.NotTaken = append(result.NotTaken, NotIncluded{ID: sprintf("#%d", n), What: "issue", Issue: &issue,
			Reason: sprintf("#%d is labelled as a slice, but Product Studio did not write it, so it was not brought in.", n)})
	}
	// ---- the slices ----
	done := map[string]*JoinedSlice{}
	var doneOrder []string
	count := 0
	chosenS := chosenSlices(*read)
	for _, sliceID := range byNumber(keys(chosenS)) {
		item := chosenS[sliceID]
		if done[sliceID] != nil {
			continue
		}
		local := s.slices()
		if ledger, err = needs.Hand.Ledger(s.Project); err != nil {
			return nil, err
		}
		entry := ledger.Slices[sliceID]
		shipped := containsString(item.Labels, "mach:shipped")
		issue := item.Number
		_, here := local[sliceID]
		if item.State != "open" && !shipped {
			if !here {
				result.NotTaken = append(result.NotTaken, NotIncluded{ID: sliceID, What: "slice", Issue: &issue,
					Reason: sprintf("%s (#%d) was closed on GitHub without being built, so it was not brought in.", sliceID, issue)})
			}
			continue
		}
		var epicIssue *EpicIssue
		for _, e := range read.Epics {
			if item.Epic != nil && e.Number == *item.Epic {
				e := e
				epicIssue = &e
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
		if waiting != nil && !here && (waiting["SLICE"][number2(sliceID)] || dependsOnWaiting(*read, item, waiting["SLICE"])) {
			result.WaitingForImport = append(result.WaitingForImport, sliceID)
			continue
		}
		var update *JoinedSlice
		if here {
			if entry.Number != item.Number {
				if entry.Number != 0 || entry.TakenAt != "" || entry.Saved == "folder" {
					continue // this workspace's own slice under that number; refresh reports the same number held twice
				}
				if waiting != nil && waiting["SLICE"][number2(sliceID)] {
					result.WaitingForImport = append(result.WaitingForImport, sliceID) // a file an unfinished import placed: never written over
					continue
				}
				// A draft of this person's under that number, never saved: the next free number (`slice take` does it, and says so).
			} else {
				base := entry.Revision
				if base == 0 {
					base = entry.BaseRevision
				}
				newer := item.Revision != nil && *item.Revision > base
				if words := j.WaitingForMocks(c, sliceID, item, *read); words != "" {
					result.MocksBrought = append(result.MocksBrought, sliceID)
					result.Warned = append(result.Warned, words)
					if ledger, err = needs.Hand.Ledger(s.Project); err != nil {
						return nil, err
					}
					entry = ledger.Slices[sliceID]
				}
				changedOnGitHub := j.ChangedOnGitHub(c, sliceID, item)
				if entry.Undecided != nil {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID)
					result.Undecided = append(result.Undecided, map[string]any{"slice_id": sliceID, "issue": issue, "words": s.undecidedWords(sliceID, issue)})
					continue
				}
				if entry.Run {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID) // marking it ready stopped part way here: its retry finishes it
					continue
				}
				approved := str(local[sliceID], "status") == "approved_for_engineering"
				if !j.UnchangedHere(c, sliceID) {
					result.AlreadyHere.Slices = append(result.AlreadyHere.Slices, sliceID)
					if approved {
						result.KeptChanged = append(result.KeptChanged, map[string]any{"slice_id": sliceID, "issue": issue,
							"words": sprintf("%s was changed here without being reopened, so it is not the version approved on GitHub (#%d). Your copy is kept as it "+
								"is and nothing was taken over it. ", sliceID, issue) + s.say("Reopen it to make your change a new version (slice reopen "+sliceID+").",
								"Reopen it to make your change a new version.")})
					}
					continue // changed here: yours stays
				}
				if !newer && changedOnGitHub && approved {
					// Text changed on GitHub after its approval never replaces an approved copy here.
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
		var kept *KeptSlice
		if update != nil {
			if kept, err = j.SetAside(c, sliceID); err != nil {
				return nil, err
			}
		}
		opened, err := j.TakeSlice(c, issue, *read)
		if err != nil {
			if kept != nil {
				if err := j.Restore(c, kept); err != nil {
					return nil, err
				}
			}
			result.NotTaken = append(result.NotTaken, NotIncluded{ID: sliceID, What: "slice", Issue: &issue, Reason: err.Error()})
			continue
		}
		if ledger, err = needs.Hand.Ledger(s.Project); err != nil {
			return nil, err
		}
		for _, firstID := range opened.OpenedFirst {
			if done[firstID] != nil {
				continue
			}
			label, approvedHere := j.SliceState(c, firstID)
			var n *int
			if e, ok := ledger.Slices[firstID]; ok && e.Number != 0 {
				number := e.Number
				n = &number
			}
			done[firstID] = &JoinedSlice{SliceID: firstID, Issue: n, State: stateOf(label, approvedHere), DependencyOf: sliceID}
			doneOrder = append(doneOrder, firstID)
			count++
		}
		row := &JoinedSlice{SliceID: opened.SliceID, Issue: &issue, Title: hostClean(opened.Title), State: stateOf(opened.StateLabel, opened.ApprovedHere),
			ApprovedBy: opened.ApprovedBy, EpicID: opened.EpicID}
		if !opened.ApprovedHere {
			row.NotApproved = opened.NotApproved
		}
		if len(opened.Warned) > 0 {
			row.Warned = opened.Warned
			for _, line := range opened.Warned {
				if containsString(result.Warned, line) || strings.HasSuffix(line, "so MACH opened it here first.") || strings.HasSuffix(line, "so MACH opened them here first.") {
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
				row.KeptYours = &kept.Where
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
	linkedIdeas := j.LinkedIdeas(c)
	for _, item := range read.Ideas {
		if n, ok := linkedIdeas[item.IdeaID]; ok && n == item.Issue {
			continue
		}
		result.Taken.Ideas = append(result.Taken.Ideas, TakenIdea{IdeaItem: item, Lacks: ideaLacks})
	}
	session := j.SessionRead(c)
	session.Ideas = nil
	for _, idea := range result.Taken.Ideas {
		session.Ideas = append(session.Ideas, idea.IdeaItem)
	}
	if session.Ideas == nil {
		session.Ideas = []IdeaItem{}
	}
	if err := j.SessionWrite(c, session); err != nil {
		return nil, err
	}
	result.OnlyOnTheirMachine = onlyThere
	name := str(project, "project_id")
	if clean := hostClean(str(project, "name")); clean != nil && *clean != "" {
		name = *clean
	}
	result.ProjectWords = s.projectWords(c, needs, name, remaining > 0)
	said, err := s.inWords2(c, needs, result)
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

func dependsOnWaiting(read GitHubRead, item SliceIssue, waiting map[int]bool) bool {
	byIssue := map[int]string{}
	for _, other := range read.Slices {
		byIssue[other.Number] = other.SliceID
	}
	for _, dep := range item.Depends {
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

func (s *Studio) failure(c *cli.Call, needs Needs, read GitHubRead) *Joined {
	text := needs.Join.Failed(c, read.Repository, read.Problem)
	if text == "" {
		text = "MACH could not check GitHub: " + read.Problem + " Nothing of yours is lost; MACH checks again when you refresh."
	}
	var advice *string
	if words, ok := whatToDo[read.Kind]; ok {
		said := s.say(words[0], words[1])
		advice = &said
	}
	parts := []string{text, "Nothing here was changed."}
	if advice != nil {
		parts = append(parts, *advice)
	}
	problem := read.Problem
	return &Joined{GitHub: JoinGitHub{Connected: true, Problem: &problem, Kind: optional(read.Kind), Advice: advice}, Taken: emptyTaken(),
		Note: strings.Join(parts, " ")}
}

func (s *Studio) several(result *Joined, numbers []int, chosen ProjectIssue, following int) {
	if len(numbers) <= 1 {
		return
	}
	why := "the oldest"
	switch {
	case chosen.Number == following:
		why = "the one this workspace already follows"
	case readable(chosen):
		why = "the oldest one MACH can read"
	}
	for _, n := range numbers {
		if n != chosen.Number {
			result.ExtraIssues = append(result.ExtraIssues, n)
		}
	}
	result.Warned = append(result.Warned, s.severalProjects(numbers, chosen.Number, why))
}

// severalProjects is handoff.several_projects: more than one open project issue is a warning, never a stop.
func (s *Studio) severalProjects(numbers []int, chosen int, why string) string {
	var all, others []string
	for _, n := range numbers {
		all = append(all, sprintf("#%d", n))
		if n != chosen {
			others = append(others, sprintf("#%d", n))
		}
	}
	named := strings.Join(all[:len(all)-1], ", ") + " and " + all[len(all)-1]
	listed := strings.Join(others, ", ")
	first := strings.TrimPrefix(others[0], "#")
	close := s.say("MACH can close them for you, one at a time (project close-issue "+first+").", "MACH can close them for you, one at a time.")
	if len(others) == 1 {
		close = s.say("MACH can close "+listed+" for you (project close-issue "+first+").", "MACH can close it for you.")
	}
	return sprintf("%s (%s). A repository holds one project, so MACH used #%d, %s. Closing %s changes nothing in your work: it leaves one project "+
		"issue, and its text stays in its history. %s", severalPrefix, named, chosen, why, listed, close)
}

func (s *Studio) undecidedWords(sliceID string, issue int) string {
	return sprintf("%s here differs from GitHub (#%d), and MACH cannot tell whether you changed it. Keep yours, or take GitHub's", sliceID, issue) +
		s.say(" (reconcile "+sliceID+" --take mine, or --take theirs; yours is kept first).", " (yours is kept first).")
}

// noteJoined: the project came from GitHub; status carries one note about it, written whole once everything has come.
func (s *Studio) noteJoined(c *cli.Call, needs Needs, issue int, url *string) error {
	session := needs.Join.SessionRead(c)
	session.JoinedNote = &JoinedNote{At: s.stamp(), Issue: issue, URL: url}
	return needs.Join.SessionWrite(c, session)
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

// projectWords is the project as it now is in this workspace, in one sentence.
func (s *Studio) projectWords(c *cli.Call, needs Needs, name string, soFar bool) string {
	ledger, _ := needs.Hand.Ledger(s.Project)
	var epics, slices []string
	for id := range s.epics() {
		if ledger.Epics[id] != 0 {
			epics = append(epics, id)
		}
	}
	var states []string
	for _, id := range keys(s.slices()) {
		if ledger.Slices[id].Number != 0 {
			slices = append(slices, id)
			label, approved := needs.Join.SliceState(c, id)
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
func (s *Studio) inWords2(c *cli.Call, needs Needs, result *Joined) ([]string, error) {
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
	for _, row := range append(append([]map[string]any{}, result.KeptChanged...), result.Undecided...) {
		lasting = append(lasting, row["words"].(string))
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
	session := needs.Join.SessionRead(c)
	var fresh []string
	for _, line := range lasting {
		if !containsString(session.Said, line) {
			fresh = append(fresh, line)
		}
	}
	if len(fresh) > 0 {
		session.Said = append(session.Said, fresh...)
		if len(session.Said) > 500 {
			session.Said = session.Said[len(session.Said)-500:]
		}
	}
	said = append(said, fresh...)
	session.NotTaken = orEmpty(result.NotTaken)
	session.Waiting = nonNil(result.WaitingForImport)
	session.KeptChanged = orEmpty(result.KeptChanged)
	session.Undecided = orEmpty(result.Undecided)
	if err := needs.Join.SessionWrite(c, session); err != nil {
		return nil, err
	}
	if *result.Remaining > 0 {
		said = append(said, plural(*result.Remaining, "slice")+" still to bring in; MACH carries on.")
	}
	if taken.Project {
		said = append(said, onlyThere)
	}
	return said, nil
}

// prepareWorkspace: the workspace's folders exist and are kept out of `git status` (Studio.prepare).
func (s *Studio) prepareWorkspace(c *cli.Call) error {
	for _, rel := range []string{"specs/slices", "product/intents"} {
		if err := mkdirAll(s.draftPath(rel)); err != nil {
			return err
		}
	}
	return ensureIgnored(c, s.Project)
}

var _ = sort.Strings
