package gitx_test

import (
	"bytes"
	"context"
	"os"
	"testing"

	"mach/internal/gitx"
	"mach/internal/testkit"
)

// A picture committed to Git comes back from Bytes exactly as it was written; Raw gives text, in which it does not.
func TestBytesKeepsWhatIsNotText(t *testing.T) {
	t.Parallel()
	p := testkit.New(t)
	picture := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0xff, 0x00, 0xfe}
	if err := os.WriteFile(p.Path("mock.png"), picture, 0o644); err != nil {
		t.Fatal(err)
	}
	p.Git("add", "mock.png")
	p.Commit("A mock")
	repo := gitx.At(p.Dir)
	got, err := repo.Bytes(context.Background(), "cat-file", "blob", "HEAD:mock.png")
	if err != nil || !bytes.Equal(got, picture) {
		t.Fatalf("the blob's bytes: %v %v", got, err)
	}
	if text, _ := repo.Raw(context.Background(), "cat-file", "blob", "HEAD:mock.png"); text == string(picture) {
		t.Error("Raw is text")
	}
	if _, err := repo.Bytes(context.Background(), "cat-file", "blob", "HEAD:missing.png"); err == nil {
		t.Error("a command that fails is an error")
	}
}
