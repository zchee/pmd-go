package layout

import (
	"fmt"
	"math/big"
	"math/bits"
	"slices"
	"strings"
	"unicode"

	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

type cut uint8

const (
	cutAllowed cut = iota
	cutForbidden
	// cutColumn starts a new column inside a multi-column block.
	cutColumn
	// cutPage starts a new page.
	cutPage
)

// row is an indivisible vertical strip of a column: a text line, table row, or
// empty block.
type row struct {
	// margin is space above this row, dropped while nothing on the page has height.
	margin Units
	// lead is the sum of top borders and padding of boxes starting at this row.
	lead Units
	// height is the row's own content height.
	height Units
	// trail is the sum of bottom padding and borders of boxes ending at this row.
	trail Units
	// cut specifies whether a column/page break is permitted immediately above this row.
	cut cut
	// items are positioned horizontally on the page and vertically from the row's top.
	items []Item
	// hasBaseline indicates whether baseline holds a text line's baseline offset.
	hasBaseline bool
	baseline    Units
	// header marks table header rows repeated when the table continues.
	header bool
	// repeat holds the header row range to repeat when a body row starts a page/column.
	hasRepeat   bool
	repeatStart int
	repeatEnd   int
	// columns is the index into flow.columns when this row belongs to a multi-column block.
	hasColumns bool
	columns    int
}

// columnsInfo describes a multi-column block.
type columnsInfo struct {
	count   int
	step    Units
	balance bool
	start   int
	end     int
	lead    Units
	trail   Units
}

// borders holds the four resolved borders of a box by physical side.
type borders struct {
	top    *style.Border
	bottom *style.Border
	left   *style.Border
	right  *style.Border
}

func bordersOf(st *style.Style) borders {
	return borders{
		top:    st.Border.Top,
		bottom: st.Border.Bottom,
		left:   st.Border.Start,
		right:  st.Border.End,
	}
}

func (b borders) any() bool {
	return b.top != nil || b.bottom != nil || b.left != nil || b.right != nil
}

func borderWidth(b *style.Border) Units {
	if b == nil {
		return 0
	}
	return b.Width
}

// deco records the background and borders of a box spanning rows[start:end].
type deco struct {
	start         int
	end           int
	x             Units
	width         Units
	leadBefore    Units
	trailBefore   Units
	background    *parser.RGB
	borders       borders
	paddingBottom Units
	hasColumns    bool
	columns       int
}

// paintBox appends background and border rectangles for a box spanning top..bottom.
func paintBox(items *[]Item, x, width, top, bottom Units, bg *parser.RGB, b borders) {
	rect := func(rx, ry, rw, rh Units, c parser.RGB) {
		if rw > 0 && rh > 0 {
			*items = append(*items, rectItem(rx, ry, rw, rh, c))
		}
	}
	if bg != nil {
		left, right := borderWidth(b.left), borderWidth(b.right)
		innerTop, innerBottom := top+borderWidth(b.top), bottom-borderWidth(b.bottom)
		rect(x+left, innerTop, width-left-right, innerBottom-innerTop, *bg)
	}
	if b.top != nil {
		rect(x, top, width, b.top.Width, b.top.Color)
	}
	if b.bottom != nil {
		rect(x, bottom-b.bottom.Width, width, b.bottom.Width, b.bottom.Color)
	}
	if b.left != nil {
		rect(x, top, b.left.Width, bottom-top, b.left.Color)
	}
	if b.right != nil {
		rect(x+width-b.right.Width, top, b.right.Width, bottom-top, b.right.Color)
	}
}

// area is the horizontal extent a block may occupy.
type area struct {
	x     Units
	width Units
}

type tableCell struct {
	style   style.Style
	text    *prepared
	min     Units
	max     Units
	columns int
	rows    int
}

func widen(widths []Units, needed Units) {
	var sum Units
	for _, w := range widths {
		sum += w
	}
	missing := needed - sum
	if missing <= 0 || len(widths) == 0 {
		return
	}
	count := int64(len(widths))
	q, r := missing/count, missing%count
	for i := range widths {
		add := q
		if int64(i) < r {
			add++
		}
		widths[i] += add
	}
}

type note struct {
	comment int
	quote   *string
	line    int
}

func innermost(block *parser.Block) bool {
	var first *parser.Block
	switch block.Kind {
	case parser.BlockQuote:
		if len(block.Children) > 0 {
			first = &block.Children[0]
		}
	case parser.BlockList:
		if len(block.Items) > 0 && len(block.Items[0]) > 0 {
			first = &block.Items[0][0]
		}
	}
	return first == nil || first.Line != block.Line
}

func edges(st *style.Style) (Units, Units) {
	return borderWidth(st.Border.Start) + st.Padding.Start,
		st.Padding.End + borderWidth(st.Border.End)
}

func contentWidth(st *style.Style, a area) Units {
	start, end := edges(st)
	var margins Units
	if st.Margin.Start != nil {
		margins += *st.Margin.Start
	}
	if st.Margin.End != nil {
		margins += *st.Margin.End
	}
	if w, ok := st.Width.Resolve(a.width); ok {
		return w
	}
	return a.width - start - end - margins
}

func notImplemented(line int, what string) *parser.Error {
	return parser.NewError(line, "not-implemented", fmt.Sprintf("%s are not implemented yet", what))
}

func plainElem(name string) style.Element {
	return style.Element{Name: name}
}

func ownName(name string) (string, *parser.Error) {
	switch name {
	case "body", "h1", "h2", "h3", "h4", "h5", "h6",
		"p", "pre", "blockquote", "ul", "ol", "li",
		"table", "tr", "th", "td", "hr",
		"em", "strong", "del", "code", "a", "img", "caption":
		return "", parser.NewError(0, "reserved-name", fmt.Sprintf("a directive may not be named `%s`, which is an element of its own", name))
	default:
		return name, nil
	}
}

func optUnits(p *Units) Units {
	if p == nil {
		return 0
	}
	return *p
}

// flow lays out the document body into a continuous sequence of rows.
type flow struct {
	doc      *parser.Document
	fonts    *Fonts
	cascade  *style.Cascade
	stack    []style.Element
	shaper   *shaper
	images   imageLoader
	rows     []row
	decos    []deco
	columns  []columnsInfo
	hasSet   bool
	set      int
	hasSpan  bool
	span     area
	warnings []*parser.Error
	margin   Units
	lead     Units
	before   style.Break
	after    style.Break
	avoid    []bool
	labels   []labelStart
	refs     map[string]string
	wanted   []refWanted
	hasID    bool
	id       string
	headings []int
	hasHead  bool
	heading  int
	notes    map[int][]note
	pinned   []int
	quotes   []note
	line     int
	hasLang  bool
}

type labelStart struct {
	row   int
	label style.PageLabel
}

type refWanted struct {
	id   string
	line int
}

func newFlow(doc *parser.Document, fonts *Fonts, cascade *style.Cascade, sh *shaper, refs map[string]string) *flow {
	notes := make(map[int][]note)
	for i, c := range doc.CommentList() {
		if atLine, ok := c.AtLine(); ok {
			bodyLine := doc.BodyLine(atLine)
			notes[bodyLine] = append(notes[bodyLine], note{
				comment: i,
				quote:   c.Quote,
				line:    c.Line,
			})
		}
	}
	hl := doc.HeadingList()
	headings := make([]int, len(hl))
	for i, h := range hl {
		headings[i] = h.Line
	}
	return &flow{
		doc:      doc,
		fonts:    fonts,
		cascade:  cascade,
		shaper:   sh,
		refs:     refs,
		headings: headings,
		notes:    notes,
	}
}

func (f *flow) enter(elem style.Element) style.Style {
	f.stack = append(f.stack, elem)
	return f.cascade.Enter(elem)
}

func (f *flow) enterAligned(elem style.Element, align *style.TextAlign) style.Style {
	f.stack = append(f.stack, elem)
	return f.cascade.EnterAligned(elem, align)
}

func (f *flow) leave() {
	f.stack = f.stack[:len(f.stack)-1]
	f.cascade.Leave()
}

func (f *flow) body(a area) error {
	st := f.enter(plainElem("body"))
	if err := f.boxed(1, &st, a, func(inner area) error {
		return f.blocks(f.doc.Body, inner)
	}); err != nil {
		return err
	}
	f.leave()
	return nil
}

func (f *flow) emit(height Units, items []Item, hasInside, insideAllowed bool) int {
	insideAvoid := slices.Contains(f.avoid, true)
	var c cut
	if hasInside {
		if insideAllowed && !insideAvoid {
			c = cutAllowed
		} else {
			c = cutForbidden
		}
	} else {
		br := max(f.before, f.after)
		switch br {
		case style.BreakPage:
			c = cutPage
		case style.BreakColumn:
			c = cutColumn
		case style.BreakAvoid:
			c = cutForbidden
		default:
			if insideAvoid {
				c = cutForbidden
			} else {
				c = cutAllowed
			}
		}
	}
	for i := range f.avoid {
		f.avoid[i] = true
	}
	r := row{
		margin:     f.margin,
		lead:       f.lead,
		height:     height,
		cut:        c,
		items:      items,
		hasColumns: f.hasSet,
		columns:    f.set,
	}
	f.margin = 0
	f.lead = 0
	f.rows = append(f.rows, r)
	f.before = style.BreakAuto
	f.after = style.BreakAuto
	return len(f.rows) - 1
}

func (f *flow) asked(value style.Break) style.Break {
	if value == style.BreakColumn && !f.hasSet {
		return style.BreakAuto
	}
	return value
}

func (f *flow) boxed(line int, st *style.Style, a area, content func(area) error) error {
	if st.Direction == style.DirectionRTL {
		return notImplemented(line, "right-to-left blocks")
	}
	hasID, id := f.hasID, f.id
	f.hasID, f.id = false, ""
	hasHead, heading := f.hasHead, f.heading
	f.hasHead, f.heading = false, 0
	pinned := f.pinned
	f.pinned = nil

	f.before = max(f.before, f.asked(st.BreakBefore))
	if st.PageLabel != nil {
		f.labels = append(f.labels, labelStart{row: len(f.rows), label: *st.PageLabel})
	}

	startEdge, endEdge := edges(st)
	width := contentWidth(st, a)
	margins := optUnits(st.Margin.Start) + optUnits(st.Margin.End)
	free := a.width - startEdge - endEdge - margins - width
	var offset Units
	switch {
	case st.Margin.Start != nil:
		offset = *st.Margin.Start
	case st.Margin.End != nil:
		offset = free
	default:
		offset = divEuclid(free, 2)
	}
	boxX := a.x + offset
	inner := area{x: boxX + startEdge, width: width}

	withinHas, within := f.hasSet, f.set
	var ownHas bool
	var own int
	if st.ColumnCount > 1 {
		if withinHas {
			return parser.NewError(line, "nested-columns", "a block with columns may not be in the columns of another")
		}
		count := int64(st.ColumnCount)
		gap := st.ResolvedColumnGap()
		var colWidth Units
		if gap > 0 {
			hi, totalGap := bits.Mul64(uint64(count-1), uint64(gap))
			if width > 0 && hi == 0 && totalGap < uint64(width) {
				colWidth = divEuclid(width-Units(totalGap), count)
			}
		} else if gap == 0 {
			colWidth = max(divEuclid(width, count), 0)
		}
		f.columns = append(f.columns, columnsInfo{
			count:   int(st.ColumnCount),
			step:    colWidth + gap,
			balance: st.ColumnBalance,
		})
		f.hasSpan = true
		f.span = inner
		inner = area{x: inner.x, width: colWidth}
		ownHas = true
		own = len(f.columns) - 1
	}

	if st.BreakInsideAvoid {
		f.avoid = append(f.avoid, false)
	}
	leadBefore := f.lead
	f.lead += borderWidth(st.Border.Top) + st.Padding.Top
	lead := f.lead
	first := len(f.rows)
	if ownHas {
		f.hasSet, f.set = true, own
	} else {
		f.hasSet, f.set = withinHas, within
	}
	if err := content(inner); err != nil {
		return err
	}
	if ownHas {
		f.hasSet, f.set = withinHas, within
		f.hasSpan = false
	}
	if len(f.rows) == first {
		f.emit(0, nil, false, false)
	}

	corner := leadBefore - f.rows[first].lead
	var prefix []Item
	if hasID {
		prefix = append(prefix, Item{Kind: ItemAnchor, X: boxX, Y: corner, ID: id})
	}
	if hasHead {
		prefix = append(prefix, Item{Kind: ItemHeading, X: boxX, Y: corner, Heading: heading})
	}
	for _, comment := range pinned {
		prefix = append(prefix, Item{Kind: ItemComment, X: boxX, Y: corner, Comment: comment})
	}
	if len(prefix) > 0 {
		f.rows[first].items = slices.Insert(f.rows[first].items, 0, prefix...)
	}

	last := len(f.rows) - 1
	trailBefore := f.rows[last].trail
	f.rows[last].trail += st.Padding.Bottom + borderWidth(st.Border.Bottom)
	if ownHas {
		cols := &f.columns[own]
		cols.start = first
		cols.end = last + 1
		if f.rows[first].hasColumns && f.rows[first].columns == own {
			cols.lead = lead
		}
		if f.rows[last].hasColumns && f.rows[last].columns == own {
			cols.trail = trailBefore
		}
	}

	b := bordersOf(st)
	if st.Background != nil || b.any() {
		f.decos = append(f.decos, deco{
			start:         first,
			end:           last + 1,
			x:             boxX,
			width:         startEdge + width + endEdge,
			leadBefore:    leadBefore,
			trailBefore:   trailBefore,
			background:    st.Background,
			borders:       b,
			paddingBottom: st.Padding.Bottom,
			hasColumns:    withinHas,
			columns:       within,
		})
	}
	if st.BreakInsideAvoid {
		f.avoid = f.avoid[:len(f.avoid)-1]
	}
	f.after = max(f.after, f.asked(st.BreakAfter))
	return nil
}

func (f *flow) separate(hasPrev bool, prevBottom Units, st *style.Style) {
	if hasPrev {
		f.margin = max(prevBottom, optUnits(st.Margin.Top))
	}
}

func (f *flow) spanning(st *style.Style, a area, hasSpan bool, span area) (area, bool, int) {
	if hasSpan && st.ColumnSpanAll {
		prevHas, prev := f.hasSet, f.set
		f.hasSet, f.set = false, 0
		return span, prevHas, prev
	}
	return a, f.hasSet, f.set
}

func (f *flow) blocks(blocks []parser.Block, a area) error {
	hasPrev := false
	var prevBottom Units
	hasSpan, span := f.hasSpan, f.span
	f.hasSpan = false
	for i := range blocks {
		block := &blocks[i]
		line := block.Line
		var name string
		var attrs parser.Attrs
		switch block.Kind {
		case parser.BlockHeading:
			name = fmt.Sprintf("h%d", block.Level)
			attrs = block.Attrs
		case parser.BlockParagraph:
			name = "p"
		case parser.BlockCode, parser.BlockHTML:
			name = "pre"
		case parser.BlockQuote:
			name = "blockquote"
		case parser.BlockList:
			if block.HasStart {
				name = "ol"
			} else {
				name = "ul"
			}
		case parser.BlockTable:
			name = "table"
		case parser.BlockRule:
			name = "hr"
		case parser.BlockDirective:
			if block.Name == "table" {
				name = "table"
				attrs = block.Attrs
			} else {
				var err *parser.Error
				name, err = ownName(block.Name)
				if err != nil {
					return withLine(line, err)
				}
				attrs = block.Attrs
			}
		}

		st := f.enter(style.Element{
			Name:    name,
			ID:      attrs.ID,
			HasID:   attrs.HasID,
			Classes: attrs.Classes,
		})
		f.separate(hasPrev, prevBottom, &st)
		f.hasID = attrs.HasID
		f.id = attrs.ID
		if block.Kind == parser.BlockHeading {
			if idx, ok := slices.BinarySearch(f.headings, line); ok {
				f.hasHead = true
				f.heading = idx
			}
		}
		if innermost(block) {
			hasText := block.Kind == parser.BlockParagraph ||
				block.Kind == parser.BlockHeading ||
				block.Kind == parser.BlockTable
			if err := f.takeNotes(line, hasText); err != nil {
				return err
			}
		}

		var tbl *parser.Table
		if block.Kind == parser.BlockDirective && block.Name == "table" {
			var err error
			tbl, err = parser.ReadTable(line, block.Attrs, block.Children)
			if err != nil {
				return err
			}
		} else if t, ok := parser.BareTable(block); ok {
			tbl = t
		}

		childArea, prevSetHas, prevSet := f.spanning(&st, a, hasSpan, span)
		if tbl != nil {
			if err := f.table(line, &st, childArea, tbl); err != nil {
				return err
			}
		} else {
			if err := f.boxed(line, &st, childArea, func(inner area) error {
				switch block.Kind {
				case parser.BlockHeading, parser.BlockParagraph:
					return f.text(line, &st, inner, block.Content, true, "")
				case parser.BlockCode, parser.BlockHTML:
					return f.text(line, &st, inner, nil, false, block.Text)
				case parser.BlockQuote, parser.BlockDirective:
					return f.blocks(block.Children, inner)
				case parser.BlockList:
					return f.list(line, block.HasStart, block.Start, block.Items, block.Ticked, inner)
				default:
					return nil
				}
			}); err != nil {
				return err
			}
		}
		f.hasSet, f.set = prevSetHas, prevSet
		f.leave()
		if err := f.quotesFound(); err != nil {
			return err
		}
		hasPrev = true
		prevBottom = optUnits(st.Margin.Bottom)
	}
	return nil
}

func (f *flow) takeNotes(line int, hasText bool) error {
	for _, n := range f.notes[line] {
		if n.quote == nil {
			f.pinned = append(f.pinned, n.comment)
		} else if hasText {
			f.quotes = append(f.quotes, n)
		} else {
			return parser.NewError(n.line, "bad-comment", "a `quote` needs a paragraph, a heading or a table")
		}
	}
	return nil
}

func (f *flow) quotesFound() error {
	if len(f.quotes) == 0 {
		return nil
	}
	n := f.quotes[0]
	quote := ""
	if n.quote != nil {
		quote = *n.quote
	}
	return parser.NewError(n.line, "bad-comment", fmt.Sprintf("the block does not have the text `%s`", quote))
}

func (f *flow) markQuotes(p *para, hasNumber bool, written string) *parser.Error {
	if len(f.quotes) == 0 {
		return nil
	}
	st := f.cascade.Enter(plainElem("mark"))
	f.cascade.Leave()
	above, below, err := extent(&st, f.fonts)
	if err != nil {
		return err
	}
	f.quotes = slices.DeleteFunc(f.quotes, func(n note) bool {
		quote := ""
		if n.quote != nil {
			quote = *n.quote
		}
		if hasNumber {
			if quote != "" && strings.Contains(written, quote) {
				p.markAll(n.comment, st.Background, above, below)
				return true
			}
			return false
		}
		return p.mark(quote, n.comment, st.Background, above, below)
	})
	return nil
}

func (f *flow) text(line int, st *style.Style, a area, inlines []parser.Inline, hasInlines bool, code string) error {
	f.line = line
	b := newParaBuilder(!hasInlines)
	root := b.span(*st, !hasInlines, f.fonts)
	if hasInlines {
		if err := f.inlines(inlines, root, b, a.width); err != nil {
			return withLine(line, err)
		}
	} else {
		col := 0
		for _, ch := range code {
			switch ch {
			case '\t':
				stop := (col/8 + 1) * 8
				for range stop - col {
					b.push(root, ' ')
				}
				col = stop
			case '\n':
				b.push(root, ch)
				col = 0
			default:
				b.push(root, ch)
				col++
			}
		}
	}
	p := b.finish()
	if err := f.markQuotes(p, false, ""); err != nil {
		return withLine(line, err)
	}
	pr, err := prepare(p, f.fonts, f.shaper)
	if err != nil {
		return withLine(line, err)
	}
	block, err := pr.layout(st, a.x, a.width, f.fonts, f.hasLang)
	if err != nil {
		return withLine(line, err)
	}
	if block.overfull {
		f.warnings = append(f.warnings, parser.NewError(line, "overfull-line", "a line is wider than its block"))
	}
	count := len(block.lines)
	orphans, widows := int(st.Orphans), int(st.Widows)
	part := Item{Kind: ItemPart, Part: Part{Kind: PartText, Line: f.bodyLine(line)}}
	for i, l := range block.lines {
		hasInside := i > 0
		insideAllowed := i >= orphans && count-i >= widows
		items := make([]Item, 0, len(l.items)+1)
		items = append(items, part)
		items = append(items, l.items...)
		r := f.emit(l.height, items, hasInside, insideAllowed)
		f.rows[r].hasBaseline = true
		f.rows[r].baseline = l.baseline
	}
	return nil
}

func (f *flow) bodyLine(line int) int {
	base := f.doc.BodyLine(0)
	if line < base {
		return 0
	}
	return line - base
}

func (f *flow) inlines(inlines []parser.Inline, spanIdx int, b *paraBuilder, available Units) *parser.Error {
	for i := range inlines {
		inl := &inlines[i]
		var name string
		var attrs parser.Attrs
		var content []parser.Inline
		switch inl.Kind {
		case parser.InlineText, parser.InlineHTML:
			for _, ch := range inl.Text {
				b.push(spanIdx, ch)
			}
			continue
		case parser.InlineSoftBreak:
			b.push(spanIdx, ' ')
			continue
		case parser.InlineHardBreak:
			b.hardBreak(spanIdx)
			continue
		case parser.InlineImage:
			st := f.cascade.Enter(plainElem("img"))
			f.cascade.Leave()
			w, h, imgIdx, err := f.images.place(f.doc, inl.Target, &st, available)
			if err != nil {
				if pe, ok := err.(*parser.Error); ok {
					return pe
				}
				return parser.NewError(0, "bad-image", err.Error())
			}
			b.object(spanIdx, placed{
				width: w,
				above: h,
				below: 0,
				paint: paint{isImage: true, image: imgIdx},
			})
			continue
		case parser.InlineDirective:
			if inl.Name == "field" || inl.Name == "check" || inl.Name == "choice" {
				st := f.cascade.Enter(style.Element{
					Name:    inl.Name,
					ID:      inl.Attrs.ID,
					HasID:   inl.Attrs.HasID,
					Classes: inl.Attrs.Classes,
				})
				f.cascade.Leave()
				if inl.Attrs.HasID {
					b.anchor(inl.Attrs.ID)
				}
				p, err := f.field(inl.Name, inl.Attrs, inl.Content, &st, available)
				if err != nil {
					return err
				}
				b.object(spanIdx, p)
				continue
			}
			var err *parser.Error
			name, err = ownName(inl.Name)
			if err != nil {
				return err
			}
			attrs = inl.Attrs
			content = inl.Content
		case parser.InlineCode:
			name = "code"
		case parser.InlineEmph:
			name = "em"
			content = inl.Content
		case parser.InlineStrong:
			name = "strong"
			content = inl.Content
		case parser.InlineStrike:
			name = "del"
			content = inl.Content
		case parser.InlineLink:
			name = "a"
			content = inl.Content
		}

		st := f.enter(style.Element{
			Name:    name,
			ID:      attrs.ID,
			HasID:   attrs.HasID,
			Classes: attrs.Classes,
		})
		own, err := highlightOf(&st, f.fonts)
		if err != nil {
			return err
		}
		var hasOuterHighlight bool
		var outerHighlight *highlight
		if own != nil {
			hasOuterHighlight = true
			outerHighlight = b.setHighlight(own)
		}

		var target string
		switch inl.Kind {
		case parser.InlineLink:
			target = inl.Target
		case parser.InlineDirective:
			if inl.Name == "page" {
				if id, ok := attrs.Get("of"); ok {
					target = "#" + id
				}
			}
		}
		if target == "" || strings.ContainsFunc(target, unicode.IsControl) {
			target = ""
		}
		var hasOuterLink bool
		var outerLink *int
		if target != "" {
			above, below, err := extent(&st, f.fonts)
			if err != nil {
				return err
			}
			hasOuterLink = true
			outerLink = b.startLink(textLink{target: target, above: above, below: below})
		}

		var hasOuterLang bool
		var outerLang *string
		if tag, ok := attrs.Get("lang"); ok && parser.IsLanguageTag(tag) {
			hasOuterLang = true
			f.hasLang = true
			t := tag
			outerLang = b.setLang(&t)
		}

		inner := b.span(st, name == "code", f.fonts)
		if attrs.HasID {
			b.anchor(attrs.ID)
		}
		switch {
		case inl.Kind == parser.InlineCode:
			for _, ch := range inl.Text {
				b.push(inner, ch)
			}
		case inl.Kind == parser.InlineDirective && inl.Name == "page":
			label, err := f.reference(attrs, content)
			if err != nil {
				return err
			}
			b.generated(inner, label)
		default:
			if err := f.inlines(content, inner, b, available); err != nil {
				return err
			}
		}
		if hasOuterHighlight {
			b.setHighlight(outerHighlight)
		}
		if hasOuterLink {
			b.endLink(outerLink)
		}
		if hasOuterLang {
			b.setLang(outerLang)
		}
		f.leave()
	}
	return nil
}

func (f *flow) field(kind string, attrs parser.Attrs, content []parser.Inline, st *style.Style, available Units) (placed, *parser.Error) {
	bad := func(what string) *parser.Error {
		return parser.NewError(0, "bad-field", fmt.Sprintf("a `%s` %s", kind, what))
	}
	name, ok := attrs.Get("name")
	if !ok {
		return placed{}, bad("needs a `name`")
	}
	if len(content) > 0 {
		return placed{}, bad("has no content")
	}
	var hasOption bool
	var option string
	if kind == "choice" {
		option, hasOption = attrs.Get("value")
		if !hasOption {
			return placed{}, bad("needs a `value`")
		}
	}
	filled, hasFilled := f.doc.FormValue(name)

	em := st.FontSize
	lineOfText := kind == "field"
	auto := style.DivRound(em, 4, 5)
	if lineOfText {
		auto = 12 * em
	}
	width := auto
	if w, ok := st.Width.Resolve(available); ok {
		width = w
	}
	width = max(min(width, available), 0)

	var above, below Units
	if lineOfText {
		base, err := baseline(st, f.fonts)
		if err != nil {
			return placed{}, err
		}
		above = base
		below = st.ResolvedLineHeight() - base
	} else {
		above = width
	}

	faceIdx, err := primary(st, f.fonts)
	if err != nil {
		return placed{}, err
	}
	items := []Item{{
		Kind:     ItemField,
		X:        0,
		Y:        -above,
		Width:    width,
		Height:   above + below,
		Name:     name,
		HasValue: hasOption,
		Value:    option,
		Face:     faceIdx,
		Size:     st.FontSize,
		Color:    st.Color,
		Features: slices.Clone(st.Features),
	}}
	paintBox(&items, 0, width, -above, below, st.Background, bordersOf(st))

	if lineOfText {
		if hasFilled {
			b := newParaBuilder(true)
			sp := b.span(*st, false, f.fonts)
			for _, ch := range filled {
				b.push(sp, ch)
			}
			pr, err := prepare(b.finish(), f.fonts, f.shaper)
			if err != nil {
				return placed{}, err
			}
			startEdge, endEdge := edges(st)
			if pr.width() > width-startEdge-endEdge {
				f.warnings = append(f.warnings, parser.NewError(
					f.line,
					"overfull-field",
					fmt.Sprintf("the value of `%s` is wider than its field", name),
				))
			}
			items = append(items, pr.placeAt(startEdge, 0, f.fonts)...)
		}
	} else {
		want := "yes"
		if hasOption {
			want = option
		}
		if hasFilled && filled == want {
			inset := style.DivRound(width, 1, 4)
			side := width - 2*inset
			items = append(items, rectItem(inset, inset-above, side, side, st.Color))
		}
	}
	return placed{
		width: width,
		above: above,
		below: below,
		paint: paint{items: items},
	}, nil
}

func (f *flow) reference(attrs parser.Attrs, content []parser.Inline) (string, *parser.Error) {
	id, ok := attrs.Get("of")
	if !ok || len(content) > 0 {
		return "", parser.NewError(0, "bad-directive", "a page reference is written `:page{of=<id>}`, with no content")
	}
	f.wanted = append(f.wanted, refWanted{id: id, line: f.line})
	if label, ok := f.refs[id]; ok {
		return label, nil
	}
	return "0", nil
}

func (f *flow) list(line int, hasStart bool, start uint64, items [][]parser.Block, ticked []*bool, a area) error {
	hasPrev := false
	var prevBottom Units
	hasSpan, span := f.hasSpan, f.span
	f.hasSpan = false
	for i, children := range items {
		itemLine := line
		if len(children) > 0 {
			itemLine = children[0].Line
		}
		st := f.enter(plainElem("li"))
		f.separate(hasPrev, prevBottom, &st)
		first := len(f.rows)
		childArea, prevSetHas, prevSet := f.spanning(&st, a, hasSpan, span)
		contentX, contentW := childArea.x, childArea.width
		if err := f.boxed(itemLine, &st, childArea, func(inner area) error {
			contentX, contentW = inner.x, inner.width
			if len(children) == 0 {
				f.emit(st.ResolvedLineHeight(), nil, false, false)
			}
			return f.blocks(children, inner)
		}); err != nil {
			return err
		}
		f.hasSet, f.set = prevSetHas, prevSet
		if checked, ok := parser.TickedAt(ticked, i); ok {
			if err := f.taskBox(itemLine, &st, checked, first, contentX, contentW); err != nil {
				return err
			}
		} else {
			num := uint64(1)
			if hasStart {
				num = start
			}
			// Saturating add matching Rust.
			if uint64(i) > ^uint64(0)-num {
				num = ^uint64(0)
			} else {
				num += uint64(i)
			}
			if err := f.marker(itemLine, &st, num, first, contentX); err != nil {
				return err
			}
		}
		f.leave()
		hasPrev = true
		prevBottom = optUnits(st.Margin.Bottom)
	}
	return nil
}

func (f *flow) marker(line int, st *style.Style, number uint64, rowIdx int, contentX Units) error {
	var markerText string
	switch st.ListStyle {
	case style.ListNone:
		return nil
	case style.ListDisc:
		markerText = "\u2022"
	case style.ListDecimal:
		markerText = fmt.Sprintf("%d.", number)
	}
	b := newParaBuilder(true)
	sp := b.span(*st, false, f.fonts)
	for _, ch := range markerText {
		b.push(sp, ch)
	}
	pr, err := prepare(b.finish(), f.fonts, f.shaper)
	if err != nil {
		return withLine(line, err)
	}
	var base Units
	if f.rows[rowIdx].hasBaseline {
		base = f.rows[rowIdx].baseline
	} else {
		base, err = baseline(st, f.fonts)
		if err != nil {
			return withLine(line, err)
		}
	}
	end := contentX - divEuclid(st.FontSize, 2)
	items := pr.placeAt(end-pr.width(), base, f.fonts)
	prefix := make([]Item, 0, len(items)+1)
	prefix = append(prefix, Item{Kind: ItemPart, Part: Part{Kind: PartMarker, Line: f.bodyLine(line)}})
	prefix = append(prefix, items...)
	f.rows[rowIdx].items = slices.Insert(f.rows[rowIdx].items, 0, prefix...)
	return nil
}

func (f *flow) taskBox(line int, st *style.Style, checked bool, rowIdx int, contentX, contentW Units) error {
	check := f.cascade.Enter(plainElem("check"))
	f.cascade.Leave()
	auto := style.DivRound(check.FontSize, 4, 5)
	side := auto
	if w, ok := check.Width.Resolve(contentW); ok {
		side = w
	}
	side = max(min(side, contentW), 0)
	var base Units
	if f.rows[rowIdx].hasBaseline {
		base = f.rows[rowIdx].baseline
	} else {
		var err *parser.Error
		base, err = baseline(st, f.fonts)
		if err != nil {
			return withLine(line, err)
		}
	}
	x := contentX - divEuclid(st.FontSize, 2) - side
	var items []Item
	paintBox(&items, x, side, base-side, base, check.Background, bordersOf(&check))
	if checked {
		inset := style.DivRound(side, 1, 4)
		w := side - 2*inset
		if w > 0 {
			items = append(items, rectItem(x+inset, base-side+inset, w, w, check.Color))
		}
	}
	f.rows[rowIdx].items = slices.Insert(f.rows[rowIdx].items, 0, items...)
	return nil
}

func (f *flow) cell(line int, elem style.Element, align parser.Align, inlines []parser.Inline, hasNumber bool, number string, tableWidth Units, trOverrodeDir bool, ltrRowStyle *style.Style) (*tableCell, error) {
	var hint *style.TextAlign
	switch align {
	case parser.AlignLeft:
		h := style.AlignStart
		hint = &h
	case parser.AlignCenter:
		h := style.AlignCenter
		hint = &h
	case parser.AlignRight:
		h := style.AlignEnd
		hint = &h
	}
	st := f.enterAligned(elem, hint)
	if st.Direction == style.DirectionRTL {
		if !trOverrodeDir {
			return nil, notImplemented(line, "right-to-left blocks")
		}
		// tr itself cannot override direction; only fail if the cell's own rules set rtl.
		check := f.cascade.Resolve(f.stack[:len(f.stack)-1], elem, ltrRowStyle)
		if check.Direction == style.DirectionRTL {
			return nil, notImplemented(line, "right-to-left blocks")
		}
		st.Direction = ltrRowStyle.Direction
	}
	f.line = line
	startEdge, endEdge := edges(&st)
	b := newParaBuilder(false)
	root := b.span(st, false, f.fonts)
	showFormatted := false
	if hasNumber {
		shown := st.NumberMarks.Show(number)
		if shown != number {
			showFormatted = true
			b.generated(root, shown)
		}
	}
	if !showFormatted {
		if err := f.inlines(inlines, root, b, tableWidth-startEdge-endEdge); err != nil {
			return nil, withLine(line, err)
		}
	}
	p := b.finish()
	if err := f.markQuotes(p, showFormatted, number); err != nil {
		return nil, withLine(line, err)
	}
	f.leave()
	pr, err := prepare(p, f.fonts, f.shaper)
	if err != nil {
		return nil, withLine(line, err)
	}
	minW, maxW := pr.minMax(st.TextIndent)
	if maxW < minW {
		maxW = minW
	}
	return &tableCell{
		style:   st,
		text:    pr,
		min:     minW + startEdge + endEdge,
		max:     maxW + startEdge + endEdge,
		columns: 1,
		rows:    1,
	}, nil
}

func (f *flow) caption(c *parser.Caption, a area) (style.Style, error) {
	line := c.Line
	st := f.enter(plainElem("caption"))
	if err := f.takeNotes(line, true); err != nil {
		return style.Style{}, err
	}
	if err := f.boxed(line, &st, a, func(inner area) error {
		return f.text(line, &st, inner, c.Content, true, "")
	}); err != nil {
		return style.Style{}, err
	}
	f.leave()
	if err := f.quotesFound(); err != nil {
		return style.Style{}, err
	}
	return st, nil
}

type gridRow struct {
	source *parser.TableRow
	style  style.Style
	cells  []*tableCell
}

func (f *flow) table(line int, st *style.Style, a area, tbl *parser.Table) error {
	if st.Direction == style.DirectionRTL {
		return notImplemented(line, "right-to-left blocks")
	}
	var pinned []int
	if tbl.Line != line {
		waiting := f.pinned
		f.pinned = nil
		if err := f.takeNotes(tbl.Line, true); err != nil {
			return err
		}
		pinned = f.pinned
		f.pinned = waiting
	}
	limit := contentWidth(st, a)

	spans, err := tbl.Spans()
	if err != nil {
		return err
	}
	var spanRows [][]parser.Span
	if spans != nil {
		spanRows = make([][]parser.Span, 0, len(spans.Head)+len(spans.Rows))
		spanRows = append(spanRows, spans.Head...)
		spanRows = append(spanRows, spans.Rows...)
	}

	grid := make([]gridRow, 0, len(tbl.Head)+len(tbl.Rows))
	totalRows := len(tbl.Head) + len(tbl.Rows)
	for idx := range totalRows {
		var name string
		var src *parser.TableRow
		if idx < len(tbl.Head) {
			name = "th"
			src = &tbl.Head[idx]
		} else {
			name = "td"
			src = &tbl.Rows[idx-len(tbl.Head)]
		}
		rowStyle := f.enter(style.Element{
			Name:    "tr",
			ID:      src.Attrs.ID,
			HasID:   src.Attrs.HasID,
			Classes: src.Attrs.Classes,
		})
		trOverrodeDir := rowStyle.Direction != st.Direction
		rowStyle.Direction = st.Direction
		cells := make([]*tableCell, 0, len(src.Cells))
		for col, c := range src.Cells {
			sp := parser.Span{Cols: 1, Rows: 1}
			if idx < len(spanRows) {
				sp = spanRows[idx][col]
			}
			if sp.Cols == 0 {
				cells = append(cells, nil)
				continue
			}
			var declared *parser.Column
			if col < len(tbl.Columns) {
				declared = &tbl.Columns[col]
			}
			align := tbl.Align[col]
			if align == parser.AlignNone && declared != nil && declared.Kind == parser.ColumnNumber {
				align = parser.AlignRight
			}
			cellName := name
			if col < tbl.HeaderColumns {
				cellName = "th"
			}
			var classes []string
			if declared != nil {
				classes = declared.Classes
			}
			elem := style.Element{Name: cellName, Classes: classes}
			var hasNum bool
			var numStr string
			if declared != nil && name == "td" {
				numStr, hasNum = declared.Number(c)
			}
			tc, err := f.cell(src.Line, elem, align, c.Content, hasNum, numStr, limit, trOverrodeDir, &rowStyle)
			if err != nil {
				return err
			}
			tc.columns = sp.Cols
			tc.rows = sp.Rows
			cells = append(cells, tc)
		}
		f.leave()
		grid = append(grid, gridRow{source: src, style: rowStyle, cells: cells})
	}

	numCols := len(tbl.Align)
	minW := make([]Units, numCols)
	maxW := make([]Units, numCols)
	for _, gr := range grid {
		for col, tc := range gr.cells {
			if tc != nil && tc.columns == 1 {
				minW[col] = max(minW[col], tc.min)
				maxW[col] = max(maxW[col], tc.max)
			}
		}
	}
	for _, gr := range grid {
		for col, tc := range gr.cells {
			if tc != nil && tc.columns > 1 {
				widen(minW[col:col+tc.columns], tc.min)
			}
		}
	}
	for i := range minW {
		if maxW[i] < minW[i] {
			maxW[i] = minW[i]
		}
	}
	for _, gr := range grid {
		for col, tc := range gr.cells {
			if tc != nil && tc.columns > 1 {
				widen(maxW[col:col+tc.columns], tc.max)
			}
		}
	}

	widths, overfull := columnWidths(minW, maxW, limit, st.Width.Kind != style.SizeAuto)
	if overfull {
		f.warnings = append(f.warnings, parser.NewError(line, "overfull-line", "a table is wider than its block"))
	}
	if tbl.Line != line {
		if err := f.quotesFound(); err != nil {
			return err
		}
	}

	var colsWidth Units
	for _, w := range widths {
		colsWidth += w
	}
	startEdge, endEdge := edges(st)
	around := *st
	around.Width = style.Size{Kind: style.SizeLength, Value: startEdge + colsWidth + endEdge}
	around.Padding = style.Sides[Units]{}
	around.Border = style.Sides[*style.Border]{}
	around.Background = nil
	around.ColumnCount = 1

	sized := *st
	sized.Width = style.Size{Kind: style.SizeLength, Value: colsWidth}
	zero := Units(0)
	sized.Margin.Start = &zero
	sized.Margin.End = &zero
	sized.BreakBefore = style.BreakAuto
	sized.BreakAfter = style.BreakAuto
	sized.BreakInsideAvoid = false
	sized.PageLabel = nil
	sized.ColumnCount = 1

	var above, below *parser.Caption
	if tbl.Caption != nil {
		if tbl.Caption.Above {
			above = tbl.Caption
		} else {
			below = tbl.Caption
		}
	}
	return f.boxed(line, &around, a, func(inner area) error {
		if above != nil {
			capStyle, err := f.caption(above, inner)
			if err != nil {
				return err
			}
			f.margin = optUnits(capStyle.Margin.Bottom)
			f.after = max(f.after, style.BreakAvoid)
		}
		f.pinned = append(f.pinned, pinned...)
		if err := f.grid(tbl.Line, &sized, inner, len(tbl.Head), grid, widths); err != nil {
			return err
		}
		if below != nil {
			capStyle := f.cascade.Enter(plainElem("caption"))
			f.cascade.Leave()
			f.margin = optUnits(capStyle.Margin.Top)
			f.before = max(f.before, style.BreakAvoid)
			if _, err := f.caption(below, inner); err != nil {
				return err
			}
		}
		return nil
	})
}

func (f *flow) grid(line int, st *style.Style, a area, headerRows int, grid []gridRow, widths []Units) error {
	return f.boxed(line, st, a, func(inner area) error {
		type laidCell struct {
			x      Units
			width  Units
			top    Units
			height Units
			block  *textBlock
		}
		type cellRef struct {
			row int
			col int
		}
		heights := make([]Units, len(grid))
		laid := make([][]*laidCell, len(grid))
		ending := make([][]cellRef, len(grid))
		tied := make([]bool, len(grid))

		for idx := range grid {
			gr := &grid[idx]
			rowLaid := make([]*laidCell, len(gr.cells))
			x := inner.x
			for col, tc := range gr.cells {
				start := x
				x += widths[col]
				if tc == nil {
					continue
				}
				var width Units
				for c := col; c < col+tc.columns; c++ {
					width += widths[c]
				}
				before, after := edges(&tc.style)
				top := borderWidth(tc.style.Border.Top) + tc.style.Padding.Top
				bottom := tc.style.Padding.Bottom + borderWidth(tc.style.Border.Bottom)
				block, err := tc.text.layout(&tc.style, start+before, width-before-after, f.fonts, f.hasLang)
				if err != nil {
					return withLine(gr.source.Line, err)
				}
				var contentH Units
				for _, l := range block.lines {
					contentH += l.height
				}
				h := top + contentH + bottom
				if tc.rows == 1 {
					heights[idx] = max(heights[idx], h)
				}
				last := idx + tc.rows - 1
				ending[last] = append(ending[last], cellRef{row: idx, col: col})
				for t := idx + 1; t <= last; t++ {
					tied[t] = true
				}
				rowLaid[col] = &laidCell{
					x:      start,
					width:  width,
					top:    top,
					height: h,
					block:  block,
				}
			}
			laid[idx] = rowLaid
		}

		for last := range ending {
			slices.SortFunc(ending[last], func(a, b cellRef) int {
				return a.col - b.col
			})
			for _, ref := range ending[last] {
				if ref.row >= last {
					continue
				}
				var needed Units
				if laid[ref.row][ref.col] != nil {
					needed = laid[ref.row][ref.col].height
				}
				var have Units
				for r := ref.row; r <= last; r++ {
					have += heights[r]
				}
				if needed > have {
					heights[last] += needed - have
				}
			}
		}

		first := len(f.rows)
		headerEnd := first + headerRows
		for idx := range grid {
			gr := &grid[idx]
			h := heights[idx]
			var items []Item
			if gr.source.Attrs.HasID {
				items = append(items, Item{Kind: ItemAnchor, X: inner.x, Y: 0, ID: gr.source.Attrs.ID})
			}
			paintBox(&items, inner.x, inner.width, 0, h, gr.style.Background, borders{})
			above := func(firstRow int) Units {
				var sum Units
				for r := firstRow; r < idx; r++ {
					sum += heights[r]
				}
				return sum
			}
			for _, ref := range ending[idx] {
				tc := grid[ref.row].cells[ref.col]
				place := laid[ref.row][ref.col]
				if tc == nil || place == nil {
					continue
				}
				paintBox(&items, place.x, place.width, -above(ref.row), h, tc.style.Background, bordersOf(&tc.style))
			}
			for _, ref := range ending[idx] {
				place := laid[ref.row][ref.col]
				if place == nil {
					continue
				}
				laid[ref.row][ref.col] = nil
				rowLine := f.bodyLine(grid[ref.row].source.Line)
				items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartCell, Line: rowLine, Cell: ref.col}})
				y := place.top - above(ref.row)
				for _, l := range place.block.lines {
					for _, it := range l.items {
						it.ShiftDown(y)
						items = append(items, it)
					}
					y += l.height
				}
			}
			hasInside := idx > 0
			insideAllowed := idx > headerRows && !tied[idx]
			r := f.emit(h, items, hasInside, insideAllowed)
			if r >= first && r < headerEnd {
				f.rows[r].header = true
			} else {
				f.rows[r].hasRepeat = true
				f.rows[r].repeatStart = first
				f.rows[r].repeatEnd = headerEnd
			}
		}
		return nil
	})
}

