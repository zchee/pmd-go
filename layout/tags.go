package layout

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/zchee/pmd-go/parser"
)

// pdfObjects accumulates numbered PDF objects (1-based) and tracks which ones
// are streams so finish can pack non-stream objects into compressed ObjStm
// streams.
type pdfObjects struct {
	bodies  [][]byte
	streams []bool
}

func (o *pdfObjects) reserve() int {
	o.bodies = append(o.bodies, nil)
	o.streams = append(o.streams, false)
	return len(o.bodies)
}

func (o *pdfObjects) set(id int, body []byte) {
	o.bodies[id-1] = body
}

func (o *pdfObjects) setString(id int, body string) {
	o.bodies[id-1] = []byte(body)
}

func (o *pdfObjects) add(body []byte) int {
	id := o.reserve()
	o.set(id, body)
	return id
}

func (o *pdfObjects) addString(body string) int {
	id := o.reserve()
	o.setString(id, body)
	return id
}

// pdfTextString encodes text as a PDF literal string when all bytes are
// printable ASCII, or as a UTF-16BE hex string with BOM otherwise.
func pdfTextString(text string) string {
	ascii := true
	for i := range len(text) {
		b := text[i]
		if b < 0x20 || b >= 0x7f {
			ascii = false
			break
		}
	}
	if ascii {
		var out strings.Builder
		out.Grow(len(text) + 2)
		out.WriteByte('(')
		for i := range len(text) {
			b := text[i]
			if b == '(' || b == ')' || b == '\\' {
				out.WriteByte('\\')
			}
			out.WriteByte(b)
		}
		out.WriteByte(')')
		return out.String()
	}
	return "<FEFF" + utf16Hex(text) + ">"
}

// utf16Hex encodes text as uppercase UTF-16BE hexadecimal digits without a BOM.
func utf16Hex(text string) string {
	var out strings.Builder
	out.Grow(len(text) * 4)
	for _, r := range text {
		if r <= 0xFFFF {
			fmt.Fprintf(&out, "%04X", r)
		} else {
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&out, "%04X%04X", r1, r2)
		}
	}
	return out.String()
}

type tagKidKind uint8

const (
	kidElem tagKidKind = iota
	kidMarked
	kidObject
)

type tagKid struct {
	kind   tagKidKind
	elem   int
	page   int
	mark   int
	object int
}

type tagElem struct {
	tag         string
	parent      int
	kids        []tagKid
	entries     string
	held        bool
	said        []string
	hasNumbered bool
	numbered    bool
	// says marks elements emitted even with no page content, such as task-list
	// checkbox labels carrying /ActualText.
	says bool
}

type cellKey struct {
	line int
	col  int
}

// tagTree builds a Tagged PDF structure tree from a document body and binds
// page marked-content IDs and annotation/widget object references to it.
type tagTree struct {
	elems   []tagElem
	before  int
	texts   map[int]int
	cells   map[cellKey]int
	markers map[int][]int
}

var headingTags = [6]string{"H1", "H2", "H3", "H4", "H5", "H6"}

func newTagTree(doc *parser.Document) *tagTree {
	t := &tagTree{
		before:  doc.BodyLine(0),
		texts:   make(map[int]int),
		cells:   make(map[cellKey]int),
		markers: make(map[int][]int),
	}
	root := t.add(0, "Document")
	t.blocks(root, doc.Body)
	return t
}

func (t *tagTree) root() int {
	return 0
}

func (t *tagTree) add(parent int, tag string) int {
	elem := t.child(parent, tag, "")
	t.hold(elem)
	return elem
}

// child appends a structure element that its parent does not reference until
// hold is called.
func (t *tagTree) child(parent int, tag, entries string) int {
	t.elems = append(t.elems, tagElem{
		tag:     tag,
		parent:  parent,
		entries: entries,
	})
	return len(t.elems) - 1
}

