// Package netplay is pescoop's own peer-to-peer connection between
// the two players' PCs. No streaming, no third-party service: each
// PC runs its own PES 2013, and this package exchanges timestamped
// controller frames over UDP so both games can apply the same
// inputs on the same frame (delay-based lockstep).
//
// Lowest-latency design (docs/low-latency.md): small UDP packets
// only (no TCP, no Nagle, nothing to retransmit), STUN discovery
// on the room socket so the room code carries the public endpoint,
// both sides sending hello/ping every 250ms to punch and hold the
// NAT mapping, DSCP EF marking, small socket buffers (bufferbloat),
// jitter-aware lockstep delay, and adaptive input redundancy.
//
// Honest limit: lockstep only stays in sync if PES 2013 is
// deterministic for identical inputs. That is unproven until the
// two-PC determinism spike in docs/determinism-spike.md runs.
// Rollback is impossible without game state save/load, which a
// closed 2013 game does not expose; delay lockstep is the design.
package netplay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// FrameDuration is one 60 fps game frame.
const FrameDuration = time.Second / 60

// DefaultPort is the UDP port the room creator listens on. Fixed so
// it can be allowed through Windows Firewall / forwarded once.
const DefaultPort = 27513

const (
	// pingInterval is the NAT-keepalive + RTT sampling cadence.
	// 250ms keeps NAT mappings/filtering warm (many expire in
	// 30-120s, some aggressive ones sooner) and gives 4 RTT/jitter
	// samples a second, at 24 bytes a packet. Before connecting,
	// the joiner retransmits hello on this same tick.
	pingInterval = 250 * time.Millisecond
	// socketBufferSize caps kernel read/write queues at 64K. At
	// 60fps a redundant input packet is ~224 bytes (~13KB/s), so
	// even 64K is seconds of queue if it ever filled; bigger
	// buffers only add bufferbloat delay, never throughput here.
	socketBufferSize = 64 * 1024
	// dscpEFToS is DSCP Expedited Forwarding (46) in the IP ToS
	// byte: voice-class priority where QoS/SQM honours it.
	dscpEFToS = 46 << 2
	// Redundancy window (frames repeated per input packet, a
	// simple FEC): wide while the path is unknown/lossy, narrow
	// once it proves fast and clean, so packets stay small.
	redundancyWide   = 8
	redundancyNarrow = 4
)

// XInput button bits (same layout as XINPUT_GAMEPAD.wButtons).
const (
	ButtonDPadUp    uint16 = 0x0001
	ButtonDPadDown  uint16 = 0x0002
	ButtonDPadLeft  uint16 = 0x0004
	ButtonDPadRight uint16 = 0x0008
	ButtonStart     uint16 = 0x0010
	ButtonBack      uint16 = 0x0020
	ButtonLThumb    uint16 = 0x0040
	ButtonRThumb    uint16 = 0x0080
	ButtonLB        uint16 = 0x0100
	ButtonRB        uint16 = 0x0200
	ButtonA         uint16 = 0x1000
	ButtonB         uint16 = 0x2000
	ButtonX         uint16 = 0x4000
	ButtonY         uint16 = 0x8000
)

// PadState is one Xbox-style controller snapshot: exactly what a
// virtual XInput pad (ViGEmBus) will be fed on the other PC.
type PadState struct {
	Buttons uint16 `json:"buttons"`
	LX      int16  `json:"lx"`
	LY      int16  `json:"ly"`
	RX      int16  `json:"rx"`
	RY      int16  `json:"ry"`
	LT      uint8  `json:"lt"`
	RT      uint8  `json:"rt"`
}

// Frame is one player's input for one game frame.
type Frame struct {
	Seq    uint32    `json:"seq"`
	At     time.Time `json:"at"`
	Player uint8     `json:"player"`
	Pad    PadState  `json:"pad"`
}

// Packet kinds on the wire.
const (
	KindHello      uint8 = 1
	KindInput      uint8 = 2
	KindPing       uint8 = 3
	KindPong       uint8 = 4
	KindCheckpoint uint8 = 5
	KindBye        uint8 = 6
	KindSyncStart  uint8 = 7 // creator-authoritative match start epoch
	KindSyncAck    uint8 = 8
	KindState      uint8 = 9 // live state checkpoint hash exchange
)

const (
	magic      = "PCNP"
	version    = 1
	headerSize = 4 + 1 + 1 + 1 + 1 + 4 + 4 + 8 // magic ver kind player count token seq sentAt
	frameSize  = 4 + 8 + 1 + 12                // seq at player pad
	maxFrames  = 16                            // redundancy window per packet
)

// Packet is one UDP datagram. Input packets carry the last few
// frames redundantly so a lost packet rarely loses an input.
type Packet struct {
	Kind    uint8
	Token   uint32
	Player  uint8
	Seq     uint32
	SentAt  time.Time
	Name    string // hello only
	Frames  []Frame
	Hash    [32]byte // checkpoint/state only
	HasHash bool
	StartAt time.Time // sync-start only: authoritative epoch (creator clock, offset-corrected by receiver RTT/2)
}

const maxNameLen = 64

func EncodePacket(p Packet) ([]byte, error) {
	if p.Kind < KindHello || p.Kind > KindState {
		return nil, fmt.Errorf("unknown packet kind %d. Fix: update pescoop on both PCs", p.Kind)
	}
	if len(p.Name) > maxNameLen {
		return nil, fmt.Errorf("player name too long (%d chars). Fix: use a name of at most %d characters", len(p.Name), maxNameLen)
	}
	if len(p.Frames) > maxFrames {
		return nil, fmt.Errorf("too many frames in one packet (%d). Fix: send smaller batches, max %d", len(p.Frames), maxFrames)
	}
	buf := make([]byte, 0, headerSize+len(p.Frames)*frameSize+64)
	buf = append(buf, magic...)
	buf = append(buf, version, p.Kind, p.Player, byte(len(p.Frames)))
	buf = binary.BigEndian.AppendUint32(buf, p.Token)
	buf = binary.BigEndian.AppendUint32(buf, p.Seq)
	buf = binary.BigEndian.AppendUint64(buf, uint64(p.SentAt.UnixNano()))
	for _, f := range p.Frames {
		buf = binary.BigEndian.AppendUint32(buf, f.Seq)
		buf = binary.BigEndian.AppendUint64(buf, uint64(f.At.UnixNano()))
		buf = append(buf, f.Player)
		buf = binary.BigEndian.AppendUint16(buf, f.Pad.Buttons)
		buf = binary.BigEndian.AppendUint16(buf, uint16(f.Pad.LX))
		buf = binary.BigEndian.AppendUint16(buf, uint16(f.Pad.LY))
		buf = binary.BigEndian.AppendUint16(buf, uint16(f.Pad.RX))
		buf = binary.BigEndian.AppendUint16(buf, uint16(f.Pad.RY))
		buf = append(buf, f.Pad.LT, f.Pad.RT)
	}
	if p.Kind == KindHello {
		buf = append(buf, p.Name...)
	}
	if p.Kind == KindSyncStart || p.Kind == KindSyncAck {
		buf = binary.BigEndian.AppendUint64(buf, uint64(p.StartAt.UnixNano()))
	}
	if p.HasHash {
		buf = append(buf, p.Hash[:]...)
	}
	return buf, nil
}

