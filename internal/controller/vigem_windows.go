//go:build windows

package controller

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Virtual Xbox 360 pad via the ViGEmBus kernel driver, spoken to
// directly with DeviceIoControl — the same protocol ViGEmClient.dll
// wraps (see vigem.go), so there is no client DLL to bundle. The
// driver itself must be installed; every failure here says so in
// plain language with the fix.
//
// Rumble/LED notifications are deliberately not requested in v1:
// PES co-op does not need them, and a pending notification IOCTL
// would add a blocking goroutine to cancel on close.

const (
	digcfPresent         = 0x00000002
	digcfDeviceInterface = 0x00000010

	genericRead  = 0x80000000
	genericWrite = 0x40000000
	fileShareRW  = 0x00000001 | 0x00000002
	openExisting = 3

	fileAttributeNormal  = 0x00000080
	fileFlagWriteThrough = 0x80000000
	fileFlagNoBuffering  = 0x20000000
	fileFlagOverlapped   = 0x40000000

	errorInvalidParameter = 87  // older drivers: WAIT_DEVICE_READY unknown
	errorIOPending        = 997 // ERROR_IO_PENDING
)

// guid mirrors the Windows GUID struct (amd64 layout, as shipped).
type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

// vigemGUID is GUID_DEVINTERFACE_BUSENUM_VIGEM.
var vigemGUID = guid{0x96E42B22, 0xF5E9, 0x42F8,
	[8]byte{0xB0, 0x43, 0xED, 0x0F, 0x93, 0x2F, 0x01, 0x4F}}

// spDeviceInterfaceData mirrors SP_DEVICE_INTERFACE_DATA.
type spDeviceInterfaceData struct {
	cbSize             uint32
	interfaceClassGUID guid
	flags              uint32
	reserved           uintptr
}

type vigemPad struct {
	mu     sync.Mutex
	handle syscall.Handle
	event  syscall.Handle
	serial uint32
	closed bool

	createEvent   *syscall.LazyProc
	resetEvent    *syscall.LazyProc
	getOverlapped *syscall.LazyProc
	closeHandle   *syscall.LazyProc
}

// ioctl issues one bus IOCTL on the overlapped handle and waits
// for completion. Caller holds p.mu, so the shared event is safe.
func (p *vigemPad) ioctl(code uint32, in []byte) error {
	p.resetEvent.Call(uintptr(p.event))
	ov := &syscall.Overlapped{HEvent: p.event}
	var inPtr *byte
	if len(in) > 0 {
		inPtr = &in[0]
	}
	var returned uint32
	err := syscall.DeviceIoControl(p.handle, code, inPtr, uint32(len(in)),
		nil, 0, &returned, ov)
	runtime.KeepAlive(in)
	runtime.KeepAlive(ov)
	if err == nil {
		return nil
	}
	if errno, ok := err.(syscall.Errno); ok && errno == errorIOPending {
		r1, _, lastErr := p.getOverlapped.Call(uintptr(p.handle),
			uintptr(unsafe.Pointer(ov)), uintptr(unsafe.Pointer(&returned)), 1)
		runtime.KeepAlive(ov)
		if r1 != 0 {
			return nil
		}
		return lastErr
	}
	return err
}

func (p *vigemPad) Submit(pad PadState) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return fmt.Errorf("the virtual pad is already closed. Fix: disconnect and reconnect the room")
	}
	payload := encodeSubmitReport(p.serial, Normalize(pad))
	if err := p.ioctl(ioctlSubmitReport, payload[:]); err != nil {
		return fmt.Errorf("feeding your friend's inputs to the virtual pad failed (%v). Fix: disconnect and reconnect the room; if it keeps happening, reinstall ViGEmBus 1.22.0 and restart pescoop", err)
	}
	return nil
}

// Close neutralizes first (never leave a stuck stick), then
// unplugs the virtual pad and releases the bus handle.
func (p *vigemPad) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	neutral := encodeSubmitReport(p.serial, Neutral)
	_ = p.ioctl(ioctlSubmitReport, neutral[:])
	unplug := encodeSerialRequest(p.serial)
	_ = p.ioctl(ioctlUnplugTarget, unplug[:])
	p.closeHandle.Call(uintptr(p.event))
	return syscall.CloseHandle(p.handle)
}

