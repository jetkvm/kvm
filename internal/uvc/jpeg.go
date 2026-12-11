package uvc

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
)

func JPEGSize(b []byte) (width, height int, ok bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 0, 0, false
	}
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xFF {
			return 0, 0, false
		}
		marker := b[i+1]
		if marker == 0xFF {
			i++
			continue
		}
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		if marker == 0xD9 || marker == 0xDA {
			return 0, 0, false
		}
		length := int(binary.BigEndian.Uint16(b[i+2:]))
		if length < 2 || i+2+length > len(b) {
			return 0, 0, false
		}
		if isStartOfFrame(marker) {
			if length < 7 {
				return 0, 0, false
			}
			height = int(binary.BigEndian.Uint16(b[i+5:]))
			width = int(binary.BigEndian.Uint16(b[i+7:]))
			return width, height, width > 0 && height > 0
		}
		i += 2 + length
	}
	return 0, 0, false
}

func isStartOfFrame(marker byte) bool {
	return marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC
}

func SolidJPEG(width, height int, c color.YCbCr) []byte {
	img := image.NewYCbCr(image.Rect(0, 0, width, height), image.YCbCrSubsampleRatio420)
	fill(img.Y, c.Y)
	fill(img.Cb, c.Cb)
	fill(img.Cr, c.Cr)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 50}); err != nil {
		return nil
	}
	return buf.Bytes()
}

func fill(b []byte, v byte) {
	for i := range b {
		b[i] = v
	}
}
