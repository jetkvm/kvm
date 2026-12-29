package kvm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/usbgadget"
)

const (
	mcpSettleDelay    = 120 * time.Millisecond
	mcpSettleInterval = 80 * time.Millisecond
	mcpSettleTimeout  = 1200 * time.Millisecond
	mcpTypeDelayMs    = 20
	mcpMaxScroll      = 30
	mcpMaxKeyRepeat   = 50
	mcpMaxTypeText    = 2000
	mcpActionTextMax  = 40

	mcpInstructions = "This server operates the computer that is connected to a JetKVM, through its screen, keyboard and mouse. " +
		"Start with the screenshot tool. All coordinates are pixels in the screenshot image. " +
		"Each action returns a new screenshot. A person can watch the screen, and can take control of the keyboard and mouse at any time. " +
		"When OS Services reads the screen, a result with a screenshot also lists the windows and the controls of the focused window, one per line with x,y and widthxheight in screenshot pixels. " +
		"* marks the focused window, and indentation shows nesting. " +
		"For exact text, use copy_text, paste_text and terminal; they need OS Services on the connected computer."
)

var mcpProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

type mcpRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type mcpContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type mcpResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

type mcpArgs map[string]any

type mcpTool struct {
	Name        string
	Description string
	Role        APIRole
	Input       bool
	Properties  map[string]any
	Required    []string
	Run         func(token *APIToken, args mcpArgs) (*mcpResult, error)
}

func (a mcpArgs) number(name string) (int, error) {
	value, ok := a[name].(float64)
	if !ok {
		return 0, fmt.Errorf("%s must be a number", name)
	}
	return int(value), nil
}

func (a mcpArgs) numberOr(name string, fallback int) (int, error) {
	if _, ok := a[name]; !ok {
		return fallback, nil
	}
	return a.number(name)
}

func (a mcpArgs) text(name, fallback string) string {
	if value, ok := a[name].(string); ok && value != "" {
		return value
	}
	return fallback
}

func mcpText(text string) *mcpResult {
	return &mcpResult{Content: []mcpContent{{Type: "text", Text: text}}}
}

// mcpImage is a screenshot with a text, and the screen elements when there
// are any.
func mcpImage(snapshot *native.Snapshot, text, elements string) *mcpResult {
	result := &mcpResult{Content: []mcpContent{
		{Type: "text", Text: text},
		{Type: "image", Data: base64.StdEncoding.EncodeToString(snapshot.JPEG), MimeType: "image/jpeg"},
	}}
	if elements != "" {
		result.Content = append(result.Content, mcpContent{Type: "text", Text: elements})
	}
	return result
}

type mcpPoint struct {
	hidX, hidY       int
	screenX, screenY int
	pointer          *APIPointer
}

func (s *screenView) point(args mcpArgs, xName, yName string) (mcpPoint, error) {
	x, err := args.number(xName)
	if err != nil {
		return mcpPoint{}, err
	}
	y, err := args.number(yName)
	if err != nil {
		return mcpPoint{}, err
	}
	if x < 0 || y < 0 || x >= s.viewW || y >= s.viewH {
		return mcpPoint{}, fmt.Errorf("the point %d,%d is outside the %dx%d screenshot", x, y, s.viewW, s.viewH)
	}
	return mcpPoint{
		hidX:    (2*x + 1) * apiAbsMouseMax / (2 * s.viewW),
		hidY:    (2*y + 1) * apiAbsMouseMax / (2 * s.viewH),
		screenX: (2*x + 1) * s.sourceW / (2 * s.viewW),
		screenY: (2*y + 1) * s.sourceH / (2 * s.viewH),
		pointer: &APIPointer{X: (float64(x) + 0.5) / float64(s.viewW), Y: (float64(y) + 0.5) / float64(s.viewH)},
	}, nil
}

func mcpSettledScreenshot() (*native.Snapshot, error) {
	if osServicesOwnsVideo() {
		// The sender waits for a still picture itself, from the request on.
		return osServicesScreenshot(native.SnapshotOptions{}, mcpSettleDelay+mcpSettleTimeout)
	}
	time.Sleep(mcpSettleDelay)
	probe := native.SnapshotOptions{FingerprintOnly: true}
	deadline := time.Now().Add(mcpSettleTimeout)
	var last uint64
	for seen := false; ; seen = true {
		snapshot, err := captureScreenshot(probe)
		if err != nil {
			return nil, err
		}
		if (seen && snapshot.Fingerprint == last) || time.Now().After(deadline) {
			break
		}
		last = snapshot.Fingerprint
		time.Sleep(mcpSettleInterval)
	}
	return captureScreenshot(native.SnapshotOptions{})
}

func mcpAfterAction(done string) (*mcpResult, error) {
	snapshot, err := mcpSettledScreenshot()
	if err != nil {
		return mcpText(fmt.Sprintf("%s No screenshot: %s.", done, err)), nil
	}
	return mcpImage(snapshot, done, osServicesElements(snapshot.Width, snapshot.Height, [4]int{}, !snapshot.OSServices)), nil
}

