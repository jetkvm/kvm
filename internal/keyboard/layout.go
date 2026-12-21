package keyboard

import (
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

//go:embed layouts
var layoutFiles embed.FS

const (
	SystemWindows = "windows"
	SystemLinux   = "linux"
	SystemMacOS   = "macos"
)

var Systems = []string{SystemWindows, SystemLinux, SystemMacOS}

var systemDirs = map[string]string{
	SystemWindows: "layouts",
	SystemLinux:   "layouts/linux",
	SystemMacOS:   "layouts/macos",
}

const (
	LayerNormal = iota
	LayerShift
	LayerAltGr
	LayerShiftAltGr
	layerCount
)

var LayoutKeys = []string{
	"Backquote", "Digit1", "Digit2", "Digit3", "Digit4", "Digit5", "Digit6", "Digit7", "Digit8", "Digit9", "Digit0", "Minus", "Equal", "Yen",
	"KeyQ", "KeyW", "KeyE", "KeyR", "KeyT", "KeyY", "KeyU", "KeyI", "KeyO", "KeyP", "BracketLeft", "BracketRight", "Backslash",
	"KeyA", "KeyS", "KeyD", "KeyF", "KeyG", "KeyH", "KeyJ", "KeyK", "KeyL", "Semicolon", "Quote",
	"IntlBackslash", "KeyZ", "KeyX", "KeyC", "KeyV", "KeyB", "KeyN", "KeyM", "Comma", "Period", "Slash", "KeyRO",
	"Space",
}

var TypingOrder = func() []string {
	isLetter := func(key string) bool { return len(key) == 4 && strings.HasPrefix(key, "Key") }
	order := slices.Clone(LayoutKeys)
	slices.SortStableFunc(order, func(a, b string) int {
		switch {
		case isLetter(a) && !isLetter(b):
			return -1
		case !isLetter(a) && isLetter(b):
			return 1
		}
		return 0
	})
	return order
}()

var TemplateExcludedKeys = map[string][]string{
	"ansi": {"IntlBackslash", "Yen", "KeyRO"},
	"iso":  {"Yen", "KeyRO"},
	"jis":  {"IntlBackslash"},
}

var layerModifiers = [layerCount][]string{
	LayerNormal:     nil,
	LayerShift:      {"ShiftLeft"},
	LayerAltGr:      {"AltRight"},
	LayerShiftAltGr: {"ShiftLeft", "AltRight"},
}

type LayoutFile struct {
	Name     string                       `json:"name"`
	Source   string                       `json:"source"`
	Template string                       `json:"template"`
	Keys     map[string][]string          `json:"keys"`
	Dead     map[string][]int             `json:"dead,omitempty"`
	Compose  map[string]map[string]string `json:"compose,omitempty"`
	Prefer   map[string]string            `json:"prefer,omitempty"`
}

type Stroke struct {
	Key       string   `json:"key"`
	Modifiers []string `json:"modifiers,omitempty"`
}

type Layout struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Template string              `json:"template"`
	Keys     map[string][]string `json:"keys"`
	Dead     map[string][]int    `json:"dead,omitempty"`
	Chars    map[string][]Stroke `json:"chars"`
}

type LayoutInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var loadLayouts = sync.OnceValues(func() (map[string]map[string]*Layout, error) {
	systems := make(map[string]map[string]*Layout, len(Systems))
	for _, system := range Systems {
		entries, err := layoutFiles.ReadDir(systemDirs[system])
		if err != nil {
			return nil, err
		}
		layouts := map[string]*Layout{}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			data, err := layoutFiles.ReadFile(path.Join(systemDirs[system], entry.Name()))
			if err != nil {
				return nil, err
			}
			id := strings.TrimSuffix(entry.Name(), ".json")
			layout, err := ParseLayout(id, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", system, err)
			}
			layouts[id] = layout
		}
		systems[system] = layouts
	}
	for system, layouts := range systems {
		for id := range layouts {
			if _, ok := systems[SystemWindows][id]; !ok {
				return nil, fmt.Errorf("%s layout %s has no Windows layout", system, id)
			}
		}
	}
	return systems, nil
})

func Layouts() ([]LayoutInfo, error) {
	systems, err := loadLayouts()
	if err != nil {
		return nil, err
	}
	infos := make([]LayoutInfo, 0, len(systems[SystemWindows]))
	for _, layout := range systems[SystemWindows] {
		infos = append(infos, LayoutInfo{ID: layout.ID, Name: layout.Name})
	}
	slices.SortFunc(infos, func(a, b LayoutInfo) int { return strings.Compare(a.ID, b.ID) })
	return infos, nil
}

func GetLayout(id, system string) (*Layout, error) {
	systems, err := loadLayouts()
	if err != nil {
		return nil, err
	}
	layouts, ok := systems[system]
	if !ok {
		return nil, fmt.Errorf("unknown target system %q", system)
	}
	if layout, ok := layouts[id]; ok {
		return layout, nil
	}
	layout, ok := systems[SystemWindows][id]
	if !ok {
		return nil, fmt.Errorf("unknown keyboard layout %q", id)
	}
	return layout, nil
}

