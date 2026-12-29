package controller

import "encoding/binary"

// ViGEmBus client protocol, spoken directly to the kernel driver
// with DeviceIoControl (vigem_windows.go). This is the same
// protocol ViGEmClient.dll wraps (BusShared.h in the ViGEm
// project): stable since the driver was retired at 1.22.0, and
// reimplementing the handful of IOCTLs keeps pescoop a single
// static binary with no client DLL to bundle, version, or trust.
// The driver itself still has to be installed (installer bundles
// ViGEmBus 1.22.0); OpenVirtual explains that in plain language
// when it is missing.

// The bus device interface is GUID_DEVINTERFACE_BUSENUM_VIGEM
// {96E42B22-F5E9-42F8-B043-ED0F932F014F} (vigem_windows.go).

// vigemCommonVersion is VIGEM_COMMON_VERSION, the protocol version
// the CHECK_VERSION handshake expects.
const vigemCommonVersion = 0x0001

// Xbox 360 wired target identity: a real wired 360 pad's USB IDs,
// so PES/XInput treat the virtual pad exactly like hardware.
const (
	vigemTargetXbox360Wired = 0
	xbox360VendorID         = 0x045E
	xbox360ProductID        = 0x028E
	vigemTargetsMax         = 16 // serial-number search ceiling
)

// ctlCode is the Windows CTL_CODE macro: device type, access,
// function, method packed into one IOCTL code.
func ctlCode(device, function, method, access uint32) uint32 {
	return device<<16 | access<<14 | function<<2 | method
}

const (
	fileDeviceBusExtender = 0x2A // FILE_DEVICE_BUS_EXTENDER
	methodBuffered        = 0
	fileReadData          = 0x0001
	fileWriteData         = 0x0002
	ioctlVigemBase        = 0x801
)

// Bus IOCTLs (all METHOD_BUFFERED, write access unless noted).
var (
	ioctlPluginTarget    = ctlCode(fileDeviceBusExtender, ioctlVigemBase+0x000, methodBuffered, fileWriteData)
	ioctlUnplugTarget    = ctlCode(fileDeviceBusExtender, ioctlVigemBase+0x001, methodBuffered, fileWriteData)
	ioctlCheckVersion    = ctlCode(fileDeviceBusExtender, ioctlVigemBase+0x002, methodBuffered, fileWriteData)
	ioctlWaitDeviceReady = ctlCode(fileDeviceBusExtender, ioctlVigemBase+0x003, methodBuffered, fileWriteData)
	ioctlSubmitReport    = ctlCode(fileDeviceBusExtender, ioctlVigemBase+0x201, methodBuffered, fileWriteData)
)

// Every payload starts with its own size, then the target serial
// number (1..16, assigned by trying plugin until one succeeds).

// encodePluginTarget is VIGEM_PLUGIN_TARGET (16 bytes).
func encodePluginTarget(serial uint32) [16]byte {
	var b [16]byte
	binary.LittleEndian.PutUint32(b[0:], 16)
	binary.LittleEndian.PutUint32(b[4:], serial)
	binary.LittleEndian.PutUint32(b[8:], vigemTargetXbox360Wired)
	binary.LittleEndian.PutUint16(b[12:], xbox360VendorID)
	binary.LittleEndian.PutUint16(b[14:], xbox360ProductID)
	return b
}

// encodeSerialRequest is VIGEM_UNPLUG_TARGET /
// VIGEM_WAIT_DEVICE_READY (8 bytes: size + serial).
func encodeSerialRequest(serial uint32) [8]byte {
	var b [8]byte
	binary.LittleEndian.PutUint32(b[0:], 8)
	binary.LittleEndian.PutUint32(b[4:], serial)
	return b
}

// encodeCheckVersion is VIGEM_CHECK_VERSION (8 bytes).
func encodeCheckVersion() [8]byte {
	var b [8]byte
	binary.LittleEndian.PutUint32(b[0:], 8)
	binary.LittleEndian.PutUint32(b[4:], vigemCommonVersion)
	return b
}

// encodeSubmitReport is XUSB_SUBMIT_REPORT (20 bytes: size,
// serial, 12-byte XUSB report).
func encodeSubmitReport(serial uint32, p PadState) [20]byte {
	var b [20]byte
	binary.LittleEndian.PutUint32(b[0:], 20)
	binary.LittleEndian.PutUint32(b[4:], serial)
	report := EncodeXUSB(p)
	copy(b[8:], report[:])
	return b
}
