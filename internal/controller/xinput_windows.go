//go:build windows

package controller

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// XInput reading via the system DLL, stdlib syscall only (no cgo).
// PES 2013-era PCs have xinput1_3; modern Windows ships xinput1_4.
// xinput9_1_0 is the last-resort redistributable stub.

const (
	errorSuccess            = 0
	errorDeviceNotConnected = 1167 // ERROR_DEVICE_NOT_CONNECTED
	xinputMaxSlots          = 4
)

// xinputState mirrors XINPUT_STATE / XINPUT_GAMEPAD byte for byte.
type xinputState struct {
	packetNumber uint32
	buttons      uint16
	leftTrigger  uint8
	rightTrigger uint8
	thumbLX      int16
	thumbLY      int16
	thumbRX      int16
	thumbRY      int16
}

var (
	xinputOnce     sync.Once
	xinputGetState *syscall.LazyProc
	xinputDLLName  string
	xinputLoadErr  error
)

func loadXInput() (*syscall.LazyProc, string, error) {
	xinputOnce.Do(func() {
		for _, name := range []string{"xinput1_4.dll", "xinput1_3.dll", "xinput9_1_0.dll"} {
			dll := systemDLL(name)
			if err := dll.Load(); err != nil {
				continue
			}
			proc := dll.NewProc("XInputGetState")
			if err := proc.Find(); err != nil {
				continue
			}
			xinputGetState, xinputDLLName = proc, name
			return
		}
		xinputLoadErr = fmt.Errorf("XInput could not be loaded (xinput1_4.dll / xinput1_3.dll missing). Fix: update Windows and do not delete xinput DLLs from System32; PES 2013 needs XInput too")
	})
	return xinputGetState, xinputDLLName, xinputLoadErr
}

type xinputPad struct {
	index    int
	getState *syscall.LazyProc
	dllName  string
}

func (p *xinputPad) Index() int   { return p.index }
func (p *xinputPad) Close() error { return nil } // DLL stays loaded process-wide

func (p *xinputPad) Poll() (PadState, bool, error) {
	var st xinputState
	r1, _, _ := p.getState.Call(uintptr(p.index), uintptr(unsafe.Pointer(&st)))
	runtime.KeepAlive(&st)
	switch uint32(r1) {
	case errorSuccess:
		return FromRaw(st.buttons, st.leftTrigger, st.rightTrigger,
			st.thumbLX, st.thumbLY, st.thumbRX, st.thumbRY), true, nil
	case errorDeviceNotConnected:
		return Neutral, false, nil
	default:
		return Neutral, false, fmt.Errorf("reading your controller failed (XInput error %d). Fix: unplug and replug the pad (wired if possible), then reconnect the room", uint32(r1))
	}
}

// OpenLocal opens the local XInput pad. index -1 scans slots 0-3
// for the first connected pad — call it before OpenVirtual, or
// the scan may find our own virtual pad (see StartBridge). An
// explicit index is returned even while disconnected, so replugging
// into the same slot recovers by itself.
func OpenLocal(index int) (Source, error) {
	proc, dllName, err := loadXInput()
	if err != nil {
		return nil, err
	}
	if index >= xinputMaxSlots {
		return nil, fmt.Errorf("controller slot %d does not exist (XInput slots are 0-3). Fix: use --pad-index 0, 1, 2 or 3, or leave it automatic", index)
	}
	if index >= 0 {
		return &xinputPad{index: index, getState: proc, dllName: dllName}, nil
	}
	for slot := 0; slot < xinputMaxSlots; slot++ {
		pad := &xinputPad{index: slot, getState: proc, dllName: dllName}
		if _, connected, err := pad.Poll(); err == nil && connected {
			return pad, nil
		}
	}
	return nil, fmt.Errorf("no Xbox/XInput controller found in slots 0-3. Fix: plug in your pad (wired if possible) BEFORE creating or joining the room, check Windows sees it (joy.cpl), then reconnect; a PlayStation pad needs DS4Windows or similar to appear as XInput")
}