func ParseLayout(id string, data []byte) (*Layout, error) {
	var file LayoutFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("layout %s: %w", id, err)
	}
	if err := file.validate(); err != nil {
		return nil, fmt.Errorf("layout %s: %w", id, err)
	}
	return &Layout{
		ID:       id,
		Name:     file.Name,
		Template: file.Template,
		Keys:     file.Keys,
		Dead:     file.Dead,
		Chars:    file.chars(),
	}, nil
}

func (f *LayoutFile) validate() error {
	excluded, ok := TemplateExcludedKeys[f.Template]
	if !ok {
		return fmt.Errorf("unknown template %q", f.Template)
	}
	if f.Name == "" {
		return fmt.Errorf("missing name")
	}
	for key, legends := range f.Keys {
		if !slices.Contains(LayoutKeys, key) || slices.Contains(excluded, key) {
			return fmt.Errorf("key %s is not on the %s template", key, f.Template)
		}
		if len(legends) > layerCount {
			return fmt.Errorf("key %s has %d layers", key, len(legends))
		}
		for _, legend := range legends {
			if utf8.RuneCountInString(legend) > 1 {
				return fmt.Errorf("key %s has legend %q with more than one character", key, legend)
			}
		}
	}
	for key, layers := range f.Dead {
		for _, layer := range layers {
			if legend, _ := f.legend(key, layer); legend == "" {
				return fmt.Errorf("dead layer %d of key %s has no legend", layer, key)
			}
		}
	}
	for char, key := range f.Prefer {
		if !slices.Contains(f.Keys[key], char) {
			return fmt.Errorf("preferred key %s has no %q", key, char)
		}
	}
	for dead := range f.Compose {
		if !f.isDeadLegend(dead) {
			return fmt.Errorf("compose table for %q has no dead key", dead)
		}
	}
	return nil
}

func (f *LayoutFile) isDeadLegend(legend string) bool {
	for key, layers := range f.Dead {
		for _, layer := range layers {
			if dead, _ := f.legend(key, layer); dead == legend {
				return true
			}
		}
	}
	return false
}

func (f *LayoutFile) legend(key string, layer int) (string, bool) {
	legends := f.Keys[key]
	if layer < 0 || layer >= len(legends) || legends[layer] == "" {
		return "", false
	}
	return legends[layer], slices.Contains(f.Dead[key], layer)
}

func (f *LayoutFile) chars() map[string][]Stroke {
	chars := map[string][]Stroke{
		"\n": {{Key: "Enter"}},
		"\t": {{Key: "Tab"}},
		"\b": {{Key: "Backspace"}},
	}
	type deadStroke struct {
		legend string
		stroke Stroke
	}
	var deadStrokes []deadStroke

	for layer := range layerCount {
		for _, key := range TypingOrder {
			legend, dead := f.legend(key, layer)
			if legend == "" {
				continue
			}
			stroke := Stroke{Key: key, Modifiers: layerModifiers[layer]}
			if dead {
				deadStrokes = append(deadStrokes, deadStroke{legend, stroke})
				continue
			}
			if preferred, ok := f.Prefer[legend]; ok && preferred != key {
				continue
			}
			if _, ok := chars[legend]; !ok {
				chars[legend] = []Stroke{stroke}
			}
		}
	}

	singles := maps.Clone(chars)
	firstDead := map[string]Stroke{}
	for _, dead := range deadStrokes {
		if _, ok := firstDead[dead.legend]; !ok {
			firstDead[dead.legend] = dead.stroke
		}
	}
	for _, dead := range deadStrokes {
		table := f.Compose[dead.legend]
		for _, base := range slices.Sorted(maps.Keys(table)) {
			result := table[base]
			if _, ok := chars[result]; ok {
				continue
			}
			if single, ok := singles[base]; ok {
				chars[result] = []Stroke{dead.stroke, single[0]}
			} else if second, ok := firstDead[base]; ok {
				chars[result] = []Stroke{dead.stroke, second}
			}
		}
	}
	return chars
}

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func normalizeText(text string) string {
	return norm.NFC.String(lineBreaks.Replace(text))
}

func (l *Layout) Missing(text string) []string {
	var missing []string
	for _, char := range normalizeText(text) {
		if _, ok := l.Chars[string(char)]; !ok && !slices.Contains(missing, string(char)) {
			missing = append(missing, string(char))
		}
	}
	return missing
}

func (l *Layout) DeadStroke(legend string) (Stroke, bool) {
	for layer := range layerCount {
		for _, key := range TypingOrder {
			legends := l.Keys[key]
			if layer < len(legends) && legends[layer] == legend && slices.Contains(l.Dead[key], layer) {
				return Stroke{Key: key, Modifiers: layerModifiers[layer]}, true
			}
		}
	}
	return Stroke{}, false
}
