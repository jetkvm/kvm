package kvm

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func testStreamSession(quiet, maxWait time.Duration, limit int) *apiStreamSession {
	session := newAPIStreamSession(&APIToken{})
	session.quiet, session.maxWait, session.limit = quiet, maxWait, limit
	return session
}

func closeAPIStreamsAfterTest(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		for _, stream := range []*apiStream{apiTerminalStream, apiSerialStream, apiShellStream} {
			if session := stream.session.Swap(nil); session != nil {
				session.close("the test ended")
				<-session.watched
			}
		}
	})
}

func TestAPIStreamReturnsTheOutputWhenItStops(t *testing.T) {
	session := testStreamSession(40*time.Millisecond, 5*time.Second, 1024)
	session.send = func(data []byte) error {
		go func() {
			for _, part := range []string{"echo of ", string(data), "\r\nresult\r\n"} {
				_, _ = session.Write([]byte(part))
				time.Sleep(10 * time.Millisecond)
			}
		}()
		return nil
	}

	start := time.Now()
	text, err := session.exchange(&APIToken{}, []byte("ls"))
	if err != nil || text != "echo of ls\nresult\n" {
		t.Fatalf("got %q, %v", text, err)
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond || elapsed > 2*time.Second {
		t.Errorf("returned after %s, want after the quiet time and long before the maximum wait", elapsed)
	}
}

func TestAPIStreamStopsAtTheMaximumWaitWhileOutputArrives(t *testing.T) {
	session := testStreamSession(time.Second, 150*time.Millisecond, 1024)
	stop := make(chan struct{})
	defer close(stop)
	session.send = func([]byte) error {
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
					_, _ = session.Write([]byte("x"))
				}
			}
		}()
		return nil
	}

	start := time.Now()
	text, err := session.exchange(&APIToken{}, []byte("yes"))
	if err != nil || !strings.HasPrefix(text, "xxx") || !strings.HasSuffix(text, "[More output arrives. Call again without input to read it.]") {
		t.Fatalf("got %q, %v", text, err)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond || elapsed > 800*time.Millisecond {
		t.Errorf("returned after %s, want the maximum wait of 150ms", elapsed)
	}
}

