package netplay

// Relay fallback for NATs that defeat hole punching and have no
// UPnP (symmetric NAT / CGNAT both sides, 0 packets either way).
// `pescoop relay` runs this UDP forwarder on any reachable host
// (a cheap VPS, or a PC whose UDP port is forwarded). Both players
// send outbound to the relay — outbound always passes NAT — and
// the relay forwards each packet to the other player in the room.
// Rooms are keyed by the room-code token; player number in the
// packet header separates the two ends. No accounts, no storage.
//
// Latency cost is one extra hop; pick a relay near both players.
// The relay sees only encrypted-by-nothing input frames (pad
// states) — run your own, keep room codes private.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultRelayPort = 27514
	relayRoomTTL     = 10 * time.Minute
	relayMaxRooms    = 256
)

// RelayStats is the plain-language relay state.
type RelayStats struct {
	Rooms     int    `json:"rooms"`
	Forwarded uint64 `json:"forwarded"`
	Dropped   uint64 `json:"dropped"`
	Message   string `json:"message"`
}

type relayRoom struct {
	ends     map[uint8]*net.UDPAddr // player -> observed endpoint
	lastSeen time.Time
}

// Relay is a running UDP forwarder. Goroutine: one receive loop.
type Relay struct {
	conn      *net.UDPConn
	connMu    sync.Mutex
	mu        sync.Mutex
	rooms     map[uint32]*relayRoom
	forwarded uint64
	dropped   uint64
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closed    sync.Once
}

// StartRelay binds addr (e.g. ":27514") and forwards room traffic.
func StartRelay(ctx context.Context, addr string) (*Relay, error) {
	udpAddr, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return nil, fmt.Errorf("bad relay address %q. Fix: use a port like :%d", addr, DefaultRelayPort)
	}
	conn, err := net.ListenUDP("udp4", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("could not open UDP %s for the relay (%v). Fix: close other pescoop copies, or pick another --port, and allow it in the firewall", addr, err)
	}
	tuneSocket(conn)
	cctx, cancel := context.WithCancel(ctx)
	r := &Relay{conn: conn, rooms: map[uint32]*relayRoom{}, cancel: cancel}
	r.wg.Add(1)
	go r.loop(cctx)
	return r, nil
}

func (r *Relay) Addr() *net.UDPAddr {
	r.connMu.Lock()
	defer r.connMu.Unlock()
	return r.conn.LocalAddr().(*net.UDPAddr)
}

func (r *Relay) Close() {
	r.closed.Do(func() {
		r.cancel()
		r.connMu.Lock()
		r.conn.Close()
		r.connMu.Unlock()
		r.wg.Wait()
	})
}

func (r *Relay) Stats() RelayStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RelayStats{Rooms: len(r.rooms), Forwarded: r.forwarded, Dropped: r.dropped,
		Message: fmt.Sprintf("Relay listening on UDP %s: %d room(s), %d packet(s) forwarded. Players create a room with this relay address in pescoop; the room code then routes through here.", r.Addr(), len(r.rooms), r.forwarded)}
}

func (r *Relay) loop(ctx context.Context) {
	defer r.wg.Done()
	buf := make([]byte, 2048)
	for {
		r.connMu.Lock()
		conn := r.conn
		r.connMu.Unlock()
		// Short deadline so Close always lands even if forward()
		// swapped the listener (EPERM fallback reopen).
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		pkt, err := DecodePacket(buf[:n])
		if err != nil || pkt.Token == 0 || (pkt.Player != 1 && pkt.Player != 2) {
			r.mu.Lock()
			r.dropped++
			r.mu.Unlock()
			continue
		}
		now := time.Now()
		r.mu.Lock()
		// Expire idle rooms so a public relay cannot fill up.
		for token, room := range r.rooms {
			if now.Sub(room.lastSeen) > relayRoomTTL {
				delete(r.rooms, token)
			}
		}
		room, ok := r.rooms[pkt.Token]
		if !ok {
			if len(r.rooms) >= relayMaxRooms {
				r.dropped++
				r.mu.Unlock()
				continue
			}
			room = &relayRoom{ends: map[uint8]*net.UDPAddr{}}
			r.rooms[pkt.Token] = room
		}
		room.ends[pkt.Player] = addr
		room.lastSeen = now
		other := room.ends[3-pkt.Player]
		r.mu.Unlock()
		if other == nil {
			continue // friend not here yet; hello retransmits cover it
		}
		if err := r.forward(buf[:n], other); err == nil {
			r.mu.Lock()
			r.forwarded++
			r.mu.Unlock()
		}
	}
}

// forward sends one packet, with the sandbox EPERM fallback:
// close listener, send via connected socket from same local
// address, reopen listener. Real Windows uses WriteToUDP directly.
func (r *Relay) forward(raw []byte, other *net.UDPAddr) error {
	r.connMu.Lock()
	defer r.connMu.Unlock()
	if _, err := r.conn.WriteToUDP(raw, other); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EACCES) {
		return err
	}
	local := r.conn.LocalAddr().(*net.UDPAddr)
	r.conn.Close()
	d, err := net.DialUDP("udp4", local, other)
	if err == nil {
		_, err = d.Write(raw)
		d.Close()
	}
	for i := 0; i < 20; i++ {
		if c, lerr := net.ListenUDP("udp4", local); lerr == nil {
			tuneSocket(c)
			r.conn = c
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}
