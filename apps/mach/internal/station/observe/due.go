package observe

import (
	"encoding/json/v2"
	"strings"
	"time"

	"mach/internal/config"
	"mach/internal/refusal"
	"mach/internal/store"
)

// DueStatus says whether an observe pass is due: observe.every finished tickets since the last pass, or a tier-3
// control band breach that came after it. The one source for the cleanup station, the Factory's status and its
// supervisor.
type DueStatus struct {
	Due                   bool      `json:"due"`
	FinishedSinceLastPass int       `json:"finished_since_last_pass"`
	Every                 int       `json:"every"`
	Because               string    `json:"because,omitzero"` // "control-band" when the bands alone made it due
	BandsDue              []PassDue `json:"bands_due,omitzero"`
	// Bands is the bands' one fixed line, or nil when every measure is inside its band.
	Bands *string `json:"bands"`
}

// Due is whether an observe pass is due in the project. It reads only.
// 0.38.1: cleanup.py observe_due with run.py bands_due.
func Due(project string, cfg *config.Config) DueStatus {
	every := cfg.Observe.Every
	if every < 1 {
		every = config.Default().Observe.Every
	}
	var last LastPass
	_, _ = store.ReadOr(lastPassPath(project), &last)
	since := nonEmptyLines(project) - last.RunsTotal
	d := DueStatus{Due: since >= every, FinishedSinceLastPass: since, Every: every}
	b := BandsOf(project)
	d.Bands = b.Say
	if len(b.ObservePassDue) > 0 && !d.Due {
		d.Due, d.Because, d.BandsDue = true, "control-band", b.ObservePassDue
	}
	return d
}

// DismissResult is what dismissing a breach did.
type DismissResult struct {
	Status    string     `json:"status"` // DISMISSED or ALREADY_DISMISSED
	Measure   string     `json:"measure"`
	Since     string     `json:"since"`
	Tier      int        `json:"tier,omitzero"`
	Reason    string     `json:"reason,omitzero"`
	By        string     `json:"by,omitzero"`
	At        string     `json:"at,omitzero"`
	Dismissed *Dismissed `json:"dismissed,omitzero"`
	Note      string     `json:"note,omitzero"`
}

func (d *DismissResult) Words() string {
	if d.Status == "ALREADY_DISMISSED" {
		return "The breach of " + d.Measure + " since " + d.Since + " was dismissed already."
	}
	return "Dismissed the breach of " + d.Measure + " since " + d.Since + ". " + d.Note
}

// Dismiss records a person's dismissal of the current breach of one measure. It is refused inside a supervised
// execution: a breach is set aside only on a person's word.
func Dismiss(project, measure, reason, by string, supervised bool, now time.Time) (*DismissResult, error) {
	if supervised {
		return nil, refusal.New("person-only", "A breach is dismissed only on a person's word, never inside a supervised Factory execution.")
	}
	reason = words(reason)
	if len([]rune(reason)) < minDismissReason {
		return nil, usage("--reason needs the person's reason, in at least %d characters.", minDismissReason)
	}
	if measure == "" {
		return nil, usage(`Name the measure to dismiss: mach observe bands dismiss <measure> --reason "<why>".`)
	}
	entry, watched := BandsOf(project).Measures[measure]
	if entry.Breach == nil {
		msg := "'" + measure + "' has no breach to dismiss"
		if !watched {
			msg += " (it is not a watched measure)"
		}
		return nil, refusal.New("no-breach", msg+".").Then("mach observe bands shows each measure's state.")
	}
	br := entry.Breach
	if br.Dismissed != nil {
		return &DismissResult{Status: "ALREADY_DISMISSED", Measure: measure, Since: br.Since, Dismissed: br.Dismissed}, nil
	}
	by = words(by)
	if by == "" {
		by = "a person"
	}
	d := Dismissal{Measure: measure, Since: br.Since, Tier: br.Tier, Reason: cut(reason, maxDismissReason), By: cut(by, 80), At: store.Stamp(now)}
	record, err := json.Marshal(&d)
	if err != nil {
		return nil, err
	}
	var f dismissedFile
	if err := store.Update(bandsDismissedPath(project), &f, func(f *dismissedFile) error {
		f.Dismissed = append(f.Dismissed, record)
		return nil
	}); err != nil {
		return nil, err
	}
	return &DismissResult{Status: "DISMISSED", Measure: measure, Since: d.Since, Tier: d.Tier, Reason: d.Reason, By: d.By, At: d.At,
		Note: "This breach is no longer said or counted toward an observe pass. It is raised again only after the measure returns " +
			"inside its band and leaves it again. The band itself is unchanged."}, nil
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}
