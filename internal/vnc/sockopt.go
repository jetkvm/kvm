package vnc

import "net"

// tcpConn returns the TCP connection under conn. The listener of the device
// wraps each connection, and a wrapper gives the next one with NetConn.
func tcpConn(conn net.Conn) *net.TCPConn {
	for {
		if tcp, ok := conn.(*net.TCPConn); ok {
			return tcp
		}
		wrapper, ok := conn.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		conn = wrapper.NetConn()
	}
}
