package vnc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
)

const (
	encodingRaw         = 0
	encodingTight       = 7
	encodingH264        = 50
	encodingDesktopSize = -223
	encodingExtendedKey = -258
	encodingLEDState    = -261
	encodingQualityLow  = -32
	encodingQualityHigh = -23

	tightJPEG         = 0x90
	tightMaxBytes     = 1<<22 - 1
	h264ResetContext  = 1
	rawTile           = 64
	writeBufferBytes  = 64 << 10
	rawChunkBytes     = 64 << 10
	nalTypeSlice      = 1
	nalTypeIDR        = 5
	nalTypeSPS        = 7
	nalTypePPS        = 8
	nalTypeMask       = 0x1f
	nalSearchBytes    = 1024
	jpegQualityLevels = 10

	clampOffset = 256
)

var qualityLevels = [jpegQualityLevels]int{30, 40, 50, 60, 70, 75, 80, 85, 90, 95}

// colorTables holds the lookup tables that turn YCbCr into RGB. They give the
// same result as color.YCbCrToRGB.
type colorTables struct {
	yMul  [256]int32
	crToR [256]int32
	cbToG [256]int32
	crToG [256]int32
	cbToB [256]int32
	clamp [768]uint8
}

var (
	tables     = newColorTables()
	yMulTable  = &tables.yMul
	crToRTable = &tables.crToR
	cbToGTable = &tables.cbToG
	crToGTable = &tables.crToG
	cbToBTable = &tables.cbToB
	clampTable = &tables.clamp
)

func newColorTables() *colorTables {
	t := &colorTables{}
	for i := 0; i < 256; i++ {
		t.yMul[i] = int32(i) * 0x10101
		d := int32(i) - 128
		t.crToR[i] = 91881 * d
		t.cbToG[i] = -22554 * d
		t.crToG[i] = -46802 * d
		t.cbToB[i] = 116130 * d
	}
	for i := range t.clamp {
		t.clamp[i] = uint8(min(max(i-clampOffset, 0), 255))
	}
	return t
}

// FrameBuffer is an optional zero-copy reference-counted frame supplied by the
// native shared-memory video ring.
type FrameBuffer interface {
	FrameBytes() []byte
	FrameSize() (width, height int)
	FrameWithPrefix(prefixLen int) []byte
	HeadroomCap() int
	Retain()
	Release()
}

type pixelFormat struct {
	BitsPerPixel uint8
	Depth        uint8
	BigEndian    uint8
	TrueColor    uint8
	RedMax       uint16
	GreenMax     uint16
	BlueMax      uint16
	RedShift     uint8
	GreenShift   uint8
	BlueShift    uint8
	_            [3]byte
}

var serverPixelFormat = pixelFormat{
	BitsPerPixel: 32,
	Depth:        24,
	TrueColor:    1,
	RedMax:       255,
	GreenMax:     255,
	BlueMax:      255,
	RedShift:     16,
	GreenShift:   8,
	BlueShift:    0,
}

func (f pixelFormat) valid() bool {
	switch f.BitsPerPixel {
	case 8, 16, 32:
	default:
		return false
	}
	return f.TrueColor != 0 && f.RedShift < 32 && f.GreenShift < 32 && f.BlueShift < 32
}

func (f pixelFormat) put(dst []byte, r, g, b uint8) {
	value := uint32(r)*uint32(f.RedMax)/255<<f.RedShift |
		uint32(g)*uint32(f.GreenMax)/255<<f.GreenShift |
		uint32(b)*uint32(f.BlueMax)/255<<f.BlueShift
	switch {
	case f.BitsPerPixel == 8:
		dst[0] = byte(value)
	case f.BitsPerPixel == 16 && f.BigEndian != 0:
		binary.BigEndian.PutUint16(dst, uint16(value))
	case f.BitsPerPixel == 16:
		binary.LittleEndian.PutUint16(dst, uint16(value))
	case f.BigEndian != 0:
		binary.BigEndian.PutUint32(dst, value)
	default:
		binary.LittleEndian.PutUint32(dst, value)
	}
}

