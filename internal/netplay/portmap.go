package netplay

// Automatic UDP port mapping on the room creator's router, so no
// manual port forwarding is needed: UPnP IGD (SSDP discovery +
// SOAP AddPortMapping) and NAT-PMP (RFC 6886, UDP to the gateway)
// are tried concurrently, first success wins. A mapping makes the
// router forward external UDP <port> to this PC regardless of NAT
// filtering/symmetric mapping behaviour — the exact failure when
// STUN shows a remapped public port (e.g. listening 27513, public
// 54637) and hole punching gets 0 packets both ways.
//
// Honest limits: UPnP must be enabled on the router (default on
// most home routers, off on some ISP ones); behind CGNAT the
// mapping lands on the ISP NAT, not the internet — detected by
// comparing the router's external IP with the STUN public IP.

import (
	"context"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PortMapResult is one successful (or attempted) router mapping.
type PortMapResult struct {
	Method       string // "UPnP" or "NAT-PMP"
	ExternalIP   string // router's WAN IP, if reported
	ExternalPort int
	InternalPort int
	LeaseSeconds int
	release      func()
}

// Release removes the mapping (best effort). Safe on nil.
func (r *PortMapResult) Release() {
	if r != nil && r.release != nil {
		r.release()
	}
}

const portMapLease = 3600

// MapUDPPort tries UPnP and NAT-PMP concurrently to map external
// UDP port -> this PC's internal port. Bounded by ctx/timeout.
func MapUDPPort(ctx context.Context, internalPort int, timeout time.Duration) (*PortMapResult, error) {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type outcome struct {
		res *PortMapResult
		err error
	}
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, fn := range []func(context.Context, int) (*PortMapResult, error){mapViaUPnP, mapViaNATPMP} {
		wg.Add(1)
		go func(fn func(context.Context, int) (*PortMapResult, error)) {
			defer wg.Done()
			res, err := fn(ctx, internalPort)
			results <- outcome{res, err}
		}(fn)
	}
	go func() { wg.Wait(); close(results) }()
	var errs []string
	for o := range results {
		if o.err == nil && o.res != nil {
			// First success wins; release any later duplicate.
			go func() {
				for extra := range results {
					extra.res.Release()
				}
			}()
			return o.res, nil
		}
		if o.err != nil {
			errs = append(errs, o.err.Error())
		}
	}
	sort.Strings(errs)
	return nil, fmt.Errorf("automatic port mapping failed (%s). Fix: enable UPnP on the router, or forward UDP %d to this PC manually, or use a relay room (pescoop relay on a reachable PC/VPS)", strings.Join(errs, "; "), internalPort)
}

// gatewayCandidates guesses default-gateway IPv4s from local
// interfaces (x.y.z.1 / .254). NAT-PMP has no discovery of its own.
func gatewayCandidates() []string {
	seen := map[string]bool{}
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		for _, last := range []byte{1, 254} {
			gw := net.IPv4(ip[0], ip[1], ip[2], last).String()
			if gw != ip.String() && !seen[gw] {
				seen[gw] = true
				out = append(out, gw)
			}
		}
	}
	sort.Strings(out)
	return out
}

// --- NAT-PMP (RFC 6886) ---

func encodeNATPMPRequest(internal, external, lifetime int) []byte {
	b := make([]byte, 12)
	b[0], b[1] = 0, 1 // version 0, opcode 1 = map UDP
	binary.BigEndian.PutUint16(b[4:6], uint16(internal))
	binary.BigEndian.PutUint16(b[6:8], uint16(external))
	binary.BigEndian.PutUint32(b[8:12], uint32(lifetime))
	return b
}

func parseNATPMPResponse(b []byte, internal int) (int, error) {
	if len(b) < 16 || b[0] != 0 || b[1] != 129 {
		return 0, fmt.Errorf("not a NAT-PMP mapping response")
	}
	if code := binary.BigEndian.Uint16(b[2:4]); code != 0 {
		return 0, fmt.Errorf("NAT-PMP refused the mapping (result %d)", code)
	}
	if int(binary.BigEndian.Uint16(b[8:10])) != internal {
		return 0, fmt.Errorf("NAT-PMP answered for a different internal port")
	}
	ext := int(binary.BigEndian.Uint16(b[10:12]))
	if ext == 0 {
		return 0, fmt.Errorf("NAT-PMP gave no external port")
	}
	return ext, nil
}

