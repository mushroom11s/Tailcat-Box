package deskcap

import "encoding/binary"

// annexBSplit returns NAL units without start codes.
func annexBSplit(b []byte) [][]byte {
	var out [][]byte
	i := 0
	for i < len(b) {
		start, size := findStart(b, i)
		if start < 0 {
			break
		}
		nal := start + size
		next, _ := findStart(b, nal)
		end := len(b)
		if next >= 0 {
			end = next
		}
		if nal < end {
			out = append(out, b[nal:end])
		}
		if next < 0 {
			break
		}
		i = next
	}
	return out
}

func findStart(b []byte, from int) (int, int) {
	for i := from; i+2 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 {
			continue
		}
		if b[i+2] == 1 {
			return i, 3
		}
		if i+3 < len(b) && b[i+2] == 0 && b[i+3] == 1 {
			return i, 4
		}
	}
	return -1, 0
}

// avcCFromNALs builds the WebCodecs description from SPS and PPS.
// The codec string is avc1.PPCCLL.
func avcCFromNALs(nals [][]byte) (desc []byte, codec string, ok bool) {
	var sps, pps []byte
	for _, nal := range nals {
		if len(nal) < 4 {
			continue
		}
		switch nal[0] & 0x1f {
		case 7:
			if sps == nil {
				sps = nal
			}
		case 8:
			if pps == nil {
				pps = nal
			}
		}
	}
	if sps == nil || pps == nil {
		return nil, "", false
	}
	desc = make([]byte, 0, 11+len(sps)+len(pps))
	desc = append(desc, 1, sps[1], sps[2], sps[3], 0xff, 0xe1)
	var lenb [2]byte
	binary.BigEndian.PutUint16(lenb[:], uint16(len(sps)))
	desc = append(desc, lenb[:]...)
	desc = append(desc, sps...)
	desc = append(desc, 1)
	binary.BigEndian.PutUint16(lenb[:], uint16(len(pps)))
	desc = append(desc, lenb[:]...)
	desc = append(desc, pps...)
	codec = "avc1." + hexByte(sps[1]) + hexByte(sps[2]) + hexByte(sps[3])
	return desc, codec, true
}

func hexByte(v byte) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[v>>4], digits[v&0x0f]})
}

// avccFrame length-prefixes each NAL. Key frames keep SPS and PPS so a
// decoder that missed the description can still start. Delta frames drop them.
func avccFrame(nals [][]byte, key bool) []byte {
	var n int
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		kind := nal[0] & 0x1f
		if !key && (kind == 7 || kind == 8 || kind == 6) {
			continue
		}
		n += 4 + len(nal)
	}
	out := make([]byte, 0, n)
	var lenb [4]byte
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		kind := nal[0] & 0x1f
		if !key && (kind == 7 || kind == 8 || kind == 6) {
			continue
		}
		binary.BigEndian.PutUint32(lenb[:], uint32(len(nal)))
		out = append(out, lenb[:]...)
		out = append(out, nal...)
	}
	return out
}

func nalIsKey(nals [][]byte) bool {
	for _, nal := range nals {
		if len(nal) > 0 && nal[0]&0x1f == 5 {
			return true
		}
	}
	return false
}
