package kvm

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"

	"github.com/jetkvm/kvm/internal/osservices"
)

const (
	apiStreamQuiet     = 300 * time.Millisecond
	apiStreamMaxWait   = 5 * time.Second
	apiStreamMaxUnread = 16 * 1024
	apiStreamIdle      = 10 * time.Minute
	apiStreamWatch     = time.Second
	apiStreamEscapeMax = 256
	apiStreamRows      = 50
	apiStreamCols      = 200

	apiStreamIdleReason = "no call used it for 10 minutes"
)

type apiStreamSession struct {
	quiet   time.Duration
	maxWait time.Duration
	limit   int
	send    func(data []byte) error
	stop    func()

	mu         sync.Mutex
	owner      *APIToken
	unread     []byte
	held       int
	dropped    bool
	fresh      bool
	lastOutput time.Time
	lastUse    time.Time
	ended      string
	reported   bool

	wake    chan struct{}
	done    chan struct{}
	watched chan struct{}
}

func newAPIStreamSession(token *APIToken) *apiStreamSession {
	return &apiStreamSession{
		quiet:   apiStreamQuiet,
		maxWait: apiStreamMaxWait,
		limit:   apiStreamMaxUnread,
		owner:   token,
		lastUse: time.Now(),
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		watched: make(chan struct{}),
	}
}

// hasText reports whether the unread output is more than control sequences;
// called with the lock held.
func (s *apiStreamSession) hasText() bool {
	text, _ := stripTerminalCodes(s.unread)
	return text != ""
}

func (s *apiStreamSession) Write(data []byte) (int, error) {
	s.mu.Lock()
	if s.ended == "" && len(data) > 0 {
		s.unread = append(s.unread, data...)
		if over := len(s.unread) - s.limit; over > 0 {
			s.unread = s.unread[over:]
			s.dropped = true
		}
		s.fresh = s.fresh || s.hasText()
		s.lastOutput = time.Now()
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return len(data), nil
}

func (s *apiStreamSession) end(reason string) bool {
	if reason == "" {
		reason = "the other side closed it"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended != "" {
		return false
	}
	s.ended = reason
	close(s.done)
	return true
}

func (s *apiStreamSession) close(reason string) {
	if s.end(reason) && s.stop != nil {
		s.stop()
	}
}

func (s *apiStreamSession) endState() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended, s.reported
}

func (s *apiStreamSession) unreadAtEnd() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, _ := stripTerminalCodes(s.unread)
	s.unread, s.held = nil, 0
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text
}

func (s *apiStreamSession) watch() {
	defer close(s.watched)
	ticker := time.NewTicker(apiStreamWatch)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		owner, idle := s.owner, time.Since(s.lastUse)
		s.mu.Unlock()
		if apiErr := apiAccessError(owner); apiErr != nil {
			s.close(apiErr.Message)
			return
		}
		if idle >= apiStreamIdle {
			s.close(apiStreamIdleReason)
			return
		}
	}
}

func (s *apiStreamSession) exchange(token *APIToken, input []byte) (string, error) {
	s.mu.Lock()
	s.owner, s.lastUse = token, time.Now()
	s.fresh = len(input) == 0 && len(s.unread) > s.held && s.hasText()
	s.mu.Unlock()

	if len(input) > 0 {
		if err := s.send(input); err != nil {
			s.close("it did not take the input")
			return "", err
		}
	}

	deadline := time.Now().Add(s.maxWait)
	for {
		s.mu.Lock()
		now := time.Now()
		wait := deadline.Sub(now)
		if s.fresh {
			wait = min(wait, s.lastOutput.Add(s.quiet).Sub(now))
		}
		if s.ended != "" || wait <= 0 {
			s.lastUse = now
			text := s.takeLocked(now)
			s.mu.Unlock()
			return text, nil
		}
		s.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-s.wake:
		case <-s.done:
		case <-timer.C:
		}
		timer.Stop()
	}
}

func (s *apiStreamSession) takeLocked(now time.Time) string {
	text, rest := stripTerminalCodes(s.unread)
	s.unread = append(s.unread[:0], rest...)
	s.held = len(rest)

	var out strings.Builder
	if s.dropped {
		fmt.Fprintf(&out, "[Older output was dropped. This is the newest %d KB.]\n", s.limit/1024)
		s.dropped = false
	}
	out.WriteString(text)
	switch {
	case s.ended != "":
		s.unread, s.held, s.reported = nil, 0, true
		if text != "" && !strings.HasSuffix(text, "\n") {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "[The session ended: %s. The next call starts a new session.]", strings.TrimSuffix(s.ended, "."))
	case text == "":
		out.WriteString("No new output. Call again without input to wait for more.")
	case s.fresh && now.Sub(s.lastOutput) < s.quiet:
		if !strings.HasSuffix(text, "\n") {
			out.WriteString("\n")
		}
		out.WriteString("[More output arrives. Call again without input to read it.]")
	}
	return out.String()
}

