package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jetkvm/kvm/internal/keyboard"
)

type source struct {
	id       string
	kbd      string
	template string
	name     string
	prefer   map[string]string
	xkb      string
	apple    string
}

var sources = []source{
	{"cs-CZ", "kbdcz", "iso", "Čeština", nil, "cz", "Czech"},
	{"da-DK", "kbdda", "iso", "Dansk", nil, "dk", "Danish"},
	{"de-CH", "kbdsg", "iso", "Schwiizerdütsch", nil, "ch", "SwissGerman"},
	{"de-DE", "kbdgr", "iso", "Deutsch", nil, "de", "German"},
	{"en-CA", "kbdcan", "iso", "Canadian Multilingual Standard", nil, "ca:multix", "Canadian-CSA"},
	{"en-UK", "kbduk", "iso", "English (UK)", nil, "gb", "British"},
	{"en-US", "kbdus", "ansi", "English (US)", nil, "us", "US"},
	{"es-ES", "kbdsp", "iso", "Español", nil, "es", "Spanish-ISO"},
	{"fr-CA", "kbdca", "iso", "Français (Canada)", nil, "ca", "CanadianFrench-PC"},
	{"fr-CH", "kbdsf", "iso", "Français de Suisse", nil, "ch:fr", "SwissFrench"},
	{"fr-FR", "kbdfr", "iso", "Français", nil, "fr", "French"},
	{"hu-HU", "kbdhu", "iso", "Magyar", nil, "hu", "Hungarian"},
	{"it-IT", "kbdit", "iso", "Italiano", nil, "it", "Italian-Pro"},
	{"ja-JP", "kbd106", "jis", "Japanese", nil, "jp", ""},
	{"nb-NO", "kbdno", "iso", "Norsk bokmål", nil, "no", "Norwegian"},
	{"nl-BE", "kbdbe", "iso", "Belgisch Nederlands", map[string]string{"{": "Digit9", "[": "BracketLeft"}, "be", "Belgian"},
	{"pl-PL", "kbdpl1", "iso", "Polski", nil, "pl", "PolishPro"},
	{"pt-PT", "kbdpo", "iso", "Português", nil, "pt", "Portuguese"},
	{"ru-RU", "kbdru", "iso", "Русская", nil, "ru", "Russian"},
	{"sl-SI", "kbdcr", "iso", "Slovenian", nil, "si", "Slovenian"},
	{"sv-SE", "kbdsw", "iso", "Svenska", nil, "se", "Swedish-Pro"},
	{"uk-UA", "kbdur1", "iso", "Українська", nil, "ua", "Ukrainian-PC"},
}

type system struct {
	name   string
	table  string
	reader []string
	id     func(source) string
	source func(dump, id string) string
}

var systems = []system{
	{
		name:   keyboard.SystemLinux,
		table:  "linux.json",
		reader: []string{"python3", "xkb.py"},
		id:     func(s source) string { return s.xkb },
		source: func(d, id string) string { return d + ", layout " + id },
	},
	{
		name:   keyboard.SystemMacOS,
		table:  "macos.json",
		reader: []string{"swift", "macos.swift"},
		id:     func(s source) string { return s.apple },
		source: func(d, id string) string { return d + ", com.apple.keylayout." + id },
	},
}

var scancodeKeys = map[uint64]string{
	0x29: "Backquote", 0x02: "Digit1", 0x03: "Digit2", 0x04: "Digit3", 0x05: "Digit4", 0x06: "Digit5",
	0x07: "Digit6", 0x08: "Digit7", 0x09: "Digit8", 0x0a: "Digit9", 0x0b: "Digit0", 0x0c: "Minus",
	0x0d: "Equal", 0x7d: "Yen",
	0x10: "KeyQ", 0x11: "KeyW", 0x12: "KeyE", 0x13: "KeyR", 0x14: "KeyT", 0x15: "KeyY", 0x16: "KeyU",
	0x17: "KeyI", 0x18: "KeyO", 0x19: "KeyP", 0x1a: "BracketLeft", 0x1b: "BracketRight", 0x2b: "Backslash",
	0x1e: "KeyA", 0x1f: "KeyS", 0x20: "KeyD", 0x21: "KeyF", 0x22: "KeyG", 0x23: "KeyH", 0x24: "KeyJ",
	0x25: "KeyK", 0x26: "KeyL", 0x27: "Semicolon", 0x28: "Quote",
	0x56: "IntlBackslash", 0x2c: "KeyZ", 0x2d: "KeyX", 0x2e: "KeyC", 0x2f: "KeyV", 0x30: "KeyB",
	0x31: "KeyN", 0x32: "KeyM", 0x33: "Comma", 0x34: "Period", 0x35: "Slash", 0x73: "KeyRO",
	0x39: "Space",
}

