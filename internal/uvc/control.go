package uvc

import (
	"encoding/binary"
	"time"
)

const (
	requestTypeClass = 0x20
	requestTypeMask  = 0x60

	reqSetCur  = 0x01
	reqGetCur  = 0x81
	reqGetMin  = 0x82
	reqGetMax  = 0x83
	reqGetRes  = 0x84
	reqGetLen  = 0x85
	reqGetInfo = 0x86
	reqGetDef  = 0x87

	vsProbeControl  = 0x01
	vsCommitControl = 0x02

	vcRequestErrorCodeControl = 0x02

	cameraTerminalID = 1
	processingUnitID = 2

	ctAEModeControl     = 0x02
	puBrightnessControl = 0x02

	infoGet = 0x01

	errNone           = 0x00
	errInvalidUnit    = 0x05
	errInvalidControl = 0x06
	errInvalidRequest = 0x07

	streamingControlSize = 34

	aeModeAuto      = 0x02
	brightnessValue = 128
)

type Frame struct {
	Width     uint16
	Height    uint16
	Intervals []uint32
	MaxSize   uint32
}

type Stream struct {
	Width    int
	Height   int
	Interval time.Duration
	MaxSize  int
}

type Setup struct {
	RequestType uint8
	Request     uint8
	Value       uint16
	Index       uint16
	Length      uint16
}

func parseSetup(b []byte) Setup {
	return Setup{
		RequestType: b[0],
		Request:     b[1],
		Value:       binary.LittleEndian.Uint16(b[2:]),
		Index:       binary.LittleEndian.Uint16(b[4:]),
		Length:      binary.LittleEndian.Uint16(b[6:]),
	}
}

type streamingControl struct {
	hint             uint16
	formatIndex      uint8
	frameIndex       uint8
	frameInterval    uint32
	maxVideoFrame    uint32
	maxPayload       uint32
	clockFrequency   uint32
	framingInfo      uint8
	preferredVersion uint8
	minVersion       uint8
	maxVersion       uint8
}

func (c streamingControl) marshal() []byte {
	b := make([]byte, streamingControlSize)
	binary.LittleEndian.PutUint16(b[0:], c.hint)
	b[2] = c.formatIndex
	b[3] = c.frameIndex
	binary.LittleEndian.PutUint32(b[4:], c.frameInterval)
	binary.LittleEndian.PutUint32(b[18:], c.maxVideoFrame)
	binary.LittleEndian.PutUint32(b[22:], c.maxPayload)
	binary.LittleEndian.PutUint32(b[26:], c.clockFrequency)
	b[30] = c.framingInfo
	b[31] = c.preferredVersion
	b[32] = c.minVersion
	b[33] = c.maxVersion
	return b
}

func unmarshalStreamingControl(b []byte) (streamingControl, bool) {
	if len(b) < 26 {
		return streamingControl{}, false
	}
	return streamingControl{
		hint:          binary.LittleEndian.Uint16(b[0:]),
		formatIndex:   b[2],
		frameIndex:    b[3],
		frameInterval: binary.LittleEndian.Uint32(b[4:]),
	}, true
}

type controls struct {
	frames     []Frame
	maxPayload uint32

	probe     streamingControl
	commit    streamingControl
	errorCode uint8

	pendingSet *Setup
}

func newControls(frames []Frame, maxPayload uint32) *controls {
	c := &controls{frames: frames, maxPayload: maxPayload}
	c.probe = c.fill(1, 0)
	c.commit = c.probe
	return c
}

func (c *controls) fill(frameIndex uint8, interval uint32) streamingControl {
	if frameIndex < 1 {
		frameIndex = 1
	}
	if int(frameIndex) > len(c.frames) {
		frameIndex = uint8(len(c.frames))
	}
	frame := c.frames[frameIndex-1]
	return streamingControl{
		hint:             1,
		formatIndex:      1,
		frameIndex:       frameIndex,
		frameInterval:    nearestInterval(frame.Intervals, interval),
		maxVideoFrame:    frame.MaxSize,
		maxPayload:       c.maxPayload,
		clockFrequency:   48000000,
		framingInfo:      3,
		preferredVersion: 1,
		minVersion:       1,
		maxVersion:       1,
	}
}

