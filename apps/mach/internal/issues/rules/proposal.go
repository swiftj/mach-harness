package rules

import (
	"errors"
	"strings"
)

// A slice shared before it is ready (0.53.0), and a slice written before Product Studio that has shipped, as issues.
// Both carry the slice marker with its last field naming the stage, so everything that reads the marker can tell
// them from a slice marked ready by the marker as well as by the label: a proposal is labelled mach:proposed and never
// mach:ready, and it has no approval comment. The marker's SHA-256 are of the why and the spec the body holds, as for a
// ready slice, so a body changed by hand on GitHub is told apart from one Product Studio wrote.

// The fixed lines a proposal's and an adopted slice's bodies hold.
const (
	ProposalLead = "Shared from MACH Product Studio before it is ready, for the team to see and refine. " +
		"Product has not approved it, and the builders leave it alone.\n"
	// PlaceholderLine stands where a proposal has nothing drafted yet: its title and ID are all it holds.
	PlaceholderLine     = "\nNothing is drafted yet: this slice holds its number and its title.\n"
	ProposalSpecHeading = "\n## Draft specification (not approved by product)\n"
	AdoptedLead         = "Written before MACH Product Studio, and brought in from the repository. It has shipped; the builders do not build it again.\n"
)

// ProposalBodyFields are what a proposal's issue body holds.
type ProposalBodyFields struct {
	SliceID  string
	Revision int
	Epic     int
	Depends  []int
	Why      string // "" when not drafted
	Spec     string // "" when not drafted
}

// ProposalIssueBody is a proposal's issue body: the marker with stage=proposed, the fixed lead line, then the why and
// the spec drafted so far under a heading that says product has not approved it; a placeholder with neither holds the
// placeholder line instead.
func ProposalIssueBody(f ProposalBodyFields) (string, error) {
	head, err := SliceMarker(SliceMarkerFields{SliceID: f.SliceID, Revision: f.Revision, Epic: f.Epic, Depends: f.Depends,
		SpecSHA256: SHA256Hex(f.Spec), WhySHA256: SHA256Hex(f.Why), Stage: StageProposed})
	if err != nil {
		return "", err
	}
	head += ProposalLead
	if f.Why == "" && f.Spec == "" {
		return head + PlaceholderLine, nil
	}
	return head + "\n" + WhyHeading + f.Why + ProposalSpecHeading + f.Spec, nil
}

// AdoptedIssueBody is the issue body of a slice written before Product Studio that has shipped: the marker with
// stage=adopted, the fixed lead line, then its why and spec as the repository holds them.
func AdoptedIssueBody(sliceID string, epic int, why, spec string) (string, error) {
	if spec == "" {
		return "", errors.New("an adopted slice carries its spec")
	}
	head, err := SliceMarker(SliceMarkerFields{SliceID: sliceID, Revision: 1, Epic: epic, SpecSHA256: SHA256Hex(spec), WhySHA256: SHA256Hex(why),
		Stage: StageAdopted})
	if err != nil {
		return "", err
	}
	return head + AdoptedLead + "\n" + WhyHeading + why + SpecHeading + spec, nil
}

// stagedText is the why and the spec a proposal's or an adopted slice's body holds after its marker, when their
// SHA-256 match the marker; nil when the body was changed by hand.
func stagedText(stage, rest, whySHA, specSHA string) (why, spec *string) {
	lead, heading := ProposalLead, ProposalSpecHeading
	if stage == StageAdopted {
		lead, heading = AdoptedLead, SpecHeading
	}
	if !strings.HasPrefix(rest, lead) {
		return nil, nil
	}
	rest = rest[len(lead):]
	empty := SHA256Hex("")
	if stage == StageProposed && whySHA == empty && specSHA == empty && strings.TrimRight(rest, "\n") == strings.TrimRight(PlaceholderLine, "\n") {
		w, s := "", ""
		return &w, &s
	}
	if !strings.HasPrefix(rest, "\n"+WhyHeading) {
		return nil, nil
	}
	rest = rest[len("\n"+WhyHeading):]
	for at := strings.Index(rest, heading); at >= 0; {
		w, s := rest[:at], rest[at+len(heading):]
		if SHA256Hex(w) == whySHA && (SHA256Hex(s) == specSHA || SHA256Hex(s+"\n") == specSHA) {
			if SHA256Hex(s) != specSHA {
				s += "\n" // GitHub may drop a final newline
			}
			return &w, &s
		}
		next := strings.Index(rest[at+1:], heading)
		if next < 0 {
			break
		}
		at += 1 + next
	}
	return nil, nil
}
