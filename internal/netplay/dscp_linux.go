//go:build linux

package netplay

import (
	"net"
	"syscall"
)

// setDSCPEF marks outgoing packets DSCP Expedited Forwarding
// (46 << 2 in the IP ToS byte) so routers/switches with QoS or SQM
// treat these tiny input packets like voice: first in queue.
// Best-effort: many ISPs strip DSCP, and it never blocks sending.
func setDSCPEF(conn *net.UDPConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var setErr error
	err = raw.Control(func(fd uintptr) {
		setErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS, dscpEFToS)
	})
	if err != nil {
		return err
	}
	return setErr
}
