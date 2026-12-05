package belt_test

import "testing"

// 0.38.1's tests/test_faster_builder.py VerifierModelTest: models.build moves the builder only; the verifier keeps its own model.
func TestAVerifierKeepsItsOwnModelWhateverTheBuildersIs(t *testing.T) {
	t.Parallel()
	for _, build := range []string{"opus", "haiku"} {
		p := fixture(t, "built")
		p.Write(".factory/config.json", `{"models": {"build": "`+build+`"}}`)
		step := answer(p.Mach("next", ticketID))
		if s(step, "action") != "verify" || s(step, "agent_type") != "mach-verifier" || s(step, "model") != "sonnet" {
			t.Errorf("models.build %s: %s %s %s", build, s(step, "action"), s(step, "agent_type"), s(step, "model"))
		}
	}
}
