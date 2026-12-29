package netplay

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestDelayFramesWithJitter(t *testing.T) {
	ms := time.Millisecond
	cases := []struct {
		rtt, jitter time.Duration
		want        int
	}{
		{0, 0, 2},
		{20 * ms, 0, 2},       // same as DelayFrames without jitter
		{60 * ms, 0, 3},       // same as DelayFrames without jitter
		{60 * ms, 20 * ms, 4}, // jitter adds a frame of headroom
		{20 * ms, 30 * ms, 4}, // low RTT but spiky: jitter dominates
		{120 * ms, 0, 5},
		{time.Second, 200 * ms, 12}, // clamped
	}
	for _, c := range cases {
		if got := DelayFramesWithJitter(c.rtt, c.jitter, FrameDuration); got != c.want {
			t.Fatalf("rtt %s jitter %s delay=%d want %d", c.rtt, c.jitter, got, c.want)
		}
	}
	// DelayFrames stays the zero-jitter special case.
	if DelayFrames(60*ms, FrameDuration) != DelayFramesWithJitter(60*ms, 0, FrameDuration) {
		t.Fatal("DelayFrames diverged from DelayFramesWithJitter(rtt, 0)")
	}
}

func TestRTTJitterEstimator(t *testing.T) {
	var e rttEstimator
	for i := 0; i < 20; i++ {
		e.update(50 * time.Millisecond)
	}
	if e.rtt != 50*time.Millisecond || e.jitter != 0 {
		t.Fatalf("constant samples: rtt=%s jitter=%s", e.rtt, e.jitter)
	}
	// Alternating samples: RFC 3550 style jitter must grow, bounded
	// by the swing, while EWMA RTT stays near the mean.
	var spiky rttEstimator
	for i := 0; i < 40; i++ {
		if i%2 == 0 {
			spiky.update(20 * time.Millisecond)
		} else {
			spiky.update(80 * time.Millisecond)
		}
	}
	if spiky.jitter < 5*time.Millisecond || spiky.jitter > 60*time.Millisecond {
		t.Fatalf("spiky jitter %s out of expected band", spiky.jitter)
	}
	if spiky.rtt < 35*time.Millisecond || spiky.rtt > 65*time.Millisecond {
		t.Fatalf("spiky rtt %s not near mean", spiky.rtt)
	}
	// EWMA converges after a step change.
	var step rttEstimator
	step.update(100 * time.Millisecond)
	for i := 0; i < 20; i++ {
		step.update(20 * time.Millisecond)
	}
	if step.rtt > 25*time.Millisecond {
		t.Fatalf("EWMA did not converge: %s", step.rtt)
	}
}

func TestAdaptiveRedundancyWindow(t *testing.T) {
	ms := time.Millisecond
	cases := []struct {
		rtt, jitter time.Duration
		repeats     int
		want        int
	}{
		{0, 0, 0, 8}, // unknown path: safe wide window
		{20 * ms, 2 * ms, 0, 4},
		{40 * ms, 5 * ms, 0, 4}, // boundary still low
		{41 * ms, 0, 0, 8},
		{20 * ms, 6 * ms, 0, 8}, // jittery: keep FEC wide
		{20 * ms, 2 * ms, 1, 8}, // observed loss/repeat: keep wide
		{120 * ms, 0, 0, 8},
	}
	for _, c := range cases {
		if got := redundancyWindow(c.rtt, c.jitter, c.repeats); got != c.want {
			t.Fatalf("rtt %s jitter %s repeats %d window=%d want %d",
				c.rtt, c.jitter, c.repeats, got, c.want)
		}
	}
}

func TestLowLatencyConstants(t *testing.T) {
	if pingInterval != 250*time.Millisecond {
		t.Fatalf("ping/NAT-keepalive interval %s, want 250ms", pingInterval)
	}
	if socketBufferSize != 64*1024 {
		t.Fatalf("socket buffer %d, want 64K (bufferbloat)", socketBufferSize)
	}
	if dscpEFToS != 46<<2 {
		t.Fatalf("DSCP EF ToS byte %d, want %d", dscpEFToS, 46<<2)
	}
}

// rawPeer counts packets by kind and can answer like a creator.
// Replies go from a connected socket bound to the same local
// address (the creator's migrate pattern): some sandboxes refuse
// sendto on unconnected sockets, connected send always works.
type rawPeer struct {
	mu     sync.Mutex
	conn   *net.UDPConn
	local  *net.UDPAddr
	counts map[uint8]int
	token  uint32
	// replyHelloAfter: answer hello only once this many hellos seen
	// (simulates hole-punch packets dropped until both sides send).
	replyHelloAfter int
}

func startRawPeer(t *testing.T, token uint32, replyHelloAfter int) *rawPeer {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	r := &rawPeer{conn: conn, local: conn.LocalAddr().(*net.UDPAddr), counts: map[uint8]int{}, token: token, replyHelloAfter: replyHelloAfter}
	go r.serve()
	t.Cleanup(func() {
		r.mu.Lock()
		r.conn.Close()
		r.mu.Unlock()
	})
	return r
}

func (r *rawPeer) reply(src *net.UDPAddr, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn.RemoteAddr() == nil {
		r.conn.Close()
		d, err := net.DialUDP("udp4", r.local, src)
		if err != nil {
			return
		}
		r.conn = d
	}
	_, _ = r.conn.Write(payload)
}

