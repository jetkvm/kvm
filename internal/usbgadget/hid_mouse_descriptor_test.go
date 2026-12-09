package usbgadget

import (
	"fmt"
	"strconv"
	"testing"
)

type hidUsage struct {
	page uint32
	id   uint32
}

type hidCollection struct {
	kind  byte
	usage hidUsage
}

type hidInputField struct {
	reportID    byte
	bitOffset   int
	bitSize     int
	usage       hidUsage
	constant    bool
	relative    bool
	collections []hidCollection
}

type hidDescriptorLayout struct {
	fields     []hidInputField
	reportBits map[byte]int
}

func parseHidDescriptor(t *testing.T, desc []byte) hidDescriptorLayout {
	t.Helper()
	layout := hidDescriptorLayout{reportBits: map[byte]int{}}
	var usagePage uint32
	var reportSize, reportCount int
	var reportID byte
	var usages []hidUsage
	var usageMin, usageMax uint32
	var hasRange bool
	var collections []hidCollection

	usageOf := func(v uint32, size int) hidUsage {
		if size == 4 {
			return hidUsage{v >> 16, v & 0xffff}
		}
		return hidUsage{usagePage, v}
	}
	resetLocals := func() {
		usages, hasRange = nil, false
	}

	for i := 0; i < len(desc); {
		prefix := desc[i]
		size := int(prefix & 0x03)
		if size == 3 {
			size = 4
		}
		if i+1+size > len(desc) {
			t.Fatalf("item at %d runs past the descriptor", i)
		}
		var value uint32
		for b := 0; b < size; b++ {
			value |= uint32(desc[i+1+b]) << (8 * b)
		}
		tag := prefix & 0xfc
		switch tag {
		case 0x04:
			usagePage = value
		case 0x74:
			reportSize = int(value)
		case 0x94:
			reportCount = int(value)
		case 0x84:
			reportID = byte(value)
		case 0x08:
			usages = append(usages, usageOf(value, size))
		case 0x18:
			usageMin, hasRange = value, true
		case 0x28:
			usageMax = value
		case 0xa0:
			c := hidCollection{kind: byte(value)}
			if len(usages) > 0 {
				c.usage = usages[0]
			}
			collections = append(collections, c)
			resetLocals()
		case 0xc0:
			collections = collections[:len(collections)-1]
			resetLocals()
		case 0x80:
			list := usages
			if hasRange {
				list = nil
				for u := usageMin; u <= usageMax; u++ {
					list = append(list, hidUsage{usagePage, u})
				}
			}
			for n := 0; n < reportCount; n++ {
				f := hidInputField{
					reportID:    reportID,
					bitOffset:   layout.reportBits[reportID],
					bitSize:     reportSize,
					constant:    value&0x01 != 0,
					relative:    value&0x04 != 0,
					collections: append([]hidCollection(nil), collections...),
				}
				if len(list) > 0 {
					f.usage = list[min(n, len(list)-1)]
				}
				layout.fields = append(layout.fields, f)
				layout.reportBits[reportID] += reportSize
			}
			resetLocals()
		case 0x14, 0x24, 0x34, 0x44:
		default:
			t.Fatalf("unexpected item 0x%02x at %d", prefix, i)
		}
		i += 1 + size
	}
	if len(collections) != 0 {
		t.Fatalf("%d collections left open", len(collections))
	}
	return layout
}

func (l hidDescriptorLayout) reportFields(id byte) []hidInputField {
	var out []hidInputField
	for _, f := range l.fields {
		if f.reportID == id {
			out = append(out, f)
		}
	}
	return out
}

func (l hidDescriptorLayout) reportLength(id byte) int {
	return 1 + (l.reportBits[id]+7)/8
}

func describeField(f hidInputField) string {
	kind := "data"
	if f.constant {
		kind = "const"
	}
	if f.relative {
		kind += ",rel"
	}
	return fmt.Sprintf("bit %d size %d usage %02x:%02x %s", f.bitOffset, f.bitSize, f.usage.page, f.usage.id, kind)
}

const (
	hidPageDesktop   = 0x01
	hidPageButton    = 0x09
	hidPageDigitizer = 0x0d
)

func TestAbsoluteMouseDescriptorReportLengths(t *testing.T) {
	layout := parseHidDescriptor(t, absoluteMouseCombinedReportDesc)
	want := map[byte]int{1: 6, 2: 3, 3: 4}
	longest := 0
	for id, length := range want {
		if got := layout.reportLength(id); got != length {
			t.Errorf("report %d is %d bytes, want %d", id, got, length)
		}
		longest = max(longest, length)
	}
	if len(layout.reportBits) != len(want) {
		t.Errorf("descriptor declares reports %v", layout.reportBits)
	}
	if got := absoluteMouseConfig.attrs["report_length"]; got != strconv.Itoa(longest) {
		t.Errorf("report_length = %s, want %d", got, longest)
	}
}