func DecodePacket(b []byte) (Packet, error) {
	bad := errors.New("that packet is not pescoop netplay traffic. Fix: check both players run the same pescoop version and the room code is current")
	if len(b) < headerSize || string(b[:4]) != magic || b[4] != version {
		return Packet{}, bad
	}
	p := Packet{Kind: b[5], Player: b[6], Token: binary.BigEndian.Uint32(b[8:12]),
		Seq: binary.BigEndian.Uint32(b[12:16]), SentAt: time.Unix(0, int64(binary.BigEndian.Uint64(b[16:24])))}
	if b[5] < KindHello || b[5] > KindState {
		return Packet{}, bad
	}
	count := int(b[7])
	if count > maxFrames {
		return Packet{}, bad
	}
	off := headerSize
	if len(b) < off+count*frameSize {
		return Packet{}, bad
	}
	for i := 0; i < count; i++ {
		f := Frame{Seq: binary.BigEndian.Uint32(b[off:]), Player: b[off+12],
			At: time.Unix(0, int64(binary.BigEndian.Uint64(b[off+4:])))}
		q := off + 13
		f.Pad = PadState{
			Buttons: binary.BigEndian.Uint16(b[q:]),
			LX:      int16(binary.BigEndian.Uint16(b[q+2:])),
			LY:      int16(binary.BigEndian.Uint16(b[q+4:])),
			RX:      int16(binary.BigEndian.Uint16(b[q+6:])),
			RY:      int16(binary.BigEndian.Uint16(b[q+8:])),
			LT:      b[q+10], RT: b[q+11],
		}
		p.Frames = append(p.Frames, f)
		off += frameSize
	}
	rest := b[off:]
	switch {
	case p.Kind == KindHello:
		if len(rest) > maxNameLen {
			return Packet{}, bad
		}
		p.Name = string(rest)
	case (p.Kind == KindSyncStart || p.Kind == KindSyncAck) && len(rest) >= 8:
		p.StartAt = time.Unix(0, int64(binary.BigEndian.Uint64(rest[:8])))
		if len(rest) == 40 {
			copy(p.Hash[:], rest[8:])
			p.HasHash = true
		}
	case len(rest) == 32:
		copy(p.Hash[:], rest)
		p.HasHash = true
	}
	return p, nil
}

// DelayFrames converts measured round-trip time into lockstep input
// delay: your own input waits this many frames so the friend's
// input for the same frame has arrived on both PCs.
func DelayFrames(rtt, frame time.Duration) int {
	return DelayFramesWithJitter(rtt, 0, frame)
}

// DelayFramesWithJitter sizes the delay from one-way latency plus
// measured jitter, not RTT alone: a 20ms path that spikes ±30ms
// needs more headroom than a steady 60ms path, and sizing for the
// spike is what stops lockstep stalls/repeats. One extra frame of
// headroom, clamped to [2, 12] frames (33-200ms at 60fps).
func DelayFramesWithJitter(rtt, jitter, frame time.Duration) int {
	if frame <= 0 {
		frame = FrameDuration
	}
	oneWay := rtt/2 + jitter
	// 1ms slack: FrameDuration truncates 16.666…ms, so an exact
	// 3-frame one-way (50ms) would otherwise ceil to 4 + headroom.
	n := int((oneWay - time.Millisecond + frame - 1) / frame)
	n++ // one frame of headroom
	if n < 2 {
		n = 2
	}
	if n > 12 {
		n = 12
	}
	return n
}

// rttEstimator tracks RTT as an EWMA (alpha 1/4: responsive within
// a second of 250ms samples) and jitter RFC 3550 style:
// J += (|D| - J)/16, where D is the change between consecutive
// RTT samples. Jitter is what the lockstep delay must absorb.
type rttEstimator struct {
	rtt    time.Duration
	jitter time.Duration
	prev   time.Duration
	seen   bool
}

func (e *rttEstimator) update(sample time.Duration) {
	if sample <= 0 {
		return
	}
	if !e.seen {
		e.rtt, e.prev, e.seen = sample, sample, true
		return
	}
	d := sample - e.prev
	if d < 0 {
		d = -d
	}
	e.jitter += (d - e.jitter) / 16
	e.rtt += (sample - e.rtt) / 4
	e.prev = sample
}

// redundancyWindow picks how many recent frames each input packet
// repeats. Simple documented rule: 4 on a proven fast, clean path
// (RTT ≤ 40ms, jitter ≤ 5ms, no repeats observed — a repeat means
// loss already bit, so the window stays wide for the session),
// otherwise 8. Narrower = smaller packets, less queueing; wider =
// survives longer loss bursts without a repeat.
func redundancyWindow(rtt, jitter time.Duration, repeats int) int {
	if rtt > 0 && rtt <= 40*time.Millisecond && jitter <= 5*time.Millisecond && repeats == 0 {
		return redundancyNarrow
	}
	return redundancyWide
}

// JitterBuffer reorders incoming frames into sequence, drops
// duplicates (redundancy), and can repeat the last frame instead of
// stalling lockstep when a packet is truly lost.
type JitterBuffer struct {
	mu         sync.Mutex
	capacity   int
	pending    map[uint32]Frame
	started    bool
	next       uint32
	last       Frame
	hasLast    bool
	duplicates int
	repeats    int
	dropped    int
}

func NewJitterBuffer(capacity int) *JitterBuffer {
	if capacity <= 0 {
		capacity = 256
	}
	return &JitterBuffer{capacity: capacity, pending: map[uint32]Frame{}}
}

func (j *JitterBuffer) Push(f Frame) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.started {
		j.started, j.next = true, f.Seq
	}
	if f.Seq < j.next {
		j.duplicates++
		return
	}
	if f.Seq-j.next > uint32(j.capacity) {
		j.dropped++ // far-future seq would poison the buffer
		return
	}
	if _, ok := j.pending[f.Seq]; ok {
		j.duplicates++
		return
	}
	if len(j.pending) >= j.capacity {
		// Gap too large to ever fill (loss burst): skip ahead to
		// the oldest pending frame instead of stalling forever.
		min := f.Seq
		for seq := range j.pending {
			if seq < min {
				min = seq
			}
		}
		if min > j.next {
			j.dropped += int(min - j.next)
			j.next = min
		}
		if len(j.pending) >= j.capacity {
			j.dropped++
			return
		}
	}
	j.pending[f.Seq] = f
}

