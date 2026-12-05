package report

import (
	"slices"

	"mach/internal/station/build/core"
	"mach/internal/store"
)

// ADRs is, for verification and review, the ADRs in force for this build (the digest of the text the plan was made
// under), every exception a person recorded, this ticket's own proposals, and the ADRs accepted on the branch.
type ADRs struct {
	InForce          []ADRInForce    `json:"in_force"`
	Exceptions       []ADRException  `json:"exceptions"`
	Proposed         []ADRProposal   `json:"proposed"`
	AcceptedOnBranch []ADRAcceptance `json:"accepted_on_branch"`
	Rest             store.Rest      `json:"-"`
}

// ADRInForce is one ADR the plan was made under that applies to it.
type ADRInForce struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Digest string     `json:"digest"`
	Origin *string    `json:"origin"`
	Rest   store.Rest `json:"-"`
}

// ADRException is a person's exception to an ADR for this ticket.
type ADRException struct {
	ADR    string     `json:"adr"`
	By     string     `json:"by"`
	Reason string     `json:"reason"`
	At     string     `json:"at"`
	Rest   store.Rest `json:"-"`
}

// ADRProposal is an ADR this ticket proposed.
type ADRProposal struct {
	ID    string     `json:"id"`
	File  string     `json:"file"`
	Title string     `json:"title"`
	Rest  store.Rest `json:"-"`
}

// ADRAcceptance is an ADR a person accepted on the ticket's branch.
type ADRAcceptance struct {
	ID   string     `json:"id"`
	By   string     `json:"by"`
	At   string     `json:"at"`
	Rest store.Rest `json:"-"`
}

// ADRsReport is the report's ADRs, from cell.json's record of what the plan was made under. 0.38.1: build.py
// adrs_report.
func ADRsReport(b *core.Build) ADRs {
	out := ADRs{InForce: []ADRInForce{}, Exceptions: []ADRException{}, Proposed: []ADRProposal{}, AcceptedOnBranch: []ADRAcceptance{}}
	if planned := b.Info.ADRs; planned != nil {
		for _, item := range planned.PlannedUnder {
			if !slices.Contains(planned.Applied, item.ID) && item.Origin != "ticket" {
				continue
			}
			entry := ADRInForce{ID: item.ID, Title: item.Title, Digest: item.Digest}
			if item.Origin != "" {
				origin := item.Origin
				entry.Origin = &origin
			}
			out.InForce = append(out.InForce, entry)
		}
		for _, item := range planned.Proposed {
			out.Proposed = append(out.Proposed, ADRProposal{ID: item.ID, File: item.File, Title: item.Title})
		}
	}
	for _, e := range b.Info.ADRExceptions {
		out.Exceptions = append(out.Exceptions, ADRException{ADR: e.ADR, By: e.By, Reason: e.Reason, At: e.At})
	}
	for _, a := range b.Info.ADRAcceptances {
		out.AcceptedOnBranch = append(out.AcceptedOnBranch, ADRAcceptance{ID: a.ID, By: a.By, At: a.At})
	}
	return out
}