var shiftStateLayers = map[int]int{
	0: keyboard.LayerNormal,
	1: keyboard.LayerShift,
	6: keyboard.LayerAltGr,
	7: keyboard.LayerShiftAltGr,
}

var sections = []string{
	"KBD", "COPYRIGHT", "COMPANY", "LOCALENAME", "LOCALEID", "VERSION", "ATTRIBUTES", "SHIFTSTATE",
	"LAYOUT", "DEADKEY", "LIGATURE", "KEYNAME", "KEYNAME_EXT", "KEYNAME_DEAD", "DESCRIPTIONS",
	"LANGUAGENAMES", "ENDKBD",
}

func main() {
	klcDir := flag.String("klc", "", "read <kbd>.klc files from this directory instead of kbdlayout.info")
	outDir := flag.String("out", "internal/keyboard/layouts", "directory for the layout files")
	tableDir := flag.String("tables", "cmd/keyboard-layouts", "directory of the Linux and macOS tables and their readers")
	only := flag.String("only", "", "generate only this layout id")
	read := flag.String("read", "", "run the reader of this system (linux or macos), write its table and stop")
	flag.Parse()

	if *read != "" {
		if err := runReader(*tableDir, *read); err != nil {
			log.Fatal(err)
		}
		return
	}
	for _, src := range sources {
		if *only != "" && src.id != *only {
			continue
		}
		if err := writeWindows(*klcDir, *outDir, src); err != nil {
			log.Fatalf("%s: %v", src.id, err)
		}
		for _, sys := range systems {
			if err := writeSystem(*tableDir, *outDir, sys, src); err != nil {
				log.Fatalf("%s %s: %v", src.id, sys.name, err)
			}
		}
	}
}

func writeWindows(klcDir, outDir string, src source) error {
	raw, err := readKLC(klcDir, src.kbd)
	if err != nil {
		return err
	}
	file, err := convert(src, raw)
	if err != nil {
		return err
	}
	data := format(file)
	if _, err := keyboard.ParseLayout(src.id, data); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, src.id+".json"), data, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d keys, %d dead keys from %s\n", src.id, len(file.Keys), len(file.Compose), src.kbd)
	return nil
}

func writeSystem(tableDir, outDir string, sys system, src source) error {
	path := filepath.Join(outDir, sys.name, src.id+".json")
	windows, err := os.ReadFile(filepath.Join(outDir, src.id+".json"))
	if err != nil {
		return err
	}
	data, err := systemFile(tableDir, sys, src, windows)
	if err != nil {
		return err
	}
	if data == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fmt.Printf("%s %s: same as Windows\n", src.id, sys.name)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s %s: written from %s\n", src.id, sys.name, sys.id(src))
	return nil
}

func runReader(tableDir, name string) error {
	for _, sys := range systems {
		if sys.name != name {
			continue
		}
		args := append([]string{}, sys.reader[1:]...)
		var ids []string
		for _, src := range sources {
			if id := sys.id(src); id != "" {
				ids = append(ids, id)
			}
		}
		cmd := exec.Command(sys.reader[0], append(args, ids...)...)
		cmd.Dir = tableDir
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("%s reader: %w", name, err)
		}
		var dump systemDump
		if err := json.Unmarshal(out, &dump); err != nil {
			return fmt.Errorf("%s reader: %w", name, err)
		}
		for _, id := range ids {
			if len(dump.Layouts[id].Keys) == 0 {
				return fmt.Errorf("%s reader: no keys for layout %q", name, id)
			}
		}
		path := filepath.Join(tableDir, sys.table)
		if err := os.WriteFile(path+".new", formatDump(&dump), 0o644); err != nil {
			return err
		}
		return os.Rename(path+".new", path)
	}
	return fmt.Errorf("no reader for %q", name)
}

func readKLC(dir, kbd string) ([]byte, error) {
	if dir != "" {
		return os.ReadFile(filepath.Join(dir, kbd+".klc"))
	}
	resp, err := http.Get("https://kbdlayout.info/" + kbd + "/download/klc")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", kbd, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func decodeUTF16(raw []byte) (string, error) {
	if len(raw) < 2 || raw[0] != 0xff || raw[1] != 0xfe || len(raw)%2 != 0 {
		return "", errors.New("not a UTF-16LE file")
	}
	units := make([]uint16, 0, len(raw)/2-1)
	for i := 2; i < len(raw); i += 2 {
		units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
	}
	return string(utf16.Decode(units)), nil
}

type cell struct {
	char string
	dead bool
}

