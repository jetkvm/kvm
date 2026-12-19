package vnc

import (
	"slices"
	"testing"
)

const (
	keysymShiftLeft   = 0xffe1
	keysymControlLeft = 0xffe3
	keysymCapsLock    = 0xffe5
	keysymDeadCircum  = 0xfe52

	usageA      = 0x04
	usageC      = 0x06
	usageE      = 0x08
	usageQ      = 0x14
	usageDigit2 = 0x1f
	usageLeftSq = 0x2f

	leftControl = 0x01
	leftShift   = 0x02
	rightAlt    = 0x40
)

func report(modifier byte, keys ...byte) Report {
	r := Report{Modifier: modifier}
	copy(r.Keys[:], keys)
	return r
}

func expectReports(t *testing.T, step string, got []Report, want ...Report) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: reports %+v, want %+v", step, got, want)
	}
}

func TestTypedCharacterUsesTheTargetLayout(t *testing.T) {
	german := layoutFor(t, "de-DE")
	var k Keyboard

	expectReports(t, "Shift down", k.Keysym(true, keysymShiftLeft, german, false), report(leftShift))
	expectReports(t, "@ down", k.Keysym(true, '@', german, false), report(rightAlt, usageQ))
	expectReports(t, "@ up", k.Keysym(false, '@', german, false), report(leftShift))
	expectReports(t, "Shift up", k.Keysym(false, keysymShiftLeft, german, false), report(0))

	american := layoutFor(t, "en-US")
	expectReports(t, "@ on a US target", k.Keysym(true, '@', american, false), report(leftShift, usageDigit2))
}

func TestShiftReleasedBeforeTheLetterKeepsTheLetterUpperCase(t *testing.T) {
	layout := layoutFor(t, "en-US")
	var k Keyboard
	k.Keysym(true, keysymShiftLeft, layout, false)
	expectReports(t, "A down", k.Keysym(true, 'A', layout, false), report(leftShift, usageA))
	expectReports(t, "Shift up", k.Keysym(false, keysymShiftLeft, layout, false))
	expectReports(t, "release with the lower-case keysym", k.Keysym(false, 'a', layout, false), report(0))
}

func TestShortcutKeepsTheModifiersOfTheViewer(t *testing.T) {
	layout := layoutFor(t, "en-US")
	var k Keyboard
	k.Keysym(true, keysymControlLeft, layout, false)
	k.Keysym(true, keysymShiftLeft, layout, false)
	expectReports(t, "c down", k.Keysym(true, 'c', layout, false), report(leftControl|leftShift, usageC))
}

func TestCapsLockOfTheTargetDoesNotInvertLetters(t *testing.T) {
	layout := layoutFor(t, "en-US")
	var k Keyboard
	expectReports(t, "a with Caps Lock on", k.Keysym(true, 'a', layout, true), report(leftShift, usageA))
	k.Keysym(false, 'a', layout, true)
	expectReports(t, "A with Caps Lock on", k.Keysym(true, 'A', layout, true), report(0, usageA))
	k.Keysym(false, 'A', layout, true)
	expectReports(t, "1 with Caps Lock on", k.Keysym(true, '1', layout, true), report(0, 0x1e))
}

func TestComposedCharacterIsTappedAndNotHeld(t *testing.T) {
	french := layoutFor(t, "fr-FR")
	var k Keyboard
	expectReports(t, "ê down", k.Keysym(true, 0xea, french, false),
		report(0, usageLeftSq), report(0), report(0, usageE), report(0))
	expectReports(t, "ê up", k.Keysym(false, 0xea, french, false))
	expectReports(t, "ê repeat", k.Keysym(true, 0xea, french, false),
		report(0, usageLeftSq), report(0), report(0, usageE), report(0))
}

func TestCapsLockOfTheTargetDoesNotInvertComposedLetters(t *testing.T) {
	french := layoutFor(t, "fr-FR")
	var k Keyboard
	expectReports(t, "ê with Caps Lock on", k.Keysym(true, 0xea, french, true),
		report(0, usageLeftSq), report(0), report(leftShift, usageE), report(0))
	k.Keysym(false, 0xea, french, true)
	expectReports(t, "Ê with Caps Lock on", k.Keysym(true, 0xca, french, true),
		report(0, usageLeftSq), report(0), report(0, usageE), report(0))
}

func TestDeadKeysymPressesTheDeadKeyOfTheLayout(t *testing.T) {
	var k Keyboard
	expectReports(t, "dead circumflex on fr-FR", k.Keysym(true, keysymDeadCircum, layoutFor(t, "fr-FR"), false), report(0, usageLeftSq))
	k.ReleaseAll()
	expectReports(t, "dead circumflex on en-US", k.Keysym(true, keysymDeadCircum, layoutFor(t, "en-US"), false))
}

