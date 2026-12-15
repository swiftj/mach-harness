package decide

import (
	"slices"
	"strings"
	"testing"

	"mach/internal/cli"
	"mach/internal/factory/decide/explain"
	"mach/internal/testkit"
	"mach/internal/work"
)

// 0.52.0: a plan past the project's size for one review waits for a person once before its build: build it as planned,
// or split the slice, with MACH's proposed parts shown and never applied.

// largeSlice is a planned ticket whose plan touches files product files in 19 tasks, stopped by the line for its size.
func (f *fx) largeSlice(files int, fields map[string]any) {
	size := map[string]any{"tasks": 19, "files": files + 12, "product_files": files, "test_files": 12, "requirements": 9, "scenarios": 4,
		"matrix_cases": 6, "at": "2026-12-04T09:00:00+00:00", "large": []any{},
		"split": []any{
			map[string]any{"part": 1, "requirements": []string{"FR-01", "FR-02"}, "tasks": []string{"T01", "T02", "T03"}, "product_files": 30},
			map[string]any{"part": 2, "requirements": []string{"FR-03"}, "tasks": []string{"T04", "T05"}, "product_files": 28}}}
	cell := map[string]any{"stage": "planned", "slice_id": "SLICE-001", "plan_size": size}
	for k, v := range fields {
		cell[k] = v
	}
	f.cell(ticket, cell)
	needs := "large-slice"
	f.steps[ticket] = explain.Step{Stage: explain.Ptr("planned"), Action: "stop", Stop: true, Needs: &needs, Reason: "This plan touches many files."}
}

func TestALargeSliceOffersBuildingItAsPlannedOrSplittingIt(t *testing.T) {
	f := newFx(t)
	f.largeSlice(58, nil)
	item := f.one()
	if item.State != "large-slice" || !slices.Equal(keys(item), []string{"build-large", "split"}) {
		t.Fatalf("%s %v", item.State, keys(item))
	}
	for _, o := range item.Options {
		if o.Recommended {
			t.Errorf("past the size by less than twice, MACH recommends nothing: %+v", o)
		}
	}
	if item.Recommendation.Basis != "judgement" {
		t.Errorf("%+v", item.Recommendation)
	}
	build, split := optionOf(item, "build-large"), optionOf(item, "split")
	if build.Label != "Build it as planned" || !build.Do || build.NeedsReason || split.Label != "Split the slice" || !split.Do || !split.NeedsReason {
		t.Fatalf("%+v %+v", build, split)
	}
	if !strings.Contains(split.Does, "you decide which move") || !strings.Contains(split.Does, "only a suggestion") {
		t.Errorf("%q", split.Does)
	}
	z := item.Situation.PlanSize
	if z == nil || z.ProductFiles != 58 || z.Tasks != 19 || z.Wide || len(z.Passed) != 2 ||
		z.Said != "This plan touches 58 product files in 19 tasks, past this project's size for one review (40 files, 15 tasks). A slice this "+
			"size makes a pull request a person cannot review well." {
		t.Fatalf("%+v", z)
	}
	if len(item.Situation.Split) != 2 || !slices.Equal(item.Situation.Split[1].Requirements, []string{"FR-03"}) {
		t.Fatalf("%+v", item.Situation.Split)
	}
	if !strings.Contains(item.Situation.Summary, "build it as planned, or split the slice") {
		t.Errorf("%q", item.Situation.Summary)
	}
	if slices.Contains(keys(item), "amend") {
		t.Error("changing the slice's scope is offered twice")
	}
}

func TestASliceFarPastItsSizeIsRecommendedToBeSplit(t *testing.T) {
	f := newFx(t)
	f.largeSlice(90, nil)
	item := f.one()
	if !slices.Equal(keys(item), []string{"split", "build-large"}) || !item.Options[0].Recommended || item.Recommendation.Basis != "rule" {
		t.Fatalf("%v %+v", keys(item), item.Recommendation)
	}
	if !item.Situation.PlanSize.Wide {
		t.Error("not wide")
	}
}