func mapViaNATPMP(ctx context.Context, internalPort int) (*PortMapResult, error) {
	gateways := gatewayCandidates()
	if len(gateways) == 0 {
		return nil, fmt.Errorf("NAT-PMP: no gateway candidate found")
	}
	var lastErr error
	for _, gw := range gateways {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("NAT-PMP: %v", ctx.Err())
		default:
		}
		ext, err := natpmpMap(ctx, gw, internalPort, internalPort, portMapLease)
		if err != nil {
			lastErr = err
			continue
		}
		gateway := gw
		return &PortMapResult{Method: "NAT-PMP", ExternalPort: ext, InternalPort: internalPort,
			LeaseSeconds: portMapLease,
			release: func() {
				c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_, _ = natpmpMap(c, gateway, internalPort, ext, 0)
			}}, nil
	}
	return nil, fmt.Errorf("NAT-PMP: %v", lastErr)
}

func natpmpMap(ctx context.Context, gateway string, internal, external, lifetime int) (int, error) {
	addr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(gateway, "5351"))
	if err != nil {
		return 0, err
	}
	conn, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if deadline.IsZero() {
		deadline = time.Now().Add(2 * time.Second)
	}
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write(encodeNATPMPRequest(internal, external, lifetime)); err != nil {
		return 0, err
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		return 0, fmt.Errorf("gateway %s did not answer NAT-PMP", gateway)
	}
	return parseNATPMPResponse(buf[:n], internal)
}

// --- UPnP IGD ---

func parseSSDPResponse(b []byte) (string, error) {
	for _, line := range strings.Split(string(b), "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "location:") {
			loc := strings.TrimSpace(line[len("location:"):])
			if loc != "" {
				return loc, nil
			}
		}
	}
	return "", fmt.Errorf("SSDP answer had no LOCATION")
}

type upnpService struct {
	Type       string `xml:"serviceType"`
	ControlURL string `xml:"controlURL"`
}
type upnpDevice struct {
	Services []upnpService `xml:"serviceList>service"`
	Devices  []upnpDevice  `xml:"deviceList>device"`
}
type upnpRoot struct {
	Device upnpDevice `xml:"device"`
}

func findWANService(d upnpDevice) (upnpService, bool) {
	for _, s := range d.Services {
		if strings.Contains(s.Type, "WANIPConnection") || strings.Contains(s.Type, "WANPPPConnection") {
			return s, true
		}
	}
	for _, sub := range d.Devices {
		if s, ok := findWANService(sub); ok {
			return s, true
		}
	}
	return upnpService{}, false
}

func parseUPnPDescription(b []byte, location string) (controlURL, serviceType string, err error) {
	var root upnpRoot
	if err := xml.Unmarshal(b, &root); err != nil {
		return "", "", fmt.Errorf("router description was not valid UPnP XML: %v", err)
	}
	svc, ok := findWANService(root.Device)
	if !ok || svc.ControlURL == "" {
		return "", "", fmt.Errorf("router has no WANIPConnection service (UPnP port mapping unsupported)")
	}
	base, err := url.Parse(location)
	if err != nil {
		return "", "", err
	}
	ref, err := url.Parse(svc.ControlURL)
	if err != nil {
		return "", "", err
	}
	return base.ResolveReference(ref).String(), svc.Type, nil
}

func buildUPnPAddPortMapping(serviceType string, external, internal int, internalIP string, lease int) string {
	return fmt.Sprintf(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:AddPortMapping xmlns:u="%s"><NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>UDP</NewProtocol><NewInternalPort>%d</NewInternalPort><NewInternalClient>%s</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>pescoop</NewPortMappingDescription><NewLeaseDuration>%d</NewLeaseDuration></u:AddPortMapping></s:Body></s:Envelope>`,
		serviceType, external, internal, internalIP, lease)
}

func buildUPnPDeletePortMapping(serviceType string, external int) string {
	return fmt.Sprintf(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:DeletePortMapping xmlns:u="%s"><NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>UDP</NewProtocol></u:DeletePortMapping></s:Body></s:Envelope>`,
		serviceType, external)
}

