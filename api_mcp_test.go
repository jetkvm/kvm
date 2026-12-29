package kvm

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/usbgadget"
)

type mcpTestResponse struct {
	status int
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Tools           []struct {
			Name string `json:"name"`
		} `json:"tools"`
		Content []mcpContent `json:"content"`
		IsError bool         `json:"isError"`
	} `json:"result"`
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (at *apiAccessTest) mcp(secret, body string) mcpTestResponse {
	at.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	at.router.ServeHTTP(rec, req)
	response := mcpTestResponse{status: rec.Code}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			at.t.Fatalf("response is not JSON: %s", rec.Body.String())
		}
	}
	return response
}

func (at *apiAccessTest) mcpTool(secret, name, arguments string) mcpTestResponse {
	at.t.Helper()
	return at.mcp(secret, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"`+name+`","arguments":`+arguments+`}}`)
}

func (r mcpTestResponse) toolNames() []string {
	names := make([]string, len(r.Result.Tools))
	for i, tool := range r.Result.Tools {
		names[i] = tool.Name
	}
	return names
}

func (r mcpTestResponse) text() string {
	if len(r.Result.Content) == 0 {
		return ""
	}
	return r.Result.Content[0].Text
}

func TestMCPToolsFollowTheTokenRole(t *testing.T) {
	at := setupAPIAccessTest(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	view := at.mcp(at.token("view", 0), list).toolNames()
	if !slices.Equal(view, []string{"screenshot", "zoom"}) {
		t.Errorf("view tools: %v", view)
	}

	control := at.mcp(at.token("control", 0), list).toolNames()
	if !slices.Contains(control, "click") || !slices.Contains(control, "type_text") || slices.Contains(control, "call_method") {
		t.Errorf("control tools: %v", control)
	}

	admin := at.mcp(at.token("admin", 0), list).toolNames()
	if !slices.Contains(admin, "call_method") || !slices.Contains(admin, "list_methods") {
		t.Errorf("admin tools: %v", admin)
	}
}

func TestMCPToolAboveTheRoleIsRefused(t *testing.T) {
	at := setupAPIAccessTest(t)
	calls := at.stub("probe", RPCHandler{Role: APIRoleView})

	got := at.mcpTool(at.token("control", 0), "call_method", `{"method":"probe"}`)
	if got.Error.Code != -32602 || *calls != 0 {
		t.Fatalf("control token ran an admin tool: error %d, calls %d", got.Error.Code, *calls)
	}
}

func TestMCPCallMethodKeepsWebUIOnlyMethodsClosed(t *testing.T) {
	at := setupAPIAccessTest(t)
	calls := at.stub("probe", RPCHandler{Role: APIRoleWebUI})
	admin := at.token("admin", 0)

	got := at.mcpTool(admin, "call_method", `{"method":"probe"}`)
	if !got.Result.IsError || *calls != 0 {
		t.Fatalf("admin token ran a web UI method: isError %v, calls %d", got.Result.IsError, *calls)
	}
	if listed := at.mcpTool(admin, "list_methods", `{}`).text(); strings.Contains(listed, "probe(") || !strings.Contains(listed, "getDeviceID(") {
		t.Fatalf("list_methods shows the wrong methods:\n%s", listed)
	}
}

func TestMCPPersonControlBlocksInputToolsAndKeepsReads(t *testing.T) {
	at := setupAPIAccessTest(t)
	session := usePersonSession(t)
	reads := at.stub("probe", RPCHandler{Role: APIRoleView})
	inputs := at.stub("probeInput", RPCHandler{Role: APIRoleControl, Input: true})
	admin := at.token("admin", 0)
	if err := rpcSetPersonControl(session, true); err != nil {
		t.Fatal(err)
	}
	at.now = at.now.Add(time.Hour)

	for tool, arguments := range map[string]string{
		"press_key":   `{"keys":"enter"}`,
		"call_method": `{"method":"probeInput"}`,
		"power":       `{"action":"wake"}`,
	} {
		got := at.mcpTool(admin, tool, arguments)
		if !got.Result.IsError || !strings.Contains(got.text(), "A person has control") || *inputs != 0 {
			t.Errorf("%s while a person has control: isError %v, text %q, calls %d", tool, got.Result.IsError, got.text(), *inputs)
		}
	}
	if got := at.mcpTool(admin, "call_method", `{"method":"probe"}`); got.Result.IsError || *reads != 1 {
		t.Fatalf("read while a person has control: isError %v, text %q, calls %d", got.Result.IsError, got.text(), *reads)
	}

	if err := rpcSetPersonControl(session, false); err != nil {
		t.Fatal(err)
	}
	if got := at.mcpTool(admin, "call_method", `{"method":"probeInput"}`); got.Result.IsError || *inputs != 1 {
		t.Fatalf("input after Resume: isError %v, text %q, calls %d", got.Result.IsError, got.text(), *inputs)
	}
}

func TestMCPInputToolWaitsForPerson(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	recordHumanInput()

	got := at.mcpTool(control, "press_key", `{"keys":"enter"}`)
	if !got.Result.IsError || !strings.Contains(got.text(), "person is using") {
		t.Fatalf("input during human use: isError %v, text %q", got.Result.IsError, got.text())
	}
}

func TestMCPInputToolReleasesWhatAPersonHoldsOnlyWhenItRuns(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	releases := 0
	releaseHeldInput = func() { releases++ }

	recordHumanInput()
	at.mcpTool(control, "press_key", `{"keys":"no-such-key"}`)
	if releases != 0 {
		t.Fatalf("a refused tool released the input of the person %d time(s)", releases)
	}

	lastHumanInput.Store(nil)
	at.mcpTool(control, "screenshot", `{}`)
	if releases != 0 {
		t.Fatalf("a tool that sends no input released the input of the person %d time(s)", releases)
	}
	at.mcpTool(control, "press_key", `{"keys":"no-such-key"}`)
	if releases != 1 {
		t.Errorf("an input tool released the input of the person %d time(s), want 1", releases)
	}
}

func TestMCPPointerNeedsTheAbsoluteMouse(t *testing.T) {
	at := setupAPIAccessTest(t)
	at.token("control", 0)
	token := &config.APIAccess.Tokens[0]

	config.UsbDevices = &usbgadget.Devices{RelativeMouse: true, Keyboard: true}
	if err := mcpPointer(token, 100, 100, 0); err == nil || !strings.Contains(err.Error(), "absolute mouse") {
		t.Fatalf("pointer with the relative mouse: %v", err)
	}

	config.UsbDevices = &usbgadget.Devices{AbsoluteMouse: true, Keyboard: true}
	if err := mcpPointer(token, 100, 100, 0); err != nil {
		t.Fatalf("pointer with the absolute mouse: %v", err)
	}
}

func TestMCPClickRefusesAButtonThatThePointerHasNot(t *testing.T) {
	setupAPIAccessTest(t)
	refused := map[usbgadget.PointerType]string{}
	for _, pointerType := range []usbgadget.PointerType{usbgadget.PointerMouse, usbgadget.PointerPen, usbgadget.PointerTouch} {
		config.UsbPointerType = pointerType
		for _, button := range []string{"left", "right", "middle"} {
			if mcpButtonMissing(button) != nil {
				refused[pointerType] += button + " "
			}
		}
	}
	if refused[usbgadget.PointerMouse] != "" || refused[usbgadget.PointerPen] != "middle " || refused[usbgadget.PointerTouch] != "right middle " {
		t.Errorf("refused buttons: %v", refused)
	}
}

func TestMCPScrollNeedsAWheel(t *testing.T) {
	setupAPIAccessTest(t)
	for _, c := range []struct {
		pointerType usbgadget.PointerType
		relative    bool
		wheel       bool
	}{
		{usbgadget.PointerMouse, false, true},
		{usbgadget.PointerPen, true, true},
		{usbgadget.PointerPen, false, false},
		{usbgadget.PointerTouch, true, false},
	} {
		config.UsbPointerType = c.pointerType
		config.UsbDevices = &usbgadget.Devices{AbsoluteMouse: true, RelativeMouse: c.relative}
		if err := mcpWheelMissing(); (err == nil) != c.wheel {
			t.Errorf("%s with relative mouse %t: %v", c.pointerType, c.relative, err)
		}
	}
}

func TestMCPClipboardToolsSayWhatToUseWithoutOSServices(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)

	paste := at.mcpTool(control, "paste_text", `{"text":"hello"}`)
	if !paste.Result.IsError || !strings.Contains(paste.text(), "OS Services") || !strings.Contains(paste.text(), "type_text") {
		t.Errorf("paste_text without OS Services: isError %v, text %q", paste.Result.IsError, paste.text())
	}
	copied := at.mcpTool(control, "copy_text", `{}`)
	if !copied.Result.IsError || !strings.Contains(copied.text(), "OS Services") || !strings.Contains(copied.text(), "screenshot") {
		t.Errorf("copy_text without OS Services: isError %v, text %q", copied.Result.IsError, copied.text())
	}
}

func TestMCPHandshake(t *testing.T) {
	at := setupAPIAccessTest(t)
	secret := at.token("view", 0)

	old := at.mcp(secret, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)
	if old.Result.ProtocolVersion != "2024-11-05" {
		t.Errorf("known version: got %q", old.Result.ProtocolVersion)
	}
	future := at.mcp(secret, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`)
	if future.Result.ProtocolVersion != mcpProtocolVersions[0] {
		t.Errorf("unknown version: got %q", future.Result.ProtocolVersion)
	}
	if got := at.mcp(secret, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); got.status != http.StatusAccepted {
		t.Errorf("notification: status %d", got.status)
	}
	if got := at.mcp("jk_wrong", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); got.status != http.StatusUnauthorized {
		t.Errorf("wrong token: status %d", got.status)
	}
}

