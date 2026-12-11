package kvm

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
)

func pastePiece(flags, run byte, text string) webrtc.DataChannelMessage {
	data := append([]byte{byte(hidrpc.TypeTypeText), hidrpc.TypeTextPaste | flags, run, 0, 20}, text...)
	return webrtc.DataChannelMessage{Data: data}
}

func bufferedPieces(p *pasteRun) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.pieces...)
}

func pasteStopped(p *pasteRun) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stoppedLocked()
}

func TestPastePiecesBufferWithoutTheQueue(t *testing.T) {
	defer cancelKeyboardMacro()
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")

	handle(pastePiece(hidrpc.TypeTextFirst, 1, "ab"))
	handle(pastePiece(0, 1, "cd"))
	handle(pastePiece(0, 2, "xx"))
	first := session.paste
	if got, want := bufferedPieces(first), []string{"ab", "cd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("buffered %v, want %v", got, want)
	}
	if queued := len(session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypeTypeText)]); queued != 1 {
		t.Fatalf("a paste put %d messages on the keyboard queue, want 1", queued)
	}

	handle(pastePiece(hidrpc.TypeTextFirst, 2, "ef"))
	if !pasteStopped(first) {
		t.Fatal("a new paste did not cancel the previous one")
	}

	second := session.paste
	handle(webrtc.DataChannelMessage{Data: []byte{byte(hidrpc.TypeCancelKeyboardMacroReport)}})
	handle(pastePiece(hidrpc.TypeTextLast, 2, "gh"))
	if got, want := bufferedPieces(second), []string{"ef"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after cancel buffered %v, want %v", got, want)
	}
}

func TestPasteOverTheLimitIsCanceled(t *testing.T) {
	defer cancelKeyboardMacro()
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")

	handle(pastePiece(hidrpc.TypeTextFirst, 3, strings.Repeat("a", maxPasteBytes)))
	if pasteStopped(session.paste) {
		t.Fatal("a paste at the limit was canceled")
	}
	handle(pastePiece(0, 3, "a"))
	if !pasteStopped(session.paste) {
		t.Fatal("a paste over the limit kept running")
	}
}

func TestMacroQueuedBeforeACancelDoesNotRun(t *testing.T) {
	defer cancelKeyboardMacro()
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")
	queue := session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypeKeyboardMacroReport)]
	macro := webrtc.DataChannelMessage{Data: []byte{byte(hidrpc.TypeKeyboardMacroReport), 4, 0, 0, 0, 0}}

	handle(macro)
	handle(webrtc.DataChannelMessage{Data: []byte{byte(hidrpc.TypeCancelKeyboardMacroReport)}})
	handle(macro)

	keyboardMacroExec.Lock()
	skipped := make(chan struct{})
	go func() {
		onHidMessage(<-queue, session)
		close(skipped)
	}()
	select {
	case <-skipped:
	case <-time.After(time.Second):
		cancelKeyboardMacro()
		keyboardMacroExec.Unlock()
		<-skipped
		t.Fatal("a macro admitted before the cancel started")
	}

	done := make(chan struct{})
	go func() {
		onHidMessage(<-queue, session)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		keyboardMacroLock.Lock()
		started := keyboardMacroCurrent != nil
		keyboardMacroLock.Unlock()
		if started {
			break
		}
		if time.Now().After(deadline) {
			keyboardMacroExec.Unlock()
			t.Fatal("a macro admitted after the cancel did not start")
		}
		time.Sleep(time.Millisecond)
	}
	cancelKeyboardMacro()
	keyboardMacroExec.Unlock()
	<-done
}

func TestPasteWaitsForEarlierTypedText(t *testing.T) {
	defer cancelKeyboardMacro()
	useUsbDevices(t, usbgadget.Devices{Keyboard: true})
	config.KeyboardLayout = "en-US"
	config.KeyboardTargetSystem = keyboard.SystemWindows
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")
	queue := session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypeTypeText)]

	handle(webrtc.DataChannelMessage{Data: append([]byte{byte(hidrpc.TypeTypeText), 0, 0, 0, 20}, "aaaaa"...)})
	handle(pastePiece(hidrpc.TypeTextFirst|hidrpc.TypeTextLast, 9, "b"))

	started := time.Now()
	onHidMessage(<-queue, session)
	if elapsed := time.Since(started); elapsed < 100*time.Millisecond {
		t.Fatalf("typed text sent before a paste ended after %v", elapsed)
	}
	paste := session.paste
	onHidMessage(<-queue, session)
	if paste.run == nil {
		t.Fatal("the paste did not start after the typed text")
	}
}

func TestRetiredSessionCannotStartAPaste(t *testing.T) {
	defer cancelKeyboardMacro()
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")

	handle(pastePiece(hidrpc.TypeTextFirst|hidrpc.TypeTextLast, 2, "ab"))
	session.retireInput()
	running := registerKeyboardMacro(nil, 1, keyboardAdmission.Load())
	onHidMessage(<-session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypeTypeText)], session)

	if session.paste.run != nil || running.ctx.Err() != nil {
		t.Fatal("a paste from a retired session stopped the keyboard work of the new session")
	}
}

