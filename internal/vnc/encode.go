package vnc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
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
	nalTypeSlice      = 1
	nalTypeIDR        = 5
	nalTypeSPS        = 7
	nalTypePPS        = 8
	nalTypeMask       = 0x1f
	nalSearchBytes    = 1024
	jpegQualityLevels = 10
)

var qualityLevels = [jpegQualityLevels]int{30, 40, 50, 60, 70, 75, 80, 85, 90, 95}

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

type rectangle struct {
	X, Y, Width, Height uint16
	Encoding            int32
}

func writeUpdateHeader(w io.Writer, rectangles int) {
	_ = binary.Write(w, binary.BigEndian, [2]uint16{0, uint16(rectangles)})
}

func writeRectangle(w io.Writer, x, y, width, height int, encoding int32) {
	_ = binary.Write(w, binary.BigEndian, rectangle{uint16(x), uint16(y), uint16(width), uint16(height), encoding})
}

func writeTightJPEG(w io.Writer, width, height int, data []byte) error {
	if len(data) > tightMaxBytes {
		return errors.New("JPEG is too large for a Tight rectangle")
	}
	writeRectangle(w, 0, 0, width, height, encodingTight)
	length := []byte{tightJPEG, byte(len(data) & 0x7f)}
	if len(data) > 0x7f {
		length[1] |= 0x80
		length = append(length, byte(len(data)>>7&0x7f))
		if len(data) > 0x3fff {
			length[2] |= 0x80
			length = append(length, byte(len(data)>>14))
		}
	}
	_, _ = w.Write(length)
	_, err := w.Write(data)
	return err
}

func writeH264(w io.Writer, width, height int, data []byte, reset bool) error {
	writeRectangle(w, 0, 0, width, height, encodingH264)
	var flags uint32
	if reset {
		flags = h264ResetContext
	}
	_ = binary.Write(w, binary.BigEndian, [2]uint32{uint32(len(data)), flags})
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
	for y := y0; y < y1; y++ {
		start, end := a.YOffset(x0, y), a.YOffset(x1-1, y)+1
		if !bytes.Equal(a.Y[start:end], b.Y[start:end]) {
			return true
		}
		start, end = a.COffset(x0, y), a.COffset(x1-1, y)+1
		if !bytes.Equal(a.Cb[start:end], b.Cb[start:end]) || !bytes.Equal(a.Cr[start:end], b.Cr[start:end]) {
			return true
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

func writeRaw(w io.Writer, frame *image.YCbCr, area image.Rectangle, format pixelFormat) error {
	writeRectangle(w, area.Min.X, area.Min.Y, area.Dx(), area.Dy(), encodingRaw)
	size := int(format.BitsPerPixel / 8)
	row := make([]byte, area.Dx()*size)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			luma, chroma := frame.YOffset(x, y), frame.COffset(x, y)
			r, g, b := color.YCbCrToRGB(frame.Y[luma], frame.Cb[chroma], frame.Cr[chroma])
			format.put(row[(x-area.Min.X)*size:], r, g, b)
		}
		if _, err := w.Write(row); err != nil {
			return err
		}
	}
	return nil
}
