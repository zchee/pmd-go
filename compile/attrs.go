package compile

import (
	"slices"
	"strings"

	"github.com/zchee/pmd-go/parser"
)

func isAttrName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !isASCIIAlnumByte(b) && b != '-' && b != '_' && b != ':' {
			return false
		}
	}
	return true
}

func isAttrKey(s string) bool {
	if s == "" || !isASCIIAlphaByte(s[0]) {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !isASCIIAlnumByte(b) && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

// parseAttrs parses a complete `{#id .class key=value key="quoted value"}` block.
func parseAttrs(s string) (parser.Attrs, bool) {
	attrs, end, ok := parseAttrsAt(s)
	if !ok || end != len(s) {
		return parser.Attrs{}, false
	}
	return attrs, true
}

// parseAttrsAt parses an attribute block at the start of s, returning the
// parsed attributes and the byte offset immediately after the closing '}'.
func parseAttrsAt(s string) (parser.Attrs, int, bool) {
	if len(s) == 0 || s[0] != '{' {
		return parser.Attrs{}, 0, false
	}
	var attrs parser.Attrs
	i := 1
	for {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i >= len(s) {
			return parser.Attrs{}, 0, false
		}
		if s[i] == '}' {
			break
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '=' && s[i] != '}' && s[i] != '\n' {
			i++
		}
		if i >= len(s) {
			return parser.Attrs{}, 0, false
		}
		word := s[start:i]
		if s[i] == '=' {
			if !isAttrKey(word) {
				return parser.Attrs{}, 0, false
			}
			i++
			if i >= len(s) {
				return parser.Attrs{}, 0, false
			}
			var value string
			if s[i] == '"' {
				i++
				var b strings.Builder
				for {
					if i >= len(s) {
						return parser.Attrs{}, 0, false
					}
					c := s[i]
					if c == '"' {
						i++
						break
					}
					if c == '\n' {
						return parser.Attrs{}, 0, false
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
					return parser.Attrs{}, 0, false
				}
				value = b.String()
			} else {
				from := i
				for i < len(s) && s[i] != ' ' && s[i] != '}' {
					if s[i] == '"' || s[i] == '{' || s[i] == '\n' {
						return parser.Attrs{}, 0, false
					}
					i++
				}
				if i >= len(s) || i == from {
					return parser.Attrs{}, 0, false
				}
				value = s[from:i]
			}
			attrs.Pairs = append(attrs.Pairs, parser.Entry{Key: word, Value: value})
		} else if id, ok := strings.CutPrefix(word, "#"); ok {
			if !isAttrName(id) || attrs.HasID {
				return parser.Attrs{}, 0, false
			}
			attrs.HasID = true
			attrs.ID = id
		} else if cls, ok := strings.CutPrefix(word, "."); ok {
			if !isAttrName(cls) {
				return parser.Attrs{}, 0, false
			}
			attrs.Classes = append(attrs.Classes, cls)
		} else {
			return parser.Attrs{}, 0, false
		}
	}
	if len(attrs.Pairs) > 1 {
		keys := make([]string, len(attrs.Pairs))
		for k, p := range attrs.Pairs {
			keys[k] = p.Key
		}
		slices.Sort(keys)
		for k := 1; k < len(keys); k++ {
			if keys[k] == keys[k-1] {
				return parser.Attrs{}, 0, false
			}
		}
	}
	return attrs, i + 1, true
}

// splitTrailingAttrs splits `Title {#id}` into its text and attribute block.
func splitTrailingAttrs(s string) (string, parser.Attrs) {
	if !strings.HasSuffix(s, "}") {
		return s, parser.Attrs{}
	}
	for i := range len(s) {
		if s[i] == '{' && (i == 0 || s[i-1] == ' ') {
			if attrs, ok := parseAttrs(s[i:]); ok {
				return strings.TrimRight(s[:i], " \t"), attrs
			}
		}
	}
	return s, parser.Attrs{}
}