func TestAPIStreamKeepsTheNewestOutputPastTheSizeLimit(t *testing.T) {
	session := testStreamSession(time.Millisecond, time.Second, 2048)
	for i := range 300 {
		_, _ = session.Write([]byte(strings.Repeat(string(rune('a'+i%26)), 9) + "\n"))
	}

	text, err := session.exchange(&APIToken{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	notice, body, _ := strings.Cut(text, "\n")
	if notice != "[Older output was dropped. This is the newest 2 KB.]" {
		t.Errorf("notice: %q", notice)
	}
	if len(body) != 2048 || !strings.HasSuffix(body, "mmmmmmmmm\nnnnnnnnnn\n") {
		t.Errorf("body has %d bytes and ends with %q", len(body), body[max(0, len(body)-20):])
	}
}

func TestAPIStreamReadWithoutInputReturnsOnlyNewOutput(t *testing.T) {
	session := testStreamSession(time.Millisecond, 60*time.Millisecond, 1024)
	_, _ = session.Write([]byte("first\n"))

	if text, _ := session.exchange(&APIToken{}, nil); text != "first\n" {
		t.Fatalf("first read: %q", text)
	}
	start := time.Now()
	text, _ := session.exchange(&APIToken{}, nil)
	if text != "No new output. Call again without input to wait for more." {
		t.Errorf("second read: %q", text)
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Errorf("a read with no output returned after %s, before the maximum wait", elapsed)
	}
	go func() {
		time.Sleep(10 * time.Millisecond)
		_, _ = session.Write([]byte("second\n"))
	}()
	if text, _ := session.exchange(&APIToken{}, nil); text != "second\n" {
		t.Errorf("third read: %q", text)
	}
}

func TestAPIStreamReportsTheEndOfTheSession(t *testing.T) {
	session := testStreamSession(time.Second, 5*time.Second, 1024)
	stopped := 0
	session.stop = func() { stopped++ }
	session.send = func([]byte) error {
		go func() {
			_, _ = session.Write([]byte("logout\r\n"))
			session.close("the shell exited")
			session.close("a second close")
		}()
		return nil
	}

	text, err := session.exchange(&APIToken{}, []byte("exit\n"))
	want := "logout\n[The session ended: the shell exited. The next call starts a new session.]"
	if err != nil || text != want {
		t.Errorf("got %q, %v", text, err)
	}
	if stopped != 1 {
		t.Errorf("the stream was stopped %d times", stopped)
	}
}

func TestAPIStreamOverwritesALineWhenTheReturnArrivesFirst(t *testing.T) {
	session := testStreamSession(time.Millisecond, 50*time.Millisecond, 1024)
	_, _ = session.Write([]byte("start\n10%\r"))
	_, _ = session.Write([]byte("50%\r"))
	_, _ = session.Write([]byte("100%\r\n"))
	if text, _ := session.exchange(&APIToken{}, nil); text != "start\n100%\n" {
		t.Errorf("got %q", text)
	}
}

func TestAPIStreamClosesTheSessionThatDidNotTakeTheInput(t *testing.T) {
	session := testStreamSession(time.Millisecond, 50*time.Millisecond, 1024)
	stopped := 0
	session.stop = func() { stopped++ }
	session.send = func([]byte) error { return errors.New("not taken") }

	if _, err := session.exchange(&APIToken{}, []byte("ls\n")); err == nil {
		t.Fatal("the refused input gave no error")
	}
	if ended, _ := session.endState(); ended == "" || stopped != 1 {
		t.Errorf("the session stays open: ended %q, stopped %d times", ended, stopped)
	}
}

func TestMCPShellKeepsTheOutputOfASessionThatEndedBetweenCalls(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	admin := at.token("admin", 0)

	if got := at.mcpTool(admin, "shell", `{"input":"true\n"}`); got.Result.IsError {
		t.Fatalf("first call: %q", got.text())
	}
	session := apiShellStream.session.Load()
	_, _ = session.Write([]byte("last words"))
	session.close("the shell exited")

	got := at.mcpTool(admin, "shell", `{"input":"echo new-shell\n"}`)
	text := got.text()
	last, ended, fresh := strings.Index(text, "last words\n"), strings.Index(text, "[The earlier session ended: the shell exited"), strings.Index(text, "new-shell")
	if got.Result.IsError || last < 0 || ended < last || fresh < ended {
		t.Errorf("isError %v, text %q", got.Result.IsError, text)
	}
}

func TestStripTerminalCodes(t *testing.T) {
	for name, sample := range map[string]struct{ in, text, rest string }{
		"ls with colours":        {"\x1b[0m\x1b[01;34mbin\x1b[0m  \x1b[01;32mrun.sh\x1b[0m\r\n", "bin  run.sh\n", ""},
		"bash prompt":            {"\x1b[?2004h\x1b]0;root@host: ~\x07\x1b[01;32mroot@host\x1b[00m:\x1b[01;34m~\x1b[00m# ", "root@host:~# ", ""},
		"title that ends in ST":  {"\x1b]2;title\x1b\\text", "text", ""},
		"character set and keys": {"\x1b(B\x1b=\x1b>ok\x1b7\x1b8", "ok", ""},
		"clear and cursor":       {"\x1b[2J\x1b[H\x1b[12;40Htop\x1b[K", "top", ""},
		"erased character":       {"lss\b \b -la\r\n", "ls -la\n", ""},
		"progress line":          {"start\r\n10%\r50%\r100%\r\n", "start\n100%\n", ""},
		"zsh prompt":             {"done\r\n%" + strings.Repeat(" ", 199) + "\r \rtony@Mac ~ % ", "done\ntony@Mac ~ % ", ""},
		"bell and null":          {"a\x07b\x00c\x7f", "abc", ""},
		"utf-8":                  {"gr\xc3\xbc\xc3\x9f \x1b[1m\xe2\x9c\x93\x1b[0m", "gr\u00fc\u00df \u2713", ""},
		"cut colour code":        {"done\r\n\x1b[01;3", "done\n", "\x1b[01;3"},
		"cut title":              {"x\x1b]0;root@ho", "x", "\x1b]0;root@ho"},
		"lone escape at the end": {"x\x1b", "x", "\x1b"},
		"return at the end":      {"10%\r", "10%", "\r"},
	} {
		text, rest := stripTerminalCodes([]byte(sample.in))
		if text != sample.text || string(rest) != sample.rest {
			t.Errorf("%s: got %q with rest %q, want %q with rest %q", name, text, rest, sample.text, sample.rest)
		}
	}

	endless := "a\x1b]0;" + strings.Repeat("t", apiStreamEscapeMax) + "\nb"
	if text, rest := stripTerminalCodes([]byte(endless)); !strings.HasSuffix(text, "\nb") || len(rest) != 0 {
		t.Errorf("a title with no end held the output back: text %q, rest %d bytes", text, len(rest))
	}
}

func TestAPIStreamJoinsAnEscapeSequenceThatArrivesInTwoParts(t *testing.T) {
	session := testStreamSession(time.Millisecond, 50*time.Millisecond, 1024)
	_, _ = session.Write([]byte("red: \x1b[3"))
	if text, _ := session.exchange(&APIToken{}, nil); text != "red: " {
		t.Fatalf("first part: %q", text)
	}
	_, _ = session.Write([]byte("1mapple\x1b[0m\n"))
	if text, _ := session.exchange(&APIToken{}, nil); text != "apple\n" {
		t.Errorf("second part: %q", text)
	}
}

func TestMCPShellNeedsAdminAndRunsACommand(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)

	refused := at.mcpTool(at.token("control", 0), "shell", `{"input":"echo no\n"}`)
	if refused.Error.Code != -32602 || apiShellStream.session.Load() != nil {
		t.Fatalf("control token: error %d, session %v", refused.Error.Code, apiShellStream.session.Load())
	}

	admin := at.token("admin", 0)
	got := at.mcpTool(admin, "shell", `{"input":"cd /tmp && echo sum-$((40+2))\n"}`)
	if got.Result.IsError || !strings.Contains(got.text(), "sum-42") {
		t.Fatalf("echo: isError %v, text %q", got.Result.IsError, got.text())
	}
	got = at.mcpTool(admin, "shell", `{"input":"pwd\n"}`)
	if got.Result.IsError || !strings.Contains(got.text(), "\n/tmp\n") || strings.Contains(got.text(), "sum-42") {
		t.Fatalf("the second call did not continue the session with new output only: isError %v, text %q", got.Result.IsError, got.text())
	}
}

func TestMCPShellClosesWhenAPersonTurnsAPIAccessOff(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	admin := at.token("admin", 0)

	if got := at.mcpTool(admin, "shell", `{"input":"MARK=kept\n"}`); got.Result.IsError {
		t.Fatalf("first call: %q", got.text())
	}
	session := apiShellStream.session.Load()
	if err := rpcSetAPIAccessEnabled(false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the shell to close", func() bool {
		ended, _ := session.endState()
		return ended != ""
	})
	if err := session.send([]byte("true\n")); err == nil {
		t.Error("the closed shell still takes input")
	}

	if err := rpcSetAPIAccessEnabled(true); err != nil {
		t.Fatal(err)
	}
	got := at.mcpTool(admin, "shell", `{"input":"echo mark-$MARK-\n"}`)
	if got.Result.IsError || !strings.Contains(got.text(), "[The earlier session ended: API access is off") || !strings.Contains(got.text(), "mark--") {
		t.Errorf("call after API access was on again: isError %v, text %q", got.Result.IsError, got.text())
	}
}

