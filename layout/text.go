package layout

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

const (
	softHyphen = '\u00ad'
	// objectChar stands for an inline box in prepared text.
	objectChar = '\ufffc'
	// unbounded is a width no line reaches, used for single-line measurement.
	unbounded Units = math.MaxInt64 / 4
)

// divEuclid returns Euclidean floor division a / b for b > 0.
func divEuclid(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

func withLine(line int, err *parser.Error) *parser.Error {
	if err == nil {
		return nil
	}
	return parser.NewError(line, err.Code, err.Message)
}

func cloneLang(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func sameLang(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func langItem(s *string) Item {
	if s == nil {
		return Item{Kind: ItemLang}
	}
	return Item{Kind: ItemLang, HasLang: true, Lang: *s}
}

func rectItem(x, y, width, height Units, color parser.RGB) Item {
	return Item{
		Kind:   ItemRect,
		X:      x,
		Y:      y,
		Width:  width,
		Height: height,
		Color:  color,
	}
}

// textSpan is a stretch of text inside one inline element.
type textSpan struct {
	style      style.Style
	features   []parser.Feature
	candidates []int
	highlight  *highlight
	link       *int
	lang       *string
}

// textLink records a link target and its vertical extent relative to baseline.
type textLink struct {
	target string
	above  Units
	below  Units
}

type reachPart struct {
	link int
	from Units
	to   Units
}

// reach gathers link hit boxes on one line, coalescing adjacent parts.
type reach struct {
	parts []reachPart
}

func (r *reach) add(link *int, from, to Units) {
	if link == nil || to <= from {
		return
	}
	if n := len(r.parts); n > 0 && r.parts[n-1].link == *link && r.parts[n-1].to == from {
		r.parts[n-1].to = to
		return
	}
	r.parts = append(r.parts, reachPart{link: *link, from: from, to: to})
}

// highlight is an inline background color and its extent around the baseline.
type highlight struct {
	color parser.RGB
	above Units
	below Units
}

// primary returns the index of the first embedded face matching st.
func primary(st *style.Style, fonts *fonts) (int, *parser.Error) {
	if idx, ok := fonts.Primary(st.FontFamily, st.FontWeight, st.Italic); ok {
		return idx, nil
	}
	_, err := fonts.ForChar(nil, st.FontFamily, st.FontWeight, st.Italic, ' ')
	return -1, err
}

// extent returns how far text in st reaches above and below the baseline using
// the primary face's hhea ascent and descent.
func extent(st *style.Style, fonts *fonts) (above, below Units, err *parser.Error) {
	idx, err := primary(st, fonts)
	if err != nil {
		return 0, 0, err
	}
	face := &fonts.Faces[idx]
	return scaleUnits(face.Ascent, st.FontSize, face.UnitsPerEm),
		scaleUnits(face.Descent, st.FontSize, face.UnitsPerEm),
		nil
}

// highlightOf returns the background painted behind inline text with st.
func highlightOf(st *style.Style, fonts *fonts) (*highlight, *parser.Error) {
	if st.Background == nil {
		return nil, nil
	}
	above, below, err := extent(st, fonts)
	if err != nil {
		return nil, err
	}
	return &highlight{
		color: *st.Background,
		above: above,
		below: below,
	}, nil
}

// mark records a comment quote passage within a block's text.
type mark struct {
	start   int
	end     int
	comment int
	color   *parser.RGB
	above   Units
	below   Units
}

// wash gathers inline backgrounds on one line, coalescing adjacent rects.
type wash struct {
	rects    []Item
	hasOpen  bool
	open     highlight
	openFrom Units
	openTo   Units
}

func (w *wash) add(h *highlight, from, to, base Units) {
	if h == nil || to <= from {
		return
	}
	if w.hasOpen && w.open == *h && w.openTo == from {
		w.openTo = to
		return
	}
	w.flush(base)
	w.hasOpen = true
	w.open = *h
	w.openFrom = from
	w.openTo = to
}

func (w *wash) flush(base Units) {
	if !w.hasOpen {
		return
	}
	w.rects = append(w.rects, rectItem(
		w.openFrom,
		base-w.open.above,
		w.openTo-w.openFrom,
		w.open.above+w.open.below,
		w.open.color,
	))
	w.hasOpen = false
}

// paint describes how an inline box is rendered.
type paint struct {
	isImage bool
	image   int
	items   []Item
}

// placed is an unbreakable inline box (image or form field).
type placed struct {
	width Units
	above Units
	below Units
	paint paint
}

type byteRange struct {
	start int
	end   int
}

type spanChange struct {
	at   int
	span int
}

type paraObject struct {
	at     int
	placed placed
}

type paraAnchor struct {
	at int
	id string
}

// para holds the prepared text and inline metadata of one block.
type para struct {
	text      string
	spans     []textSpan
	changes   []spanChange
	objects   []paraObject
	anchors   []paraAnchor
	generated []byteRange
	marks     []mark
	links     []textLink
	hasLang   bool
}

// paraBuilder builds a para while applying space collapsing rules.
type paraBuilder struct {
	para         para
	buf          strings.Builder
	preformatted bool
	lastByte     byte
	highlight    *highlight
	link         *int
	lang         *string
}

func newParaBuilder(preformatted bool) *paraBuilder {
	return &paraBuilder{preformatted: preformatted}
}

var codeFeaturesOff = []parser.Feature{
	{Tag: [4]byte{'l', 'i', 'g', 'a'}, Value: 0},
	{Tag: [4]byte{'c', 'l', 'i', 'g'}, Value: 0},
	{Tag: [4]byte{'c', 'a', 'l', 't'}, Value: 0},
}

// span adds a span. code is true for pre and code, where ligatures are
// disabled unless the style explicitly turns them on.
func (b *paraBuilder) span(st style.Style, code bool, fonts *fonts) int {
	candidates := fonts.Candidates(st.FontFamily, st.FontWeight, st.Italic)
	var features []parser.Feature
	if code {
		features = make([]parser.Feature, 0, len(codeFeaturesOff)+len(st.Features))
		features = append(features, codeFeaturesOff...)
		features = append(features, st.Features...)
	} else if len(st.Features) > 0 {
		features = slices.Clone(st.Features)
	}
	var linkCopy *int
	if b.link != nil {
		linkCopy = new(*b.link)
	}
	if b.lang != nil {
		b.para.hasLang = true
	}
	b.para.spans = append(b.para.spans, textSpan{
		style:      st,
		features:   features,
		candidates: candidates,
		highlight:  b.highlight,
		link:       linkCopy,
		lang:       cloneLang(b.lang),
	})
	return len(b.para.spans) - 1
}

func (b *paraBuilder) setHighlight(h *highlight) *highlight {
	prev := b.highlight
	b.highlight = h
	return prev
}

func (b *paraBuilder) startLink(l textLink) *int {
	b.para.links = append(b.para.links, l)
	prev := b.link
	b.link = new(len(b.para.links) - 1)
	return prev
}

func (b *paraBuilder) endLink(outer *int) {
	b.link = outer
}

func (b *paraBuilder) setLang(lang *string) *string {
	prev := b.lang
	b.lang = lang
	return prev
}

func (b *paraBuilder) push(spanIdx int, ch rune) {
	if !b.preformatted {
		if ch == ' ' || ch == '\t' || ch == '\n' {
			if b.buf.Len() == 0 || b.lastByte == ' ' || b.lastByte == '\n' {
				return
			}
			ch = ' '
		}
	}
	b.append(spanIdx, ch)
}

func (b *paraBuilder) hardBreak(spanIdx int) {
	if b.buf.Len() > 0 && b.lastByte == ' ' {
		s := b.buf.String()
		s = s[:len(s)-1]
		b.buf.Reset()
		b.buf.WriteString(s)
		if len(s) > 0 {
			b.lastByte = s[len(s)-1]
		} else {
			b.lastByte = 0
		}
	}
	b.append(spanIdx, '\n')
}

func (b *paraBuilder) object(spanIdx int, p placed) {
	b.para.objects = append(b.para.objects, paraObject{at: b.buf.Len(), placed: p})
	b.append(spanIdx, objectChar)
}

func (b *paraBuilder) generated(spanIdx int, s string) {
	from := b.buf.Len()
	for _, ch := range s {
		b.push(spanIdx, ch)
	}
	b.para.generated = append(b.para.generated, byteRange{start: from, end: b.buf.Len()})
}

func (b *paraBuilder) anchor(id string) {
	b.para.anchors = append(b.para.anchors, paraAnchor{at: b.buf.Len(), id: id})
}

func (b *paraBuilder) append(spanIdx int, ch rune) {
	n := len(b.para.changes)
	if n == 0 || b.para.changes[n-1].span != spanIdx {
		b.para.changes = append(b.para.changes, spanChange{at: b.buf.Len(), span: spanIdx})
	}
	b.buf.WriteRune(ch)
	if ch < utf8.RuneSelf {
		b.lastByte = byte(ch)
	} else {
		// Multi-byte UTF-8 trailing bytes are always >= 0x80, never ' ' or '\n'.
		b.lastByte = 0x80
	}
}

func (b *paraBuilder) finish() *para {
	text := b.buf.String()
	if !b.preformatted {
		text = strings.TrimRight(text, " ")
	}
	b.para.text = text
	length := len(text)
	b.para.changes = slices.DeleteFunc(b.para.changes, func(c spanChange) bool {
		return c.at >= length
	})
	return &b.para
}

// markAll marks the entire block text for a comment.
func (p *para) markAll(comment int, color *parser.RGB, above, below Units) {
	p.marks = append(p.marks, mark{
		start:   0,
		end:     len(p.text),
		comment: comment,
		color:   color,
		above:   above,
		below:   below,
	})
}

// mark records the first occurrence of quote outside generated text and
// reports whether a match was found.
func (p *para) mark(quote string, comment int, color *parser.RGB, above, below Units) bool {
	from := 0
	for from <= len(p.text) {
		idx := strings.Index(p.text[from:], quote)
		if idx < 0 {
			break
		}
		start := from + idx
		end := start + len(quote)
		inGenerated := false
		for _, r := range p.generated {
			if r.start < end && r.end > start {
				inGenerated = true
				break
			}
		}
		if quote != "" && !inGenerated {
			p.marks = append(p.marks, mark{
				start:   start,
				end:     end,
				comment: comment,
				color:   color,
				above:   above,
				below:   below,
			})
			return true
		}
		step := 1
		if start < len(p.text) {
			_, step = utf8.DecodeRuneInString(p.text[start:])
		}
		from = start + step
	}
	return false
}

func (p *para) spanAt(offset int) int {
	i := sort.Search(len(p.changes), func(i int) bool {
		return p.changes[i].at > offset
	})
	if i > 0 {
		i--
	}
	return p.changes[i].span
}

func (p *para) objectAt(offset int) (*placed, bool) {
	i, ok := slices.BinarySearchFunc(p.objects, offset, func(o paraObject, target int) int {
		if o.at < target {
			return -1
		}
		if o.at > target {
			return 1
		}
		return 0
	})
	if !ok {
		return nil, false
	}
	return &p.objects[i].placed, true
}

// unit is one shaping unit (text in one span, face, and script) or inline box.
type unit struct {
	span     int
	face     int
	start    int
	end      int
	isObject bool
	shaped   *shaped
	obj      placed
	width    Units
}

// segment holds the units between two line break opportunities.
type segment struct {
	end        int
	gapAt      int
	units      []unit
	width      Units
	spaces     int
	spaceWidth Units
	spaceSpan  int
	forced     bool
	hyphen     *unit
}

func shapeUnit(p *para, fonts *fonts, sh *shaper, spanIdx, face int, text string, start, end int) (unit, *parser.Error) {
	sp := &p.spans[spanIdx]
	shd, err := sh.shape(fonts, face, sp.features, text)
	if err != nil {
		return unit{}, err
	}
	width := scaleUnits(shd.advance, sp.style.FontSize, fonts.Faces[face].UnitsPerEm)
	return unit{
		span:   spanIdx,
		face:   face,
		start:  start,
		end:    end,
		shaped: shd,
		width:  width,
	}, nil
}

func segments(p *para, fonts *fonts, sh *shaper) ([]segment, []unit, *parser.Error) {
	text := p.text
	if text == "" {
		return nil, nil, nil
	}
	softHyphenStr := string(softHyphen)
	var out []segment
	var unitArena []unit
	var unitRanges []byteRange
	start := 0
	madeIdx := 0
	for _, opp := range ucd16.LineBreaks(text) {
		end := opp.Pos
		for madeIdx < len(p.generated) && p.generated[madeIdx].end <= end {
			madeIdx++
		}
		inside := madeIdx < len(p.generated) && p.generated[madeIdx].start < end
		if inside && opp.Kind != ucd16.BreakMandatory {
			continue
		}
		whole := text[start:end]
		lineEnd := strings.HasSuffix(whole, "\n")
		noNewline := strings.TrimSuffix(whole, "\n")
		content := strings.TrimRight(noNewline, " ")
		spaces := len(noNewline) - len(content)
		gapAt := start + len(content)
		hasSoftHyphen := strings.HasSuffix(content, softHyphenStr)
		content = strings.TrimSuffix(content, softHyphenStr)

		unitStart := len(unitArena)
		hasCurrent := false
		var curSpan, curFace, curFrom int
		var curScript ucd16.Script
		var curHasScript bool
		closeCurrent := func(at int) *parser.Error {
			if !hasCurrent {
				return nil
			}
			hasCurrent = false
			rStart, rEnd := start+curFrom, start+at
			shown := strings.ReplaceAll(text[rStart:rEnd], softHyphenStr, "")
			u, err := shapeUnit(p, fonts, sh, curSpan, curFace, shown, rStart, rEnd)
			if err != nil {
				return err
			}
			unitArena = append(unitArena, u)
			return nil
		}

		for at, ch := range content {
			spanIdx := p.spanAt(start + at)
			if ch == objectChar {
				if obj, ok := p.objectAt(start + at); ok {
					if err := closeCurrent(at); err != nil {
						return nil, nil, err
					}
					unitArena = append(unitArena, unit{
						span:     spanIdx,
						start:    start + at,
						end:      start + at + utf8.RuneLen(ch),
						isObject: true,
						obj:      *obj,
						width:    obj.width,
					})
					continue
				}
			}
			if err := checkScript(ch); err != nil {
				return nil, nil, err
			}
			sp := &p.spans[spanIdx]
			face, err := fonts.ForChar(sp.candidates, sp.style.FontFamily, sp.style.FontWeight, sp.style.Italic, ch)
			if err != nil {
				return nil, nil, err
			}
			sc, hasSc := strongScript(ch)
			same := hasCurrent && curSpan == spanIdx && curFace == face &&
				(!hasSc || !curHasScript || curScript == sc)
			if same {
				if !curHasScript && hasSc {
					curScript = sc
					curHasScript = true
				}
			} else {
				if err := closeCurrent(at); err != nil {
					return nil, nil, err
				}
				hasCurrent = true
				curSpan = spanIdx
				curFace = face
				curScript = sc
				curHasScript = hasSc
				curFrom = at
			}
		}
		if err := closeCurrent(len(content)); err != nil {
			return nil, nil, err
		}
		unitEnd := len(unitArena)

		spaceOffset := len(content)
		if maxOff := len(whole) - 1; maxOff >= 0 {
			if spaceOffset > maxOff {
				spaceOffset = maxOff
			}
		} else {
			spaceOffset = 0
		}
		spaceSpan := p.spanAt(start + spaceOffset)
		measureIn := func(spanIdx int, s string) (unit, *parser.Error) {
			sp := &p.spans[spanIdx]
			first := ' '
			if s != "" {
				first, _ = utf8.DecodeRuneInString(s)
			}
			face, err := fonts.ForChar(sp.candidates, sp.style.FontFamily, sp.style.FontWeight, sp.style.Italic, first)
			if err != nil {
				return unit{}, err
			}
			return shapeUnit(p, fonts, sh, spanIdx, face, s, 0, 0)
		}
		var spaceWidth Units
		if spaces > 0 {
			su, err := measureIn(spaceSpan, strings.Repeat(" ", spaces))
			if err != nil {
				return nil, nil, err
			}
			spaceWidth = su.width
		}
		var hyphen *unit
		if hasSoftHyphen {
			hSpan := spaceSpan
			if unitEnd > unitStart {
				hSpan = unitArena[unitEnd-1].span
			}
			hu, err := measureIn(hSpan, "-")
			if err != nil {
				return nil, nil, err
			}
			hyphen = &hu
		}

		var width Units
		for i := unitStart; i < unitEnd; i++ {
			width += unitArena[i].width
		}
		forced := lineEnd || opp.Kind == ucd16.BreakMandatory
		unitRanges = append(unitRanges, byteRange{start: unitStart, end: unitEnd})
		out = append(out, segment{
			end:        end,
			gapAt:      gapAt,
			width:      width,
			spaces:     spaces,
			spaceWidth: spaceWidth,
			spaceSpan:  spaceSpan,
			forced:     forced,
			hyphen:     hyphen,
		})
		start = end
	}
	unitArena = slices.Clip(unitArena)
	for i, r := range unitRanges {
		if r.end > r.start {
			out[i].units = unitArena[r.start:r.end]
		}
	}
	return out, unitArena, nil
}

type textLine struct {
	start   int
	end     int
	natural Units
	forced  bool
	hyphen  bool
}

// breakLines performs first-fit line breaking.
func breakLines(segs []segment, width, indent Units) []textLine {
	var lines []textLine
	first := 0
	var used Units
	finish := func(end int, forced bool) {
		var last *segment
		if end > first {
			last = &segs[end-1]
		}
		var hyphen *unit
		if last != nil && last.hyphen != nil && !forced {
			hyphen = last.hyphen
		}
		var natural Units
		for i := first; i < end; i++ {
			natural += segs[i].width + segs[i].spaceWidth
		}
		if last != nil {
			natural -= last.spaceWidth
		}
		if hyphen != nil {
			natural += hyphen.width
		}
		lines = append(lines, textLine{
			start:   first,
			end:     end,
			natural: natural,
			forced:  forced,
			hyphen:  hyphen != nil,
		})
		first = end
	}
	for i := range segs {
		available := width
		if len(lines) == 0 {
			available -= indent
		}
		needed := segs[i].width
		if segs[i].hyphen != nil {
			needed += segs[i].hyphen.width
		}
		if i > first && used+needed > available {
			finish(i, false)
			used = 0
		}
		used += segs[i].width + segs[i].spaceWidth
		if segs[i].forced {
			finish(i+1, true)
			used = 0
		}
	}
	if first < len(segs) {
		finish(len(segs), true)
	}
	return lines
}

// lineBox holds one laid-out line. Its items are placed horizontally on the
// page and vertically from the top of the line.
type lineBox struct {
	height   Units
	baseline Units
	items    []Item
}

type textBlock struct {
	lines    []lineBox
	overfull bool
}

// baseline returns the baseline offset from the top of a line in st using its
// primary face's hhea metrics.
func baseline(st *style.Style, fonts *fonts) (Units, *parser.Error) {
	idx, err := primary(st, fonts)
	if err != nil {
		return 0, err
	}
	face := &fonts.Faces[idx]
	ascent := scaleUnits(face.Ascent, st.FontSize, face.UnitsPerEm)
	descent := scaleUnits(face.Descent, st.FontSize, face.UnitsPerEm)
	return divEuclid(st.ResolvedLineHeight()-ascent-descent, 2) + ascent, nil
}

// prepared holds a block's shaped segments ready to be measured or wrapped.
type prepared struct {
	para     *para
	segments []segment
	units    []unit
}

func prepare(p *para, fonts *fonts, sh *shaper) (*prepared, *parser.Error) {
	segs, arena, err := segments(p, fonts, sh)
	if err != nil {
		return nil, err
	}
	return &prepared{para: p, segments: segs, units: arena}, nil
}

// minMax returns the narrowest unbreakable width and the maximum line width
// when broken only at mandatory breaks.
func (pr *prepared) minMax(indent Units) (Units, Units) {
	var minW Units
	for i := range pr.segments {
		w := pr.segments[i].width
		if pr.segments[i].hyphen != nil {
			w += pr.segments[i].hyphen.width
		}
		if i == 0 {
			w += indent
		}
		if w > minW {
			minW = w
		}
	}
	lines := breakLines(pr.segments, unbounded, indent)
	var maxW Units
	for i, l := range lines {
		w := l.natural
		if i == 0 {
			w += indent
		}
		if w > maxW {
			maxW = w
		}
	}
	return max(minW, 0), max(maxW, 0)
}

// layout breaks the prepared text into lines of width starting at x.
func (pr *prepared) layout(st *style.Style, x, width Units, fonts *fonts, emitDefaultLang bool) (*textBlock, *parser.Error) {
	block := &textBlock{}
	makeAnchor := func(id string) Item {
		return Item{Kind: ItemAnchor, X: x, Y: 0, ID: id}
	}
	if len(pr.segments) == 0 {
		if len(pr.para.anchors) > 0 {
			items := make([]Item, len(pr.para.anchors))
			for i, a := range pr.para.anchors {
				items[i] = makeAnchor(a.id)
			}
			block.lines = append(block.lines, lineBox{items: items})
		}
		return block, nil
	}
	lineHeight := st.ResolvedLineHeight()
	base, err := baseline(st, fonts)
	if err != nil {
		return nil, err
	}
	lines := breakLines(pr.segments, width, st.TextIndent)
	anchorIdx := 0
	for i, line := range lines {
		lineEnd := pr.segments[line.end-1].end
		lastLine := i+1 == len(lines)
		var marks []Item
		for anchorIdx < len(pr.para.anchors) && (pr.para.anchors[anchorIdx].at < lineEnd || lastLine) {
			marks = append(marks, makeAnchor(pr.para.anchors[anchorIdx].id))
			anchorIdx++
		}
		indent := Units(0)
		if i == 0 {
			indent = st.TextIndent
		}
		free := width - indent - line.natural
		if free < 0 {
			block.overfull = true
		}
		inner := pr.segments[line.start:line.end]
		gaps := 0
		if len(inner) > 1 {
			for j := range len(inner) - 1 {
				gaps += inner[j].spaces
			}
		}
		justify := st.TextAlign == style.AlignJustify && !line.forced && gaps > 0 && free > 0
		var offset Units
		switch st.TextAlign {
		case style.AlignEnd:
			offset = free
		case style.AlignCenter:
			offset = divEuclid(free, 2)
		}
		var hasStretch bool
		var share, rem Units
		if justify {
			hasStretch = true
			share = free / int64(gaps)
			rem = free % int64(gaps)
		}
		var extra, extraBelow Units
		for si := range inner {
			for ui := range inner[si].units {
				u := &inner[si].units[ui]
				if u.isObject {
					extra = max(extra, u.obj.above-base)
					extraBelow = max(extraBelow, u.obj.below-(lineHeight-base))
				}
			}
		}
		emitLang := pr.para.hasLang || (emitDefaultLang && i == 0)
		marks = append(marks, pr.place(inner, line.hyphen, x+indent+offset, base+extra, hasStretch, share, rem, fonts, emitLang)...)
		block.lines = append(block.lines, lineBox{
			height:   lineHeight + extra + extraBelow,
			baseline: base + extra,
			items:    marks,
		})
	}
	return block, nil
}

// width returns the width of all text on a single unwrapped line without
// trailing spaces.
func (pr *prepared) width() Units {
	if len(pr.segments) == 0 {
		return 0
	}
	var spaced Units
	for i := range pr.segments {
		spaced += pr.segments[i].width + pr.segments[i].spaceWidth
	}
	return spaced - pr.segments[len(pr.segments)-1].spaceWidth
}

// placeAt places all segments on a single line starting at start.
func (pr *prepared) placeAt(start, base Units, fonts *fonts) []Item {
	return pr.place(pr.segments, false, start, base, false, 0, 0, fonts, true)
}

func (pr *prepared) place(segs []segment, hyphen bool, pen, base Units, hasStretch bool, share, rem Units, fonts *fonts, emitLang bool) []Item {
	p := pr.para
	softHyphenStr := string(softHyphen)
	var items []Item
	emit := func(u *unit, text string, x Units) {
		if u.isObject {
			if u.obj.paint.isImage {
				items = append(items, Item{
					Kind:   ItemImage,
					X:      x,
					Y:      base - u.obj.above,
					Width:  u.obj.width,
					Height: u.obj.above + u.obj.below,
					Image:  u.obj.paint.image,
				})
				return
			}
			for _, it := range u.obj.paint.items {
				copied := it
				copied.Offset(x, base)
				items = append(items, copied)
			}
			return
		}
		sp := &p.spans[u.span]
		upem := fonts.Faces[u.face].UnitsPerEm
		items = append(items, Item{
			Kind: ItemText,
			Run: TextRun{
				X:        x,
				Baseline: base,
				Face:     u.face,
				Size:     sp.style.FontSize,
				Color:    sp.style.Color,
				Features: sp.features,
				Text:     text,
				Glyphs:   u.shaped.placed(sp.style.FontSize, upem),
			},
		})
	}
	underline := func(spanIdx, faceIdx int, from, to Units) {
		if to <= from {
			return
		}
		spStyle := &p.spans[spanIdx].style
		face := &fonts.Faces[faceIdx]
		if spStyle.Underline {
			top := base - scaleUnits(face.UnderlinePos, spStyle.FontSize, face.UnitsPerEm)
			h := max(scaleUnits(face.UnderlineThick, spStyle.FontSize, face.UnitsPerEm), 1)
			items = append(items, rectItem(from, top, to-from, h, spStyle.Color))
		}
		if spStyle.LineThrough {
			top := base - scaleUnits(face.StrikePos, spStyle.FontSize, face.UnitsPerEm)
			h := max(scaleUnits(face.StrikeThick, spStyle.FontSize, face.UnitsPerEm), 1)
			items = append(items, rectItem(from, top, to-from, h, spStyle.Color))
		}
	}

	var hasStated bool
	var statedLang *string
	say := func(lang *string) {
		if !emitLang {
			return
		}
		if !hasStated || !sameLang(statedLang, lang) {
			items = append(items, langItem(lang))
			hasStated = true
			statedLang = lang
		}
	}

	var w wash
	var r reach
	type spanRange struct {
		set  bool
		from Units
		to   Units
	}
	marked := make([]spanRange, len(p.marks))
	cover := func(idx int, from, to Units) {
		if !marked[idx].set {
			marked[idx] = spanRange{set: true, from: from, to: to}
			return
		}
		marked[idx].from = min(marked[idx].from, from)
		marked[idx].to = max(marked[idx].to, to)
	}

	for i := range segs {
		seg := &segs[i]
		for ui := range seg.units {
			u := &seg.units[ui]
			text := strings.ReplaceAll(p.text[u.start:u.end], softHyphenStr, "")
			say(p.spans[u.span].lang)
			emit(u, text, pen)
			if u.isObject && !u.obj.paint.isImage {
				hasStated = false
			}
			if !u.isObject {
				underline(u.span, u.face, pen, pen+u.width)
				for mi := range p.marks {
					m := &p.marks[mi]
					if m.start >= u.end || m.end <= u.start {
						continue
					}
					along := func(offset int) Units {
						before := p.text[u.start:offset]
						hidden := strings.Count(before, softHyphenStr) * len(softHyphenStr)
						size := p.spans[u.span].style.FontSize
						upem := fonts.Faces[u.face].UnitsPerEm
						return scaleUnits(u.shaped.xAt(len(before)-hidden), size, upem)
					}
					var left Units
					if m.start > u.start {
						left = along(m.start)
					}
					right := u.width
					if m.end < u.end {
						right = along(m.end)
					}
					cover(mi, pen+left, pen+right)
				}
			}
			w.add(p.spans[u.span].highlight, pen, pen+u.width, base)
			r.add(p.spans[u.span].link, pen, pen+u.width)
			pen += u.width
		}
		if i+1 == len(segs) {
			if seg.hyphen != nil && hyphen {
				hu := seg.hyphen
				say(p.spans[hu.span].lang)
				emit(hu, "-", pen)
				w.add(p.spans[hu.span].highlight, pen, pen+hu.width, base)
				r.add(p.spans[hu.span].link, pen, pen+hu.width)
			}
			break
		}
		gap := seg.spaceWidth
		if hasStretch {
			extra := min(seg.spaces, int(rem))
			gap += share*int64(seg.spaces) + int64(extra)
			rem -= int64(extra)
		}
		for ui := len(seg.units) - 1; ui >= 0; ui-- {
			if !seg.units[ui].isObject {
				underline(seg.spaceSpan, seg.units[ui].face, pen, pen+gap)
				break
			}
		}
		w.add(p.spans[seg.spaceSpan].highlight, pen, pen+gap, base)
		r.add(p.spans[seg.spaceSpan].link, pen, pen+gap)
		for mi := range p.marks {
			if p.marks[mi].start <= seg.gapAt && seg.gapAt < p.marks[mi].end {
				cover(mi, pen, pen+gap)
			}
		}
		pen += gap
	}

	w.flush(base)
	painted := w.rects
	for mi := range p.marks {
		if !marked[mi].set || marked[mi].to <= marked[mi].from {
			continue
		}
		m := &p.marks[mi]
		x, y := marked[mi].from, base-m.above
		width, height := marked[mi].to-marked[mi].from, m.above+m.below
		if m.color != nil {
			painted = append(painted, rectItem(x, y, width, height, *m.color))
		}
		painted = append(painted, Item{
			Kind:    ItemComment,
			X:       x,
			Y:       y,
			Width:   width,
			Height:  height,
			Comment: m.comment,
		})
	}
	for _, rp := range r.parts {
		l := &p.links[rp.link]
		painted = append(painted, Item{
			Kind:   ItemLink,
			X:      rp.from,
			Y:      base - l.above,
			Width:  rp.to - rp.from,
			Height: l.above + l.below,
			Target: l.target,
		})
	}
	painted = append(painted, items...)
	return painted
}
