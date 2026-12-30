package netplay

// STUN (RFC 5389) public-endpoint discovery for NAT hole punching.
//
// The room creator asks a public STUN server "what address do you
// see me from?" using the SAME UDP socket the room will listen on.
// That matters: the answer is the NAT mapping for that exact local
// port, so the room code can carry the public IP:port and the
// joiner's hello packets land on the mapping the creator's STUN
// request just opened. A different socket would discover a mapping
// for the wrong port and the punch would miss.
//
// STUN only discovers the endpoint; it is not a relay and carries no
// game traffic. Symmetric NAT / CGNAT can still defeat the punch
// (the mapping depends on the destination) — see docs/low-latency.md.

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	stunMagicCookie   = 0x2112a442
	stunBindingReq    = 0x0001
	stunBindingOK     = 0x0101
	stunAttrMapped    = 0x0001 // MAPPED-ADDRESS (plain)
	stunAttrXORMapped = 0x0020 // XOR-MAPPED-ADDRESS (RFC 5389)
	stunHeaderSize    = 20
)

// DefaultSTUNServers are public STUN servers tried in order. They
// only ever see a 20-byte binding request from the room socket.
// Override with Options.STUNServers, the CLI --stun flag, or the
// PESCOOP_STUN_SERVERS environment variable (comma-separated
// host:port list, or "off" to disable discovery entirely).
var DefaultSTUNServers = []string{
	"stun.l.google.com:19302",
	"stun1.l.google.com:19302",
	"stun.cloudflare.com:3478",
}

// DefaultSTUNTimeout bounds the whole discovery (all servers), so
// creating a room never stalls for long on a dead network.
const DefaultSTUNTimeout = 1500 * time.Millisecond

// Options tunes room creation/joining. The zero value is the
// lowest-latency default: STUN discovery on, default servers.
type Options struct {
	// STUNServers replaces DefaultSTUNServers when non-nil. An
	// explicitly empty slice disables discovery.
	STUNServers []string
	// STUNTimeout bounds total discovery time; 0 = DefaultSTUNTimeout.
	STUNTimeout time.Duration
	// DisableSTUN skips discovery; the room code carries the local
	// address (same LAN/VPN, or forward UDP 27513).
	DisableSTUN bool
	// RelayAddr (host:port of a `pescoop relay`) routes the room
	// through that relay instead of direct hole punching. Creator
	// only; the joiner learns it from the PESR- room code.
	RelayAddr string
	// DisablePortMap skips UPnP/NAT-PMP automatic router mapping.
	DisablePortMap bool
	// PortMapTimeout bounds automatic mapping; 0 = 2.5s.
	PortMapTimeout time.Duration
}

// STUNOptions parses a user STUN spec (CLI --stun, GUI field):
// "" = defaults, "off"/"none" = disabled, otherwise a
// comma-separated host:port server list.
func STUNOptions(spec string) Options {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "":
		return Options{}
	case strings.EqualFold(spec, "off") || strings.EqualFold(spec, "none"):
		return Options{DisableSTUN: true}
	default:
		var servers []string
		for _, s := range strings.Split(spec, ",") {
			if s = strings.TrimSpace(s); s != "" {
				servers = append(servers, s)
			}
		}
		return Options{STUNServers: servers}
	}
}

// resolvedOptions is Options after env/defaults are applied.
// explicit records whether the user configured STUN themselves
// (options or env): explicit config is honoured even on a loopback
// bind, while defaults are skipped there (a public endpoint for a
// 127.0.0.1 room is meaningless and would slow local tests).
type resolvedOptions struct {
	servers        []string
	timeout        time.Duration
	explicit       bool
	relayAddr      string
	relay          bool
	disablePortMap bool
	portMapTimeout time.Duration
}

func resolveOptions(opts Options) resolvedOptions {
	r := resolvedOptions{servers: DefaultSTUNServers, timeout: opts.STUNTimeout,
		relayAddr: opts.RelayAddr, disablePortMap: opts.DisablePortMap, portMapTimeout: opts.PortMapTimeout}
	if r.timeout <= 0 {
		r.timeout = DefaultSTUNTimeout
	}
	if opts.STUNServers != nil {
		r.servers, r.explicit = opts.STUNServers, true
	} else if env := strings.TrimSpace(os.Getenv("PESCOOP_STUN_SERVERS")); env != "" {
		r.explicit = true
		if strings.EqualFold(env, "off") || strings.EqualFold(env, "none") {
			r.servers = nil
		} else {
			r.servers = nil // env replaces defaults, never appends
			for _, s := range strings.Split(env, ",") {
				if s = strings.TrimSpace(s); s != "" {
					r.servers = append(r.servers, s)
				}
			}
		}
	}
	if opts.DisableSTUN {
		r.servers, r.explicit = nil, true
	}
	return r
}

