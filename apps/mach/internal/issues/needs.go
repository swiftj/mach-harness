package issues

import (
	"regexp"
	"strings"
)

// Needs is what this package uses from packages written beside it and joined by the lead. Commands are built with a
// Needs (Station.Needs); tests give their own stand-ins.
type Needs struct {
	// SecretsInLine is every secret shape on one line of text, as the build station's secret scan finds it: (kind,
	// value) pairs. Stands for 0.38.1 skills/intent/scripts/scan.py secrets_in_line(path, text)[0].
	// JOIN: scan.SecretsInLine (internal/py/scan has it Python-shaped today).
	SecretsInLine func(path, line string) []Secret
	// IsContract reports whether a path is a contract file (protobuf, OpenAPI, JSON Schema, GraphQL, Avro, Thrift,
	// TypeScript declarations). Stands for 0.38.1 skills/audit/scripts/audit.py CONTRACT_RE.search(path).
	// JOIN: the audit station's own rule.
	IsContract func(path string) bool
	// MigrationDirs are the folders a database migration lives in. Stands for 0.38.1 skills/run/scripts/baseline.py
	// MIGRATION_DIRS. JOIN: the factory's baseline package.
	MigrationDirs []string
}

// Secret is one secret shape found on a line: its kind ("github-token") and the value that matched.
type Secret struct{ Kind, Value string }

// contractRE is 0.38.1's audit.py CONTRACT_RE, kept here only until the join.
var contractRE = regexp.MustCompile(`(?i)(\.proto$|(^|/)(openapi|swagger)[^/]*\.(ya?ml|json)$|\.schema\.json$|\.graphql$|\.avsc$|\.thrift$|\.d\.ts$)`)

// wired is the Needs the real program runs with. Until the lead joins the packages, the secret scan finds nothing
// (Redact still masks the common credential formats in every text written) and the two constants are 0.38.1's.
func wired() Needs {
	return Needs{
		SecretsInLine: func(string, string) []Secret { return nil },
		IsContract:    contractRE.MatchString,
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
