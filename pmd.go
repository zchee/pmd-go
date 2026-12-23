package pmd

import (
	"github.com/zchee/pmd-go/compile"
	"github.com/zchee/pmd-go/layout"
	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

// Types re-exported from parser.
type (
	Document     = parser.Document
	Version      = parser.Version
	Entry        = parser.Entry
	Asset        = parser.Asset
	Encoding     = parser.Encoding
	Raw          = parser.Raw
	Form         = parser.Form
	Comments     = parser.Comments
	Signature    = parser.Signature
	Block        = parser.Block
	BlockKind    = parser.BlockKind
	Inline       = parser.Inline
	InlineKind   = parser.InlineKind
	Attrs        = parser.Attrs
	Definition   = parser.Definition
	TableRow     = parser.TableRow
	Cell         = parser.Cell
	Join         = parser.Join
	Align        = parser.Align
	Heading      = parser.Heading
	Field        = parser.Field
	Comment      = parser.Comment
	Error        = parser.Error
	Recorded     = parser.Recorded
	RecordedPage = parser.RecordedPage
	Record       = parser.Record
	Table        = parser.Table
	Caption      = parser.Caption
	Column       = parser.Column
	ColumnKind   = parser.ColumnKind
)

// Types re-exported from style.
type (
	Style      = style.Style
	Stylesheet = style.Stylesheet
	Page       = style.Page
	Units      = style.Units
)

// Types re-exported from layout.
type (
	Layout    = layout.Result
	Item      = layout.Item
	ItemKind  = layout.ItemKind
	FieldItem = layout.FieldItem
	Part      = layout.Part
	PartKind  = layout.PartKind
	TextRun   = layout.TextRun
	Glyph     = layout.Glyph
	Image     = layout.Image
)

// Types re-exported from compile.
type (
	Compiled       = compile.Compiled
	CompileSources = compile.Sources
	CompileLoad    = compile.Load
	CompileOrigin  = compile.Origin
	CompileNote    = compile.Note
	CompileError   = compile.Error
	Unwritable     = compile.Unwritable
)

// Constants re-exported from parser, layout, and compile.
const (
	LayoutVersion  = parser.LayoutVersion
	EncodingUTF8   = parser.EncodingUTF8
	EncodingBase64 = parser.EncodingBase64
	ItemRect       = layout.ItemRect
	ItemText       = layout.ItemText
	ItemImage      = layout.ItemImage
	ItemAnchor     = layout.ItemAnchor
	ItemComment    = layout.ItemComment
	ItemField      = layout.ItemField
	ItemHeading    = layout.ItemHeading
	ItemLink       = layout.ItemLink
	ItemPart       = layout.ItemPart
	ItemLang       = layout.ItemLang
	PartNone       = layout.PartNone
	PartText       = layout.PartText
	PartCell       = layout.PartCell
	PartMarker     = layout.PartMarker
	OriginMarkdown = compile.OriginMarkdown
	OriginStyle    = compile.OriginStyle
)

// DefaultStylesheet is the built-in stylesheet every document starts from.
var DefaultStylesheet = style.DefaultStylesheet

// Parse parses a PMD 0.1 file. Whole-document validation rules live in Check.
func Parse(src string) (*Document, error) {
	return parser.Parse(src)
}

// Check validates all whole-document rules and returns errors in stable
// file-line order.
func Check(doc *Document) []*Error {
	return parser.Check(doc)
}

// ToJSON serializes doc as compact JSON matching the reference key order and
// escaping. Asset contents are omitted.
func ToJSON(doc *Document) string {
	return parser.ToJSON(doc)
}

// WithField returns src with value recorded for form field name in %PMD:form.
// A nil value or whitespace-only value removes the entry.
func WithField(src, name string, value *string) (string, error) {
	return parser.WithField(src, name, value)
}

// WithLayout returns src with recorded as its %PMD:layout section (with no
// trailing newline), inserting it in section order or removing it when nil.
func WithLayout(src string, recorded *string) (string, error) {
	return parser.WithLayout(src, recorded)
}

// Recalculated returns src with every table formula cell updated to match its
// formula result while preserving pipe alignment where the new number fits.
func Recalculated(src string) (string, error) {
	return parser.Recalculated(src)
}

// ParseRecorded parses a %PMD:layout section into a Recorded structure.
func ParseRecorded(raw *Raw) (*Recorded, error) {
	return parser.ParseRecorded(raw)
}

// ParseStylesheet parses a %PMD:style section into a Stylesheet.
func ParseStylesheet(raw *Raw) (*Stylesheet, error) {
	return style.ParseStylesheet(raw)
}

// ComputeLayout paginates doc and computes its layout.
func ComputeLayout(doc *Document) (*Layout, error) {
	return layout.Compute(doc)
}

// Paint reconstructs a Layout directly from doc's recorded %PMD:layout section
// without running pagination or CSS style resolution.
func Paint(doc *Document) (*Layout, error) {
	return layout.Paint(doc)
}

// Compile compiles CommonMark and GFM Markdown into a canonical PMD document.
func Compile(source string, sources CompileSources) (*Compiled, error) {
	return compile.Compile(source, sources)
}

// WriteBody serializes blocks into canonical PMD body text (with no trailing
// newline). It returns an *Unwritable error unless the serialized text parses
// back to an equivalent block tree.
func WriteBody(blocks []Block) (string, error) {
	return compile.WriteBody(blocks)
}

// Tidy returns the nearest block tree that canonical PMD body text can express.
func Tidy(blocks []Block) []Block {
	return compile.Tidy(blocks)
}