var mcpButtons = map[string]uint8{"left": 1, "right": 2, "middle": 4}

func mcpButtonMissing(name string) error {
	switch t := config.UsbPointerType; {
	case t == usbgadget.PointerTouch && name != "left":
		return fmt.Errorf("the JetKVM is a touch screen to the computer, which has no %s button", name)
	case t == usbgadget.PointerPen && name == "middle":
		return errors.New("the JetKVM is a pen tablet to the computer, which has no middle button")
	}
	return nil
}

func mcpWheelMissing() error {
	switch t := config.UsbPointerType; {
	case t == usbgadget.PointerTouch:
		return errors.New("the JetKVM is a touch screen to the computer, which has no wheel. Use drag to swipe")
	case t == usbgadget.PointerPen && !config.UsbDevices.RelativeMouse:
		return errors.New("the JetKVM is a pen tablet to the computer, which has no wheel. Use drag to swipe")
	}
	return nil
}

func mcpClick(token *APIToken, args mcpArgs) (*mcpResult, error) {
	screen, err := currentScreenView()
	if err != nil {
		return nil, err
	}
	at, err := screen.point(args, "x", "y")
	if err != nil {
		return nil, err
	}
	name := args.text("button", "left")
	button, ok := mcpButtons[name]
	if !ok {
		return nil, errors.New("button must be left, right or middle")
	}
	count, err := args.numberOr("count", 1)
	if err != nil || count < 1 || count > 3 {
		return nil, errors.New("count must be 1, 2 or 3")
	}
	if err := mcpButtonMissing(name); err != nil {
		return nil, err
	}
	verb := map[string]string{"left": "Clicked", "right": "Right-clicked", "middle": "Middle-clicked"}[name]
	if count > 1 {
		verb = fmt.Sprintf("%s %d times", verb, count)
	}
	reportAPIActivity(token, fmt.Sprintf("%s at %d, %d", verb, at.screenX, at.screenY), at.pointer, true)

	if err := mcpPointer(token, at.hidX, at.hidY, 0); err != nil {
		return nil, err
	}
	time.Sleep(30 * time.Millisecond)
	for i := range count {
		if i > 0 {
			time.Sleep(70 * time.Millisecond)
		}
		if apiErr := apiInputError(token); apiErr != nil {
			return nil, apiErr
		}
		pressErr := rpcAbsMouseReport(at.hidX, at.hidY, button)
		if pressErr == nil {
			time.Sleep(40 * time.Millisecond)
		}
		if err := errors.Join(pressErr, rpcAbsMouseReport(at.hidX, at.hidY, 0)); err != nil {
			return nil, err
		}
	}
	return mcpAfterAction(fmt.Sprintf("Clicked the %s button %d time(s) at %v,%v.", name, count, args["x"], args["y"]))
}

func mcpMove(token *APIToken, args mcpArgs) (*mcpResult, error) {
	screen, err := currentScreenView()
	if err != nil {
		return nil, err
	}
	at, err := screen.point(args, "x", "y")
	if err != nil {
		return nil, err
	}
	reportAPIActivity(token, fmt.Sprintf("Moved the pointer to %d, %d", at.screenX, at.screenY), at.pointer, false)
	if err := mcpPointer(token, at.hidX, at.hidY, 0); err != nil {
		return nil, err
	}
	return mcpAfterAction(fmt.Sprintf("Moved the pointer to %v,%v.", args["x"], args["y"]))
}

