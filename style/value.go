package style

import (
	"strings"

	"github.com/zchee/pmd-go/internal/num128"
	"github.com/zchee/pmd-go/parser"
)

// Units represents a computed length in thousandths of a point.
type Units = int64

// PT is the number of Units in one typographic point (1/72 inch).
const PT Units = 1000

// Scale is the fixed-point factor for written numbers (four decimal places).
const Scale int64 = 10_000

// DivRound computes Euclidean half-up division floor((2*a*b + den) / (2*den))
// using 128-bit intermediate arithmetic. den must be strictly positive.
func DivRound(a, b, den int64) int64 {
	return num128.MulDivRound(a, b, den)
}

// RGB stores an sRGB color as red, green, blue bytes.
type RGB = parser.RGB

// Feature is an OpenType feature tag and integer value pair.
type Feature = parser.Feature

type unit uint8

const (
	unitPt unit = iota
	unitIn
	unitPx
	unitMm
	unitCm
	unitEm
	unitPercent
)

type length struct {
	scaled int64
	unit   unit
}

// resolve converts a parsed length into Units. em is the reference font size
// for em units, and whole is the reference length for percentages.
func (l length) resolve(em, whole Units) Units {
	switch l.unit {
	case unitPt:
		return DivRound(l.scaled, 1000, Scale)
	case unitIn:
		return DivRound(l.scaled, 72_000, Scale)
	case unitPx:
		return DivRound(l.scaled, 750, Scale)
	case unitMm:
		return DivRound(l.scaled, 360_000, Scale*127)
	case unitCm:
		return DivRound(l.scaled, 3_600_000, Scale*127)
	case unitEm:
		return DivRound(l.scaled, em, Scale)
	case unitPercent:
		return DivRound(l.scaled, whole, Scale*100)
	default:
		panic("style: unknown unit")
	}
}

// Direction specifies base paragraph reading direction.
type Direction uint8

const (
	DirectionLTR Direction = iota
	DirectionRTL
)

// TextAlign specifies logical horizontal text alignment.
type TextAlign uint8

const (
	AlignStart TextAlign = iota
	AlignEnd
	AlignCenter
	AlignJustify
)

// ListStyle specifies the marker style of a list.
type ListStyle uint8

const (
	ListDisc ListStyle = iota
	ListDecimal
	ListNone
)

// Break specifies a break-before or break-after constraint.
// Ordering matches priority: Auto < Avoid < Column < Page.
type Break uint8

const (
	BreakAuto Break = iota
	BreakAvoid
	BreakColumn
	BreakPage
)

// LineHeightKind distinguishes unitless line-height multipliers from lengths.
type LineHeightKind uint8

const (
	LineHeightNumber LineHeightKind = iota
	LineHeightLength
)

// LineHeight is either a font-size multiplier scaled by Scale or a fixed length.
type LineHeight struct {
	Kind  LineHeightKind
	Value int64
}

// SizeKind identifies a width or height specification.
type SizeKind uint8

const (
	SizeAuto SizeKind = iota
	SizeLength
	SizePercent
)

// Size holds a width or height value (auto, length in Units, or percentage
// scaled by Scale).
type Size struct {
	Kind  SizeKind
	Value int64
}

// Resolve computes the size in Units against container. It returns ok=false
// for SizeAuto.
func (s Size) Resolve(container Units) (Units, bool) {
	switch s.Kind {
	case SizeAuto:
		return 0, false
	case SizeLength:
		return s.Value, true
	case SizePercent:
		return DivRound(s.Value, container, 100*Scale), true
	default:
		return 0, false
	}
}

// Border describes a solid border edge.
type Border struct {
	Width Units
	Color RGB
}

// Sides holds values for the four logical edges of a box.
type Sides[T any] struct {
	Top    T
	Bottom T
	Start  T
	End    T
}

type side uint8

const (
	sideTop side = iota
	sideBottom
	sideStart
	sideEnd
)

func (s *Sides[T]) set(edge side, value T) {
	switch edge {
	case sideTop:
		s.Top = value
	case sideBottom:
		s.Bottom = value
	case sideStart:
		s.Start = value
	case sideEnd:
		s.End = value
	}
}

