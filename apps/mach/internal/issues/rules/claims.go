package rules

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The claim on a slice's issue. Just before a Factory opens a ticket for a slice from an issue, it posts a claim
// comment in a fixed template: the slice, its revision, and a token derived from a random value only that Factory
// holds (.factory/local/factory.json), so two machines signed in as one account are still two Factories. It reads the
// comments again and goes on only if its claim is the earliest that counts for that revision, by GitHub's own comment
// order. A claim counts while it is exactly the template, unedited, written by a person whose role on the repository
// is triage or above. A Factory that loses edits its own claim into the withdrawn form; an edited claim never counts
// again, so withdrawing is final. GitHub offers no atomic test-and-set on an issue: this is the strongest rule
// available without a server.

var (
	claimTokenRE     = regexp.MustCompile(`\A[0-9a-f]{16}\z`)
	ClaimRE          = regexp.MustCompile(`<!-- mach:claim v1 slice=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) factory=([0-9a-f]{16})(?: takeover=yes)? -->`)
	ClaimWithdrawnRE = regexp.MustCompile(`<!-- mach:claim-withdrawn v1 slice=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) factory=([0-9a-f]{16}) -->`)
	aliveRE          = regexp.MustCompile(`<!-- mach:alive v1 slice=(SLICE-[0-9]{3,}) revision=([0-9]{1,6}) factory=([0-9a-f]{16}) moved=([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z) -->`)
	// AliveTimeRE is a UTC time as a sign of life names it.
	AliveTimeRE  = regexp.MustCompile(`\A[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]Z\z`)
	factoryValue = regexp.MustCompile(`\A[0-9a-f]{32}\z`)
	claimTimeRE  = regexp.MustCompile(`\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}`)
)

// ClaimWithdrawnWhy are the reasons a claim is withdrawn, by name.
var ClaimWithdrawnWhy = map[string]string{"lost": "Another Factory claimed it first.", "stopped": "Its work there was stopped."}

// IsClaimToken reports whether s is a claim's token: 16 hexadecimal characters.
func IsClaimToken(s string) bool { return claimTokenRE.MatchString(s) }

// ClaimToken is the token a Factory's claims on one slice carry: from its private random value, so nobody can write a
// claim this Factory takes as its own, and one per slice, so a claim on one slice says nothing about another.
func ClaimToken(secret, sliceID string) (string, error) {
	if !factoryValue.MatchString(secret) || !SliceIDRE.MatchString(sliceID) {
		return "", errors.New("a claim token needs the Factory's value and a slice ID")
	}
	return SHA256Hex(secret + "\nmach:claim\n" + sliceID)[:16], nil
}

func claimArgs(sliceID string, revision int, token string) error {
	if !SliceIDRE.MatchString(sliceID) || revision < 1 || revision > 999999 || !IsClaimToken(token) {
		return errors.New("a claim names a slice, its revision and the Factory's token")
	}
	return nil
}

// ClaimComment is a claim, or a take-over: a claim made on a person's explicit word, after which every earlier claim
// on the slice no longer holds.
func ClaimComment(sliceID string, revision int, token string, takeover bool) (string, error) {
	if err := claimArgs(sliceID, revision, token); err != nil {
		return "", err
	}
	rev := itoa(revision)
	if takeover {
		return "The MACH Factory is taking over " + sliceID + " revision " + rev + ", on a person's word: the earlier claim on it no longer holds. " +
			"Another MACH Factory that reads this leaves the slice alone.\n\n" +
			"<!-- mach:claim v1 slice=" + sliceID + " revision=" + rev + " factory=" + token + " takeover=yes -->", nil
	}
	return "The MACH Factory is taking " + sliceID + " revision " + rev + " to build it. Another MACH Factory that reads this claim leaves the slice alone.\n\n" +
		"<!-- mach:claim v1 slice=" + sliceID + " revision=" + rev + " factory=" + token + " -->", nil
}

// ClaimWithdrawnComment is a claim edited into its withdrawn form.
func ClaimWithdrawnComment(sliceID string, revision int, token, why string) (string, error) {
	if err := claimArgs(sliceID, revision, token); err != nil {
		return "", err
	}
	reason, ok := ClaimWithdrawnWhy[why]
	if !ok {
		return "", errors.New("a claim is withdrawn because it was lost or stopped")
	}
	rev := itoa(revision)
	return "Withdrawn: this MACH Factory is not building " + sliceID + " revision " + rev + ". " + reason + "\n\n" +
		"<!-- mach:claim-withdrawn v1 slice=" + sliceID + " revision=" + rev + " factory=" + token + " -->", nil
}

// AliveComment is the sign of life a Factory posts on a slice issue it holds, so a slow build keeps its claim: one
// sentence for a person, and the hidden marker. It names only when the work last moved, read on that machine.
func AliveComment(sliceID string, revision int, token, movedAt string) (string, error) {
	if err := claimArgs(sliceID, revision, token); err != nil {
		return "", err
	}
	if !AliveTimeRE.MatchString(movedAt) {
		return "", errors.New("a sign of life names when the work last moved, as a UTC time (YYYY-MM-DDTHH:MM:SSZ)")
	}
	rev := itoa(revision)
	return "The MACH Factory that claimed " + sliceID + " revision " + rev + " is still building it: its work last moved at " + ClaimTime(movedAt) + ".\n\n" +
		"<!-- mach:alive v1 slice=" + sliceID + " revision=" + rev + " factory=" + token + " moved=" + movedAt + " -->", nil
}

