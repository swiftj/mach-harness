package adr

import (
	"slices"
	"testing"

	"mach/internal/config"
)

// 0.38.1's tests/test_adr.py InstructionsTest, the settings half: the adr section's defaults are the folder, the landing and the
// required topics the installed template lists (0.38.1 templates/config.json "adr"), and the required topics are
// read from them. The skill texts it also read are step 5's.
func TestTheADRSettingsDefaults(t *testing.T) {
	t.Parallel()
	d := config.Default().ADR
	want := []string{"language", "framework", "storage", "testing", "deployment", "coding-standards"}
	if d.Dir != "docs/adr" || d.Landing != "pull-request" || !slices.Equal(d.RequiredTopics, want) {
		t.Fatalf("%+v", d)
	}
	if topics, problems := RequiredTopics(d); !slices.Equal(topics, want) || problems != nil {
		t.Fatal(topics, problems)
	}
}
