package parser

import (
	"strconv"
	"strings"
)

// NoRune represents the absence of a surrounding character (start or end of
// text) when calling Flanking. It must not collide with U+0000.
const NoRune rune = -1

// Version identifies a PMD format version (major, minor).
type Version struct {
	Major uint32
	Minor uint32
}

// Entry is a key/value pair used in meta and form sections.
type Entry struct {
	Key   string
	Value string
}

// Document is a parsed PMD file.
type Document struct {
	Version     Version
	Meta        []Entry
	Body        []Block
	Definitions []Definition
	Style       *Raw
	Assets      []Asset
	Layout      *Raw
	Form        *Form
	Comments    *Comments
	Signature   *Signature
}

// MetaValue returns the first metadata value for key.
func (d *Document) MetaValue(key string) (string, bool) {
	for _, e := range d.Meta {
		if e.Key == key {
			return e.Value, true
		}
	}
	return "", false
}

// AssetByID returns the embedded asset with the given id, if present.
func (d *Document) AssetByID(id string) (*Asset, bool) {
	for i := range d.Assets {
		if d.Assets[i].ID == id {
			return &d.Assets[i], true
		}
	}
	return nil, false
}

// FormValue returns the value recorded for form field name.
func (d *Document) FormValue(name string) (string, bool) {
	if d.Form == nil {
		return "", false
	}
	for _, e := range d.Form.Entries {
		if e.Key == name {
			return e.Value, true
		}
	}
	return "", false
}

// BodyLine returns the 1-based file line corresponding to 1-based body line n.
func (d *Document) BodyLine(n int) int {
	return len(d.Meta) + 3 + n
}

// HeadingList returns all headings in the body in document order, including
// headings nested inside quotes, lists, and directives.
func (d *Document) HeadingList() []Heading {
	var found []Heading
	collectHeadings(d.Body, &found)
	return found
}

// FieldList returns all form fields in the body in document order.
func (d *Document) FieldList() []Field {
	var found []Field
	collectBlockFields(d.Body, &found)
	return found
}

// CommentList returns all comment directives in the comments section in order.
func (d *Document) CommentList() []Comment {
	if d.Comments == nil {
		return nil
	}
	var found []Comment
	for _, b := range d.Comments.Blocks {
		if b.Kind != BlockDirective || b.Name != "comment" {
			continue
		}
		id, hasID := b.Attrs.ID, b.Attrs.HasID
		var idPtr *string
		if hasID {
			idPtr = &id
		}
		found = append(found, Comment{
			Line:    b.Line,
			ID:      idPtr,
			By:      b.Attrs.GetPtr("by"),
			Date:    b.Attrs.GetPtr("date"),
			At:      b.Attrs.GetPtr("at"),
			Quote:   b.Attrs.GetPtr("quote"),
			Re:      b.Attrs.GetPtr("re"),
			Content: b.Children,
		})
	}
	return found
}

// Heading represents a heading block in the document body.
type Heading struct {
	Line    int
	Level   uint8
	Content []Inline
}

func collectHeadings(blocks []Block, found *[]Heading) {
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case BlockHeading:
			*found = append(*found, Heading{
				Line:    b.Line,
				Level:   b.Level,
				Content: b.Content,
			})
		case BlockQuote, BlockDirective:
			collectHeadings(b.Children, found)
		case BlockList:
			for _, item := range b.Items {
				collectHeadings(item, found)
			}
		}
	}
}

// Field represents a form field directive in the document body.
type Field struct {
	// Kind is "field", "check", or "choice".
	Kind string
	Name string
	// Option holds the value attribute for a choice directive.
	Option string
	HasOpt bool
}

func collectBlockFields(blocks []Block, found *[]Field) {
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case BlockHeading, BlockParagraph:
			collectInlineFields(b.Content, found)
		case BlockQuote, BlockDirective:
			collectBlockFields(b.Children, found)
		case BlockList:
			for _, item := range b.Items {
				collectBlockFields(item, found)
			}
		case BlockTable:
			for _, row := range b.Head {
				for _, cell := range row.Cells {
					collectInlineFields(cell.Content, found)
				}
			}
			for _, row := range b.Rows {
				for _, cell := range row.Cells {
					collectInlineFields(cell.Content, found)
				}
			}
		}
	}
}

func collectInlineFields(inlines []Inline, found *[]Field) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case InlineEmph, InlineStrong, InlineStrike, InlineLink:
			collectInlineFields(in.Content, found)
		case InlineDirective:
			if name, ok := in.Attrs.Get("name"); ok &&
				(in.Name == "field" || in.Name == "check" || in.Name == "choice") {
				var opt string
				var hasOpt bool
				if in.Name == "choice" {
					opt, hasOpt = in.Attrs.Get("value")
				}
				*found = append(*found, Field{
					Kind:   in.Name,
					Name:   name,
					Option: opt,
					HasOpt: hasOpt,
				})
			} else {
				collectInlineFields(in.Content, found)
			}
		}
	}
}

// Comments holds the parsed %PMD:comments section.
type Comments struct {
	Line        int
	Blocks      []Block
	Definitions []Definition
}

// Definition is a link reference definition in the body or comments section.
type Definition struct {
	Line   int
	Name   string
	Target string
	Title  string
	// First is the 1-based line of the first definition with the same key when
	// this is a duplicate (0 otherwise).
	First int
	Used  bool
}

