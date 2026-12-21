package vnc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"time"
)

const (
	messageSetPixelFormat = 0
	messageSetEncodings   = 2
	messageUpdateRequest  = 3
	messageKeyEvent       = 4
	messagePointerEvent   = 5
	messageCutText        = 6
	messageQEMU           = 255
	qemuExtendedKey       = 0

	maxCutTextBytes = 1 << 20
	maxEncodings    = 1024
	tapInterval     = 10 * time.Millisecond
	rawRestFactor   = 2

	pointerButtons    = 0x07
	pointerWheelUp    = 0x08
	pointerWheelDown  = 0x10
	pointerWheelLeft  = 0x20
	pointerWheelRight = 0x40
	absoluteMax       = 32767
)

var errSizeChanged = errors.New("the screen size changed and the viewer cannot follow")

type clientEncodings struct {
	tight       bool
	jpeg        bool
	h264        bool
	preferH264  bool
	desktopSize bool
	extendedKey bool
	ledState    bool
	quality     int
}

type h264Frame struct {
	data  []byte
	reset bool
}

type client struct {
	server    *Server
	conn      net.Conn
	rw        *bufio.ReadWriter
	ip        string
	encrypted bool

	devicePassword bool

	wake chan struct{}
	done chan struct{}

	format          pixelFormat
	encodings       clientEncodings
	width           int
	height          int
	started         bool
	requested       bool
	full            bool
	sequence        uint64
	queue           []h264Frame
	queueBytes      int
	synced          bool
	resyncAt        time.Time
	overflows       int
	extendedKeySent bool
	ledsSent        bool
	leds            byte

	previous *image.YCbCr

	keyboard Keyboard
	buttons  byte
	pointerX int
	pointerY int
}

type update struct {
	width       int
	height      int
	resize      bool
	extendedKey bool
	leds        bool
	ledState    byte
	mode        Mode
	full        bool
	format      pixelFormat
	frame       *jpegFrame
	video       []h264Frame
}

func parseEncodings(list []int32) clientEncodings {
	encodings := clientEncodings{quality: defaultQuality}
	for _, encoding := range list {
		switch {
		case encoding == encodingTight:
			encodings.tight = true
		case encoding == encodingH264:
			encodings.h264 = true
			encodings.preferH264 = !encodings.tight
		case encoding == encodingDesktopSize:
			encodings.desktopSize = true
		case encoding == encodingExtendedKey:
			encodings.extendedKey = true
		case encoding == encodingLEDState:
			encodings.ledState = true
		case encoding >= encodingQualityLow && encoding <= encodingQualityHigh:
			encodings.jpeg = true
			encodings.quality = int(encoding - encodingQualityLow)
		}
	}
	return encodings
}

func (c *client) mode(screen Screen) Mode {
	jpeg := c.encodings.tight && c.encodings.jpeg && c.format.BitsPerPixel > 8
	switch {
	case screen.Signal && screen.H264 && c.encodings.h264 && c.overflows < h264Overflows && (c.encodings.preferH264 || !jpeg):
		return ModeH264
	case jpeg:
		return ModeJPEG
	}
	return ModeRaw
}

func (c *client) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *client) run() error {
	if err := c.init(); err != nil {
		_ = c.conn.Close()
		return err
	}
	_ = c.conn.SetDeadline(time.Time{})

	writeErr := make(chan error, 1)
	go func() {
		err := c.writeLoop()
		_ = c.conn.Close()
		writeErr <- err
	}()

	err := c.readLoop()
	_ = c.conn.Close()
	close(c.done)
	if failure := <-writeErr; failure != nil {
		err = failure
	}

	input := c.server.opts.Input
	for _, report := range c.keyboard.ReleaseAll() {
		input.Keyboard(report.Modifier, report.Keys[:])
	}
	if c.buttons&pointerButtons != 0 {
		input.Pointer(c.pointerX, c.pointerY, 0)
	}
	return err
}

func (c *client) init() error {
	name := c.server.opts.Name()
	_ = binary.Write(c.rw, binary.BigEndian, [2]uint16{uint16(c.width), uint16(c.height)})
	_ = binary.Write(c.rw, binary.BigEndian, serverPixelFormat)
	writeString(c.rw, name)
	return c.rw.Flush()
}

