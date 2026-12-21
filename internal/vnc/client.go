package vnc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"sync/atomic"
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
	deadlineRefresh = time.Second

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
	buf    FrameBuffer
	data   []byte
	framed []byte // optional pre-framed [4B update][12B rect][8B h264 hdr][data]
	width  int
	height int
	reset  bool
}

func releaseH264Queue(queue []h264Frame) {
	for i := range queue {
		if queue[i].buf != nil {
			queue[i].buf.Release()
			queue[i].buf = nil
		}
	}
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
	dims            atomic.Uint64
	started         bool
	requested       bool
	requestedFlag   atomic.Bool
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

	lastDeadline time.Time
	previous     *image.YCbCr
	rawScratch   []byte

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

func (u *update) release() {
	u.frame.release()
	u.frame = nil
	releaseH264Queue(u.video)
	u.video = nil
}

func (c *client) setDims(width, height int) {
	c.dims.Store(uint64(uint32(width))<<32 | uint64(uint32(height)))
}

func (c *client) getDims() (int, int) {
	v := c.dims.Load()
	return int(uint32(v >> 32)), int(uint32(v))
}

func (c *client) clearQueueLocked() {
	if len(c.queue) > 0 {
		releaseH264Queue(c.queue)
		c.queue = nil
	}
	c.queueBytes = 0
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

func (c *client) hasWorkLocked(server *Server) bool {
	if !c.requested {
		return false
	}
	screen := server.screen
	if screen.Width != c.width || screen.Height != c.height {
		return true
	}
	if c.encodings.extendedKey && !c.extendedKeySent {
		return true
	}
	if c.encodings.ledState && (!c.ledsSent || c.leds != server.leds) {
		return true
	}
	if c.mode(screen) == ModeH264 {
		return len(c.queue) > 0
	}
	return server.frame != nil && (server.frame.sequence != c.sequence || c.full)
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
	var hdr [20]byte
	binary.BigEndian.PutUint16(hdr[0:2], uint16(c.width))
	binary.BigEndian.PutUint16(hdr[2:4], uint16(c.height))
	putPixelFormat(hdr[4:20], serverPixelFormat)
	_, _ = c.rw.Write(hdr[:])
	writeString(c.rw, name)
	return c.rw.Flush()
}

func (c *client) readLoop() error {
	reader := c.rw.Reader
	server := c.server
	var buf [20]byte

	for {
		kind, err := reader.ReadByte()
		if err != nil {
			return err
		}
		switch kind {
		case messageSetPixelFormat:
			if _, err := io.ReadFull(reader, buf[:19]); err != nil {
				return err
			}
			format := parsePixelFormat(buf[3:19])
			if !format.valid() {
				return errors.New("viewer asked for a pixel format that is not supported")
			}
			server.mu.Lock()
			before := c.mode(server.screen)
			c.format, c.full = format, true
			modeChanged := c.mode(server.screen) != before
			if modeChanged {
				c.clearQueueLocked()
				c.synced = false
				server.recountClientsLocked()
			}
			wake := c.hasWorkLocked(server)
			server.mu.Unlock()
			if modeChanged {
				server.apply(false)
				server.changed()
			}
			if wake {
				c.poke()
			}

		case messageSetEncodings:
			if _, err := io.ReadFull(reader, buf[:3]); err != nil {
				return err
			}
			count := int(binary.BigEndian.Uint16(buf[1:3]))
			if count > maxEncodings {
				return errors.New("viewer sent too many encodings")
			}
			raw := make([]byte, count*4)
			if _, err := io.ReadFull(reader, raw); err != nil {
				return err
			}
			list := make([]int32, count)
			for i := 0; i < count; i++ {
				list[i] = int32(binary.BigEndian.Uint32(raw[i*4 : i*4+4]))
			}
			server.mu.Lock()
			before, quality := c.mode(server.screen), c.encodings.quality
			c.encodings = parseEncodings(list)
			modeChanged := c.mode(server.screen) != before
			if modeChanged {
				c.clearQueueLocked()
				c.synced, c.full = false, true
				server.recountClientsLocked()
			}
			qualityChanged := c.encodings.quality != quality
			wake := c.hasWorkLocked(server)
			server.mu.Unlock()
			if modeChanged || qualityChanged {
				server.apply(false)
			}
			if modeChanged {
				server.changed()
			}
			if wake {
				c.poke()
			}

		case messageUpdateRequest:
			if _, err := io.ReadFull(reader, buf[:9]); err != nil {
				return err
			}
			incremental := buf[0]
			server.mu.Lock()
			first := !c.started
			c.started, c.requested = true, true
			c.requestedFlag.Store(true)
			c.full = c.full || incremental == 0
			wake := c.hasWorkLocked(server)
			server.mu.Unlock()
			if first {
				server.apply(false)
			}
			if wake {
				c.poke()
			}

		case messageKeyEvent:
			if _, err := io.ReadFull(reader, buf[:7]); err != nil {
				return err
			}
			down := buf[0] != 0
			keysym := binary.BigEndian.Uint32(buf[3:7])
			c.key(down, keysym, 0)

		case messagePointerEvent:
			if _, err := io.ReadFull(reader, buf[:5]); err != nil {
				return err
			}
			mask := buf[0]
			x := int(binary.BigEndian.Uint16(buf[1:3]))
			y := int(binary.BigEndian.Uint16(buf[3:5]))
			c.pointer(mask, x, y)

		case messageCutText:
			if _, err := io.ReadFull(reader, buf[:7]); err != nil {
				return err
			}
			length := int64(int32(binary.BigEndian.Uint32(buf[3:7])))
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
			if _, err := io.ReadFull(reader, buf[:11]); err != nil {
				return err
			}
			subkind := buf[0]
			if subkind != qemuExtendedKey {
				return fmt.Errorf("unknown QEMU message %d", subkind)
			}
			down := binary.BigEndian.Uint16(buf[1:3]) != 0
			keysym := binary.BigEndian.Uint32(buf[3:7])
			scancode := binary.BigEndian.Uint32(buf[7:11])
			c.key(down, keysym, scancode)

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
		capsLock := byte(server.ledsAtomic.Load())&ledCapsLock != 0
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
	width, height := c.getDims()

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
		for c.requestedFlag.Load() {
			started := time.Now()
			plan, ok, err := c.plan()
			if err != nil {
				plan.release()
				return err
			}
			if !ok {
				plan.release()
				break
			}
			sent, err := c.send(plan)
			isRaw := plan.mode == ModeRaw && plan.frame != nil
			plan.release()
			if err != nil {
				return err
			}
			if !sent {
				break
			}
			if isRaw {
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
		c.requestedFlag.Store(false)
		return plan, false, nil
	}
	if screen.Width != c.width || screen.Height != c.height {
		if !c.encodings.desktopSize {
			return plan, false, errSizeChanged
		}
		c.width, c.height = screen.Width, screen.Height
		c.setDims(screen.Width, screen.Height)
		c.clearQueueLocked()
		c.synced, c.full = false, true
		c.requested = false
		c.requestedFlag.Store(false)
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
	c.requestedFlag.Store(false)
	if plan.mode == ModeH264 {
		// The plan owns the queued frames from here.
		c.queue, c.queueBytes = nil, 0
	} else {
		c.clearQueueLocked()
	}
	if plan.frame != nil {
		plan.frame.retain()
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

func (c *client) refreshWriteDeadline() {
	now := time.Now()
	if c.lastDeadline.IsZero() || now.Sub(c.lastDeadline) >= deadlineRefresh {
		c.lastDeadline = now
		_ = c.conn.SetWriteDeadline(now.Add(writeTimeout))
	}
}

func (c *client) send(plan update) (bool, error) {
	// Zero-copy single-syscall fast path for steady-state Tight JPEG frames.
	if plan.frame != nil && plan.mode == ModeJPEG && len(plan.frame.tightUpdate) > 0 &&
		!plan.resize && !plan.extendedKey && !plan.leds {
		c.previous = nil
		c.refreshWriteDeadline()
		_, err := c.conn.Write(plan.frame.tightUpdate)
		return true, err
	}

	// Zero-copy single-syscall fast path for steady-state H.264 frames.
	if len(plan.video) == 1 && !plan.resize && !plan.extendedKey && !plan.leds {
		c.previous = nil
		v := plan.video[0]
		c.refreshWriteDeadline()
		if !v.reset && len(v.framed) > 0 && v.width == plan.width && v.height == plan.height {
			_, err := c.conn.Write(v.framed)
			return true, err
		}
		if !c.encrypted {
			var hdr [24]byte
			putUpdateHeader(hdr[0:4], 1)
			putRectangle(hdr[4:16], 0, 0, plan.width, plan.height, encodingH264)
			binary.BigEndian.PutUint32(hdr[16:20], uint32(len(v.data)))
			var flags uint32
			if v.reset {
				flags = h264ResetContext
			}
			binary.BigEndian.PutUint32(hdr[20:24], flags)
			bufs := net.Buffers{hdr[:], v.data}
			_, err := bufs.WriteTo(c.conn)
			return true, err
		}
	}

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
		decoded, err := plan.frame.decode()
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
		// The request is open again. A change that came while it was taken,
		// such as new encodings, found no open request and woke nobody.
		c.server.mu.Lock()
		c.requested = true
		c.requestedFlag.Store(true)
		wake := c.hasWorkLocked(c.server)
		c.server.mu.Unlock()
		if wake {
			c.poke()
		}
		return false, nil
	}

	c.refreshWriteDeadline()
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
		var err error
		c.rawScratch, err = writeRaw(w, frame, area, plan.format, c.rawScratch)
		if err != nil {
			return false, err
		}
	}
	return true, w.Flush()
}
