package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/jetkvm/kvm/internal/keyboard"
)

type systemTable struct {
	Keys  map[string][]string          `json:"keys"`
	Dead  map[string][]int             `json:"dead"`
	Pairs map[string]map[string]string `json:"pairs"`
}

type systemDump struct {
	Source  string                 `json:"source"`
	Layouts map[string]systemTable `json:"layouts"`
}

var dumps sync.Map

func loadDump(tableDir string, sys system) (*systemDump, error) {
	path := filepath.Join(tableDir, sys.table)
	if dump, ok := dumps.Load(path); ok {
		return dump.(*systemDump), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var dump systemDump
	if err := json.Unmarshal(data, &dump); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	dumps.Store(path, &dump)
	return &dump, nil
}

func tableSection[V any](name string, entries map[string]V) string {
	if len(entries) == 0 {
		return fmt.Sprintf("      %s: {}", jsonString(name))
	}
	lines := make([]string, 0, len(entries))
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		lines = append(lines, fmt.Sprintf("        %s: %s", jsonString(key), jsonString(entries[key])))
	}
	return fmt.Sprintf("      %s: {\n%s\n      }", jsonString(name), strings.Join(lines, ",\n"))
}

func formatDump(dump *systemDump) []byte {
	layouts := make([]string, 0, len(dump.Layouts))
	for _, id := range slices.Sorted(maps.Keys(dump.Layouts)) {
		table := dump.Layouts[id]
		sections := []string{
			tableSection("keys", table.Keys),
			tableSection("dead", table.Dead),
			tableSection("pairs", table.Pairs),
		}
		layouts = append(layouts, fmt.Sprintf("    %s: {\n%s\n    }", jsonString(id), strings.Join(sections, ",\n")))
	}
	return []byte(fmt.Sprintf("{\n  \"source\": %s,\n  \"layouts\": {\n%s\n  }\n}\n",
		jsonString(dump.Source), strings.Join(layouts, ",\n")))
}

func strokeName(key string, layer int) string {
	return fmt.Sprintf("%s|%d", key, layer)
}

func strokeLayer(stroke keyboard.Stroke) int {
	layer := keyboard.LayerNormal
	if slices.Contains(stroke.Modifiers, "ShiftLeft") {
		layer |= keyboard.LayerShift
	}
	if slices.Contains(stroke.Modifiers, "AltRight") {
		layer |= keyboard.LayerAltGr
	}
	return layer
}

func (t systemTable) dead(key string, layer int) bool {
	return slices.Contains(t.Dead[key], layer)
}

func convertSystem(src source, sys system, dump *systemDump) (*keyboard.LayoutFile, error) {
	id := sys.id(src)
	table, ok := dump.Layouts[id]
	if !ok {
		return nil, fmt.Errorf("%s has no layout %q", sys.table, id)
	}
	excluded := keyboard.TemplateExcludedKeys[src.template]
	file := &keyboard.LayoutFile{
		Name:     src.name,
		Source:   sys.source(dump.Source, id),
		Template: src.template,
		Keys:     map[string][]string{},
		Dead:     map[string][]int{},
		Compose:  map[string]map[string]string{},
		Prefer:   map[string]string{},
	}
	for _, key := range keyboard.LayoutKeys {
		legends, ok := table.Keys[key]
		if !ok || slices.Contains(excluded, key) {
			continue
		}
		legends = slices.Clone(legends)
		for layer := keyboard.LayerAltGr; layer < len(legends); layer++ {
			lower := layer - keyboard.LayerAltGr
			if legends[layer] == legends[lower] && !table.dead(key, layer) && !table.dead(key, lower) {
				legends[layer] = ""
			}
		}
		for layer, legend := range legends {
			if legend != "" && table.dead(key, layer) {
				file.Dead[key] = append(file.Dead[key], layer)
			}
		}
		for len(legends) > 0 && legends[len(legends)-1] == "" {
			legends = legends[:len(legends)-1]
		}
		if len(legends) > 0 {
			file.Keys[key] = legends
		}
	}
	for char, key := range src.prefer {
		if slices.Contains(file.Keys[key], char) {
			file.Prefer[char] = key
		}
	}

	singles, err := keyboard.ParseLayout(src.id, format(file))
	if err != nil {
		return nil, err
	}
	followUps := map[string]string{}
	for char, strokes := range singles.Chars {
		if len(strokes) == 1 {
			followUps[char] = strokeName(strokes[0].Key, strokeLayer(strokes[0]))
		}
	}
	for layer := range keyboard.LayerShiftAltGr + 1 {
		for _, key := range keyboard.TypingOrder {
			legends := file.Keys[key]
			if !table.dead(key, layer) || layer >= len(legends) || legends[layer] == "" {
				continue
			}
			if _, ok := followUps[legends[layer]]; !ok {
				followUps[legends[layer]] = strokeName(key, layer)
			}
		}
	}
	for layer := range keyboard.LayerShiftAltGr + 1 {
		for _, key := range keyboard.TypingOrder {
			legends := file.Keys[key]
			if !table.dead(key, layer) || layer >= len(legends) || legends[layer] == "" {
				continue
			}
			legend := legends[layer]
			if _, done := file.Compose[legend]; done {
				continue
			}
			pairs := table.Pairs[strokeName(key, layer)]
			compose := map[string]string{}
			for char, stroke := range followUps {
				if result, ok := pairs[stroke]; ok {
					compose[char] = result
				}
			}
			file.Compose[legend] = compose
		}
	}
	return file, nil
}

func systemFile(tableDir string, sys system, src source, windowsData []byte) ([]byte, error) {
	if sys.id(src) == "" {
		return nil, nil
	}
	dump, err := loadDump(tableDir, sys)
	if err != nil {
		return nil, err
	}
	file, err := convertSystem(src, sys, dump)
	if err != nil {
		return nil, err
	}
	data := format(file)
	layout, err := keyboard.ParseLayout(src.id, data)
	if err != nil {
		return nil, err
	}
	windows, err := keyboard.ParseLayout(src.id, windowsData)
	if err != nil {
		return nil, err
	}
	if reflect.DeepEqual(layout.Keys, windows.Keys) && reflect.DeepEqual(layout.Dead, windows.Dead) &&
		reflect.DeepEqual(layout.Chars, windows.Chars) {
		return nil, nil
	}
	return data, nil
}
