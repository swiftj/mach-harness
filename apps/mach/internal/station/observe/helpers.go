package observe

import (
	"path/filepath"

	"mach/internal/cli"
	"mach/internal/config"
	"mach/internal/store"
)

func isAbs(p string) bool                               { return filepath.IsAbs(p) }
func join(dir, p string) string                         { return filepath.Join(dir, p) }
func stampOf(c *cli.Call) string                        { return store.Stamp(c.Now()) }
func loadConfig(project string) (*config.Config, error) { return config.Load(project) }
