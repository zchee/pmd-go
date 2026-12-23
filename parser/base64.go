package parser

// decodeBase64 decodes standard padded base64 while ignoring CR/LF line breaks.
// On error it returns the byte offset in input where decoding failed.
func decodeBase64(input string) ([]byte, int, bool) {
	out := make([]byte, 0, len(input)*3/4)
	var quad [4]uint8
	var pos [4]int
	n := 0
	padStart := -1

	for i := range len(input) {
		b := input[i]
		if b == '\n' {
			continue
		}
		if b == '=' {
			if padStart < 0 {
				padStart = n
			}
			quad[n] = 0
			pos[n] = i
			n++
		} else {
			if padStart >= 0 {
				return nil, i, false
			}
			val, ok := base64Val(b)
			if !ok {
				return nil, i, false
			}
			quad[n] = val
			pos[n] = i
			n++
		}
		if n == 4 {
			switch padStart {
			case -1:
				out = append(out,
					(quad[0]<<2)|(quad[1]>>4),
					(quad[1]<<4)|(quad[2]>>2),
					(quad[2]<<6)|quad[3],
				)
			case 2:
				if quad[1]&0x0F != 0 {
					return nil, pos[1], false
				}
				if input[pos[3]] != '=' {
					return nil, pos[3], false
				}
				out = append(out, (quad[0]<<2)|(quad[1]>>4))
			case 3:
				if quad[2]&0x03 != 0 {
					return nil, pos[2], false
				}
				out = append(out,
					(quad[0]<<2)|(quad[1]>>4),
					(quad[1]<<4)|(quad[2]>>2),
				)
			default:
				return nil, pos[padStart], false
			}
			n = 0
			padStart = -1
		}
	}
	if n != 0 {
		return nil, pos[0], false
	}
	return out, 0, true
}

func base64Val(b byte) (uint8, bool) {
	switch {
	case b >= 'A' && b <= 'Z':
		return b - 'A', true
	case b >= 'a' && b <= 'z':
		return b - 'a' + 26, true
	case b >= '0' && b <= '9':
		return b - '0' + 52, true
	case b == '+':
		return 62, true
	case b == '/':
		return 63, true
	default:
		return 0, false
	}
}
