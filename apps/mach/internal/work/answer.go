package work

import (
	"encoding/json/v2"
	"strings"

	"mach/internal/store"
)

// Answer is what an intent command says back: its fields for a program (--json), and its words for a person. The
// intent station's answers are many and each is read by an agent through its fields, so they are kept as one shape.
type Answer struct {
	Fields map[string]any
	Say    []string // lines for a person; the answer's "next" or "now" when there are none
}

// MarshalJSON is the answer's fields.
func (a *Answer) MarshalJSON() ([]byte, error) {
	if a.Fields == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(a.Fields, json.Deterministic(true))
}

// Words is the answer for a person.
func (a *Answer) Words() string {
	lines := append([]string{}, a.Say...)
	for _, key := range []string{"now", "next"} {
		if s, ok := a.Fields[key].(string); ok && s != "" {
			lines = append(lines, s)
		}
	}
	if len(lines) == 0 {
		if s, ok := a.Fields["status"].(string); ok {
			return s
		}
		data, _ := store.Marshal(a.Fields)
		return strings.TrimSpace(string(data))
	}
	return strings.Join(lines, "\n")
}

func answer(fields map[string]any, say ...string) *Answer { return &Answer{Fields: fields, Say: say} }

// asMap is a record as a map of its JSON fields, for an answer that adds to it.
func asMap(v any) map[string]any {
	data, err := store.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	m := map[string]any{}
	if store.Unmarshal(data, &m) != nil {
		return map[string]any{}
	}
	return m
}