func useKeyboardLayout(t *testing.T, layout string) {
	t.Helper()
	previous := config
	t.Cleanup(func() { config = previous })
	defaults := getDefaultConfig()
	config = &defaults
	config.KeyboardLayout = layout
	config.KeyboardTargetSystem = keyboard.SystemWindows
}

func TestMCPKeyNames(t *testing.T) {
	useKeyboardLayout(t, "en-US")
	for combo, want := range map[string]keyboard.MacroStep{
		"enter":           {Keys: []string{"Enter"}},
		"Ctrl+C":          {Keys: []string{"KeyC"}, Modifiers: []string{"ControlLeft"}},
		"ctrl+alt+delete": {Keys: []string{"Delete"}, Modifiers: []string{"ControlLeft", "AltLeft"}},
		"cmd + space":     {Keys: []string{"Space"}, Modifiers: []string{"MetaLeft"}},
		"shift+f10":       {Keys: []string{"F10"}, Modifiers: []string{"ShiftLeft"}},
		"alt+5":           {Keys: []string{"Digit5"}, Modifiers: []string{"AltLeft"}},
		"PageDown":        {Keys: []string{"PageDown"}},
		"meta":            {Modifiers: []string{"MetaLeft"}},
	} {
		got, err := mcpKeyStep(combo)
		if err != nil {
			t.Errorf("%s: %v", combo, err)
			continue
		}
		if !slices.Equal(got.Keys, want.Keys) || !slices.Equal(got.Modifiers, want.Modifiers) {
			t.Errorf("%s: got keys %v modifiers %v", combo, got.Keys, got.Modifiers)
			continue
		}
		if _, err := keyboard.HIDSteps([]keyboard.MacroStep{got}); err != nil {
			t.Errorf("%s: the keyboard does not know the result: %v", combo, err)
		}
	}
}

