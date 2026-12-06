package uvc

import (
	"encoding/binary"
	"testing"
	"time"
)

const (
	testControlIntf   = 4
	testStreamingIntf = 5
	testMaxPayload    = 1024
)

var testFrames = []Frame{
	{Width: 1280, Height: 720, Intervals: []uint32{333333, 666666}, MaxSize: 1280 * 720 / 2},
	{Width: 640, Height: 480, Intervals: []uint32{333333, 666666}, MaxSize: 640 * 480 / 2},
	{Width: 1920, Height: 1080, Intervals: []uint32{333333, 666666}, MaxSize: 1920 * 1080 / 2},
}

func classSetup(request uint8, selector uint8, intf uint8, entity uint8, length uint16) Setup {
	requestType := uint8(0x21)
	if request&0x80 != 0 {
		requestType = 0xA1
	}
	return Setup{
		RequestType: requestType,
		Request:     request,
		Value:       uint16(selector) << 8,
		Index:       uint16(entity)<<8 | uint16(intf),
		Length:      length,
	}
}

func probeRequest(frameIndex uint8, interval uint32) []byte {
	b := make([]byte, streamingControlSize)
	binary.LittleEndian.PutUint16(b[0:], 1)
	b[2] = 1
	b[3] = frameIndex
	binary.LittleEndian.PutUint32(b[4:], interval)
	return b
}

func setCur(t *testing.T, c *controls, selector uint8, data []byte) {
	t.Helper()
	r := c.handleSetup(classSetup(reqSetCur, selector, testStreamingIntf, 0, uint16(len(data))), testControlIntf, testStreamingIntf)
	if r.stall || len(r.data) != len(data) {
		t.Fatalf("SET_CUR selector %d: stall %v, data stage %d bytes, want %d", selector, r.stall, len(r.data), len(data))
	}
	c.handleData(data)
}

func getCur(t *testing.T, c *controls, selector uint8, length uint16) []byte {
	t.Helper()
	r := c.handleSetup(classSetup(reqGetCur, selector, testStreamingIntf, 0, length), testControlIntf, testStreamingIntf)
	if r.stall {
		t.Fatalf("GET_CUR selector %d stalled", selector)
	}
	return r.data
}

func TestNegotiationCommitsTheRequestedFrame(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	setCur(t, c, vsProbeControl, probeRequest(3, 666666))
	if s := c.stream(); s.Width != 1280 {
		t.Fatalf("stream width %d after a probe, want the default 1280", s.Width)
	}
	probe := getCur(t, c, vsProbeControl, streamingControlSize)
	if probe[3] != 3 || binary.LittleEndian.Uint32(probe[4:]) != 666666 {
		t.Fatalf("probe: frame %d interval %d, want 3 and 666666", probe[3], binary.LittleEndian.Uint32(probe[4:]))
	}
	if got := binary.LittleEndian.Uint32(probe[18:]); got != 1920*1080/2 {
		t.Fatalf("probe: max video frame size %d, want %d", got, 1920*1080/2)
	}
	if got := binary.LittleEndian.Uint32(probe[22:]); got != testMaxPayload {
		t.Fatalf("probe: max payload %d, want %d", got, testMaxPayload)
	}
	setCur(t, c, vsCommitControl, probe)
	want := Stream{Width: 1920, Height: 1080, Interval: 66666600 * time.Nanosecond, MaxSize: 1920 * 1080 / 2}
	if got := c.stream(); got != want {
		t.Fatalf("stream %+v, want %+v", got, want)
	}
	if commit := getCur(t, c, vsCommitControl, streamingControlSize); commit[3] != 3 {
		t.Fatalf("GET_CUR commit: frame %d, want 3", commit[3])
	}
}

func TestNegotiationCorrectsUnsupportedValues(t *testing.T) {
	cases := []struct {
		name         string
		frameIndex   uint8
		interval     uint32
		wantFrame    uint8
		wantInterval uint32
	}{
		{"interval between two supported ones", 2, 400000, 2, 333333},
		{"interval longer than any supported one", 2, 10000000, 2, 666666},
		{"interval zero", 1, 0, 1, 333333},
		{"frame index zero", 0, 333333, 1, 333333},
		{"frame index past the last frame", 9, 333333, 3, 333333},
	}
	for _, tc := range cases {
		c := newControls(testFrames, testMaxPayload)
		setCur(t, c, vsProbeControl, probeRequest(tc.frameIndex, tc.interval))
		probe := getCur(t, c, vsProbeControl, streamingControlSize)
		if probe[3] != tc.wantFrame || binary.LittleEndian.Uint32(probe[4:]) != tc.wantInterval {
			t.Errorf("%s: frame %d interval %d, want %d and %d", tc.name, probe[3], binary.LittleEndian.Uint32(probe[4:]), tc.wantFrame, tc.wantInterval)
		}
	}
}

func TestNegotiationAcceptsUVC10ControlLength(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	if got := getCur(t, c, vsProbeControl, 26); len(got) != 26 {
		t.Fatalf("GET_CUR with wLength 26 returned %d bytes", len(got))
	}
	setCur(t, c, vsCommitControl, probeRequest(2, 333333)[:26])
	if s := c.stream(); s.Width != 640 || s.Height != 480 {
		t.Fatalf("stream %dx%d, want 640x480", s.Width, s.Height)
	}
}

