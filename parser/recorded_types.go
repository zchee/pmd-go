package parser

// LayoutVersion is the layout specification version supported by this package.
const LayoutVersion uint32 = 1

// RGB stores an sRGB colour as red, green, blue bytes.
type RGB = [3]uint8

// Feature is an OpenType feature tag and integer value pair.
type Feature struct {
	Tag   [4]byte
	Value uint32
}

// Recorded is a parsed %PMD:layout section.
type Recorded struct {
	Version uint32
	Faces   []string
	Pages   []RecordedPage
}

// RecordedPage holds the records belonging to one page in painting order.
type RecordedPage struct {
	Line    int
	Width   int64
	Height  int64
	Label   string
	Records []Record
}

// RecordKind identifies a record line in %PMD:layout.
type RecordKind uint8

const (
	RecordRect RecordKind = iota
	RecordFont
	RecordText
	RecordImage
	RecordAnchor
	RecordComment
	RecordField
	RecordHeading
	RecordLink
	RecordBlock
	RecordMarker
	RecordLang
)

// WordPos pairs a left-edge x position (in units) with a shaped word string.
type WordPos struct {
	X    int64
	Text string
}

// Record is one parsed record from a %PMD:layout page.
type Record struct {
	Kind RecordKind

	// Geometry shared across Rect, Image, Anchor, Comment, Field, Heading, Link.
	X      int64
	Y      int64
	Width  int64
	Height int64

	// Rect / Font.
	Color RGB

	// Font.
	Face     int
	Size     int64
	Features []Feature

	// Text.
	Baseline int64
	Words    []WordPos

	// Image / Anchor / Link.
	Asset  string
	ID     string
	Target string

	// Comment / Heading.
	Index int

	// Field.
	Name     string
	HasValue bool
	Value    string

	// Block / Marker.
	Line    int
	HasCell bool
	Cell    int

	// Lang.
	HasTag bool
	Tag    string
}
