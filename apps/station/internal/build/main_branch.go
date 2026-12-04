package build

import "mach/station/internal/pyjson"

// build.py's "commands" (ensure_isolated ...) and "the freshest main (0.38.0)".

// FreshestMain is freshest_main(cell, when): what "main" is for this build now (lib freshest-main).
func FreshestMain(cell *Cell, when string) (*pyjson.Map, error) {
	return nil, notPorted("freshest_main")
}
