package netplay

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestRelayRoomCodeRoundTrip(t *testing.T) {
	code, err := EncodeRoomCode(Room{IP: "203.0.113.9", Port: 27514, Token: 77, Relay: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, "PESR-") {
		t.Fatalf("relay code %q want PESR- prefix", code)
	}
	room, err := DecodeRoomCode(code)
	if err != nil || !room.Relay || room.Port != 27514 || room.Token != 77 {
		t.Fatalf("decoded %+v err=%v", room, err)
	}
	// Old direct codes still decode as direct.
	old, _ := EncodeRoomCode(Room{IP: "203.0.113.9", Port: 27513, Token: 77})
	room, err = DecodeRoomCode(old)
	if err != nil || room.Relay {
		t.Fatalf("old code decoded %+v err=%v", room, err)
	}
}

func TestRelayForwardsBetweenBothPlayers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relay, err := StartRelay(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	addr := relay.Addr().String()
	host, err := CreateWithOptions(ctx, "127.0.0.1:0", "Ali", Options{RelayAddr: addr, DisableSTUN: true, DisablePortMap: true})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if !strings.HasPrefix(host.RoomCode(), "PESR-") {
		t.Fatalf("host code %q want relay code", host.RoomCode())
	}
	guest, err := Join(ctx, host.RoomCode(), "Friend")
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if host.Stats().Connected && guest.Stats().Connected {
			if !host.Stats().Relay || !guest.Stats().Relay {
				t.Fatalf("stats should say relay: %+v %+v", host.Stats(), guest.Stats())
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("relay peers never connected host=%+v guest=%+v relay=%+v", host.Stats(), guest.Stats(), relay.Stats())
}

func TestCreatorPunchToJoinerCodeConnects(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	host, err := CreateWithOptions(ctx, "127.0.0.1:0", "Ali", Options{DisableSTUN: true, DisablePortMap: true})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	guest, err := JoinWithOptions(ctx, host.RoomCode(), "Friend", Options{DisableSTUN: true, DisablePortMap: true})
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	if guest.PunchCode() == "" {
		t.Fatal("joiner must expose a punch code to send back to creator")
	}
	if err := host.PunchTo(guest.PunchCode()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if host.Stats().Connected && guest.Stats().Connected {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("punch never connected host=%+v guest=%+v", host.Stats(), guest.Stats())
}

func TestClassifyNATFromEndpoints(t *testing.T) {
	a := &net.UDPAddr{IP: net.ParseIP("203.0.113.1"), Port: 50000}
	same := &net.UDPAddr{IP: net.ParseIP("203.0.113.1"), Port: 50000}
	seq := &net.UDPAddr{IP: net.ParseIP("203.0.113.1"), Port: 50001}
	rand := &net.UDPAddr{IP: net.ParseIP("203.0.113.1"), Port: 61234}
	if got := ClassifyNAT([]*net.UDPAddr{a, same}); !strings.Contains(got, "endpoint-independent") {
		t.Fatalf("same endpoint class %q", got)
	}
	if got := ClassifyNAT([]*net.UDPAddr{a, seq}); !strings.Contains(got, "sequential") {
		t.Fatalf("sequential class %q", got)
	}
	if got := ClassifyNAT([]*net.UDPAddr{a, rand}); !strings.Contains(got, "symmetric") {
		t.Fatalf("random class %q", got)
	}
	ports := PredictedPorts(50000, 1)
	if len(ports) < 16 || ports[0] != 50000 {
		t.Fatalf("predicted ports %v", ports)
	}
}

func TestNATPMPAndUPnPWireFormats(t *testing.T) {
	req := encodeNATPMPRequest(27513, 27513, 3600)
	if len(req) != 12 || req[0] != 0 || req[1] != 1 {
		t.Fatalf("natpmp request %v", req)
	}
	// version, opcode 129, result 0, epoch, internal, external, lifetime
	resp := []byte{0, 129, 0, 0, 0, 0, 0, 10, 0x6b, 0x79, 0x6b, 0x79, 0, 0, 0x0e, 0x10}
	ext, err := parseNATPMPResponse(resp, 27513)
	if err != nil || ext != 27513 {
		t.Fatalf("natpmp parse ext=%d err=%v", ext, err)
	}
	ssdp := "HTTP/1.1 200 OK\r\nLOCATION: http://192.168.1.1:5000/rootDesc.xml\r\nST: urn:schemas-upnp-org:device:InternetGatewayDevice:1\r\n\r\n"
	loc, err := parseSSDPResponse([]byte(ssdp))
	if err != nil || loc != "http://192.168.1.1:5000/rootDesc.xml" {
		t.Fatalf("ssdp loc=%q err=%v", loc, err)
	}
	desc := `<root><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/ctl/IPConn</controlURL></service></serviceList></device></root>`
	ctl, svc, err := parseUPnPDescription([]byte(desc), loc)
	if err != nil || ctl != "http://192.168.1.1:5000/ctl/IPConn" || !strings.Contains(svc, "WANIPConnection") {
		t.Fatalf("upnp desc ctl=%q svc=%q err=%v", ctl, svc, err)
	}
	soap := buildUPnPAddPortMapping(svc, 27513, 27513, "192.168.1.50", 3600)
	if !strings.Contains(soap, "AddPortMapping") || !strings.Contains(soap, "<NewProtocol>UDP</NewProtocol>") {
		t.Fatalf("soap %s", soap)
	}
	ip, err := parseUPnPExternalIP([]byte(`<s:Envelope><s:Body><u:GetExternalIPAddressResponse><NewExternalIPAddress>203.0.113.5</NewExternalIPAddress></u:GetExternalIPAddressResponse></s:Body></s:Envelope>`))
	if err != nil || ip != "203.0.113.5" {
		t.Fatalf("external ip %q err=%v", ip, err)
	}
}
