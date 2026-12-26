//go:build linux && arm && cgo

package videosend

/*
#cgo CFLAGS: -O2 -I${SRCDIR}/../native/cgo/include
#cgo LDFLAGS: -L${SRCDIR}/../native/cgo/lib -lboringcrypto -lstdc++
#include <stdlib.h>
#include <netinet/in.h>
#include "packetizer.h"
*/
import "C"

import (
	"encoding/binary"
	"errors"
	"net"
	"syscall"
	"unsafe"
)

type engine struct {
	c *C.videosend_t
}

func newEngine(keys *srtpKeys) *engine {
	c := C.videosend_new((*C.uint8_t)(&keys.key[0]), (*C.uint8_t)(&keys.salt[0]), (*C.uint8_t)(&keys.auth[0]))
	if c == nil {
		return nil
	}
	return &engine{c: c}
}

func (e *engine) close() {
	if e != nil {
		C.videosend_free(e.c)
		e.c = nil
	}
}

func (e *engine) packetize(st *stream, frame []byte, first, timestamp uint32, playoutDelayMax uint8) int {
	stream := C.videosend_stream_t{
		h265:              C.bool(st.h265),
		ssrc:              C.uint32_t(st.ssrc),
		payload_type:      C.uint8_t(st.payloadType),
		playout_delay_id:  C.uint8_t(st.playoutDelayID),
		abs_send_time_id:  C.uint8_t(st.absSendTimeID),
		playout_delay_max: C.uint8_t(playoutDelayMax),
	}
	return int(C.videosend_packetize(e.c, &stream, (*C.uint8_t)(&frame[0]), C.uint32_t(len(frame)),
		C.uint32_t(first), C.uint32_t(timestamp)))
}

func (e *engine) payload(index uint32) []byte {
	var n C.uint32_t
	p := C.videosend_payload(e.c, C.uint32_t(index), &n)
	return C.GoBytes(unsafe.Pointer(p), C.int(n))
}

func (e *engine) forget(index uint32) {
	C.videosend_forget(e.c, C.uint32_t(index))
}

func (e *engine) send(r *route, first uint32, count int) error {
	return withSocket(r, func(fd C.int, addr *C.struct_sockaddr, addrLen C.socklen_t) C.int {
		return C.videosend_send(e.c, fd, addr, addrLen, C.uint32_t(first), C.uint32_t(count))
	})
}

// resend returns false for a packet that the engine does not have.
func (e *engine) resend(r *route, sequence uint16) (sent bool, err error) {
	err = withSocket(r, func(fd C.int, addr *C.struct_sockaddr, addrLen C.socklen_t) C.int {
		return C.videosend_resend(e.c, fd, addr, addrLen, C.uint16_t(sequence))
	})
	if errors.Is(err, syscall.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

func withSocket(r *route, send func(C.int, *C.struct_sockaddr, C.socklen_t) C.int) error {
	raw, err := r.conn.SyscallConn()
	if err != nil {
		return err
	}
	var result C.int
	err = raw.Control(func(fd uintptr) {
		ip := r.addr.Addr()
		var port [2]byte
		binary.BigEndian.PutUint16(port[:], r.addr.Port())
		local, _ := r.conn.LocalAddr().(*net.UDPAddr)
		if local != nil && local.IP.To4() != nil {
			var sa C.struct_sockaddr_in
			sa.sin_family = C.AF_INET
			sa.sin_port = *(*C.in_port_t)(unsafe.Pointer(&port))
			*(*[4]byte)(unsafe.Pointer(&sa.sin_addr)) = ip.Unmap().As4()
			result = send(C.int(fd), (*C.struct_sockaddr)(unsafe.Pointer(&sa)), C.sizeof_struct_sockaddr_in)
			return
		}
		var sa C.struct_sockaddr_in6
		sa.sin6_family = C.AF_INET6
		sa.sin6_port = *(*C.in_port_t)(unsafe.Pointer(&port))
		*(*[16]byte)(unsafe.Pointer(&sa.sin6_addr)) = ip.As16()
		if zone := ip.Zone(); zone != "" {
			if iface, err := net.InterfaceByName(zone); err == nil {
				sa.sin6_scope_id = C.uint32_t(iface.Index)
			}
		}
		result = send(C.int(fd), (*C.struct_sockaddr)(unsafe.Pointer(&sa)), C.sizeof_struct_sockaddr_in6)
	})
	if err != nil {
		return err
	}
	if result != 0 {
		return syscall.Errno(result)
	}
	return nil
}
