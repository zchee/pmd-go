// Package layout provides core page layout types, embedded font loading, and
// standalone per-page SVG export for Portable Markdown documents.
package layout

import (
	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

// Units measures distances in thousandths of a point.
type Units = int64

// LayoutVersion is the layout specification version implemented by this package.
const LayoutVersion = parser.LayoutVersion

// Page holds page dimensions and margins in Units.
type Page = style.Page

// Glyph is one shaped glyph within a TextRun. X and Y are offsets from the
// run's origin on the baseline, with Y pointing up.
type Glyph struct {
	ID uint32
	X  Units
	Y  Units
	// Cluster is the byte offset in TextRun.Text where this glyph's source text starts.
	Cluster uint32
}

// TextRun is a sequence of glyphs in one face, size, and color on one line.
type TextRun struct {
	X        Units
	Baseline Units
	Face     int
	Size     Units
	Color    parser.RGB
	Features []parser.Feature
	Text     string
	Glyphs   []Glyph
}

// PartKind identifies which kind of body part subsequent page items belong to.
type PartKind uint8

const (
	PartNone PartKind = iota
	PartText
	PartCell
	PartMarker
)

// Part identifies the body element associated with items on a page. Line is
// 1-based, matching comment `at` attributes.
type Part struct {
	Kind PartKind
	Line int
	Cell int
}

// ItemKind identifies the variant of an Item painted on a page.
type ItemKind uint8

const (
	ItemRect ItemKind = iota
	ItemText
	ItemImage
	ItemAnchor
	ItemComment
	ItemField
	ItemHeading
	ItemLink
	ItemPart
	ItemLang
)

// FieldItem holds form-field metadata for an Item with Kind == ItemField.
type FieldItem struct {
	Name     string
	HasValue bool
	Value    string
	Face     int
	Size     Units
	Features []parser.Feature
}

// Item is something painted on or recorded for a page. Positions are measured
// from the page's top-left corner.
type Item struct {
	Kind    ItemKind
	HasLang bool
	Color   parser.RGB

	X      Units
	Y      Units
	Width  Units
	Height Units

	Run TextRun

	// Image is an index into Result.Images.
	Image   int
	Comment int
	Heading int

	// Field holds form-field metadata when Kind == ItemField.
	Field *FieldItem

	ID     string
	Target string
	Lang   string

	Part Part
}

// Offset shifts the item right and down.
func (it *Item) Offset(right, down Units) {
	switch it.Kind {
	case ItemRect, ItemImage, ItemAnchor, ItemComment, ItemField, ItemHeading, ItemLink:
		it.X += right
		it.Y += down
	case ItemText:
		it.Run.X += right
		it.Run.Baseline += down
	case ItemPart, ItemLang:
	}
}

// ShiftDown moves the item down by by units.
func (it *Item) ShiftDown(by Units) {
	it.Offset(0, by)
}

// Image is an embedded image used by one or more pages.
type Image struct {
	ID        string
	MediaType string
	Bytes     []byte
	Width     Units
	Height    Units
}

// Result is a document laid out into pages.
type Result struct {
	Page     Page
	Pages    [][]Item
	Labels   []string
	Warnings []*parser.Error
	fonts    *fonts
	Images   []Image
}

// Faces returns the embedded font asset IDs in face index order.
func (r *Result) Faces() []string {
	if r == nil || r.fonts == nil {
		return nil
	}
	faces := make([]string, len(r.fonts.Faces))
	for i := range r.fonts.Faces {
		faces[i] = r.fonts.Faces[i].Asset
	}
	return faces
}
