package observe

import "testing"

// A measure on a tie reads as the Factory Floor shows it (metrics.RoundObserve): 0.5625 is 0.562, not 0.563.
func TestMeasureRoundsATieToEvenAsTheFloorDoes(t *testing.T) {
	v := 0.5625
	m := measure("first_pass_rate", &v, "9 of 16")
	if m.Value == nil || *m.Value != 0.562 {
		t.Fatalf("value = %v, want 0.562", m.Value)
	}
	if got := secondsWords(12.5); got != "12 s" {
		t.Errorf("secondsWords(12.5) = %q, want %q", got, "12 s")
	}
}
