package keyboard

import (
	"reflect"
	"strings"
	"testing"
)

func strokes(spec string) []Stroke {
	var out []Stroke
	for _, part := range strings.Fields(spec) {
		key, mods, _ := strings.Cut(part, "+")
		stroke := Stroke{Key: key}
		for _, mod := range strings.Split(mods, "+") {
			switch mod {
			case "S":
				stroke.Modifiers = append(stroke.Modifiers, "ShiftLeft")
			case "AG":
				stroke.Modifiers = append(stroke.Modifiers, "AltRight")
			}
		}
		out = append(out, stroke)
	}
	return out
}

func assertChars(t *testing.T, layout *Layout, want map[string]string) {
	t.Helper()
	for char, spec := range want {
		got, ok := layout.Chars[char]
		if spec == "" {
			if ok {
				t.Errorf("%s: %q types %v, want not typeable", layout.ID, char, got)
			}
			continue
		}
		if !reflect.DeepEqual(got, strokes(spec)) {
			t.Errorf("%s: %q types %v, want %v", layout.ID, char, got, strokes(spec))
		}
	}
}

func TestEmbeddedLayoutsLoad(t *testing.T) {
	infos, err := Layouts()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 22 {
		t.Errorf("got %d layouts, want 22", len(infos))
	}
	for _, info := range infos {
		layout, err := GetLayout(info.ID, SystemWindows)
		if err != nil {
			t.Fatal(err)
		}
		for char, seq := range layout.Chars {
			for _, stroke := range seq {
				if _, ok := keyCodes[stroke.Key]; !ok {
					t.Errorf("%s: %q uses key %q without a HID code", info.ID, char, stroke.Key)
				}
			}
		}
	}
}

func TestGetLayoutUnknown(t *testing.T) {
	if _, err := GetLayout("xx-XX", SystemWindows); err == nil {
		t.Error("GetLayout(xx-XX) returned no error")
	}
}

func TestLayoutsTypeLikeTheirHosts(t *testing.T) {
	tests := map[string]map[string]string{
		"en-US": {"a": "KeyA", "A": "KeyA+S", "/": "Slash", "\\": "Backslash", "\n": "Enter", "\t": "Tab", " ": "Space"},
		"en-UK": {"\\": "IntlBackslash", "|": "IntlBackslash+S", "#": "Backslash", "@": "Quote+S", "\"": "Digit2+S", "é": "KeyE+AG"},
		"de-DE": {
			"z": "KeyY", "y": "KeyZ", "/": "Digit7+S", "-": "Slash", "*": "BracketRight+S", "@": "KeyQ+AG",
			"<": "IntlBackslash", "|": "IntlBackslash+AG", "^": "Backquote Space", "â": "Backquote KeyA",
			"`": "Equal+S Space", "è": "Equal+S KeyE", "ß": "Minus",
		},
		"fr-FR": {"a": "KeyQ", "q": "KeyA", "1": "Digit1+S", "&": "Digit1", "ô": "BracketLeft KeyO", "~": "Digit2+AG Space"},
		"ja-JP": {"@": "BracketLeft", "\"": "Digit2+S", "&": "Digit6+S", "'": "Digit7+S", "(": "Digit8+S", "_": "KeyRO+S", ":": "Quote", "\\": "Yen"},
		"da-DK": {"€": "KeyE+AG", "\\": "IntlBackslash+AG"},
		"nl-BE": {"{": "Digit9+AG", "[": "BracketLeft+AG", "a": "KeyQ"},
		"pt-PT": {"]": "Digit9+AG"},
		"ru-RU": {"ф": "KeyA", "Ф": "KeyA+S", "ё": "Backquote", "a": ""},
		"pl-PL": {"ą": "KeyA+AG", "ń": "KeyN+AG", "~": "Backquote+S Space", "`": "Backquote"},
		"uk-UA": {"'": "Backquote", "ґ": "IntlBackslash", "Ґ": "IntlBackslash+S", "є": "Quote", "Є": "Quote+S", "і": "KeyS", "І": "KeyS+S", "ї": "BracketRight", "Ї": "BracketRight+S", "₴": "Backquote+S", "a": ""},
	}
	for id, want := range tests {
		layout, err := GetLayout(id, SystemWindows)
		if err != nil {
			t.Fatal(err)
		}
		assertChars(t, layout, want)
	}
}

