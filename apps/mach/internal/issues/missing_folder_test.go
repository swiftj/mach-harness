package issues

import (
	"context"
	"strings"
	"testing"

	"mach/internal/refusal"
)

// 0.38.1's tests/test_missing_folder.py::MissingFolderTest (the tracker's part): a tracker's program that cannot be started
// because the project's folder is gone is a refusal that names the folder, never "not installed".
func TestATrackerCommandThatCannotBeStartedFromItsFolderIsARefusal(t *testing.T) {
	t.Parallel()
	gone := &Tracker{ctx: context.Background(), Project: "/no/such/folder"}
	_, err := gone.run([]string{"git", "--version"})
	r, ok := refusal.As(err)
	if !ok || r.Code != "tracker-failed" || !strings.Contains(r.Message, "could not be run from /no/such/folder") {
		t.Fatalf("got %v", err)
	}
	here := &Tracker{ctx: context.Background(), Project: t.TempDir()}
	_, err = here.run([]string{"no-such-tracker-program"})
	if r, ok := refusal.As(err); !ok || r.Code != "tracker-missing" {
		t.Errorf("a program that is not installed is said so: %v", err)
	}
}
