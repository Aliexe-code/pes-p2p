//go:build !windows

package coop

import "os"

// renameReplace atomically replaces dst with src. POSIX rename
// already replaces; Windows needs MoveFileEx (rename_windows.go).
func renameReplace(src, dst string) error { return os.Rename(src, dst) }