// PopReady returns every contiguous frame from the next sequence.
func (j *JitterBuffer) PopReady() []Frame {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []Frame
	for {
		f, ok := j.pending[j.next]
		if !ok {
			return out
		}
		delete(j.pending, j.next)
		j.next++
		j.last, j.hasLast = f, true
		out = append(out, f)
	}
}

// PopOrRepeat returns the next frame, or repeats the previous pad
// state (marked with the missing sequence) so the game never waits.
func (j *JitterBuffer) PopOrRepeat() (Frame, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if f, ok := j.pending[j.next]; ok {
		delete(j.pending, j.next)
		j.next++
		j.last, j.hasLast = f, true
		return f, false
	}
	if !j.hasLast {
		return Frame{}, false
	}
	j.repeats++
	f := Frame{Seq: j.next, At: time.Now(), Player: j.last.Player, Pad: j.last.Pad}
	j.next++
	j.last = f
	return f, true
}

func (j *JitterBuffer) Depth() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.pending)
}
func (j *JitterBuffer) Duplicates() int { j.mu.Lock(); defer j.mu.Unlock(); return j.duplicates }
func (j *JitterBuffer) Repeats() int    { j.mu.Lock(); defer j.mu.Unlock(); return j.repeats }
func (j *JitterBuffer) Dropped() int    { j.mu.Lock(); defer j.mu.Unlock(); return j.dropped }

// Room is what a room code carries: where to send UDP and the token
// that proves the joiner was invited.
type Room struct {
	IP    string
	Port  int
	Token uint32
	// Relay: IP:Port is a pescoop relay, not the friend. Code
	// prefix PESR- instead of PES-.
	Relay bool
}

var roomEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func EncodeRoomCode(r Room) (string, error) {
	ip := net.ParseIP(r.IP).To4()
	if ip == nil || r.Port <= 0 || r.Port > 65535 {
		return "", fmt.Errorf("cannot make a room code for %s:%d. Fix: connect to your home network or VPN first, then create the room again", r.IP, r.Port)
	}
	raw := make([]byte, 0, 11)
	raw = append(raw, ip...)
	raw = binary.BigEndian.AppendUint16(raw, uint16(r.Port))
	raw = binary.BigEndian.AppendUint32(raw, r.Token)
	if r.Relay {
		raw = append(raw, 1)
		return "PESR-" + roomEncoding.EncodeToString(raw), nil
	}
	return "PES-" + roomEncoding.EncodeToString(raw), nil
}

func DecodeRoomCode(code string) (Room, error) {
	bad := fmt.Errorf("that room code does not look right. Fix: copy the whole code your friend sent, including PES-, with no spaces")
	s := strings.ToUpper(strings.TrimSpace(code))
	relay := strings.HasPrefix(s, "PESR-")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "PESR-"), "PES-")
	raw, err := roomEncoding.DecodeString(s)
	if err != nil || (len(raw) != 10 && len(raw) != 11) {
		return Room{}, bad
	}
	room := Room{IP: net.IP(raw[:4]).String(), Port: int(binary.BigEndian.Uint16(raw[4:6])),
		Token: binary.BigEndian.Uint32(raw[6:10]), Relay: relay || (len(raw) == 11 && raw[10] == 1)}
	ip := net.ParseIP(room.IP)
	if room.Port == 0 || room.Token == 0 || ip.IsUnspecified() || ip.IsMulticast() || room.IP == "255.255.255.255" {
		return Room{}, bad
	}
	return room, nil
}

// LocalIPv4 picks the address a friend on the same LAN/VPN can reach.
func LocalIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "127.0.0.1"
	}
	var candidates []string
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		if ip4 := ipnet.IP.To4(); ip4 != nil {
			candidates = append(candidates, ip4.String())
		}
	}
	if len(candidates) == 0 {
		return "127.0.0.1"
	}
	sort.Strings(candidates)
	return candidates[0]
}

// Stats is the plain-language connection state for GUI/CLI.
type Stats struct {
	Connected bool   `json:"connected"`
	Role      string `json:"role"`
	RoomCode  string `json:"room_code,omitempty"`
	PeerName  string `json:"peer_name,omitempty"`
	PeerAddr  string `json:"peer_addr,omitempty"`
	// PublicEndpoint is the STUN-discovered address in the room
	// code; empty when discovery failed/was off (local fallback).
	PublicEndpoint string  `json:"public_endpoint,omitempty"`
	PingMS         float64 `json:"ping_ms"`
	JitterMS       float64 `json:"jitter_ms"`
	DelayFrames    int     `json:"delay_frames"`
	Redundancy     int     `json:"redundancy"`
	DSCPEF         bool    `json:"dscp_ef"`
	FramesIn       uint64  `json:"frames_in"`
	FramesOut      uint64  `json:"frames_out"`
	JitterDepth    int     `json:"jitter_depth"`
	Duplicates     int     `json:"duplicates"`
	Repeats        int     `json:"repeats"`
	// Diagnostics for a stuck join/wait: how long, how many
	// hellos we sent, how many valid room packets arrived.
	WaitingSeconds int    `json:"waiting_seconds"`
	HellosSent     uint64 `json:"hellos_sent"`
	PacketsIn      uint64 `json:"packets_in"`
	// NAT diagnostics, exact: what STUN saw, NAT class, whether
	// the router mapped the port automatically, relay or direct.
	NATType     string `json:"nat_type,omitempty"`
	PortMap     string `json:"port_map,omitempty"`
	Relay       bool   `json:"relay,omitempty"`
	PunchCode   string `json:"punch_code,omitempty"`
	Sprayed     uint64 `json:"sprayed,omitempty"`
	FirewallFix string `json:"firewall_fix,omitempty"`
	SyncEpoch   uint32 `json:"sync_epoch,omitempty"`
	SyncInMS    int64  `json:"sync_in_ms,omitempty"` // ms until authoritative start; negative = started ago
	SyncAcked   bool   `json:"sync_acked,omitempty"`
	StateSeq    uint32 `json:"state_seq,omitempty"`
	StateLocal  string `json:"state_local,omitempty"`
	StateRemote string `json:"state_remote,omitempty"`
	StateMatch  string `json:"state_match,omitempty"` // unknown|match|DESYNC
	Message     string `json:"message"`
}