func (c *client) readLoop() error {
	reader := c.rw.Reader
	server := c.server
	for {
		kind, err := reader.ReadByte()
		if err != nil {
			return err
		}
		switch kind {
		case messageSetPixelFormat:
			var message struct {
				_      [3]byte
				Format pixelFormat
			}
			if err := binary.Read(reader, binary.BigEndian, &message); err != nil {
				return err
			}
			if !message.Format.valid() {
				return errors.New("viewer asked for a pixel format that is not supported")
			}
			server.mu.Lock()
			before := c.mode(server.screen)
			c.format, c.full = message.Format, true
			modeChanged := c.mode(server.screen) != before
			if modeChanged {
				c.queue, c.queueBytes, c.synced = nil, 0, false
			}
			server.mu.Unlock()
			if modeChanged {
				server.apply(false)
				server.changed()
			}
			c.poke()

		case messageSetEncodings:
			var header struct {
				_     byte
				Count uint16
			}
			if err := binary.Read(reader, binary.BigEndian, &header); err != nil {
				return err
			}
			if header.Count > maxEncodings {
				return errors.New("viewer sent too many encodings")
			}
			list := make([]int32, header.Count)
			if err := binary.Read(reader, binary.BigEndian, list); err != nil {
				return err
			}
			server.mu.Lock()
			before, quality := c.mode(server.screen), c.encodings.quality
			c.encodings = parseEncodings(list)
			modeChanged := c.mode(server.screen) != before
			if modeChanged {
				c.queue, c.queueBytes, c.synced, c.full = nil, 0, false, true
			}
			qualityChanged := c.encodings.quality != quality
			server.mu.Unlock()
			if modeChanged || qualityChanged {
				server.apply(false)
			}
			if modeChanged {
				server.changed()
			}
			c.poke()

		case messageUpdateRequest:
			var request struct {
				Incremental         uint8
				X, Y, Width, Height uint16
			}
			if err := binary.Read(reader, binary.BigEndian, &request); err != nil {
				return err
			}
			server.mu.Lock()
			first := !c.started
			c.started, c.requested = true, true
			c.full = c.full || request.Incremental == 0
			server.mu.Unlock()
			if first {
				server.apply(false)
			}
			c.poke()

		case messageKeyEvent:
			var event struct {
				Down   uint8
				_      uint16
				Keysym uint32
			}
			if err := binary.Read(reader, binary.BigEndian, &event); err != nil {
				return err
			}
			c.key(event.Down != 0, event.Keysym, 0)

		case messagePointerEvent:
			var event struct {
				Mask uint8
				X, Y uint16
			}
			if err := binary.Read(reader, binary.BigEndian, &event); err != nil {
				return err
			}
			c.pointer(event.Mask, int(event.X), int(event.Y))

		case messageCutText:
			var header struct {
				_      [3]byte
				Length int32
			}
			if err := binary.Read(reader, binary.BigEndian, &header); err != nil {
				return err
			}
			length := int64(header.Length)
			if length < 0 {
				length = -length
			}
			if length > maxCutTextBytes {
				return errors.New("viewer sent too much clipboard text")
			}
			if _, err := io.CopyN(io.Discard, reader, length); err != nil {
				return err
			}

		case messageQEMU:
			var event struct {
				Kind     uint8
				Down     uint16
				Keysym   uint32
				Scancode uint32
			}
			if err := binary.Read(reader, binary.BigEndian, &event); err != nil {
				return err
			}
			if event.Kind != qemuExtendedKey {
				return fmt.Errorf("unknown QEMU message %d", event.Kind)
			}
			c.key(event.Down != 0, event.Keysym, event.Scancode)

		default:
			return fmt.Errorf("unknown message %d", kind)
		}
	}
}

func (c *client) key(down bool, keysym, scancode uint32) {
	server := c.server
	var reports []Report
	handled := false
	if scancode != 0 {
		reports, handled = c.keyboard.Scancode(down, scancode)
	}
	if !handled {
		server.mu.Lock()
		capsLock := server.leds&ledCapsLock != 0
		server.mu.Unlock()
		reports = c.keyboard.Keysym(down, keysym, server.opts.Input.Layout(), capsLock)
	}
	for i, report := range reports {
		if i > 0 {
			time.Sleep(tapInterval)
		}
		server.opts.Input.Keyboard(report.Modifier, report.Keys[:])
	}
}

func (c *client) pointer(mask byte, x, y int) {
	server := c.server
	server.mu.Lock()
	width, height := c.width, c.height
	server.mu.Unlock()

	c.pointerX = absolute(x, width)
	c.pointerY = absolute(y, height)
	buttons := mask&0x01 | mask&0x04>>1 | mask&0x02<<1
	input := server.opts.Input
	input.Pointer(c.pointerX, c.pointerY, buttons)

	pressed := mask &^ c.buttons
	if pressed&pointerWheelUp != 0 {
		input.Wheel(1, 0)
	}
	if pressed&pointerWheelDown != 0 {
		input.Wheel(-1, 0)
	}
	if pressed&pointerWheelLeft != 0 {
		input.Wheel(0, -1)
	}
	if pressed&pointerWheelRight != 0 {
		input.Wheel(0, 1)
	}
	c.buttons = mask
}