func escapeLength(data []byte) int {
	if len(data) < 2 {
		return 0
	}
	switch data[1] {
	case '[':
		for i := 2; i < len(data); i++ {
			if data[i] < 0x20 || data[i] > 0x3f {
				if data[i] >= 0x40 && data[i] <= 0x7e {
					return i + 1
				}
				return i
			}
		}
		return 0
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(data); i++ {
			if data[i] == 0x07 {
				return i + 1
			}
			if data[i] == 0x1b && i+1 < len(data) && data[i+1] == '\\' {
				return i + 2
			}
		}
		return 0
	}
	for i := 1; i < len(data); i++ {
		if data[i] < 0x20 || data[i] > 0x2f {
			if data[i] >= 0x30 && data[i] <= 0x7e {
				return i + 1
			}
			return i
		}
	}
	return 0
}

func stripTerminalCodes(data []byte) (string, []byte) {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		c := data[i]
		switch {
		case c == 0x1b:
			n := escapeLength(data[i:])
			if n == 0 {
				if len(data)-i <= apiStreamEscapeMax {
					return string(out), data[i:]
				}
				n = 1
			}
			i += n
			continue
		case c == '\r':
			if i+1 == len(data) {
				return string(out), data[i:]
			}
			if data[i+1] != '\n' && data[i+1] != '\r' {
				out = out[:bytes.LastIndexByte(out, '\n')+1]
			}
		case c == '\b':
			if r, size := utf8.DecodeLastRune(out); size > 0 && r != '\n' {
				out = out[:len(out)-size]
			}
		case c == '\n' || c == '\t' || (c >= 0x20 && c != 0x7f):
			out = append(out, c)
		}
		i++
	}
	return string(out), nil
}

const (
	cursorPositionQuery = "\x1b[6n"
	cursorPositionReply = "\x1b[1;1R"
)

// cursorQueries counts the cursor position queries in terminal output. The
// pseudo console of Windows sends one when it starts, and runs nothing until
// the terminal replies.
type cursorQueries struct {
	matched int
	waiting int
}

func (q *cursorQueries) read(data []byte) {
	for _, c := range data {
		switch c {
		case cursorPositionQuery[q.matched]:
			q.matched++
		case cursorPositionQuery[0]:
			q.matched = 1
		default:
			q.matched = 0
		}
		if q.matched == len(cursorPositionQuery) {
			q.matched = 0
			q.waiting++
		}
	}
}

type apiStream struct {
	activity    string
	personInput bool
	open        func(session *apiStreamSession) error

	mu      sync.Mutex
	session atomic.Pointer[apiStreamSession]
}

func (a *apiStream) output(data []byte) {
	if session := a.session.Load(); session != nil {
		_, _ = session.Write(data)
	}
}

func (a *apiStream) close(reason string) {
	if session := a.session.Load(); session != nil {
		session.close(reason)
	}
}

func (a *apiStream) call(token *APIToken, args mcpArgs) (*mcpResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if apiErr := apiAccessError(token); apiErr != nil {
		return nil, apiErr
	}
	input := args.text("input", "")
	if input != "" && a.personInput {
		if apiErr := apiPersonControlError(); apiErr != nil {
			return nil, apiErr
		}
	}

	note := ""
	session := a.session.Load()
	if session != nil {
		if ended, reported := session.endState(); ended != "" {
			if !reported {
				note = fmt.Sprintf("%s[The earlier session ended: %s. This is a new session.]\n", session.unreadAtEnd(), strings.TrimSuffix(ended, "."))
			}
			session = nil
		}
	}
	if session == nil {
		session = newAPIStreamSession(token)
		if err := a.open(session); err != nil {
			return nil, err
		}
		a.session.Store(session)
		go session.watch()
	}

	if input != "" {
		reportAPIActivity(token, fmt.Sprintf(a.activity, mcpActionText(caretNotation(input))), nil, false)
	}
	text, err := session.exchange(token, []byte(input))
	if err != nil {
		return nil, err
	}
	return mcpText(note + text), nil
}

