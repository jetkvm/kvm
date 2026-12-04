package kvm

import (
	"runtime"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

type yieldAfterPacket struct{ interceptor.NoOp }

func (y *yieldAfterPacket) NewInterceptor(string) (interceptor.Interceptor, error) {
	return y, nil
}

func (y *yieldAfterPacket) BindLocalStream(_ *interceptor.StreamInfo, writer interceptor.RTPWriter) interceptor.RTPWriter {
	return interceptor.RTPWriterFunc(func(header *rtp.Header, payload []byte, attributes interceptor.Attributes) (int, error) {
		n, err := writer.Write(header, payload, attributes)
		runtime.Gosched()
		return n, err
	})
}