func nearestInterval(intervals []uint32, want uint32) uint32 {
	if want == 0 {
		return intervals[0]
	}
	best := intervals[0]
	for _, i := range intervals[1:] {
		if absDiff(i, want) < absDiff(best, want) {
			best = i
		}
	}
	return best
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func (c *controls) stream() Stream {
	frame := c.frames[c.commit.frameIndex-1]
	return Stream{
		Width:    int(frame.Width),
		Height:   int(frame.Height),
		Interval: time.Duration(c.commit.frameInterval) * 100 * time.Nanosecond,
		MaxSize:  int(c.commit.maxVideoFrame),
	}
}

type response struct {
	stall bool
	data  []byte
}

func stall() response { return response{stall: true} }

func reply(data []byte, length uint16) response {
	if int(length) < len(data) {
		data = data[:length]
	}
	return response{data: data}
}

func (c *controls) handleSetup(s Setup, controlIntf, streamingIntf uint8) response {
	c.pendingSet = nil
	if s.RequestType&requestTypeMask != requestTypeClass {
		return stall()
	}
	intf := uint8(s.Index & 0xff)
	entity := uint8(s.Index >> 8)
	selector := uint8(s.Value >> 8)
	var r response
	switch intf {
	case streamingIntf:
		r = c.streamingRequest(s, selector)
	case controlIntf:
		r = c.controlRequest(s, entity, selector)
	default:
		c.errorCode = errInvalidRequest
		return stall()
	}
	if r.stall {
		return r
	}
	if s.Request == reqSetCur {
		pending := s
		c.pendingSet = &pending
		return response{data: make([]byte, s.Length)}
	}
	c.errorCode = errNone
	return r
}

func (c *controls) streamingRequest(s Setup, selector uint8) response {
	if selector != vsProbeControl && selector != vsCommitControl {
		c.errorCode = errInvalidControl
		return stall()
	}
	switch s.Request {
	case reqSetCur:
		return response{}
	case reqGetCur:
		if selector == vsCommitControl {
			return reply(c.commit.marshal(), s.Length)
		}
		return reply(c.probe.marshal(), s.Length)
	case reqGetMin, reqGetDef:
		return reply(c.fill(1, 0).marshal(), s.Length)
	case reqGetMax:
		return reply(c.fill(uint8(len(c.frames)), 1).marshal(), s.Length)
	case reqGetLen:
		return reply([]byte{streamingControlSize, 0}, s.Length)
	case reqGetInfo:
		return reply([]byte{0x03}, s.Length)
	}
	c.errorCode = errInvalidRequest
	return stall()
}

func (c *controls) controlRequest(s Setup, entity, selector uint8) response {
	switch {
	case entity == 0 && selector == vcRequestErrorCodeControl:
		switch s.Request {
		case reqGetCur:
			return reply([]byte{c.errorCode}, s.Length)
		case reqGetInfo:
			return reply([]byte{infoGet}, s.Length)
		}
	case entity == cameraTerminalID && selector == ctAEModeControl:
		switch s.Request {
		case reqGetCur, reqGetDef, reqGetRes:
			return reply([]byte{aeModeAuto}, s.Length)
		case reqGetInfo:
			return reply([]byte{infoGet}, s.Length)
		case reqGetLen:
			return reply([]byte{1, 0}, s.Length)
		}
	case entity == processingUnitID && selector == puBrightnessControl:
		value := []byte{brightnessValue, 0}
		switch s.Request {
		case reqGetCur, reqGetDef, reqGetMin, reqGetMax:
			return reply(value, s.Length)
		case reqGetRes:
			return reply([]byte{1, 0}, s.Length)
		case reqGetInfo:
			return reply([]byte{infoGet}, s.Length)
		case reqGetLen:
			return reply([]byte{2, 0}, s.Length)
		}
	case entity != 0 && entity != cameraTerminalID && entity != processingUnitID:
		c.errorCode = errInvalidUnit
		return stall()
	}
	if s.Request == reqSetCur {
		c.errorCode = errInvalidRequest
		return stall()
	}
	c.errorCode = errInvalidControl
	return stall()
}

func (c *controls) handleData(data []byte) {
	s := c.pendingSet
	c.pendingSet = nil
	if s == nil {
		return
	}
	selector := uint8(s.Value >> 8)
	req, ok := unmarshalStreamingControl(data)
	if !ok {
		return
	}
	ctl := c.fill(req.frameIndex, req.frameInterval)
	switch selector {
	case vsProbeControl:
		c.probe = ctl
	case vsCommitControl:
		c.commit = ctl
	}
}
