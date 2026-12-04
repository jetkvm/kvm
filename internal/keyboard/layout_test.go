package keyboard

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

const exportedLayouts = `{"de-DE":{
	"e":{"key":"KeyE"},
	"E":{"key":"KeyE","shift":true},
	"é":{"key":"KeyE","accentKey":{"key":"Equal"}},
	"È":{"key":"KeyE","shift":true,"accentKey":{"key":"Equal","shift":true}},
	"€":{"key":"KeyE","altRight":true},
	"^":{"key":"Backquote","deadKey":true},
	"\n":{"key":"Enter"}
}}`

func testLayout(t *testing.T) Layout {
	t.Helper()
	layouts, err := ParseLayouts([]byte(exportedLayouts))
	if err != nil {
		t.Fatal(err)
	}
	return layouts["de-DE"]
}

func TestTextSteps(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []MacroStep
	}{
		{
			name: "modifiers",
			text: "E€",
			want: []MacroStep{
				{Keys: []string{"KeyE"}, Modifiers: []string{"ShiftLeft"}, Delay: 20},
				{Keys: []string{"KeyE"}, Modifiers: []string{"AltRight"}, Delay: 20},
			},
		},
		{
			name: "accent key is pressed before the letter",
			text: "È",
			want: []MacroStep{
				{Keys: []string{"Equal"}, Modifiers: []string{"ShiftLeft"}, Delay: 20},
				{Keys: []string{"KeyE"}, Modifiers: []string{"ShiftLeft"}, Delay: 20},
			},
		},
		{
			name: "dead key is followed by a space",
			text: "^",
			want: []MacroStep{
				{Keys: []string{"Backquote"}, Delay: 20},
				{Keys: []string{"Space"}, Delay: 20},
			},
		},
		{
			name: "decomposed input finds the composed character",
			text: "é",
			want: []MacroStep{
				{Keys: []string{"Equal"}, Delay: 20},
				{Keys: []string{"KeyE"}, Delay: 20},
			},
		},
		{
			name: "windows line ending is one enter",
			text: "e\r\ne",
			want: []MacroStep{
				{Keys: []string{"KeyE"}, Delay: 20},
				{Keys: []string{"Enter"}, Delay: 20},
				{Keys: []string{"KeyE"}, Delay: 20},
			},
		},
	}

	layout := testLayout(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := layout.TextSteps(tt.text, 20)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTextStepsRefusesTextItCannotType(t *testing.T) {
	steps, err := testLayout(t).TextSteps("eßeß漢", 20)

	if want := `the keyboard layout cannot type "ß", "漢"`; err == nil || err.Error() != want {
		t.Errorf("got error %v, want %s", err, want)
	}
	if steps != nil {
		t.Errorf("got %d steps for text that cannot be typed in full", len(steps))
	}
}

func TestEveryExportedCharHasHIDCodes(t *testing.T) {
	data, err := os.ReadFile("../../static/keyboard-layouts.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("static/keyboard-layouts.json is not built")
	}
	if err != nil {
		t.Fatal(err)
	}
	layouts, err := ParseLayouts(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(layouts) == 0 {
		t.Fatal("the export has no layouts")
	}
	for name, layout := range layouts {
		for char := range layout {
			steps, err := layout.TextSteps(char, 20)
			if err != nil {
				t.Errorf("%s %q: %v", name, char, err)
				continue
			}
			if _, err := HIDSteps(steps); err != nil {
				t.Errorf("%s %q: %v", name, char, err)
			}
		}
	}
}
