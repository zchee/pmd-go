package parser

// decodeBase64 decodes standard padded base64 while ignoring LF line breaks.
// On error it returns the byte offset of the first invalid byte, or len(input)
// when the padding or final bits are wrong.
func decodeBase64(input string) ([]byte, int, bool) {
	out := make([]byte, 0, len(input)/4*3+3)
	var quad uint32
	var symbols uint32
	pads := 0

	for i := range len(input) {
		b := input[i]
		val, ok := base64Val(b)
		if !ok {
			switch b {
			case '\n':
			case '=':
				pads++
			default:
				return nil, i, false
			}
			continue
		}
		if pads > 0 {
			return nil, i, false
		}
		quad = (quad << 6) | uint32(val)
		symbols++
		if symbols == 4 {
			out = append(out, byte(quad>>16), byte(quad>>8), byte(quad))
			quad = 0
			symbols = 0
		}
	}
	switch {
	case symbols == 0 && pads == 0:
	case symbols == 2 && pads == 2 && quad&0x0f == 0:
		out = append(out, byte(quad>>4))
	case symbols == 3 && pads == 1 && quad&0x03 == 0:
		out = append(out, byte(quad>>10), byte(quad>>2))
	default:
		return nil, len(input), false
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