// aliveSigns is (when the work moved, as activity; when the sign was posted) for every sign of life after the claim
// at index that counts: exactly the template, unedited, by the claim's account, with its token.
func aliveSigns(comments []Comment, index int, login, sliceID string, revision int, token string) [][2]string {
	var found [][2]string
	for _, c := range comments[index+1:] {
		m := aliveRE.FindStringSubmatch(c.Body)
		if m == nil || m[1] != sliceID || m[2] != itoa(revision) || m[3] != token {
			continue
		}
		if c.Login != login || c.App || c.Type != "User" || !Unedited(c) {
			continue
		}
		if want, err := AliveComment(sliceID, revision, token, m[4]); err != nil || c.Body != want {
			continue
		}
		if c.CreatedAt == "" {
			continue
		}
		found = append(found, [2]string{min(m[4], c.CreatedAt), c.CreatedAt}) // a stated time later than the post counts only up to the post
	}
	return found
}

// Claim is a claim comment that can count.
type Claim struct {
	SliceID  string `json:"slice_id"`
	Revision int    `json:"revision"`
	Token    string `json:"token"`
	Login    string `json:"login"`
	At       string `json:"at"`
	// ActiveAt is its Factory's last activity on the issue: the claim, a later MACH status comment by its account, or a
	// later sign of life of this claim (at the time it says the work moved).
	ActiveAt      string `json:"active_at"`
	Takeover      bool   `json:"takeover"`
	AlivePostedAt string `json:"alive_posted_at"`
	CommentID     *int64 `json:"comment_id"`
	Index         int    `json:"index"`
}

// Claims are the claim comments that can count, in GitHub's order (by comment ID; the order listed when an ID is
// missing): exactly the template, unedited, written by a person. Whether each author's role counts is for the caller.
func Claims(comments []Comment) []Claim {
	var found []Claim
	for index, c := range comments {
		m := ClaimRE.FindStringSubmatch(c.Body)
		if m == nil {
			continue
		}
		sliceID, token := m[1], m[3]
		revision, _ := strconv.Atoi(m[2])
		takeoverBody, _ := ClaimComment(sliceID, revision, token, true)
		plainBody, _ := ClaimComment(sliceID, revision, token, false)
		takeover := c.Body == takeoverBody
		if c.Body != plainBody && !takeover || !Unedited(c) {
			continue
		}
		login := c.Login
		if c.App || c.Type != "User" || !IsLogin(login) || strings.EqualFold(login, Ghost) || strings.HasSuffix(login, "[bot]") || c.ID == nil {
			continue
		}
		active := c.CreatedAt
		for _, other := range comments[index:] {
			if other.Login == login && other.CreatedAt != "" && HasStatusMarker(other.Body) {
				active = max(active, other.CreatedAt)
			}
		}
		posted := ""
		for _, sign := range aliveSigns(comments, index, login, sliceID, revision, token) {
			active = max(active, sign[0])
			posted = max(posted, sign[1])
		}
		found = append(found, Claim{SliceID: sliceID, Revision: revision, Token: token, Login: login, At: c.CreatedAt, ActiveAt: active,
			Takeover: takeover, AlivePostedAt: posted, CommentID: c.CommentID, Index: index})
	}
	all := true
	for _, c := range found {
		all = all && c.CommentID != nil
	}
	if all {
		sort.SliceStable(found, func(i, j int) bool { return *found[i].CommentID < *found[j].CommentID })
	}
	return found
}

// ClaimHolder is the claim that holds this slice revision, or nil when it is free. Only claims at or after the
// latest take-over count. Of those: the earliest counting claim for exactly this revision; failing that, while the
// issue carries mach:building, the earliest counting claim on another revision (that Factory is building it). A claim
// whose last activity (or branchActiveAt, the slice branch's last commit on GitHub) is before staleBefore is stale and
// holds nothing, except the asking Factory's own claim (ownToken) to itself. counts says whether an author's role
// counts; its error (GitHub did not answer) ends the judgement. Times are GitHub's ISO times, compared as text.
func ClaimHolder(found []Claim, sliceID string, revision int, building bool, counts func(login string) (bool, error),
	staleBefore, branchActiveAt, ownToken string) (*Claim, error) {
	var mine []Claim
	for _, c := range found {
		if c.SliceID != sliceID {
			continue
		}
		ok, err := counts(c.Login)
		if err != nil {
			return nil, err
		}
		if ok {
			mine = append(mine, c)
		}
	}
	for i := len(mine) - 1; i >= 0; i-- {
		if mine[i].Takeover {
			mine = mine[i:]
			break
		}
	}
	var live []Claim
	for _, c := range mine {
		if ownToken != "" && c.Token == ownToken || staleBefore == "" || max(c.ActiveAt, branchActiveAt) >= staleBefore {
			live = append(live, c)
		}
	}
	for _, c := range live {
		if c.Revision == revision {
			c := c
			return &c, nil
		}
	}
	if building {
		for _, c := range live {
			if c.Revision != revision {
				c := c
				return &c, nil
			}
		}
	}
	return nil, nil
}

// ClaimIsStale reports whether a claim's last activity is before staleBefore.
func ClaimIsStale(c Claim, staleBefore, branchActiveAt string) bool {
	return staleBefore != "" && max(c.ActiveAt, branchActiveAt) < staleBefore
}

// ClaimTime is a claim's time as a person reads it: 2026-11-17 14:02 UTC.
func ClaimTime(at string) string {
	if claimTimeRE.MatchString(at) {
		return at[:10] + " " + at[11:16] + " UTC"
	}
	return "an unknown time"
}
