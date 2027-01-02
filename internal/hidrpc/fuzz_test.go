package hidrpc

import "testing"

// FuzzUnmarshalAndDecode checks that no decoder panics on a malformed message.
// A panic in the HID queue goroutine crashes the app.
func FuzzUnmarshalAndDecode(f *testing.F) {
	// A valid message for each decoder, then malformed ones.
	seeds := [][]byte{
		{byte(TypeHandshake), Version},
		{byte(TypeKeypressReport), 0x04, 0x01},
		{byte(TypeKeyboardReport), 0x02, 0x04, 0x05},
		{byte(TypePointerReport), 0, 0, 0, 1, 0, 0, 0, 1, 0x01},
		{byte(TypeMouseReport), 0x01, 0xFF, 0x02},
		{byte(TypeWheelReport), 0x01, 0xFF},
		{byte(TypeTypeText), TypeTextFirst | TypeTextLast, 0x01, 0x00, 0x14, 'h', 'i'},
		// KeyboardMacroReport: run + stepCount=1 + one 9-byte step.
		{byte(TypeKeyboardMacroReport), 0x01, 0x00, 0x00, 0x00, 0x01, 0x02, 1, 2, 3, 4, 5, 6, 0x00, 0x0A},
		{byte(TypeKeyboardMacroState), 0x01, 0x00},
		// Payloads shorter than each decoder's fixed size.
		{byte(TypeKeypressReport)},
		{byte(TypeKeypressReport), 0x04},
		{byte(TypeKeyboardReport)},
		{byte(TypePointerReport)},
		{byte(TypeMouseReport)},
		{byte(TypeMouseReport), 0x01},
		{byte(TypeMouseReport), 0x01, 0xFF},
		{byte(TypeWheelReport)},
		{byte(TypeTypeText)},
		{byte(TypeKeyboardMacroReport)},
		{byte(TypeKeyboardMacroReport), 0x00},
		{byte(TypeKeyboardMacroState)},
		{byte(TypeKeyboardMacroState), 0x01},
		// stepCount*9+5 wraps to this payload's length (9) in a 32-bit int, as
		// on the device. Only fails where int is 32 bits (e.g. GOARCH=386).
		{byte(TypeKeyboardMacroReport), 0x00, 0xE3, 0x8E, 0x38, 0xE4, 0, 0, 0, 0},
		{},
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var msg Message
		if err := Unmarshal(data, &msg); err != nil {
			return
		}

		// None of these may panic regardless of input; errors are expected.
		_ = msg.Type()
		_ = msg.String()
		_, _ = msg.KeypressReport()
		_, _ = msg.KeyboardReport()
		_, _ = msg.KeyboardMacroReport()
		_, _ = msg.PointerReport()
		_, _ = msg.MouseReport()
		_, _ = msg.WheelReport()
		_, _ = msg.TypeText()
		_, _ = msg.KeyboardMacroState()
	})
}
