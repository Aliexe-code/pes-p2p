package netplay

import (
	"context"
	"testing"
	"time"
)

func TestSyncStartPacketRoundTrip(t *testing.T) {
	start := time.Unix(1700000000, 123)
	raw, err := EncodePacket(Packet{Kind: KindSyncStart, Token: 7, Player: 1, Seq: 3, StartAt: start})
	if err != nil {
		t.Fatal(err)
	}
	p, err := DecodePacket(raw)
	if err != nil || p.Kind != KindSyncStart || p.Seq != 3 || !p.StartAt.Equal(start) {
		t.Fatalf("round trip %+v err %v", p, err)
	}
}

func TestCreatorAuthoritativeSyncAndStateCheckpoint(t *testing.T) {
	ctx := context.Background()
	creator, err := CreateWithOptions(ctx, "127.0.0.1:0", "Ali", Options{DisableSTUN: true, DisablePortMap: true})
	if err != nil {
		t.Fatal(err)
	}
	defer creator.Close()
	joiner, err := Join(ctx, creator.RoomCode(), "Mohamad")
	if err != nil {
		t.Fatal(err)
	}
	defer joiner.Close()
	deadline := time.Now().Add(3 * time.Second)
	for !(creator.Stats().Connected && joiner.Stats().Connected) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, _, err := joiner.ScheduleSyncStart(2 * time.Second); err == nil {
		t.Fatal("joiner must not schedule authoritative start")
	}
	epoch, start, err := creator.ScheduleSyncStart(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for {
		je, js := joiner.SyncStartAt()
		if je == epoch && !js.IsZero() && creator.Stats().SyncAcked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync not acked epoch %d/%d start %v ack %v", je, epoch, js, creator.Stats().SyncAcked)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d := start.Sub(time.Now()); d < time.Second || d > 3*time.Second {
		t.Fatalf("start delta %v", d)
	}
	state := StateHash(epoch, 600, 1, 0, 600, 0.5, -0.25)
	if err := creator.SendStateCheckpoint(600, state); err != nil {
		t.Fatal(err)
	}
	if err := joiner.SendStateCheckpoint(600, state); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for creator.Stats().StateMatch != "match" || joiner.Stats().StateMatch != "match" {
		if time.Now().After(deadline) {
			t.Fatalf("state match creator=%+v joiner=%+v", creator.Stats(), joiner.Stats())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Divergent state at same seq must read DESYNC.
	_ = joiner.SendStateCheckpoint(601, StateHash(epoch, 601, 2, 0, 601, 9, 9))
	_ = creator.SendStateCheckpoint(601, StateHash(epoch, 601, 1, 0, 601, 0, 0))
	deadline = time.Now().Add(2 * time.Second)
	for creator.Stats().StateMatch != "DESYNC" {
		if time.Now().After(deadline) {
			t.Fatalf("want DESYNC got %+v", creator.Stats())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