func mulDivTrunc128(space, weight int64, total *big.Int) int64 {
	if space == 0 || weight == 0 {
		return 0
	}
	if total.IsInt64() {
		tot := total.Int64()
		if tot > 0 {
			neg := (space < 0) != (weight < 0)
			ua, ub := uint64(space), uint64(weight)
			if space < 0 {
				ua = -ua
			}
			if weight < 0 {
				ub = -ub
			}
			hi, lo := bits.Mul64(ua, ub)
			q, _ := bits.Div64(hi, lo, uint64(tot))
			if neg {
				return -int64(q)
			}
			return int64(q)
		}
	}
	num := new(big.Int).Mul(big.NewInt(space), big.NewInt(weight))
	q := new(big.Int).Quo(num, total)
	return q.Int64()
}

// columnWidths resolves column widths from each column's min and max widths.
func columnWidths(minW, maxW []Units, limit Units, fill bool) ([]Units, bool) {
	share := func(base, weights []Units, space Units) []Units {
		total := new(big.Int)
		for _, w := range weights {
			total.Add(total, big.NewInt(w))
		}
		count := max(int64(len(base)), 1)
		left := space
		widths := make([]Units, len(base))
		for i := range base {
			var part Units
			if total.Sign() > 0 {
				part = mulDivTrunc128(space, weights[i], total)
			} else {
				part = space / count
			}
			left -= part
			widths[i] = base[i] + part
		}
		for i := 0; i < len(widths) && int64(i) < left; i++ {
			widths[i]++
		}
		return widths
	}
	var minSum, maxSum Units
	for i := range minW {
		minSum += minW[i]
		maxSum += maxW[i]
	}
	if maxSum <= limit {
		if fill {
			return share(maxW, maxW, limit-maxSum), false
		}
		return slices.Clone(maxW), false
	}
	if minSum <= limit {
		room := make([]Units, len(minW))
		for i := range minW {
			room[i] = maxW[i] - minW[i]
		}
		widths := slices.Clone(minW)
		space := limit - minSum
		open := make([]int, len(minW))
		for i := range open {
			open[i] = i
		}
		for {
			denom := max(int64(len(open)), 1)
			equalShare := space / denom
			var settled, rest []int
			for _, col := range open {
				if room[col] <= equalShare {
					settled = append(settled, col)
				} else {
					rest = append(rest, col)
				}
			}
			if len(settled) == 0 {
				break
			}
			for _, col := range settled {
				widths[col] += room[col]
				space -= room[col]
				room[col] = 0
			}
			open = rest
		}
		return share(widths, room, space), false
	}
	return slices.Clone(minW), true
}

