package studio

import (
	"mach/internal/studio/brief"
	"mach/internal/studio/projects"
	"mach/internal/studio/shape"
)

// joined is every part's needs, supplied.
type joined struct {
	brief    brief.Needs
	shape    shape.Needs
	projects projects.Needs
}

// join supplies each part's needs with the other parts' real functions (join_brief.go, join_shape.go,
// join_projects.go). The parts call each other through these function values only where the call goes up the
// packages' order (product, brief, shape, projects); downward they import each other.
func join(n Needs) *joined {
	j := &joined{}
	j.brief = joinBrief(n, j)
	j.shape = joinShape(n, j)
	j.projects = joinProjects(n, j)
	return j
}
