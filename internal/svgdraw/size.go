// Package svgdraw reads intrinsic SVG dimensions and converts the supported
// subset of SVG vector shapes to PDF content stream operators.
package svgdraw

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/num128"
)

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func countDigits(s string) int {
	n := 0
	for n < len(s) && isASCIIDigit(s[n]) {
		n++
	}
	return n
}

// parseDecimal reads an unsigned decimal number at the start of s scaled by
// 1,000,000 (six decimal places), returning the value and unconsumed suffix.
func parseDecimal(s string) (int64, string, bool) {
	body, _ := strings.CutPrefix(s, "+")
	whole := countDigits(body)
	var frac, rest string
	if after, ok := strings.CutPrefix(body[whole:], "."); ok {
		n := countDigits(after)
		frac, rest = after[:n], after[n:]
	} else {
		rest = body[whole:]
	}
	if whole+len(frac) == 0 || whole > 12 {
		return 0, "", false
	}
	var value int64
	if whole > 0 {
		v, err := strconv.ParseInt(body[:whole], 10, 64)
		if err != nil {
			return 0, "", false
		}
		value = v
	}
	for i := range 6 {
		var digit int64
		if i < len(frac) {
			digit = int64(frac[i] - '0')
		}
		value = value*10 + digit
	}
	return value, rest, true
}

// svgLength converts an SVG width or height attribute into 1/1000pt units.
func svgLength(s string) (int64, bool) {
	value, unit, ok := parseDecimal(strings.TrimSpace(s))
	if !ok {
		return 0, false
	}
	var num, den int64
	switch unit {
	case "", "px":
		num, den = 750, 1
	case "pt":
		num, den = 1000, 1
	case "in":
		num, den = 72_000, 1
	case "mm":
		num, den = 360_000, 127
	case "cm":
		num, den = 3_600_000, 127
	default:
		return 0, false
	}
	return num128.MulDivRound(value, num, 1_000_000*den), true
}

func endsWithLetter(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return unicode.IsLetter(r)
}

// SVGSize returns the intrinsic width and height of an SVG document in
// 1/1000pt units. It prefers explicit width and height lengths on the root
// <svg> element and falls back to the viewBox width and height.
func SVGSize(src string) (width, height int64, ok bool) {
	rest := strings.TrimLeft(src, "\ufeff")
	// Skip the XML declaration, comments, and the document type declaration.
	for {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		if after, found := strings.CutPrefix(rest, "<?"); found {
			idx := strings.Index(after, "?>")
			if idx < 0 {
				return 0, 0, false
			}
			rest = after[idx+2:]
		} else if after, found := strings.CutPrefix(rest, "<!--"); found {
			idx := strings.Index(after, "-->")
			if idx < 0 {
				return 0, 0, false
			}
			rest = after[idx+3:]
		} else if strings.HasPrefix(rest, "<!") {
			closeIdx := strings.IndexByte(rest, '>')
			if closeIdx < 0 {
				return 0, 0, false
			}
			end := closeIdx
			if openIdx := strings.IndexByte(rest, '['); openIdx >= 0 && openIdx < closeIdx {
				// An internal subset: the declaration ends after its closing bracket.
				bracket := strings.IndexByte(rest, ']')
				if bracket < 0 {
					return 0, 0, false
				}
				afterBracket := strings.IndexByte(rest[bracket:], '>')
				if afterBracket < 0 {
					return 0, 0, false
				}
				end = bracket + afterBracket
			}
			rest = rest[end+1:]
		} else {
			break
		}
	}

	rest, found := strings.CutPrefix(rest, "<svg")
	if !found || rest == "" {
		return 0, 0, false
	}
	if !isASCIIWhitespace(rest[0]) && rest[0] != '>' && rest[0] != '/' {
		return 0, 0, false
	}

	var (
		w, h                 int64
		hasW, hasH           bool
		viewW, viewH         int64
		hasViewBox           bool
	)
	for {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		if rest == "" || strings.HasPrefix(rest, ">") || strings.HasPrefix(rest, "/>") {
			break
		}
		name, after, found := strings.Cut(rest, "=")
		if !found {
			return 0, 0, false
		}
		after = strings.TrimLeftFunc(after, unicode.IsSpace)
		if after == "" || (after[0] != '"' && after[0] != '\'') {
			return 0, 0, false
		}
		quote := after[0]
		value, tail, found := strings.Cut(after[1:], string(quote))
		if !found {
			return 0, 0, false
		}
		switch strings.TrimRightFunc(name, unicode.IsSpace) {
		case "width":
			w, hasW = svgLength(value)
		case "height":
			h, hasH = svgLength(value)
		case "viewBox":
			parts := strings.FieldsFunc(value, func(r rune) bool {
				return r == ',' || (r < utf8.RuneSelf && isASCIIWhitespace(byte(r)))
			})
			if len(parts) == 4 && !endsWithLetter(parts[2]) && !endsWithLetter(parts[3]) {
				vw, vokW := svgLength(parts[2])
				vh, vokH := svgLength(parts[3])
				if vokW && vokH {
					viewW, viewH, hasViewBox = vw, vh, true
				}
			} else {
				hasViewBox = false
			}
		}
		rest = tail
	}

	if hasW && hasH {
		return w, h, true
	}
	if hasViewBox {
		return viewW, viewH, true
	}
	return 0, 0, false
}