func topMargin(r *row, used Units) Units {
	if used > 0 {
		return r.margin
	}
	return 0
}

func repeatedHeight(rows []row, index int) Units {
	r := &rows[index]
	if !r.hasRepeat {
		return 0
	}
	var h Units
	for i := r.repeatStart; i < r.repeatEnd; i++ {
		h += rows[i].height
	}
	return h
}

type spot struct {
	top     Units
	content Units
	bottom  Units
}

type strip struct {
	start      int
	end        int
	x          Units
	hasColumns bool
	columns    int
	floor      Units
	bottom     Units
}

type sheet struct {
	start    int
	end      int
	overfull bool
	strips   []strip
}

func rowInside(rows []row, sets []columnsInfo, index int) (Units, Units) {
	r := &rows[index]
	if !r.hasColumns {
		return r.lead, r.trail
	}
	set := &sets[r.columns]
	lead := r.lead
	if set.start == index {
		lead -= set.lead
	}
	trail := r.trail
	if set.end-1 == index {
		trail = set.trail
	}
	return lead, trail
}

type filledColumn struct {
	start   int
	end     int
	extent  Units
	over    bool
	page    bool
	hasMore bool
	more    Units
}

func fillColumn(rows []row, sets []columnsInfo, start, limit int, room Units) filledColumn {
	need := func(index int, used Units) Units {
		r := &rows[index]
		lead, trail := rowInside(rows, sets, index)
		var above Units
		if index == start {
			above = repeatedHeight(rows, index)
		} else {
			above = topMargin(r, used)
		}
		return above + lead + r.height + trail
	}
	var used Units
	hasBest := false
	var bestEnd int
	var bestUsed Units
	next := start
	for {
		with := used + need(next, used)
		if with > room {
			break
		}
		used = with
		next++
		if next == limit {
			return filledColumn{start: start, end: next, extent: used}
		}
		switch rows[next].cut {
		case cutPage:
			return filledColumn{start: start, end: next, extent: used, page: true}
		case cutColumn:
			return filledColumn{start: start, end: next, extent: used}
		case cutAllowed:
			hasBest = true
			bestEnd = next
			bestUsed = used
		}
	}
	reach, to := used, next
	peak := used
	for {
		reach += need(to, reach)
		if reach > peak {
			peak = reach
		}
		to++
		if to == limit || rows[to].cut != cutForbidden {
			break
		}
	}
	if hasBest {
		return filledColumn{start: start, end: bestEnd, extent: bestUsed, hasMore: true, more: peak}
	}
	return filledColumn{
		start:   start,
		end:     to,
		extent:  reach,
		over:    true,
		page:    to < limit && rows[to].cut == cutPage,
		hasMore: true,
		more:    peak,
	}
}