func TestMCPKeyStepFollowsTheKeyboardLayout(t *testing.T) {
	for layout, combos := range map[string]map[string]string{
		"en-US": {"ctrl+z": "KeyZ", "ctrl+a": "KeyA", "ctrl+-": "Minus", "ctrl+/": "Slash", "ctrl+1": "Digit1", "enter": "Enter"},
		"fr-FR": {
			"ctrl+z": "KeyW", "Ctrl+Z": "KeyW", "ctrl+shift+z": "KeyW", "ctrl+w": "KeyZ", "ctrl+a": "KeyQ", "ctrl+c": "KeyC",
			"ctrl+m": "Semicolon", "ctrl+-": "Digit6", "ctrl+,": "KeyM", "ctrl+/": "Slash", "ctrl+1": "Digit1",
			"enter": "Enter", "f1": "F1", "space": "Space", "KeyZ": "KeyZ",
		},
		"de-DE": {
			"ctrl+z": "KeyY", "ctrl+y": "KeyZ", "ctrl+a": "KeyA", "ctrl+-": "Slash", "ctrl+[": "BracketLeft", "ctrl+`": "Backquote",
			"enter": "Enter", "f1": "F1",
		},
		"ru-RU": {"ctrl+z": "KeyZ", "ctrl+a": "KeyA", "ctrl+-": "Minus", "enter": "Enter", "f1": "F1"},
	} {
		t.Run(layout, func(t *testing.T) {
			useKeyboardLayout(t, layout)
			for combo, want := range combos {
				got, err := mcpKeyStep(combo)
				if err != nil {
					t.Errorf("%s: %v", combo, err)
				} else if !slices.Equal(got.Keys, []string{want}) {
					t.Errorf("%s: got keys %v, want %s", combo, got.Keys, want)
				}
			}
		})
	}
}

