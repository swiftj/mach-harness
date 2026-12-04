package rules

import (
	"errors"
	"regexp"
)

// Monitoring requests: an issue a configured monitoring account filed and labelled itself.

var (
	faultRE    = regexp.MustCompile(`(?m)^mach-fault:[ \t]*([0-9a-f]{16})[ \t]*$`)
	faultKeyRE = regexp.MustCompile(`\A[0-9a-f]{16}\z`)
)

const MaxGroomedPerPass = 3

// FaultLine is the line ingest-telemetry writes into the tickets it files, so a repeat is known by its fault.
func FaultLine(fault string) (string, error) {
	if !faultKeyRE.MatchString(fault) {
		return "", errors.New("a fault key is 16 lowercase hex characters")
	}
	return "mach-fault: " + fault, nil
}

// FaultKey is which fault an issue reports: the mach-fault: line in its body, else the SHA-1 of its redacted,
// whitespace-folded title, cut to 16 hex characters.
func FaultKey(title, body string) string {
	if m := faultRE.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return sha1Hex(Redact(OneLine(title)))[:16]
}

// MonitorAccount is a configured monitoring account. Only its numeric ID matches; a login alone never counts.
type MonitorAccount struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

// MonitorAccounts are the configured accounts that can ever match: an entry needs a login and a numeric ID.
func MonitorAccounts(entries []Raw) []MonitorAccount {
	found := []MonitorAccount{}
	for _, e := range entries {
		login, lok := e.Str("login")
		id, iok := e.Int("id")
		if lok && iok && id > 0 {
			found = append(found, MonitorAccount{Login: login, ID: id})
		}
	}
	return found
}

// GroomedPerPass is telemetry.max_groomed_per_pass: 1 to 3. A larger value reads as 3, a smaller one as 1, and
// anything that is not a whole number (set is false) as 3.
func GroomedPerPass(value int64, set bool) int {
	if !set {
		return MaxGroomedPerPass
	}
	return int(max(1, min(MaxGroomedPerPass, value)))
}

// Author is who filed an issue: an ID, never a display login alone.
type Author struct {
	ID    *int64 `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

// MonitoringDecision is whether an issue is a monitoring request.
type MonitoringDecision struct {
	Monitoring *bool     `json:"monitoring"`
	State      string    `json:"state"` // "accepted", "not_accepted" or "not_monitoring"
	Reason     string    `json:"reason"`
	LabelledBy string    `json:"labelled_by"`
	Event      *EventRef `json:"event"`
}

// MonitoringAcceptance is whether an issue is a monitoring request. Its author's numeric ID must be a configured
// monitoring account, and the request label must have been applied by that same ID. An issue a monitoring account
// filed and a person labelled is that person's request, for Product Studio.
func MonitoringAcceptance(author Author, event *LabelEvent, perm *Permission, accounts []MonitorAccount, failure *Failure) MonitoringDecision {
	yes, no := true, false
	var account *MonitorAccount
	for i := range accounts {
		if author.ID != nil && accounts[i].ID == *author.ID {
			account = &accounts[i]
			break
		}
	}
	if account == nil {
		return MonitoringDecision{Monitoring: &no, State: "not_monitoring", Reason: "Its author is not a configured monitoring account (matched by numeric id)."}
	}
	if event != nil && event.ID != nil && *event.ID == *author.ID {
		return MonitoringDecision{Monitoring: &yes, State: "accepted", LabelledBy: "the monitoring account",
			Event: &EventRef{Login: event.Login, ID: event.ID, At: event.At}}
	}
	if failure != nil || event == nil {
		d := Acceptance(event, perm, failure) // not accepted: who labelled it could not be confirmed
		return MonitoringDecision{Monitoring: &yes, State: d.State, Reason: d.Reason, LabelledBy: d.LabelledBy, Event: d.Event}
	}
	// Labelled by someone other than the monitoring account: a person chose to raise it, so it is a person's request and
	// goes to Product Studio, which applies the write-access rule. One issue, one place.
	return MonitoringDecision{Monitoring: &no, State: "not_monitoring", Reason: "A person applied the request label, so it is handled in Product Studio."}
}
