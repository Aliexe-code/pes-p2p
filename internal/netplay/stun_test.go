package netplay

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSTUN is a minimal RFC 5389 server for tests: it answers a
// binding request with an XOR-MAPPED-ADDRESS of mapped (or a plain
// MAPPED-ADDRESS), optionally after sending junk first.
type fakeSTUN struct {
	mu     sync.Mutex
	conn   *net.UDPConn
	local  *net.UDPAddr
	mapped *net.UDPAddr
	plain  bool
	junk   bool
	gotSrc chan *net.UDPAddr
}

func startFakeSTUN(t *testing.T, mapped string, plain, junk bool) *fakeSTUN {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	ma, err := net.ResolveUDPAddr("udp4", mapped)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSTUN{conn: conn, local: conn.LocalAddr().(*net.UDPAddr), mapped: ma, plain: plain, junk: junk, gotSrc: make(chan *net.UDPAddr, 8)}
	go f.serve()
	t.Cleanup(func() {
		f.mu.Lock()
		f.conn.Close()
		f.mu.Unlock()
	})
	return f
}

func (f *fakeSTUN) addr() string { return f.local.String() }

// reply sends from a connected socket bound to the same local
// address (the creator's migrate pattern): some sandboxes refuse
// sendto on unconnected sockets, connected send always works.
func (f *fakeSTUN) reply(src *net.UDPAddr, payloads ...[]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn.RemoteAddr() == nil {
		f.conn.Close()
		d, err := net.DialUDP("udp4", f.local, src)
		if err != nil {
			return
		}
		f.conn = d
	}
	for _, payload := range payloads {
		_, _ = f.conn.Write(payload)
	}
}

func (f *fakeSTUN) serve() {
	buf := make([]byte, 512)
	for {
		f.mu.Lock()
		conn := f.conn
		f.mu.Unlock()
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			f.mu.Lock()
			changed := f.conn != conn
			f.mu.Unlock()
			if changed {
				continue
			}
			return
		}
		req := append([]byte(nil), buf[:n]...)
		select {
		case f.gotSrc <- src:
		default:
		}
		if len(req) < 20 {
			continue
		}
		var payloads [][]byte
		if f.junk {
			// Wrong transaction ID first: client must ignore it and
			// keep waiting for the real answer on the same socket.
			bad := append([]byte(nil), req...)
			bad[8] ^= 0xff
			payloads = append(payloads, stunResponse(bad[8:20], f.mapped, f.plain))
		}
		payloads = append(payloads, stunResponse(req[8:20], f.mapped, f.plain))
		f.reply(src, payloads...)
	}
}

// stunResponse builds a binding success response independently of the
// production codec, so the test is a real oracle.
func stunResponse(txn []byte, mapped *net.UDPAddr, plain bool) []byte {
	attrType := uint16(0x0020) // XOR-MAPPED-ADDRESS
	port := uint16(mapped.Port)
	ip := mapped.IP.To4()
	if plain {
		attrType = 0x0001 // MAPPED-ADDRESS
	} else {
		port ^= 0x2112
		cookie := []byte{0x21, 0x12, 0xa4, 0x42}
		ip = net.IPv4(ip[0]^cookie[0], ip[1]^cookie[1], ip[2]^cookie[2], ip[3]^cookie[3]).To4()
	}
	out := make([]byte, 0, 32)
	out = binary.BigEndian.AppendUint16(out, 0x0101)
	out = binary.BigEndian.AppendUint16(out, 12) // one 12-byte attribute
	out = binary.BigEndian.AppendUint32(out, 0x2112a442)
	out = append(out, txn...)
	out = binary.BigEndian.AppendUint16(out, attrType)
	out = binary.BigEndian.AppendUint16(out, 8)
	out = append(out, 0, 0x01) // reserved, IPv4 family
	out = binary.BigEndian.AppendUint16(out, port)
	out = append(out, ip...)
	return out
}

