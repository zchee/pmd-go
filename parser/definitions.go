package parser

import (
	"strings"
	"unicode"
)

// maxLabelChars is the maximum length of a link reference label in code points.
const maxLabelChars = 999

// definitions collects link reference definitions in document order and resolves
// labels using CommonMark whitespace normalization and Unicode case folding.
type definitions struct {
	list  []Definition
	first map[string]int
	named []bool
}

func (d *definitions) isEmpty() bool {
	return len(d.list) == 0
}

// get looks up a label as written between brackets and marks its definition used.
func (d *definitions) get(label string) (string, string, bool) {
	if len(label) > 4*maxLabelChars || d.first == nil {
		return "", "", false
	}
	at, ok := d.first[normalizeLabel(label)]
	if !ok {
		return "", "", false
	}
	d.named[at] = true
	found := &d.list[at]
	return found.Target, found.Title, true
}

// leading consumes all link reference definitions at the start of paragraph text
// (whose first line is 1-based line) and returns the offset where remaining text starts.
func (d *definitions) leading(text string, line int) int {
	at := 0
	for {
		label, target, title, end, ok := parseDefinition(text, at)
		if !ok {
			break
		}
		if d.first == nil {
			d.first = make(map[string]int)
		}
		key := normalizeLabel(label)
		first := 0
		if prev, exists := d.first[key]; exists {
			first = d.list[prev].Line
		} else {
			d.first[key] = len(d.list)
		}
		d.list = append(d.list, Definition{
			Line:   line,
			Name:   label,
			Target: target,
			Title:  title,
			First:  first,
		})
		d.named = append(d.named, false)
		line += strings.Count(text[at:end], "\n")
		at = end
	}
	return at
}

func (d *definitions) intoList() []Definition {
	for i := range d.list {
		d.list[i].Used = d.named[i]
	}
	return d.list
}

// normalizeLabel collapses runs of space, tab, and LF to single spaces and
// performs CommonMark Unicode case folding (toLower followed by toUpper,
// keeping dotless 'ı' distinct).
func normalizeLabel(label string) string {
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
		foldLabelRune(&out, r)
	}
	return out.String()
}

// foldLabelRune applies CommonMark's to_lowercase().flat_map(to_uppercase)
// mapping with 'ı' preserved. Special multi-rune expansions are handled
// explicitly so stdlib-only code matches full Unicode case folding.
func foldLabelRune(out *strings.Builder, r rune) {
	switch r {
	case 'ı':
		out.WriteRune('ı')
	case 'ß', 'ẞ':
		out.WriteString("SS")
	case 'İ':
		out.WriteString("I\u0307")
	case 'ﬀ':
		out.WriteString("FF")
	case 'ﬁ':
		out.WriteString("FI")
	case 'ﬂ':
		out.WriteString("FL")
	case 'ﬃ':
		out.WriteString("FFI")
	case 'ﬄ':
		out.WriteString("FFL")
	case 'ﬅ', 'ﬆ':
		out.WriteString("ST")
	case 'ŉ':
		out.WriteString("\u02BCN")
	case 'ǰ':
		out.WriteString("J\u030C")
	case 'ΐ':
		out.WriteString("\u0399\u0308\u0301")
	case 'ΰ':
		out.WriteString("\u03A5\u0308\u0301")
	case 'և':
		out.WriteString("\u0535\u0552")
	case 'ẖ':
		out.WriteString("H\u0331")
	case 'ẗ':
		out.WriteString("T\u0308")
	case 'ẘ':
		out.WriteString("W\u030A")
	case 'ẙ':
		out.WriteString("Y\u030A")
	case 'ẚ':
		out.WriteString("A\u02BE")
	case 'ὐ':
		out.WriteString("\u03A5\u0313")
	case 'ὒ':
		out.WriteString("\u03A5\u0313\u0300")
	case 'ὔ':
		out.WriteString("\u03A5\u0313\u0301")
	case 'ὖ':
		out.WriteString("\u03A5\u0313\u0342")
	default:
		out.WriteRune(unicode.ToUpper(unicode.ToLower(r)))
	}
}

// labelAt returns the byte offset immediately after the closing ']' of a link
// reference label starting at src[at] == '['.
func labelAt(src string, at int) (int, bool) {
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
			if c&0xc0 != 0x80 {
				chars++
			}
			if c != ' ' && c != '\t' && c != '\n' {
				blank = false
			}
			i++
		}
		if chars > maxLabelChars {
			return 0, false
		}
	}
}

func parseDefinition(text string, at int) (label, target, title string, next int, ok bool) {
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
	closePos, ok := labelAt(text, start)
	if !ok || closePos >= len(text) || text[closePos] != ':' {
		return "", "", "", 0, false
	}
	from := skipBlank(text, closePos+1)
	target, end, ok := targetAt(text, from)
	if !ok || end == from {
		return "", "", "", 0, false
	}
	label = text[start+1 : closePos-1]
	after := skipBlank(text, end)
	if after > end {
		if t, closeTitle, hasTitle := titleAt(text, after); hasTitle {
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
