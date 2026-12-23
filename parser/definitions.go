package parser

import (
	"strings"

	"github.com/zchee/pmd-go/internal/mdlex"
)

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
	if len(label) > 4*mdlex.MaxLabelChars || d.first == nil {
		return "", "", false
	}
	at, ok := d.first[mdlex.NormalizeLabel(label)]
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
		label, target, title, end, ok := mdlex.ParseDefinition(text, at)
		if !ok {
			break
		}
		if d.first == nil {
			d.first = make(map[string]int)
		}
		key := mdlex.NormalizeLabel(label)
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