// Peer is one end of the P2P connection. Goroutines: one receive
// loop, one ping ticker; both end on Close/context cancel.
type Peer struct {
	conn   *net.UDPConn
	dial   *net.UDPConn // connected socket once the friend is known
	token  uint32
	player uint8
	role   string
	name   string
	code   string

	mu             sync.Mutex
	connMu         sync.Mutex
	remote         *net.UDPAddr
	peerName       string
	est            rttEstimator
	pingSeq        uint32
	pingSentAt     time.Time
	lastSeen       time.Time
	framesIn       uint64
	framesOu       uint64
	hellosSent     uint64
	packetsIn      uint64
	startedAt      time.Time
	recent         []Frame // redundancy ring, newest last
	publicEndpoint string  // STUN result in the room code, if any
	endpointNote   string  // friendly creator message about the code
	natType        string
	portMapNote    string
	portMap        *PortMapResult
	relay          bool
	punchCode      string // joiner: send back so creator can punch too
	sprayed        uint64
	roomIP         string // joiner: creator IP (any source port ok)
	dscpOK         atomic.Bool
	syncEpoch      uint32
	syncStartAt    time.Time
	syncAcked      bool
	stateSeq       uint32
	stateLocal     string
	stateRemote    string
	stateRemoteSeq uint32

	jitter *JitterBuffer
	frames chan Frame
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed sync.Once
}

// Create starts a room on listenAddr (e.g. ":27513") and returns
// the peer; RoomCode is what the friend pastes to join. Before the
// code is made, STUN discovery on the room socket finds the public
// endpoint (see stun.go); if that fails the code falls back to the
// local address and Stats explains the port-forward fix.
func Create(ctx context.Context, listenAddr, name string) (*Peer, error) {
	return CreateWithOptions(ctx, listenAddr, name, Options{})
}

// CreateWithOptions is Create with configurable STUN servers/timeout.
func CreateWithOptions(ctx context.Context, listenAddr, name string, opts Options) (*Peer, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return listen(ctx, listenAddr, name, "creator", 1, binary.BigEndian.Uint32(b[:]), nil, resolveOptions(opts))
}

// Join connects to a room code created by the friend. The first
// hello leaves immediately and retransmits every 250ms until the
// creator answers: both sides sending is what punches the NAT
// filtering open (the creator replies hello to every retransmit).
func Join(ctx context.Context, code, name string) (*Peer, error) {
	return JoinWithOptions(ctx, code, name, Options{})
}

// JoinWithOptions is Join with options. The joiner uses an
// UNCONNECTED socket: a connected UDP socket silently drops
// replies whose source port differs from the room code, which is
// exactly what a symmetric-NAT creator produces (listening 27513,
// public mapping e.g. 54637, next mapping different again). Here
// any source port from the creator's IP with the room token is
// accepted. The joiner also STUN-discovers its own endpoint and
// exposes PunchCode: sent back to the creator, it lets the
// creator send first too (simultaneous open) instead of waiting
// passively behind its NAT filter — the 0-packets-both-ways fix.
func JoinWithOptions(ctx context.Context, code, name string, opts Options) (*Peer, error) {
	room, err := DecodeRoomCode(code)
	if err != nil {
		return nil, err
	}
	remote := &net.UDPAddr{IP: net.ParseIP(room.IP), Port: room.Port}
	ro := resolveOptions(opts)
	ro.relay = room.Relay
	p, err := listen(ctx, ":0", name, "joiner", 2, room.Token, remote, ro)
	if err != nil {
		return nil, err
	}
	p.code = strings.ToUpper(strings.TrimSpace(code))
	if err := p.send(Packet{Kind: KindHello, Name: name}); err != nil {
		p.Close()
		return nil, fmt.Errorf("could not reach your friend at %s. Fix: check they created the room, Windows Firewall allows pescoop, and you are on the same LAN/VPN or the UDP port %d is forwarded", remote, room.Port)
	}
	// Early hello burst + port spray: if the creator is behind
	// symmetric NAT with sequential allocation, its mapping toward
	// us is near the STUN port in the code, not equal to it.
	go func() {
		for _, d := range []time.Duration{50, 100, 200, 500, 1000, 2000, 4000} {
			select {
			case <-ctx.Done():
				return
			case <-time.After(d * time.Millisecond):
			}
			p.mu.Lock()
			connected := p.connectedLocked()
			p.mu.Unlock()
			if connected {
				return
			}
			_ = p.send(Packet{Kind: KindHello, Name: name})
			if !room.Relay {
				p.sprayHellos(room.IP, room.Port)
			}
		}
	}()
	return p, nil
}

// PunchCode is the joiner's own endpoint code to send back to the
// creator, so the creator can punch toward the joiner too.
func (p *Peer) PunchCode() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.punchCode
}

// PunchTo is the creator half of simultaneous open: paste the
// joiner's punch code and both sides send hellos at each other at
// once, opening both NAT filters. Also sprays predicted ports for
// sequential symmetric allocation.
func (p *Peer) PunchTo(code string) error {
	room, err := DecodeRoomCode(code)
	if err != nil {
		return fmt.Errorf("that punch code does not look right. Fix: ask your friend to copy the punch code shown after they join, whole, with no spaces")
	}
	if room.Token != p.token {
		return fmt.Errorf("that punch code is for a different room. Fix: your friend must join THIS room first, then send the punch code shown on their screen")
	}
	remote := &net.UDPAddr{IP: net.ParseIP(room.IP), Port: room.Port}
	p.mu.Lock()
	p.remote = remote
	p.roomIP = room.IP
	p.mu.Unlock()
	_ = p.send(Packet{Kind: KindHello, Name: p.name})
	p.sprayHellos(room.IP, room.Port)
	return nil
}

// sprayHellos sends hello to predicted ports around base on ip.
// Bounded (<=49 packets), hello-only, token-carrying: the other
// side accepts the one that lands on its NAT mapping and replies,
// which also teaches us its real source port.
func (p *Peer) sprayHellos(ip string, base int) {
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.IsLoopback() {
		return
	}
	p.mu.Lock()
	connected := p.connectedLocked()
	p.mu.Unlock()
	if connected {
		return
	}
	raw, err := EncodePacket(Packet{Kind: KindHello, Token: p.token, Player: p.player, Name: p.name, SentAt: time.Now()})
	if err != nil {
		return
	}
	p.connMu.Lock()
	conn := p.conn
	p.connMu.Unlock()
	sent := uint64(0)
	for _, port := range PredictedPorts(base, 1) {
		if port == base {
			continue // main hello already goes there
		}
		if _, err := conn.WriteToUDP(raw, &net.UDPAddr{IP: parsed, Port: port}); err == nil {
			sent++
		}
	}
	p.mu.Lock()
	p.sprayed += sent
	p.hellosSent += sent
	p.mu.Unlock()
}

