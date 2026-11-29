package factory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// DefaultClaimMinutes is how long a claim stays fresh when the project's settings give no
// factory.claim_minutes (skills/intent/scripts/claim.py DEFAULT_MINUTES).
const DefaultClaimMinutes = 90

// claimSkew: a claim time further ahead of now than this is not believed (claim.py SKEW).
const claimSkew = time.Minute

// Claim is a fresh claim on a cell's step (claim.json, written by whoever was handed the step: a
// Claude Code conversation running /mach <ticket>, a belt workflow run, a station that starts its
// own worker). It says only that a driver was handed the step and may be at work; the holder's
// token never leaves the observer.
type Claim struct {
	TicketID  string `json:"ticket_id"`
	Step      string `json:"step"`
	Since     string `json:"since"`
	RenewedAt string `json:"renewed_at"`
}

// FreshClaims lists the cells whose claim is fresh, by claim.py's rule: made at the cell's current
// stage, and made or renewed less than factory.claim_minutes ago. Read-only; anything unreadable
// counts as no claim.
func FreshClaims(root string, now time.Time) []Claim {
	minutes := claimMinutes(root)
	out := []Claim{}
	dirs, err := os.ReadDir(filepath.Join(root, ".factory", "worktrees"))
	if err != nil {
		return out
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		cellDir := filepath.Join(root, ".factory", "worktrees", d.Name())
		raw, _, err := readSmall(filepath.Join(cellDir, "claim.json"))
		if err != nil {
			continue
		}
		var claim struct {
			Step      string `json:"step"`
			Stage     string `json:"stage"`
			At        string `json:"at"`
			RenewedAt string `json:"renewed_at"`
		}
		if json.Unmarshal(raw, &claim) != nil || claim.Stage == "" {
			continue
		}
		cellRaw, _, err := readSmall(filepath.Join(cellDir, "cell.json"))
		var cell struct {
			Stage string `json:"stage"`
		}
		if err != nil || json.Unmarshal(cellRaw, &cell) != nil || cell.Stage != claim.Stage {
			continue
		}
		var since, last time.Time
		for _, s := range []string{claim.At, claim.RenewedAt} {
			t, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				continue
			}
			if since.IsZero() || t.Before(since) {
				since = t
			}
			if t.After(last) {
				last = t
			}
		}
		if last.IsZero() || last.After(now.Add(claimSkew)) || now.Sub(last) >= time.Duration(minutes)*time.Minute {
			continue
		}
		out = append(out, Claim{TicketID: d.Name(), Step: claim.Step, Since: since.UTC().Format(time.RFC3339), RenewedAt: last.UTC().Format(time.RFC3339)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TicketID < out[j].TicketID })
	return out
}

// claimMinutes is factory.claim_minutes from .factory/config.json, or the default.
func claimMinutes(root string) int {
	raw, _, err := readSmall(filepath.Join(root, ".factory", "config.json"))
	if err != nil {
		return DefaultClaimMinutes
	}
	var cfg struct {
		Factory struct {
			ClaimMinutes json.Number `json:"claim_minutes"`
		} `json:"factory"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return DefaultClaimMinutes
	}
	if n, err := cfg.Factory.ClaimMinutes.Int64(); err == nil && n >= 1 {
		return int(n)
	}
	return DefaultClaimMinutes
}
