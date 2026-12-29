// Package controller is the bounded context between real/virtual
// gamepads and netplay frames (ticket .scratch/netplay/02,
// docs/virtual-controller.md).
//
// Each PC: the local XInput pad is read at 60Hz and sent to the
// friend; the friend's frames are fed to a virtual Xbox 360 pad
// (ViGEmBus) that PES 2013 sees as the other player. Same team:
// creator player 1, joiner player 2.
//
// Platform split: mapping, the ViGEmBus wire protocol, and the
// engine state machine are pure Go and tested on any OS. The actual
// device access is build-tagged Windows code using only the stdlib
// (syscall lazy DLLs, no cgo, no dependencies): XInputGetState for
// reading, and direct DeviceIoControl to the ViGEmBus driver for
// injection — the same IOCTL protocol ViGEmClient.dll issues
// internally, so no client DLL has to be bundled or trusted.
//
// Safety rule (docs/virtual-controller.md): a stuck deflected stick
// is the classic failure. On disconnect, remote silence, context
// cancel, or close, the virtual pad is submitted neutral first.
package controller

import (
	"encoding/binary"
	"time"

	"pescoop/internal/netplay"
)

// PadState is the shared controller snapshot (netplay wire type).
// Buttons use the XInput bit layout (netplay.ButtonA etc.).
type PadState = netplay.PadState

// Neutral is the all-released pad: no buttons, centred sticks.
var Neutral PadState

// FrameInterval is the 60Hz poll/submit cadence, one game frame.
const FrameInterval = netplay.FrameDuration

// XInput recommended deadzones/threshold (XINPUT_GAMEPAD docs).
// Applied once when the local pad is read, identically on both PCs,
// before framing — so both games see the same values.
const (
	LeftDeadzone     = 7849
	RightDeadzone    = 8689
	TriggerThreshold = 30
)

// buttonMask is every real XInput button bit (including Guide,
// which XInputGetState never reports but a virtual pad accepts).
// Anything else in a frame is noise and is dropped.
const buttonMask uint16 = 0xF3FF // Guide (0x0400) excluded: remote must not toggle Game Bar

// Normalize drops unknown button bits, zeroes sticks inside their
// deadzone, and zeroes triggers below the threshold. Values outside
// are kept exactly as read (PES applies its own sensitivity), which
// makes Normalize idempotent: applying it on both PCs is safe.
func Normalize(p PadState) PadState {
	p.Buttons &= buttonMask
	p.LX = deadzone(p.LX, LeftDeadzone)
	p.LY = deadzone(p.LY, LeftDeadzone)
	p.RX = deadzone(p.RX, RightDeadzone)
	p.RY = deadzone(p.RY, RightDeadzone)
	if p.LT < TriggerThreshold {
		p.LT = 0
	}
	if p.RT < TriggerThreshold {
		p.RT = 0
	}
	return p
}

func deadzone(v int16, zone int16) int16 {
	if v >= -zone && v <= zone {
		return 0
	}
	return v
}

// FromRaw maps one raw XINPUT_GAMEPAD reading to a normalized
// PadState ready to frame.
func FromRaw(buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) PadState {
	return Normalize(PadState{Buttons: buttons, LT: lt, RT: rt,
		LX: lx, LY: ly, RX: rx, RY: ry})
}

// IsNeutral reports whether the pad is fully released/centred.
func IsNeutral(p PadState) bool { return p == Neutral }

// ToFrame wraps a pad state as the netplay frame for one tick.
func ToFrame(p PadState, seq uint32, player uint8, at time.Time) netplay.Frame {
	return netplay.Frame{Seq: seq, At: at, Player: player, Pad: p}
}

// FromFrame extracts the pad state a remote frame carries.
func FromFrame(f netplay.Frame) PadState { return f.Pad }

// EncodeXUSB encodes the 12-byte XUSB report a virtual Xbox 360
// pad is fed: wButtons, bLeftTrigger, bRightTrigger, then the four
// stick axes, all little-endian — byte-identical to XINPUT_GAMEPAD.
func EncodeXUSB(p PadState) [12]byte {
	var b [12]byte
	binary.LittleEndian.PutUint16(b[0:], p.Buttons)
	b[2], b[3] = p.LT, p.RT
	binary.LittleEndian.PutUint16(b[4:], uint16(p.LX))
	binary.LittleEndian.PutUint16(b[6:], uint16(p.LY))
	binary.LittleEndian.PutUint16(b[8:], uint16(p.RX))
	binary.LittleEndian.PutUint16(b[10:], uint16(p.RY))
	return b
}

// DecodeXUSB is EncodeXUSB's inverse (tests, recordings, tooling).
func DecodeXUSB(b [12]byte) PadState {
	return PadState{
		Buttons: binary.LittleEndian.Uint16(b[0:]),
		LT:      b[2],
		RT:      b[3],
		LX:      int16(binary.LittleEndian.Uint16(b[4:])),
		LY:      int16(binary.LittleEndian.Uint16(b[6:])),
		RX:      int16(binary.LittleEndian.Uint16(b[8:])),
		RY:      int16(binary.LittleEndian.Uint16(b[10:])),
	}
}
