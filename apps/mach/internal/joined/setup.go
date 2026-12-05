package joined

import "mach/internal/setup"

// Setup is the setup area's needs (mach install, scaffold, uninstall, upgrade, installed, programs): this program's
// version and path, and the MACH checkout it was built in, if any.
func Setup(opts Options) setup.Needs {
	return setup.Needs{Version: opts.Version, Self: opts.Self, Checkout: setup.CheckoutOf(opts.Self)}
}