// tuneSocket applies the low-latency socket settings: small queues
// (bufferbloat) and DSCP EF marking, both best-effort. Returns
// whether DSCP was accepted by the OS.
func tuneSocket(conn *net.UDPConn) bool {
	_ = conn.SetReadBuffer(socketBufferSize)
	_ = conn.SetWriteBuffer(socketBufferSize)
	return setDSCPEF(conn) == nil
}

func listen(ctx context.Context, addr, name, role string, player uint8, token uint32, remote *net.UDPAddr, opts resolvedOptions) (*Peer, error) {
	udpAddr, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return nil, fmt.Errorf("bad listen address %q. Fix: use a port like :%d", addr, DefaultPort)
	}
	// Always unconnected: connected UDP drops packets from any
	// other source port, fatal with symmetric NAT (see Join).
	conn, err := net.ListenUDP("udp4", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("could not open UDP %s (%v). Fix: close other pescoop copies, or allow pescoop in Windows Firewall, then try again", addr, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	p := &Peer{conn: conn, token: token, player: player, role: role, name: name,
		remote: remote, jitter: NewJitterBuffer(256), frames: make(chan Frame, 256), cancel: cancel,
		startedAt: time.Now(), relay: opts.relay || opts.relayAddr != ""}
	if remote != nil {
		p.roomIP = remote.IP.String()
	}
	p.dscpOK.Store(tuneSocket(conn))
	local := conn.LocalAddr().(*net.UDPAddr)
	skipSTUN := (local.IP.IsLoopback() || (remote != nil && (remote.IP.IsLoopback() || remote.IP.IsPrivate()))) && !opts.explicit
	if role == "creator" && opts.relayAddr != "" {
		// Relay room: code carries the relay, both sides dial out.
		relayAddr, err := net.ResolveUDPAddr("udp4", opts.relayAddr)
		if err != nil || relayAddr.IP == nil {
			cancel()
			conn.Close()
			return nil, fmt.Errorf("bad relay address %q. Fix: use host:port of a running `pescoop relay`, e.g. 203.0.113.9:%d", opts.relayAddr, DefaultRelayPort)
		}
		ip := relayAddr.IP.To4()
		if ip == nil {
			ips, lerr := net.LookupIP(relayAddr.IP.String())
			if lerr != nil || len(ips) == 0 {
				cancel()
				conn.Close()
				return nil, fmt.Errorf("could not resolve relay %q. Fix: check the relay host name/IP and that `pescoop relay` is running there", opts.relayAddr)
			}
			ip = ips[0].To4()
		}
		p.remote = &net.UDPAddr{IP: ip, Port: relayAddr.Port}
		p.roomIP = ip.String()
		code, err := EncodeRoomCode(Room{IP: ip.String(), Port: relayAddr.Port, Token: token, Relay: true})
		if err != nil {
			cancel()
			conn.Close()
			return nil, err
		}
		p.code = code
		p.natType = "relay room (direct NAT bypassed)"
		p.endpointNote = fmt.Sprintf("Room created via relay %s. Send your friend the code; both of you connect out to the relay, so NAT/CGNAT cannot block it. Extra hop adds some ping.", p.remote)
		_ = p.send(Packet{Kind: KindHello, Name: name})
	} else if role == "creator" {
		ip, port := local.IP.String(), local.Port
		if ip == "0.0.0.0" || ip == "::" {
			ip = LocalIPv4()
		}
		// Automatic router mapping (UPnP/NAT-PMP) concurrently
		// with STUN: a mapping forwards external UDP straight to
		// this PC, immune to symmetric mapping/filtering.
		type mapOutcome struct {
			res *PortMapResult
			err error
		}
		mapCh := make(chan mapOutcome, 1)
		if !opts.disablePortMap && !local.IP.IsLoopback() {
			go func() {
				res, err := MapUDPPort(ctx, local.Port, opts.portMapTimeout)
				mapCh <- mapOutcome{res, err}
			}()
		} else {
			mapCh <- mapOutcome{nil, fmt.Errorf("automatic port mapping off")}
		}
		var endpoints []*net.UDPAddr
		switch {
		case len(opts.servers) > 0 && !skipSTUN:
			eps, replacement, err := discoverEndpoints(conn, opts.servers, opts.timeout)
			if replacement == nil {
				cancel()
				return nil, err
			}
			if replacement != conn {
				conn, p.conn = replacement, replacement
				p.dscpOK.Store(tuneSocket(conn))
			}
			if err == nil && len(eps) > 0 {
				endpoints = eps
				ip, port = eps[0].IP.String(), eps[0].Port
				p.publicEndpoint = eps[0].String()
			}
		}
		p.natType = ClassifyNAT(endpoints)
		mapped := <-mapCh
		switch {
		case mapped.res != nil && mapped.res.ExternalIP != "" && len(endpoints) > 0 && mapped.res.ExternalIP != endpoints[0].IP.String():
			// Router WAN IP != public IP: another NAT (CGNAT or
			// double NAT) sits upstream; mapping alone won't be
			// reachable from the internet.
			p.portMap = mapped.res
			p.portMapNote = fmt.Sprintf("%s mapped UDP %d on your router, but router WAN IP %s differs from public IP %s: CGNAT/double NAT upstream, so the mapping is not reachable from the internet. Relay is the fix.", mapped.res.Method, mapped.res.ExternalPort, mapped.res.ExternalIP, endpoints[0].IP)
			p.endpointNote = fmt.Sprintf("Room created. Public address %s via STUN. NAT: %s. %s Send your friend the code; if 0 packets arrive, use a relay room.", p.publicEndpoint, p.natType, p.portMapNote)
		case mapped.res != nil:
			p.portMap = mapped.res
			extIP := mapped.res.ExternalIP
			if extIP == "" && len(endpoints) > 0 {
				extIP = endpoints[0].IP.String()
			}
			if extIP != "" {
				ip, port = extIP, mapped.res.ExternalPort
			}
			p.portMapNote = fmt.Sprintf("%s automatically mapped UDP %d on your router to this PC (no manual forwarding).", mapped.res.Method, mapped.res.ExternalPort)
			p.endpointNote = fmt.Sprintf("Room created. %s Code carries %s:%d. NAT: %s. Send your friend the code.", p.portMapNote, ip, port, p.natType)
		default:
			p.portMapNote = mapped.err.Error()
			if len(endpoints) > 0 {
				remap := ""
				if endpoints[0].Port != local.Port {
					remap = fmt.Sprintf(" Note: you listen on UDP %d but NAT remapped your public port to %d, so your NAT filter may only accept replies from the STUN server until you send to your friend first (punch code) or the router maps the port.", local.Port, endpoints[0].Port)
				}
				p.endpointNote = fmt.Sprintf("Room created. Code carries your public address %s (STUN). NAT: %s.%s Automatic router mapping did not succeed, so if 0 packets arrive: friend sends you their punch code and you paste it below, enable UPnP on the router, forward UDP %d, or use a relay room. Send your friend the code.", p.publicEndpoint, p.natType, remap, DefaultPort)
			} else {
				p.endpointNote = fmt.Sprintf("Room created, but your public address could not be discovered (STUN did not answer), so the code carries your local address %s:%d. That works on the same LAN/VPN; across the internet enable UPnP, forward UDP %d to this PC, or use a relay room, then create the room again. Send your friend the code.", ip, port, DefaultPort)
			}
		}
		code, err := EncodeRoomCode(Room{IP: ip, Port: port, Token: token})
		if err != nil {
			cancel()
			conn.Close()
			return nil, err
		}
		p.code = code
	} else if !p.relay && len(opts.servers) > 0 && !skipSTUN {
		// Joiner: discover own endpoint for the punch code, from
		// the same socket hellos will leave on.
		probe := opts.timeout
		if probe > 800*time.Millisecond {
			probe = 800 * time.Millisecond // punch code must not delay joining
		}
		eps, replacement, err := discoverEndpoints(conn, opts.servers, probe)
		if replacement == nil {
			cancel()
			return nil, err
		}
		if replacement != conn {
			conn, p.conn = replacement, replacement
			p.dscpOK.Store(tuneSocket(conn))
		}
		if err == nil && len(eps) > 0 {
			p.publicEndpoint = eps[0].String()
			p.natType = ClassifyNAT(eps)
			if code, err := EncodeRoomCode(Room{IP: eps[0].IP.String(), Port: eps[0].Port, Token: token}); err == nil {
				p.punchCode = code
			}
		} else {
			p.natType = ClassifyNAT(nil)
		}
	}
	if role == "joiner" && !p.relay && p.punchCode == "" {
		// LAN/loopback or STUN failed: local endpoint still lets
		// the creator punch back on the same network.
		ip := local.IP.String()
		if local.IP.IsUnspecified() {
			ip = LocalIPv4()
		}
		if code, err := EncodeRoomCode(Room{IP: ip, Port: local.Port, Token: token}); err == nil {
			p.punchCode = code
		}
		if p.natType == "" {
			p.natType = ClassifyNAT(nil)
		}
	}
	p.wg.Add(2)
	go p.recvLoop(cctx)
	go p.pingLoop(cctx)
	return p, nil
}

func (p *Peer) RoomCode() string { return p.code }

// Player is this side's player number: creator 1, joiner 2.
func (p *Peer) Player() uint8         { return p.player }
func (p *Peer) Frames() <-chan Frame  { return p.frames }
func (p *Peer) Jitter() *JitterBuffer { return p.jitter }

func (p *Peer) Close() {
	p.closed.Do(func() {
		_ = p.send(Packet{Kind: KindBye})
		p.cancel()
		p.connMu.Lock()
		p.conn.Close()
		p.connMu.Unlock()
		p.wg.Wait()
		p.portMap.Release()
	})
}

func (p *Peer) send(pkt Packet) error {
	p.mu.Lock()
	remote := p.remote
	p.mu.Unlock()
	if remote == nil {
		return fmt.Errorf("your friend has not joined yet. Fix: send them the room code and wait for Connected")
	}
	if pkt.Kind == KindHello {
		p.mu.Lock()
		p.hellosSent++
		p.mu.Unlock()
	}
	pkt.Token, pkt.Player = p.token, p.player
	if pkt.SentAt.IsZero() {
		pkt.SentAt = time.Now()
	}
	raw, err := EncodePacket(pkt)
	if err != nil {
		return err
	}
	p.connMu.Lock()
	dial := p.dial
	conn := p.conn
	p.connMu.Unlock()
	if dial != nil {
		_, err = dial.Write(raw)
	} else {
		_, err = conn.WriteToUDP(raw, remote)
		if err != nil && (errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)) {
			// Some sandboxes/firewalls refuse unconnected sendto
			// but allow connected UDP. Fall back to a connected
			// socket from the SAME local address (same NAT
			// mapping). Real Windows takes the unconnected path
			// above, which accepts any source port.
			err = p.switchToConnected(remote, raw)
		}
	}
	if err != nil {
		return fmt.Errorf("sending to your friend failed (%v). Fix: check the network/VPN is still up", err)
	}
	return nil
}

