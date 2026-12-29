package controller

import (
	"bytes"
	"encoding/binary"
	"testing"

	"pescoop/internal/netplay"
)

// The ViGEmBus wire protocol (BusShared.h): CTL_CODE with
// FILE_DEVICE_BUS_EXTENDER (0x2A), METHOD_BUFFERED, FILE_WRITE_DATA.
func TestViGEmIOCTLCodes(t *testing.T) {
	cases := map[string]struct{ got, want uint32 }{
		"plugin":  {ioctlPluginTarget, 0x2AA004},
		"unplug":  {ioctlUnplugTarget, 0x2AA008},
		"version": {ioctlCheckVersion, 0x2AA00C},
		"ready":   {ioctlWaitDeviceReady, 0x2AA010},
		"submit":  {ioctlSubmitReport, 0x2AA808}, // function 0x801+0x201
	}
	for name, c := range cases {
		if c.got != c.want {
			t.Fatalf("%s ioctl = %#x, want %#x", name, c.got, c.want)
		}
	}
}

func TestViGEmPayloadsExact(t *testing.T) {
	// Plugin: Size=16, SerialNo, TargetType=0 (Xbox360Wired),
	// VendorId=0x045E, ProductId=0x028E (real Xbox 360 pad IDs).
	plugin := encodePluginTarget(3)
	want := make([]byte, 16)
	binary.LittleEndian.PutUint32(want[0:], 16)
	binary.LittleEndian.PutUint32(want[4:], 3)
	binary.LittleEndian.PutUint32(want[8:], 0)
	binary.LittleEndian.PutUint16(want[12:], 0x045E)
	binary.LittleEndian.PutUint16(want[14:], 0x028E)
	if !bytes.Equal(plugin[:], want) {
		t.Fatalf("plugin payload % x, want % x", plugin, want)
	}

	// Submit: Size=20, SerialNo, then the 12-byte XUSB report.
	submit := encodeSubmitReport(1, PadState{Buttons: netplay.ButtonA})
	if len(submit) != 20 ||
		binary.LittleEndian.Uint32(submit[0:]) != 20 ||
		binary.LittleEndian.Uint32(submit[4:]) != 1 ||
		!bytes.Equal(submit[8:], []byte{0x00, 0x10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("submit payload % x", submit)
	}

	for name, payload := range map[string][8]byte{
		"unplug":  encodeSerialRequest(7),
		"version": encodeCheckVersion(),
	} {
		if binary.LittleEndian.Uint32(payload[0:]) != 8 {
			t.Fatalf("%s size field: % x", name, payload)
		}
	}
	serial := encodeSerialRequest(7)
	if binary.LittleEndian.Uint32(serial[4:]) != 7 {
		t.Fatal("serial request carries wrong serial")
	}
	version := encodeCheckVersion()
	if binary.LittleEndian.Uint32(version[4:]) != vigemCommonVersion {
		t.Fatal("check-version carries wrong protocol version")
	}
}
