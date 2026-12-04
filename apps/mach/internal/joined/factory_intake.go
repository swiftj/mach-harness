package joined

import (
	"mach/internal/factory/intake"
	"mach/internal/factory/intake/baseline"
)

// intakeNeeds is intake's needs, joined.
func (f *Factory) intakeNeeds() *intake.Needs {
	return &intake.Needs{Tickets: f.tickets}
}

// baselineNeeds is the ADR baseline's needs, joined.
func (f *Factory) baselineNeeds() *baseline.Needs {
	return &baseline.Needs{}
}
