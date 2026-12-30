package controller

import (
	"context"
	"time"

	"pescoop/internal/netplay"
)

// StartBridge wires controllers to a netplay peer and runs the
// engine on one bounded goroutine until ctx is cancelled (the
// caller then calls Engine.Close; Run also closes on cancel).
//
// Order matters: the local pad is opened BEFORE the virtual pad
// is created. XInput enumerates the virtual pad like real
// hardware, so scanning afterwards could pick our own virtual
// pad as "local" and feed the friend's inputs back to them.
//
// Neither half failing stops the room: the engine degrades to
// neutral sends and/or no injection, and Status explains the fix.
func StartBridge(ctx context.Context, peer *netplay.Peer) *Engine {
	src, srcErr := OpenLocal(-1)
	sink, sinkErr := OpenVirtual()
	opts := Options{Player: peer.Player(), DelayFunc: func() int { return peer.Stats().DelayFrames }}
	if srcErr != nil {
		src, opts.SourceError = nil, srcErr.Error()
	}
	if sinkErr != nil {
		sink, opts.SinkError = nil, sinkErr.Error()
	}
	e := NewEngine(src, sink, peer.SendFrame, peer.Frames(), opts)
	go e.Run(ctx)
	go alignAtSyncEpoch(ctx, peer, e)
	return e
}

// alignAtSyncEpoch resets frame numbering on BOTH PCs at the
// creator-authoritative countdown zero (ADR-0002).
func alignAtSyncEpoch(ctx context.Context, peer *netplay.Peer, e *Engine) {
	var doneEpoch uint32
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			epoch, start := peer.SyncStartAt()
			if epoch != 0 && epoch != doneEpoch && !start.IsZero() && !now.Before(start) {
				doneEpoch = epoch
				e.Align()
			}
		}
	}
}
