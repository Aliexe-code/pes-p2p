package netplay

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// Creator-authoritative live sync (ADR-0002). Connected inputs alone
// do NOT put both PCs in the same match: each PES instance runs its
// own simulation. The creator owns the match epoch: ScheduleSyncStart
// picks a future start instant, both dashboards count down to it, both
// players confirm kick-off at zero, and input frames are aligned to
// that epoch with the lockstep delay actually applied (controller
// engine). State checkpoints then prove live whether both games still
// agree; mismatch = DESYNC, restart from the same save.

func stateMatch(local, remote string, localSeq, remoteSeq uint32) string {
	if local == "" || remote == "" || localSeq != remoteSeq {
		return "unknown"
	}
	if local == remote {
		return "match"
	}
	return "DESYNC"
}

// ScheduleSyncStart is creator-only: start in delay (default 3s,
// clamped 1-10s so the packet + human reaction fit). Retransmitted
// 5x over 500ms; UDP loss of one copy must not split the start.
func (p *Peer) ScheduleSyncStart(delay time.Duration) (uint32, time.Time, error) {
	if p.role != "creator" {
		return 0, time.Time{}, fmt.Errorf("only the room creator starts the synced match. Fix: creator presses Sync start, joiner watches the countdown")
	}
	if delay < time.Second {
		delay = 3 * time.Second
	}
	if delay > 10*time.Second {
		delay = 10 * time.Second
	}
	start := time.Now().Add(delay)
	p.mu.Lock()
	p.syncEpoch++
	epoch := p.syncEpoch
	p.syncStartAt, p.syncAcked = start, false
	connected := p.connectedLocked()
	p.mu.Unlock()
	if !connected {
		return 0, time.Time{}, fmt.Errorf("friend is not connected yet, synced start would start alone. Fix: wait for Connected + ping, then Sync start")
	}
	pkt := Packet{Kind: KindSyncStart, Seq: epoch, StartAt: start}
	if err := p.send(pkt); err != nil {
		return 0, time.Time{}, err
	}
	go func() {
		for i := 0; i < 4; i++ {
			time.Sleep(125 * time.Millisecond)
			_ = p.send(pkt)
		}
	}()
	return epoch, start, nil
}

func (p *Peer) handleSyncStart(pkt Packet) {
	// Joiner clock differs from creator clock: correct by half the
	// measured RTT (packet spent ~RTT/2 in flight). Residual error
	// is clock skew + jitter, shown honestly in docs; both humans
	// still confirm at their local zero.
	p.mu.Lock()
	half := p.est.rtt / 2
	if pkt.Seq >= p.syncEpoch {
		p.syncEpoch = pkt.Seq
		p.syncStartAt = pkt.StartAt.Add(-half)
		p.syncAcked = true
	}
	epoch, start := p.syncEpoch, p.syncStartAt
	p.mu.Unlock()
	_ = p.send(Packet{Kind: KindSyncAck, Seq: epoch, StartAt: start})
}

// SyncStartAt returns the current authoritative epoch/start.
func (p *Peer) SyncStartAt() (uint32, time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.syncEpoch, p.syncStartAt
}

// SendStateCheckpoint exchanges a hash of live game state (score,
// clock, ball, from memscan when addresses are known; until then the
// input-chain head). Same seq + same hash on both = same match.
func (p *Peer) SendStateCheckpoint(seq uint32, state []byte) error {
	h := sha256.Sum256(state)
	p.mu.Lock()
	p.stateSeq, p.stateLocal = seq, fmt.Sprintf("%x", h[:8])
	p.mu.Unlock()
	return p.send(Packet{Kind: KindState, Seq: seq, Hash: h, HasHash: true})
}

// StateHash builds the canonical checkpoint payload.
func StateHash(epoch, frame uint32, scoreHome, scoreAway int32, clockSeconds int32, ballX, ballY float32) []byte {
	b := make([]byte, 0, 28)
	b = binary.BigEndian.AppendUint32(b, epoch)
	b = binary.BigEndian.AppendUint32(b, frame)
	b = binary.BigEndian.AppendUint32(b, uint32(scoreHome))
	b = binary.BigEndian.AppendUint32(b, uint32(scoreAway))
	b = binary.BigEndian.AppendUint32(b, uint32(clockSeconds))
	b = binary.BigEndian.AppendUint32(b, math.Float32bits(ballX))
	b = binary.BigEndian.AppendUint32(b, math.Float32bits(ballY))
	return b
}
