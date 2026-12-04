package issues

import (
	"strings"

	"mach/internal/scan"
)

// Needs is what this package uses from other areas. Commands are built with a Needs (Station.Needs); tests give their
// own stand-ins.
type Needs struct {
	// SecretsInLine is every secret shape on one line of text, as the build station's secret scan finds it.
	// 0.38.1: skills/intent/scripts/scan.py secrets_in_line(path, text)[0]; joined to scan.InLine.
	SecretsInLine func(path, line string) []Secret
	// IsContract reports whether a path is a contract file (protobuf, OpenAPI, JSON Schema, GraphQL, Avro, Thrift,
	// TypeScript declarations): the audit station's rule, audit.IsContract (0.38.1 skills/audit/scripts/audit.py
	// CONTRACT_RE.search(path)). The audit station imports this package, so internal/joined supplies it (joined.Tickets);
	// a Station from New alone has none, and no file is then a contract.
	IsContract func(path string) bool
	// MigrationDirs are the folders a database migration lives in. Stands for 0.38.1 skills/run/scripts/baseline.py
	// MIGRATION_DIRS, which belongs to the Factory: a copy of its list until the Factory's baseline package is written.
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

func (n Needs) contract(path string) bool { return n.IsContract != nil && n.IsContract(path) }

func (n Needs) migration(lowered string) bool {
	for _, prefix := range n.MigrationDirs {
		if strings.HasPrefix(lowered, prefix) || strings.Contains(lowered, "/"+prefix) {
			return true
		}
	}
	return false
}
