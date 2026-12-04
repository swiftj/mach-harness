package joined

import (
	"mach/internal/factory/doctor"
)

// doctorNeeds is the doctor's needs, joined.
func (f *Factory) doctorNeeds() doctor.Needs {
	return doctor.Needs{Version: f.opts.Version, Self: f.opts.Self}
}