func caretNotation(text string) string {
	var out strings.Builder
	for _, r := range text {
		if r < 0x20 && r != '\n' {
			out.WriteByte('^')
			r += 0x40
		}
		out.WriteRune(r)
	}
	return out.String()
}

func enterKeys(input []byte) []byte {
	return bytes.ReplaceAll(bytes.ReplaceAll(input, []byte("\r\n"), []byte("\r")), []byte("\n"), []byte("\r"))
}

var (
	apiTerminalStream = &apiStream{activity: "Ran “%s” in the terminal", personInput: true, open: openAPITerminal}
	apiSerialStream   = &apiStream{activity: "Sent “%s” to the serial console", personInput: true, open: openAPISerial}
	apiShellStream    = &apiStream{activity: "Ran “%s” in the JetKVM shell", open: openAPIShell}
)

func openAPIShell(session *apiStreamSession) error {
	cmd := exec.Command("/bin/sh")
	cmd.Env = append(os.Environ(), "TERM=dumb")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: apiStreamRows, Cols: apiStreamCols})
	if err != nil {
		return fmt.Errorf("the JetKVM could not start a shell: %w", err)
	}
	session.send = func(data []byte) error {
		_, err := ptmx.Write(enterKeys(data))
		return err
	}
	session.stop = func() {
		_ = ptmx.Close()
		_ = cmd.Process.Kill()
	}
	go func() {
		_, _ = io.Copy(session, ptmx)
		session.close("the shell exited")
		_ = cmd.Wait()
	}()
	return nil
}

func openAPITerminal(session *apiStreamSession) error {
	const instead = "Use the screenshot, type_text and press_key tools."
	s := osServices
	if s == nil {
		return fmt.Errorf("the terminal needs OS Services on the connected computer, and it is not connected. %s", instead)
	}
	terminal := &guestTerminal{stream: session}
	var err error
	s.do(func(guest *osservices.Session) {
		switch {
		case !guest.Settings().TerminalEnabled:
			err = fmt.Errorf("the terminal is turned off in the OS Services settings of the JetKVM. A person can turn it on there. %s", instead)
		case !guest.TerminalAvailable():
			err = fmt.Errorf("the terminal needs OS Services on the connected computer, and it is not connected or it has no shell. %s", instead)
		default:
			id, refusal := guest.TerminalOpen(apiStreamRows, apiStreamCols)
			if id == 0 {
				err = fmt.Errorf("%s. %s", refusal, instead)
				return
			}
			terminal.id = id
			s.terminals[id] = terminal
		}
	})
	if err != nil {
		return err
	}
	s.link.Wake()

	session.send = func(data []byte) error {
		sent := false
		s.do(func(guest *osservices.Session) {
			sent = s.terminals[terminal.id] == terminal && guest.TerminalInput(terminal.id, enterKeys(data))
		})
		s.link.Wake()
		if !sent {
			return errors.New("the terminal did not take the input, and its session is closed. Call again to start a new session")
		}
		return nil
	}
	session.stop = func() {
		s.do(func(guest *osservices.Session) {
			if s.terminals[terminal.id] == terminal {
				delete(s.terminals, terminal.id)
				guest.TerminalClose(terminal.id)
			}
		})
		s.link.Wake()
	}
	return nil
}

func openAPISerial(session *apiStreamSession) error {
	session.send = func(data []byte) error {
		mux, _ := extPort.console()
		if mux == nil {
			return errors.New("the serial port of the JetKVM is not open. A person can select the Serial Console extension again in the Extension menu of the web UI")
		}
		mux.Enqueue(data, "mcp", true, TXUser)
		return nil
	}
	return nil
}

func mcpTerminal(token *APIToken, args mcpArgs) (*mcpResult, error) {
	return apiTerminalStream.call(token, args)
}

func mcpShell(token *APIToken, args mcpArgs) (*mcpResult, error) {
	return apiShellStream.call(token, args)
}

func mcpSerial(token *APIToken, args mcpArgs) (*mcpResult, error) {
	active, err := rpcGetActiveExtension()
	if err != nil {
		return nil, err
	}
	if active != "serial-console" {
		apiSerialStream.close("the active extension changed")
		return nil, fmt.Errorf("the serial tool needs the %s extension, and the active extension is %s. A person can change the active extension in the Extension menu of the web UI",
			mcpExtensionName("serial-console"), mcpExtensionName(active))
	}
	return apiSerialStream.call(token, args)
}
