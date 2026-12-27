package serialnet

import "testing"

func TestIsTerminalReply(t *testing.T) {
	// The first four are what xterm.js 5.5, the web terminal, sends.
	for _, reply := range []string{
		"\x1b[24;80R",
		"\x1b[24;5R",
		"\x1b[?1;2c",
		"\x1b]11;rgb:0000/0000/0000\x1b\\",
		"\x1b[24;5R\x1b[24;80R",
		"\x1b[?24;80R",
		"\x1b[1;1R",
		"\x1b[0n",
		"\x1b[>0;276;0c",
		"\x1b[?2004;2$y",
		"\x1b[8;24;80t",
		"\x1b]4;1;rgb:cdcd/0000/0000\x07",
		"\x1bP1$r0m\x1b\\",
	} {
		if !IsTerminalReply(reply) {
			t.Errorf("%q was taken for typed input", reply)
		}
	}
	for _, typed := range []string{
		"",
		"a",
		"ls -l\r",
		"\x1b",
		"\x1b[A",       // up
		"\x1b[1;5A",    // ctrl-up
		"\x1bOR",       // F3
		"\x1b[1;5R",    // ctrl-F3
		"\x1b[3~",      // delete
		"\x1b[200~x",   // bracketed paste
		"x\x1b[24;80R", // pasted text containing a report
		"\x1b[24;80Rx",
	} {
		if IsTerminalReply(typed) {
			t.Errorf("%q was taken for a terminal reply", typed)
		}
	}
}