// NumberMarks configures how canonical numbers in number columns are displayed.
type NumberMarks struct {
	// Decimal replaces the decimal point.
	Decimal string
	// Group separates groups of three integer digits. Empty means no grouping.
	Group string
	// Minus replaces the leading minus sign.
	Minus string
}

// Show formats a canonical number string (such as "-1238.50") using these marks.
func (m NumberMarks) Show(number string) string {
	digits, negative := strings.CutPrefix(number, "-")
	whole, fraction, hasFraction := strings.Cut(digits, ".")

	var b strings.Builder
	b.Grow(len(number) + 8)
	if negative {
		b.WriteString(m.Minus)
	}
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteString(m.Group)
		}
		b.WriteByte(whole[i])
	}
	if hasFraction && len(fraction) > 0 {
		b.WriteString(m.Decimal)
		b.WriteString(fraction)
	}
	return b.String()
}

// Style holds the computed style of an element with resolved lengths in Units.
type Style struct {
	// Inherited properties.
	FontFamily  []string
	FontSize    Units
	FontWeight  uint16
	Italic      bool
	Features    []Feature
	LineHeight  LineHeight
	Color       RGB
	Direction   Direction
	TextAlign   TextAlign
	TextIndent  Units
	Underline   bool
	LineThrough bool
	Orphans     uint32
	Widows      uint32
	ListStyle   ListStyle
	NumberMarks NumberMarks

	// Non-inherited properties.
	Background *RGB
	// Top and Bottom are always non-nil lengths. Nil at Start or End means auto.
	Margin           Sides[*Units]
	Padding          Sides[Units]
	Border           Sides[*Border]
	Width            Size
	Height           Size
	BreakBefore      Break
	BreakAfter       Break
	BreakInsideAvoid bool
	PageLabel        *PageLabel
	ColumnCount      uint32
	// ColumnGap is nil when set to normal (one em).
	ColumnGap     *Units
	ColumnBalance bool
	ColumnSpanAll bool
}

var zeroUnits Units

func initialStyle() Style {
	return Style{
		FontSize:    12 * PT,
		FontWeight:  400,
		LineHeight:  LineHeight{Kind: LineHeightNumber, Value: 12_000},
		Color:       RGB{0, 0, 0},
		Direction:   DirectionLTR,
		TextAlign:   AlignStart,
		Orphans:     2,
		Widows:      2,
		ListStyle:   ListDisc,
		NumberMarks: NumberMarks{Decimal: ".", Group: "", Minus: "-"},
		Margin: Sides[*Units]{
			Top:    &zeroUnits,
			Bottom: &zeroUnits,
			Start:  &zeroUnits,
			End:    &zeroUnits,
		},
		Width:         Size{Kind: SizeAuto},
		Height:        Size{Kind: SizeAuto},
		BreakBefore:   BreakAuto,
		BreakAfter:    BreakAuto,
		ColumnCount:   1,
		ColumnBalance: true,
	}
}

func (s Style) inherit() Style {
	child := initialStyle()
	child.FontFamily = s.FontFamily
	child.FontSize = s.FontSize
	child.FontWeight = s.FontWeight
	child.Italic = s.Italic
	child.Features = s.Features
	child.LineHeight = s.LineHeight
	child.Color = s.Color
	child.Direction = s.Direction
	child.TextAlign = s.TextAlign
	child.TextIndent = s.TextIndent
	child.Underline = s.Underline
	child.LineThrough = s.LineThrough
	child.Orphans = s.Orphans
	child.Widows = s.Widows
	child.ListStyle = s.ListStyle
	child.NumberMarks = s.NumberMarks
	return child
}

// ResolvedColumnGap returns the space between adjacent columns in Units.
// A nil ColumnGap ("normal") resolves to one em of the element's FontSize.
func (s *Style) ResolvedColumnGap() Units {
	if s.ColumnGap != nil {
		return *s.ColumnGap
	}
	return s.FontSize
}

// ResolvedLineHeight returns the line height in Units. A unitless number is
// multiplied against the element's FontSize and rounded half up.
func (s *Style) ResolvedLineHeight() Units {
	if s.LineHeight.Kind == LineHeightLength {
		return s.LineHeight.Value
	}
	return DivRound(s.LineHeight.Value, s.FontSize, Scale)
}
