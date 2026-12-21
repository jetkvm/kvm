//go:build linux

package vnc

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

type wrappedConn struct{ net.Conn }

func (c wrappedConn) NetConn() net.Conn { return c.Conn }

func TestTuneVNCConnReachesAWrappedSocket(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	accepted, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()

	tuneVNCConn(wrappedConn{wrappedConn{accepted}})

	raw, err := accepted.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var priority, lowat int
	var priorityErr, lowatErr error
	if err := raw.Control(func(fd uintptr) {
		priority, priorityErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PRIORITY)
		lowat, lowatErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT)
	}); err != nil {
		t.Fatal(err)
	}
	if priorityErr != nil || lowatErr != nil {
		t.Fatalf("getsockopt: %v, %v", priorityErr, lowatErr)
	}
	if priority != vncSocketPriority || lowat != vncNotSentLowat {
		t.Fatalf("socket priority %d and unsent limit %d, want %d and %d", priority, lowat, vncSocketPriority, vncNotSentLowat)
	}
}
