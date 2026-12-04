package projects

import (
	"encoding/json/jsontext"

	"mach/internal/cli"
	"mach/internal/studio/shape"
)

// What shaping and handing off (internal/studio/shape) call of joining (0.38.1: join.py), wired in
// internal/studio/join_shape.go. Their signatures are fixed; their bodies are joining's.

// JoinFound is join.join as a refresh calls it: what GitHub holds (found, as shape.ReadGitHub read it) and this
// workspace lacks, taken in; the join's answer as JSON. app words it for Product Studio's app.
func JoinFound(c *cli.Call, found *shape.Found, app bool) (jsontext.Value, error) {
	return nil, notJoined("joining (join.py join)")
}

// BeforeReady is join.before_ready: a sentence said first when marking ready ("" for none), or a refusal (a slice
// brought in without its design mocks refuses under ready-without-mocks unless withoutMocks).
func BeforeReady(c *cli.Call, sliceID string, withoutMocks bool, app bool) (string, error) {
	return "", nil
}

// SetSliceAside is join.set_aside: the product manager's copy of a slice kept (under .factory/studio/replaced/) and taken
// off before GitHub's version is taken. restore puts it back if taking GitHub's version fails; where is the kept
// folder, relative to the project ("" when there was nothing to keep).
func SetSliceAside(c *cli.Call, sliceID string) (restore func() error, where string, err error) {
	return func() error { return nil }, "", notJoined("joining (join.py set_aside)")
}
