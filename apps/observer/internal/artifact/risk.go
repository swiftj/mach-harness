package artifact

import (
	"encoding/json"
	"os"
)

// Why a ticket's risk tier is what it is (MACH 0.50.0): the "risk_reason" and "risk_by_person" records MACH keeps in
// the live cell's cell.json (apps/mach/internal/work, RiskReason and PersonRisk), read so the Factory Floor can say
// why a ticket is High risk. A ticket from before 0.50.0 has neither; nothing is then read. Only the live cell is
// read. Nothing here writes.

// maxRiskByPerson bounds how many of a person's decisions on the tier are read: the last ones, as the latest is last.
const maxRiskByPerson = 20

// RiskReason is why the tier is what it is: the rule's code and its reason in words, what set it, the file whose rule
// decided (when one did) and when.
type RiskReason struct {
	Tier   string
	Code   string
	Reason *string // free text, raw: the server scrubs and bounds it
	SetBy  string
	File   any // raw: the server keeps it only as a relative path
	At     *string
}

// PersonRisk is a person's decision on the tier: from and to, who (one line, at most MaxApproverName characters), when,
// why (raw), from where, and whether it lapsed (a later plan raised the tier above it).
type PersonRisk struct {
	From, To string
	By       *string
	At       *string
	Why      *string
	Via      string
	Lapsed   bool
}

// Risk is both records; nil fields when the ticket has none.
type Risk struct {
	Reason   *RiskReason
	ByPerson []PersonRisk
}

// ReadRisk reads why a ticket's tier is what it is from its live cell.json; nil when the ticket has no live cell, its
// cell.json cannot be read, or it holds neither record.
func ReadRisk(root, ticket string) *Risk {
	if !ticketRe.MatchString(ticket) || len(ticket) > 128 || root == "" {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer r.Close()
	data, _, err := readFile(r, ".factory/worktrees/"+ticket+"/cell.json", maxCellJSON)
	if err != nil {
		return nil
	}
	var cell struct {
		Reason   map[string]any `json:"risk_reason"`
		ByPerson []any          `json:"risk_by_person"`
	}
	if json.Unmarshal(data, &cell) != nil {
		return nil
	}
	word := func(m map[string]any, k string) string {
		s, _ := m[k].(string)
		if len(s) > 40 {
			return ""
		}
		return s
	}
	out := &Risk{}
	if m := cell.Reason; m != nil {
		out.Reason = &RiskReason{Tier: word(m, "tier"), Code: word(m, "code"), Reason: textOf(m["reason"]), SetBy: word(m, "set_by"),
			File: m["file"], At: textOf(m["at"])}
	}
	list := cell.ByPerson
	if len(list) > maxRiskByPerson {
		list = list[len(list)-maxRiskByPerson:]
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		lapsed, _ := m["lapsed"].(string)
		out.ByPerson = append(out.ByPerson, PersonRisk{From: word(m, "from"), To: word(m, "to"), By: nameOf(m["by"]), At: textOf(m["at"]),
			Why: textOf(m["why"]), Via: word(m, "via"), Lapsed: lapsed != ""})
	}
	if out.Reason == nil && len(out.ByPerson) == 0 {
		return nil
	}
	return out
}