func TestMCPShellCallThatWaitedDoesNotStartAfterAPIAccessIsOff(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	admin := at.token("admin", 0)

	apiShellStream.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		at.mcpTool(admin, "shell", `{"input":"true\n"}`)
	}()
	time.Sleep(300 * time.Millisecond)
	if err := rpcSetAPIAccessEnabled(false); err != nil {
		t.Fatal(err)
	}
	apiShellStream.mu.Unlock()
	<-done

	if apiShellStream.session.Load() != nil {
		t.Error("the call started a shell after API access was turned off")
	}
}

func TestMCPShellKeepsItsSessionWhileAPersonHasControl(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	holder := usePersonSession(t)
	admin := at.token("admin", 0)

	if got := at.mcpTool(admin, "shell", `{"input":"MARK=kept\n"}`); got.Result.IsError {
		t.Fatalf("first call: %q", got.text())
	}
	if err := rpcSetPersonControl(holder, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(apiStreamWatch + 200*time.Millisecond)
	got := at.mcpTool(admin, "shell", `{"input":"echo mark-$MARK-\n"}`)
	if got.Result.IsError || !strings.Contains(got.text(), "mark-kept-") {
		t.Errorf("shell while a person has control: isError %v, text %q", got.Result.IsError, got.text())
	}
}

func TestMCPSerialTakesNoInputWhileAPersonHasControl(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	holder := usePersonSession(t)
	control := at.token("control", 0)
	port := usePowerExtension(t, "serial-console")

	if got := at.mcpTool(control, "serial", `{"input":"one\r"}`); got.Result.IsError {
		t.Fatalf("first call: %q", got.text())
	}
	eventually(t, "the first input on the port", func() bool { return port.writtenString() == "one\r" })
	session := apiSerialStream.session.Load()
	if err := rpcSetPersonControl(holder, true); err != nil {
		t.Fatal(err)
	}

	got := at.mcpTool(control, "serial", `{"input":"two\r"}`)
	if !got.Result.IsError || !strings.Contains(got.text(), "A person has control") {
		t.Fatalf("input while a person has control: isError %v, text %q", got.Result.IsError, got.text())
	}
	port.deliver(t, "typed by the person\r\n")
	if got := at.mcpTool(control, "serial", `{}`); got.Result.IsError || !strings.Contains(got.text(), "typed by the person") {
		t.Fatalf("read while a person has control: isError %v, text %q", got.Result.IsError, got.text())
	}
	time.Sleep(50 * time.Millisecond)
	if written := port.writtenString(); written != "one\r" {
		t.Fatalf("the port got %q while a person had control", written)
	}

	if err := rpcSetPersonControl(holder, false); err != nil {
		t.Fatal(err)
	}
	if got := at.mcpTool(control, "serial", `{"input":"three\r"}`); got.Result.IsError {
		t.Fatalf("input after Resume: %q", got.text())
	}
	eventually(t, "the input after Resume on the port", func() bool { return port.writtenString() == "one\rthree\r" })
	if ended, _ := session.endState(); ended != "" || apiSerialStream.session.Load() != session {
		t.Errorf("the serial session did not stay open: ended %q", ended)
	}
}

func TestMCPTerminalTakesNoInputWhileAPersonHasControl(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	holder := usePersonSession(t)
	control := at.token("control", 0)
	if err := rpcSetPersonControl(holder, true); err != nil {
		t.Fatal(err)
	}

	if got := at.mcpTool(control, "terminal", `{"input":"ls\n"}`); !got.Result.IsError || !strings.Contains(got.text(), "A person has control") {
		t.Errorf("input while a person has control: isError %v, text %q", got.Result.IsError, got.text())
	}
	if got := at.mcpTool(control, "terminal", `{}`); !got.Result.IsError || strings.Contains(got.text(), "A person has control") || !strings.Contains(got.text(), "OS Services") {
		t.Errorf("read while a person has control: isError %v, text %q", got.Result.IsError, got.text())
	}
}

func TestMCPTerminalSaysWhatToUseWithoutOSServices(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)

	got := at.mcpTool(at.token("control", 0), "terminal", `{"input":"ls\n"}`)
	if !got.Result.IsError || !strings.Contains(got.text(), "OS Services") || !strings.Contains(got.text(), "type_text") {
		t.Errorf("terminal without OS Services: isError %v, text %q", got.Result.IsError, got.text())
	}
	if apiTerminalStream.session.Load() != nil {
		t.Error("a terminal session exists without OS Services")
	}
}