// switchToConnected replaces the listener with a connected socket
// to remote from the same local address and retries the packet.
func (p *Peer) switchToConnected(remote *net.UDPAddr, raw []byte) error {
	p.connMu.Lock()
	defer p.connMu.Unlock()
	if p.dial != nil {
		_, err := p.dial.Write(raw)
		return err
	}
	local, ok := p.conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return fmt.Errorf("room socket has no local address")
	}
	p.conn.Close()
	d, err := net.DialUDP("udp4", local, remote)
	if err != nil {
		if c, lerr := net.ListenUDP("udp4", local); lerr == nil {
			p.dscpOK.Store(tuneSocket(c))
			p.conn = c
		}
		return err
	}
	p.dscpOK.Store(tuneSocket(d))
	p.conn, p.dial = d, d
	_, err = d.Write(raw)
	return err
}

// SendFrame queues one local input and sends it with the previous
// frames repeated (redundancy/FEC), so one lost packet does not
// lose an input. The window adapts: 8 frames while the path is
// unknown or lossy, 4 once it proves fast and clean, keeping
// packets small (~124 vs ~224 bytes) to avoid queueing delay.
func (p *Peer) SendFrame(f Frame) error {
	if f.Player == 0 {
		f.Player = p.player
	}
	if f.At.IsZero() {
		f.At = time.Now()
	}
	repeats := p.jitter.Repeats()
	p.mu.Lock()
	window := redundancyWindow(p.est.rtt, p.est.jitter, repeats)
	p.recent = append(p.recent, f)
	if len(p.recent) > window {
		p.recent = p.recent[len(p.recent)-window:]
	}
	batch := append([]Frame(nil), p.recent...)
	p.framesOu++
	p.mu.Unlock()
	return p.send(Packet{Kind: KindInput, Seq: f.Seq, Frames: batch})
}

