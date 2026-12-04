// Package joined is where the areas of mach written apart meet: it builds each station's Needs from the real packages,
// the one place that knows which package answers which need. The command tree takes its Needs from here; each
// station's own tests give stand-ins instead.
//
// Needs that belong to the Factory (skills/run/scripts in 0.38.1), which this program does not have yet, stay nil, so
// the station refuses under work.NotJoined naming the Factory, or goes on without as 0.38.1 did when the helper could
// not be loaded. For the intent station that is ShippedRules (the Factory's current-behaviour view).
package joined

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"time"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/gitx"
	"mach/internal/issues"
	"mach/internal/issues/rules"
	"mach/internal/policies"
	"mach/internal/refusal"
	"mach/internal/slice"
	"mach/internal/station/build"
	"mach/internal/station/merge"
	"mach/internal/work"
	"mach/internal/workspace"
)

// Intent is the intent station's needs, joined to the real packages. tickets is the ticket station the program runs
// (its commands are `mach ticket`); the intent station files and changes tickets through it.
func Intent(tickets *issues.Station) work.Needs {
	return work.Needs{
		CheckSpec: CheckSpec,
		CreateCheckout: func(ctx context.Context, project, repo, branch string, now time.Time) (workspace.Made, error) {
			return workspace.CreateCheckout(ctx, project, repo, branch, "", now) // a new branch starts at the project's HEAD
		},
		Settle:        workspace.Settle,
		RiskFor:       tickets.RiskFor,
		Principles:    func(c *cli.Call) work.PublishedPrinciples { return Principles(c, tickets) },
		PolicyListing: PolicyListing,
		ADR: work.ADRNeeds{
			View: func(ctx context.Context, project string, t adr.Ticket) (adr.View, error) {
				cfg, err := settings(project)
				if err != nil {
					return adr.View{}, err
				}
				return adr.TicketView(ctx, project, cfg.ADR, t, "")
			},
			BaselineStop: func(ctx context.Context, project string, labels []string) (*adr.Stop, error) {
				cfg, err := settings(project)
				if err != nil {
					return nil, err
				}
				return adr.BaselineStop(ctx, project, cfg.ADR, labels)
			},
			MainListing: func(ctx context.Context, project string) (adr.Listing, error) {
				cfg, err := settings(project)
				if err != nil {
					return adr.Listing{}, err
				}
				return adr.MainListing(ctx, project, cfg.ADR, "")
			},
			NextNumber: func(ctx context.Context, project string) (int, error) {
				cfg, err := settings(project)
				if err != nil {
					return 0, err
				}
				return adr.NextNumber(ctx, project, cfg.ADR)
			},
		},
		Tracker:      tickets.OpenCall,
		ParsePlan:    build.ParsePlan,
		LanePlan:     build.LanePlan,
		VoidApproval: merge.VoidApproval,
	}
}

// settings is the project's settings; settings that cannot be read are refused, as the intent station refuses them.
func settings(project string) (*config.Config, error) {
	cfg, err := config.Load(project)
	if err != nil {
		return nil, refusal.Newf("config-unreadable", "The project's settings cannot be read: %v", err).Then("Fix .factory/config.json, then run this again.")
	}
	return cfg, nil
}

// CheckSpec is the spec validator: slice.Analyze, with the spec's model as the JSON spec.json is written from.
func CheckSpec(_ context.Context, in work.SpecInput) ([]work.Finding, jsontext.Value, error) {
	findings, model := slice.Analyze(in.Text, in.Name, slice.Options{Others: in.Others, Ready: in.Ready, Principles: in.Principles,
		Shipped: in.Shipped, Policies: in.Packs})
	data, err := json.Marshal(model, json.Deterministic(true))
	if err != nil {
		return nil, nil, fmt.Errorf("writing the spec's model: %w", err)
	}
	return findings, data, nil
}

// PolicyListing is the project's policy packs at its HEAD, as the settings place them.
func PolicyListing(ctx context.Context, project string) (policies.Listing, error) {
	cfg, err := settings(project)
	if err != nil {
		return policies.Listing{}, err
	}
	return policies.Read(ctx, project, cfg.Policies, "")
}

// FolderPrinciples is the ready folder's principles file in the project's own folder.
const FolderPrinciples = "product/ready/PRINCIPLES/principles.json"

// Principles is the project's published product principles, verified (0.38.1 cell.py published_principles): first
// from the project's GitHub issue through the ticket station, else from the ready folder committed in the project's
// own folder, read from Git at HEAD. It only reads. More than one open project issue is never read as "no
// principles": Several names them, and grooming stops.
func Principles(c *cli.Call, tickets *issues.Station) work.PublishedPrinciples {
	found := work.PublishedPrinciples{Tried: []string{}}
	if tracker, err := tickets.Open(c, c.Project, c.Env, c.Now, "github"); err != nil {
		found.Tried = append(found.Tried, "GitHub: the ticket station could not read it.")
	} else {
		check := tracker.PrinciplesCheck(0)
		d := check.Decision
		switch {
		case d.State == "accepted":
			repository := check.Repository
			by := d.ApprovedBy
			return work.PublishedPrinciples{Source: "github", Issue: check.Number, Repository: &repository, Revision: d.Revision, SHA256: d.SHA256,
				ApprovedBy: &by, Principles: d.Principles, Tried: found.Tried}
		case len(d.ProjectIssues) > 1:
			found.Several = d.ProjectIssues
			return found
		case d.Reason != "":
			found.Tried = append(found.Tried, "GitHub: "+d.Reason)
		case check.Failure != nil:
			found.Tried = append(found.Tried, fmt.Sprintf("GitHub: could not be read (%s).", check.Failure.KindOf()))
		default:
			found.Tried = append(found.Tried, "GitHub: the ticket station could not read it.")
		}
	}
	repo := gitx.At(c.Project)
	shown := ""
	ok := false
	if repo.Head(c) != "" {
		if res, err := repo.Run(c, "show", "HEAD:"+FolderPrinciples); err == nil && res.OK() {
			shown, ok = res.Stdout, true
		}
	}
	if !ok {
		found.Tried = append(found.Tried, "Folder: "+FolderPrinciples+" is not committed in the project's own folder.")
		return found
	}
	checked := rules.PrinciplesFolderCheck(jsontext.Value(shown))
	if checked.State == "accepted" {
		return work.PublishedPrinciples{Source: "folder", Revision: checked.Revision, SHA256: checked.SHA256, Principles: checked.Principles, Tried: found.Tried}
	}
	found.Tried = append(found.Tried, "Folder: "+checked.Reason)
	return found
}
