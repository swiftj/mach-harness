package server

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"

	"mach/observer/internal/artifact"
	"mach/observer/internal/redact"
)

// Parked: GET /api/v1/cells/{ticket} gains "parked" for a ticket a person parked (0.37.0): who
// parked it, by the name MACH recorded, when, from where, the stage it was at, and the person's own
// words. Read from the ticket's own cell.json (artifact.ReadParked), never from the events, which
// carry codes only (ticket.parked).
//
// The name is served the way an approver's is (approvers.go, the owner's decision of 2026-11-29):
// a placeholder in the view, replaced by the name only after the recorder's last filter ran
// (servingNames), and declared in display_policy.named. The words are free text: scrubbed, bounded
// and declared in display_policy.free_text, shown by the page as a quotation.

// parkedWhyMax bounds the served words (parking.py keeps at most 2,000 characters).
const parkedWhyMax = 2000

var parkedStageRe = regexp.MustCompile(`^(interview|spec-open|spec-ready|planned|building|built|verified|awaiting-human|approved|pr-open|merged|blocked)$`)
var parkedNeedsRe = regexp.MustCompile(`^[a-z][a-z-]{0,39}$`)

// parkedNamed and parkedFreeText join display_policy.named and display_policy.free_text.
var parkedNamed = map[string]any{"route": "/api/v1/cells/{ticket}", "path": "parked.by", "from": "cell.json parked.by",
	"max": artifact.MaxApproverName, "why": "the person who parked the ticket, as MACH recorded them"}

var parkedFreeText = []map[string]any{
	{"route": "/api/v1/cells/{ticket}", "path": "parked.why", "from": "cell.json parked.why: the person's reason for parking the ticket", "max": parkedWhyMax},
}

type parkedView struct {
	By    *string `json:"by"`
	At    *string `json:"at"`
	Why   *string `json:"why"`
	Via   *string `json:"via"`
	Stage *string `json:"stage"`
	Needs *string `json:"needs"`
}

// cellParked reads a ticket's parking record; nil when it is not parked. The served name is a
// placeholder in the view; the second result maps it to the name, for servingNames.
func (s *Server) cellParked(ticket string) (*parkedView, map[string]string) {
	if s.opts.Root == "" {
		return nil, nil
	}
	p := artifact.ReadParked(s.opts.Root, ticket)
	if p == nil {
		return nil, nil
	}
	v := &parkedView{}
	names := map[string]string{}
	if p.By != nil {
		// On the people's list too, so the person's words (and any other text) say "a person" where they name them.
		redact.PeopleFor(s.opts.Root).Learn(*p.By)
		nonce := make([]byte, 12)
		rand.Read(nonce)
		token := "mach-parked-" + hex.EncodeToString(nonce)
		names[token] = *p.By
		v.By = &token
	}
	if p.At != nil {
		if t, ok := timeOrNil(*p.At).(string); ok {
			v.At = &t
		}
	}
	if p.Why != nil {
		if t, _ := bounded(*p.Why, s.opts.Root, parkedWhyMax, false); t != "" {
			v.Why = &t
		}
	}
	if p.Via == "terminal" || p.Via == "floor" {
		via := p.Via
		v.Via = &via
	}
	if parkedStageRe.MatchString(p.Stage) {
		stage := p.Stage
		v.Stage = &stage
	}
	if parkedNeedsRe.MatchString(p.Needs) {
		needs := p.Needs
		v.Needs = &needs
	}
	return v, names
}
