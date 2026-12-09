package kvm

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/jetkvm/kvm/internal/native"
)

func TestEDIDPresets(t *testing.T) {
	presets, err := rpcGetEDIDPresets()
	if err != nil {
		t.Fatalf("rpcGetEDIDPresets: %v", err)
	}
	if len(presets) == 0 {
		t.Fatal("no EDID presets")
	}
	if presets[0].EDID != native.DefaultEDID {
		t.Errorf("first preset must be the default EDID, got %q", presets[0].Name)
	}

	names := map[string]bool{}
	edids := map[string]bool{}
	jetkvm := 0
	for _, p := range presets {
		if p.Name == "" {
			t.Errorf("preset %q has no name", p.EDID[:16])
		}
		if names[p.Name] {
			t.Errorf("duplicate preset name %q", p.Name)
		}
		names[p.Name] = true

		raw, err := hex.DecodeString(p.EDID)
		if err != nil {
			t.Errorf("preset %q is not hex: %v", p.Name, err)
			continue
		}
		if len(raw)%128 != 0 || len(raw) == 0 {
			t.Errorf("preset %q is %d bytes, want a multiple of 128", p.Name, len(raw))
			continue
		}
		if edids[p.EDID] {
			t.Errorf("preset %q duplicates another preset's EDID", p.Name)
		}
		edids[p.EDID] = true

		for start := 0; start < len(raw); start += 128 {
			var sum byte
			for _, b := range raw[start : start+128] {
				sum += b
			}
			if sum != 0 {
				t.Errorf("preset %q block %d sums to 0x%02X, want 0", p.Name, start/128, sum)
			}
		}
		if strings.HasPrefix(edidProductName(raw), "JetKVM") {
			jetkvm++
			if id := edidManufacturerID(raw); id != "TSB" {
				t.Errorf("preset %q has manufacturer ID %q, want \"TSB\"", p.Name, id)
			}
		}
	}
	// The default and the "Vertical 8:9" preset.
	if jetkvm < 2 {
		t.Errorf("%d presets with a JetKVM product name, want at least 2", jetkvm)
	}
}

// edidManufacturerID decodes bytes 8-9 of an EDID: three 5-bit letters,
// big-endian.
func edidManufacturerID(raw []byte) string {
	id := uint16(raw[8])<<8 | uint16(raw[9])
	return string([]byte{
		byte('A' - 1 + (id>>10)&0x1F),
		byte('A' - 1 + (id>>5)&0x1F),
		byte('A' - 1 + id&0x1F),
	})
}

// edidProductName returns the text of the product name descriptor (tag 0xFC)
// in the base block, or "".
func edidProductName(raw []byte) string {
	for offset := 54; offset < 126; offset += 18 {
		d := raw[offset : offset+18]
		if d[0] == 0 && d[1] == 0 && d[2] == 0 && d[3] == 0xFC {
			name, _, _ := strings.Cut(string(d[5:]), "\n")
			return name
		}
	}
	return ""
}
