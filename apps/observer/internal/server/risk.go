package server

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"

	"mach/observer/internal/artifact"
	"mach/observer/internal/redact"
)

// Why a ticket is High risk (MACH 0.50.0): GET /api/v1/cells/{ticket} gains "risk_reason" (the rule's code, its reason
// in words, what set it, the file whose rule decided, when) and "risk_by_person" (each person's decision on the tier:
// from, to, who, when, why, from where, whether it lapsed), read from the ticket's own cell.json (artifact.ReadRisk). A
// ticket with neither (every ticket from before 0.50.0) has neither in its reply, which is then as before.
//
// The reason and a person's why are free text: scrubbed, bounded and declared in display_policy.free_text, as the
// parking words are (parked.go). A person's name is served the way a parker's is: a placeholder in the view, replaced
// by the name after the recorder's last filter ran (servingNames), and declared in display_policy.named. The file is
// data: kept only as a relative path that redact.RelPath accepts.

const (
	riskReasonMax = 600
	riskWhyMax    = 2000
)

var (
	riskTierRe  = regexp.MustCompile(`^(High|Medium|Low)$`)
	riskCodeRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	riskSetByRe = regexp.MustCompile(`^(grooming|plan|scan-floor|person)$`)
	riskViaRe   = regexp.MustCompile(`^[a-z][a-z-]{0,19}$`)
)

// riskNamed and riskFreeText join display_policy.named and display_policy.free_text.
var riskNamed = map[string]any{"route": "/api/v1/cells/{ticket}", "path": "risk_by_person[].by", "from": "cell.json risk_by_person[].by",
	"max": artifact.MaxApproverName, "why": "the person who set the ticket's risk tier, as MACH recorded them"}

var riskFreeText = []map[string]any{
	{"route": "/api/v1/cells/{ticket}", "path": "risk_reason.reason", "from": "cell.json risk_reason.reason: why the ticket's risk tier is what it is", "max": riskReasonMax},
	{"route": "/api/v1/cells/{ticket}", "path": "risk_by_person[].why", "from": "cell.json risk_by_person[].why: the person's reason for the tier they set", "max": riskWhyMax},
}

type riskReasonView struct {
	Tier   *string `json:"tier"`
	Code   *string `json:"code"`
	Reason *string `json:"reason"`
	SetBy  *string `json:"set_by"`
	File   *string `json:"file"`
	At     *string `json:"at"`
}

type personRiskView struct {
	From   *string `json:"from"`
	To     *string `json:"to"`
	By     *string `json:"by"`
	At     *string `json:"at"`
	Why    *string `json:"why"`
	Via    *string `json:"via"`
	Lapsed bool    `json:"lapsed"`
}

// cellRisk reads why a ticket's tier is what it is; nil views when the record holds none. The served names are
// placeholders in the views; the last result maps each to its name, for servingNames.
func (s *Server) cellRisk(ticket string) (*riskReasonView, []personRiskView, map[string]string) {
	if s.opts.Root == "" {
		return nil, nil, nil
	}
	r := artifact.ReadRisk(s.opts.Root, ticket)
	if r == nil {
		return nil, nil, nil
	}
	matched := func(re *regexp.Regexp, v string) *string {
		if !re.MatchString(v) {
			return nil
		}
		return &v
	}
	text := func(v *string, max int) *string {
		if v == nil {
			return nil
		}
		if t, _ := bounded(*v, s.opts.Root, max, false); t != "" {
			return &t
		}
		return nil
	}
	when := func(v *string) *string {
		if v == nil {
			return nil
		}
		if t, ok := timeOrNil(*v).(string); ok {
			return &t
		}
		return nil
	}
	names := map[string]string{}
	var byPerson []personRiskView
	for _, p := range r.ByPerson {
		v := personRiskView{From: matched(riskTierRe, p.From), To: matched(riskTierRe, p.To), At: when(p.At), Via: matched(riskViaRe, p.Via), Lapsed: p.Lapsed}
		if p.By != nil {
			// On the people's list first, so the words (theirs and the rule's) say "a person" where they name them.
			redact.PeopleFor(s.opts.Root).Learn(*p.By)
			nonce := make([]byte, 12)
			rand.Read(nonce)
			token := "mach-risk-" + hex.EncodeToString(nonce)
			names[token] = *p.By
			v.By = &token
		}
		byPerson = append(byPerson, v)
	}
	// The words only after every name is learnt.
	for i, p := range r.ByPerson {
		byPerson[i].Why = text(p.Why, riskWhyMax)
	}
	var reason *riskReasonView
	if rr := r.Reason; rr != nil {
		reason = &riskReasonView{Tier: matched(riskTierRe, rr.Tier), Code: matched(riskCodeRe, rr.Code), Reason: text(rr.Reason, riskReasonMax),
			SetBy: matched(riskSetByRe, rr.SetBy), At: when(rr.At)}
		if file, ok := redact.RelPath(rr.File); ok {
			reason.File = &file
		}
	}
	return reason, byPerson, names
}

// setName adds a placeholder and its name to names, making the map when it is nil.
func setName(names map[string]string, token, name string) map[string]string {
	if names == nil {
		names = map[string]string{}
	}
	names[token] = name
	return names
}
