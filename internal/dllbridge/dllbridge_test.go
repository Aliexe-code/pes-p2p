package dllbridge

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestPacketRoundTrip(t *testing.T) {
	p := Packet{Kind: KindFrame, Seq: 42, Frame: 123456, TickMS: 987654, Polls: 123400, StateHash: 0xdeadbeef, Buttons: 0x1000, LX: -100, LY: 200}
	b := p.Encode()
	if len(b) != PacketSize {
		t.Fatalf("size %d want %d", len(b), PacketSize)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if got != p {
		t.Fatalf("got %+v want %+v", got, p)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("short"), make([]byte, PacketSize)} {
		if _, err := Decode(b); err == nil {
			t.Fatalf("accepted %q", b)
		}
	}
	bad := Packet{Kind: Kind(99)}.Encode()
	if _, err := Decode(bad); err == nil {
		t.Fatal("accepted unknown kind")
	}
}

func TestListenerTracksDLL(t *testing.T) {
	l, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.Serve(ctx)
	if l.Status().Connected {
		t.Fatal("connected before any packet")
	}
	c, err := net.Dial("udp", l.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write(Packet{Kind: KindHello, Seq: 1}.Encode())
	_, _ = c.Write(Packet{Kind: KindFrame, Seq: 2, Frame: 600, Polls: 590}.Encode())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := l.Status()
		if st.Connected && st.Frame == 600 && st.Packets == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("status %+v", l.Status())
}
