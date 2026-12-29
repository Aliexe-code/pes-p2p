//go:build windows

package coop

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// renameReplace atomically replaces dst with src. os.Rename cannot
// do this on Windows (it fails when dst exists), which broke the
// lock/session/save temp-file pattern there; MoveFileEx with
// REPLACE_EXISTING is the Windows equivalent of POSIX rename.
func renameReplace(src, dst string) error {
	moveFileEx := syscall.NewLazyDLL(system32DLL("kernel32.dll")).NewProc("MoveFileExW")
	srcPtr, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	dstPtr, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	const moveFileReplaceExisting = 0x00000001
	const moveFileWriteThrough = 0x00000008
	r1, _, lastErr := moveFileEx.Call(
		uintptr(unsafe.Pointer(srcPtr)), uintptr(unsafe.Pointer(dstPtr)),
		moveFileReplaceExisting|moveFileWriteThrough)
	if r1 == 0 {
		return lastErr
	}
	return nil
}

// system32DLL resolves a system DLL by absolute path so a DLL
// planted next to pescoop.exe is never loaded instead.
func system32DLL(name string) string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", name)
	}
	return name
}
