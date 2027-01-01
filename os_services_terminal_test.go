package kvm

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/osservices"
)

type terminalMessage struct {
	kind uint16
	body string
}

// terminalSender records what the KVM sends for the terminal service.
type terminalSender struct {
	*osServicesService
	sent chan terminalMessage
}

func (p *terminalSender) Write(envelope, head, body []byte) bool {
	if binary.LittleEndian.Uint16(envelope) == osservices.ServiceTerminal {
		p.sent <- terminalMessage{binary.LittleEndian.Uint16(envelope[2:]), string(head) + string(body)}
	}
	return true
}

func (p *terminalSender) TryWrite(envelope, head, body []byte) bool {
	return p.Write(envelope, head, body)
}

func TestMCPTerminalStartsAShellThatAsksForTheCursorPosition(t *testing.T) {
	at := setupAPIAccessTest(t)
	sender := &terminalSender{sent: make(chan terminalMessage, 16)}
	s := testOSServicesOn(t, osservices.Settings{TerminalEnabled: true}, func(s *osServicesService) osservices.Platform {
		sender.osServicesService = s
		return sender
	})
	s.terminals = map[uint32]*guestTerminal{}
	closeAPIStreamsAfterTest(t)
	const terminal = osservices.ServiceTerminal
	s.receive(t, terminal, 1, []byte{1, 0, 0, 0})

	control := at.token("control", 0)
	answer := make(chan string, 1)
	go func() { answer <- at.mcpTool(control, "terminal", `{"input":"echo hello\n"}`).text() }()

	next := func(kind uint16) terminalMessage {
		t.Helper()
		select {
		case m := <-sender.sent:
			if m.kind != kind {
				t.Fatalf("the KVM sent kind %d %q, want kind %d", m.kind, m.body, kind)
			}
			return m
		case <-time.After(2 * time.Second):
			t.Fatalf("the KVM sent nothing, want kind %d", kind)
		}
		return terminalMessage{}
	}
	id := []byte(next(2).body[:4])
	next(6)
	if typed := next(4); typed.body[4:] != "echo hello\r" {
		t.Fatalf("typed %q", typed.body[4:])
	}
	s.receive(t, terminal, 3, id, []byte{0})

	// What powershell.exe prints first on Windows 11, cut inside the query.
	// It prints the rest after the reply, later than the quiet time.
	s.receive(t, terminal, 5, id, []byte("\x1b[?9001h\x1b[?1004h\x1b[6"))
	s.receive(t, terminal, 5, id, []byte("n"))
	s.do(func(*osservices.Session) { s.answerCursorQueries() })
	if reply := next(4); reply.body[4:] != "\x1b[1;1R" {
		t.Fatalf("reply %q", reply.body[4:])
	}
	time.Sleep(apiStreamQuiet + 100*time.Millisecond)
	s.receive(t, terminal, 5, id, []byte("\x1b[2J\x1b[m\x1b[HPS C:\\> echo hello\r\nhello\r\nPS C:\\> "))

	if text := <-answer; !strings.Contains(text, "\nhello\n") {
		t.Errorf("the call returned %q", text)
	}
	s.do(func(*osservices.Session) { s.answerCursorQueries() })
	if len(sender.sent) != 0 {
		t.Errorf("the KVM sent %q after the reply", (<-sender.sent).body)
	}
}