func (p *Peer) Ping(ctx context.Context) error {
	now := time.Now()
	seq := uint32(now.UnixNano())
	p.mu.Lock()
	p.pingSeq, p.pingSentAt = seq, now
	p.mu.Unlock()
	return p.send(Packet{Kind: KindPing, Seq: seq, SentAt: now})
}

// handlePong only accepts the pong answering our latest ping, and
// measures from our own clock: a forged/stale pong cannot pollute
// the RTT estimator (and with it the lockstep delay).
func (p *Peer) handlePong(pkt Packet) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pkt.Seq != p.pingSeq || p.pingSentAt.IsZero() {
		return
	}
	sample := time.Since(p.pingSentAt)
	p.pingSeq, p.pingSentAt = 0, time.Time{}
	if sample > 0 && sample < 10*time.Second {
		p.est.update(sample)
	}
}

func (p *Peer) recvLoop(ctx context.Context) {
	defer p.wg.Done()
	buf := make([]byte, 2048)
	for {
		p.connMu.Lock()
		conn := p.conn
		p.connMu.Unlock()
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			// Transient read errors (Windows WSAECONNRESET from
			// ICMP port-unreachable is the classic) must not kill
			// the session: brief backoff, keep receiving. Only
			// context cancel (Close) ends this loop.
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		pkt, err := DecodePacket(buf[:n])
		if err != nil || pkt.Token != p.token {
			continue // not our room; ignore silently
		}
		p.mu.Lock()
		p.packetsIn++
		p.mu.Unlock()
		// Only a hello may claim/move the peer endpoint: one stray
		// or spoofed packet of another kind must not hijack the
		// room. Re-migration (NAT rebinding) is allowed on hello
		// when the current peer has gone stale.
		p.mu.Lock()
		known := p.remote != nil && p.remote.String() == addr.String()
		sameIP := p.roomIP != "" && addr.IP.String() == p.roomIP
		stale := p.lastSeen.IsZero() || time.Since(p.lastSeen) > 5*time.Second
		connected := p.connectedLocked()
		p.mu.Unlock()
		if !known {
			// Accept hello from the friend's IP on ANY port:
			// symmetric NAT means their source port is not the
			// one in any code. Token already validated above.
			// While connected, only stale re-migration may move
			// the endpoint, so a stray packet cannot hijack.
			if pkt.Kind != KindHello || (connected && !stale) {
				continue
			}
			if p.roomIP != "" && !sameIP && !stale {
				continue
			}
		}
		p.mu.Lock()
		p.remote = addr
		p.lastSeen = time.Now()
		if pkt.Name != "" {
			p.peerName = pkt.Name
		}
		p.mu.Unlock()
		switch pkt.Kind {
		case KindHello:
			// Creator replies to every hello, not just the
			// first: the joiner retransmits until one reply
			// gets through, and each reply is the creator's
			// half of the simultaneous hole punch (it opens
			// the creator's NAT filtering toward the joiner).
			// The joiner must NOT reply: its retransmits are
			// its half, and both sides replying would storm.
			if p.role == "creator" {
				_ = p.send(Packet{Kind: KindHello, Name: p.name})
			}
		case KindPing:
			_ = p.send(Packet{Kind: KindPong, Seq: pkt.Seq, SentAt: pkt.SentAt})
		case KindPong:
			p.handlePong(pkt)
		case KindInput:
			other := uint8(3) - p.player // creator 1 <-> joiner 2
			for _, f := range pkt.Frames {
				if f.Player != other {
					continue // spoofed/echoed player number
				}
				p.jitter.Push(f)
			}
			for _, f := range p.jitter.PopReady() {
				p.mu.Lock()
				p.framesIn++
				p.mu.Unlock()
				select {
				case p.frames <- f:
				default: // consumer slow: jitter stats still count it
				}
			}
		case KindSyncStart:
			p.handleSyncStart(pkt)
		case KindSyncAck:
			p.mu.Lock()
			if pkt.Seq == p.syncEpoch {
				p.syncAcked = true
			}
			p.mu.Unlock()
		case KindState:
			p.mu.Lock()
			if pkt.HasHash {
				p.stateRemote = fmt.Sprintf("%x", pkt.Hash[:8])
				p.stateRemoteSeq = pkt.Seq
			}
			p.mu.Unlock()
		case KindBye:
			p.mu.Lock()
			p.lastSeen = time.Time{}
			p.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
}

// connectedLocked reports whether the friend has been heard from
// recently. Caller holds p.mu.
func (p *Peer) connectedLocked() bool {
	return p.remote != nil && !p.lastSeen.IsZero() && time.Since(p.lastSeen) < 5*time.Second
}

// pingLoop is the NAT keepalive + RTT sampler: every 250ms, small
// packet. Until connected, the joiner retransmits hello instead —
// both sides sending at once is what punches through NAT
// filtering; the creator's hello replies and then these pings hold
// the mapping open. If the connection goes stale, hello resumes.
func (p *Peer) pingLoop(ctx context.Context) {
	defer p.wg.Done()
	t := time.NewTicker(pingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.mu.Lock()
			connected := p.connectedLocked()
			p.mu.Unlock()
			if !connected {
				// Both sides send first: creator hello toward a
				// known/punched friend endpoint opens the creator
				// NAT filter; joiner hello does the same. Passive
				// waiting is the 0-packets failure.
				_ = p.send(Packet{Kind: KindHello, Name: p.name})
			} else {
				_ = p.Ping(ctx)
			}
		}
	}
}

func (p *Peer) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	connected := p.connectedLocked()
	st := Stats{Connected: connected, Role: p.role, RoomCode: p.code, PeerName: p.peerName,
		PublicEndpoint: p.publicEndpoint,
		PingMS:         float64(p.est.rtt.Microseconds()) / 1000,
		JitterMS:       float64(p.est.jitter.Microseconds()) / 1000,
		DelayFrames:    DelayFramesWithJitter(p.est.rtt, p.est.jitter, FrameDuration),
		Redundancy:     redundancyWindow(p.est.rtt, p.est.jitter, p.jitter.Repeats()),
		DSCPEF:         p.dscpOK.Load(),
		FramesIn:       p.framesIn, FramesOut: p.framesOu, JitterDepth: p.jitter.Depth(),
		Duplicates: p.jitter.Duplicates(), Repeats: p.jitter.Repeats(),
		WaitingSeconds: int(time.Since(p.startedAt).Seconds()),
		HellosSent:     p.hellosSent, PacketsIn: p.packetsIn,
		NATType: p.natType, PortMap: p.portMapNote, Relay: p.relay,
		PunchCode: p.punchCode, Sprayed: p.sprayed,
		FirewallFix: FirewallFix(), SyncEpoch: p.syncEpoch, SyncAcked: p.syncAcked,
		StateSeq: p.stateSeq, StateLocal: p.stateLocal, StateRemote: p.stateRemote}
	if !p.syncStartAt.IsZero() {
		st.SyncInMS = time.Until(p.syncStartAt).Milliseconds()
	}
	st.StateMatch = stateMatch(p.stateLocal, p.stateRemote, p.stateSeq, p.stateRemoteSeq)
	if p.remote != nil {
		st.PeerAddr = p.remote.String()
	}
	switch {
	case connected && st.PeerName != "":
		st.Message = fmt.Sprintf("Connected to %s. Ping %.1f ms, jitter %.1f ms, lockstep delay %d frames.", st.PeerName, st.PingMS, st.JitterMS, st.DelayFrames)
	case connected:
		st.Message = fmt.Sprintf("Connected. Ping %.1f ms, jitter %.1f ms, lockstep delay %d frames.", st.PingMS, st.JitterMS, st.DelayFrames)
	case p.role == "creator" && p.relay:
		st.Message = fmt.Sprintf("%s Waiting %ds, %d packet(s) received via relay. If this stays 0 after your friend joins: relay is not reachable from one side (check relay running, UDP port allowed/forwarded there, newest PESR- code).", p.endpointNote, st.WaitingSeconds, st.PacketsIn)
	case p.role == "creator" && p.endpointNote != "":
		st.Message = fmt.Sprintf("%s Waiting %ds, %d packet(s) received so far. If your friend joined and this stays at 0: their hellos are not reaching you (NAT filter/firewall). Exact next steps: 1) allow pescoop.exe in Windows Firewall on BOTH PCs, 2) ask your friend for the punch code on their screen and paste it below so you send first too, 3) enable UPnP on your router and recreate the room, 4) forward UDP %d, or 5) recreate as a relay room.", p.endpointNote, st.WaitingSeconds, st.PacketsIn, DefaultPort)
	case p.role == "creator":
		st.Message = fmt.Sprintf("Room created. Send the code to your friend and wait for them to join. Waiting %ds, %d packet(s) received.", st.WaitingSeconds, st.PacketsIn)
	default:
		target := st.PeerAddr
		punch := ""
		if st.PunchCode != "" {
			punch = fmt.Sprintf(" Send your friend this punch code so they can punch toward you too (simultaneous open): %s.", st.PunchCode)
		}
		st.Message = fmt.Sprintf("Joining %s: sent %d hello(s) in %ds, received %d packet(s) back. Your NAT: %s.%s If this stays over 30s: 1) newest code, 2) allow pescoop.exe in Windows Firewall on BOTH PCs, 3) creator pastes your punch code or swap who creates the room, 4) creator enables UPnP or forwards UDP %d, 5) use a relay room (pescoop relay on a reachable PC/VPS, creator enters its address).", target, st.HellosSent, st.WaitingSeconds, st.PacketsIn, st.NATType, punch, DefaultPort)
	}
	return st
}

