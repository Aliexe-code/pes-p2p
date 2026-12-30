//go:build windows

package memscan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func dll(name string) *syscall.LazyDLL {
	if root := os.Getenv("SystemRoot"); root != "" {
		return syscall.NewLazyDLL(filepath.Join(root, "System32", name))
	}
	return syscall.NewLazyDLL(name)
}

var (
	kernel32               = dll("kernel32.dll")
	psapi                  = dll("psapi.dll")
	procCreateSnapshot     = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW    = kernel32.NewProc("Process32FirstW")
	procProcess32NextW     = kernel32.NewProc("Process32NextW")
	procOpenProcess        = kernel32.NewProc("OpenProcess")
	procCloseHandle        = kernel32.NewProc("CloseHandle")
	procReadProcessMemory  = kernel32.NewProc("ReadProcessMemory")
	procEnumProcessModules = psapi.NewProc("EnumProcessModules")
	procGetModuleInfo      = psapi.NewProc("GetModuleInformation")
)

type processEntry struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

type moduleInfo struct {
	Base  uintptr
	Size  uint32
	Entry uintptr
}

func findPID(name string) (uint32, error) {
	const th32csSnapProcess = 0x2
	snap, _, _ := procCreateSnapshot.Call(th32csSnapProcess, 0)
	if snap == uintptr(^uintptr(0)) {
		return 0, fmt.Errorf("cannot list processes. Fix: run pescoop as the same user as PES 2013")
	}
	defer procCloseHandle.Call(snap)
	var e processEntry
	e.Size = uint32(unsafe.Sizeof(e))
	r, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&e)))
	for r != 0 {
		exe := syscall.UTF16ToString(e.ExeFile[:])
		if strings.EqualFold(exe, name) {
			return e.ProcessID, nil
		}
		r, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&e)))
	}
	return 0, fmt.Errorf("%s is not running. Fix: start PES 2013, load the match, then run memscan again", name)
}

// SnapshotProcess reads the main module image READ-ONLY
// (PROCESS_VM_READ | PROCESS_QUERY_INFORMATION; no write access
// is ever requested).
func SnapshotProcess(name string) (uintptr, []byte, error) {
	pid, err := findPID(name)
	if err != nil {
		return 0, nil, err
	}
	const access = 0x0010 | 0x0400 // VM_READ | QUERY_INFORMATION
	h, _, e := procOpenProcess.Call(access, 0, uintptr(pid))
	if h == 0 {
		return 0, nil, fmt.Errorf("cannot open %s read-only (%v). Fix: run pescoop as same user/admin level as PES", name, e)
	}
	defer procCloseHandle.Call(h)
	var mod uintptr
	var needed uint32
	r, _, _ := procEnumProcessModules.Call(h, uintptr(unsafe.Pointer(&mod)), unsafe.Sizeof(mod), uintptr(unsafe.Pointer(&needed)))
	if r == 0 {
		return 0, nil, fmt.Errorf("cannot find %s main module. Fix: PES may still be loading; retry in the match", name)
	}
	var mi moduleInfo
	r, _, _ = procGetModuleInfo.Call(h, mod, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
	if r == 0 || mi.Size == 0 || mi.Size > 512<<20 {
		return 0, nil, fmt.Errorf("bad module size %d for %s. Fix: retry in match; report this exact message", mi.Size, name)
	}
	data := make([]byte, mi.Size)
	var read uintptr
	r, _, e = procReadProcessMemory.Call(h, mi.Base, uintptr(unsafe.Pointer(&data[0])), uintptr(mi.Size), uintptr(unsafe.Pointer(&read)))
	if r == 0 && read == 0 {
		return 0, nil, fmt.Errorf("read of %s memory failed (%v). Fix: same user/admin as PES, retry in match", name, e)
	}
	return mi.Base, data[:read], nil
}
