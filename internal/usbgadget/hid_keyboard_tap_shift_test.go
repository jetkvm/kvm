package usbgadget

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func readReports(t *testing.T, r *os.File, w *os.File, count int) [][]byte {
	t.Helper()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	size := 2 + hidKeyBufferSize
	if len(data) != count*size {
		t.Fatalf("got %d bytes, want %d reports of %d bytes", len(data), count, size)
	}
	var reports [][]byte
	for i := 0; i < len(data); i += size {
		reports = append(reports, data[i:i+size])
	}
	return reports
}

func TestTapShift(t *testing.T) {
	for _, tc := range []struct {
		name    string
		held    KeysDownState
		want    [][]byte
		reports int
	}{
		{
			name:    "nothing held",
			held:    KeysDownState{Modifier: 0, Keys: make([]byte, hidKeyBufferSize)},
			want:    [][]byte{{0, 0, 0, 0, 0, 0, 0, 0}, {0x02, 0, 0, 0, 0, 0, 0, 0}, {0, 0, 0, 0, 0, 0, 0, 0}},
			reports: 3,
		},
		{
			name:    "a held key and Control stay held",
			held:    KeysDownState{Modifier: ModifierMaskLeftControl, Keys: []byte{0x04, 0, 0, 0, 0, 0}},
			want:    [][]byte{{0x01, 0, 0x04, 0, 0, 0, 0, 0}, {0x03, 0, 0x04, 0, 0, 0, 0, 0}, {0x01, 0, 0x04, 0, 0, 0, 0, 0}},
			reports: 3,
		},
		{
			name:    "a held left Shift stays held and the right Shift taps",
			held:    KeysDownState{Modifier: ModifierMaskLeftShift, Keys: make([]byte, hidKeyBufferSize)},
			want:    [][]byte{{0x02, 0, 0, 0, 0, 0, 0, 0}, {0x22, 0, 0, 0, 0, 0, 0, 0}, {0x02, 0, 0, 0, 0, 0, 0, 0}},
			reports: 3,
		},
		{
			name:    "both Shift keys held",
			held:    KeysDownState{Modifier: ModifierMaskLeftShift | ModifierMaskRightShift, Keys: make([]byte, hidKeyBufferSize)},
			reports: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			u := newTestGadgetWithKeyboard(t, w)
			u.keysDownState = tc.held

			if err := u.TapShift(); err != nil {
				t.Fatal(err)
			}

			reports := readReports(t, r, w, tc.reports)
			for i, want := range tc.want {
				if !bytes.Equal(reports[i], want) {
					t.Errorf("report %d = % x, want % x", i, reports[i], want)
				}
			}
			after := u.GetKeysDownState()
			if after.Modifier != tc.held.Modifier || !bytes.Equal(after.Keys, tc.held.Keys) {
				t.Errorf("keys-down state = %+v, want %+v", after, tc.held)
			}
		})
	}
}

func TestTapShiftFailsWhenTheHostTakesNoPress(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	u := newTestGadgetWithKeyboard(t, w)
	fillPipeBuffer(t, w)

	if err := u.TapShift(); err == nil {
		t.Fatal("TapShift reported success for a press that the host did not take")
	}
}
