package netplay

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestPacketRoundTripRedundantFrames(t *testing.T) {
	frames := []Frame{
		{Seq: 41, At: time.Unix(100, 5), Player: 2, Pad: PadState{Buttons: ButtonA | ButtonRB, LX: -12000, LY: 30000, RX: 1, RY: -2, LT: 9, RT: 255}},
		{Seq: 42, At: time.Unix(100, 6), Player: 2, Pad: PadState{Buttons: ButtonB}},
	}
	b, err := EncodePacket(Packet{Kind: KindInput, Token: 77, Player: 2, Seq: 42, SentAt: frames[1].At, Frames: frames})
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodePacket(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Token != 77 || len(got.Frames) != 2 || got.Frames[0].Pad != frames[0].Pad || got.Frames[1].Seq != 42 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if _, err := DecodePacket([]byte("nope")); err == nil || !strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("bad packet error not friendly: %v", err)
	}
}

func TestJitterBufferOrdersDedupesAndRepeatsMissing(t *testing.T) {
	j := NewJitterBuffer(64)
	j.Push(Frame{Seq: 10, Pad: PadState{Buttons: ButtonA}})
	j.Push(Frame{Seq: 12, Pad: PadState{Buttons: ButtonB}})
	j.Push(Frame{Seq: 12, Pad: PadState{Buttons: ButtonX}}) // duplicate ignored
	if got := j.PopReady(); len(got) != 1 || got[0].Seq != 10 {
		t.Fatalf("ready = %+v", got)
	}
	// Frame 11 missing: lockstep must not stall forever; repeat last.
	f, repeated := j.PopOrRepeat()
	if !repeated || f.Seq != 11 || f.Pad.Buttons != ButtonA {
		t.Fatalf("repeat = %+v repeated=%v", f, repeated)
	}
	if got := j.PopReady(); len(got) != 1 || got[0].Pad.Buttons != ButtonB {
		t.Fatalf("after repeat ready = %+v", got)
	}
	if j.Duplicates() != 1 || j.Repeats() != 1 {
		t.Fatalf("stats dup=%d repeats=%d", j.Duplicates(), j.Repeats())
	}
}

func TestLockstepDelayFrames(t *testing.T) {
	cases := []struct {
		rtt  time.Duration
		want int
	}{{0, 2}, {20 * time.Millisecond, 2}, {60 * time.Millisecond, 3}, {120 * time.Millisecond, 5}, {time.Second, 12}}
	for _, c := range cases {
		if got := DelayFrames(c.rtt, FrameDuration); got != c.want {
			t.Fatalf("rtt %s delay=%d want %d", c.rtt, got, c.want)
		}
	}
}

func TestRoomCodeRoundTrip(t *testing.T) {
	code, err := EncodeRoomCode(Room{IP: "192.168.1.20", Port: 27513, Token: 123456})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, "PES-") {
		t.Fatalf("code %q", code)
	}
	got, err := DecodeRoomCode(strings.ToLower(code))
	if err != nil {
		t.Fatal(err)
	}
	if got.IP != "192.168.1.20" || got.Port != 27513 || got.Token != 123456 {
		t.Fatalf("room %+v", got)
	}
	if _, err := DecodeRoomCode("PES-XXXX"); err == nil || !strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("bad code error: %v", err)
	}
}

func TestTwoPeersExchangeInputsAndPing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := Create(ctx, "127.0.0.1:0", "Ali")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	guest, err := Join(ctx, host.RoomCode(), "Friend")
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !(host.Stats().Connected && guest.Stats().Connected) {
		time.Sleep(10 * time.Millisecond)
	}
	if !host.Stats().Connected || !guest.Stats().Connected {
		t.Fatalf("not connected host=%+v guest=%+v", host.Stats(), guest.Stats())
	}
	if err := guest.SendFrame(Frame{Seq: 1, At: time.Now(), Player: 2, Pad: PadState{Buttons: ButtonA, LX: 100}}); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-host.Frames():
		if f.Seq != 1 || f.Pad.Buttons != ButtonA {
			t.Fatalf("frame %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("host received no input frame")
	}
	if err := guest.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && guest.Stats().PingMS <= 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if guest.Stats().PingMS <= 0 {
		t.Fatalf("no ping measured: %+v", guest.Stats())
	}
}

func TestRecorderReplayAndCheckpointMismatch(t *testing.T) {
	var buf bytes.Buffer
	rec := NewRecorder(&buf)
	chain := NewCheckpointChain()
	for i := uint32(1); i <= 3; i++ {
		f := Frame{Seq: i, At: time.Unix(int64(i), 0), Player: 1, Pad: PadState{Buttons: uint16(i)}}
		if err := rec.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
		cp := chain.Add(f)
		if err := rec.WriteCheckpoint(cp); err != nil {
			t.Fatal(err)
		}
	}
	events, err := ReadRecording(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 6 {
		t.Fatalf("events=%d", len(events))
	}
	// Same inputs on the other PC must produce the same checkpoint chain.
	other := NewCheckpointChain()
	for _, e := range events {
		if e.Frame != nil {
			cp := other.Add(*e.Frame)
			if e.Checkpoint != nil {
				t.Fatal("frame event carries checkpoint")
			}
			_ = cp
		}
	}
	if other.Head() != chain.Head() {
		t.Fatal("identical inputs produced different checkpoint heads")
	}
	bad := NewCheckpointChain()
	bad.Add(Frame{Seq: 1, Player: 1, Pad: PadState{Buttons: 99}})
	if bad.Head() == chain.Head() {
		t.Fatal("different inputs must change checkpoint head")
	}
	if err := VerifyCheckpoints(events, chain); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkEncodeDecodePacket(b *testing.B) {
	frames := make([]Frame, 8)
	for i := range frames {
		frames[i] = Frame{Seq: uint32(i), Player: 2, Pad: PadState{Buttons: ButtonA, LX: 1234}}
	}
	p := Packet{Kind: KindInput, Token: 1, Player: 2, Seq: 7, SentAt: time.Now(), Frames: frames}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		raw, err := EncodePacket(p)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := DecodePacket(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkJitterPushPop(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		j := NewJitterBuffer(128)
		for s := uint32(0); s < 60; s++ {
			j.Push(Frame{Seq: s, Pad: PadState{Buttons: ButtonA}})
		}
		_ = j.PopReady()
	}
}
