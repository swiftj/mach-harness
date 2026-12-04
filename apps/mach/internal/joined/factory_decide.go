package joined

import (
	"mach/internal/factory/decide"
)

// decideNeeds is decide's needs, joined.
func (f *Factory) decideNeeds() decide.Needs {
	n := decide.Needs{Version: f.opts.Version}
	if f.opts.Tree != nil {
		n.Station = decide.InTree(f.opts.Tree)
	}
	return n
}