func (f pixelFormat) fast32ByteOffsets() (rOff, gOff, bOff, aOff int, ok bool) {
	if f.BitsPerPixel != 32 || f.RedMax != 255 || f.GreenMax != 255 || f.BlueMax != 255 {
		return 0, 0, 0, 0, false
	}
	if f.RedShift%8 != 0 || f.GreenShift%8 != 0 || f.BlueShift%8 != 0 {
		return 0, 0, 0, 0, false
	}
	rOff = int(f.RedShift / 8)
	gOff = int(f.GreenShift / 8)
	bOff = int(f.BlueShift / 8)
	if rOff == gOff || rOff == bOff || gOff == bOff {
		return 0, 0, 0, 0, false
	}
	if f.BigEndian != 0 {
		rOff = 3 - rOff
		gOff = 3 - gOff
		bOff = 3 - bOff
	}
	aOff = 6 - rOff - gOff - bOff
	return rOff, gOff, bOff, aOff, true
}

func putPixelFormat(dst []byte, f pixelFormat) {
	dst[0] = f.BitsPerPixel
	dst[1] = f.Depth
	dst[2] = f.BigEndian
	dst[3] = f.TrueColor
	binary.BigEndian.PutUint16(dst[4:6], f.RedMax)
	binary.BigEndian.PutUint16(dst[6:8], f.GreenMax)
	binary.BigEndian.PutUint16(dst[8:10], f.BlueMax)
	dst[10] = f.RedShift
	dst[11] = f.GreenShift
	dst[12] = f.BlueShift
	dst[13] = 0
	dst[14] = 0
	dst[15] = 0
}

func parsePixelFormat(src []byte) pixelFormat {
	return pixelFormat{
		BitsPerPixel: src[0],
		Depth:        src[1],
		BigEndian:    src[2],
		TrueColor:    src[3],
		RedMax:       binary.BigEndian.Uint16(src[4:6]),
		GreenMax:     binary.BigEndian.Uint16(src[6:8]),
		BlueMax:      binary.BigEndian.Uint16(src[8:10]),
		RedShift:     src[10],
		GreenShift:   src[11],
		BlueShift:    src[12],
	}
}

type rectangle struct {
	X, Y, Width, Height uint16
	Encoding            int32
}

func putUpdateHeader(dst []byte, rectangles int) {
	dst[0] = 0
	dst[1] = 0
	binary.BigEndian.PutUint16(dst[2:4], uint16(rectangles))
}

func putRectangle(dst []byte, x, y, width, height int, encoding int32) {
	binary.BigEndian.PutUint16(dst[0:2], uint16(x))
	binary.BigEndian.PutUint16(dst[2:4], uint16(y))
	binary.BigEndian.PutUint16(dst[4:6], uint16(width))
	binary.BigEndian.PutUint16(dst[6:8], uint16(height))
	binary.BigEndian.PutUint32(dst[8:12], uint32(encoding))
}

func tightHeaderLen(dataLen int) int {
	switch {
	case dataLen <= 0x7f:
		return 2
	case dataLen <= 0x3fff:
		return 3
	default:
		return 4
	}
}

func putTightHeader(dst []byte, dataLen int) int {
	dst[0] = tightJPEG
	if dataLen <= 0x7f {
		dst[1] = byte(dataLen)
		return 2
	}
	dst[1] = byte(dataLen&0x7f) | 0x80
	if dataLen <= 0x3fff {
		dst[2] = byte(dataLen >> 7)
		return 3
	}
	dst[2] = byte((dataLen>>7)&0x7f) | 0x80
	dst[3] = byte(dataLen >> 14)
	return 4
}

// buildTightUpdatePrefix frames a single-rectangle RFB FramebufferUpdate +
// Tight JPEG header directly into fb's headroom bytes so viewers can transmit
// the entire frame with a single write syscall and zero copies.
func buildTightUpdatePrefix(fb FrameBuffer, width, height int) ([]byte, bool) {
	if fb == nil {
		return nil, false
	}
	dataLen := len(fb.FrameBytes())
	if dataLen == 0 || dataLen > tightMaxBytes {
		return nil, false
	}
	prefixLen := 4 + 12 + tightHeaderLen(dataLen)
	if fb.HeadroomCap() < prefixLen {
		return nil, false
	}
	framed := fb.FrameWithPrefix(prefixLen)
	putUpdateHeader(framed[0:4], 1)
	putRectangle(framed[4:16], 0, 0, width, height, encodingTight)
	putTightHeader(framed[16:prefixLen], dataLen)
	return framed, true
}