func mcpDrag(token *APIToken, args mcpArgs) (*mcpResult, error) {
	screen, err := currentScreenView()
	if err != nil {
		return nil, err
	}
	from, err := screen.point(args, "from_x", "from_y")
	if err != nil {
		return nil, err
	}
	to, err := screen.point(args, "to_x", "to_y")
	if err != nil {
		return nil, err
	}
	reportAPIActivity(token, fmt.Sprintf("Dragged from %d, %d", from.screenX, from.screenY), from.pointer, true)
	const steps = 12
	if err := mcpPointer(token, from.hidX, from.hidY, 0); err != nil {
		return nil, err
	}
	time.Sleep(40 * time.Millisecond)
	x, y := from.hidX, from.hidY
	for i := 0; i <= steps; i++ {
		if apiErr := apiInputError(token); apiErr != nil {
			if i > 0 {
				_ = rpcAbsMouseReport(x, y, 0)
			}
			return nil, apiErr
		}
		x, y = from.hidX+(to.hidX-from.hidX)*i/steps, from.hidY+(to.hidY-from.hidY)*i/steps
		if err := rpcAbsMouseReport(x, y, 1); err != nil {
			_ = rpcAbsMouseReport(x, y, 0)
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := rpcAbsMouseReport(to.hidX, to.hidY, 0); err != nil {
		return nil, err
	}
	reportAPIDrag(token, fmt.Sprintf("Dragged to %d, %d", to.screenX, to.screenY), from.pointer, to.pointer)
	return mcpAfterAction(fmt.Sprintf("Dragged from %v,%v to %v,%v.", args["from_x"], args["from_y"], args["to_x"], args["to_y"]))
}

func mcpScroll(token *APIToken, args mcpArgs) (*mcpResult, error) {
	screen, err := currentScreenView()
	if err != nil {
		return nil, err
	}
	at, err := screen.point(args, "x", "y")
	if err != nil {
		return nil, err
	}
	amount, err := args.numberOr("amount", 3)
	if err != nil || amount < 1 || amount > mcpMaxScroll {
		return nil, fmt.Errorf("amount must be 1 to %d", mcpMaxScroll)
	}
	var wheelY, wheelX int8
	direction := args.text("direction", "")
	switch direction {
	case "down":
		wheelY = -1
	case "up":
		wheelY = 1
	case "right":
		wheelX = 1
	case "left":
		wheelX = -1
	default:
		return nil, errors.New("direction must be up, down, left or right")
	}
	if err := mcpWheelMissing(); err != nil {
		return nil, err
	}
	reportAPIActivity(token, "Scrolled "+direction, at.pointer, false)
	if err := mcpPointer(token, at.hidX, at.hidY, 0); err != nil {
		return nil, err
	}
	time.Sleep(30 * time.Millisecond)
	for range amount {
		if apiErr := apiInputError(token); apiErr != nil {
			return nil, apiErr
		}
		if err := rpcWheelReport(wheelY, wheelX); err != nil {
			return nil, err
		}
		time.Sleep(15 * time.Millisecond)
	}
	return mcpAfterAction(fmt.Sprintf("Turned the wheel %s %d step(s) at %v,%v. If the content moved the wrong way or did not move, the computer has natural scrolling: use the opposite direction.", direction, amount, args["x"], args["y"]))
}

func mcpRunKeys(token *APIToken, steps []keyboard.MacroStep) error {
	hidSteps, err := keyboard.HIDSteps(steps)
	if err != nil {
		return err
	}
	return executeTokenKeyboardMacro(token, hidSteps)
}

func mcpPointer(token *APIToken, x, y int, buttons uint8) error {
	if apiErr := apiInputError(token); apiErr != nil {
		return apiErr
	}
	if !config.UsbDevices.AbsoluteMouse {
		return errors.New("the pointer needs the absolute mouse, and it is off. A person can turn it on in the USB device settings of the JetKVM")
	}
	return rpcAbsMouseReport(x, y, buttons)
}

func mcpTypeText(token *APIToken, args mcpArgs) (*mcpResult, error) {
	text := args.text("text", "")
	if text == "" {
		return nil, errors.New("text must not be empty")
	}
	if utf8.RuneCountInString(text) > mcpMaxTypeText {
		return nil, fmt.Errorf("text must have at most %d characters. Send the rest in a second call", mcpMaxTypeText)
	}
	system := keyboardTargetSystem()
	name := fmt.Sprintf("%s layout for %s", config.KeyboardLayout, system)
	layout, err := keyboard.GetLayout(config.KeyboardLayout, system)
	if err != nil {
		return nil, err
	}
	if missing := layout.Missing(text); len(missing) > 0 {
		quoted := make([]string, len(missing))
		for i, char := range missing {
			quoted[i] = strconv.Quote(char)
		}
		return nil, fmt.Errorf("the keyboard layout cannot type %s (JetKVM keyboard: %s)", strings.Join(quoted, ", "), name)
	}
	reportAPIActivity(token, fmt.Sprintf("Typed \u201c%s\u201d", mcpActionText(text)), nil, false)
	if err := executeTokenKeyboardMacro(token, layout.TextSteps(text, 0, mcpTypeDelayMs)); err != nil {
		return nil, err
	}
	return mcpAfterAction(fmt.Sprintf("Typed %d character(s) with the %s.", len([]rune(text)), name))
}

func mcpActionText(text string) string {
	shown := []rune(strings.ReplaceAll(text, "\n", "\u21b5"))
	if len(shown) > mcpActionTextMax {
		shown = append(shown[:mcpActionTextMax], '\u2026')
	}
	return string(shown)
}

func mcpClipboardError(err error, instead string) error {
	switch {
	case errors.Is(err, errClipboardUnavailable):
		return fmt.Errorf("the clipboard needs OS Services on the connected computer, and it is not connected. %s", instead)
	case errors.Is(err, errClipboardDisabled):
		return fmt.Errorf("clipboard sharing is turned off in the OS Services settings of the JetKVM. %s", instead)
	}
	return fmt.Errorf("%w. %s", err, instead)
}

func mcpCopyText(token *APIToken, _ mcpArgs) (*mcpResult, error) {
	const instead = "Read the text from a screenshot."
	clipboard, err := rpcGuestClipboardGet()
	if err != nil {
		return nil, mcpClipboardError(err, instead)
	}
	reportAPIActivity(token, "Read the clipboard", nil, false)
	switch clipboard.Status {
	case osservices.ClipboardOK.String():
		result := mcpText(clipboard.Text)
		if clipboard.Truncated {
			result.Content = append(result.Content, mcpContent{Type: "text", Text: "The clipboard has more text than one call returns. This is the first part."})
		}
		return result, nil
	case osservices.ClipboardEmpty.String():
		return mcpText("The clipboard has no text. Select the text and press the copy shortcut, then call copy_text again."), nil
	}
	return nil, fmt.Errorf("the connected computer did not give its clipboard (%s). %s", clipboard.Status, instead)
}

func mcpPasteText(token *APIToken, args mcpArgs) (*mcpResult, error) {
	const instead = "Use type_text."
	text := args.text("text", "")
	if text == "" {
		return nil, errors.New("text must not be empty")
	}
	clipboard, err := rpcGuestClipboardSet(text)
	if err != nil {
		return nil, mcpClipboardError(err, instead)
	}
	if clipboard.Status != osservices.ClipboardOK.String() {
		return nil, fmt.Errorf("the connected computer did not take the clipboard text (%s). %s", clipboard.Status, instead)
	}
	reportAPIActivity(token, fmt.Sprintf("Pasted \u201c%s\u201d", mcpActionText(text)), nil, false)
	keys := "ctrl+v"
	switch osServicesClipboardOS() {
	case osservices.OSMacOS:
		keys = "meta+v"
	case osservices.OSUnknown:
		return mcpText("The text is on the clipboard. Press the paste shortcut of the connected computer with press_key."), nil
	}
	step, err := mcpKeyStep(keys)
	if err != nil {
		return nil, err
	}
	if err := mcpRunKeys(token, []keyboard.MacroStep{step}); err != nil {
		return nil, fmt.Errorf("%w The text is on the clipboard of the connected computer, and %s was not pressed", err, keys)
	}
	return mcpAfterAction(fmt.Sprintf("Pasted %d character(s) with %s. If the text is not in the screenshot, the program has a different paste shortcut, for example ctrl+shift+v in a terminal. The text is still on the clipboard.", utf8.RuneCountInString(text), keys))
}

var mcpModifierNames = map[string]string{
	"ctrl": "ControlLeft", "control": "ControlLeft", "shift": "ShiftLeft", "alt": "AltLeft", "option": "AltLeft",
	"altgr": "AltRight", "meta": "MetaLeft", "cmd": "MetaLeft", "command": "MetaLeft", "win": "MetaLeft", "super": "MetaLeft",
}

var mcpKeyNames = map[string]string{
	"enter": "Enter", "return": "Enter", "esc": "Escape", "escape": "Escape", "tab": "Tab", "space": "Space",
	"backspace": "Backspace", "delete": "Delete", "del": "Delete", "insert": "Insert", "home": "Home", "end": "End",
	"pageup": "PageUp", "pagedown": "PageDown", "up": "ArrowUp", "down": "ArrowDown", "left": "ArrowLeft",
	"right": "ArrowRight", "capslock": "CapsLock", "printscreen": "PrintScreen", "menu": "ContextMenu",
	"-": "Minus", "=": "Equal", "[": "BracketLeft", "]": "BracketRight", "\\": "Backslash", ";": "Semicolon",
	"'": "Quote", ",": "Comma", ".": "Period", "/": "Slash", "`": "Backquote",
}

func mcpLayoutKey(layout *keyboard.Layout, char string) string {
	if layout == nil {
		return ""
	}
	strokes := layout.Chars[char]
	if len(strokes) != 1 || len(strokes[0].Modifiers) > 0 {
		return ""
	}
	return strokes[0].Key
}

func mcpKeyStep(combo string) (keyboard.MacroStep, error) {
	step := keyboard.MacroStep{Delay: 50}
	// Without a layout, the keys keep their US positions.
	layout, _ := currentKeyboardLayout()
	for _, part := range strings.Split(combo, "+") {
		part = strings.TrimSpace(part)
		if part == "" {
			return step, errors.New("keys must name a key, for example enter or ctrl+c")
		}
		lower := strings.ToLower(part)
		if modifier, ok := mcpModifierNames[lower]; ok {
			step.Modifiers = append(step.Modifiers, modifier)
			continue
		}
		key := part
		runes := []rune(lower)
		layoutKey := mcpLayoutKey(layout, lower)
		switch {
		case layoutKey != "":
			key = layoutKey
		case mcpKeyNames[lower] != "":
			key = mcpKeyNames[lower]
		case len(runes) == 1 && runes[0] >= 'a' && runes[0] <= 'z':
			key = "Key" + strings.ToUpper(lower)
		case len(runes) == 1 && unicode.IsDigit(runes[0]):
			key = "Digit" + lower
		case len(runes) >= 2 && runes[0] == 'f' && strings.TrimLeft(lower[1:], "0123456789") == "":
			key = "F" + lower[1:]
		}
		step.Keys = append(step.Keys, key)
	}
	return step, nil
}

func mcpPressKey(token *APIToken, args mcpArgs) (*mcpResult, error) {
	combo := args.text("keys", "")
	step, err := mcpKeyStep(combo)
	if err != nil {
		return nil, err
	}
	repeat, err := args.numberOr("repeat", 1)
	if err != nil || repeat < 1 || repeat > mcpMaxKeyRepeat {
		return nil, fmt.Errorf("repeat must be 1 to %d", mcpMaxKeyRepeat)
	}
	pressed := "Pressed " + combo
	if repeat > 1 {
		pressed = fmt.Sprintf("%s %d times", pressed, repeat)
	}
	reportAPIActivity(token, pressed, nil, false)
	if err := mcpRunKeys(token, slices.Repeat([]keyboard.MacroStep{step}, repeat)); err != nil {
		return nil, err
	}
	return mcpAfterAction(fmt.Sprintf("Pressed %s %d time(s).", combo, repeat))
}

var mcpExtensionNames = map[string]string{
	"":               "none",
	"atx-power":      "ATX Power Control",
	"dc-power":       "DC Power Control",
	"serial-console": "Serial Console",
}

func mcpExtensionName(extension string) string {
	if name, ok := mcpExtensionNames[extension]; ok {
		return name
	}
	return extension
}

var mcpPowerActions = map[string]struct {
	extension string
	activity  string
	run       func() error
}{
	"press_power": {"atx-power", "Pressed the power button", func() error { return rpcSetATXPowerAction("power-short") }},
	"hold_power":  {"atx-power", "Held the power button", func() error { return rpcSetATXPowerAction("power-long") }},
	"press_reset": {"atx-power", "Pressed the reset button", func() error { return rpcSetATXPowerAction("reset") }},
	"dc_on":       {"dc-power", "Switched the DC power on", func() error { return rpcSetDCPowerState(true) }},
	"dc_off":      {"dc-power", "Switched the DC power off", func() error { return rpcSetDCPowerState(false) }},
	"wake":        {"", "Sent a wake signal", nil},
}

func mcpPowerState() (string, error) {
	active, err := rpcGetActiveExtension()
	if err != nil {
		return "", err
	}
	text := fmt.Sprintf("Active extension: %s.", mcpExtensionName(active))
	switch active {
	case "atx-power":
		state, err := rpcGetATXState()
		if err != nil {
			return "", err
		}
		if !state.Responding {
			return text + " The ATX extension board does not respond, so the LED states are not known.", nil
		}
		return fmt.Sprintf("%s Power LED: %s. Disk LED: %s.", text, mcpOnOff(state.Power), mcpOnOff(state.HDD)), nil
	case "dc-power":
		state, err := rpcGetDCPowerState()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s DC power: %s. Voltage: %.2f V. Current: %.2f A. Power: %.2f W.",
			text, mcpOnOff(state.IsOn), state.Voltage, state.Current, state.Power), nil
	}
	return text + " This extension gives no power state.", nil
}

func mcpOnOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func mcpPower(token *APIToken, args mcpArgs) (*mcpResult, error) {
	name := args.text("action", "")
	if name == "state" {
		text, err := mcpPowerState()
		if err != nil {
			return nil, err
		}
		reportAPIActivity(token, "Read the power state", nil, false)
		return mcpText(text), nil
	}
	action, ok := mcpPowerActions[name]
	if !ok {
		return nil, errors.New("action must be press_power, hold_power, press_reset, dc_on, dc_off, wake or state")
	}
	run := action.run
	if name == "wake" {
		if apiErr := apiInputError(token); apiErr != nil {
			return mcpToolError(apiErr), nil
		}
		run = func() error { return rpcWakeHost(nil, token) }
	}
	if action.extension != "" {
		active, err := rpcGetActiveExtension()
		if err != nil {
			return nil, err
		}
		if active != action.extension {
			return nil, fmt.Errorf("the action %s needs the %s extension, and the active extension is %s. A person can change the active extension in the Extension menu of the web UI",
				name, mcpExtensionName(action.extension), mcpExtensionName(active))
		}
	}
	if err := run(); err != nil {
		return nil, err
	}
	reportAPIActivity(token, action.activity, nil, false)
	return mcpAfterAction(fmt.Sprintf("Did the power action %s.", name))
}

func mcpMountImage(token *APIToken, args mcpArgs) (*mcpResult, error) {
	url := args.text("url", "")
	if url == "" {
		return nil, errors.New("url must not be empty")
	}
	var mode VirtualMediaMode
	switch args.text("mode", "cdrom") {
	case "cdrom":
		mode = CDROM
	case "disk":
		mode = Disk
	default:
		return nil, errors.New("mode must be cdrom or disk")
	}
	if err := rpcMountWithHTTP(url, mode); err != nil {
		return nil, err
	}
	return mcpText(fmt.Sprintf("Mounted %s as %s.", url, mode)), nil
}

func mcpUnmountImage(token *APIToken, args mcpArgs) (*mcpResult, error) {
	if err := rpcUnmountImage(); err != nil {
		return nil, err
	}
	return mcpText("Removed the virtual disk."), nil
}

func mcpTakeScreenshot(token *APIToken, args mcpArgs) (*mcpResult, error) {
	snapshot, err := captureScreenshot(native.SnapshotOptions{})
	if err != nil {
		return nil, err
	}
	reportAPIActivity(token, "Took a screenshot", nil, false)
	return mcpImage(snapshot, fmt.Sprintf("The screen is %dx%d and this image is %dx%d. Give coordinates as pixels in this image.",
		snapshot.SourceWidth, snapshot.SourceHeight, snapshot.Width, snapshot.Height),
		osServicesElements(snapshot.Width, snapshot.Height, [4]int{}, !snapshot.OSServices)), nil
}

func mcpZoom(token *APIToken, args mcpArgs) (*mcpResult, error) {
	screen, err := currentScreenView()
	if err != nil {
		return nil, err
	}
	var region [4]int
	for i, name := range []string{"x", "y", "width", "height"} {
		if region[i], err = args.number(name); err != nil {
			return nil, err
		}
	}
	opts, err := screen.region(region[0], region[1], region[2], region[3])
	if err != nil {
		return nil, err
	}
	snapshot, err := captureScreenshot(opts)
	if err != nil {
		return nil, err
	}
	if err := screen.shows(snapshot); err != nil {
		return nil, err
	}
	reportAPIActivity(token, "Took a screenshot", nil, false)
	return mcpImage(snapshot, fmt.Sprintf("The region %d,%d %dx%d in more detail. Do not take coordinates from this image.", region[0], region[1], region[2], region[3]),
		// The image shows more than the region when the region is small or
		// at an edge, and the elements are those of the image.
		osServicesElements(screen.viewW, screen.viewH, screen.viewArea(opts), !snapshot.OSServices)), nil
}

func mcpListMethods(token *APIToken, args mcpArgs) (*mcpResult, error) {
	names := make([]string, 0, len(rpcHandlers))
	for name, handler := range rpcHandlers {
		if token.Role.allows(handler.role()) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out strings.Builder
	for _, name := range names {
		handler := rpcHandlers[name]
		out.WriteString(name)
		out.WriteString("(")
		out.WriteString(strings.Join(handler.Params, ", "))
		for _, param := range handler.OptionalParams {
			out.WriteString(", " + param + "?")
		}
		out.WriteString(")\n")
	}
	return mcpText(out.String()), nil
}

func mcpCallMethod(token *APIToken, args mcpArgs) (*mcpResult, error) {
	params, _ := args["params"].(map[string]any)
	result, apiErr := callAPIMethod(token, args.text("method", ""), params)
	if apiErr != nil {
		if apiErr.Data != "" {
			return nil, fmt.Errorf("%s: %s", apiErr.Message, apiErr.Data)
		}
		return nil, apiErr
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return mcpText(string(encoded)), nil
}

func mcpNumber(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

func mcpEnum(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": description}
}

const mcpStreamShape = "The call sends the input, then returns the output that arrives until the output stops for a moment, 5 seconds at most. Call without input to read more output of a long command. The session stays open between calls, and closes after 10 minutes without a call."

var mcpStreamInput = map[string]any{
	"input": map[string]any{"type": "string", "description": "Text to send. Write \\n for Enter. Control characters work, for example \\u0003 for ctrl+c. Leave it out to read new output only."},
}

func mcpTools() []mcpTool {
	x, y := mcpNumber("X in screenshot pixels."), mcpNumber("Y in screenshot pixels.")
	return []mcpTool{
		{
			Name: "screenshot", Role: APIRoleView, Run: mcpTakeScreenshot,
			Description: "Take a screenshot of the connected computer. Coordinates for all other tools are pixels in this image.",
		},
		{
			Name: "zoom", Role: APIRoleView, Run: mcpZoom,
			Description: "Get a region of the screen in more detail, to read small text. x and y are the top left corner of the region. A smaller region gives more detail.",
			Properties: map[string]any{
				"x": x, "y": y,
				"width":  mcpNumber("Width of the region in screenshot pixels."),
				"height": mcpNumber("Height of the region in screenshot pixels."),
			},
			Required: []string{"x", "y", "width", "height"},
		},
		{
			Name: "click", Role: APIRoleControl, Input: true, Run: mcpClick,
			Description: "Click at a point. Returns a new screenshot.",
			Properties: map[string]any{
				"x": x, "y": y,
				"button": mcpEnum("Mouse button. Default: left.", "left", "right", "middle"),
				"count":  mcpNumber("Number of clicks: 2 for a double click. Default: 1."),
			},
			Required: []string{"x", "y"},
		},
		{
			Name: "move_mouse", Role: APIRoleControl, Input: true, Run: mcpMove,
			Description: "Move the pointer to a point without a click, for example to show a tooltip. Returns a new screenshot.",
			Properties:  map[string]any{"x": x, "y": y},
			Required:    []string{"x", "y"},
		},
		{
			Name: "drag", Role: APIRoleControl, Input: true, Run: mcpDrag,
			Description: "Press the left button at one point, move to a second point, and release. Returns a new screenshot.",
			Properties: map[string]any{
				"from_x": mcpNumber("Start X in screenshot pixels."), "from_y": mcpNumber("Start Y in screenshot pixels."),
				"to_x": mcpNumber("End X in screenshot pixels."), "to_y": mcpNumber("End Y in screenshot pixels."),
			},
			Required: []string{"from_x", "from_y", "to_x", "to_y"},
		},
		{
			Name: "scroll", Role: APIRoleControl, Input: true, Run: mcpScroll,
			Description: "Turn the mouse wheel with the pointer at a point. Returns a new screenshot. A computer with natural scrolling, which is the default on macOS, moves the content the opposite way. If the content moved the wrong way or did not move, use the opposite direction.",
			Properties: map[string]any{
				"x": x, "y": y,
				"direction": mcpEnum("Scroll direction.", "up", "down", "left", "right"),
				"amount":    mcpNumber("Wheel steps. Default: 3."),
			},
			Required: []string{"x", "y", "direction"},
		},
		{
			Name: "type_text", Role: APIRoleControl, Input: true, Run: mcpTypeText,
			Description: "Type text on the keyboard at the current focus, 2000 characters at most. Use a newline for Enter. For shortcuts and special keys, use press_key. A program with autocorrect can change the typed text; paste_text puts in exact text. Returns a new screenshot.",
			Properties:  map[string]any{"text": map[string]any{"type": "string", "description": "The text to type."}},
			Required:    []string{"text"},
		},
		{
			Name: "paste_text", Role: APIRoleControl, Input: true, Run: mcpPasteText,
			Description: "Paste text at the current focus through the clipboard: exact, fast, and independent of the keyboard layout. Needs OS Services on the connected computer; without it, the call returns an error and you use type_text. Replaces the clipboard content. Returns a new screenshot.",
			Properties:  map[string]any{"text": map[string]any{"type": "string", "description": "The text to paste."}},
			Required:    []string{"text"},
		},
		{
			Name: "copy_text", Role: APIRoleControl, Run: mcpCopyText,
			Description: "Get the clipboard text of the connected computer as exact characters. First select the text and press the copy shortcut with press_key (ctrl+c, on macOS meta+c). Needs OS Services on the connected computer; without it, the call returns an error and you read the text from a screenshot.",
		},
		{
			Name: "press_key", Role: APIRoleControl, Input: true, Run: mcpPressKey,
			Description: "Press one key or one key combination, for example enter, esc, tab, f5, ctrl+c, alt+f4, ctrl+alt+delete, cmd+space. Returns a new screenshot.",
			Properties: map[string]any{
				"keys":   map[string]any{"type": "string", "description": "Key names joined with +. Modifiers: ctrl, shift, alt, altgr, meta. cmd and win are other names for meta."},
				"repeat": mcpNumber("Number of presses. Default: 1."),
			},
			Required: []string{"keys"},
		},
		{
			Name: "power", Role: APIRoleControl, Run: mcpPower,
			Description: "Use the power controls of the connected computer, or read the power state. The button actions need the ATX Power Control extension of the JetKVM. The dc_on and dc_off actions need the DC Power Control extension. Only one extension is active at a time; state tells you which one. The actions that change the power return a new screenshot. state returns text only.",
			Properties: map[string]any{
				"action": mcpEnum("press_power: short press of the power button. hold_power: 5 second press, forces power off. press_reset: reset button. dc_on: switch the DC power output on. dc_off: switch the DC power output off. wake: wake from sleep through USB. state: the active extension, and with ATX the power LED and disk LED, with DC on or off, voltage, current, and power.",
					"press_power", "hold_power", "press_reset", "dc_on", "dc_off", "wake", "state"),
			},
			Required: []string{"action"},
		},
		{
			Name: "mount_image", Role: APIRoleControl, Run: mcpMountImage,
			Description: "Connect a disk image from an HTTP URL to the computer as a virtual USB drive.",
			Properties: map[string]any{
				"url":  map[string]any{"type": "string", "description": "HTTP or HTTPS URL of an ISO or disk image."},
				"mode": mcpEnum("cdrom for an ISO image, disk for a raw disk image. Default: cdrom.", "cdrom", "disk"),
			},
			Required: []string{"url"},
		},
		{
			Name: "unmount_image", Role: APIRoleControl, Run: mcpUnmountImage,
			Description: "Remove the virtual USB drive from the computer.",
		},
		{
			Name: "terminal", Role: APIRoleControl, Run: mcpTerminal,
			Description: "Run commands in a shell on the connected computer, as text, without the screen. Needs OS Services on the connected computer, with the terminal turned on; without it, the call returns an error and you use the screenshot, type_text and press_key tools. " + mcpStreamShape,
			Properties:  mcpStreamInput,
		},
		{
			Name: "serial", Role: APIRoleControl, Run: mcpSerial,
			Description: "Send text to the serial port of the JetKVM and read what the device on that port sends, for example the serial console of a server or a switch. Needs the Serial Console extension of the JetKVM as the active extension; the power tool with the action state tells you which extension is active. The text goes to the port as you write it, so write \\r if the device wants a carriage return. " + mcpStreamShape,
			Properties:  mcpStreamInput,
		},
		{
			Name: "list_methods", Role: APIRoleAdmin, Run: mcpListMethods,
			Description: "List the JSON-RPC methods of the JetKVM that call_method can use, with their parameter names.",
		},
		{
			Name: "call_method", Role: APIRoleAdmin, Run: mcpCallMethod,
			Description: "Call a JSON-RPC method of the JetKVM, to read or change its settings.",
			Properties: map[string]any{
				"method": map[string]any{"type": "string", "description": "Method name from list_methods."},
				"params": map[string]any{"type": "object", "description": "Parameters by name."},
			},
			Required: []string{"method"},
		},
		{
			Name: "shell", Role: APIRoleAdmin, Run: mcpShell,
			Description: "Run commands in a root shell on the JetKVM itself, not on the connected computer. Use it to examine or repair the JetKVM. For the connected computer, use terminal. " + mcpStreamShape,
			Properties:  mcpStreamInput,
		},
	}
}

func mcpToolList(token *APIToken) []gin.H {
	tools := []gin.H{}
	for _, tool := range mcpTools() {
		if !token.Role.allows(tool.Role) {
			continue
		}
		schema := gin.H{"type": "object", "properties": gin.H{}}
		if tool.Properties != nil {
			schema["properties"] = tool.Properties
		}
		if len(tool.Required) > 0 {
			schema["required"] = tool.Required
		}
		tools = append(tools, gin.H{"name": tool.Name, "description": tool.Description, "inputSchema": schema})
	}
	return tools
}

func mcpCallTool(token *APIToken, params json.RawMessage) (*mcpResult, *apiError) {
	var call struct {
		Name      string  `json:"name"`
		Arguments mcpArgs `json:"arguments"`
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, &apiError{Code: -32602, Message: "Invalid params"}
	}
	tools := mcpTools()
	index := slices.IndexFunc(tools, func(tool mcpTool) bool { return tool.Name == call.Name })
	if index < 0 || !token.Role.allows(tools[index].Role) {
		return nil, &apiError{Code: -32602, Message: "Unknown tool: " + call.Name}
	}
	tool := tools[index]

	refused := apiAccessError
	if tool.Input {
		refused = apiInputError
	}
	if apiErr := refused(token); apiErr != nil {
		return mcpToolError(apiErr), nil
	}
	if tool.Input {
		releaseHeldInput()
	}

	scopedLogger := apiLogger.With().Str("token", token.Name).Str("tool", tool.Name).Logger()
	start := time.Now()
	result, err := tool.Run(token, call.Arguments)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("MCP tool failed")
		return mcpToolError(err), nil
	}
	scopedLogger.Info().Dur("duration", time.Since(start)).Msg("MCP tool")
	return result, nil
}

func mcpToolError(err error) *mcpResult {
	text := err.Error()
	if errors.Is(err, context.Canceled) {
		text = "The input was stopped before the end. Take a screenshot to see the result."
	}
	return &mcpResult{Content: mcpText(text).Content, IsError: true}
}

func handleAPIMCP(c *gin.Context) {
	var request mcpRequest
	body := http.MaxBytesReader(c.Writer, c.Request.Body, apiMaxBodyBytes)
	decodeErr := json.NewDecoder(body).Decode(&request)

	token, apiErr := authenticateAPIToken(c.GetHeader("Authorization"))
	if apiErr != nil {
		writeAPIError(c, nil, apiErr)
		return
	}
	if decodeErr != nil || request.Method == "" {
		writeAPIError(c, nil, &apiError{Status: http.StatusBadRequest, Code: -32700, Message: "Send one JSON-RPC 2.0 request object with a method."})
		return
	}
	if len(request.ID) == 0 || string(request.ID) == "null" {
		c.Status(http.StatusAccepted)
		return
	}

	var result any
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(request.Params, &params)
		version := mcpProtocolVersions[0]
		if slices.Contains(mcpProtocolVersions, params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		result = gin.H{
			"protocolVersion": version,
			"capabilities":    gin.H{"tools": gin.H{}},
			"serverInfo":      gin.H{"name": "jetkvm", "title": "JetKVM", "version": builtAppVersion},
			"instructions":    mcpInstructions,
		}
	case "ping":
		result = gin.H{}
	case "tools/list":
		result = gin.H{"tools": mcpToolList(token)}
	case "tools/call":
		toolResult, apiErr := mcpCallTool(token, request.Params)
		if apiErr != nil {
			c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "error": gin.H{"code": apiErr.Code, "message": apiErr.Message}})
			return
		}
		result = toolResult
	default:
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "error": gin.H{"code": -32601, "message": "Method not found: " + strconv.Quote(request.Method)}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": request.ID, "result": result})
}