func TestSTUNBindingRequestShape(t *testing.T) {
	var txn [12]byte
	copy(txn[:], "pescoop-test")
	req := encodeSTUNBindingRequest(txn)
	if len(req) != 20 {
		t.Fatalf("request len %d, want 20", len(req))
	}
	if got := binary.BigEndian.Uint16(req[0:2]); got != 0x0001 {
		t.Fatalf("type %#x, want binding request 0x0001", got)
	}
	if got := binary.BigEndian.Uint16(req[2:4]); got != 0 {
		t.Fatalf("length %d, want 0 (no attributes)", got)
	}
	if got := binary.BigEndian.Uint32(req[4:8]); got != 0x2112a442 {
		t.Fatalf("magic cookie %#x", got)
	}
	if string(req[8:20]) != "pescoop-test" {
		t.Fatalf("transaction id not copied: %q", req[8:20])
	}
}

func TestParseSTUNXORMappedAndPlainMapped(t *testing.T) {
	var txn [12]byte
	copy(txn[:], "pescoop-test")
	want := &net.UDPAddr{IP: net.ParseIP("203.0.113.7"), Port: 54321}
	for _, plain := range []bool{false, true} {
		got, err := parseSTUNBindingResponse(stunResponse(txn[:], want, plain), txn)
		if err != nil {
			t.Fatalf("plain=%v: %v", plain, err)
		}
		if got.String() != want.String() {
			t.Fatalf("plain=%v: got %s want %s", plain, got, want)
		}
	}
}

