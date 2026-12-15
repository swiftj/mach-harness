package joined

import (
	"context"
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/factory/decide"
	"mach/internal/factory/decide/explain"
	"mach/internal/factory/doctor"
	"mach/internal/factory/pickup"
	"mach/internal/factory/supervise/policy"
	"mach/internal/station/cleanup"
	"mach/internal/store"
	"mach/internal/work"
)

// decideNeeds is decide's needs, joined. Machine and GH keep their defaults (this machine, gh on PATH): a test gives its
// own.
func (f *Factory) decideNeeds() decide.Needs {
	n := decide.Needs{Version: f.opts.Version, Machine: f.opts.Notify}
	if f.opts.Tree != nil {
		n.Station = decide.InTree(f.opts.Tree)
	}
	n.NextStep = func(c *cli.Call, ticket string) (explain.Step, error) {
		var step explain.Step
		found, err := f.Belt.Next(c, ticket, false)
		if err != nil {
			return step, err
		}
		data, err := store.Marshal(found) // explain.Step is the belt's answer under 0.38.1's names; the rest is kept in Rest
		if err != nil {
			return step, err
		}
		return step, store.Unmarshal(data, &step)
	}
	n.Resolve = f.Belt.Resolve
	n.HeldBy = f.Belt.HeldByWorker
	n.FactoryRun = f.Belt.FactoryRun
	n.TakeOver = func(c *cli.Call, ticket, _, _ string, toFactory bool) (*decide.TookOver, error) {
		took, err := f.Belt.TakeOver(c, ticket)
		if err != nil {
			return nil, err
		}
		if took.Taken && toFactory { // the person said the Factory carries it on: the ticket is the supervisor's again
			if s, err := f.supervisor(c); err == nil {
				s.GiveToSupervisor([]string{ticket}) // carry-on says where the ticket goes; the take-over stands either way
			}
		}
		return &decide.TookOver{Taken: took.Taken, Step: took.Step, Since: took.Since, FactoryRun: took.FactoryRun, Other: took.Other, Said: took.Said}, nil
	}
	n.CarryOn = func(c *cli.Call, ticket string, start bool) (*decide.Going, error) {
		s, err := f.supervisor(c)
		if err != nil {
			return nil, err
		}
		done := s.CarryOn([]string{ticket}, start, "decide")
		going := &decide.Going{Supervisor: done.Supervisor, Pid: done.Pid, WhyNot: done.WhyNot, Given: done.Given}
		if done.Lifetime != "" {
			going.Lifetime = &done.Lifetime
		}
		for _, ng := range done.NotGiven {
			going.NotGiven = append(going.NotGiven, decide.NotGiven{TicketID: ng.TicketID, Why: ng.Why})
		}
		if done.AlreadyRunning != nil {
			if raw, err := store.Marshal(done.AlreadyRunning); err == nil {
				going.AlreadyRunning = jsontext.Value(raw)
			}
		}
		return going, nil
	}
	n.ReleaseHold = func(c *cli.Call, ticket string, announce bool) (bool, error) {
		s, err := f.supervisor(c)
		if err != nil {
			return false, err
		}
		return s.ReleaseHold(ticket, announce)
	}
	n.RecordAnswers = func(c *cli.Call, ticket string, entry decide.AnswersEntry) error {
		line, err := f.line(c)
		if err != nil {
			return err
		}
		return line.RecordAnswers(ticket, entry)
	}
	n.AskProduct = func(c *cli.Call, ticket string) (*decide.Asked, error) {
		line, err := f.line(c)
		if err != nil {
			return nil, err
		}
		asked, err := line.AskProduct(ticket)
		if err != nil || asked == nil {
			return nil, err
		}
		return &decide.Asked{Posted: asked.Posted, Issue: asked.Issue, Repository: valueOf(asked.Repository), Problem: valueOf(asked.Problem)}, nil
	}
	n.TellAmendments = func(c *cli.Call, ticket string) (jsontext.Value, error) {
		line, err := f.line(c)
		if err != nil {
			return nil, err
		}
		raw, err := store.Marshal(line.TellAmendments(nil, ticket))
		return jsontext.Value(raw), err
	}
	n.LiftInterrupted = func(c *cli.Call, ticket, by string) error {
		_, err := pickup.CarryOn(c.Project, ticket, by, c.Now())
		return err
	}
	n.FactoryOn = func(project string) bool {
		// A notification's question, asked where no command's context reaches (notify.Machine); reading the policy only
		// asks Git whether the file is tracked.
		return policy.Read(context.Background(), f.System.Policy, project).Running()
	}
	n.DoctorChecks = func(c *cli.Call) ([][2]string, error) {
		report := doctor.Diagnose(c, doctor.Input{Project: c.Project, Env: c.Env, Environ: c.Environ, Now: c.Now}, f.Doctor, doctor.Options{})
		rows := make([][2]string, 0, len(report.Checks))
		for _, row := range report.Checks {
			rows = append(rows, [2]string{row.ID, row.Status})
		}
		return rows, nil
	}
	n.Landed = func(project string, limit int) []decide.LandedTicket {
		var out []decide.LandedTicket
		for _, k := range cleanup.Landed(project, limit) {
			out = append(out, decide.LandedTicket{TicketID: k.TicketID, At: k.ClosedAt})
		}
		return out
	}
	n.RulesChanged = func(c *cli.Call, ticket string) []string {
		t, err := work.At(c.Project, ticket, work.EnvOf(c))
		if err != nil {
			return nil
		}
		cell, err := t.Cell()
		if err != nil {
			return nil
		}
		return work.RulesChanged(c, Intent(f.tickets), t, cell, nil)
	}
	return n
}
