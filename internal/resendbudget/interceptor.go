package resendbudget

import (
	"sync"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

const (
	shareDivisor = 4
	maxTokens    = 256 * 1024
)

type Factory struct{}

func (Factory) NewInterceptor(string) (interceptor.Interceptor, error) {
	return &resendBudgetInterceptor{}, nil
}

type resendBudgetInterceptor struct {
	interceptor.NoOp
}

func (*resendBudgetInterceptor) BindLocalStream(info *interceptor.StreamInfo, writer interceptor.RTPWriter) interceptor.RTPWriter {
	b := &Budget{}
	return interceptor.RTPWriterFunc(func(header *rtp.Header, payload []byte, attributes interceptor.Attributes) (int, error) {
		if !b.Allow(header.SSRC == info.SSRC, header.SequenceNumber, len(payload)) {
			return header.MarshalSize() + len(payload), nil
		}
		return writer.Write(header, payload, attributes)
	})
}

type Budget struct {
	mu      sync.Mutex
	started bool
	highest uint16
	tokens  int
}

func (b *Budget) Allow(media bool, sequence uint16, size int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if media && (!b.started || int16(sequence-b.highest) > 0) {
		b.started = true
		b.highest = sequence
		b.tokens = min(b.tokens+size/shareDivisor, maxTokens)
		return true
	}
	if size > b.tokens {
		return false
	}
	b.tokens -= size
	return true
}
