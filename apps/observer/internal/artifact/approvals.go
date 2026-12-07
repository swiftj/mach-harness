package artifact

import (
	"archive/tar"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A person's answers at a ticket's approval gate, with the name MACH recorded for each (the owner's
// decision of 2026-11-29: the Factory Floor names the person who approved or sent back a change).
//
// The lifecycle event human.approval_recorded carries no name, by design, and stays so: the name
// is read here from the record MACH keeps of the decision, so a ticket approved before this was
// built is named too. In order:
//
//   - the live cell's review folders (review/round-N/decision.json and its repeats round-N.k), as
//     review.py approve-human and send-back write them: human_approval {by, note, recorded_at} or
//     human_send_back {by, reason, recorded_at};
//   - the cell's archive, when no live folder is left and the events show a person decided;
//   - the change record on the main checkout's working tree (<records.dir>/<ticket>.md, its
//     "For MACH" block, review.human_approval), for a merged ticket whose cell is gone: the
//     approval only, with no note.
//
// Nothing else of those files is served. A name is one line, cut to MaxApproverName characters;
// a note is the caller's to scrub and bound. Nothing here writes.

const (
	// MaxApproverName bounds a served name (review.py takes the --by words as given).
	MaxApproverName   = 80
	maxDecisionJSON   = 4 << 20
	maxChangeRecord   = 1 << 20
	maxApprovalRounds = 99
)

var (
	roundFolderRe   = regexp.MustCompile(`^round-([1-9][0-9]{0,2})(?:\.([1-9][0-9]{0,2}))?$`)
	recordsDirRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$`)
	changeRecordTag = regexp.MustCompile(`^<!-- mach:change-record version=[0-9]+ -->$`)
)

// Approval is one person's answer at the approval gate.
type Approval struct {
	// Round is the judging round the decision file names (its folder's number when it names none).
	Round int `json:"round"`
	// Repeat is k for a repeat of the round (round-N.k, after a voided approval); 0 otherwise.
	Repeat int `json:"repeat"`
	// Decision is "approved" or "sent-back".
	Decision string `json:"decision"`
	// By is the name the person gave; nil when none was recorded.
	By *string `json:"by"`
	// Note is the person's note (an approval) or reason (a send-back), raw: the server scrubs and bounds it.
	Note *string `json:"note"`
	// At is recorded_at as MACH wrote it.
	At *string `json:"at"`
	// Source is where it was read: "cell", "archive" or "change-record".
	Source string `json:"source"`
}

// ReadApprovals reads a ticket's recorded approvals and send-backs, oldest round first. expected
// says the ticket's events show a person decided at its gate: only then is an archive or the change
// record read. Nil when nothing is recorded or nothing can be read.
func ReadApprovals(root, ticket string, expected bool) []Approval {
	if !ticketRe.MatchString(ticket) || len(ticket) > 128 || root == "" {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer r.Close()
	cell := ".factory/worktrees/" + ticket
	if isDir(r, cell) {
		src := liveCell{root: r, prefix: cell + "/"}
		var folders []string
		for _, name := range listDir(r, cell+"/review") {
			if roundFolderRe.MatchString(name) {
				folders = append(folders, name)
			}
		}
		return approvalsFrom(src, folders, "cell")
	}
	if !expected {
		return nil
	}
	if ArchiveNotKept(r, ticket) == nil {
		members := map[string][]byte{}
		var folders []string
		_ = walkArchive(r, ".factory/archive/"+ticket+".tar.gz", ticket, func(name string, hdr *tar.Header, rd io.Reader) error {
			folder, ok := decisionFolder(name)
			if !ok || hdr.Size > maxDecisionJSON {
				return nil
			}
			if _, seen := members[name]; seen {
				return nil
			}
			data, err := io.ReadAll(io.LimitReader(rd, maxDecisionJSON+1))
			if err != nil {
				return err
			}
			members[name] = data
			folders = append(folders, folder)
			return nil
		})
		if len(members) > 0 {
			if out := approvalsFrom(archivedCell{members: members, bad: map[string]error{}}, folders, "archive"); len(out) > 0 {
				return out
			}
		}
	}
	return changeRecordApproval(r, ticket)
}

// decisionFolder reports the round folder of a review/round-N[.k]/decision.json member.
func decisionFolder(name string) (string, bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 3 || parts[0] != "review" || parts[2] != "decision.json" || !roundFolderRe.MatchString(parts[1]) {
		return "", false
	}
	return parts[1], true
}

type rawPerson struct {
	By         any `json:"by"`
	Note       any `json:"note"`
	Reason     any `json:"reason"`
	RecordedAt any `json:"recorded_at"`
}

type rawDecision struct {
	Round         any        `json:"round"`
	HumanApproval *rawPerson `json:"human_approval"`
	HumanSendBack *rawPerson `json:"human_send_back"`
}

func approvalsFrom(src cellFiles, folders []string, source string) []Approval {
	type keyed struct {
		n, k int
		name string
	}
	var order []keyed
	seen := map[string]bool{}
	for _, f := range folders {
		m := roundFolderRe.FindStringSubmatch(f)
		if m == nil || seen[f] {
			continue
		}
		seen[f] = true
		n, _ := strconv.Atoi(m[1])
		k := 0
		if m[2] != "" {
			k, _ = strconv.Atoi(m[2])
		}
		order = append(order, keyed{n, k, f})
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].n != order[j].n {
			return order[i].n < order[j].n
		}
		return order[i].k < order[j].k
	})
	if len(order) > maxApprovalRounds {
		order = order[len(order)-maxApprovalRounds:]
	}
	var out []Approval
	for _, f := range order {
		data, err := src.read("review/"+f.name+"/decision.json", maxDecisionJSON)
		if err != nil {
			continue
		}
		var d rawDecision
		if json.Unmarshal(data, &d) != nil {
			continue
		}
		round := f.n
		if n, ok := d.Round.(float64); ok && n >= 1 && n <= 999 && n == float64(int(n)) {
			round = int(n)
		}
		if p := d.HumanApproval; p != nil {
			out = append(out, Approval{Round: round, Repeat: f.k, Decision: "approved", By: nameOf(p.By), Note: textOf(p.Note), At: textOf(p.RecordedAt), Source: source})
		}
		if p := d.HumanSendBack; p != nil {
			out = append(out, Approval{Round: round, Repeat: f.k, Decision: "sent-back", By: nameOf(p.By), Note: textOf(p.Reason), At: textOf(p.RecordedAt), Source: source})
		}
	}
	return out
}

// changeRecordApproval reads the approval a merged ticket's change record carries, on the main
// checkout's working tree.
func changeRecordApproval(r *os.Root, ticket string) []Approval {
	dir := "docs/changes"
	if data, _, err := readFile(r, ".factory/config.json", 1<<20); err == nil {
		var cfg struct {
			Records struct {
				Dir any `json:"dir"`
			} `json:"records"`
		}
		if json.Unmarshal(data, &cfg) == nil {
			if s, ok := cfg.Records.Dir.(string); ok {
				s = strings.Trim(strings.TrimSpace(s), "/")
				if recordsDirRe.MatchString(s) && !strings.Contains(s, "..") {
					dir = s
				}
			}
		}
	}
	data, _, err := readFile(r, dir+"/"+ticket+".md", maxChangeRecord)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	start := -1
	for i, line := range lines {
		if changeRecordTag.MatchString(strings.TrimRight(line, "\r")) {
			start = i
		}
	}
	if start < 0 || start+1 >= len(lines) || strings.TrimSpace(lines[start+1]) != "```json" {
		return nil
	}
	var body []string
	closed := false
	for _, line := range lines[start+2:] {
		if strings.TrimSpace(line) == "```" {
			closed = true
			break
		}
		body = append(body, line)
	}
	if !closed {
		return nil
	}
	var facts struct {
		TicketID any `json:"ticket_id"`
		Review   struct {
			Round         any        `json:"round"`
			HumanApproval *rawPerson `json:"human_approval"`
		} `json:"review"`
	}
	if json.Unmarshal([]byte(strings.Join(body, "\n")), &facts) != nil || facts.Review.HumanApproval == nil {
		return nil
	}
	if id, ok := facts.TicketID.(string); !ok || id != ticket {
		return nil
	}
	round := 0
	if n, ok := facts.Review.Round.(float64); ok && n >= 1 && n <= 999 && n == float64(int(n)) {
		round = int(n)
	}
	p := facts.Review.HumanApproval
	return []Approval{{Round: round, Decision: "approved", By: nameOf(p.By), At: textOf(p.RecordedAt), Source: "change-record"}}
}

// NameOf is a recorded name as one plain line, cut to MaxApproverName characters; nil when none.
func NameOf(v any) *string { return nameOf(v) }

// nameOf is a recorded name as one plain line, cut to MaxApproverName characters; nil when none.
func nameOf(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if utf8.RuneCountInString(s) < 2 || strings.EqualFold(s, "a person") {
		return nil
	}
	if utf8.RuneCountInString(s) > MaxApproverName {
		s = string([]rune(s)[:MaxApproverName-1]) + "…"
	}
	return &s
}

func textOf(v any) *string {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}
