// Package dllbridge is the loopback wire protocol between the
// in-game dinput8 proxy DLL (dll/dinput8_proxy.cpp, same layout)
// and pescoop.exe. Loopback UDP only: the DLL reports frame/input
// observation; pescoop will later send delayed inputs/state back.
// No game memory is written by this protocol in slice 1 (ADR-0003).
package dllbridge

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"time"
)

const (
	// DefaultAddr is where pescoop listens for the DLL.
	DefaultAddr = "127.0.0.1:27515"
	PacketSize  = 48
	Version     = 1
)

var magic = [4]byte{'P', 'S', 'C', 'P'}

type Kind uint8

const (
	KindHello   Kind = 1 // DLL loaded, DirectInput8Create seen
	KindFrame   Kind = 2 // input poll frame report
	KindInput   Kind = 3 // captured pad state
	KindState   Kind = 4 // state hash checkpoint (creator authoritative)
	KindCommand Kind = 5 // pescoop -> DLL (future: delayed input/state)
	KindAck     Kind = 6
)

func (k Kind) valid() bool { return k >= KindHello && k <= KindAck }

// Packet layout (little-endian, 48 bytes, mirrored in C++):
// magic[4] ver kind pad[2] seq u32 frame u64 tick_ms u64
// polls u64 state_hash u32 buttons u16 lx i16 ly i16 pad[2]
type Packet struct {
	Kind      Kind
	Seq       uint32
	Frame     uint64
	TickMS    uint64
	Polls     uint64
	StateHash uint32
	Buttons   uint16
	LX, LY    int16
}

func (p Packet) Encode() []byte {
	b := make([]byte, PacketSize)
	copy(b, magic[:])
	b[4] = Version
	b[5] = byte(p.Kind)
	binary.LittleEndian.PutUint32(b[8:], p.Seq)
	binary.LittleEndian.PutUint64(b[12:], p.Frame)
	binary.LittleEndian.PutUint64(b[20:], p.TickMS)
	binary.LittleEndian.PutUint64(b[28:], p.Polls)
	binary.LittleEndian.PutUint32(b[36:], p.StateHash)
	binary.LittleEndian.PutUint16(b[40:], p.Buttons)
	binary.LittleEndian.PutUint16(b[42:], uint16(p.LX))
	binary.LittleEndian.PutUint16(b[44:], uint16(p.LY))
	return b
}

func Decode(b []byte) (Packet, error) {
	if len(b) != PacketSize {
		return Packet{}, fmt.Errorf("dll packet size %d, want %d", len(b), PacketSize)
	}
	if [4]byte(b[:4]) != magic {
		return Packet{}, fmt.Errorf("dll packet bad magic %q", b[:4])
	}
	if b[4] != Version {
		return Packet{}, fmt.Errorf("dll packet version %d, want %d. Fix: reinstall DLL from this pescoop version", b[4], Version)
	}
	k := Kind(b[5])
	if !k.valid() {
		return Packet{}, fmt.Errorf("dll packet unknown kind %d", k)
	}
	return Packet{
		Kind: k, Seq: binary.LittleEndian.Uint32(b[8:]),
		Frame: binary.LittleEndian.Uint64(b[12:]), TickMS: binary.LittleEndian.Uint64(b[20:]),
		Polls: binary.LittleEndian.Uint64(b[28:]), StateHash: binary.LittleEndian.Uint32(b[36:]),
		Buttons: binary.LittleEndian.Uint16(b[40:]),
		LX:      int16(binary.LittleEndian.Uint16(b[42:])), LY: int16(binary.LittleEndian.Uint16(b[44:])),
	}, nil
}

// Status is the plain-language DLL state for GUI/CLI.
type Status struct {
	Connected bool   `json:"connected"`
	Frame     uint64 `json:"frame"`
	Polls     uint64 `json:"polls"`
	Packets   uint64 `json:"packets"`
	LastSeen  string `json:"last_seen,omitempty"`
	Message   string `json:"message"`
}

type Listener struct {
	conn *net.UDPConn
	mu   sync.Mutex
	last Packet
	seen time.Time
	n    uint64
	now  func() time.Time
}

func Listen(addr string) (*Listener, error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	if !ua.IP.IsLoopback() {
		return nil, fmt.Errorf("dll bridge must stay on loopback, got %s", addr)
	}
	c, err := net.ListenUDP("udp", ua)
	if err != nil {
		return nil, fmt.Errorf("dll bridge listen %s: %w. Fix: close the other pescoop copy using it", addr, err)
	}
	return &Listener{conn: c, now: time.Now}, nil
}

func (l *Listener) Addr() string { return l.conn.LocalAddr().String() }
func (l *Listener) Close() error { return l.conn.Close() }

// Serve reads DLL packets until ctx ends. Bounded: one goroutine,
// fixed buffer, garbage dropped.
func (l *Listener) Serve(ctx context.Context) {
	go func() { <-ctx.Done(); _ = l.conn.Close() }()
	buf := make([]byte, 2048)
	for {
		n, _, err := l.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		p, err := Decode(buf[:n])
		if err != nil {
			continue
		}
		l.mu.Lock()
		l.last, l.seen, l.n = p, l.now(), l.n+1
		l.mu.Unlock()
	}
}

func (l *Listener) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n == 0 {
		return Status{Message: "DLL not seen yet. Fix: install DLL into game folder (pescoop dll install), then start PES 2013"}
	}
	age := l.now().Sub(l.seen)
	st := Status{Connected: age < 3*time.Second, Frame: l.last.Frame, Polls: l.last.Polls,
		Packets: l.n, LastSeen: l.seen.Format("15:04:05")}
	if st.Connected {
		st.Message = fmt.Sprintf("DLL connected inside PES: frame %d, input polls %d", st.Frame, st.Polls)
	} else {
		st.Message = "DLL was connected but went silent (game closed?). Fix: restart PES 2013"
	}
	return st
}