func (r *rawPeer) serve() {
	buf := make([]byte, 2048)
	for {
		r.mu.Lock()
		conn := r.conn
		r.mu.Unlock()
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			r.mu.Lock()
			changed := r.conn != conn
			r.mu.Unlock()
			if changed {
				continue
			}
			return
		}
		pkt, err := DecodePacket(buf[:n])
		if err != nil {
			continue
		}
		r.mu.Lock()
		r.counts[pkt.Kind]++
		hellos := r.counts[KindHello]
		r.mu.Unlock()
		switch pkt.Kind {
		case KindHello:
			if hellos >= r.replyHelloAfter {
				raw, _ := EncodePacket(Packet{Kind: KindHello, Token: r.token, Player: 1, Name: "Creator", SentAt: time.Now()})
				r.reply(src, raw)
			}
		case KindPing:
			raw, _ := EncodePacket(Packet{Kind: KindPong, Token: r.token, Player: 1, Seq: pkt.Seq, SentAt: pkt.SentAt})
			r.reply(src, raw)
		}
	}
}

func (r *rawPeer) count(kind uint8) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts[kind]
}

func TestJoinerRetransmitsHelloUntilConnectedThenPings(t *testing.T) {
	const token = 4242
	raw := startRawPeer(t, token, 3) // first two hellos "lost" to NAT filtering
	port := raw.local.Port
	code, err := EncodeRoomCode(Room{IP: "127.0.0.1", Port: port, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	guest, err := Join(ctx, code, "Friend")
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !guest.Stats().Connected {
		time.Sleep(10 * time.Millisecond)
	}
	if !guest.Stats().Connected {
		t.Fatalf("joiner never connected despite hello retransmit: %+v hellos=%d", guest.Stats(), raw.count(KindHello))
	}
	if got := raw.count(KindHello); got < 3 {
		t.Fatalf("only %d hellos sent, want retransmits until connected", got)
	}
	// Once connected, hello stops; 250ms ping keepalive takes over.
	hellos := raw.count(KindHello)
	time.Sleep(700 * time.Millisecond)
	if got := raw.count(KindHello); got != hellos {
		t.Fatalf("hello kept retransmitting after connect: %d -> %d", hellos, got)
	}
	if got := raw.count(KindPing); got < 2 {
		t.Fatalf("only %d pings in ~700ms+, want 250ms keepalive/RTT sampling", got)
	}
	if guest.Stats().PingMS <= 0 {
		t.Fatalf("no RTT measured from pongs: %+v", guest.Stats())
	}
}

func TestCreatorRepliesHelloToEveryRetransmit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := Create(ctx, "127.0.0.1:0", "Ali")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	room, err := DecodeRoomCode(host.RoomCode())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(room.IP), Port: room.Port})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	hello, _ := EncodePacket(Packet{Kind: KindHello, Token: room.Token, Player: 2, Name: "Friend", SentAt: time.Now()})
	buf := make([]byte, 2048)
	for i := 0; i < 2; i++ {
		if _, err := raw.Write(hello); err != nil {
			t.Fatal(err)
		}
		_ = raw.SetReadDeadline(time.Now().Add(2 * time.Second))
		for {
			n, err := raw.Read(buf)
			if err != nil {
				t.Fatalf("hello %d: no creator reply (hole-punch): %v", i, err)
			}
			pkt, err := DecodePacket(buf[:n])
			if err == nil && pkt.Kind == KindHello {
				if pkt.Name != "Ali" {
					t.Fatalf("reply name %q", pkt.Name)
				}
				break
			}
			// creator pings may interleave; keep reading for hello
		}
	}
	// No hello storm: creator replies only when spoken to.
	_ = raw.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
	for {
		n, err := raw.Read(buf)
		if err != nil {
			break // deadline: quiet, as expected
		}
		if pkt, err := DecodePacket(buf[:n]); err == nil && pkt.Kind == KindHello {
			t.Fatal("creator sent an unprompted hello (storm)")
		}
	}
}

func TestStatsExposeJitterAndAdaptiveRedundancy(t *testing.T) {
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

	// Loopback RTT is tiny: redundancy must shrink 8 -> 4 and stats
	// must expose jitter. Poll: first RTT sample can spike under load.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := guest.Stats()
		if st.PingMS > 0 && st.Redundancy == 4 {
			if st.JitterMS < 0 {
				t.Fatalf("negative jitter %+v", st)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("redundancy never adapted to 4 on loopback: %+v", guest.Stats())
}

func BenchmarkRTTJitterEstimator(b *testing.B) {
	var e rttEstimator
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e.update(time.Duration(20+i%40) * time.Millisecond)
		_ = DelayFramesWithJitter(e.rtt, e.jitter, FrameDuration)
		_ = redundancyWindow(e.rtt, e.jitter, 0)
	}
}

func BenchmarkEncodeDecodePacketRedundancy4(b *testing.B) {
	frames := make([]Frame, 4)
	for i := range frames {
		frames[i] = Frame{Seq: uint32(i), Player: 2, Pad: PadState{Buttons: ButtonA, LX: 1234}}
	}
	p := Packet{Kind: KindInput, Token: 1, Player: 2, Seq: 3, SentAt: time.Now(), Frames: frames}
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
