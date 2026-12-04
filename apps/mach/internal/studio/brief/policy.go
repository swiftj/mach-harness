package brief

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"strings"

	"mach/internal/adr"
	"mach/internal/cli"
	"mach/internal/policies"
	"mach/internal/refusal"
	"mach/internal/studio/product"
	"mach/internal/work"
)

// The organisation's policy packs (M14 A), as Product Studio reads them: listed, and an owner's acceptance of one open
// concern recorded in a slice's spec. Packs are changed by an engineer's pull request, never here.

// CodeUnattended refuses an acceptance inside a supervised Factory execution: nobody is there to decide.
const CodeUnattended = "unattended"

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

func cmdPolicyList(e *env) (any, error) {
	found := e.policyListing()
	flags := map[string]Answer{}
	for _, s := range e.m.Slices() {
		spec, err := e.m.SpecOf(s.SliceID)
		if err != nil || spec == "" {
			continue
		}
		data, err := os.ReadFile(spec)
		if err != nil {
			continue
		}
		if changed := policies.Drift(strings.TrimPrefix(string(data), "\ufeff"), found); len(changed) > 0 {
			flags[s.SliceID] = Answer{"changes": changed, "note": policies.DriftText(changed)}
		}
	}
	packs := []any{}
	for _, p := range found.Packs {
		data, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		var pack map[string]jsontext.Value
		if err := json.Unmarshal(data, &pack); err != nil {
			return nil, err
		}
		var statements []Answer
		for _, s := range p.Statements {
			statements = append(statements, Answer{"id": s.ID, "text": adr.Bounded(s.Text, policies.StatementLimit)})
		}
		out := Answer{}
		for k, v := range pack {
			out[k] = v
		}
		out["statements"] = statements
		out["owner_handle"] = p.OwnerHandle // null when the owner names no handle, as 0.38.1 listed it (policies.py public)
		packs = append(packs, out)
	}
	return Answer{"reads_only": true, "dir": found.Dir, "commit": found.Commit, "packs": packs, "problems": found.Problems,
		"slices_answered_under_older": flags, "factory_authorized": false,
		"note": "Packs are the organisation's policies, changed by an engineer's pull request. A pack changed later binds slices marked ready " +
			"afterwards; slices already answered are flagged, never reopened."}, nil
}

func cmdPolicyAccept(e *env) (any, error) {
	if e.c.Env(work.ExecutionEnv) != "" {
		return nil, refusal.New(CodeUnattended, policies.Unattended)
	}
	if !e.o.By.set || !e.o.Reason.set {
		return nil, cli.Usagef("policy accept takes --by and --reason")
	}
	if err := e.prepare(); err != nil {
		return nil, err
	}
	id, statement := e.c.Arg(0), e.c.Arg(1)
	if _, err := e.m.EditableSlice(id); err != nil {
		return nil, err
	}
	spec, err := e.m.SpecOf(id)
	if err != nil {
		return nil, err
	}
	if spec == "" {
		return nil, refusal.Newf("no-spec", "%s has no spec yet, so it has no concern to accept.", id)
	}
	allowed, err := policies.AcceptBy(e.config().Policies)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(spec)
	if err != nil {
		return nil, err
	}
	text, check, err := policies.Accept(strings.TrimPrefix(string(data), "\ufeff"), statement, e.o.By.v, e.o.Reason.v, e.c.Now(), allowed)
	if err != nil {
		if r, ok := refusal.As(err); ok && e.app {
			r.Message = appFinding(r.Message)
		}
		return nil, err
	}
	if err := product.WriteText(spec, text); err != nil {
		return nil, err
	}
	open := []string{}
	for _, c := range policies.OpenConcerns(text) {
		open = append(open, c.StatementID)
	}
	return Answer{"accepted": statement, "slice_id": id, "by": strings.Join(strings.Fields(e.o.By.v), " "), "owner_check": check,
		"owner_check_note": policies.AcceptGuard, "open_left": open, "factory_authorized": false,
		"note": "The spec now records the owner's decision in their words. The slice can be marked ready once no concern and no question is open."}, nil
}