func TestBuildingItAsPlannedIsRecordedByTheIntentStation(t *testing.T) {
	f := newFx(t)
	f.largeSlice(58, nil)
	r := f.do(ticket, "build-large", "--by", "Dana Smith")
	if !r.Done || !slices.Equal(f.calls[0], []string{"intent", "size-accept", ticket, "--by=Dana Smith", "--via=terminal"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !strings.HasPrefix(r.Now, "Dana Smith's word is recorded: "+ticket+" is built as planned") {
		t.Errorf("%q", r.Now)
	}
	f.refusedDo("takes-no-reason", ticket, "build-large", "--by", "Dana Smith", "--reason", "It is fine.")
}

// Splitting is the person's decision about the slice's scope: an amendment, in their words.
func TestSplittingASliceAmendsItsSpecOnThePersonsWord(t *testing.T) {
	f := newFx(t)
	f.largeSlice(58, nil)
	f.refusedDo("needs-reason", ticket, "split", "--by", "Dana Smith")
	r := f.do(ticket, "split", "--by", "Dana Smith", "--reason", "Move FR-03 to its own slice.")
	if !r.Done || !slices.Equal(f.calls[0], []string{"intent", "amend-open", ticket, "--by=Dana Smith", "--words=Move FR-03 to its own slice.", "--via=terminal"}) {
		t.Fatalf("%+v %v", r, f.calls)
	}
	if !strings.Contains(r.Now, "Dana Smith's decision to split "+ticket+"'s slice is recorded") {
		t.Errorf("%q", r.Now)
	}
}

// Where the product manager decides a Product Studio slice's scope, splitting it sends them the question, with MACH's
// proposed parts.
func TestSplittingAStudioSliceTheProductManagerDecidesAsksThem(t *testing.T) {
	f := newFx(t)
	f.config(map[string]any{"product": map[string]any{"operator_decisions": "product-manager"}})
	f.largeSlice(58, map[string]any{"product": map[string]any{"slice_id": "SLICE-001", "digest": nil, "spec_sha256": nil}})
	item := f.one()
	split := optionOf(item, "split")
	if split == nil || split.NeedsReason || !strings.Contains(split.Does, "question for the product manager") {
		t.Fatalf("%+v", split)
	}
	r := f.do(ticket, "split", "--by", "Dana Smith")
	if !r.Done || len(f.calls) != 3 || f.calls[0][1] != "replan" || f.calls[1][1] != "spec-question" || f.calls[2][1] != "spec-question-ask" {
		t.Fatalf("%+v %v", r, f.calls)
	}
	question := f.calls[1][3]
	if !strings.HasPrefix(question, "--question=This plan touches 58 product files") || !strings.Contains(question, "Dana Smith chose to split this slice") ||
		!strings.Contains(question, "MACH proposes part 1: FR-01, FR-02; part 2: FR-03.") {
		t.Errorf("%q", question)
	}
	if !strings.Contains(r.Now, "its plan is set aside") {
		t.Errorf("%q", r.Now)
	}
}

// Both choices through the real intent station: the person's word is in cell.json under their name, and a split opens
// the amendment in their words with the plan set aside.
func TestBothChoicesAreRecordedByTheRealIntentStation(t *testing.T) {
	for _, key := range []string{"build-large", "split"} {
		t.Run(key, func(t *testing.T) {
			f := newFx(t)
			f.p = testkit.Fixture(t, "planned")
			var root *cli.Command
			f.n.Station = InTree(func() *cli.Command { return root })
			root = &cli.Command{Name: "mach", Sub: append(Commands(f.n), work.Commands(work.Needs{})...)}
			f.p.Root = root
			tk, err := work.At(f.p.Dir, ticket, work.Env{Now: f.p.Now, Getenv: func(string) string { return "" }})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tk.Update(func(c *work.Cell) error {
				c.PlanSize = &work.PlanSize{Tasks: 19, ProductFiles: 58, Requirements: 13}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			needs := "large-slice"
			f.steps[ticket] = explain.Step{Stage: explain.Ptr("planned"), Action: "stop", Stop: true, Needs: &needs, Reason: "Large."}
			args := []string{ticket, key, "--by", "Dana Smith"}
			if key == "split" {
				args = append(args, "--reason", "Move FR-05 to FR-09 to a slice of their own.")
			}
			if r := f.do(args...); !r.Done {
				t.Fatalf("%+v", r)
			}
			cell, err := tk.Cell()
			if err != nil {
				t.Fatal(err)
			}
			switch key {
			case "build-large":
				if a := cell.PlanSize.Accepted; a == nil || a.By != "Dana Smith" || a.Via != "terminal" || a.ProductFiles != 58 || cell.Stage != work.Planned {
					t.Fatalf("%+v %s", a, cell.Stage)
				}
			case "split":
				if o := cell.AmendmentOpen; o == nil || o.By != "Dana Smith" || o.Words != "Move FR-05 to FR-09 to a slice of their own." || cell.Stage != work.SpecReady {
					t.Fatalf("%+v %s", o, cell.Stage)
				}
			}
		})
	}
}
