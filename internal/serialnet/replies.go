package serialnet

import "regexp"

// A terminal answers some of the output it is shown: asked for its cursor
// position, its type or a colour, it types the reply back. With the device's
// own terminal and a network client both attached to the UART, both answer,
// and the target reads the wrong size or echoes the spare reply.
var terminalReplies = regexp.MustCompile(`^(?:` +
	// Cursor position report, and the status "OK" report.
	`\x1b\[\??\d+;\d+R|\x1b\[0n|` +
	// Primary and secondary device attributes.
	`\x1b\[[?>][\d;]*c|` +
	// Mode and window size reports.
	`\x1b\[\??\d+;\d+\$y|\x1b\[[468];\d+;\d+t|` +
	// Colour and status string reports.
	`\x1b\](?:4;\d+|1[012]);rgb:[\da-fA-F/]+(?:\x07|\x1b\\)|` +
	`\x1bP[01]\$r[^\x1b]*\x1b\\` +
	`)+$`)

// F3 with a modifier is sent as a cursor position report for row 1.
var modifiedF3 = regexp.MustCompile(`^\x1b\[1;[2-8]R$`)

// IsTerminalReply reports whether input consists only of replies a terminal
// sends on its own, as opposed to something a person typed.
func IsTerminalReply(input string) bool {
	return terminalReplies.MatchString(input) && !modifiedF3.MatchString(input)
}