// buildH264UpdatePrefix frames a single-rectangle RFB FramebufferUpdate +
// non-reset H.264 rectangle header directly into fb's headroom bytes.
func buildH264UpdatePrefix(fb FrameBuffer, width, height int) ([]byte, bool) {
	if fb == nil || fb.HeadroomCap() < 24 {
		return nil, false
	}
	dataLen := len(fb.FrameBytes())
	if dataLen == 0 {
		return nil, false
	}
	framed := fb.FrameWithPrefix(24)
	putUpdateHeader(framed[0:4], 1)
	putRectangle(framed[4:16], 0, 0, width, height, encodingH264)
	binary.BigEndian.PutUint32(framed[16:20], uint32(dataLen))
	binary.BigEndian.PutUint32(framed[20:24], 0)
	return framed, true
}

func writeUpdateHeader(w io.Writer, rectangles int) {
	var buf [4]byte
	putUpdateHeader(buf[:], rectangles)
	_, _ = w.Write(buf[:])
}

func writeRectangle(w io.Writer, x, y, width, height int, encoding int32) {
	var buf [12]byte
	putRectangle(buf[:], x, y, width, height, encoding)
	_, _ = w.Write(buf[:])
}

func writeTightJPEG(w io.Writer, width, height int, data []byte) error {
	if len(data) > tightMaxBytes {
		return errors.New("JPEG is too large for a Tight rectangle")
	}
	var hdr [16]byte
	putRectangle(hdr[0:12], 0, 0, width, height, encodingTight)
	n := 12 + putTightHeader(hdr[12:], len(data))
	if _, err := w.Write(hdr[:n]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func writeH264(w io.Writer, width, height int, data []byte, reset bool) error {
	var hdr [20]byte
	putRectangle(hdr[0:12], 0, 0, width, height, encodingH264)
	var flags uint32
	if reset {
		flags = h264ResetContext
	}
	binary.BigEndian.PutUint32(hdr[12:16], uint32(len(data)))
	binary.BigEndian.PutUint32(hdr[16:20], flags)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func h264Keyframe(frame []byte) bool {
	limit := min(len(frame), nalSearchBytes)
	for i := 0; i+3 < limit; i++ {
		if frame[i] != 0 || frame[i+1] != 0 || frame[i+2] != 1 {
			continue
		}
		switch frame[i+3] & nalTypeMask {
		case nalTypeSPS, nalTypePPS, nalTypeIDR:
			return true
		case nalTypeSlice:
			return false
		}
	}
	return false
}

func decodeFrame(data []byte) (*image.YCbCr, error) {
	decoded, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	frame, ok := decoded.(*image.YCbCr)
	if !ok {
		return nil, errors.New("JPEG is not a YCbCr image")
	}
	return frame, nil
}

func tileChanged(a, b *image.YCbCr, x0, y0, x1, y1 int) bool {
	prevCStart := -1
	for y := y0; y < y1; y++ {
		yStart := a.YOffset(x0, y)
		yEnd := yStart + (x1 - x0)
		if !bytes.Equal(a.Y[yStart:yEnd], b.Y[yStart:yEnd]) {
			return true
		}
		cStart := a.COffset(x0, y)
		if cStart != prevCStart {
			prevCStart = cStart
			cEnd := a.COffset(x1-1, y) + 1
			if !bytes.Equal(a.Cb[cStart:cEnd], b.Cb[cStart:cEnd]) || !bytes.Equal(a.Cr[cStart:cEnd], b.Cr[cStart:cEnd]) {
				return true
			}
		}
	}
	return false
}

func changedRectangles(frame, previous *image.YCbCr) []image.Rectangle {
	bounds := frame.Bounds()
	if previous == nil || previous.Bounds() != bounds || previous.SubsampleRatio != frame.SubsampleRatio ||
		previous.YStride != frame.YStride || previous.CStride != frame.CStride {
		return []image.Rectangle{bounds}
	}
	var changed []image.Rectangle
	for y := bounds.Min.Y; y < bounds.Max.Y; y += rawTile {
		bottom := min(y+rawTile, bounds.Max.Y)
		run := -1
		for x := bounds.Min.X; x < bounds.Max.X; x += rawTile {
			if tileChanged(frame, previous, x, y, min(x+rawTile, bounds.Max.X), bottom) {
				if run < 0 {
					run = x
				}
				continue
			}
			if run >= 0 {
				changed = append(changed, image.Rect(run, y, x, bottom))
				run = -1
			}
		}
		if run >= 0 {
			changed = append(changed, image.Rect(run, y, bounds.Max.X, bottom))
		}
	}
	return changed
}

func writeRaw(w io.Writer, frame *image.YCbCr, area image.Rectangle, format pixelFormat, scratch []byte) ([]byte, error) {
	writeRectangle(w, area.Min.X, area.Min.Y, area.Dx(), area.Dy(), encodingRaw)
	bpp := int(format.BitsPerPixel / 8)
	rowBytes := area.Dx() * bpp
	if rowBytes == 0 || area.Dy() == 0 {
		return scratch, nil
	}

	chunkCap := max(rawChunkBytes, rowBytes)
	if cap(scratch) < chunkCap {
		scratch = make([]byte, 0, chunkCap)
	}
	buf := scratch[:0]

	flush := func() error {
		if len(buf) == 0 {
			return nil
		}
		_, err := w.Write(buf)
		buf = buf[:0]
		return err
	}

	width := area.Dx()
	sub := frame.SubsampleRatio

	if rOff, gOff, bOff, aOff, fast32 := format.fast32ByteOffsets(); fast32 {
		halfHoriz := sub == image.YCbCrSubsampleRatio420 || sub == image.YCbCrSubsampleRatio422
		for y := area.Min.Y; y < area.Max.Y; y++ {
			if len(buf)+rowBytes > cap(buf) {
				if err := flush(); err != nil {
					return scratch, err
				}
			}
			start := len(buf)
			row := buf[start : start+rowBytes]
			buf = buf[:start+rowBytes]

			yRow := frame.Y[frame.YOffset(area.Min.X, y):]
			if halfHoriz {
				cBase := frame.COffset(area.Min.X, y)
				cbRow := frame.Cb[cBase:]
				crRow := frame.Cr[cBase:]
				x := 0
				ci := 0
				di := 0
				// Handle odd starting X alignment.
				if (area.Min.X&1) != 0 && x < width {
					yv := yMulTable[yRow[0]]
					cb := cbRow[0]
					cr := crRow[0]
					row[di+rOff] = clampTable[clampOffset+((yv+crToRTable[cr])>>16)]
					row[di+gOff] = clampTable[clampOffset+((yv+cbToGTable[cb]+crToGTable[cr])>>16)]
					row[di+bOff] = clampTable[clampOffset+((yv+cbToBTable[cb])>>16)]
					row[di+aOff] = 0
					x = 1
					ci = 1
					di = 4
				}
				for ; x+1 < width; x += 2 {
					cb := cbRow[ci]
					cr := crRow[ci]
					ci++
					crR := crToRTable[cr]
					cG := cbToGTable[cb] + crToGTable[cr]
					cbB := cbToBTable[cb]

					yv0 := yMulTable[yRow[x]]
					row[di+rOff] = clampTable[clampOffset+((yv0+crR)>>16)]
					row[di+gOff] = clampTable[clampOffset+((yv0+cG)>>16)]
					row[di+bOff] = clampTable[clampOffset+((yv0+cbB)>>16)]
					row[di+aOff] = 0

					yv1 := yMulTable[yRow[x+1]]
					row[di+4+rOff] = clampTable[clampOffset+((yv1+crR)>>16)]
					row[di+4+gOff] = clampTable[clampOffset+((yv1+cG)>>16)]
					row[di+4+bOff] = clampTable[clampOffset+((yv1+cbB)>>16)]
					row[di+4+aOff] = 0
					di += 8
				}
				if x < width {
					yv := yMulTable[yRow[x]]
					cb := cbRow[ci]
					cr := crRow[ci]
					row[di+rOff] = clampTable[clampOffset+((yv+crToRTable[cr])>>16)]
					row[di+gOff] = clampTable[clampOffset+((yv+cbToGTable[cb]+crToGTable[cr])>>16)]
					row[di+bOff] = clampTable[clampOffset+((yv+cbToBTable[cb])>>16)]
					row[di+aOff] = 0
				}
			} else if sub == image.YCbCrSubsampleRatio444 || sub == image.YCbCrSubsampleRatio440 {
				cBase := frame.COffset(area.Min.X, y)
				cbRow := frame.Cb[cBase:]
				crRow := frame.Cr[cBase:]
				for x, di := 0, 0; x < width; x, di = x+1, di+4 {
					yv := yMulTable[yRow[x]]
					cb := cbRow[x]
					cr := crRow[x]
					row[di+rOff] = clampTable[clampOffset+((yv+crToRTable[cr])>>16)]
					row[di+gOff] = clampTable[clampOffset+((yv+cbToGTable[cb]+crToGTable[cr])>>16)]
					row[di+bOff] = clampTable[clampOffset+((yv+cbToBTable[cb])>>16)]
					row[di+aOff] = 0
				}
			} else {
				for x, di := area.Min.X, 0; x < area.Max.X; x, di = x+1, di+4 {
					cOff := frame.COffset(x, y)
					yv := yMulTable[yRow[x-area.Min.X]]
					cb := frame.Cb[cOff]
					cr := frame.Cr[cOff]
					row[di+rOff] = clampTable[clampOffset+((yv+crToRTable[cr])>>16)]
					row[di+gOff] = clampTable[clampOffset+((yv+cbToGTable[cb]+crToGTable[cr])>>16)]
					row[di+bOff] = clampTable[clampOffset+((yv+cbToBTable[cb])>>16)]
					row[di+aOff] = 0
				}
			}
		}
		return scratch, flush()
	}

	// General pixel formats (8bpp, 16bpp, non-8bit channel masks): precompute
	// per-channel LUTs once so inner loop has zero /255 divisions.
	var rLUT, gLUT, bLUT [256]uint32
	for i := 0; i < 256; i++ {
		rLUT[i] = uint32(i) * uint32(format.RedMax) / 255 << format.RedShift
		gLUT[i] = uint32(i) * uint32(format.GreenMax) / 255 << format.GreenShift
		bLUT[i] = uint32(i) * uint32(format.BlueMax) / 255 << format.BlueShift
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if len(buf)+rowBytes > cap(buf) {
			if err := flush(); err != nil {
				return scratch, err
			}
		}
		start := len(buf)
		row := buf[start : start+rowBytes]
		buf = buf[:start+rowBytes]

		yRow := frame.Y[frame.YOffset(area.Min.X, y):]
		for x, di := 0, 0; x < width; x, di = x+1, di+bpp {
			cOff := frame.COffset(area.Min.X+x, y)
			yv := yMulTable[yRow[x]]
			cb := frame.Cb[cOff]
			cr := frame.Cr[cOff]
			r := clampTable[clampOffset+((yv+crToRTable[cr])>>16)]
			g := clampTable[clampOffset+((yv+cbToGTable[cb]+crToGTable[cr])>>16)]
			b := clampTable[clampOffset+((yv+cbToBTable[cb])>>16)]
			val := rLUT[r] | gLUT[g] | bLUT[b]
			switch {
			case bpp == 1:
				row[di] = byte(val)
			case bpp == 2 && format.BigEndian != 0:
				binary.BigEndian.PutUint16(row[di:di+2], uint16(val))
			case bpp == 2:
				binary.LittleEndian.PutUint16(row[di:di+2], uint16(val))
			case format.BigEndian != 0:
				binary.BigEndian.PutUint32(row[di:di+4], val)
			default:
				binary.LittleEndian.PutUint32(row[di:di+4], val)
			}
		}
	}
	return scratch, flush()
}
