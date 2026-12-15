package abssendtime

import (
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

const URI = "http://www.webrtc.org/experiments/rtp-hdrext/abs-send-time"

type Factory struct{}

func (Factory) NewInterceptor(string) (interceptor.Interceptor, error) {
	return &absSendTimeInterceptor{}, nil
}

type absSendTimeInterceptor struct {
	interceptor.NoOp
}

func (*absSendTimeInterceptor) BindLocalStream(info *interceptor.StreamInfo, writer interceptor.RTPWriter) interceptor.RTPWriter {
	var id uint8
	for _, ext := range info.RTPHeaderExtensions {
		if ext.URI == URI {
			id = uint8(ext.ID)
			break
		}
	}
	if id == 0 {
		return writer
	}
	return interceptor.RTPWriterFunc(func(header *rtp.Header, payload []byte, attributes interceptor.Attributes) (int, error) {
		value, err := rtp.NewAbsSendTimeExtension(time.Now()).Marshal()
		if err != nil {
			return 0, err
		}
		if err := header.SetExtension(id, value); err != nil {
			return 0, err
		}
		return writer.Write(header, payload, attributes)
	})
}
