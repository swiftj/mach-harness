package record

import (
	"fmt"
	"time"

	"mach/internal/store"
)

// A ticket that lands a second time (0.51.0): a person sent its earlier landing back with a review from outside MACH,
// and the fix lands under the same ticket with a record of its own. The record that landed first is never edited; this
// one names it, says who sent the ticket back and when, and holds only the verification runs and review rounds since.

// follows is the ticket's last landing a person sent back, as cell.json's landed_before keeps it.
type follows struct {
	record, by, at, reviewFrom, pullRequest string
	since                                   time.Time // when it was sent back; zero when not readable
}

// followsOf is the last entry of landed_before, or nil for a first landing.
func followsOf(info V) *follows {
	all := info.Get("landed_before").Objects()
	if len(all) == 0 {
		return nil
	}
	e := all[len(all)-1]
	f := &follows{record: e.Get("change_record").Get("path").S(), by: e.Get("sent_back_by").S(), at: e.Get("sent_back_at").S(),
		reviewFrom: e.Get("review_from").S(), pullRequest: e.Get("pull_request").S()}
	if !PathRE.MatchString(f.record) {
		f.record = ""
	}
	f.since, _ = store.Time(f.at)
	return f
}

// before reports whether a station's stamp is earlier than the send-back: that run or round belongs to the earlier
// landing. A stamp that cannot be read is kept.
func (f *follows) before(stamp V) bool {
	if f == nil || f.since.IsZero() {
		return false
	}
	at, ok := store.Time(stamp.S())
	return ok && at.Before(f.since)
}

// where is the earlier record, for the sentences that point to it.
func (f *follows) where(t text) string {
	if f.record == "" {
		return "the change record of the earlier landing"
	}
	return "the earlier change record, " + t.one(f.record, 200)
}

func followsSection(t text, f *follows) []string {
	if f == nil {
		return nil
	}
	earlier := "The record of the earlier landing is not known."
	if f.record != "" {
		earlier = fmt.Sprintf("The earlier landing's change record is %s; it is unchanged, and this record is the fix's own.", t.one(f.record, 200))
	}
	line := fmt.Sprintf("This ticket landed before. %s sent it back to its builder at %s", t.one(f.by, 80, "A person"), t.one(f.at, 40))
	switch {
	case f.reviewFrom != "":
		line += fmt.Sprintf(", and the review on the pull request %s became the findings the builder worked from", t.one(f.reviewFrom, 200))
	case f.pullRequest != "":
		line += fmt.Sprintf(" (it had landed through the pull request %s)", t.one(f.pullRequest, 200))
	}
	return []string{"## Follows an earlier landing", "", line + ". What lands here is the fix, verified and reviewed again. " + earlier, ""}
}
