package kvm

import (
	"errors"
	"time"

	"github.com/jetkvm/kvm/internal/sync"
)

var errSessionInputRetired = errors.New("session input is retired")

var sessionSwitchMu sync.Mutex

func (s *Session) input(fn func() error) error {
	if s == nil {
		return fn()
	}
	s.inputMu.RLock()
	defer s.inputMu.RUnlock()
	if s.inputRetired {
		return errSessionInputRetired
	}
	return fn()
}

func (s *Session) acceptsInput() bool {
	s.inputMu.RLock()
	defer s.inputMu.RUnlock()
	return !s.inputRetired
}

func (s *Session) retireInput() {
	s.inputMu.Lock()
	s.inputRetired = true
	s.inputMu.Unlock()
}

var releaseHeldInput = func() {
	gadget.CancelAllAutoReleaseTimers()
	_ = rpcKeyboardReport(0, keyboardClearStateKeys)
	_ = rpcHidReport(gadget.ReleaseMouseButtons)
}

func activeSession() *Session {
	sessionSwitchMu.Lock()
	defer sessionSwitchMu.Unlock()
	return currentSession
}

func takeOverCurrentSession(next *Session) {
	sessionSwitchMu.Lock()
	defer sessionSwitchMu.Unlock()

	prev := currentSession
	currentSession = next
	if prev != nil {
		prev.retireInput()
	}
	// A viewer owns no host input. One that starts while no session is open,
	// or in place of another viewer, leaves the input of API calls alone.
	amongViewers := next.viewOnly && (prev == nil || prev.viewOnly)
	if !amongViewers {
		cancelKeyboardMacro()
	}
	if prev == nil {
		return
	}
	releasePersonControl(prev)
	writeJSONRPCEvent("otherSessionConnected", nil, prev)
	if !amongViewers {
		releaseHeldInput()
	}
	peerConn := prev.peerConnection
	go func() {
		time.Sleep(1 * time.Second)
		_ = peerConn.Close()
	}()
}

func endSessionInput(s *Session) {
	sessionSwitchMu.Lock()
	defer sessionSwitchMu.Unlock()

	s.retireInput()
	releasePersonControl(s)
	if s != currentSession {
		return
	}
	// A viewer owns no host input. API callers can keep using input while
	// watching, and closing the viewer must not cancel or release it.
	if !s.viewOnly {
		cancelKeyboardMacro()
		releaseHeldInput()
	}
	currentSession = nil
}
