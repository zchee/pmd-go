package parser

import (
	"slices"
	"strings"
)

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlnum(b byte) bool {
	return isASCIIAlpha(b) || isASCIIDigit(b)
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') ||
		(b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

func isASCIIControl(b byte) bool {
	return b < 0x20 || b == 0x7f
}

func isAttrName(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !isASCIIAlnum(b) && b != '-' && b != '_' && b != ':' {
			return false
		}
	}
	return true
}

func isAttrKey(s string) bool {
	if len(s) == 0 || !isASCIIAlpha(s[0]) {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !isASCIIAlnum(b) && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

// ParseAttrs parses a whole `{#id .class key=value key="quoted value"}` block.
func ParseAttrs(s string) (Attrs, bool) {
	return parseAttrs(s)
}

// ParseAttrsAt parses the attribute block that s starts with, returning it
// and the byte offset immediately after its closing brace.
func ParseAttrsAt(s string) (Attrs, int, bool) {
	return parseAttrsAt(s)
}

// SplitTrailingAttrs splits "Title {#id}" into its text and attributes.
// Text without a valid trailing attribute block is returned whole.
func SplitTrailingAttrs(s string) (string, Attrs) {
	return splitTrailingAttrs(s)
}

// parseAttrs parses a whole `{#id .class key=value key="quoted value"}` block.
func parseAttrs(s string) (Attrs, bool) {
	attrs, end, ok := parseAttrsAt(s)
	if !ok || end != len(s) {
		return Attrs{}, false
	}
	return attrs, true
}

// parseAttrsAt parses the attribute block that s starts with, returning it
// and the byte offset immediately after its closing brace.
//
// Parsing stops at the first byte that is not valid attribute syntax so a
// failed attempt costs no more than the valid prefix before it.
func parseAttrsAt(s string) (Attrs, int, bool) {
	if len(s) == 0 || s[0] != '{' {
		return Attrs{}, 0, false
	}
	var attrs Attrs
	i := 1
	for {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i >= len(s) {
			return Attrs{}, 0, false
		}
		if s[i] == '}' {
			break
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '=' && s[i] != '}' && s[i] != '\n' {
			i++
		}
		if i >= len(s) {
			return Attrs{}, 0, false
		}
		word := s[start:i]
		switch {
		case s[i] == '=':
			if !isAttrKey(word) {
				return Attrs{}, 0, false
			}
			i++
			if i >= len(s) {
				return Attrs{}, 0, false
			}
			var value string
			if s[i] == '"' {
				i++
				var b strings.Builder
				for {
					if i >= len(s) {
						return Attrs{}, 0, false
					}
					c := s[i]
					if c == '"' {
						i++
						break
					}
					if c == '\n' {
						return Attrs{}, 0, false
					}
					if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
						b.WriteByte(s[i+1])
						i += 2
						continue
					}
					b.WriteByte(c)
					i++
				}
				if i >= len(s) || (s[i] != ' ' && s[i] != '}') {
					return Attrs{}, 0, false
				}
				value = b.String()
			} else {
				from := i
				for i < len(s) && s[i] != ' ' && s[i] != '}' {
					if s[i] == '"' || s[i] == '{' || s[i] == '\n' {
						return Attrs{}, 0, false
					}
					i++
				}
				if i >= len(s) || i == from {
					return Attrs{}, 0, false
				}
				value = s[from:i]
			}
			attrs.Pairs = append(attrs.Pairs, Entry{Key: word, Value: value})
		case strings.HasPrefix(word, "#"):
			id := word[1:]
			if !isAttrName(id) || attrs.HasID {
				return Attrs{}, 0, false
			}
			attrs.HasID = true
			attrs.ID = id
		case strings.HasPrefix(word, "."):
			class := word[1:]
			if !isAttrName(class) {
				return Attrs{}, 0, false
			}
			attrs.Classes = append(attrs.Classes, class)
		default:
			return Attrs{}, 0, false
		}
	}
	if len(attrs.Pairs) > 1 {
		keys := make([]string, len(attrs.Pairs))
		for k := range attrs.Pairs {
			keys[k] = attrs.Pairs[k].Key
		}
		slices.Sort(keys)
		for k := 1; k < len(keys); k++ {
			if keys[k-1] == keys[k] {
				return Attrs{}, 0, false
			}
		}
	}
	return attrs, i + 1, true
}

// splitTrailingAttrs splits "Title {#id}" into its text and attributes.
// Text without a valid trailing attribute block is returned whole.
func splitTrailingAttrs(s string) (string, Attrs) {
	if !strings.HasSuffix(s, "}") {
		return s, Attrs{}
	}
	for open := range len(s) {
		if s[open] == '{' && (open == 0 || s[open-1] == ' ') {
			if attrs, ok := parseAttrs(s[open:]); ok {
				return strings.TrimRight(s[:open], " \t"), attrs
			}
		}
	}
	return s, Attrs{}
}