// hold attaches elem to its parent if it has not already been attached. The
// root element (0) has no parent.
func (t *tagTree) hold(elem int) {
	if elem > 0 && !t.elems[elem].held {
		t.elems[elem].held = true
		parent := t.elems[elem].parent
		t.elems[parent].kids = append(t.elems[parent].kids, tagKid{
			kind: kidElem,
			elem: elem,
		})
	}
}

func (t *tagTree) tag(elem int) string {
	return t.elems[elem].tag
}

// part returns the structure element for a body part. Each marker on a line is
// consumed once in FIFO order.
func (t *tagTree) part(p Part) (int, bool) {
	switch p.Kind {
	case PartNone:
		return 0, false
	case PartText:
		elem, ok := t.texts[p.Line]
		return elem, ok
	case PartCell:
		elem, ok := t.cells[cellKey{line: p.Line, col: p.Cell}]
		return elem, ok
	case PartMarker:
		q := t.markers[p.Line]
		if len(q) == 0 {
			return 0, false
		}
		elem := q[0]
		t.markers[p.Line] = q[1:]
		return elem, true
	default:
		return 0, false
	}
}

// nextSaid returns the alt text of the next unshown image inside elem.
func (t *tagTree) nextSaid(elem int) (string, bool) {
	q := t.elems[elem].said
	if len(q) == 0 {
		return "", false
	}
	alt := q[0]
	t.elems[elem].said = q[1:]
	return alt, true
}

func (t *tagTree) mark(elem, page, mark int) {
	t.elems[elem].kids = append(t.elems[elem].kids, tagKid{
		kind: kidMarked,
		page: page,
		mark: mark,
	})
}

func (t *tagTree) object(elem, page, object int) {
	t.elems[elem].kids = append(t.elems[elem].kids, tagKid{
		kind:   kidObject,
		page:   page,
		object: object,
	})
}

func (t *tagTree) line(line int) int {
	return max(line-t.before, 0)
}

func (t *tagTree) lang(elem int, attrs parser.Attrs) {
	if lang, ok := attrs.Get("lang"); ok {
		t.elems[elem].entries += " /Lang " + pdfTextString(lang)
	}
}

func (t *tagTree) text(elem, line int, inlines []parser.Inline) {
	collectSaid(inlines, &t.elems[elem].said)
	t.texts[t.line(line)] = elem
}

func (t *tagTree) blocks(parent int, blocks []parser.Block) {
	for i := range blocks {
		b := &blocks[i]
		line := b.Line
		switch b.Kind {
		case parser.BlockHeading:
			level := min(max(int(b.Level), 1), 6)
			heading := t.add(parent, headingTags[level-1])
			t.lang(heading, b.Attrs)
			t.text(heading, line, b.Content)
		case parser.BlockParagraph:
			paragraph := t.add(parent, "P")
			t.text(paragraph, line, b.Content)
		case parser.BlockCode, parser.BlockHTML:
			paragraph := t.add(parent, "P")
			code := t.add(paragraph, "Code")
			t.text(code, line, nil)
		case parser.BlockQuote:
			quote := t.add(parent, "BlockQuote")
			t.blocks(quote, b.Children)
		case parser.BlockList:
			list := t.add(parent, "L")
			t.elems[list].hasNumbered = true
			t.elems[list].numbered = b.HasStart
			for idx, item := range b.Items {
				itemLine := line
				if len(item) > 0 {
					itemLine = item[0].Line
				}
				itemElem := t.add(list, "LI")
				bodyLine := t.line(itemLine)
				if checked, ok := parser.TickedAt(b.Ticked, idx); ok {
					// Checkbox glyphs are drawn as rectangles, so expose the
					// ballot box character directly via /ActualText.
					says := " /ActualText <FEFF2610>"
					if checked {
						says = " /ActualText <FEFF2612>"
					}
					marker := t.child(itemElem, "Lbl", says)
					t.elems[marker].says = true
					t.hold(marker)
				} else {
					marker := t.add(itemElem, "Lbl")
					t.markers[bodyLine] = append(t.markers[bodyLine], marker)
				}
				body := t.add(itemElem, "LBody")
				t.blocks(body, item)
			}
		case parser.BlockRule:
		case parser.BlockDirective:
			if b.Name == "table" {
				if tbl, err := parser.ReadTable(line, b.Attrs, b.Children); err == nil {
					elem := t.table(parent, tbl)
					t.lang(elem, b.Attrs)
					continue
				}
			}
			part := t.add(parent, "Div")
			t.lang(part, b.Attrs)
			t.blocks(part, b.Children)
		case parser.BlockTable:
			if tbl, ok := parser.BareTable(b); ok {
				t.table(parent, tbl)
			}
		}
	}
}