func absolute(position, size int) int {
	if size <= 1 {
		return 0
	}
	return min(max(position, 0), size-1) * absoluteMax / (size - 1)
}

func (c *client) writeLoop() error {
	for {
		select {
		case <-c.done:
			return nil
		case <-c.wake:
		}
		for {
			started := time.Now()
			plan, ok, err := c.plan()
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			sent, err := c.send(plan)
			if err != nil {
				return err
			}
			if !sent {
				break
			}
			if plan.mode == ModeRaw && plan.frame != nil {
				select {
				case <-c.done:
					return nil
				case <-time.After(rawRestFactor * time.Since(started)):
				}
			}
		}
	}
}

func (c *client) plan() (update, bool, error) {
	server := c.server
	server.mu.Lock()
	defer server.mu.Unlock()

	screen := server.screen
	plan := update{width: screen.Width, height: screen.Height, mode: c.mode(screen), format: c.format}
	if !c.requested {
		return plan, false, nil
	}
	if screen.Width != c.width || screen.Height != c.height {
		if !c.encodings.desktopSize {
			return plan, false, errSizeChanged
		}
		c.width, c.height = screen.Width, screen.Height
		c.queue, c.queueBytes, c.synced, c.full = nil, 0, false, true
		c.requested = false
		plan.resize = true
		return plan, true, nil
	}

	if c.encodings.extendedKey && !c.extendedKeySent {
		plan.extendedKey = true
	}
	if c.encodings.ledState && (!c.ledsSent || c.leds != server.leds) {
		plan.leds, plan.ledState = true, server.leds
	}
	if plan.mode == ModeH264 {
		plan.video = c.queue
	} else if frame := server.frame; frame != nil && (frame.sequence != c.sequence || c.full) {
		plan.frame = frame
	}
	if !plan.extendedKey && !plan.leds && plan.frame == nil && len(plan.video) == 0 {
		return plan, false, nil
	}

	plan.full = c.full
	c.requested, c.full = false, false
	c.queue, c.queueBytes = nil, 0
	if plan.frame != nil {
		c.sequence = plan.frame.sequence
	}
	if plan.extendedKey {
		c.extendedKeySent = true
	}
	if plan.leds {
		c.ledsSent, c.leds = true, plan.ledState
	}
	return plan, true, nil
}

func (c *client) send(plan update) (bool, error) {
	w := c.rw.Writer
	rectangles := len(plan.video)
	if plan.resize || plan.extendedKey {
		rectangles++
	}
	if plan.leds {
		rectangles++
	}

	var frame *image.YCbCr
	var areas []image.Rectangle
	if plan.mode != ModeRaw {
		c.previous = nil
	}
	switch {
	case plan.frame == nil:
	case plan.mode == ModeJPEG:
		rectangles++
	default:
		decoded, err := decodeFrame(plan.frame.data)
		if err != nil {
			return false, err
		}
		if plan.full {
			c.previous = nil
		}
		frame = decoded
		areas = changedRectangles(frame, c.previous)
		c.previous = frame
		rectangles += len(areas)
	}
	if rectangles == 0 {
		c.server.mu.Lock()
		c.requested = true
		c.server.mu.Unlock()
		return false, nil
	}

	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	writeUpdateHeader(w, rectangles)
	if plan.resize {
		writeRectangle(w, 0, 0, plan.width, plan.height, encodingDesktopSize)
	}
	if plan.extendedKey {
		writeRectangle(w, 0, 0, plan.width, plan.height, encodingExtendedKey)
	}
	if plan.leds {
		writeRectangle(w, 0, 0, 0, 0, encodingLEDState)
		_ = w.WriteByte(plan.ledState)
	}
	for _, video := range plan.video {
		if err := writeH264(w, plan.width, plan.height, video.data, video.reset); err != nil {
			return false, err
		}
	}
	if plan.frame != nil && plan.mode == ModeJPEG {
		if err := writeTightJPEG(w, plan.width, plan.height, plan.frame.data); err != nil {
			return false, err
		}
	}
	for _, area := range areas {
		if err := writeRaw(w, frame, area, plan.format); err != nil {
			return false, err
		}
	}
	return true, w.Flush()
}
