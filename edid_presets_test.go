package kvm

import (
	"bytes"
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
		// The EDIDs that JetKVM wrote.
		if p.EDID != native.DefaultEDID && p.EDID != vertical8x9EDID && p.EDID != portraitEDID {
			continue
		}
		jetkvm++
		name := edidProductName(raw)
		// OS Services on the host finds the KVM display by this prefix.
		if !strings.HasPrefix(name, "JetKVM") {
			t.Errorf("preset %q has product name %q, want one that starts with JetKVM", p.Name, name)
		}
		if id := edidManufacturerID(raw); id != "CID" {
			t.Errorf("preset %q has manufacturer ID %q, want \"CID\"", p.Name, id)
		}
		info := edidProductInfo(raw)
		if len(info) > 6 {
			t.Errorf("preset %q has a product name %q in the Product Information Data Block", p.Name, info[6:])
		}
		if !bytes.Equal(info, []byte{0xE5, 0x21, 0x30, 0x52, 0x53, 0x00}) {
			t.Errorf("preset %q has Product Information Data Block % X, want E5 21 30 52 53 00", p.Name, info)
		}
	}
	if jetkvm != 3 {
		t.Errorf("%d presets are the default, the \"Vertical 8:9\" or the portrait EDID, want 3", jetkvm)
	}
}

// edidProductInfo returns the CTA-861 Product Information Data Block
// (extended tag 0x21) in the first extension block, from its header byte on,
// or nil.
func edidProductInfo(raw []byte) []byte {
	if len(raw) < 256 || raw[128] != 0x02 {
		return nil
	}
	cta := raw[128:256]
	for offset := 4; offset < int(cta[2]); offset += 1 + int(cta[offset]&0x1F) {
		tag, length := cta[offset]>>5, int(cta[offset]&0x1F)
		if offset+1+length > int(cta[2]) {
			return nil
		}
		if tag == 7 && length >= 1 && cta[offset+1] == 0x21 {
			return cta[offset : offset+1+length]
		}
	}
	return nil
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

func TestEDIDPresetLookup(t *testing.T) {
	p, ok := edidPresetByName("jetkvm, PORTRAIT mode")
	if !ok || p.Name != "JetKVM, Portrait Mode" {
		t.Fatalf("lookup by name: %v %q", ok, p.Name)
	}
	if _, ok := edidPresetByName("no such preset"); ok {
		t.Fatal("an unknown name resolved")
	}
	if got := edidPresetName(""); got != "JetKVM Default" {
		t.Fatalf("empty EDID is %q, want the default", got)
	}
	if got := edidPresetName(strings.ToLower(p.EDID)); got != p.Name {
		t.Fatalf("lower-case EDID gives %q", got)
	}
	if got := edidPresetName("00FFFFFFFFFFFF00"); got != "" {
		t.Fatalf("custom EDID gives %q", got)
	}
}