func buildUPnPGetExternalIP(serviceType string) string {
	return fmt.Sprintf(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:GetExternalIPAddress xmlns:u="%s"></u:GetExternalIPAddress></s:Body></s:Envelope>`, serviceType)
}

func parseUPnPExternalIP(b []byte) (string, error) {
	s := string(b)
	start := strings.Index(s, "<NewExternalIPAddress>")
	end := strings.Index(s, "</NewExternalIPAddress>")
	if start < 0 || end < 0 || end <= start {
		return "", fmt.Errorf("router did not report an external IP")
	}
	ip := strings.TrimSpace(s[start+len("<NewExternalIPAddress>") : end])
	if net.ParseIP(ip) == nil {
		return "", fmt.Errorf("router reported a bad external IP %q", ip)
	}
	return ip, nil
}

func upnpSOAP(ctx context.Context, controlURL, serviceType, action, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", strconv.Quote(serviceType+"#"+action))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return b, fmt.Errorf("router refused %s (HTTP %d): %s", action, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return b, nil
}

func discoverUPnP(ctx context.Context) (string, error) {
	addr, err := net.ResolveUDPAddr("udp4", "239.255.255.250:1900")
	if err != nil {
		return "", err
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return "", err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if deadline.IsZero() {
		deadline = time.Now().Add(2 * time.Second)
	}
	_ = conn.SetDeadline(deadline)
	for _, st := range []string{
		"urn:schemas-upnp-org:device:InternetGatewayDevice:2",
		"urn:schemas-upnp-org:device:InternetGatewayDevice:1",
		"urn:schemas-upnp-org:service:WANIPConnection:1",
	} {
		msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: " + st + "\r\n\r\n"
		_, _ = conn.WriteToUDP([]byte(msg), addr)
	}
	buf := make([]byte, 4096)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return "", fmt.Errorf("no UPnP router answered SSDP discovery (UPnP may be off on the router)")
		}
		if loc, err := parseSSDPResponse(buf[:n]); err == nil {
			return loc, nil
		}
	}
}

func mapViaUPnP(ctx context.Context, internalPort int) (*PortMapResult, error) {
	location, err := discoverUPnP(ctx)
	if err != nil {
		return nil, fmt.Errorf("UPnP: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("UPnP: fetching router description failed: %v", err)
	}
	desc, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	resp.Body.Close()
	controlURL, serviceType, err := parseUPnPDescription(desc, location)
	if err != nil {
		return nil, fmt.Errorf("UPnP: %v", err)
	}
	internalIP := LocalIPv4()
	// Try the exact port first; if another app holds it, nearby ports.
	var lastErr error
	for _, external := range []int{internalPort, internalPort + 1, internalPort + 2} {
		body := buildUPnPAddPortMapping(serviceType, external, internalPort, internalIP, portMapLease)
		if _, err := upnpSOAP(ctx, controlURL, serviceType, "AddPortMapping", body); err != nil {
			// Some routers reject a lease; retry permanent (0).
			body = buildUPnPAddPortMapping(serviceType, external, internalPort, internalIP, 0)
			if _, err2 := upnpSOAP(ctx, controlURL, serviceType, "AddPortMapping", body); err2 != nil {
				lastErr = err2
				continue
			}
		}
		res := &PortMapResult{Method: "UPnP", ExternalPort: external, InternalPort: internalPort, LeaseSeconds: portMapLease}
		if b, err := upnpSOAP(ctx, controlURL, serviceType, "GetExternalIPAddress", buildUPnPGetExternalIP(serviceType)); err == nil {
			res.ExternalIP, _ = parseUPnPExternalIP(b)
		}
		ext := external
		res.release = func() {
			c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = upnpSOAP(c, controlURL, serviceType, "DeletePortMapping", buildUPnPDeletePortMapping(serviceType, ext))
		}
		return res, nil
	}
	return nil, fmt.Errorf("UPnP: %v", lastErr)
}

// ClassifyNAT names the NAT behaviour from STUN endpoints observed
// from the same socket toward different destinations.
func ClassifyNAT(endpoints []*net.UDPAddr) string {
	var eps []*net.UDPAddr
	for _, e := range endpoints {
		if e != nil {
			eps = append(eps, e)
		}
	}
	if len(eps) == 0 {
		return "unknown (STUN did not answer)"
	}
	if len(eps) == 1 {
		return fmt.Sprintf("unknown (only one STUN endpoint %s; mapping may be destination-dependent)", eps[0])
	}
	same := true
	for _, e := range eps[1:] {
		if e.String() != eps[0].String() {
			same = false
		}
	}
	if same {
		return fmt.Sprintf("endpoint-independent mapping (%s toward every STUN server): hole punching should work once both sides send", eps[0])
	}
	delta := eps[1].Port - eps[0].Port
	if eps[0].IP.Equal(eps[1].IP) && delta != 0 && delta >= -4 && delta <= 4 {
		return fmt.Sprintf("symmetric NAT, sequential port allocation (%s then %s, delta %+d): port prediction/spray can work", eps[0], eps[1], delta)
	}
	return fmt.Sprintf("symmetric NAT (%s then %s): mapping changes per destination, hole punching is unreliable; UPnP mapping or relay is the fix", eps[0], eps[1])
}

// PredictedPorts lists ports to spray hellos at around a known
// public port: exact first, then sequential-allocation neighbours.
func PredictedPorts(base, delta int) []int {
	if base <= 0 || base > 65535 {
		return nil
	}
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		if p >= 1 && p <= 65535 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(base)
	step := delta
	if step == 0 {
		step = 1
	}
	for i := 1; i <= 24; i++ {
		add(base + step*i)
		add(base - step*i)
	}
	return out
}
