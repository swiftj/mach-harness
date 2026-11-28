package redact

import "testing"

// The rules events are stored by may change only with a new Version: the index is rebuilt on a new
// Version alone (store.go), so an allow-list key added without one leaves an index whose events were
// stripped under the old rules (0.28.0's station.exited carried_on, read as "Round 4 of 4").
func TestTheRulesChangeOnlyWithANewVersion(t *testing.T) {
	if got := RulesDigest(); got != RulesDigestForVersion {
		t.Fatalf("the allow-list, required ids or enums changed (digest %s) but Version is still %d with digest %s.\n"+
			"Raise Version in redact.go so every index is rebuilt, and record the new digest in RulesDigestForVersion.",
			got, Version, RulesDigestForVersion)
	}
}

func TestTheRulesDigestIsStable(t *testing.T) {
	if RulesDigest() != RulesDigest() {
		t.Fatal("the digest depends on map order")
	}
	saved := Allow["station.exited"]
	defer func() { Allow["station.exited"] = saved }()
	Allow["station.exited"] = obj("station")
	if RulesDigest() == RulesDigestForVersion {
		t.Fatal("a changed allow-list kept its digest")
	}
}
