// Package ucd16 provides pinned Unicode 16.0.0 character properties, UAX #14
// line breaking, and WHATWG HTML named character references.
package ucd16

import (
	_ "embed"
	"strconv"
	"strings"
	"unicode/utf8"
)

// entitiesData holds the 2,125 semicolon-terminated named character references
// from the HTML Standard (https://html.spec.whatwg.org/multipage/named-characters.html),
// copyright © WHATWG (Apple, Google, Mozilla, Microsoft), CC-BY 4.0.
//
//go:embed entities.txt
var entitiesData string

const maxEntityNameLen = 31

// LookupEntity resolves a named HTML character reference (without leading '&'
// or trailing ';').
func LookupEntity(name string) (string, bool) {
	if len(name) == 0 || len(name) > maxEntityNameLen {
		return "", false
	}
	low, high := 0, len(entitiesData)
	for low < high {
		mid := low + (high-low)/2
		start := 0
		if idx := strings.LastIndexByte(entitiesData[:mid], '\n'); idx >= 0 {
			start = idx + 1
		}
		relEnd := strings.IndexByte(entitiesData[start:], '\n')
		if relEnd < 0 {
			return "", false
		}
		end := start + relEnd
		key, codes, ok := strings.Cut(entitiesData[start:end], " ")
		if !ok {
			return "", false
		}
		switch strings.Compare(key, name) {
		case -1:
			low = end + 1
		case 1:
			high = start
		default:
			var b strings.Builder
			for code := range strings.SplitSeq(codes, " ") {
				v, err := strconv.ParseUint(code, 16, 32)
				if err != nil {
					return "", false
				}
				b.WriteRune(rune(v))
			}
			return b.String(), true
		}
	}
	return "", false
}

// Reference parses a character reference starting at s[0] == '&', returning
// the decoded text, its byte length, and whether a valid reference was found.
func Reference(s string) (string, int, bool) {
	if len(s) < 2 || s[0] != '&' {
		return "", 0, false
	}
	if s[1] == '#' {
		start, radix, maxDigits := 2, 10, 7
		if len(s) >= 3 && (s[2] == 'x' || s[2] == 'X') {
			start, radix, maxDigits = 3, 16, 6
		}
		digits := 0
		for digits <= maxDigits && start+digits < len(s) && isDigitInBase(s[start+digits], radix) {
			digits++
		}
		end := start + digits
		if digits == 0 || digits > maxDigits || end >= len(s) || s[end] != ';' {
			return "", 0, false
		}
		code, err := strconv.ParseUint(s[start:end], radix, 32)
		if err != nil {
			return "", 0, false
		}
		r := rune(code)
		if r == 0 || !utf8.ValidRune(r) {
			r = utf8.RuneError
		}
		return string(r), end + 1, true
	}
	nameLen := 0
	for nameLen <= maxEntityNameLen && 1+nameLen < len(s) && isASCIIAlnum(s[1+nameLen]) {
		nameLen++
	}
	if nameLen == 0 || 1+nameLen >= len(s) || s[1+nameLen] != ';' {
		return "", 0, false
	}
	text, ok := LookupEntity(s[1 : 1+nameLen])
	if !ok {
		return "", 0, false
	}
	return text, nameLen + 2, true
}

// Unescape replaces backslash escapes before ASCII punctuation and HTML
// character references, as used in code block info strings and link targets.
func Unescape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	at := 0
	for at < len(s) {
		next := strings.IndexAny(s[at:], `\&`)
		if next < 0 {
			b.WriteString(s[at:])
			break
		}
		b.WriteString(s[at : at+next])
		at += next
		if s[at] == '\\' {
			if at+1 < len(s) && isASCIIPunct(s[at+1]) {
				b.WriteByte(s[at+1])
				at += 2
			} else {
				b.WriteByte('\\')
				at++
			}
		} else {
			if text, n, ok := Reference(s[at:]); ok {
				b.WriteString(text)
				at += n
			} else {
				b.WriteByte('&')
				at++
			}
		}
	}
	return b.String()
}

func isDigitInBase(b byte, radix int) bool {
	if b >= '0' && b <= '9' {
		return true
	}
	if radix == 16 {
		return (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
	}
	return false
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') ||
		(b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}