func (t *tagTree) table(parent int, tbl *parser.Table) int {
	elem := t.add(parent, "Table")
	addCaption := func(above bool) {
		if tbl.Caption != nil && tbl.Caption.Above == above {
			capElem := t.add(elem, "Caption")
			t.text(capElem, tbl.Caption.Line, tbl.Caption.Content)
		}
	}
	addCaption(true)
	spans, err := tbl.Spans()
	hasSpans := err == nil && spans != nil
	parts := [2]struct {
		tag  string
		rows []parser.TableRow
		head bool
	}{
		{"THead", tbl.Head, true},
		{"TBody", tbl.Rows, false},
	}
	for _, part := range parts {
		if len(part.rows) == 0 {
			continue
		}
		var partSpans [][]parser.Span
		if hasSpans {
			if part.head {
				partSpans = spans.Head
			} else {
				partSpans = spans.Rows
			}
		}
		group := t.add(elem, part.tag)
		for rowIdx := range part.rows {
			row := &part.rows[rowIdx]
			rowElem := t.add(group, "TR")
			t.lang(rowElem, row.Attrs)
			bodyLine := t.line(row.Line)
			for col, cell := range row.Cells {
				span := parser.Span{Cols: 1, Rows: 1}
				if hasSpans {
					span = partSpans[rowIdx][col]
				}
				if span.Cols == 0 {
					continue
				}
				var scope string
				switch {
				case part.head:
					scope = "Column"
				case col < tbl.HeaderColumns:
					scope = "Row"
				}
				tag := "TD"
				if scope != "" {
					tag = "TH"
				}
				cellElem := t.add(rowElem, tag)
				var says strings.Builder
				if scope != "" {
					fmt.Fprintf(&says, " /Scope /%s", scope)
				}
				if span.Cols > 1 {
					fmt.Fprintf(&says, " /ColSpan %d", span.Cols)
				}
				if span.Rows > 1 {
					fmt.Fprintf(&says, " /RowSpan %d", span.Rows)
				}
				if says.Len() > 0 {
					t.elems[cellElem].entries = " /A << /O /Table" + says.String() + " >>"
				}
				collectSaid(cell.Content, &t.elems[cellElem].said)
				t.cells[cellKey{line: bodyLine, col: col}] = cellElem
			}
		}
	}
	addCaption(false)
	return elem
}