func TestUnfinishedPasteReleasesTheKeyboard(t *testing.T) {
	defer cancelKeyboardMacro()
	useUsbDevices(t, usbgadget.Devices{Keyboard: true})
	config.KeyboardLayout = "en-US"
	config.KeyboardTargetSystem = keyboard.SystemWindows
	previousTimeout := pasteIdleTimeout
	pasteIdleTimeout = 200 * time.Millisecond
	defer func() { pasteIdleTimeout = previousTimeout }()
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")

	handle(pastePiece(hidrpc.TypeTextFirst, 5, ""))
	worker := make(chan struct{})
	go func() {
		onHidMessage(<-session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypeTypeText)], session)
		close(worker)
	}()

	deadline := time.Now().Add(time.Second)
	for keyboardMacroExec.TryLock() {
		keyboardMacroExec.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("the paste worker did not start")
		}
		time.Sleep(time.Millisecond)
	}

	select {
	case <-worker:
	case <-time.After(2 * time.Second):
		t.Fatal("a paste without its last piece kept the keyboard")
	}
}

func TestLiveKeyReportWaitsForARunningPaste(t *testing.T) {
	session := &Session{done: make(chan struct{})}
	var message hidrpc.Message
	if err := hidrpc.Unmarshal([]byte{byte(hidrpc.TypeKeypressReport), 4, 1}, &message); err != nil {
		t.Fatal(err)
	}

	keyboardMacroExec.Lock()
	handled := make(chan struct{})
	go func() {
		handleHidRPCMessage(message, session, keyboardAdmission.Load())
		close(handled)
	}()
	select {
	case <-handled:
		keyboardMacroExec.Unlock()
		t.Fatal("a key report went out while a paste held the keyboard")
	case <-time.After(50 * time.Millisecond):
	}
	keyboardMacroExec.Unlock()
	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("a key report did not go out after the paste ended")
	}
}

func TestPasteTypesLiteralTextAndKeepsTheHeldModifier(t *testing.T) {
	defer cancelKeyboardMacro()
	useUsbDevices(t, usbgadget.Devices{Keyboard: true})
	config.KeyboardLayout = "en-US"
	config.KeyboardTargetSystem = keyboard.SystemWindows
	usbStateLock.Lock()
	previousState := usbState
	usbState = "configured"
	usbStateLock.Unlock()
	t.Cleanup(func() {
		usbStateLock.Lock()
		usbState = previousState
		usbStateLock.Unlock()
	})
	gadget.UpdateKeysDown(0x01, make([]byte, hidrpc.HidKeyBufferSize))
	var modifiers []byte
	gadget.SetOnKeysDownChange(func(state usbgadget.KeysDownState) {
		modifiers = append(modifiers, state.Modifier)
	})
	session := &Session{done: make(chan struct{})}
	session.initQueues()
	log := zerolog.Nop()
	handle := getOnHidMessageHandler(session, &log, "hidrpc")

	handle(pastePiece(hidrpc.TypeTextFirst|hidrpc.TypeTextLast, 6, "ab"))
	onHidMessage(<-session.hidQueue[hidrpc.GetQueueIndex(hidrpc.TypeTypeText)], session)

	if len(modifiers) < 2 {
		t.Fatalf("the paste sent modifiers %v, want plain keys and then the held modifier", modifiers)
	}
	for _, modifier := range modifiers[:len(modifiers)-1] {
		if modifier != 0 {
			t.Fatalf("the paste sent modifiers %v, want only plain keys", modifiers)
		}
	}
	if held := gadget.GetKeysDownState().Modifier; held != 0x01 {
		t.Fatalf("after the paste the held modifier is %#x, want 0x01", held)
	}
}

func TestCancelStopsTypedText(t *testing.T) {
	useUsbDevices(t, usbgadget.Devices{Keyboard: true})
	config.KeyboardLayout = "en-US"
	config.KeyboardTargetSystem = keyboard.SystemWindows
	session := &Session{done: make(chan struct{})}
	var message hidrpc.Message
	data := append([]byte{byte(hidrpc.TypeTypeText), 0, 0, 0, 20}, strings.Repeat("a", 100)...)
	if err := hidrpc.Unmarshal(data, &message); err != nil {
		t.Fatal(err)
	}

	admitted := keyboardAdmission.Load()
	done := make(chan struct{})
	go func() {
		handleHidRPCMessage(message, session, admitted)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for keyboardMacroExec.TryLock() {
		keyboardMacroExec.Unlock()
		if time.Now().After(deadline) {
			cancelKeyboardMacro()
			<-done
			t.Fatal("typed text did not start")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	cancelKeyboardMacro()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		<-done
		t.Fatal("typed text kept typing after a cancel")
	}

	stale := keyboardAdmission.Load()
	cancelKeyboardMacro()
	started := time.Now()
	handleHidRPCMessage(message, session, stale)
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("typed text admitted before a cancel ran for %v", elapsed)
	}
}
