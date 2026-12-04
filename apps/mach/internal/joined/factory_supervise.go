package joined

import (
	"mach/internal/factory/supervise"
)

// superviseNeeds is the supervisor's needs, joined.
func (f *Factory) superviseNeeds() supervise.Needs {
	return supervise.Needs{Tracker: f.tickets.OpenCall}
}
