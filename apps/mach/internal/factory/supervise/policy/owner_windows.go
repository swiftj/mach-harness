//go:build windows

package policy

import "io/fs"

// ownerOf: a Windows file has no user ID of this kind.
func ownerOf(fs.FileInfo) int { return -1 }
