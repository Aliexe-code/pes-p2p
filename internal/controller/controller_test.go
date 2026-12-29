package controller

import (
	"testing"
	"time"

	"pescoop/internal/netplay"
)

func TestNormalizeDeadzoneTriggerAndMask(t *testing.T) {
	in := PadState{
		Buttons: netplay.ButtonA | 0x0800, // 0x0800 is not a real button bit
		LX:      LeftDeadzone,             // at the edge: still dead
		LY:      -LeftDeadzone - 1,        // just outside: kept as-is
		RX:      RightDeadzone - 1,
		RY:      32767,
		LT:      TriggerThreshold - 1,
		RT:      TriggerThreshold,
	}
	got := Normalize(in)
	want := PadState{
		Buttons: netplay.ButtonA,
		LX:      0,
		LY:      -LeftDeadzone - 1,
		RX:      0,
		RY:      32767,
		LT:      0,
		RT:      TriggerThreshold,
	}
	if got != want {
		t.Fatalf("Normalize(%+v) = %+v, want %+v", in, got, want)
	}
	// Idempotent: both PCs may normalize the same state safely.
	if again := Normalize(got); again != got {
		t.Fatalf("Normalize not idempotent: %+v -> %+v", got, again)
	}
	if !IsNeutral(Normalize(PadState{LX: 100, LT: 3})) {
		t.Fatal("small stick/trigger noise should normalize to neutral")
	}
	if IsNeutral(got) {
		t.Fatal("deflected pad reported neutral")
	}
}

func TestFromRawMapsXInputLayout(t *testing.T) {
	got := FromRaw(netplay.ButtonRB|netplay.ButtonDPadUp, 200, 0, -20000, 20000, 0, -32768)
	want := PadState{Buttons: netplay.ButtonRB | netplay.ButtonDPadUp,
		LT: 200, LX: -20000, LY: 20000, RY: -32768}
	if got != want {
		t.Fatalf("FromRaw = %+v, want %+v", got, want)
	}
}

func TestXUSBReportExactBytesAndRoundTrip(t *testing.T) {
	// A alone: wButtons little-endian 0x1000, everything else zero.
	if got := EncodeXUSB(PadState{Buttons: netplay.ButtonA}); got != [12]byte{0x00, 0x10} {
		t.Fatalf("EncodeXUSB(A) = % x", got)
	}
	p := PadState{Buttons: netplay.ButtonB | netplay.ButtonLB, LT: 9, RT: 255,
		LX: -12000, LY: 30000, RX: 1, RY: -2}
	enc := EncodeXUSB(p)
	// Layout: buttons, LT, RT, LX, LY, RX, RY — all little-endian.
	if enc[2] != 9 || enc[3] != 255 {
		t.Fatalf("triggers at wrong offset: % x", enc)
	}
	if back := DecodeXUSB(enc); back != p {
		t.Fatalf("round trip %+v -> % x -> %+v", p, enc, back)
	}
	if DecodeXUSB(EncodeXUSB(Neutral)) != Neutral {
		t.Fatal("neutral round trip failed")
	}
}

func TestFrameMapping(t *testing.T) {
	at := time.Unix(100, 5)
	p := PadState{Buttons: netplay.ButtonX, LX: 12345}
	f := ToFrame(p, 41, 2, at)
	if f.Seq != 41 || f.Player != 2 || !f.At.Equal(at) || f.Pad != p {
		t.Fatalf("ToFrame = %+v", f)
	}
	if FromFrame(f) != p {
		t.Fatalf("FromFrame = %+v", FromFrame(f))
	}
}