func parseCell(s string) (cell, bool) {
	if s == "-1" || s == "%%" {
		return cell{}, false
	}
	dead := strings.HasSuffix(s, "@")
	s = strings.TrimSuffix(s, "@")
	var r rune
	if utf8.RuneCountInString(s) == 1 {
		r, _ = utf8.DecodeRuneInString(s)
	} else {
		n, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return cell{}, false
		}
		r = rune(n)
	}
	if r < 0x20 || r == 0x7f {
		return cell{}, false
	}
	return cell{string(r), dead}, true
}

func convert(src source, raw []byte) (*keyboard.LayoutFile, error) {
	text, err := decodeUTF16(raw)
	if err != nil {
		return nil, err
	}
	excluded := keyboard.TemplateExcludedKeys[src.template]
	file := &keyboard.LayoutFile{
		Name:     src.name,
		Source:   "https://kbdlayout.info/" + src.kbd,
		Template: src.template,
		Keys:     map[string][]string{},
		Dead:     map[string][]int{},
		Compose:  map[string]map[string]string{},
		Prefer:   src.prefer,
	}
	compose := map[string]map[string]string{}

	var section string
	var columns []int
	var deadChar string
	var deadLegends []string
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "//")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if slices.Contains(sections, fields[0]) {
			section = fields[0]
			if section == "DEADKEY" && len(fields) > 1 {
				c, ok := parseCell(fields[1])
				if !ok {
					return nil, fmt.Errorf("bad dead key %q", fields[1])
				}
				deadChar = c.char
				compose[deadChar] = map[string]string{}
			}
			continue
		}
		switch section {
		case "SHIFTSTATE":
			state, err := strconv.Atoi(fields[0])
			if err != nil {
				return nil, fmt.Errorf("bad shift state %q", fields[0])
			}
			columns = append(columns, state)
		case "LAYOUT":
			sc, err := strconv.ParseUint(fields[0], 16, 8)
			if err != nil || len(fields) < 3 {
				continue
			}
			key, ok := scancodeKeys[sc]
			if !ok || slices.Contains(excluded, key) {
				continue
			}
			legends := make([]string, 4)
			for i, value := range fields[3:] {
				if i >= len(columns) {
					break
				}
				layer, ok := shiftStateLayers[columns[i]]
				if !ok {
					continue
				}
				c, ok := parseCell(value)
				if !ok {
					continue
				}
				legends[layer] = c.char
				if c.dead {
					file.Dead[key] = append(file.Dead[key], layer)
					deadLegends = append(deadLegends, c.char)
				}
			}
			for len(legends) > 0 && legends[len(legends)-1] == "" {
				legends = legends[:len(legends)-1]
			}
			if len(legends) > 0 {
				file.Keys[key] = legends
			}
		case "DEADKEY":
			if len(fields) < 2 {
				continue
			}
			base, ok1 := parseCell(fields[0])
			result, ok2 := parseCell(fields[1])
			if ok1 && ok2 && !result.dead {
				compose[deadChar][base.char] = result.char
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	for _, legend := range deadLegends {
		table, ok := compose[legend]
		if !ok {
			return nil, fmt.Errorf("dead key %q has no DEADKEY table", legend)
		}
		file.Compose[legend] = table
	}
	return file, nil
}

func jsonString(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func object(name string, keys []string, value func(string) string) string {
	entries := make([]string, len(keys))
	for i, key := range keys {
		entries[i] = fmt.Sprintf("    %s: %s", jsonString(key), value(key))
	}
	return fmt.Sprintf("  %s: {\n%s\n  }", jsonString(name), strings.Join(entries, ",\n"))
}

func presentKeys[V any](m map[string]V) []string {
	var keys []string
	for _, key := range keyboard.LayoutKeys {
		if _, ok := m[key]; ok {
			keys = append(keys, key)
		}
	}
	return keys
}

func format(file *keyboard.LayoutFile) []byte {
	sections := []string{
		fmt.Sprintf("  \"name\": %s", jsonString(file.Name)),
		fmt.Sprintf("  \"source\": %s", jsonString(file.Source)),
		fmt.Sprintf("  \"template\": %s", jsonString(file.Template)),
		object("keys", presentKeys(file.Keys), func(k string) string { return jsonString(file.Keys[k]) }),
	}
	if len(file.Dead) > 0 {
		sections = append(sections,
			object("dead", presentKeys(file.Dead), func(k string) string { return jsonString(file.Dead[k]) }),
			object("compose", slices.Sorted(maps.Keys(file.Compose)), func(k string) string { return jsonString(file.Compose[k]) }),
		)
	}
	if len(file.Prefer) > 0 {
		sections = append(sections, object("prefer", slices.Sorted(maps.Keys(file.Prefer)), func(k string) string { return jsonString(file.Prefer[k]) }))
	}
	return []byte("{\n" + strings.Join(sections, ",\n") + "\n}\n")
}
