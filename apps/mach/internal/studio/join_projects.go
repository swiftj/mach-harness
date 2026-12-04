package studio

import (
	"encoding/json/jsontext"
	"strconv"

	"mach/internal/cli"
	"mach/internal/studio/brief"
	"mach/internal/studio/product"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape"
)

// joinProjects is what moving a project runs of the other parts' whole commands, each with that part's own needs, and
// the needs from outside Product Studio. Everything else projects calls directly.
func joinProjects(n Needs, j *joined) projects.Needs {
	return projects.Needs{
		GitHub:         n.GitHub,
		Shipped:        n.Shipped,
		SharedSliceIDs: n.SharedSliceIDs,
		Ready: projects.ReadyNeeds{
			// 0.38.1: studio.mark_ready, `slice ready`'s act.
			MarkReady: func(c *cli.Call, app bool, sliceID string) (shape.Answer, error) {
				return shape.Open(c, j.shape, n.GitHub, app).MarkReady(c, sliceID)
			},
			// 0.38.1: studio.publish_principles.
			PublishPrinciples: func(c *cli.Call, app bool) error {
				m, err := product.Open(c.Project)
				if err != nil {
					return err
				}
				_, err = brief.PublishPrinciples(c, m, j.brief, app)
				return err
			},
			// 0.38.1: needs.cmd_publish.
			PublishNeeds: func(c *cli.Call, app bool) error {
				m, err := product.Open(c.Project)
				if err != nil {
					return err
				}
				_, err = brief.PublishNeeds(c, m, j.brief, app)
				return err
			},
		},
		Join: projects.JoinNeeds{
			// 0.38.1: studio.take_slice(str(number), [], pre, shipped_ok=True, ours_only=...), the listing already read.
			TakeSlice: func(c *cli.Call, app bool, issue int, found *shape.Found, oursOnly bool) (shape.Answer, error) {
				return shape.Open(c, j.shape, n.GitHub, app).TakeSlice(c, strconv.Itoa(issue), nil, found.Repository, found.Snapshot, true, oursOnly)
			},
			// 0.38.1: studio.refreshed(found, joined): the join already made stands for the refresh's own.
			Refresh: func(c *cli.Call, app bool, found *shape.Found, joined jsontext.Value) (shape.Answer, error) {
				needs := j.shape
				needs.Join = func(*cli.Call, *shape.Found, bool) (jsontext.Value, error) { return joined, nil }
				needs.AfterJoin = nil // project join says its own after the refresh (projects afterRefresh)
				return shape.Open(c, needs, n.GitHub, app).RefreshFound(c, found)
			},
			// 0.38.1: studio.renumber("epic"), shaping's renumbering.
			RenumberEpic: func(c *cli.Call, epicID string) (string, error) {
				done, err := shape.Open(c, j.shape, n.GitHub, false).Renumber(c, "epic", epicID)
				if err != nil {
					return "", err
				}
				moved, _ := done["renumbered"].(map[string]string)
				return moved["to"], nil
			},
		},
	}
}
