package factory

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCell(t *testing.T, root, ticket, stage, claim string) {
	t.Helper()
	dir := filepath.Join(root, ".factory", "worktrees", ticket)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cell.json"), []byte(`{"stage": "`+stage+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if claim != "" {
		if err := os.WriteFile(filepath.Join(dir, "claim.json"), []byte(claim), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A claim is fresh at the cell's stage within claim_minutes; another stage, an old claim, one from
// the future or none at all is no claim. The holder's token is never passed on.
func TestFreshClaims(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	writeCell(t, root, "T-1", "building", `{"step": "build", "stage": "building", "holder": "abcdef0123", "at": "2026-11-29T11:00:00Z", "renewed_at": "2026-11-29T11:40:00Z"}`)
	writeCell(t, root, "T-2", "built", `{"step": "build", "stage": "building", "holder": "abcdef0123", "at": "2026-11-29T11:50:00Z"}`)
	writeCell(t, root, "T-3", "building", `{"step": "build", "stage": "building", "holder": "abcdef0123", "at": "2026-11-29T09:00:00Z"}`)
	writeCell(t, root, "T-4", "building", `{"step": "build", "stage": "building", "holder": "abcdef0123", "at": "2026-11-29T12:30:00Z"}`)
	writeCell(t, root, "T-5", "building", "")
	got := FreshClaims(root, now)
	if len(got) != 1 || got[0].TicketID != "T-1" || got[0].Since != "2026-11-29T11:00:00Z" || got[0].RenewedAt != "2026-11-29T11:40:00Z" || got[0].Step != "build" {
		t.Fatalf("%+v", got)
	}
	// factory.claim_minutes shortens the window.
	if err := os.WriteFile(filepath.Join(root, ".factory", "config.json"), []byte(`{"factory": {"claim_minutes": 10}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := FreshClaims(root, now); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