// OpenVirtual creates the virtual Xbox 360 pad PES will see as
// the other player. It submits neutral immediately, so the pad
// starts centred even before the friend's first frame.
func OpenVirtual() (Sink, error) {
	kernel32 := systemDLL("kernel32.dll")
	p := &vigemPad{
		createEvent:   kernel32.NewProc("CreateEventW"),
		resetEvent:    kernel32.NewProc("ResetEvent"),
		getOverlapped: kernel32.NewProc("GetOverlappedResult"),
		closeHandle:   kernel32.NewProc("CloseHandle"),
	}
	handle, err := openBusDevice()
	if err != nil {
		return nil, err
	}
	p.handle = handle
	event, _, _ := p.createEvent.Call(0, 1, 0, 0) // manual-reset, unsignalled
	if event == 0 {
		syscall.CloseHandle(handle)
		return nil, fmt.Errorf("could not prepare the virtual pad (Windows event creation failed). Fix: restart pescoop; if it keeps happening, restart Windows")
	}
	p.event = syscall.Handle(event)

	fail := func(err error) (Sink, error) {
		p.closeHandle.Call(uintptr(p.event))
		syscall.CloseHandle(p.handle)
		return nil, err
	}

	version := encodeCheckVersion()
	if err := p.ioctl(ioctlCheckVersion, version[:]); err != nil {
		return fail(fmt.Errorf("the ViGEmBus driver answered but rejected pescoop's protocol version (%v). Fix: install ViGEmBus 1.22.0 (the version pescoop expects), restart Windows, then try again", err))
	}

	// Claim the first free serial slot (1..16); a busy slot means
	// another virtual pad already exists on this PC.
	var pluginErr error
	for serial := uint32(1); serial <= vigemTargetsMax; serial++ {
		payload := encodePluginTarget(serial)
		if err := p.ioctl(ioctlPluginTarget, payload[:]); err != nil {
			pluginErr = err
			continue
		}
		p.serial = serial
		break
	}
	if p.serial == 0 {
		return fail(fmt.Errorf("the virtual pad could not be plugged in (%v): all %d ViGEmBus slots may be busy. Fix: close other apps that create virtual controllers (DS4Windows, reWASD, another pescoop), then reconnect the room", pluginErr, vigemTargetsMax))
	}

	// Wait for PnP to bring the device online (driver 1.17+).
	// Older drivers reject this IOCTL; that is fine, the pad
	// still appears, just without the readiness guarantee.
	ready := encodeSerialRequest(p.serial)
	if err := p.ioctl(ioctlWaitDeviceReady, ready[:]); err != nil {
		if errno, ok := err.(syscall.Errno); !ok || errno != errorInvalidParameter {
			unplug := encodeSerialRequest(p.serial)
			_ = p.ioctl(ioctlUnplugTarget, unplug[:])
			return fail(fmt.Errorf("the virtual pad was created but never became ready (%v). Fix: restart pescoop; if it keeps happening, reinstall ViGEmBus 1.22.0 and restart Windows", err))
		}
	}

	if err := p.Submit(Neutral); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

// openBusDevice enumerates the ViGEmBus device interface via
// SetupAPI and opens the first instance that answers.
func openBusDevice() (syscall.Handle, error) {
	setupapi := systemDLL("setupapi.dll")
	getClassDevs := setupapi.NewProc("SetupDiGetClassDevsW")
	enumInterfaces := setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	getDetail := setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	destroyList := setupapi.NewProc("SetupDiDestroyDeviceInfoList")

	notInstalled := fmt.Errorf("the ViGEmBus virtual controller driver is not installed, so your friend's inputs cannot reach PES as player 2. Fix: install ViGEmBus 1.22.0 separately (the pescoop download is just the exe and does not include the driver), restart Windows if asked, then reconnect the room. No ViGEmClient.dll is needed; pescoop talks to the driver directly")

	set, _, _ := getClassDevs.Call(uintptr(unsafe.Pointer(&vigemGUID)), 0, 0,
		digcfPresent|digcfDeviceInterface)
	runtime.KeepAlive(&vigemGUID)
	if set == ^uintptr(0) { // INVALID_HANDLE_VALUE
		return 0, notInstalled
	}
	defer destroyList.Call(set)

	for index := uintptr(0); ; index++ {
		ifd := spDeviceInterfaceData{cbSize: uint32(unsafe.Sizeof(spDeviceInterfaceData{}))}
		r1, _, _ := enumInterfaces.Call(set, 0,
			uintptr(unsafe.Pointer(&vigemGUID)), index,
			uintptr(unsafe.Pointer(&ifd)))
		runtime.KeepAlive(&ifd)
		if r1 == 0 {
			break // no more interfaces
		}
		var needed uint32
		getDetail.Call(set, uintptr(unsafe.Pointer(&ifd)), 0, 0,
			uintptr(unsafe.Pointer(&needed)), 0)
		runtime.KeepAlive(&ifd)
		if needed < 6 {
			continue
		}
		buf := make([]byte, needed)
		// SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize: 8 on amd64.
		binary.LittleEndian.PutUint32(buf, 8)
		r1, _, _ = getDetail.Call(set, uintptr(unsafe.Pointer(&ifd)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(needed),
			uintptr(unsafe.Pointer(&needed)), 0)
		runtime.KeepAlive(&ifd)
		runtime.KeepAlive(buf)
		if r1 == 0 {
			continue
		}
		path := decodeUTF16Path(buf[4:])
		pathPtr, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		handle, err := syscall.CreateFile(pathPtr,
			genericRead|genericWrite, fileShareRW, nil, openExisting,
			fileAttributeNormal|fileFlagNoBuffering|fileFlagWriteThrough|fileFlagOverlapped, 0)
		if err == nil {
			return handle, nil
		}
	}
	return 0, notInstalled
}

// decodeUTF16Path reads a NUL-terminated UTF-16LE device path.
func decodeUTF16Path(b []byte) string {
	u16 := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if c == 0 {
			break
		}
		u16 = append(u16, c)
	}
	return syscall.UTF16ToString(u16)
}
