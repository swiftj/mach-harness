package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"

	"mach/observer/internal/artifact"
	"mach/observer/internal/project"
	"mach/observer/internal/redact"
)

// Approvers: GET /api/v1/cells/{ticket} gains "approvers" for a ticket a person approved or sent
// back at its approval gate: the name MACH recorded for each answer, and the person's note (an
// approval's note, a send-back's reason). Read from the ticket's own decision files
// (artifact.ReadApprovals), never from the events, which carry the role only.
//
// This is the one place the observer serves a person's name (the owner's decision of 2026-11-29:
// the Factory Floor, which is served on this computer only, shows who approved). The session's
// display policy names it (display_policy.named). Everything else is as before: every other reply
// says "a person", a name the project's records hold is scrubbed from every free text (this
// reply's notes included), and the recorder's last filter still runs over this reply's bytes. Only
// the approvers' "by" values are kept out of that filter, by placeholders put in before it runs
// and replaced by the names after (servingNames).

// approverNoteMax bounds a served note or reason.
const approverNoteMax = 600

// namedPeople is display_policy.named: the paths that carry a person's name, and why.
var namedPeople = []map[string]any{
	{"route": "/api/v1/cells/{ticket}", "path": "approvers[].by", "from": "review decision.json human_approval.by and human_send_back.by; a merged ticket's change record",
		"max": artifact.MaxApproverName, "why": "the person who approved or sent back the change, as MACH recorded them"},
	parkedNamed,
	riskNamed,
	toolingNamed,
}

// approverFreeText declares the note in the approvers reply as free text (display_policy.free_text).
var approverFreeText = []map[string]any{
	{"route": "/api/v1/cells/{ticket}", "path": "approvers[].note", "from": "review decision.json human_approval.note and human_send_back.reason", "max": approverNoteMax},
}

type approverView struct {
	Round    int     `json:"round"`
	Repeat   int     `json:"repeat"`
	Decision string  `json:"decision"`
	By       *string `json:"by"`
	Note     *string `json:"note"`
	At       *string `json:"at"`
	Source   string  `json:"source"`
}

// cellApprovers reads a ticket's approvers outside the projection's lock; nil when the ticket has
// none recorded (its reply is then as before). Each served name is a placeholder in the views; the
// second result maps each placeholder to its name, for servingNames.
func (s *Server) cellApprovers(ticket string) ([]approverView, map[string]string) {
	if s.opts.Root == "" {
		return nil, nil
	}
	expected := false
	s.opts.Projector.View(func(st *project.State) {
		if c := st.Cells[ticket]; c != nil {
			expected = len(c.Approvals) > 0
		}
	})
	list := artifact.ReadApprovals(s.opts.Root, ticket, expected)
	if len(list) == 0 {
		return nil, nil
	}
	// The names are on the people's list too (the ingest learns them from the same files), so a note
	// that names one of them says "a person" there.
	people := redact.PeopleFor(s.opts.Root)
	for _, a := range list {
		if a.By != nil {
			people.Learn(*a.By)
		}
	}
	nonce := make([]byte, 12)
	rand.Read(nonce)
	tag := hex.EncodeToString(nonce)
	names := map[string]string{}
	out := make([]approverView, 0, len(list))
	for i, a := range list {
		v := approverView{Round: a.Round, Repeat: a.Repeat, Decision: a.Decision, Source: a.Source}
		if a.By != nil {
			token := "mach-approver-" + tag + "-" + strconv.Itoa(i)
			names[token] = *a.By
			v.By = &token
		}
		if a.Note != nil {
			if t, _ := bounded(*a.Note, s.opts.Root, approverNoteMax, false); t != "" {
				v.Note = &t
			}
		}
		if a.At != nil {
			if t, ok := timeOrNil(*a.At).(string); ok {
				v.At = &t
			}
		}
		out = append(out, v)
	}
	return out, names
}

// servingNames is the one exception to the recorder's last filter (namedPeople): the reply's bytes
// still go through it, and only afterwards is each placeholder replaced by its name.
func servingNames(w http.ResponseWriter, names map[string]string) http.ResponseWriter {
	n := &namedReply{ResponseWriter: w, names: names}
	if rec, ok := w.(*recorder); ok {
		n.people, rec.people = rec.people, nil
	}
	return n
}

type namedReply struct {
	http.ResponseWriter
	people *redact.People
	names  map[string]string
}

func (n *namedReply) Write(b []byte) (int, error) {
	out := b
	if n.people != nil && n.people.Len() > 0 {
		if filtered, k := n.people.ReplaceBytes(b); k > 0 {
			out = filtered
		}
	}
	for token, name := range n.names {
		quoted, _ := json.Marshal(name)
		out = bytes.ReplaceAll(out, []byte(`"`+token+`"`), quoted)
	}
	if _, err := n.ResponseWriter.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (n *namedReply) Unwrap() http.ResponseWriter { return n.ResponseWriter }
