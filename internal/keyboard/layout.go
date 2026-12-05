package keyboard

import (
	"encoding/json"
	"fmt"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type KeyInfo struct {
	Key      string `json:"key"`
	Shift    bool   `json:"shift,omitempty"`
	AltRight bool   `json:"altRight,omitempty"`
}

type KeyCombo struct {
	KeyInfo
	DeadKey   bool     `json:"deadKey,omitempty"`
	AccentKey *KeyInfo `json:"accentKey,omitempty"`
}

type Layout map[string]KeyCombo

func ParseLayouts(data []byte) (map[string]Layout, error) {
	var layouts map[string]Layout
	if err := json.Unmarshal(data, &layouts); err != nil {
		return nil, fmt.Errorf("failed to parse keyboard layouts: %w", err)
	}
	return layouts, nil
}

func (k KeyInfo) step(delay int) MacroStep {
	step := MacroStep{Keys: []string{k.Key}, Delay: delay}
	if k.Shift {
		step.Modifiers = append(step.Modifiers, "ShiftLeft")
	}
	if k.AltRight {
		step.Modifiers = append(step.Modifiers, "AltRight")
	}
	return step
}

func (l Layout) TextSteps(text string, delay int) ([]MacroStep, error) {
	text = norm.NFC.String(strings.ReplaceAll(text, "\r\n", "\n"))

	var steps []MacroStep
	var unsupported []string
	seen := map[string]bool{}

	for _, r := range text {
		char := string(r)
		combo, ok := l[char]
		if !ok || combo.Key == "" {
			if !seen[char] {
				seen[char] = true
				unsupported = append(unsupported, fmt.Sprintf("%q", char))
			}
			continue
		}
		if combo.AccentKey != nil {
			steps = append(steps, combo.AccentKey.step(delay))
		}
		steps = append(steps, combo.step(delay))
		if combo.DeadKey {
			steps = append(steps, MacroStep{Keys: []string{"Space"}, Delay: delay})
		}
	}

	if len(unsupported) > 0 {
		return nil, fmt.Errorf("the keyboard layout cannot type %s", strings.Join(unsupported, ", "))
	}
	return steps, nil
}
