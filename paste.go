package kvm

import (
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/jetkvm/kvm/internal/keyboard"
)

const maxPasteBytes = 1 << 20

var pasteIdleTimeout = 10 * time.Second

type pasteRun struct {
	id        byte
	delay     int
	admission uint64
	wake      chan struct{}

	mu      sync.Mutex
	run     *keyboardMacroRun
	pieces  []string
	size    int
	last    bool
	dropped bool
}

var pasteLock sync.Mutex

func receivePastePiece(session *Session, data []byte) {
	var message hidrpc.Message
	if err := hidrpc.Unmarshal(data, &message); err != nil {
		hidRPCLogger.Warn().Err(err).Msg("failed to read paste text")
		return
	}
	piece, err := message.TypeText()
	if err != nil {
		hidRPCLogger.Warn().Err(err).Msg("failed to read paste text")
		return
	}
	if !session.acceptsInput() {
		return
	}
	recordHumanInput()

	pasteLock.Lock()
	defer pasteLock.Unlock()

	p := session.paste
	if piece.First {
		if p != nil {
			p.drop()
		}
		p = &pasteRun{id: piece.Run, delay: int(piece.Delay), admission: keyboardAdmission.Load(), wake: make(chan struct{}, 1)}
		session.paste = p
		if !session.enqueueHidMessage(hidrpc.GetQueueIndex(hidrpc.TypeTypeText), hidQueueMessage{paste: p}) {
			session.paste = nil
			return
		}
	}
	if p == nil || p.id != piece.Run {
		return
	}

	p.mu.Lock()
	if p.stoppedLocked() {
		p.mu.Unlock()
		return
	}
	p.size += len(piece.Text)
	if p.size > maxPasteBytes {
		p.mu.Unlock()
		hidRPCLogger.Warn().Int("limit", maxPasteBytes).Msg("paste is too large; canceling it")
		p.drop()
		return
	}
	if piece.Text != "" {
		p.pieces = append(p.pieces, piece.Text)
	}
	p.last = p.last || piece.Last
	p.mu.Unlock()
	p.notify()
}

func (p *pasteRun) stoppedLocked() bool {
	return p.dropped || keyboardAdmission.Load() != p.admission || (p.run != nil && p.run.ctx.Err() != nil)
}

func (p *pasteRun) notify() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *pasteRun) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dropped = true
	if p.run != nil {
		p.run.cancel()
	}
}

func (p *pasteRun) start(session *Session) {
	p.mu.Lock()
	if !p.dropped {
		p.run = registerKeyboardMacro(session, p.id, p.admission)
	}
	r := p.run
	p.mu.Unlock()
	if r == nil {
		(&keyboardMacroRun{id: p.id, session: session}).report(false)
		return
	}
	_ = r.hold(func() error { return p.typeText(session) })
}

func (p *pasteRun) next() ([]string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pieces := p.pieces
	p.pieces = nil
	return pieces, p.last
}

func (p *pasteRun) expire() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.pieces) > 0 || p.last {
		return false
	}
	p.dropped = true
	return true
}

func (p *pasteRun) typeText(session *Session) error {
	r := p.run
	if held := gadget.GetKeysDownState().Modifier; held != 0 {
		defer func() {
			_ = session.input(func() error { return rpcKeyboardReport(held, make([]byte, hidrpc.HidKeyBufferSize)) })
		}()
	}
	layout, err := keyboard.GetLayout(config.KeyboardLayout)
	if err != nil {
		hidRPCLogger.Warn().Err(err).Msg("failed to load the keyboard layout for paste")
		return err
	}
	for {
		pieces, last := p.next()
		for _, text := range pieces {
			steps := layout.TextSteps(text, 0, p.delay)
			if err := rpcDoExecuteKeyboardMacro(r.ctx, session, steps, nil); err != nil {
				return err
			}
		}
		if len(pieces) > 0 {
			continue
		}
		if last {
			return nil
		}
		select {
		case <-p.wake:
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-time.After(pasteIdleTimeout):
			if p.expire() {
				hidRPCLogger.Warn().Dur("timeout", pasteIdleTimeout).Msg("paste stopped: no more text arrived")
				return nil
			}
		}
	}
}
