package brief

import (
	"mach/internal/cli"
	"mach/internal/docread"
	"mach/internal/refusal"
	"mach/internal/store"
	"mach/internal/studio/product"
)

// What moving a project (internal/studio/projects) calls of the brief side.

// PublishNeeds is `need publish`'s act: the technical needs saved where the engineers read them, the project's GitHub
// issue or the ready folder. The ready step of bringing in a project calls it.
func PublishNeeds(c *cli.Call, m *product.Memory, n Needs, app bool) (Answer, error) {
	out, err := cmdNeedPublish(&env{c: c, m: m, n: n, app: app})
	if err != nil {
		return nil, err
	}
	return out.(Answer), nil
}

// ReadDocument is an imported PRD's or design's document checked as importing it checks it, and what Studio records of
// it: its line count and sections. problem says why it cannot be used, "" when it can. noun names the document ("a
// PRD", "a design"). 0.38.1: prd.check_document, prd.document_lines and prd.sections_of.
func ReadDocument(raw []byte, suffix, noun string) (lineCount int, sections []Section, problem string) {
	if _, _, err := checkDocument(raw, suffix, noun); err != nil {
		if r, ok := refusal.As(err); ok {
			return 0, nil, r.Message
		}
		return 0, nil, err.Error()
	}
	lines := docread.LinesOf(raw)
	return len(lines), docread.Sections(lines), ""
}

// CheckMapRecord is a map's epics and slices (each slice's cites as "a-b" ranges) checked as recording a map checks
// them, against a document of lineCount lines; for an idea's map (idea true) each slice also names the brief's
// outcomes it carries. References to epics and slices outside the map are taken as known: they are checked against
// the rest later. The problems; none when it is well formed. 0.38.1: project_import's call of prd.check_map.
func CheckMapRecord(epics, slices []any, lineCount int, idea bool) []string {
	var epicsHere, slicesHere []string
	for _, raw := range slices {
		item, _ := raw.(map[string]any)
		if e, ok := item["epic"].(string); ok && epicIDLike(e) {
			epicsHere = append(epicsHere, e)
		}
		deps, _ := item["depends_on"].([]any)
		for _, d := range deps {
			if s, ok := d.(string); ok && sliceIDLike(s) {
				slicesHere = append(slicesHere, s)
			}
		}
	}
	if epics == nil {
		epics = []any{}
	}
	raw := map[string]any{"epics": epics, "slices": slices}
	if !idea {
		_, problems := CheckMap(raw, lineCount, epicsHere, slicesHere, "the PRD", nil, nil)
		return problems
	}
	_, problems := CheckMap(raw, lineCount, epicsHere, slicesHere, "the brief", []string{"outcomes"},
		func(item map[string]any, key string, problems *[]string) store.Rest {
			given, ok := item["outcomes"].([]any)
			seen := map[string]bool{}
			good := ok && len(given) > 0 && len(given) <= 50
			for _, o := range given {
				s, isText := o.(string)
				if !isText || !outcomeIDLike(s) || seen[s] {
					good = false
				}
				seen[s] = true
			}
			if !good {
				*problems = append(*problems, "slice "+key+": its outcomes are not the brief's outcomes")
			}
			return nil
		})
	return problems
}

func epicIDLike(s string) bool    { return product.EpicRE.MatchString(s) }
func sliceIDLike(s string) bool   { return product.SliceRE.MatchString(s) }
func outcomeIDLike(s string) bool { return product.OutcomeRE.MatchString(s) }