func TestMCPKeyStepRefusesAnEmptyKeyName(t *testing.T) {
	useKeyboardLayout(t, "en-US")
	for _, combo := range []string{"", "  ", "ctrl+", "+c", "ctrl++c"} {
		if step, err := mcpKeyStep(combo); err == nil {
			t.Errorf("%q: got keys %v modifiers %v, want an error", combo, step.Keys, step.Modifiers)
		}
	}
}

func TestMCPMountImageRefusesAnUnknownMode(t *testing.T) {
	for _, mode := range []string{"Disk", "CDROM", "usb"} {
		_, err := mcpMountImage(&APIToken{Name: "control"}, mcpArgs{"url": "http://example.invalid/image.iso", "mode": mode})
		if err == nil || !strings.Contains(err.Error(), "mode must be cdrom or disk") {
			t.Errorf("mode %q: got %v, want the mode error", mode, err)
		}
	}
}

func TestMCPPointMapsScreenshotPixelsToTheWholeScreen(t *testing.T) {
	screen := &screenView{sourceW: 1920, sourceH: 1080, viewW: 1280, viewH: 720}
	at := func(x, y float64) mcpPoint {
		point, err := screen.point(mcpArgs{"x": x, "y": y}, "x", "y")
		if err != nil {
			t.Fatal(err)
		}
		return point
	}

	if p := at(0, 0); p.hidX > 20 || p.hidY > 30 || p.screenX != 0 || p.screenY != 0 {
		t.Errorf("top left: %+v", p)
	}
	if p := at(1279, 719); p.hidX < apiAbsMouseMax-20 || p.hidX > apiAbsMouseMax || p.hidY < apiAbsMouseMax-30 || p.hidY > apiAbsMouseMax || p.screenX != 1919 || p.screenY != 1079 {
		t.Errorf("bottom right: %+v", p)
	}
	if p := at(640, 360); p.hidX < 16380 || p.hidX > 16400 || p.screenX != 960 || p.screenY != 540 || p.pointer.X < 0.5 || p.pointer.X > 0.501 {
		t.Errorf("centre: %+v pointer %+v", p, *p.pointer)
	}
	if _, err := screen.point(mcpArgs{"x": float64(1280), "y": float64(10)}, "x", "y"); err == nil {
		t.Error("a point outside the screenshot was accepted")
	}
}

func TestScreenshotRegionMapsToScreenPixelsAndStaysInside(t *testing.T) {
	view := &screenView{sourceW: 1920, sourceH: 1080, viewW: 1280, viewH: 720}

	whole, err := view.region(0, 0, 1280, 720)
	if err != nil || whole.CropX != 0 || whole.CropY != 0 || whole.CropWidth != 1920 || whole.CropHeight != 1080 {
		t.Errorf("whole screenshot: %+v, %v", whole, err)
	}
	part, err := view.region(640, 360, 320, 180)
	if err != nil || part.CropX != 960 || part.CropY != 540 || part.CropWidth != 480 || part.CropHeight != 270 {
		t.Errorf("part: %+v, %v", part, err)
	}
	corner, err := view.region(1279, 719, 1, 1)
	if err != nil || corner.CropWidth != screenshotRegionMin || corner.CropHeight != screenshotRegionMin ||
		corner.CropX+corner.CropWidth != 1920 || corner.CropY+corner.CropHeight != 1080 {
		t.Errorf("one pixel in the corner: %+v, %v", corner, err)
	}
	if got, err := view.region(math.MaxInt, 0, 10, 10); err == nil {
		t.Errorf("a region that starts at the largest integer was accepted: %+v", got)
	}
	if _, err := view.region(1200, 0, 100, 10); err == nil {
		t.Error("a region that passes the right edge was accepted")
	}
}