func TestMCPSerialNeedsTheSerialConsoleExtension(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	port := usePowerExtension(t, "dc-power")

	got := at.mcpTool(at.token("control", 0), "serial", `{"input":"reboot\n"}`)
	if !got.Result.IsError || !strings.Contains(got.text(), "needs the Serial Console extension") ||
		!strings.Contains(got.text(), "active extension is DC Power Control") || !strings.Contains(got.text(), "Extension menu") {
		t.Errorf("serial with DC active: isError %v, text %q", got.Result.IsError, got.text())
	}
	time.Sleep(50 * time.Millisecond)
	if written := port.writtenString(); written != "" {
		t.Errorf("serial with DC active wrote %q to the extension port", written)
	}
}

func TestMCPSerialSendsToThePortAndSharesTheOutputWithTheBrowser(t *testing.T) {
	at := setupAPIAccessTest(t)
	closeAPIStreamsAfterTest(t)
	control := at.token("control", 0)
	port := usePowerExtension(t, "serial-console")
	browser := &recordingSink{}
	extPort.attachSink(browser)

	result := make(chan mcpTestResponse, 1)
	go func() { result <- at.mcpTool(control, "serial", `{"input":"show version\r"}`) }()
	eventually(t, "the input on the port", func() bool { return port.writtenString() == "show version\r" })
	port.deliver(t, "\x1b[1mJetOS 1.2\x1b[0m\r\nswitch> ")

	got := <-result
	if got.Result.IsError || got.text() != "JetOS 1.2\nswitch> " {
		t.Errorf("serial: isError %v, text %q", got.Result.IsError, got.text())
	}
	eventually(t, "the output in the browser", func() bool {
		browser.mu.Lock()
		defer browser.mu.Unlock()
		return strings.Contains(browser.text.String(), "JetOS 1.2") && strings.Contains(browser.text.String(), "switch> ")
	})
}

func TestAPIStreamWaitsForTextAfterControlSequences(t *testing.T) {
	session := testStreamSession(time.Millisecond, 2*time.Second, 1024)
	_, _ = session.Write([]byte("\x1b[?25h"))
	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = session.Write([]byte("later\n"))
	}()
	if text, _ := session.exchange(&APIToken{}, nil); text != "later\n" {
		t.Errorf("got %q", text)
	}
}
