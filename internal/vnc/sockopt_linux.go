//go:build linux

package vnc

import (
	"net"

	"golang.org/x/sys/unix"
)

const (
	vncSocketPriority  = 2          // pfifo_fast band 2 (bulk), yields to band 1/0 WebRTC & HID
	vncIPTOSBulk       = 0x08       // IPTOS_THROUGHPUT
	vncNotSentLowat    = 32 * 1024  // limit unsent kernel TCP queue to prevent TX bufferbloat
	vncSendBufferBytes = 128 * 1024 // bound per-viewer kernel send buffer
)

func tuneVNCConn(conn net.Conn) {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return
	}
	_ = tcp.SetNoDelay(true)
	raw, err := tcp.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		f := int(fd)
		_ = unix.SetsockoptInt(f, unix.SOL_SOCKET, unix.SO_PRIORITY, vncSocketPriority)
		_ = unix.SetsockoptInt(f, unix.IPPROTO_IP, unix.IP_TOS, vncIPTOSBulk)
		_ = unix.SetsockoptInt(f, unix.IPPROTO_IPV6, unix.IPV6_TCLASS, vncIPTOSBulk)
		_ = unix.SetsockoptInt(f, unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, vncNotSentLowat)
		_ = unix.SetsockoptInt(f, unix.SOL_SOCKET, unix.SO_SNDBUF, vncSendBufferBytes)
	})
}
