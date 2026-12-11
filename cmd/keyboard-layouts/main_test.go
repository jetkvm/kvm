package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
		Dead:    map[string][]int{"Backquote": {0}},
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

func replay(table systemTable, strokes []keyboard.Stroke) (string, bool) {
	var out, pending string
	for _, stroke := range strokes {
		name := strokeName(stroke.Key, strokeLayer(stroke))
		if pending != "" {
			result, ok := table.Pairs[pending][name]
			if !ok {
				return out, false
			}
			out += result
			pending = ""
			continue
		}
		key, layer := stroke.Key, strokeLayer(stroke)
		legends := table.Keys[key]
		if layer >= len(legends) || legends[layer] == "" {
			return out, false
		}
		if table.dead(key, layer) {
			pending = name
			continue
		}
		out += legends[layer]
	}
	return out, pending == ""
}

func TestLayoutsTypeOnTheirSystems(t *testing.T) {
	for _, sys := range systems {
		dump, err := loadDump(".", sys)
		if err != nil {
			t.Fatal(err)
		}
		for _, src := range sources {
			id := sys.id(src)
			if id == "" {
				continue
			}
			layout, err := keyboard.GetLayout(src.id, sys.name)
			if err != nil {
				t.Fatal(err)
			}
			table := dump.Layouts[id]
			for char, strokes := range layout.Chars {
				if strokes[0].Key == "Enter" || strokes[0].Key == "Tab" || strokes[0].Key == "Backspace" {
					continue
				}
				if got, ok := replay(table, strokes); !ok || got != char {
					t.Errorf("%s on %s (%s): %q types %q (complete %v) with %v", src.id, sys.name, id, char, got, ok, strokes)
				}
			}
			for char, stroke := range typable(table, src.template) {
				if _, ok := layout.Chars[char]; !ok {
					t.Errorf("%s on %s (%s): %q is missing, the system types it with %s", src.id, sys.name, id, char, stroke)
				}
			}
		}
	}
}

func typable(table systemTable, template string) map[string]string {
	onTemplate := func(key string) bool {
		return slices.Contains(keyboard.LayoutKeys, key) && !slices.Contains(keyboard.TemplateExcludedKeys[template], key)
	}
	chars := map[string]string{}
	for key, legends := range table.Keys {
		for layer, legend := range legends {
			if !onTemplate(key) || legend == "" {
				continue
			}
			if !table.dead(key, layer) {
				chars[legend] = strokeName(key, layer)
				continue
			}
			for next, result := range table.Pairs[strokeName(key, layer)] {
				if onTemplate(strings.Split(next, "|")[0]) {
					chars[result] = strokeName(key, layer) + " " + next
				}
			}
		}
	}
	return chars
}

func TestSystemFilesAreGenerated(t *testing.T) {
	for _, sys := range systems {
		for _, src := range sources {
			windows, err := os.ReadFile(filepath.Join("../../internal/keyboard/layouts", src.id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			want, err := systemFile(".", sys, src, windows)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join("../../internal/keyboard/layouts", sys.name, src.id+".json"))
			if errors.Is(err, os.ErrNotExist) {
				got = nil
			} else if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (want == nil) || !bytes.Equal(got, want) {
				t.Errorf("%s on %s: the layout file is not what the generator writes from %s; run go run ./cmd/keyboard-layouts", src.id, sys.name, sys.table)
			}
		}
	}
}

func TestTablesAreInTheGeneratorFormat(t *testing.T) {
	for _, sys := range systems {
		got, err := os.ReadFile(sys.table)
		if err != nil {
			t.Fatal(err)
		}
		dump, err := loadDump(".", sys)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, formatDump(dump)) {
			t.Errorf("%s is not in the format that -read writes", sys.table)
		}
	}
}