// FirewallFix is the exact Windows command that allows pescoop
// UDP through Windows Firewall (run in admin PowerShell/CMD).
func FirewallFix() string {
	return fmt.Sprintf("netsh advfirewall firewall add rule name=\"pescoop UDP %d\" dir=in action=allow protocol=UDP localport=%d", DefaultPort, DefaultPort)
}

// CheckpointChain hashes inputs in order; both PCs must produce the
// same head for the same inputs, or the match has desynced.
type CheckpointChain struct {
	head [32]byte
	last uint32
}

func NewCheckpointChain() *CheckpointChain { return &CheckpointChain{} }

func (c *CheckpointChain) Add(f Frame) Checkpoint {
	h := sha256.New()
	h.Write(c.head[:])
	var tmp [8]byte
	binary.BigEndian.PutUint32(tmp[:4], f.Seq)
	h.Write(tmp[:4])
	h.Write([]byte{f.Player})
	binary.BigEndian.PutUint16(tmp[:2], f.Pad.Buttons)
	h.Write(tmp[:2])
	for _, v := range []int16{f.Pad.LX, f.Pad.LY, f.Pad.RX, f.Pad.RY} {
		binary.BigEndian.PutUint16(tmp[:2], uint16(v))
		h.Write(tmp[:2])
	}
	h.Write([]byte{f.Pad.LT, f.Pad.RT})
	copy(c.head[:], h.Sum(nil))
	c.last = f.Seq
	return Checkpoint{Seq: f.Seq, Hash: hex.EncodeToString(c.head[:])}
}

func (c *CheckpointChain) Head() string { return hex.EncodeToString(c.head[:]) }

// Checkpoint is one hash-chain link, exchanged/recorded to detect desync.
type Checkpoint struct {
	Seq  uint32 `json:"seq"`
	Hash string `json:"hash"`
}

// RecordEvent is one line of a determinism recording.
type RecordEvent struct {
	Frame      *Frame      `json:"frame,omitempty"`
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
}

// Recorder writes frames+checkpoints as JSON lines for replay.
type Recorder struct{ enc *json.Encoder }

func NewRecorder(w io.Writer) *Recorder { return &Recorder{json.NewEncoder(w)} }
func (r *Recorder) WriteFrame(f Frame) error {
	return r.enc.Encode(RecordEvent{Frame: &f})
}
func (r *Recorder) WriteCheckpoint(c Checkpoint) error {
	return r.enc.Encode(RecordEvent{Checkpoint: &c})
}

func ReadRecording(r io.Reader) ([]RecordEvent, error) {
	dec := json.NewDecoder(io.LimitReader(r, 64<<20))
	var out []RecordEvent
	for {
		var e RecordEvent
		err := dec.Decode(&e)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("that recording is damaged (%v). Fix: record a fresh one; do not edit it by hand", err)
		}
		out = append(out, e)
		if len(out) > 1_000_000 {
			return nil, fmt.Errorf("that recording is too large. Fix: record a shorter match")
		}
	}
}

// VerifyCheckpoints replays recorded frames through a fresh chain
// and checks every recorded checkpoint matches.
func VerifyCheckpoints(events []RecordEvent, _ *CheckpointChain) error {
	chain := NewCheckpointChain()
	var pending *Checkpoint
	for _, e := range events {
		if e.Frame != nil {
			cp := chain.Add(*e.Frame)
			pending = &cp
		}
		if e.Checkpoint != nil {
			if pending == nil || pending.Hash != e.Checkpoint.Hash || pending.Seq != e.Checkpoint.Seq {
				return fmt.Errorf("checkpoint mismatch at frame %d: inputs diverged. Fix: this is a desync — restart the match from the same save and compare recordings", e.Checkpoint.Seq)
			}
		}
	}
	return nil
}
