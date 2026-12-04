package studio

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"mach/internal/cli"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape"
)

// joinShape supplies shaping and handing off with what it calls above it (joining and bringing a project in,
// internal/studio/projects) and outside Product Studio (the shipped rules, the risk rule). The product memory and the
// brief side it calls directly; the brief side's own needs are handed on, since its checks reach through them.
func joinShape(n Needs, j *joined) shape.Needs {
	return shape.Needs{
		Brief: j.brief,
		Join: func(c *cli.Call, found *shape.Found, app bool) (jsontext.Value, error) {
			return projects.JoinFoundWith(c, j.projects, found, app)
		},
		AfterJoin: func(c *cli.Call, joined jsontext.Value, refreshed shape.Answer, app bool) (jsontext.Value, error) {
			return projects.AfterRefresh(c, n.GitHub, joined, refreshed, app)
		},
		BeforeReady:     projects.BeforeReady,
		SetAside:        projects.SetSliceAside,
		ReservedNumbers: projects.ReservedNumbers,
		RenamedHere:     projects.RenamedHere,
		RowsOnReopen: func(project, sliceID string) ([]string, jsontext.Value, error) {
			rows, err := projects.RowsOnReopen(project, sliceID)
			if err != nil || len(rows) == 0 {
				return nil, nil, err
			}
			principles := make([]string, len(rows))
			for i, r := range rows {
				principles[i] = r.Principle
			}
			data, err := json.Marshal(rows)
			return principles, data, err
		},
		Shipped: n.Shipped,
		RiskFor: n.RiskFor,
	}
}