func encodeSTUNBindingRequest(txn [12]byte) []byte {
	req := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(req[0:2], stunBindingReq)
	binary.BigEndian.PutUint16(req[2:4], 0) // no attributes
	binary.BigEndian.PutUint32(req[4:8], stunMagicCookie)
	copy(req[8:20], txn[:])
	return req
}

// parseSTUNBindingResponse extracts the mapped IPv4 endpoint from a
// binding success response, preferring XOR-MAPPED-ADDRESS (the
// address XORed with the magic cookie, so NATs that rewrite plain
// addresses in payloads cannot corrupt it) and falling back to a
// plain MAPPED-ADDRESS from older servers.
func parseSTUNBindingResponse(b []byte, txn [12]byte) (*net.UDPAddr, error) {
	bad := fmt.Errorf("that is not a STUN binding response. Fix: check the STUN server address, or set PESCOOP_STUN_SERVERS=off and forward UDP %d instead", DefaultPort)
	if len(b) < stunHeaderSize ||
		binary.BigEndian.Uint16(b[0:2]) != stunBindingOK ||
		binary.BigEndian.Uint32(b[4:8]) != stunMagicCookie ||
		string(b[8:20]) != string(txn[:]) {
		return nil, bad
	}
	length := int(binary.BigEndian.Uint16(b[2:4]))
	if stunHeaderSize+length > len(b) {
		return nil, bad
	}
	var plain *net.UDPAddr
	for off := stunHeaderSize; off+4 <= stunHeaderSize+length; {
		attrType := binary.BigEndian.Uint16(b[off : off+2])
		attrLen := int(binary.BigEndian.Uint16(b[off+2 : off+4]))
		val := off + 4
		if val+attrLen > stunHeaderSize+length {
			return nil, bad
		}
		if (attrType == stunAttrXORMapped || attrType == stunAttrMapped) && attrLen >= 8 {
			if b[val+1] != 0x01 { // IPv4 family only; room codes are IPv4
				return nil, bad
			}
			port := binary.BigEndian.Uint16(b[val+2 : val+4])
			ip := net.IPv4(b[val+4], b[val+5], b[val+6], b[val+7]).To4()
			if attrType == stunAttrXORMapped {
				port ^= uint16(stunMagicCookie >> 16)
				ip = net.IPv4(ip[0]^0x21, ip[1]^0x12, ip[2]^0xa4, ip[3]^0x42)
				return &net.UDPAddr{IP: ip, Port: int(port)}, nil
			}
			plain = &net.UDPAddr{IP: ip, Port: int(port)}
		}
		off = val + attrLen
		if pad := attrLen % 4; pad != 0 { // attributes are 4-byte aligned
			off += 4 - pad
		}
	}
	if plain != nil {
		return plain, nil
	}
	return nil, bad
}

// discoverPublicEndpoint asks each STUN server in turn, from conn
// itself, until one answers or the total timeout budget runs out.
// Junk / other rooms' packets on the socket are ignored while
// waiting. It returns the endpoint and the socket to use for the
// room: normally conn itself, ready for peer traffic on the NAT
// mapping the STUN request just opened.
//
// One environment quirk: some sandboxes/firewalls refuse sendto on
// an unconnected socket (EPERM) while allowing connected UDP. Then
// discovery retries over a connected socket bound to the SAME
// local address — same internal port, so the same NAT mapping —
// and reopens the listener on that address. The returned socket
// may therefore be a replacement; callers must use it.
func discoverPublicEndpoint(conn *net.UDPConn, servers []string, timeout time.Duration) (*net.UDPAddr, *net.UDPConn, error) {
	if len(servers) == 0 {
		return nil, conn, fmt.Errorf("STUN discovery is off. Fix: unset PESCOOP_STUN_SERVERS=off, or forward UDP %d to this PC", DefaultPort)
	}
	if timeout <= 0 {
		timeout = DefaultSTUNTimeout
	}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 2048)
	var lastErr error
	for i, server := range servers {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		// Split the remaining budget across the servers still to
		// try, so one black-holed server cannot eat it all.
		attempt := remaining / time.Duration(len(servers)-i)
		addr, err := net.ResolveUDPAddr("udp4", server)
		if err != nil {
			lastErr = err
			continue
		}
		var txn [12]byte
		if _, err := rand.Read(txn[:]); err != nil {
			_ = conn.SetReadDeadline(time.Time{})
			return nil, conn, err
		}
		if _, err := conn.WriteToUDP(encodeSTUNBindingRequest(txn), addr); err != nil {
			lastErr = err
			if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
				endpoint, replacement, ferr := discoverConnected(conn, addr, txn, attempt)
				if replacement != nil {
					conn = replacement
				}
				if ferr == nil {
					_ = conn.SetReadDeadline(time.Time{})
					return endpoint, conn, nil
				}
				lastErr = ferr
				if replacement == nil {
					// Local address lost; room cannot continue.
					return nil, nil, ferr
				}
			}
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(attempt))
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				lastErr = err
				break
			}
			if endpoint, err := parseSTUNBindingResponse(buf[:n], txn); err == nil {
				_ = conn.SetReadDeadline(time.Time{})
				return endpoint, conn, nil
			}
			// Not our STUN answer; keep waiting until the deadline.
		}
	}
	_ = conn.SetReadDeadline(time.Time{})
	return nil, conn, fmt.Errorf("could not discover your public address via STUN (%v). Fix: check your internet connection, or forward UDP %d to this PC and use the local room code on your LAN/VPN", lastErr, DefaultPort)
}

