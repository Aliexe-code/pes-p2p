package netplay

import (
	"strings"
	"testing"
	"time"
)

func TestPopOrRepeatDoesNotLoseReadyFrames(t *testing.T) {
	j := NewJitterBuffer(16)
	for seq := uint32(1); seq <= 3; seq++ {
		j.Push(Frame{Seq: seq, Pad: PadState{Buttons: uint16(seq)}})
	}
	for want := uint32(1); want <= 3; want++ {
		f, repeated := j.PopOrRepeat()
		if repeated || f.Seq != want {
			t.Fatalf("got seq=%d repeated=%v, want %d", f.Seq, repeated, want)
		}
	}
}

func TestJitterRejectsFarFutureSequence(t *testing.T) {
	j := NewJitterBuffer(8)
	j.Push(Frame{Seq: 1})
	j.Push(Frame{Seq: 1_000_000})
	if j.Depth() != 1 || j.Dropped() != 1 {
		t.Fatalf("depth=%d dropped=%d, want 1/1", j.Depth(), j.Dropped())
	}
}

func TestDecodeRejectsOversizedNameAndFrameCount(t *testing.T) {
	raw, err := EncodePacket(Packet{Kind: KindHello, Name: strings.Repeat("x", 500)})
	if err == nil {
		if _, err := DecodePacket(raw); err == nil {
			t.Fatal("oversized hello name accepted")
		}
	}
	raw, _ = EncodePacket(Packet{Kind: KindInput, Frames: []Frame{{Seq: 1}}})
	raw[7] = 17 // count beyond maxFrames, length also short
	if _, err := DecodePacket(raw); err == nil {
		t.Fatal("frame count beyond max accepted")
	}
}

func TestPongWithForgedOldTimestampIgnored(t *testing.T) {
	est := rttEstimator{}
	est.update(20 * time.Millisecond)
	// Peer.handlePong must validate against an outstanding ping.
	p := &Peer{}
	p.handlePong(Packet{Kind: KindPong, Seq: 42, SentAt: time.Now().Add(-time.Hour)})
	if p.est.seen {
		t.Fatal("forged pong polluted RTT estimator")
	}
	_ = est
}

func TestReadRecordingBounded(t *testing.T) {
	big := strings.NewReader(strings.Repeat("{}\n", 2000000))
	if _, err := ReadRecording(big); err == nil {
		t.Fatal("unbounded recording accepted")
	}
}