func usePowerExtension(t *testing.T, extension string) *fakeSerialPort {
	t.Helper()
	ports := useFakeExtensionPort(t)
	if err := extPort.activate(extension); err != nil {
		t.Fatal(err)
	}
	config.ActiveExtension = extension
	return ports.current()
}

func TestMCPPowerRefusesAnActionOfAnExtensionThatIsNotActive(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	port := usePowerExtension(t, "atx-power")

	got := at.mcpTool(control, "power", `{"action":"dc_on"}`)
	if !got.Result.IsError || !strings.Contains(got.text(), "needs the DC Power Control extension") ||
		!strings.Contains(got.text(), "active extension is ATX Power Control") || !strings.Contains(got.text(), "Extension menu") {
		t.Errorf("dc_on with ATX active: isError %v, text %q", got.Result.IsError, got.text())
	}
	if written := port.writtenString(); written != "" {
		t.Errorf("dc_on with ATX active wrote %q to the extension port", written)
	}

	config.ActiveExtension = "serial-console"
	got = at.mcpTool(control, "power", `{"action":"press_power"}`)
	if !got.Result.IsError || !strings.Contains(got.text(), "needs the ATX Power Control extension") ||
		!strings.Contains(got.text(), "active extension is Serial Console") {
		t.Errorf("press_power with the serial console active: isError %v, text %q", got.Result.IsError, got.text())
	}
	if written := port.writtenString(); written != "" {
		t.Errorf("press_power with the serial console active wrote %q to the extension port", written)
	}
}

func TestMCPPowerSwitchesTheDCPower(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	port := usePowerExtension(t, "dc-power")

	on := at.mcpTool(control, "power", `{"action":"dc_on"}`)
	if on.Result.IsError || !strings.HasSuffix(port.writtenString(), "PWR_ON\n") {
		t.Fatalf("dc_on: isError %v, text %q, port %q", on.Result.IsError, on.text(), port.writtenString())
	}
	off := at.mcpTool(control, "power", `{"action":"dc_off"}`)
	if off.Result.IsError || !strings.HasSuffix(port.writtenString(), "PWR_OFF\n") {
		t.Fatalf("dc_off: isError %v, text %q, port %q", off.Result.IsError, off.text(), port.writtenString())
	}
}

func TestMCPPowerStateReportsTheActiveExtension(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)

	none := at.mcpTool(control, "power", `{"action":"state"}`)
	if none.Result.IsError || !strings.Contains(none.text(), "Active extension: none.") {
		t.Errorf("state with no extension: isError %v, text %q", none.Result.IsError, none.text())
	}

	dc := usePowerExtension(t, "dc-power")
	t.Cleanup(func() {
		dcStateMu.Lock()
		dcState = DCPowerState{}
		dcStateMu.Unlock()
		ledPWRState.Store(false)
		ledHDDState.Store(false)
	})
	dc.deliver(t, "1;12000;500;6000\n")
	eventually(t, "the DC state", func() bool { return getDCState().IsOn })
	got := at.mcpTool(control, "power", `{"action":"state"}`)
	want := "Active extension: DC Power Control. DC power: on. Voltage: 12.00 V. Current: 0.50 A. Power: 6.00 W."
	if got.Result.IsError || got.text() != want {
		t.Errorf("state with DC active: isError %v, text %q, want %q", got.Result.IsError, got.text(), want)
	}

	atx := usePowerExtension(t, "atx-power")
	atx.deliver(t, "1011\n")
	eventually(t, "the ATX state", func() bool { return currentATXState().Power && !currentATXState().HDD })
	got = at.mcpTool(control, "power", `{"action":"state"}`)
	want = "Active extension: ATX Power Control. Power LED: on. Disk LED: off."
	if got.Result.IsError || got.text() != want {
		t.Errorf("state with ATX active: isError %v, text %q, want %q", got.Result.IsError, got.text(), want)
	}
}
