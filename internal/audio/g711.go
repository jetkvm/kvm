package audio

import "math/bits"

const pcmuBias = 0x84

func LinearToPCMU(sample int16) byte {
	linear := int(sample)
	mask := byte(0xff)
	if linear < 0 {
		linear = pcmuBias - linear - 1
		mask = 0x7f
	} else {
		linear = pcmuBias + linear
	}
	segment := bits.Len(uint(linear|0xff)) - 8
	if segment >= 8 {
		return 0x7f ^ mask
	}
	return byte(segment<<4|(linear>>(segment+3))&0x0f) ^ mask
}

func PCMUToLinear(code byte) int16 {
	u := ^code
	t := (int(u&0x0f) << 3) + pcmuBias
	t <<= (u & 0x70) >> 4
	if u&0x80 != 0 {
		return int16(pcmuBias - t)
	}
	return int16(t - pcmuBias)
}