func TestCharsPreferFewestModifiers(t *testing.T) {
	layout, err := ParseLayout("test", []byte(`{
		"name": "Test", "template": "ansi",
		"keys": {"KeyA": ["a", "x"], "KeyB": ["b", "B", "a"], "KeyC": ["c", "C", "", "y"], "KeyD": ["d", "D", "y"], "Digit1": ["1", "!", "€"], "KeyE": ["e", "E", "€"], "Space": [" "]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	assertChars(t, layout, map[string]string{"a": "KeyA", "x": "KeyA+S", "y": "KeyD+AG", "B": "KeyB+S", "€": "KeyE+AG"})
}

func TestCharsComposeDeadKeys(t *testing.T) {
	layout, err := ParseLayout("test", []byte(`{
		"name": "Test", "template": "iso",
		"keys": {"Backquote": ["^", "°"], "KeyA": ["a", "A"], "KeyE": ["e", "E", "ê"], "Equal": ["´"], "Space": [" "]},
		"dead": {"Backquote": [0], "Equal": [0]},
		"compose": {"^": {" ": "^", "a": "â", "e": "ê", "x": "x̂"}, "´": {"a": "á"}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	assertChars(t, layout, map[string]string{
		"^":  "Backquote Space",
		"â":  "Backquote KeyA",
		"ê":  "KeyE+AG",
		"á":  "Equal KeyA",
		"´":  "",
		"x̂": "",
		"°":  "Backquote+S",
	})
}

func TestCharsKeepALiteralBesideItsDeadKey(t *testing.T) {
	layout, err := ParseLayout("test", []byte(`{
		"name": "Test", "template": "ansi",
		"keys": {"Backquote": ["`+"`"+`", "~", "`+"`"+`"], "KeyE": ["e", "E"], "Space": [" "]},
		"dead": {"Backquote": [2]},
		"compose": {"`+"`"+`": {" ": "`+"`"+`", "e": "è"}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	assertChars(t, layout, map[string]string{"`": "Backquote", "è": "Backquote+AG KeyE"})
}

func TestCharsTypeADeadKeyAfterADeadKey(t *testing.T) {
	layout, err := ParseLayout("test", []byte(`{
		"name": "Test", "template": "iso",
		"keys": {"Equal": ["´", "`+"`"+`"], "KeyA": ["a", "A"], "Space": [" "]},
		"dead": {"Equal": [0, 1]},
		"compose": {"´": {" ": "'", "´": "´", "a": "á"}, "`+"`"+`": {"´": "x", "a": "à"}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	assertChars(t, layout, map[string]string{"´": "Equal Equal", "'": "Equal Space", "x": "Equal+S Equal"})
}

func TestParseLayoutRejectsBadFiles(t *testing.T) {
	tests := map[string]string{
		"unknown template":          `{"name": "T", "template": "dvorak", "keys": {}}`,
		"missing name":              `{"template": "ansi", "keys": {}}`,
		"unknown key":               `{"name": "T", "template": "ansi", "keys": {"Numpad1": ["1"]}}`,
		"key not on template":       `{"name": "T", "template": "ansi", "keys": {"IntlBackslash": ["<"]}}`,
		"too many layers":           `{"name": "T", "template": "ansi", "keys": {"KeyA": ["a", "A", "b", "B", "c"]}}`,
		"legend of two chars":       `{"name": "T", "template": "ansi", "keys": {"KeyA": ["ab"]}}`,
		"dead layer without legend": `{"name": "T", "template": "ansi", "keys": {"KeyA": ["a"]}, "dead": {"KeyA": [1]}}`,
		"negative dead layer":       `{"name": "T", "template": "ansi", "keys": {"KeyA": ["a"]}, "dead": {"KeyA": [-1]}}`,
		"preferred key lacks char":  `{"name": "T", "template": "ansi", "keys": {"KeyA": ["a"]}, "prefer": {"b": "KeyA"}}`,
		"compose without dead":      `{"name": "T", "template": "ansi", "keys": {"KeyA": ["a"]}, "compose": {"^": {"a": "â"}}}`,
	}
	for name, data := range tests {
		if _, err := ParseLayout("test", []byte(data)); err == nil {
			t.Errorf("%s: ParseLayout returned no error", name)
		}
	}
}