func fillColumns(rows []row, sets []columnsInfo, start, end, count int, room Units) []filledColumn {
	var filled []filledColumn
	at := start
	for at < end && len(filled) < count {
		col := fillColumn(rows, sets, at, end, room)
		at = col.end
		filled = append(filled, col)
		if col.page {
			break
		}
	}
	return filled
}

func balancedColumns(rows []row, sets []columnsInfo, start, end, count int, room Units) ([]filledColumn, bool) {
	var total Units
	for i := start; i < end; i++ {
		total += rows[i].height
	}
	height := divEuclid(total, int64(count))
	for height <= room {
		filled := fillColumns(rows, sets, start, end, count, height)
		all := len(filled) > 0 && filled[len(filled)-1].end == end
		anyOver := false
		for _, c := range filled {
			if c.over {
				anyOver = true
				break
			}
		}
		if all && !anyOver {
			return filled, true
		}
		hasMin := false
		var minMore Units
		for _, c := range filled {
			if c.hasMore && (!hasMin || c.more < minMore) {
				hasMin = true
				minMore = c.more
			}
		}
		if !hasMin || minMore <= height {
			return nil, false
		}
		height = minMore
	}
	return nil, false
}

func paginate(rows []row, sets []columnsInfo, height Units) ([]sheet, []spot) {
	spots := make([]spot, len(rows))
	runEnd := make([]int, len(rows))
	for i := range runEnd {
		runEnd[i] = len(rows)
	}
	for i := len(rows) - 2; i >= 0; i-- {
		if rows[i+1].hasColumns == rows[i].hasColumns && (!rows[i].hasColumns || rows[i+1].columns == rows[i].columns) {
			runEnd[i] = runEnd[i+1]
		} else {
			runEnd[i] = i + 1
		}
	}

	var sheets []sheet
	start := 0
	for start < len(rows) {
		var strips []strip
		var used Units
		overfull := false
		hasBest := false
		var best int
		next := start
		var end int
		for {
			if next == len(rows) {
				end = next
				break
			}
			if next > start {
				c := rows[next].cut
				if c == cutPage {
					end = next
					break
				}
				if c == cutAllowed || c == cutColumn {
					if overfull {
						end = next
						break
					}
					hasBest = true
					best = next
				}
			}
			r := &rows[next]
			top := used + topMargin(r, used)
			if !r.hasColumns {
				var rep Units
				if next == start {
					rep = repeatedHeight(rows, next)
				}
				content := top + rep + r.lead
				bottom := content + r.height + r.trail
				if bottom > height && !overfull {
					if hasBest {
						end = best
						break
					}
					overfull = true
				}
				spots[next] = spot{top: top, content: content, bottom: bottom}
				if n := len(strips); n > 0 && !strips[n-1].hasColumns && strips[n-1].end == next {
					strips[n-1].end = next + 1
				} else {
					strips = append(strips, strip{start: next, end: next + 1})
				}
				used = bottom
				next++
				continue
			}

			id := r.columns
			set := &sets[id]
			limit := runEnd[next]
			last := set.end - 1
			var above Units
			if set.start == next {
				above = set.lead
			}
			var below Units
			if rows[last].hasColumns && rows[last].columns == id {
				below = rows[last].trail - set.trail
			}
			room := height - top - above - below
			filled := fillColumns(rows, sets, next, limit, set.count, room)
			reached := next
			if len(filled) > 0 {
				reached = filled[len(filled)-1].end
			}
			over := false
			for _, c := range filled {
				if c.over {
					over = true
					break
				}
			}
			if over && !overfull {
				if hasBest {
					end = best
					break
				}
				overfull = true
			}
			hasCut := len(filled) > 0 && filled[len(filled)-1].page
			spanned := reached == limit && limit < set.end
			if (reached == limit || hasCut) && !over && (spanned || set.balance) {
				if eq, ok := balancedColumns(rows, sets, next, reached, set.count, room); ok {
					filled = eq
				}
			}
			var tallest Units
			for _, c := range filled {
				tallest = max(tallest, c.extent)
			}
			floor := top + above + tallest
			bottom := floor
			if reached == set.end {
				bottom += below
			}
			for num, col := range filled {
				colTop := top + above
				y := colTop
				for idx := col.start; idx < col.end; idx++ {
					cr := &rows[idx]
					lead, trail := rowInside(rows, sets, idx)
					var rowTop, rep Units
					if idx == col.start {
						rowTop = y
						rep = repeatedHeight(rows, idx)
					} else {
						rowTop = y + topMargin(cr, y-colTop)
					}
					content := rowTop + rep + lead
					spotTop := rowTop
					if idx == next {
						spotTop = top
					}
					spots[idx] = spot{
						top:     spotTop,
						content: content,
						bottom:  content + cr.height + trail,
					}
					y = content + cr.height + trail
				}
				strips = append(strips, strip{
					start:      col.start,
					end:        col.end,
					x:          int64(num) * set.step,
					hasColumns: true,
					columns:    id,
					floor:      floor,
					bottom:     bottom,
				})
			}
			used = bottom
			next = reached
			if reached < limit {
				end = reached
				break
			}
		}

		kept := strips[:0]
		for _, s := range strips {
			if s.end > end {
				s.end = end
			}
			if s.start < s.end {
				kept = append(kept, s)
			}
		}
		sheets = append(sheets, sheet{
			start:    start,
			end:      end,
			overfull: overfull,
			strips:   kept,
		})
		start = end
	}
	return sheets, spots
}
