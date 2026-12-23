// Package style implements the closed CSS subset used by Portable Markdown
// (PMD) documents: parsing, unit conversion, and cascade resolution.
package style

import (
	_ "embed"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/parser"
)

// DefaultStylesheet is the built-in stylesheet every document starts from.
//
//go:embed default.css
var DefaultStylesheet string

// FontFace describes an embedded font declared by an @font-face rule.
type FontFace struct {
	// Line is the 1-based file line of the @font-face rule.
	Line   int
	Family string
	// Asset is the identifier of the embedded font asset.
	Asset  string
	Weight uint16
	Italic bool
}

// Page holds physical page dimensions and margins in units.
type Page struct {
	Width        Units
	Height       Units
	MarginTop    Units
	MarginRight  Units
	MarginBottom Units
	MarginLeft   Units
}

// CounterStyle controls how page counters are formatted.
type CounterStyle uint8

const (
	CounterDecimal CounterStyle = iota
	CounterLowerRoman
	CounterUpperRoman
)

var romanParts = [...]struct {
	value   uint64
	letters string
}{
	{1000, "m"},
	{900, "cm"},
	{500, "d"},
	{400, "cd"},
	{100, "c"},
	{90, "xc"},
	{50, "l"},
	{40, "xl"},
	{10, "x"},
	{9, "ix"},
	{5, "v"},
	{4, "iv"},
	{1, "i"},
}

// Format renders number in this counter style. Roman numerals apply only to
// 1..=3999; 0 and numbers above 3999 fall back to decimal.
func (c CounterStyle) Format(number uint64) string {
	if c == CounterDecimal || number < 1 || number > 3999 {
		return strconv.FormatUint(number, 10)
	}
	left := number
	var b strings.Builder
	for _, part := range romanParts {
		for left >= part.value {
			b.WriteString(part.letters)
			left -= part.value
		}
	}
	out := b.String()
	if c == CounterUpperRoman {
		return strings.ToUpper(out)
	}
	return out
}

// PageLabel holds a block's page-label rule: starting on the block's page,
// pages are numbered from Start and labelled in Style.
type PageLabel struct {
	Style CounterStyle
	Start uint64
}

// ContentPartKind identifies the kind of one part of a margin box's content.
type ContentPartKind uint8

const (
	ContentText ContentPartKind = iota
	ContentPage
	ContentPages
	ContentMeta
)

// ContentPart is one part of a margin box's content list.
// For ContentPage and ContentPages, HasStyle distinguishes an explicit counter
// style from inheriting the page's label style.
type ContentPart struct {
	Kind     ContentPartKind
	Text     string
	Style    CounterStyle
	HasStyle bool
	Key      string
}

// MarginPosition identifies one of the six margin box slots around a page.
type MarginPosition uint8

const (
	MarginTopLeft MarginPosition = iota
	MarginTopCenter
	MarginTopRight
	MarginBottomLeft
	MarginBottomCenter
	MarginBottomRight
)

// AllMarginPositions lists every margin box slot in declaration order.
var AllMarginPositions = [6]MarginPosition{
	MarginTopLeft,
	MarginTopCenter,
	MarginTopRight,
	MarginBottomLeft,
	MarginBottomCenter,
	MarginBottomRight,
}

var marginPositionNames = [6]string{
	"top-left",
	"top-center",
	"top-right",
	"bottom-left",
	"bottom-center",
	"bottom-right",
}

func marginPositionNamed(name string) (MarginPosition, bool) {
	for i, known := range marginPositionNames {
		if known == name {
			return AllMarginPositions[i], true
		}
	}
	return 0, false
}

// IsTop reports whether p sits in the top margin rather than the bottom margin.
func (p MarginPosition) IsTop() bool {
	return p < 3
}

// Align returns the horizontal alignment of p relative to the content area.
func (p MarginPosition) Align() TextAlign {
	switch p % 3 {
	case 0:
		return AlignStart
	case 1:
		return AlignCenter
	default:
		return AlignEnd
	}
}

// MarginBox represents one margin box rule declared inside @page.
type MarginBox struct {
	// Line is the 1-based file line of the margin box rule.
	Line int
	// Content lists the content parts in order. Empty for "content: none".
	Content []ContentPart
	decls   []decl
}

// Stylesheet is the built-in default stylesheet followed by a document's style.
type Stylesheet struct {
	Fonts          []FontFace
	Page           Page
	marginBoxes    [6]*MarginBox
	firstPageBoxes [6]*MarginBox
	rules          []rule
}

// ParseStylesheet parses the default stylesheet followed by raw, if non-nil.
// Errors are returned as *parser.Error with code "bad-style".
func ParseStylesheet(raw *parser.Raw) (*Stylesheet, error) {
	sheet := &Stylesheet{}
	if err := parseInto(sheet, DefaultStylesheet, 1); err != nil {
		return nil, err
	}
	if raw != nil {
		if err := parseInto(sheet, raw.Text, raw.Line+1); err != nil {
			return nil, err
		}
	}
	return sheet, nil
}

// MarginBox returns the active margin box at position. On the first page, a
// box declared by @page :first overrides the general box at the same slot.
func (s *Stylesheet) MarginBox(position MarginPosition, firstPage bool) *MarginBox {
	idx := int(position)
	if firstPage && s.firstPageBoxes[idx] != nil {
		return s.firstPageBoxes[idx]
	}
	return s.marginBoxes[idx]
}
