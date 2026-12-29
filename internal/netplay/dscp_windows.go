//go:build windows

package netplay

import (
	"net"
	"syscall"
)

// setDSCPEF marks outgoing packets DSCP Expedited Forwarding
// (46 << 2 in the IP ToS byte) so routers/switches with QoS or SQM
// treat these tiny input packets like voice: first in queue.
// Best-effort: Windows may ignore IP_TOS unless a QoS policy allows
// it, and many ISPs strip DSCP. It never blocks sending.
func setDSCPEF(conn *net.UDPConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var setErr error
	err = raw.Control(func(fd uintptr) {
		setErr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, syscall.IP_TOS, dscpEFToS)
	})
	if err != nil {
		return err
	}
	return setErr
}
