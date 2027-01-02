package capture

// H.264 NAL unit types we care about.
const (
	nalIDR byte = 5
	nalSPS byte = 7
	nalPPS byte = 8
)

var startCode = []byte{0, 0, 0, 1}

// splitNALUnits splits Annex-B data (3- or 4-byte start codes) into NAL
// units. Each returned slice is the NAL payload without its start code and
// aliases the input.
func splitNALUnits(b []byte) [][]byte {
	var units [][]byte
	start := -1
	i := 0
	for i+3 <= len(b) {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			if start >= 0 {
				end := i
				// A 4-byte start code leaves a trailing zero on the previous unit.
				for end > start && b[end-1] == 0 {
					end--
				}
				units = append(units, b[start:end])
			}
			start = i + 3
			i += 3
			continue
		}
		i++
	}
	if start >= 0 && start < len(b) {
		units = append(units, b[start:])
	}
	return units
}

func nalType(unit []byte) byte {
	if len(unit) == 0 {
		return 0
	}
	return unit[0] & 0x1F
}

// annexB re-prefixes NAL units with 4-byte start codes.
func annexB(units ...[]byte) []byte {
	n := 0
	for _, u := range units {
		n += len(startCode) + len(u)
	}
	out := make([]byte, 0, n)
	for _, u := range units {
		out = append(out, startCode...)
		out = append(out, u...)
	}
	return out
}

// paramSets remembers the latest SPS/PPS so a stream can be started at an
// IDR frame even when the parameter sets arrived in an earlier frame.
type paramSets struct{ sps, pps []byte }

// observe records parameter sets from a frame and reports whether the frame
// contains an IDR slice and whether both parameter sets are now known.
func (p *paramSets) observe(units [][]byte) (hasIDR bool) {
	for _, u := range units {
		switch nalType(u) {
		case nalSPS:
			p.sps = append(p.sps[:0], u...)
		case nalPPS:
			p.pps = append(p.pps[:0], u...)
		case nalIDR:
			hasIDR = true
		}
	}
	return hasIDR
}

func (p *paramSets) ready() bool { return len(p.sps) > 0 && len(p.pps) > 0 }