func TestCharacterMissingFromTheLayoutIsDropped(t *testing.T) {
	var k Keyboard
	expectReports(t, "Cyrillic on en-US", k.Keysym(true, 0x06c1, layoutFor(t, "en-US"), false))
	expectReports(t, "Cyrillic on ru-RU", k.Keysym(true, 0x06c1, layoutFor(t, "ru-RU"), false), report(0, 0x09))
}

func TestScancodesBypassTheLayout(t *testing.T) {
	var k Keyboard
	reports, ok := k.Scancode(true, 0x10)
	if !ok {
		t.Fatal("scancode 0x10 is not known")
	}
	expectReports(t, "Q position", reports, report(0, usageQ))
	reports, _ = k.Scancode(true, 0xb8)
	expectReports(t, "right Alt", reports, report(rightAlt, usageQ))
	reports, _ = k.Scancode(true, 0xd3)
	expectReports(t, "Delete", reports, report(rightAlt, usageQ, 0x4c))
	reports, _ = k.Scancode(false, 0x10)
	expectReports(t, "Q up", reports, report(rightAlt, 0x4c))
	if _, ok := k.Scancode(true, 0x7f); ok {
		t.Error("an unknown scancode was handled; the keysym must be used for it")
	}
}

func TestRepeatedKeyDownDoesNotRepeatTheReport(t *testing.T) {
	layout := layoutFor(t, "en-US")
	var k Keyboard
	expectReports(t, "first down", k.Keysym(true, 'a', layout, false), report(0, usageA))
	expectReports(t, "repeat", k.Keysym(true, 'a', layout, false))
	expectReports(t, "up", k.Keysym(false, 'a', layout, false), report(0))
	expectReports(t, "second up", k.Keysym(false, 'a', layout, false))
}

func TestReportHoldsSixKeys(t *testing.T) {
	layout := layoutFor(t, "en-US")
	var k Keyboard
	var last []Report
	for _, char := range "abcdefg" {
		last = k.Keysym(true, uint32(char), layout, false)
	}
	expectReports(t, "seventh key", last)
	expectReports(t, "release all", k.ReleaseAll(), report(0))
	expectReports(t, "release all with nothing held", k.ReleaseAll())
}

func TestCapsLockKeyReachesTheTarget(t *testing.T) {
	var k Keyboard
	expectReports(t, "Caps Lock", k.Keysym(true, keysymCapsLock, layoutFor(t, "en-US"), false), report(0, 0x39))
}

func TestReleaseWithAnotherKeysymDoesNotLeaveTheKeyDown(t *testing.T) {
	german := layoutFor(t, "de-DE")
	var k Keyboard
	k.Keysym(true, keysymShiftLeft, german, false)
	expectReports(t, "@ down", k.Keysym(true, '@', german, false), report(rightAlt, usageQ))
	expectReports(t, "Shift up", k.Keysym(false, keysymShiftLeft, german, false))
	expectReports(t, "release sent as 2", k.Keysym(false, '2', german, false), report(0))
}

func TestReleasesWithChangedKeysymsLeaveNoKeyDown(t *testing.T) {
	german := layoutFor(t, "de-DE")
	var k Keyboard
	k.Keysym(true, '/', german, false)
	k.Keysym(true, 'a', german, false)
	if reports := k.Keysym(false, '?', german, false); len(reports) != 1 {
		t.Fatalf("release sent as ?: %d reports, want one key released", len(reports))
	}
	expectReports(t, "a up", k.Keysym(false, 'a', german, false), report(0))
}

func TestReleaseOfATappedOrDroppedCharacterKeepsOtherKeysDown(t *testing.T) {
	french := layoutFor(t, "fr-FR")
	var k Keyboard
	k.Keysym(true, 'e', french, false)
	k.Keysym(true, 0xea, french, false)
	expectReports(t, "ê up while e is held", k.Keysym(false, 0xea, french, false))
	expectReports(t, "Cyrillic down", k.Keysym(true, 0x06c1, french, false))
	expectReports(t, "Cyrillic up while e is held", k.Keysym(false, 0x06c1, french, false))
	expectReports(t, "e up", k.Keysym(false, 'e', french, false), report(0))
}

func TestSeventhKeyDoesNotShiftTheSixHeldKeys(t *testing.T) {
	layout := layoutFor(t, "en-US")
	var k Keyboard
	for _, char := range "abcdef" {
		k.Keysym(true, uint32(char), layout, false)
	}
	expectReports(t, "! as the seventh key", k.Keysym(true, '!', layout, false))
	expectReports(t, "a up", k.Keysym(false, 'a', layout, false), report(leftShift, 0x05, 0x06, 0x07, 0x08, 0x09, 0x1e))
}
