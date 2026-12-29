package controller

import (
	"testing"
	"time"

	"pescoop/internal/netplay"
)

var benchPad = PadState{Buttons: netplay.ButtonA | netplay.ButtonRB,
	LX: -20000, LY: 25000, RX: 9000, RY: -9000, LT: 120, RT: 200}

func BenchmarkNormalize(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = Normalize(benchPad)
	}
}

func BenchmarkEncodeXUSB(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = EncodeXUSB(benchPad)
	}
}

func BenchmarkEncodeSubmitReport(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = encodeSubmitReport(1, benchPad)
	}
}

// One full engine tick: poll + send + drain + submit, the 60Hz
// hot path on both PCs.
func BenchmarkEngineStep(b *testing.B) {
	src := &fakeSource{pad: benchPad, connected: true}
	sink := &fakeSink{}
	remote := make(chan netplay.Frame, 1)
	e := NewEngine(src, sink, func(netplay.Frame) error { return nil },
		remote, Options{Player: 1})
	now := time.Unix(1000, 0)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		remote <- netplay.Frame{Seq: uint32(i + 1),
			Pad: PadState{LX: int16(i % 30000)}}
		e.Step(now)
	}
}
