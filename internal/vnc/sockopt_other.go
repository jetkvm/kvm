//go:build !linux

package vnc

import "net"

func tuneVNCConn(conn net.Conn) {
	if tcp := tcpConn(conn); tcp != nil {
		_ = tcp.SetNoDelay(true)
	}
}
