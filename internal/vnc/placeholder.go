package vnc

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
)

const (
	placeholderText    = "NO SIGNAL"
	placeholderQuality = 70
	glyphColumns       = 5
	glyphRows          = 7
)

var (
	placeholderBackground = color.RGBA{R: 0x11, G: 0x13, B: 0x17, A: 0xff}
	placeholderForeground = color.RGBA{R: 0xa1, G: 0xa7, B: 0xb3, A: 0xff}
)

var glyphs = map[rune][glyphRows]uint8{
	'N': {0b10001, 0b11001, 0b10101, 0b10011, 0b10001, 0b10001, 0b10001},
	'O': {0b01110, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110},
	'S': {0b01111, 0b10000, 0b10000, 0b01110, 0b00001, 0b00001, 0b11110},
	'I': {0b01110, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'G': {0b01110, 0b10001, 0b10000, 0b10111, 0b10001, 0b10001, 0b01110},
	'A': {0b01110, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001},
	'L': {0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b11111},
}

func placeholderJPEG(width, height int) ([]byte, error) {
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(picture, picture.Bounds(), image.NewUniform(placeholderBackground), image.Point{}, draw.Src)

	cells := len(placeholderText)*(glyphColumns+1) - 1
	scale := max(width/(cells*4), 1)
	left := (width - cells*scale) / 2
	top := (height - glyphRows*scale) / 2
	for index, char := range placeholderText {
		glyph := glyphs[char]
		for row := range glyphRows {
			for column := range glyphColumns {
				if glyph[row]&(1<<(glyphColumns-1-column)) == 0 {
					continue
				}
				x := left + (index*(glyphColumns+1)+column)*scale
				y := top + row*scale
				dot := image.Rect(x, y, x+scale, y+scale)
				draw.Draw(picture, dot, image.NewUniform(placeholderForeground), image.Point{}, draw.Src)
			}
		}
	}

	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, picture, &jpeg.Options{Quality: placeholderQuality}); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}
