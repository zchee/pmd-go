package mdlex

import (
	"strings"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/ucd16"
)

// MaxLabelChars is the maximum length of a link reference label in code points.
const MaxLabelChars = 999

// MaxLinkParens is the maximum nesting depth of balanced parentheses in a link destination.
const MaxLinkParens = 32

// NormalizeLabel collapses runs of space, tab, and LF to single spaces and
// performs CommonMark/PMD Unicode 16.0.0 case folding (toLower followed by
// toUpper, keeping dotless 'ı' distinct).
func NormalizeLabel(label string) string {
	var out strings.Builder
	out.Grow(len(label))
	inSpace := false
	hasWord := false
	for _, r := range label {
		if r == ' ' || r == '\t' || r == '\n' {
			inSpace = true
			continue
		}
		if inSpace && hasWord {
			out.WriteByte(' ')
		}
		inSpace = false
		hasWord = true
		ucd16.AppendCaseFold(&out, r)
	}
	return out.String()
}

// LabelAt returns the byte offset immediately after the closing ']' of a link
// reference label starting at src[at] == '['.
func LabelAt(src string, at int) (int, bool) {
	if at >= len(src) || src[at] != '[' {
		return 0, false
	}
	i := at + 1
	chars := 0
	blank := true
	for {
		if i >= len(src) {
			return 0, false
		}
		c := src[i]
		switch {
		case c == ']':
			if blank {
				return 0, false
			}
			return i + 1, true
		case c == '[':
			return 0, false
		case c == '\\' && i+1 < len(src) && (src[i+1] == '[' || src[i+1] == ']' || src[i+1] == '\\'):
			i += 2
			chars += 2
			blank = false
		default:
			_, size := utf8.DecodeRuneInString(src[i:])
			if size < 1 {
				size = 1
			}
			chars++
			if c != ' ' && c != '\t' && c != '\n' {
				blank = false
			}
			i += size
		}
		if chars > MaxLabelChars {
			return 0, false
		}
	}
}

// SkipBlank skips spaces and tabs, plus at most one line feed and the spaces
// and tabs that follow it.
func SkipBlank(s string, at int) int {
	blank := func(pos int) int {
		for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
			pos++
		}
		return pos
	}
	end := blank(at)
	if end < len(s) && s[end] == '\n' {
		return blank(end + 1)
	}
	return end
}

func writeOneTargetChar(src string, out *strings.Builder, i *int) {
	c := src[*i]
	switch {
	case c == '\\' && *i+1 < len(src) && IsASCIIPunct(src[*i+1]):
		out.WriteByte(src[*i+1])
		*i += 2
	case c == '&':
		if chars, n, ok := ucd16.Reference(src[*i:]); ok {
			out.WriteString(chars)
			*i += n
		} else {
			out.WriteByte('&')
			*i++
		}
	default:
		r, size := utf8.DecodeRuneInString(src[*i:])
		out.WriteRune(r)
		if size < 1 {
			size = 1
		}
		*i += size
	}
}

// TargetAt parses a CommonMark link destination starting at src[at], returning
// the unescaped target string and the byte offset immediately after it.
func TargetAt(src string, at int) (string, int, bool) {
	var out strings.Builder
	i := at
	if i < len(src) && src[i] == '<' {
		i++
		for {
			if i >= len(src) {
				return "", 0, false
			}
			switch src[i] {
			case '>':
				return out.String(), i + 1, true
			case '<', '\n':
				return "", 0, false
			default:
				writeOneTargetChar(src, &out, &i)
			}
		}
	}
	parens := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ')' && parens == 0:
			return out.String(), i, true
		case c == ')':
			parens--
			out.WriteByte(')')
			i++
		case c == '(' && parens == MaxLinkParens:
			return "", 0, false
		case c == '(':
			parens++
			out.WriteByte('(')
			i++
		case c == ' ' || IsASCIIControl(c):
			if parens != 0 {
				return "", 0, false
			}
			return out.String(), i, true
		default:
			writeOneTargetChar(src, &out, &i)
		}
	}
	if parens != 0 {
		return "", 0, false
	}
	return out.String(), i, true
}

// TitleAt parses a CommonMark link title starting at src[at], returning the
// unescaped title string and the byte offset immediately after its closing delimiter.
func TitleAt(src string, at int) (string, int, bool) {
	if at >= len(src) {
		return "", 0, false
	}
	var closeByte byte
	switch src[at] {
	case '(':
		closeByte = ')'
	case '"', '\'':
		closeByte = src[at]
	default:
		return "", 0, false
	}
	var title strings.Builder
	i := at + 1
	for {
		if i >= len(src) {
			return "", 0, false
		}
		c := src[i]
		switch {
		case c == closeByte:
			return title.String(), i + 1, true
		case c == '(' && closeByte == ')':
			return "", 0, false
		case c == '\n':
			next := SkipBlank(src, i)
			if next < len(src) && src[next] == '\n' {
				return "", 0, false
			}
			writeOneTargetChar(src, &title, &i)
		default:
			writeOneTargetChar(src, &title, &i)
		}
	}
}

// ParseDefinition parses a single CommonMark link reference definition starting
// at byte offset at in text.
func ParseDefinition(text string, at int) (label, target, title string, next int, ok bool) {
	blanks := func(pos int) int {
		for pos < len(text) && (text[pos] == ' ' || text[pos] == '\t') {
			pos++
		}
		return pos
	}
	lineEnd := func(pos int) (int, bool) {
		end := blanks(pos)
		if end >= len(text) {
			return end, true
		}
		if text[end] == '\n' {
			return end + 1, true
		}
		return 0, false
	}
	start := blanks(at)
	closePos, ok := LabelAt(text, start)
	if !ok || closePos >= len(text) || text[closePos] != ':' {
		return "", "", "", 0, false
	}
	from := SkipBlank(text, closePos+1)
	target, end, ok := TargetAt(text, from)
	if !ok || end == from {
		return "", "", "", 0, false
	}
	label = text[start+1 : closePos-1]
	after := SkipBlank(text, end)
	if after > end {
		if t, closeTitle, hasTitle := TitleAt(text, after); hasTitle {
			if nextPos, endOK := lineEnd(closeTitle); endOK {
				return label, target, t, nextPos, true
			}
		}
	}
	nextPos, endOK := lineEnd(end)
	if !endOK {
		return "", "", "", 0, false
	}
	return label, target, "", nextPos, true
}
