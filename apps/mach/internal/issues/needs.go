package issues

import "mach/internal/scan"

// Needs is what this package uses from other areas. Commands are built with a Needs (Station.Needs); tests give their
// own stand-ins.
type Needs struct {
	// SecretsInLine is every secret shape on one line of text, as the build station's secret scan finds it.
	// 0.38.1: skills/intent/scripts/scan.py secrets_in_line(path, text)[0]; joined to scan.InLine.
	SecretsInLine func(path, line string) []Secret
	// IsContract is the audit station's contract rule, audit.IsContract, which internal/joined supplies. The risk of a
	// finding no longer reads it: a contract for risk is the risk package's (risk.Contract), where a .d.ts counts only
	// when its package publishes it. Kept so the areas that set it still build.
	IsContract func(path string) bool
	// MigrationDirs are the folders a database migration lives in, added to the risk package's own list. Stands for
	// 0.38.1 skills/run/scripts/baseline.py MIGRATION_DIRS, which belongs to the Factory.
	MigrationDirs []string
}

// Secret is one secret shape found on a line: its kind ("github-token") and the value that matched.
type Secret = scan.Found

// wired is the Needs the program runs with, but for IsContract (see Needs).
func wired() Needs {
	return Needs{
		SecretsInLine: func(path, line string) []Secret { found, _ := scan.InLine(path, line); return found },
		MigrationDirs: []string{"migrations/", "alembic/", "db/migrate/", "prisma/", "db/migrations/", "flyway/", "liquibase/", "supabase/migrations/"},
	}
}

func (n Needs) secrets(path, line string) []Secret {
	if n.SecretsInLine == nil {
		return nil
	}
	return n.SecretsInLine(path, line)
}
