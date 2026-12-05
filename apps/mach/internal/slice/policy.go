package slice

import "mach/internal/policies"

// checkPolicies is the spec's answer to each policy pack. The section's grammar and check are the policies package's;
// rows are always checked on their own, and with the packs every active pack that applies is answered. The rows are
// returned only when the spec has the section, so other specs export exactly as before.
func checkPolicies(text string, packs *policies.Packs, ready bool, r *report) *[]policies.Answer {
	answers := policies.ParseSection(text)
	for _, p := range policies.CheckSection(answers, packs, policies.SpecWords(text), ready) {
		if p.Severity == "error" {
			r.error(p.Line, p.Code, p.Message)
		} else {
			r.warning(p.Line, p.Code, p.Message)
		}
	}
	if !answers.Present() {
		return nil
	}
	rows := answers.Export()
	return &rows
}