func TestParseSTUNRejectsGarbage(t *testing.T) {
	var txn [12]byte
	copy(txn[:], "pescoop-test")
	good := stunResponse(txn[:], &net.UDPAddr{IP: net.ParseIP("203.0.113.7"), Port: 1}, false)
	cases := map[string][]byte{
		"empty":      {},
		"truncated":  good[:24],
		"bad magic":  append(append([]byte(nil), good[:4]...), append([]byte{0, 0, 0, 0}, good[8:]...)...),
		"wrong type": append([]byte{0x01, 0x11}, good[2:]...),
	}
	other := txn
	other[0] ^= 0xff
	if _, err := parseSTUNBindingResponse(good, other); err == nil {
		t.Fatal("wrong transaction id accepted")
	}
	for name, b := range cases {
		if _, err := parseSTUNBindingResponse(b, txn); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestDiscoverPublicEndpointSameSocket(t *testing.T) {
	fake := startFakeSTUN(t, "203.0.113.7:54321", false, true) // junk first
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	got, usable, err := discoverPublicEndpoint(conn, []string{fake.addr()}, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn = usable
	defer conn.Close()
	if got.String() != "203.0.113.7:54321" {
		t.Fatalf("public endpoint %s", got)
	}
	// The STUN request must leave from the very socket the room will
	// use, or the NAT mapping it discovers is for the wrong port.
	select {
	case src := <-fake.gotSrc:
		if src.String() != conn.LocalAddr().String() {
			t.Fatalf("STUN sent from %s, room socket is %s", src, conn.LocalAddr())
		}
	case <-time.After(time.Second):
		t.Fatal("fake STUN saw no request")
	}
	// Deadline cleared and socket still usable for peer traffic.
	fake.reply(conn.LocalAddr().(*net.UDPAddr), []byte("peer"))
	buf := make([]byte, 64)
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "peer" {
		t.Fatalf("same socket after STUN: n=%d err=%v", n, err)
	}
}

func TestDiscoverPublicEndpointTimeoutIsFriendly(t *testing.T) {
	blackhole, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer blackhole.Close() // never replies
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, usable, err := discoverPublicEndpoint(conn, []string{blackhole.LocalAddr().String()}, 200*time.Millisecond)
	if usable != nil {
		defer usable.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("timeout error not friendly: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("discovery took %s, timeout not honoured", elapsed)
	}
}

func TestCreateRoomCodeUsesSTUNPublicEndpoint(t *testing.T) {
	fake := startFakeSTUN(t, "203.0.113.7:54321", false, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := CreateWithOptions(ctx, "127.0.0.1:0", "Ali",
		Options{STUNServers: []string{fake.addr()}, STUNTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	room, err := DecodeRoomCode(host.RoomCode())
	if err != nil {
		t.Fatal(err)
	}
	if room.IP != "203.0.113.7" || room.Port != 54321 {
		t.Fatalf("room code carries %s:%d, want STUN public endpoint", room.IP, room.Port)
	}
	st := host.Stats()
	if st.PublicEndpoint != "203.0.113.7:54321" {
		t.Fatalf("stats public endpoint %q", st.PublicEndpoint)
	}
	if !strings.Contains(strings.ToLower(st.Message), "public") {
		t.Fatalf("message does not mention public address: %q", st.Message)
	}
}

func TestCreateFallsBackToLocalWhenSTUNFails(t *testing.T) {
	blackhole, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer blackhole.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := CreateWithOptions(ctx, "127.0.0.1:0", "Ali",
		Options{STUNServers: []string{blackhole.LocalAddr().String()}, STUNTimeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	room, err := DecodeRoomCode(host.RoomCode())
	if err != nil {
		t.Fatal(err)
	}
	if room.IP != "127.0.0.1" || room.Port == 0 {
		t.Fatalf("fallback room %+v, want local bind address", room)
	}
	st := host.Stats()
	if st.PublicEndpoint != "" {
		t.Fatalf("public endpoint claimed on fallback: %q", st.PublicEndpoint)
	}
	msg := strings.ToLower(st.Message)
	if !strings.Contains(msg, "local") || !strings.Contains(msg, "27513") {
		t.Fatalf("fallback message not friendly/actionable: %q", st.Message)
	}
}

func TestSTUNServersConfigurableViaEnv(t *testing.T) {
	fake := startFakeSTUN(t, "198.51.100.9:40000", false, false)
	t.Setenv("PESCOOP_STUN_SERVERS", fake.addr())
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
	if room.IP != "198.51.100.9" || room.Port != 40000 {
		t.Fatalf("env STUN not used: room %+v", room)
	}
}

func TestResolveOptionsEnvReplacesDefaults(t *testing.T) {
	t.Setenv("PESCOOP_STUN_SERVERS", "127.0.0.1:19302")
	r := resolveOptions(Options{})
	if len(r.servers) != 1 || r.servers[0] != "127.0.0.1:19302" || !r.explicit {
		t.Fatalf("env resolve = %+v", r)
	}
	t.Setenv("PESCOOP_STUN_SERVERS", "off")
	if r := resolveOptions(Options{}); len(r.servers) != 0 {
		t.Fatalf("env off resolve = %+v", r)
	}
	// Explicit options beat env.
	if r := resolveOptions(Options{STUNServers: []string{"a:1"}}); len(r.servers) != 1 || r.servers[0] != "a:1" {
		t.Fatalf("options resolve = %+v", r)
	}
}

func TestDefaultSTUNServersAreHostPort(t *testing.T) {
	if len(DefaultSTUNServers) == 0 {
		t.Fatal("no default STUN servers")
	}
	for _, s := range DefaultSTUNServers {
		if _, _, err := net.SplitHostPort(s); err != nil {
			t.Fatalf("default STUN server %q: %v", s, err)
		}
	}
}

func TestSTUNOptionsParsing(t *testing.T) {
	if got := STUNOptions(""); got.STUNServers != nil || got.DisableSTUN {
		t.Fatalf("empty spec = %+v, want defaults", got)
	}
	if got := STUNOptions("off"); !got.DisableSTUN {
		t.Fatalf("off spec = %+v", got)
	}
	got := STUNOptions("stun.example.com:3478, 127.0.0.1:19302")
	if len(got.STUNServers) != 2 || got.STUNServers[1] != "127.0.0.1:19302" {
		t.Fatalf("list spec = %+v", got)
	}
}

func BenchmarkSTUNEncodeParse(b *testing.B) {
	var txn [12]byte
	copy(txn[:], "pescoop-test")
	resp := stunResponse(txn[:], &net.UDPAddr{IP: net.ParseIP("203.0.113.7"), Port: 54321}, false)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = encodeSTUNBindingRequest(txn)
		if _, err := parseSTUNBindingResponse(resp, txn); err != nil {
			b.Fatal(err)
		}
	}
}
