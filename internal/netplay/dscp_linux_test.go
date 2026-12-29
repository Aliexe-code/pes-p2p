//go:build linux

package netplay

import (
	"net"
	"syscall"
	"testing"
)

func TestSetDSCPEFOnLinuxSocket(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := setDSCPEF(conn); err != nil {
		t.Fatalf("setDSCPEF: %v", err)
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var tos int
	var getErr error
	err = raw.Control(func(fd uintptr) {
		tos, getErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS)
	})
	if err != nil || getErr != nil {
		t.Fatalf("getsockopt IP_TOS: %v %v", err, getErr)
	}
	if tos != 46<<2 {
		t.Fatalf("IP_TOS = %d, want DSCP EF %d", tos, 46<<2)
	}
}
