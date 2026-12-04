package joined

import (
	"mach/internal/factory/belt"
	"mach/internal/station/build"
	"mach/internal/station/review"
)

// beltNeeds is the belt's needs, joined.
func (f *Factory) beltNeeds() belt.Needs {
	return belt.Needs{
		Build:   build.New(Build()),
		Review:  review.New(Review()),
		Version: f.opts.Version,
		Program: f.opts.Self,
	}
}
