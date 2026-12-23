package parser

import (
	"strings"
	"unicode"
)

// Recalculated returns src with every table formula cell updated to match its
// formula result while preserving pipe alignment where the new number fits.
func Recalculated(src string) (string, error) {
	text := src
	rounds := strings.Count(text, "\n") + 1
	for range rounds {
		doc, err := Parse(text)
		if err != nil {
			return "", err
		}
		fixes := tableFixes(doc)
		if len(fixes) == 0 {
			break
		}
		lines := strings.Split(text, "\n")
		changed := false
		for _, fix := range fixes {
			idx := fix.line - 1
			if idx < 0 || idx >= len(lines) {
				continue
			}
			if written, ok := withTableCell(lines[idx], fix.column, fix.value); ok {
				if written != lines[idx] {
					changed = true
					lines[idx] = written
				}
			}
		}
		if !changed {
			break
		}
		text = strings.Join(lines, "\n")
	}
	return text, nil
}

func withTableCell(line string, column int, value string) (string, bool) {
	firstPipe := strings.IndexByte(line, '|')
	if firstPipe < 0 {
		return "", false
	}
	start := firstPipe + 1
	cell := 0
	for at := start; at < len(line); {
		switch line[at] {
		case '\\':
			at += 2
		case '|':
			if cell == column {
				held := line[start:at]
				trimmed := strings.TrimSpace(held)
				after := 1
				if len(trimmed) > 0 {
					after = max(len(held)-len(strings.TrimRightFunc(held, unicode.IsSpace)), 1)
				}
				before := max(len(held)-after-len(value), 1)
				var out strings.Builder
				out.Grow(len(line) + len(value))
				out.WriteString(line[:start])
				for range before {
					out.WriteByte(' ')
				}
				out.WriteString(value)
				for range after {
					out.WriteByte(' ')
				}
				out.WriteString(line[at:])
				return out.String(), true
			}
			cell++
			start = at + 1
			at++
		default:
			at++
		}
	}
	return "", false
}