func TestAbsoluteMouseReportCarriesOnlyTheLeftButtonInAStylusCollection(t *testing.T) {
	layout := parseHidDescriptor(t, absoluteMouseCombinedReportDesc)
	var got []string
	for _, f := range layout.reportFields(1) {
		if f.usage == (hidUsage{}) {
			continue
		}
		got = append(got, describeField(f))
		inStylus := false
		for _, c := range f.collections {
			if c.kind == 0x02 && c.usage == (hidUsage{hidPageDigitizer, 0x20}) {
				inStylus = true
			}
		}
		if !inStylus {
			t.Errorf("%s is outside the Digitizer Stylus collection", describeField(f))
		}
		if top := f.collections[0]; top.usage != (hidUsage{hidPageDesktop, 0x02}) {
			t.Errorf("%s belongs to application %v, want Mouse", describeField(f), top.usage)
		}
	}
	want := []string{
		"bit 0 size 1 usage 09:01 data",
		"bit 1 size 1 usage 0d:32 const",
		"bit 8 size 16 usage 01:30 data",
		"bit 24 size 16 usage 01:31 data",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("report 1 fields:\n%v\nwant\n%v", got, want)
	}
}

func (l hidDescriptorLayout) decode(t *testing.T, report []byte) map[hidUsage]int {
	t.Helper()
	if len(report) != l.reportLength(report[0]) {
		t.Fatalf("report %v is %d bytes, the descriptor says %d", report, len(report), l.reportLength(report[0]))
	}
	values := map[hidUsage]int{}
	for _, f := range l.reportFields(report[0]) {
		v := 0
		for b := 0; b < f.bitSize; b++ {
			bit := f.bitOffset + b
			if report[1+bit/8]&(1<<(bit%8)) != 0 {
				v |= 1 << b
			}
		}
		if f.relative && v >= 1<<(f.bitSize-1) {
			v -= 1 << f.bitSize
		}
		if f.usage != (hidUsage{}) {
			values[f.usage] = v
		}
	}
	return values
}

func TestAbsoluteMouseReportsDecodeToTheRequestedState(t *testing.T) {
	layout := parseHidDescriptor(t, absoluteMouseCombinedReportDesc)
	u, absR, _ := mouseReleaseGadget(t, Devices{AbsoluteMouse: true})
	if err := u.AbsMouseReport(0x1234, 0x0567, 0x07); err != nil {
		t.Fatal(err)
	}
	position := readReport(t, absR, 6)
	others := readReport(t, absR, 4)
	expectNoReport(t, absR)

	want := map[hidUsage]int{
		{hidPageButton, 1}:       1,
		{hidPageDigitizer, 0x32}: 1,
		{hidPageDesktop, 0x30}:   0x1234,
		{hidPageDesktop, 0x31}:   0x0567,
	}
	if got := layout.decode(t, position); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("report 1 decodes to %v, want %v", got, want)
	}
	want = map[hidUsage]int{
		{hidPageButton, 1}: 0, {hidPageButton, 2}: 1, {hidPageButton, 3}: 1,
		{hidPageButton, 4}: 0, {hidPageButton, 5}: 0,
		{hidPageDesktop, 0x30}: 0, {hidPageDesktop, 0x31}: 0,
	}
	if got := layout.decode(t, others); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("report 3 decodes to %v, want %v", got, want)
	}

	if err := u.RelMouseReport(-3, 4, 0x01); err != nil {
		t.Fatal(err)
	}
	release := readReport(t, absR, 6)
	motion := readReport(t, absR, 4)
	if got := layout.decode(t, release); got[hidUsage{hidPageButton, 1}] != 0 || got[hidUsage{hidPageDesktop, 0x30}] != 0x1234 {
		t.Errorf("report 1 before relative input decodes to %v, want the left button up at the last position", got)
	}
	want = map[hidUsage]int{
		{hidPageButton, 1}: 1, {hidPageButton, 2}: 0, {hidPageButton, 3}: 0,
		{hidPageButton, 4}: 0, {hidPageButton, 5}: 0,
		{hidPageDesktop, 0x30}: -3, {hidPageDesktop, 0x31}: 4,
	}
	if got := layout.decode(t, motion); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("report 3 decodes to %v, want %v", got, want)
	}
}