// Comment describes one comment directive in %PMD:comments.
type Comment struct {
	Line    int
	ID      *string
	By      *string
	Date    *string
	At      *string
	Quote   *string
	Re      *string
	Content []Block
}

// AtLine parses the at attribute as a 1-based body line number.
func (c Comment) AtLine() (int, bool) {
	if c.At == nil {
		return 0, false
	}
	at := *c.At
	if len(at) == 0 || len(at) > 9 {
		return 0, false
	}
	for i := range len(at) {
		if at[i] < '0' || at[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(at)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// Form holds the entries of %PMD:form.
type Form struct {
	Line    int
	Entries []Entry
}

// Encoding specifies how an asset section encodes its bytes.
type Encoding uint8

const (
	EncodingUTF8 Encoding = iota
	EncodingBase64
)

// Asset holds an embedded file section.
type Asset struct {
	Line      int
	ID        string
	MediaType string
	Encoding  Encoding
	Data      string
}

// Bytes returns the decoded bytes of the asset.
func (a *Asset) Bytes() ([]byte, error) {
	if a.Encoding == EncodingUTF8 {
		return []byte(a.Data), nil
	}
	decoded, badAt, ok := decodeBase64(a.Data)
	if !ok {
		line := a.Line + 1 + strings.Count(a.Data[:badAt], "\n")
		return nil, NewError(line, "bad-base64", "asset data is not valid padded base64")
	}
	return decoded, nil
}

// Raw keeps a section's raw text and marker line.
type Raw struct {
	Line int
	Text string
}

// Signature keeps a reserved %PMD:signature section as written.
type Signature struct {
	Line int
	Args string
	Data string
}

// BlockKind identifies the variant of a Block node.
type BlockKind uint8

const (
	BlockHeading BlockKind = iota
	BlockParagraph
	BlockCode
	BlockQuote
	BlockList
	BlockTable
	BlockRule
	BlockHTML
	BlockDirective
)

// Block is one block-level AST node in a PMD body or comments section.
type Block struct {
	// Line is the 1-based line number in the file where the block starts.
	Line int
	Kind BlockKind

	// Heading / Directive / Paragraph / HTML / Code fields.
	Level   uint8
	Name    string
	Attrs   Attrs
	Content []Inline
	Info    string
	Text    string
	Open    bool // unclosed fenced code block

	// Quote / Directive children.
	Children []Block

	// List fields.
	HasStart bool
	Start    uint64
	Items    [][]Block
	Ticked   []*bool // optional per-item task box state; nil means no box

	// Table fields.
	Align []Align
	Head  []TableRow
	Rows  []TableRow
	Bare  bool // delimiter row missing outer pipe
}

// TickedAt returns the task list box state for list item index.
// ok is false when the item has no checkbox.
func TickedAt(ticked []*bool, index int) (checked bool, ok bool) {
	if index < 0 || index >= len(ticked) || ticked[index] == nil {
		return false, false
	}
	return *ticked[index], true
}

// TableRow is one row of a table.
type TableRow struct {
	Line  int
	Attrs Attrs
	Cells []Cell
	// Written holds the written cell count when it differs from the column count.
	Written *int
	// Bare reports whether the row lacks a leading or trailing pipe.
	Bare bool
}

// Join identifies which neighbor a placeholder table cell merges into.
type Join uint8

const (
	JoinNone Join = iota
	JoinBefore
	JoinAbove
)

// Cell is one cell in a table row.
type Cell struct {
	Content []Inline
	Plain   bool
	Join    Join
}

// Text returns the plain text inside cell if the cell is empty or plain text.
func (c Cell) Text() (string, bool) {
	if len(c.Content) == 0 {
		return "", true
	}
	if len(c.Content) == 1 && c.Content[0].Kind == InlineText && c.Plain {
		return c.Content[0].Text, true
	}
	return "", false
}

// Align specifies column alignment from a table delimiter row.
type Align uint8

const (
	AlignNone Align = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// Attrs holds the parsed contents of an attribute block {#id .class k=v}.
type Attrs struct {
	HasID   bool
	ID      string
	Classes []string
	Pairs   []Entry
}

// Get returns the value for attribute key if present.
func (a Attrs) Get(key string) (string, bool) {
	for _, p := range a.Pairs {
		if p.Key == key {
			return p.Value, true
		}
	}
	return "", false
}

// GetPtr returns a pointer to the attribute value for key, or nil if absent.
func (a Attrs) GetPtr(key string) *string {
	for i := range a.Pairs {
		if a.Pairs[i].Key == key {
			return &a.Pairs[i].Value
		}
	}
	return nil
}

// IsEmpty reports whether the attribute block carries no id, classes, or pairs.
func (a Attrs) IsEmpty() bool {
	return !a.HasID && len(a.Classes) == 0 && len(a.Pairs) == 0
}

// InlineKind identifies the variant of an Inline node.
type InlineKind uint8

const (
	InlineText InlineKind = iota
	InlineEmph
	InlineStrong
	InlineStrike
	InlineCode
	InlineLink
	InlineImage
	InlineDirective
	InlineHTML
	InlineSoftBreak
	InlineHardBreak
)

// Inline is one inline AST node.
type Inline struct {
	Kind    InlineKind
	Text    string   // Text, Code, HTML
	Target  string   // Link, Image
	Title   string   // Link, Image
	Alt     string   // Image
	Name    string   // Directive
	Attrs   Attrs    // Directive
	Content []Inline // Emph, Strong, Strike, Link, Directive
}
