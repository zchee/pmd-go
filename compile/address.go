// Package compile compiles CommonMark and GFM Markdown documents into strict,
// self-contained Portable Markdown (PMD) 0.1 documents.
package compile

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// hostMax is the longest host name considered for a GFM autolink.
const hostMax = 253

// Address is a bare web or email address found in Markdown text.
type Address struct {
	Start  int
	End    int
	Target string
}

// Addresses returns bare web and email addresses in text using the GFM
// autolinks rules. starts reports whether text begins at a boundary where an
// autolink may start (line start, whitespace, or '*', '_', '~', '(').
func Addresses(text string, starts bool) []Address {
	var found []Address
	done := 0
	sign := -1
	hasBefore := false
	var before rune

	opens := func(has bool, ch rune) bool {
		if !has {
			return starts
		}
		return unicode.IsSpace(ch) || ch == '*' || ch == '_' || ch == '~' || ch == '('
	}

	for at, ch := range text {
		if at >= done {
			rest := text[at:]
			if opens(hasBefore, before) {
				if length, target, ok := onTheWeb(rest); ok {
					done = at + length
					found = append(found, Address{
						Start:  at,
						End:    done,
						Target: target,
					})
				} else if ch == '@' {
					floor := done
					if sign >= 0 && sign+1 > floor {
						floor = sign + 1
					}
					if start, end, ok := mail(text, at, floor); ok {
						bHas := false
						var bCh rune
						if start > 0 {
							bCh, _ = utf8.DecodeLastRuneInString(text[:start])
							bHas = true
						}
						if opens(bHas, bCh) {
							done = end
							found = append(found, Address{
								Start:  start,
								End:    end,
								Target: "mailto:" + text[start:end],
							})
						}
					}
				}
			} else if ch == '@' {
				floor := done
				if sign >= 0 && sign+1 > floor {
					floor = sign + 1
				}
				if start, end, ok := mail(text, at, floor); ok {
					bHas := false
					var bCh rune
					if start > 0 {
						bCh, _ = utf8.DecodeLastRuneInString(text[:start])
						bHas = true
					}
					if opens(bHas, bCh) {
						done = end
						found = append(found, Address{
							Start:  start,
							End:    end,
							Target: "mailto:" + text[start:end],
						})
					}
				}
			}
		}
		if ch == '@' {
			sign = at
		}
		before = ch
		hasBefore = true
	}
	return found
}

// onTheWeb matches a web autolink at the start of rest.
func onTheWeb(rest string) (int, string, bool) {
	var scheme string
	var from int
	switch {
	case strings.HasPrefix(rest, "https://"):
		from = 8
	case strings.HasPrefix(rest, "http://"):
		from = 7
	case strings.HasPrefix(rest, "www."):
		scheme = "http://"
	default:
		return 0, "", false
	}

	host := rest[from:]
	end := 0
	parts := 0
	prevMarked := false
	curMarked := false

	for at := 0; at < len(host); {
		ch, size := utf8.DecodeRuneInString(host[at:])
		switch ch {
		case '_':
			curMarked = true
		case '.':
			if at > 0 && at+size < len(host) {
				next, _ := utf8.DecodeRuneInString(host[at+size:])
				if inHost(next) {
					prevMarked = curMarked
					curMarked = false
					parts++
				} else {
					goto hostDone
				}
			} else {
				goto hostDone
			}
		default:
			if !unicode.IsLetter(ch) && !unicode.IsDigit(ch) && ch != '-' {
				goto hostDone
			}
		}
		end = at + size
		if end > hostMax {
			return 0, "", false
		}
		at += size
	}
hostDone:
	if parts == 0 || prevMarked || curMarked {
		return 0, "", false
	}

	path := host[end:]
	pathEnd := len(path)
	for at, ch := range path {
		if unicode.IsSpace(ch) || ch == '<' {
			pathEnd = at
			break
		}
	}
	whole := rest[:from+end+pathEnd]
	length := max(trimmedLen(whole), from+end)
	return length, scheme + rest[:length], true
}

func inHost(ch rune) bool {
	return unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == '_' || ch == '-'
}

// trimmedLen returns the byte length of address without trailing punctuation,
// unmatched closing parentheses, or entity-like tails.
func trimmedLen(address string) int {
	open := strings.Count(address, "(")
	closeCount := strings.Count(address, ")")
	rest := address
	for len(rest) > 0 {
		last, size := utf8.DecodeLastRuneInString(rest)
		switch last {
		case ')':
			if closeCount > open {
				closeCount--
			} else {
				return len(rest)
			}
		case '?', '!', '.', ',', ':', '*', '_', '~', '\'', '"':
		case ';':
			before := rest[:len(rest)-1]
			nameEnd := len(before)
			for nameEnd > 0 && isASCIIAlphaByte(before[nameEnd-1]) {
				nameEnd--
			}
			if nameEnd < len(before) && nameEnd > 0 && before[nameEnd-1] == '&' {
				rest = before[:nameEnd-1]
				continue
			}
		default:
			return len(rest)
		}
		rest = rest[:len(rest)-size]
	}
	return 0
}

// mail finds an email autolink spanning the '@' at sign, starting at or after floor.
func mail(text string, sign, floor int) (int, int, bool) {
	isLocal := func(b byte) bool {
		return isASCIIAlnumByte(b) || b == '.' || b == '-' || b == '_' || b == '+'
	}
	start := sign
	for start > floor && isLocal(text[start-1]) {
		start--
	}
	if start == sign {
		return 0, 0, false
	}

	host := text[sign+1:]
	end := 0
	parts := 0
	for at := range len(host) {
		b := host[at]
		switch {
		case b == '.':
			if at > 0 && at+1 < len(host) && isASCIIAlnumByte(host[at+1]) {
				parts++
			} else {
				goto mailHostDone
			}
		case isASCIIAlnumByte(b) || b == '-' || b == '_':
		default:
			goto mailHostDone
		}
		end = at + 1
		if end > hostMax {
			return 0, 0, false
		}
	}
mailHostDone:
	if end == 0 || parts == 0 {
		return 0, 0, false
	}
	if !isASCIIAlnumByte(host[end-1]) {
		return 0, 0, false
	}
	if end < len(host) && host[end] == '@' {
		return 0, 0, false
	}
	return start, sign + 1 + end, true
}

func isASCIIAlphaByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlnumByte(b byte) bool {
	return isASCIIAlphaByte(b) || (b >= '0' && b <= '9')
}
