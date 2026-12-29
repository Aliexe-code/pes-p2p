//go:build !linux && !windows

package netplay

import "net"

// setDSCPEF is a no-op on platforms pescoop does not ship for;
// DSCP marking is best-effort everywhere (see dscp_linux.go).
func setDSCPEF(conn *net.UDPConn) error { return nil }
