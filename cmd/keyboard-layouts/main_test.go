package main

import (
	"reflect"
	"testing"
	"unicode/utf16"

	"github.com/jetkvm/kvm/internal/keyboard"
)

const testKLC = `KBD	TEST	"Test Keyboard Layout"

SHIFTSTATE

0	//Column 4
1	//Column 5 : Shift
2	//Column 6 :       Ctrl
8	//Column 7 :                OEM_8
6	//Column 8 :       Ctrl Alt
7	//Column 9 : Shift Ctrl Alt

LAYOUT		;an extra '@' at the end is a dead key

//SC	VK_		Cap	0	1	2	8	6	7
//--	----		----	----	----	----	----	----	----

10	Q		1	q	Q	0011	-1	0040	-1		// q, Q, @
29	OEM_5		0	005e@	00b0	-1	00a7	-1	-1		// ^ dead, °
0c	OEM_4		0	00df	003f	001c	-1	005c	1e9e		// ß ? \ ẞ
1e	A		1	a	A	-1	-1	%%	-1		// a A, ligature on AltGr
56	OEM_102		0	003c	003e	-1	-1	007c	-1		// < > |
73	ABNT_C1		0	002f	003f	-1	-1	-1	-1		// JIS only
39	SPACE		0	0020	0020	0020	-1	-1	-1
53	DECIMAL		0	002c	002c	-1	-1	-1	-1		// numpad

DEADKEY	005e

0061	00e2	// a -> â
0041	00c2	// A -> Â
0020	005e	//   -> ^
0071	0302@	// chained, skipped

DEADKEY	00b4

0061	00e1

KEYNAME

01	Esc

ENDKBD
`

func utf16LE(s string) []byte {
	out := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func TestConvert(t *testing.T) {
	file, err := convert(source{id: "xx-XX", kbd: "kbdtest", template: "iso", name: "Test"}, utf16LE(testKLC))
	if err != nil {
		t.Fatal(err)
	}
	want := &keyboard.LayoutFile{
		Name:     "Test",
		Source:   "https://kbdlayout.info/kbdtest",
		Template: "iso",
		Keys: map[string][]string{
			"KeyQ":          {"q", "Q", "@"},
			"Backquote":     {"^", "°"},
			"Minus":         {"ß", "?", "\\", "ẞ"},
			"KeyA":          {"a", "A"},
			"IntlBackslash": {"<", ">", "|"},
			"Space":         {" ", " "},
		},
		Dead:    map[string][]string{"Backquote": {"^"}},
		Compose: map[string]map[string]string{"^": {"a": "â", "A": "Â", " ": "^"}},
	}
	if !reflect.DeepEqual(file, want) {
		t.Errorf("convert:\n got %+v\nwant %+v", file, want)
	}

	data := format(file)
	layout, err := keyboard.ParseLayout("xx-XX", data)
	if err != nil {
		t.Fatalf("formatted file does not parse: %v\n%s", err, data)
	}
	if got := layout.Chars["Â"]; len(got) != 2 || got[0].Key != "Backquote" || got[1].Key != "KeyA" {
		t.Errorf("Â types %v, want Backquote then Shift+KeyA", got)
	}
}

func TestConvertDropsKeysOffTemplate(t *testing.T) {
	file, err := convert(source{id: "xx-XX", kbd: "kbdtest", template: "ansi", name: "Test"}, utf16LE(testKLC))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := file.Keys["IntlBackslash"]; ok {
		t.Error("ansi layout kept IntlBackslash")
	}
	file, err = convert(source{id: "xx-XX", kbd: "kbdtest", template: "jis", name: "Test"}, utf16LE(testKLC))
	if err != nil {
		t.Fatal(err)
	}
	if got := file.Keys["KeyRO"]; !reflect.DeepEqual(got, []string{"/", "?"}) {
		t.Errorf("jis KeyRO = %v, want [/ ?]", got)
	}
}

func TestConvertRejectsUTF8(t *testing.T) {
	if _, err := convert(source{template: "iso"}, []byte(testKLC)); err == nil {
		t.Error("convert accepted a UTF-8 file")
	}
}
