package merge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/station/review"
)

// From 0.38.1's tests/test_merge_overlap.py NoRoundTest: the merge station voids an approval because what landed on main
// overlaps the ticket; verifying and reviewing it again on the merged result uses no judging round, and once the panel
// approves again (main not moved since) the merge result lands. The review station runs for real beside the merge
// station; the verify station is stood in for by what its finish leaves (evidence/summary.json passed at the head,
// stage verified), as the review station's own tests do.
func TestAVoidedApprovalIsReviewedAgainInTheSameRoundAndThenLands(t *testing.T) {
	t.Parallel()
	f := fixture(t, "approved")
	f.Redigest(id)
	f.Root = &cli.Command{Name: "mach", Sub: append(Commands(f.stand.needs()), review.Commands(review.Needs{})...)}
	loop := func() float64 { v, _ := f.json(f.cellDir("build-report.json"))["review_loop"].(float64); return v }
	before := loop()
	f.commitMain(map[string]string{"README.md": readme(f)})
	if msg := f.refused("landed-overlap", "run", id); !strings.Contains(msg, "README.md") {
		t.Fatal(msg)
	}
	if loop() != before {
		t.Fatal("voiding used a round")
	}

	f.edit(f.cellDir("evidence", "summary.json"), func(m map[string]any) { m["head"], m["status"] = f.head(), "PASS" })
	f.edit(f.cellDir("cell.json"), func(m map[string]any) { m["stage"] = "verified" })
	f.Redigest(id)

	var started map[string]any
	f.Mach("review", "start", id).OK().Into(&started)
	repeat := f.cellDir("review", fmt.Sprintf("round-%d.1", int(before)+1))
	if started["round"] != before+1 || started["packet"] != filepath.Join(repeat, "packet.json") {
		t.Fatalf("not the same judging round, repeated: %v", started)
	}
	packet := f.json(filepath.Join(repeat, "packet.json"))
	if packet["delta"] != nil {
		t.Error("the whole change is not judged on the merged result")
	}
	recheck, _ := packet["recheck_after_landing"].(map[string]any)
	files, _ := recheck["landed_files"].([]any)
	if details, _ := recheck["details"].(string); !strings.HasSuffix(details, "merge-recheck.md") || len(files) == 0 {
		t.Fatalf("%v", recheck)
	}
	var panel []string
	for _, seat := range packet["panel"].([]any) {
		panel = append(panel, seat.(map[string]any)["role"].(string))
	}
	for i, seat := range panel {
		path := filepath.Join(t.TempDir(), fmt.Sprintf("findings-%d.json", i))
		data, _ := json.Marshal(map[string]any{"summary": "Read the whole diff against the spec and the evidence, and checked every rule in the review guide.",
			"findings": []any{}})
		os.WriteFile(path, data, 0o644)
		f.Mach("review", "submit", id, "--reviewer", seat, "--findings", path).OK()
	}
	var tallied map[string]any
	f.Mach("review", "tally", id).OK().Into(&tallied)
	if tallied["outcome"] != "APPROVED" || loop() != before {
		t.Fatalf("%v, review_loop %v", tallied["outcome"], loop())
	}
	if done := f.result("run", id); done.Status != "MERGED" {
		t.Fatalf("the re-reviewed merge result did not land: %+v", done)
	}
}
