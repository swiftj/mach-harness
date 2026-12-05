package num

import "testing"

func TestRoundTiesGoToEvenAsTheFloorShows(t *testing.T) {
	for _, c := range []struct {
		v      float64
		places int
		want   float64
	}{
		{0.5625, 3, 0.562}, // the tie the Floor reads as 0.562
		{0.125, 2, 0.12},
		{0.375, 2, 0.38},
		{2.25, 1, 2.2},
		{2.35, 1, 2.4}, // held just above the tie
		{-0.5625, 3, -0.562},
		{1.0 / 3, 3, 0.333},
		{7, 3, 7},
	} {
		if got := Round(c.v, c.places); got != c.want {
			t.Errorf("Round(%v, %d) = %v, want %v", c.v, c.places, got, c.want)
		}
	}
}

func TestWholeTiesGoToEven(t *testing.T) {
	for v, want := range map[float64]int{0.5: 0, 1.5: 2, 2.5: 2, 3.5: 4, 2.4: 2, 2.6: 3, -2.5: -2} {
		if got := Whole(v); got != want {
			t.Errorf("Whole(%v) = %d, want %d", v, got, want)
		}
	}
}