// write emits the structure tree and ParentTree into objs. It returns (0, false)
// when no page content or object belongs to the tree.
func (t *tagTree) write(objs *pdfObjects, pages []int, marked [][]int, objectsOf []int) (int, bool) {
	count := len(t.elems)
	kept := make([]bool, count)
	anyContent := false
	for i := count - 1; i >= 0; i-- {
		elem := &t.elems[i]
		hasContent := false
		for _, kid := range elem.kids {
			if kid.kind != kidElem {
				hasContent = true
				break
			}
		}
		if hasContent {
			anyContent = true
			kept[i] = true
		}
		if elem.tag == "TD" || elem.tag == "TH" || elem.says {
			kept[i] = true
		}
		if kept[i] && i > 0 {
			kept[elem.parent] = true
		}
	}
	if !anyContent {
		return 0, false
	}
	kept[0] = true
	root := objs.reserve()
	ids := make([]int, count)
	for i, k := range kept {
		if k {
			ids[i] = objs.reserve()
		}
	}

	for i := range count {
		if !kept[i] {
			continue
		}
		elem := &t.elems[i]
		parent := root
		if i > 0 {
			parent = ids[elem.parent]
		}
		page := -1
		for _, kid := range elem.kids {
			if kid.kind == kidMarked || kid.kind == kidObject {
				page = kid.page
				break
			}
		}
		var body strings.Builder
		fmt.Fprintf(&body, "<< /S /%s /P %d 0 R", elem.tag, parent)
		if page >= 0 {
			fmt.Fprintf(&body, " /Pg %d 0 R", pages[page])
		}
		body.WriteString(elem.entries)
		if elem.hasNumbered && t.hasLabelledItem(elem.kids, kept) {
			numbering := "Disc"
			if elem.numbered {
				numbering = "Decimal"
			}
			fmt.Fprintf(&body, " /A << /O /List /ListNumbering /%s >>", numbering)
		}
		var kids []string
		for _, kid := range elem.kids {
			switch kid.kind {
			case kidElem:
				if kept[kid.elem] {
					kids = append(kids, fmt.Sprintf("%d 0 R", ids[kid.elem]))
				}
			case kidMarked:
				if kid.page == page {
					kids = append(kids, strconv.Itoa(kid.mark))
				} else {
					kids = append(kids, fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /MCID %d >>", pages[kid.page], kid.mark))
				}
			case kidObject:
				if kid.page == page {
					kids = append(kids, fmt.Sprintf("<< /Type /OBJR /Obj %d 0 R >>", kid.object))
				} else {
					kids = append(kids, fmt.Sprintf("<< /Type /OBJR /Pg %d 0 R /Obj %d 0 R >>", pages[kid.page], kid.object))
				}
			}
		}
		switch len(kids) {
		case 0:
		case 1:
			fmt.Fprintf(&body, " /K %s", kids[0])
		default:
			fmt.Fprintf(&body, " /K [%s]", strings.Join(kids, " "))
		}
		body.WriteString(" >>")
		objs.setString(ids[i], body.String())
	}

	var parents strings.Builder
	for pageIdx, pageMarked := range marked {
		elems := make([]string, len(pageMarked))
		for j, elem := range pageMarked {
			elems[j] = fmt.Sprintf("%d 0 R", ids[elem])
		}
		fmt.Fprintf(&parents, "%d [%s] ", pageIdx, strings.Join(elems, " "))
	}
	for i, elem := range objectsOf {
		fmt.Fprintf(&parents, "%d %d 0 R ", len(pages)+i, ids[elem])
	}
	parentTree := objs.addString(fmt.Sprintf("<< /Nums [%s] >>", strings.TrimRight(parents.String(), " ")))
	next := len(pages) + len(objectsOf)
	objs.setString(root, fmt.Sprintf(
		"<< /Type /StructTreeRoot /K %d 0 R /ParentTree %d 0 R /ParentTreeNextKey %d >>",
		ids[0], parentTree, next,
	))
	return root, true
}

func (t *tagTree) hasLabelledItem(kids []tagKid, kept []bool) bool {
	for _, kid := range kids {
		if kid.kind != kidElem {
			continue
		}
		for _, itemKid := range t.elems[kid.elem].kids {
			if itemKid.kind == kidElem && kept[itemKid.elem] && t.elems[itemKid.elem].tag == "Lbl" {
				return true
			}
		}
	}
	return false
}

// collectSaid appends the alt text of every image inside inlines in reading order.
func collectSaid(inlines []parser.Inline, out *[]string) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case parser.InlineImage:
			*out = append(*out, in.Alt)
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			collectSaid(in.Content, out)
		}
	}
}