// discoverConnected is the EPERM fallback: close the listener,
// ask STUN over a connected socket from the same local address
// (same NAT mapping), then reopen the listener there. Always
// returns a usable listener unless the local address itself is
// lost, in which case replacement is nil.
func discoverConnected(conn *net.UDPConn, server *net.UDPAddr, txn [12]byte, attempt time.Duration) (*net.UDPAddr, *net.UDPConn, error) {
	local, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return nil, conn, fmt.Errorf("room socket has no local address. Fix: create the room again")
	}
	conn.Close()
	reopen := func() *net.UDPConn {
		for i := 0; i < 20; i++ {
			if c, err := net.ListenUDP("udp4", local); err == nil {
				tuneSocket(c)
				return c
			}
			time.Sleep(25 * time.Millisecond)
		}
		return nil
	}
	dial, err := net.DialUDP("udp4", local, server)
	if err != nil {
		return nil, reopen(), err
	}
	tuneSocket(dial)
	var endpoint *net.UDPAddr
	var discErr error
	if _, err := dial.Write(encodeSTUNBindingRequest(txn)); err != nil {
		discErr = err
	} else {
		_ = dial.SetReadDeadline(time.Now().Add(attempt))
		buf := make([]byte, 2048)
		for endpoint == nil {
			n, err := dial.Read(buf)
			if err != nil {
				discErr = err
				break
			}
			if ep, err := parseSTUNBindingResponse(buf[:n], txn); err == nil {
				endpoint = ep
			}
		}
	}
	dial.Close()
	listener := reopen()
	if listener == nil {
		return nil, nil, fmt.Errorf("could not reopen UDP %s after STUN discovery. Fix: close other pescoop copies, then create the room again", local)
	}
	return endpoint, listener, discErr
}

// discoverEndpoints asks up to two STUN servers from the same
// socket, sequentially, returning every distinct answer. Comparing
// them classifies the NAT (ClassifyNAT): same endpoint toward both
// = endpoint-independent; different port = symmetric. The first
// endpoint is the one for the room code.
func discoverEndpoints(conn *net.UDPConn, servers []string, timeout time.Duration) ([]*net.UDPAddr, *net.UDPConn, error) {
	if len(servers) == 0 {
		return nil, conn, fmt.Errorf("STUN discovery is off")
	}
	if timeout <= 0 {
		timeout = DefaultSTUNTimeout
	}
	deadline := time.Now().Add(timeout)
	var endpoints []*net.UDPAddr
	var lastErr error
	tried := 0
	for _, server := range servers {
		if tried >= 2 {
			break
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		// First answer gets half the budget; classification probe
		// gets whatever remains, never delaying room creation.
		attempt := remaining
		if len(endpoints) == 0 && len(servers) > 1 {
			attempt = remaining / 2
		}
		ep, replacement, err := discoverPublicEndpoint(conn, []string{server}, attempt)
		if replacement == nil {
			return endpoints, nil, err
		}
		conn = replacement
		tried++
		if err != nil {
			lastErr = err
			continue
		}
		endpoints = append(endpoints, ep)
	}
	if len(endpoints) == 0 {
		return nil, conn, lastErr
	}
	return endpoints, conn, nil
}
