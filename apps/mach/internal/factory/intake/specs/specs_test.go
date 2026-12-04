package specs

import (
	"context"
	"testing"

	"mach/internal/testkit"
)

const spec = "# SLICE-004: Invite a teammate by email\n\n## Summary\n\nText.\n"

func TestTheHeaderGoesUnderTheTitleAndComesOffAgain(t *testing.T) {
	h := Header(Epic{ID: "EPIC-001", Title: "Team <membership>", Issue: 1}, 2, &Serves{"IDEA-001", "O-1, O-2"})
	if h != "> Epic: Team membership (EPIC-001, issue #1). Slice issue: #2. Serves: IDEA-001 O-1, O-2." {
		t.Fatalf("%q", h)
	}
	with, err := WithHeader(spec, h)
	if err != nil {
		t.Fatal(err)
	}
	body, read := WithoutHeader(with)
	if body != spec || read == nil || read.EpicIssue != 1 || read.Issue != 2 || read.Idea != "IDEA-001" {
		t.Fatalf("%q %+v", body, read)
	}
	if SpecSHA256(with) != TextSHA(spec) {
		t.Fatal("the spec's identity must not include the header")
	}
	if _, read := WithoutHeader(spec); read != nil {
		t.Fatal("no header read")
	}
	if Header(Epic{ID: "EPIC-002"}, 0, nil) != "> Epic: Untitled epic (EPIC-002). Slice issue: none." {
		t.Fatal(Header(Epic{ID: "EPIC-002"}, 0, nil))
	}
}

func TestSpecNameAndDigest(t *testing.T) {
	if n := SpecName("SLICE-004", spec); n != "SLICE-004-invite-a-teammate-by-email.md" {
		t.Fatal(n)
	}
	if DigestOf("w", "s", "", "") == DigestOf("w", "s", "m", "") || DigestOf("w", "s", "", "") != DigestOf("w", "s", "", " ") {
		t.Fatal("mocks change the identity; a blank small record does not")
	}
	if s := ServesOf("# Intent\n\n- **Serves:** IDEA-002 O-3\n\n## Why\n- **Serves:** IDEA-009 O-1\n"); s == nil || s.Idea != "IDEA-002" {
		t.Fatalf("%+v", s)
	}
}

func TestAlreadyLandedFindsThisRevisionOnly(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	with, _ := WithHeader(spec, Header(Epic{ID: "EPIC-001", Title: "Team"}, 2, nil))
	p.Write("specs/slices/SLICE-004-invite.md", with)
	commit := p.Commit("Land SLICE-004")
	ctx := context.Background()
	l, err := AlreadyLanded(ctx, p.Dir, "SLICE-004", TextSHA(spec), []string{"refs/heads/main"})
	if err != nil || l == nil || l.Commit != commit || l.Path != "specs/slices/SLICE-004-invite.md" {
		t.Fatalf("%+v %v", l, err)
	}
	if l, _ := AlreadyLanded(ctx, p.Dir, "SLICE-004", TextSHA(spec+"changed"), []string{"refs/heads/main"}); l != nil {
		t.Fatal("another revision is new work")
	}
	in := MergedInGit(ctx, p.Dir, "refs/heads/main")
	if !in.Slices["SLICE-004"] || !in.Issues[2] || !in.Has("SLICE-004", TextSHA(spec)) {
		t.Fatalf("%+v", in)
	}
	i := ReadIntegration(ctx, p.Dir, "")
	if i.Branch != "main" || i.Commit != commit || i.ProductCommit != commit || i.HasRemote {
		t.Fatalf("%+v", i)
	}
}
