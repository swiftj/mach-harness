package review

import (
	"testing"

	"mach/internal/config"
)

// 0.38.1's tests/test_faster_builder.py ModelTest: a Low or Medium seat's model is models.review, else Sonnet; models.build is
// the builder's and never moves a seat.
func TestASeatsModelIsNeverTheBuilders(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Models.Build, cfg.Models.Review = "opus", ""
	if got := seatModel(cfg); got != "sonnet" {
		t.Errorf("models.build opus: the seat runs on %s", got)
	}
	cfg.Models.Review = "haiku"
	if got := seatModel(cfg); got != "haiku" {
		t.Errorf("models.review haiku: the seat runs on %s", got)
	}
}