func TestNegotiationRangeRequests(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	for _, tc := range []struct {
		request   uint8
		wantFrame uint8
	}{{reqGetMin, 1}, {reqGetDef, 1}, {reqGetMax, 3}} {
		r := c.handleSetup(classSetup(tc.request, vsProbeControl, testStreamingIntf, 0, streamingControlSize), testControlIntf, testStreamingIntf)
		if r.stall || len(r.data) != streamingControlSize || r.data[3] != tc.wantFrame {
			t.Errorf("request %#x: stall %v, %d bytes, frame %d; want frame %d", tc.request, r.stall, len(r.data), r.data, tc.wantFrame)
		}
	}
	r := c.handleSetup(classSetup(reqGetLen, vsProbeControl, testStreamingIntf, 0, 2), testControlIntf, testStreamingIntf)
	if r.stall || binary.LittleEndian.Uint16(r.data) != streamingControlSize {
		t.Fatalf("GET_LEN: stall %v data %v", r.stall, r.data)
	}
}

func TestDataStageWithoutSetCurChangesNothing(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	c.handleData(probeRequest(3, 333333))
	c.handleSetup(classSetup(reqGetCur, vsCommitControl, testStreamingIntf, 0, streamingControlSize), testControlIntf, testStreamingIntf)
	c.handleData(probeRequest(3, 333333))
	if s := c.stream(); s.Width != 1280 {
		t.Fatalf("stream width %d, want the default 1280", s.Width)
	}
}

func TestShortControlDataIsIgnored(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	r := c.handleSetup(classSetup(reqSetCur, vsCommitControl, testStreamingIntf, 0, 4), testControlIntf, testStreamingIntf)
	if r.stall {
		t.Fatal("SET_CUR stalled")
	}
	c.handleData([]byte{1, 0, 1, 3})
	if s := c.stream(); s.Width != 1280 {
		t.Fatalf("stream width %d after a 4-byte commit, want the default 1280", s.Width)
	}
}

func errorCode(t *testing.T, c *controls) uint8 {
	t.Helper()
	r := c.handleSetup(classSetup(reqGetCur, vcRequestErrorCodeControl, testControlIntf, 0, 1), testControlIntf, testStreamingIntf)
	if r.stall || len(r.data) != 1 {
		t.Fatalf("GET_CUR request error code: stall %v data %v", r.stall, r.data)
	}
	return r.data[0]
}

func TestRejectedRequestsStallAndSetTheErrorCode(t *testing.T) {
	cases := []struct {
		name  string
		setup Setup
		want  uint8
	}{
		{"unknown unit", classSetup(reqGetCur, 1, testControlIntf, 9, 1), errInvalidUnit},
		{"unknown streaming control", classSetup(reqGetCur, 7, testStreamingIntf, 0, 1), errInvalidControl},
		{"read-only brightness", classSetup(reqSetCur, puBrightnessControl, testControlIntf, processingUnitID, 2), errInvalidRequest},
		{"read-only exposure mode", classSetup(reqSetCur, ctAEModeControl, testControlIntf, cameraTerminalID, 1), errInvalidRequest},
		{"unknown processing unit control", classSetup(reqGetCur, 9, testControlIntf, processingUnitID, 2), errInvalidControl},
	}
	for _, tc := range cases {
		c := newControls(testFrames, testMaxPayload)
		if r := c.handleSetup(tc.setup, testControlIntf, testStreamingIntf); !r.stall {
			t.Errorf("%s: did not stall", tc.name)
			continue
		}
		if got := errorCode(t, c); got != tc.want {
			t.Errorf("%s: error code %#x, want %#x", tc.name, got, tc.want)
		}
		getCur(t, c, vsProbeControl, streamingControlSize)
		if got := errorCode(t, c); got != errNone {
			t.Errorf("%s: error code %#x after a good request, want 0", tc.name, got)
		}
	}
}

func TestRequestsOutsideTheCameraStall(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	standard := Setup{RequestType: 0x80, Request: 0x06, Value: 0x0100, Length: 18}
	if r := c.handleSetup(standard, testControlIntf, testStreamingIntf); !r.stall {
		t.Error("a standard request did not stall")
	}
	other := classSetup(reqGetCur, vsProbeControl, 7, 0, streamingControlSize)
	if r := c.handleSetup(other, testControlIntf, testStreamingIntf); !r.stall {
		t.Error("a request for another interface did not stall")
	}
}

func TestReadOnlyControlsReportTheirValues(t *testing.T) {
	c := newControls(testFrames, testMaxPayload)
	r := c.handleSetup(classSetup(reqGetCur, ctAEModeControl, testControlIntf, cameraTerminalID, 1), testControlIntf, testStreamingIntf)
	if r.stall || len(r.data) != 1 || r.data[0] != aeModeAuto {
		t.Errorf("exposure mode: stall %v data %v", r.stall, r.data)
	}
	r = c.handleSetup(classSetup(reqGetInfo, puBrightnessControl, testControlIntf, processingUnitID, 1), testControlIntf, testStreamingIntf)
	if r.stall || len(r.data) != 1 || r.data[0] != infoGet {
		t.Errorf("brightness GET_INFO: stall %v data %v, want only GET support", r.stall, r.data)
	}
}

func TestParseSetup(t *testing.T) {
	s := parseSetup([]byte{0xA1, 0x81, 0x00, 0x01, 0x05, 0x00, 0x22, 0x00})
	want := Setup{RequestType: 0xA1, Request: reqGetCur, Value: 0x0100, Index: 0x0005, Length: 34}
	if s != want {
		t.Fatalf("parsed %+v, want %+v", s, want)
	}
}
