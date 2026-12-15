package review

import (
	"context"
	"fmt"
	"os"

	"mach/internal/adr"
	"mach/internal/changesize"
	"mach/internal/station/merge/record"
	"mach/internal/store"
	"mach/internal/work"
)

// ---- the change's size (0.52.0) ----
//
// The panel reads the same diff a person is later asked to approve. The packet says how big the change is by kind of
// file and gives its product files in the order of the plan's tasks; past review.large_change_lines of product code it
// says the change is large. A person's approval records the size it approved. Neither is ever a refusal.

// PacketSize is the packet's size: the change's totals by kind of file, its product files by the plan's tasks (the
// files no task names last, with task ""), how many product files were not listed, and the sentence that says it.
type PacketSize struct {
	Totals           changesize.Totals      `json:"totals"`
	Sentence         string                 `json:"sentence"`
	ProductByTask    []changesize.TaskFiles `json:"product_by_task"`
	ProductNotListed int                    `json:"product_not_listed"`
	LargeChangeLines int                    `json:"large_change_lines"` // the project's size for one review, in product lines
	Rest             store.Rest             `json:"-"`
}

// ApprovedSize is the size a person approved, in decision.json's human_approval and in approve-human's answer.
type ApprovedSize struct {
	ProductLines     int        `json:"product_lines"`
	ProductFiles     int        `json:"product_files"`
	TotalLines       int        `json:"total_lines"`
	Large            bool       `json:"large,omitzero"`
	LargeChangeLines int        `json:"large_change_lines,omitzero"` // set when Large
	Rest             store.Rest `json:"-"`
}

// packetSize measures the change the panel reviews, from baseline to head; nil when there is no baseline or Git
// cannot say.
func (r *round) packetSize(ctx context.Context, baseline, head string) (*PacketSize, bool) {
	if baseline == "" || head == "" {
		return nil, false
	}
	folder, _ := adr.FolderOf(r.cfg.ADR)
	rules := changesize.Rules{RecordsDir: record.SettingsOf(r.cfg).Dir, ADRDir: folder}
	if spec := work.Val(r.cell.SpecPath); spec != "" {
		rules.Specs = []string{spec}
	}
	s, err := changesize.Measure(ctx, r.work, baseline, head, rules)
	if err != nil {
		return nil, false
	}
	var tasks []changesize.Task
	if data, err := os.ReadFile(r.t.Path("plan.md")); err == nil {
		tasks = changesize.PlanTasks(string(data))
	}
	limit := r.cfg.Review.LargeChange()
	return &PacketSize{Totals: s.Totals, Sentence: s.Totals.Sentence(), ProductByTask: s.ByTask(tasks),
		ProductNotListed: s.Group(changesize.Product).NotListed, LargeChangeLines: limit}, s.Totals.Product.Lines > limit
}

// approvedSize is the packet's size as a person's approval records it; nil when the packet has none.
func approvedSize(p *Packet) *ApprovedSize {
	if p == nil || p.Size == nil {
		return nil
	}
	t := p.Size.Totals
	a := &ApprovedSize{ProductLines: t.Product.Lines, ProductFiles: t.Product.Files, TotalLines: t.Lines, Large: p.Large}
	if p.Large {
		a.LargeChangeLines = p.Size.LargeChangeLines
	}
	return a
}

// SizeWords is the size of a change awaiting or given a person's approval, in one sentence, and when it is large, that
// it is past the project's size for one review and where a reading order is. "" for no size.
func SizeWords(a *ApprovedSize) string {
	if a == nil {
		return ""
	}
	product := fmt.Sprintf("%s of product code in %s", changesize.Lines(a.ProductLines), changesize.Files(a.ProductFiles))
	if a.ProductFiles == 0 {
		product = "no product code"
	}
	s := fmt.Sprintf("The change is %s, %s in all.", product, changesize.Lines(a.TotalLines))
	if a.Large {
		s = fmt.Sprintf("The change is %s, %s in all, past the project's size for one review (%s of product code): the reviewer's guide "+
			"in the pull request, or the change record, gives a reading order.", product, changesize.Lines(a.TotalLines),
			changesize.Lines(a.LargeChangeLines))
	}
	return s
}

// RoundSize is the size of the change a round reviewed, as a person's approval would record it, read from the round's
// packet in folder; nil when the packet has none (a round started before 0.52.0).
func RoundSize(folder string) *ApprovedSize { return approvedSize(readPacket(folder)) }
