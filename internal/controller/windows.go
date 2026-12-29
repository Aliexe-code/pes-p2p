//go:build windows

package controller

import (
	"os"
	"path/filepath"
	"syscall"
)

// systemDLL loads a Windows system DLL by absolute System32 path,
// never by bare name: a DLL planted next to pescoop.exe must not
// be picked up instead of the real XInput/SetupAPI/kernel32.
func systemDLL(name string) *syscall.LazyDLL {
	if root := os.Getenv("SystemRoot"); root != "" {
		return syscall.NewLazyDLL(filepath.Join(root, "System32", name))
	}
	return syscall.NewLazyDLL(name)
}
