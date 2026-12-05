package baseline

import "mach/internal/docread"

// An engineer's technical documents are read as Product Studio's are (internal/docread); these are the baseline's
// words and limits for them.

// maxInputBytes is the most a --from JSON file may hold.
const maxInputBytes = 1024 * 1024

// docWords say what is done with a technical document, in a refusal of one.
var docWords = docread.Words{Noun: "a technical document", Done: "read", Do: "name"}

// docError is a document, range or input that cannot be used; nothing was recorded.
func docError(format string, args ...any) error { return docread.Refused(format, args...) }
