package product

import (
	"encoding/json/jsontext"

	"mach/internal/store"
)

// CheckRecord is the problems of one record against the form Product Studio writes, as the structural check finds
// them, each "location: problem"; none when it is in form. kind is "project", "epic" or "slice" (the record's shape),
// or "principles" or "needs" (the whole file, naming projectID, and its items as the issue rules check them). Bringing
// a project in checks each record an archive holds with it before anything is written. 0.38.1: product._shape,
// product._principles and product._needs, with issue_rules.principle_problems, need_problems and needs_none_problems.
func CheckRecord(kind string, record jsontext.Value, projectID string) []string {
	o, ok := asObj(record)
	if !ok {
		return []string{kind + ": expected JSON object"}
	}
	c := &checker{}
	switch kind {
	case "principles":
		checkPrinciples(o, &projectID, c)
		if len(c.errors) > 0 {
			return c.errors
		}
		var p Principles
		if err := store.Unmarshal(record, &p); err != nil {
			return []string{"product/principles.json: not in the form Product Studio writes"}
		}
		return principleProblems(p.Principles)
	case "needs":
		checkNeeds(o, &projectID, c)
		if len(c.errors) > 0 {
			return c.errors
		}
		var n Needs
		if err := store.Unmarshal(record, &n); err != nil {
			return []string{"product/needs.json: not in the form Product Studio writes"}
		}
		return needProblems(n.Needs, n.None)
	default:
		checkShape(kind, o, kind, c)
	}
	return c.errors
}
