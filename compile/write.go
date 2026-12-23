package compile

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
)

// Unwritable reports a block that no canonical PMD body text reads back as.
type Unwritable struct {
	Line   int
	Reason string
}

func (u *Unwritable) Error() string {
	return fmt.Sprintf("%d: %s", u.Line, u.Reason)
}

// flanking mirrors pmd-parser's CommonMark flanking rule for '*', '_', and '~'.
func flanking(mark rune, hasBefore bool, before rune, hasAfter bool, after rune) (bool, bool) {
	spaceBefore := !hasBefore || ucd16.IsWhitespace(before)
	spaceAfter := !hasAfter || ucd16.IsWhitespace(after)
	punctBefore := hasBefore && ucd16.IsPunctuation(before)
	punctAfter := hasAfter && ucd16.IsPunctuation(after)
	left := !spaceAfter && (!punctAfter || spaceBefore || punctBefore)
	right := !spaceBefore && (!punctBefore || spaceAfter || punctAfter)
	if mark == '_' {
		return left && (!right || punctBefore), right && (!left || punctAfter)
	}
	return left, right
}

// WriteBody serializes blocks into canonical PMD body text (with no trailing
// newline). It returns an *Unwritable error unless the serialized text parses
// back to an equivalent block tree.
func WriteBody(blocks []parser.Block) (string, *Unwritable) {
	texts := make([]string, 0, len(blocks))
	marks := listMarks(blocks, 0)

	for i := range blocks {
		blk := &blocks[i]
		one := blocks[i : i+1]
		var lines []string
		writeBlockLines(blk, false, marks[i], &lines)
		text := strings.Join(lines, "\n")
		if invalid, err := verifyReading(text, one); err != nil {
			return "", &Unwritable{Line: blk.Line, Reason: unwritableReason(blk, invalid)}
		}
		if len(texts) > 0 {
			pair := texts[len(texts)-1] + "\n\n" + text
			if !readsAs(pair, blocks[i-1:i+1]) {
				return "", &Unwritable{
					Line:   blk.Line,
					Reason: "this block and the one before it would be read as one block",
				}
			}
		}
		texts = append(texts, text)
	}
	out := strings.Join(texts, "\n\n")
	if len(blocks) > 0 && !readsAs(out, blocks) {
		return "", &Unwritable{
			Line:   blocks[0].Line,
			Reason: "the blocks are not read back as they are written",
		}
	}
	return out, nil
}

func readsAs(text string, blocks []parser.Block) bool {
	_, err := verifyReading(text, blocks)
	return err == nil
}

var errReadingMismatch = fmt.Errorf("reading mismatch")

func verifyReading(text string, blocks []parser.Block) (*parser.Error, error) {
	file := "%PMD-0.1\n%PMD:meta\ntitle: -\n%PMD:body\n" + text + "\n%PMD:end\n"
	doc, perr := parsePMD(file)
	if perr != nil {
		return perr, perr
	}
	if !blocksEqual(Bare(doc.Body), Bare(blocks)) {
		return nil, errReadingMismatch
	}
	return nil, nil
}

// Bare strips source-only fields (line numbers, plain cell flags, unclosed
// fence markers, written cell counts, and bare table row flags) so two ASTs
// can be compared semantically.
func Bare(blocks []parser.Block) []parser.Block {
	out := make([]parser.Block, len(blocks))
	for i := range blocks {
		b := blocks[i]
		b.Line = 0
		switch b.Kind {
		case parser.BlockQuote:
			b.Children = Bare(b.Children)
		case parser.BlockList:
			items := make([][]parser.Block, len(b.Items))
			for j, item := range b.Items {
				items[j] = Bare(item)
			}
			b.Items = items
			b.Ticked = cloneTicked(b.Ticked)
		case parser.BlockTable:
			b.Align = slices.Clone(b.Align)
			b.Head = bareRows(b.Head)
			b.Rows = bareRows(b.Rows)
			b.Bare = false
		case parser.BlockDirective:
			b.Attrs = cloneAttrs(b.Attrs)
			b.Children = Bare(b.Children)
		case parser.BlockCode:
			b.Open = false
		case parser.BlockHeading:
			b.Attrs = cloneAttrs(b.Attrs)
			b.Content = cloneInlines(b.Content)
		case parser.BlockParagraph:
			b.Content = cloneInlines(b.Content)
		}
		out[i] = b
	}
	return out
}

func bareRows(rows []parser.TableRow) []parser.TableRow {
	out := make([]parser.TableRow, len(rows))
	for i, r := range rows {
		cells := make([]parser.Cell, len(r.Cells))
		for j, c := range r.Cells {
			cells[j] = parser.Cell{
				Content: cloneInlines(c.Content),
				Plain:   false,
				Join:    c.Join,
			}
		}
		out[i] = parser.TableRow{
			Line:    0,
			Attrs:   cloneAttrs(r.Attrs),
			Cells:   cells,
			Written: nil,
			Bare:    false,
		}
	}
	return out
}

func unwritableReason(blk *parser.Block, invalid *parser.Error) string {
	var pipe, nest, beside, struck bool
	var walkBlocks func(bs []parser.Block)
	walkBlocks = func(bs []parser.Block) {
		for i := range bs {
			b := &bs[i]
			switch b.Kind {
			case parser.BlockHeading, parser.BlockParagraph:
				checkRun(b.Content, false, &pipe, &nest, &beside, &struck)
			case parser.BlockTable:
				for _, r := range b.Head {
					for _, c := range r.Cells {
						checkRun(c.Content, true, &pipe, &nest, &beside, &struck)
					}
				}
				for _, r := range b.Rows {
					for _, c := range r.Cells {
						checkRun(c.Content, true, &pipe, &nest, &beside, &struck)
					}
				}
			case parser.BlockQuote, parser.BlockDirective:
				walkBlocks(b.Children)
			case parser.BlockList:
				for _, item := range b.Items {
					walkBlocks(item)
				}
			}
		}
	}
	walkBlocks([]parser.Block{*blk})

	switch {
	case pipe:
		return "a code span in a table cell holds `\\|`, which a cell reads as a pipe alone"
	case beside:
		return "emphasis starts or ends with punctuation and touches a word there, where asterisks open and close nothing"
	case struck:
		return "struck text starts or ends with punctuation and touches a word there, where tildes open and close nothing"
	case nest:
		return "emphasis is nested in a way that neither asterisks nor underscores can say"
	case invalid != nil:
		return fmt.Sprintf("its text would not be valid PMD: %s [%s]", invalid.Message, invalid.Code)
	default:
		return "the block holds something that PMD 0.1 has no way to write"
	}
}

func checkRun(inlines []parser.Inline, isCell bool, pipe, nest, beside, struck *bool) {
	if isCell && anyInline(inlines, func(in *parser.Inline) bool {
		return in.Kind == parser.InlineCode && strings.Contains(strings.ReplaceAll(in.Text, `\\`, ""), `\|`)
	}) {
		*pipe = true
	}
	if anyInline(inlines, func(in *parser.Inline) bool {
		if in.Kind != parser.InlineEmph && in.Kind != parser.InlineStrong {
			return false
		}
		return anyInline(in.Content, func(inner *parser.Inline) bool {
			return inner.Kind == parser.InlineEmph || inner.Kind == parser.InlineStrong
		})
	}) {
		*nest = true
	}
	if stuckEmph(inlines, false, 0, false, 0, 0, false) {
		*beside = true
	}
	if stuckEmph(inlines, false, 0, false, 0, 0, true) {
		*struck = true
	}
}

func anyInline(inlines []parser.Inline, pred func(*parser.Inline) bool) bool {
	for i := range inlines {
		in := &inlines[i]
		if pred(in) {
			return true
		}
		switch in.Kind {
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			if anyInline(in.Content, pred) {
				return true
			}
		}
	}
	return false
}

func inlineEdge(in *parser.Inline, last, tildes bool) (rune, bool) {
	within := func(content []parser.Inline) (rune, bool) {
		if len(content) == 0 {
			return 0, false
		}
		if last {
			return inlineEdge(&content[len(content)-1], last, tildes)
		}
		return inlineEdge(&content[0], last, tildes)
	}
	switch in.Kind {
	case parser.InlineText:
		if in.Text == "" {
			return 0, false
		}
		if last {
			r, _ := utf8.DecodeLastRuneInString(in.Text)
			return r, true
		}
		r, _ := utf8.DecodeRuneInString(in.Text)
		return r, true
	case parser.InlineEmph, parser.InlineStrong:
		if !tildes {
			return within(in.Content)
		}
		return '*', true
	case parser.InlineStrike:
		if tildes {
			return within(in.Content)
		}
		return '*', true
	case parser.InlineSoftBreak:
		return '\n', true
	case parser.InlineHardBreak:
		if last {
			return '\n', true
		}
		return '*', true
	default:
		return '*', true
	}
}

func stuckEmph(inlines []parser.Inline, hasBefore bool, before rune, hasAfter bool, after rune, inside rune, tildes bool) bool {
	for i := range inlines {
		in := &inlines[i]
		isStruck := in.Kind == parser.InlineStrike
		var bHas, aHas bool
		var bCh, aCh rune
		if i > 0 {
			bCh, bHas = inlineEdge(&inlines[i-1], true, isStruck)
		} else if inside != 0 && (inside == '~') != isStruck {
			bCh, bHas = inside, true
		} else {
			bCh, bHas = before, hasBefore
		}
		if i+1 < len(inlines) {
			aCh, aHas = inlineEdge(&inlines[i+1], false, isStruck)
		} else if inside != 0 && (inside == '~') != isStruck {
			aCh, aHas = inside, true
		} else {
			aCh, aHas = after, hasAfter
		}

		switch in.Kind {
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike:
			mark := '*'
			if isStruck {
				mark = '~'
			}
			if isStruck == tildes {
				firstCh, firstHas := inlineEdge(in, false, isStruck)
				lastCh, lastHas := inlineEdge(in, true, isStruck)
				openOK, _ := flanking('*', bHas, bCh, firstHas, firstCh)
				_, closeOK := flanking('*', lastHas, lastCh, aHas, aCh)
				if !openOK || !closeOK {
					return true
				}
			}
			if stuckEmph(in.Content, bHas, bCh, aHas, aCh, mark, tildes) {
				return true
			}
		case parser.InlineLink, parser.InlineDirective:
			if stuckEmph(in.Content, true, '[', true, ']', 0, tildes) {
				return true
			}
		}
	}
	return false
}

type writeMarks uint8

const (
	marksAsterisks writeMarks = iota
	marksInTurnAsterisk
	marksInTurnUnderscore
)

type writePlace struct {
	bracketed bool
	cell      bool
	heading   bool
	marks     writeMarks
}

type writeEnds uint8

const (
	endsLine writeEnds = iota
	endsMarks
	endsBrackets
)

func marksFor(inlines []parser.Inline) writeMarks {
	if !emphMeets(inlines, false) {
		return marksAsterisks
	}
	para := parser.Block{Kind: parser.BlockParagraph, Content: inlines}
	candidates := []writeMarks{marksAsterisks, marksInTurnAsterisk, marksInTurnUnderscore}
	for _, m := range candidates {
		place := writePlace{marks: m}
		var b strings.Builder
		var held []int
		writeRun(&b, inlines, place, endsLine, &held)
		lines := guardedLines(b.String(), held)
		if readsAs(strings.Join(lines, "\n"), []parser.Block{para}) {
			return m
		}
	}
	return marksAsterisks
}

func emphMeets(inlines []parser.Inline, within bool) bool {
	isEmph := func(k parser.InlineKind) bool {
		return k == parser.InlineEmph || k == parser.InlineStrong
	}
	for i := range inlines {
		if i+1 < len(inlines) && isEmph(inlines[i].Kind) && isEmph(inlines[i+1].Kind) {
			return true
		}
		in := &inlines[i]
		switch in.Kind {
		case parser.InlineEmph, parser.InlineStrong:
			if within || emphMeets(in.Content, true) {
				return true
			}
		case parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			if emphMeets(in.Content, within) {
				return true
			}
		}
	}
	return false
}

type listMark struct {
	mark byte
	wide bool
}

func listMarks(blocks []parser.Block, before byte) []listMark {
	out := make([]listMark, len(blocks))
	for i := range blocks {
		b := &blocks[i]
		if b.Kind != parser.BlockList {
			before = 0
			out[i] = listMark{mark: '-'}
			continue
		}
		var m byte
		switch {
		case !b.HasStart && before == '-':
			m = '*'
		case !b.HasStart:
			m = '-'
		case b.HasStart && before == '.':
			m = ')'
		default:
			m = '.'
		}
		before = m
		wide := false
		if i+1 < len(blocks) && blocks[i+1].Kind == parser.BlockHTML {
			t := blocks[i+1].Text
			if len(t) > 0 && (t[0] == ' ' || t[0] == '\t') {
				wide = true
			}
		}
		out[i] = listMark{mark: m, wide: wide}
	}
	return out
}

func blocksOf(blocks []parser.Block, joins bool) []string {
	return blocksAfter(blocks, joins, 0)
}

func blocksAfter(blocks []parser.Block, joins bool, bullet byte) []string {
	var lines []string
	marks := listMarks(blocks, bullet)
	for i := range blocks {
		if i > 0 {
			lines = append(lines, "")
		}
		writeBlockLines(&blocks[i], joins, marks[i], &lines)
	}
	return lines
}

func writeBlockLines(blk *parser.Block, joins bool, mark listMark, lines *[]string) {
	switch blk.Kind {
	case parser.BlockHeading:
		place := writePlace{heading: true, marks: marksFor(blk.Content)}
		var b strings.Builder
		var held []int
		writeRun(&b, blk.Content, place, endsLine, &held)
		text := b.String()
		attrs := formatAttrs(blk.Attrs)
		gap := ""
		if attrs != "" && len(blk.Content) > 0 {
			gap = " "
		}
		if strings.Contains(text, "\n") && blk.Level <= 2 {
			full := text + gap + attrs
			for line := range strings.SplitSeq(full, "\n") {
				*lines = append(*lines, guardedLine(line))
			}
			if blk.Level == 1 {
				*lines = append(*lines, "===")
			} else {
				*lines = append(*lines, "---")
			}
		} else {
			if strings.HasSuffix(text, "#") {
				text = text[:len(text)-1] + `\#`
			}
			hashes := strings.Repeat("#", int(blk.Level))
			*lines = append(*lines, hashes+" "+text+gap+attrs)
		}
	case parser.BlockParagraph:
		place := writePlace{marks: marksFor(blk.Content)}
		var b strings.Builder
		var held []int
		writeRun(&b, blk.Content, place, endsLine, &held)
		text := b.String()
		if len(blk.Content) > 0 && blk.Content[0].Kind == parser.InlineText &&
			strings.HasPrefix(text, "[") && strings.Contains(text, "]:") {
			text = `\` + text
			for i := range held {
				held[i]++
			}
		}
		*lines = append(*lines, guardedLines(text, held)...)
	case parser.BlockCode:
		var fenceChar byte = '`'
		gap := ""
		if strings.Contains(blk.Info, "`") {
			fenceChar = '~'
			gap = " "
		}
		longest := 0
		for line := range strings.SplitSeq(blk.Text, "\n") {
			trimmedRight := strings.TrimRight(line, " \t")
			rest := strings.TrimLeft(trimmedRight, " \t")
			before := trimmedRight[:len(trimmedRight)-len(rest)]
			near := len(before) < 4 || strings.Contains(before, "\t")
			if near && len(rest) > 0 && allByte(rest, fenceChar) {
				if len(rest) > longest {
					longest = len(rest)
				}
			}
		}
		fenceLen := max(3, longest+1)
		fence := strings.Repeat(string(fenceChar), fenceLen)
		*lines = append(*lines, fence+gap+escapeInfoString(blk.Info))
		if blk.Text != "" {
			for line := range strings.SplitSeq(blk.Text, "\n") {
				if strings.HasPrefix(strings.TrimLeft(line, `\`), "%PMD:") {
					*lines = append(*lines, `\`+line)
				} else {
					*lines = append(*lines, line)
				}
			}
		}
		*lines = append(*lines, fence)
	case parser.BlockQuote:
		inner := blocksOf(blk.Children, false)
		if len(inner) == 0 {
			*lines = append(*lines, ">")
			return
		}
		for _, line := range inner {
			if line == "" {
				*lines = append(*lines, ">")
			} else {
				*lines = append(*lines, "> "+line)
			}
		}
	case parser.BlockList:
		writeList(blk.HasStart, blk.Start, blk.Items, blk.Ticked, mark, lines)
	case parser.BlockTable:
		for _, row := range blk.Head {
			*lines = append(*lines, formatRowLine(row, joins))
		}
		parts := make([]string, len(blk.Align))
		for i, a := range blk.Align {
			switch a {
			case parser.AlignLeft:
				parts[i] = ":--"
			case parser.AlignCenter:
				parts[i] = ":-:"
			case parser.AlignRight:
				parts[i] = "--:"
			default:
				parts[i] = "---"
			}
		}
		*lines = append(*lines, "|"+strings.Join(parts, "|")+"|")
		for _, row := range blk.Rows {
			*lines = append(*lines, formatRowLine(row, joins))
		}
	case parser.BlockRule:
		*lines = append(*lines, "---")
	case parser.BlockHTML:
		for line := range strings.SplitSeq(blk.Text, "\n") {
			*lines = append(*lines, line)
		}
	case parser.BlockDirective:
		colons := ":::"
		if len(blk.Children) == 0 {
			colons = "::"
		}
		head := colons + " " + blk.Name
		if attrs := formatAttrs(blk.Attrs); attrs != "" {
			head += " " + attrs
		}
		*lines = append(*lines, head)
		if len(blk.Children) > 0 {
			*lines = append(*lines, blocksOf(blk.Children, blk.Name == "table")...)
			*lines = append(*lines, ":::")
		}
	}
}

func writeList(hasStart bool, start uint64, items [][]parser.Block, ticked []*bool, lm listMark, lines *[]string) {
	isSpacedHTML := func(b *parser.Block) bool {
		return b.Kind == parser.BlockHTML && len(b.Text) > 0 && (b.Text[0] == ' ' || b.Text[0] == '\t')
	}
	isAlone := func(item []parser.Block) bool {
		if len(item) == 0 {
			return true
		}
		return isSpacedHTML(&item[0])
	}
	isUnder := func(b *parser.Block) bool {
		if b.Kind != parser.BlockList {
			return false
		}
		if b.HasStart && b.Start != 1 {
			return false
		}
		return len(b.Items) > 0 && !isAlone(b.Items[0])
	}
	isShort := func(item []parser.Block) bool {
		switch len(item) {
		case 0:
			return true
		case 1:
			return item[0].Kind == parser.BlockParagraph
		case 2:
			return item[0].Kind == parser.BlockParagraph && isUnder(&item[1])
		default:
			return false
		}
	}
	tight := true
	for _, item := range items {
		if !isShort(item) {
			tight = false
			break
		}
	}

	for idx, item := range items {
		if idx > 0 && !tight {
			*lines = append(*lines, "")
		}
		var marker string
		if hasStart {
			marker = fmt.Sprintf("%d%c ", start+uint64(idx), lm.mark)
		} else {
			marker = string(lm.mark) + " "
		}
		if lm.wide && len(marker) < 4 {
			marker += strings.Repeat(" ", 4-len(marker))
		}
		var inner []string
		if tight {
			for i := range item {
				inner = append(inner, blocksOf(item[i:i+1], false)...)
			}
		} else {
			var bullet byte
			if !hasStart {
				bullet = lm.mark
			}
			inner = blocksAfter(item, false, bullet)
		}
		checked, hasBox := parser.TickedAt(ticked, idx)
		box := ""
		if hasBox {
			if checked {
				box = "[x]"
			} else {
				box = "[ ]"
			}
		}
		under := isAlone(item) || (hasBox && (len(item) == 0 || item[0].Kind != parser.BlockParagraph))
		if under {
			head := strings.TrimRight(marker+box, " ")
			*lines = append(*lines, head)
		}
		indent := strings.Repeat(" ", len(marker))
		for at, line := range inner {
			switch {
			case at == 0 && !under && lm.mark == '-' && line == "---":
				*lines = append(*lines, marker+"***")
			case at == 0 && !under && hasBox:
				*lines = append(*lines, marker+box+" "+line)
			case at == 0 && !under && !hasBox && startsAsBox(line):
				*lines = append(*lines, marker+`\`+line)
			case at == 0 && !under:
				*lines = append(*lines, marker+line)
			case line == "":
				*lines = append(*lines, "")
			default:
				*lines = append(*lines, indent+line)
			}
		}
	}
}

func startsAsBox(line string) bool {
	if len(line) < 3 || line[0] != '[' || line[2] != ']' {
		return false
	}
	switch line[1] {
	case ' ', '\t', 'x', 'X':
	default:
		return false
	}
	return len(line) == 3 || line[3] == ' ' || line[3] == '\t'
}

func formatRowLine(row parser.TableRow, joins bool) string {
	var b strings.Builder
	b.WriteByte('|')
	for _, cell := range row.Cells {
		var text string
		switch cell.Join {
		case parser.JoinBefore:
			text = "<"
		case parser.JoinAbove:
			text = "^"
		default:
			place := writePlace{cell: true, marks: marksFor(cell.Content)}
			var cb strings.Builder
			var held []int
			writeRun(&cb, cell.Content, place, endsLine, &held)
			text = cb.String()
			if joins && (text == "<" || text == "^") {
				text = `\` + text
			}
		}
		b.WriteByte(' ')
		b.WriteString(text)
		b.WriteString(" |")
	}
	if attrs := formatAttrs(row.Attrs); attrs != "" {
		b.WriteByte(' ')
		b.WriteString(attrs)
	}
	return b.String()
}

func writeRun(out *strings.Builder, inlines []parser.Inline, place writePlace, ends writeEnds, held *[]int) {
	inside := place
	inside.bracketed = true
	isBreak := func(k parser.InlineKind) bool {
		return k == parser.InlineSoftBreak || k == parser.InlineHardBreak
	}
	beside := func(idx int) writeEnds {
		if idx < 0 || idx >= len(inlines) {
			return ends
		}
		if isBreak(inlines[idx].Kind) {
			return endsLine
		}
		return endsBrackets
	}

	var hasBefore bool
	var beforeUnderscore bool
	for i := range inlines {
		in := &inlines[i]
		touched := hasBefore
		touchedUnderscore := beforeUnderscore
		hasBefore = false

		switch in.Kind {
		case parser.InlineText:
			linkNext := i+1 < len(inlines) && inlines[i+1].Kind == parser.InlineLink
			writeEscaped(out, in.Text, place, linkNext, beside(i-1), beside(i+1))
		case parser.InlineStrike:
			out.WriteString("~~")
			writeRun(out, in.Content, place, endsMarks, held)
			out.WriteString("~~")
		case parser.InlineEmph, parser.InlineStrong:
			var underscores bool
			switch {
			case place.marks == marksAsterisks:
				underscores = false
			case touched:
				underscores = !touchedUnderscore
			default:
				underscores = place.marks == marksInTurnUnderscore
			}
			var mark string
			switch {
			case !underscores && in.Kind == parser.InlineEmph:
				mark = "*"
			case !underscores:
				mark = "**"
			case in.Kind == parser.InlineEmph:
				mark = "_"
			default:
				mark = "__"
			}
			within := place
			if place.marks != marksAsterisks {
				if underscores {
					within.marks = marksInTurnAsterisk
				} else {
					within.marks = marksInTurnUnderscore
				}
			}
			out.WriteString(mark)
			writeRun(out, in.Content, within, endsMarks, held)
			out.WriteString(mark)
			hasBefore = true
			beforeUnderscore = underscores
		case parser.InlineCode:
			if place.cell {
				writeCodeSpan(out, strings.ReplaceAll(in.Text, "|", `\|`))
			} else {
				writeCodeSpan(out, in.Text)
			}
		case parser.InlineHTML:
			base := out.Len()
			for j := range len(in.Text) {
				if in.Text[j] == '\n' {
					*held = append(*held, base+j+1)
				}
			}
			out.WriteString(in.Text)
		case parser.InlineLink:
			if addr, ok := pointedAutolink(in.Target, in.Title, in.Content); ok {
				out.WriteByte('<')
				out.WriteString(addr)
				out.WriteByte('>')
				continue
			}
			out.WriteByte('[')
			writeRun(out, in.Content, inside, endsBrackets, held)
			out.WriteString("](")
			writeDestination(out, in.Target, in.Title, place)
			out.WriteByte(')')
		case parser.InlineImage:
			out.WriteString("![")
			writeEscaped(out, in.Alt, inside, false, endsBrackets, endsBrackets)
			out.WriteString("](")
			writeDestination(out, in.Target, in.Title, place)
			out.WriteByte(')')
		case parser.InlineDirective:
			out.WriteByte(':')
			out.WriteString(in.Name)
			if len(in.Content) > 0 {
				out.WriteByte('[')
				writeRun(out, in.Content, inside, endsBrackets, held)
				out.WriteByte(']')
			}
			attrs := formatAttrs(in.Attrs)
			if attrs == "" && len(in.Content) == 0 {
				out.WriteString("{}")
			} else {
				out.WriteString(attrs)
			}
		case parser.InlineSoftBreak:
			out.WriteByte('\n')
		case parser.InlineHardBreak:
			out.WriteString("\\\n")
		}
	}
}

func writeEscaped(out *strings.Builder, text string, place writePlace, linkNext bool, leftEnd, rightEnd writeEnds) {
	lost := func(ch rune, end writeEnds) bool {
		switch end {
		case endsLine:
			return ch == ' ' || ch == '\t'
		case endsMarks:
			return unicode.IsSpace(ch)
		default:
			return false
		}
	}
	hasInWord := false
	inWord := false

	for at, ch := range text {
		rest := text[at+utf8.RuneLen(ch):]
		if ch == '\n' || ch == '\r' || (at == 0 && lost(ch, leftEnd)) || (rest == "" && lost(ch, rightEnd)) {
			fmt.Fprintf(out, "&#%d;", ch)
			hasInWord = false
			continue
		}
		if ch != '_' {
			hasInWord = false
		}
		escape := false
		switch ch {
		case '\\', '`', '*', '~':
			escape = true
		case '_':
			if !hasInWord {
				bHas := false
				var bCh rune
				if at > 0 {
					bCh, _ = utf8.DecodeLastRuneInString(text[:at])
					bHas = true
				}
				trimmed := strings.TrimLeft(rest, "_")
				aHas := false
				var aCh rune
				if trimmed != "" {
					aCh, _ = utf8.DecodeRuneInString(trimmed)
					aHas = true
				}
				openOK, closeOK := flanking('_', bHas, bCh, aHas, aCh)
				inWord = bHas && aHas && !openOK && !closeOK
				hasInWord = true
			}
			escape = !inWord
		case '[':
			escape = place.bracketed
		case ']':
			escape = place.bracketed || strings.HasPrefix(rest, "(")
		case '|':
			escape = place.cell
		case '<':
			if rest != "" {
				next := rest[0]
				if isASCIIAlphaByte(next) || next == '/' || next == '!' || next == '?' {
					escape = true
				} else {
					run := rest
					if idx := strings.IndexAny(rest, " \n<"); idx >= 0 {
						run = rest[:idx]
					}
					if addr, _, ok := strings.Cut(run, ">"); ok && strings.ContainsAny(addr, ":@") {
						escape = true
					}
				}
			}
		case '{':
			escape = place.heading
		case '&':
			escape = namesACharacter(rest)
		case '!':
			escape = rest == "" && linkNext
		case ':':
			n := directiveNameLen(rest)
			if n > 0 {
				after := rest[n:]
				if strings.HasPrefix(after, "[") || strings.HasPrefix(after, "{") || (after == "" && linkNext) {
					escape = true
				}
			}
		}
		if escape {
			out.WriteByte('\\')
		}
		out.WriteRune(ch)
	}
}

func escapeInfoString(info string) string {
	var out strings.Builder
	out.Grow(len(info))
	for at, ch := range info {
		rest := info[at+utf8.RuneLen(ch):]
		isEnd := at == 0 || rest == ""
		if ch == '\n' || ch == '\r' || (isEnd && (ch == ' ' || ch == '\t')) {
			fmt.Fprintf(&out, "&#%d;", ch)
			continue
		}
		escape := false
		if ch == '\\' && rest != "" && isASCIIPunctByte(rest[0]) {
			escape = true
		} else if ch == '&' && namesACharacter(rest) {
			escape = true
		}
		if escape {
			out.WriteByte('\\')
		}
		out.WriteRune(ch)
	}
	return out.String()
}

func namesACharacter(rest string) bool {
	if trimmed, ok := strings.CutPrefix(rest, "#"); ok {
		rest = trimmed
	}
	n := 0
	for n < len(rest) && isASCIIAlnumByte(rest[n]) {
		n++
	}
	return n > 0 && n < len(rest) && rest[n] == ';'
}

func directiveNameLen(text string) int {
	if text == "" || text[0] < 'a' || text[0] > 'z' {
		return 0
	}
	n := 0
	for n < len(text) {
		b := text[n]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' {
			n++
		} else {
			break
		}
	}
	return n
}

func guardedLines(text string, held []int) []string {
	isHTMLStart := func(line string) bool {
		rest, ok := strings.CutPrefix(line, "<")
		if !ok || rest == "" {
			return false
		}
		if rest[0] == '!' || rest[0] == '?' || rest[0] == '/' {
			return true
		}
		n := 0
		for n < len(rest) && (isASCIIAlnumByte(rest[n]) || rest[n] == '-') {
			n++
		}
		if n == 0 {
			return false
		}
		if n == len(rest) {
			return true
		}
		next := rest[n]
		return next == ' ' || next == '\t' || next == '>' || next == '/'
	}

	rawLines := strings.Split(text, "\n")
	out := make([]string, len(rawLines))
	start := 0
	for i, line := range rawLines {
		at := start
		start += len(line) + 1
		if _, found := slices.BinarySearch(held, at); found {
			out[i] = line
		} else if at > 0 && isHTMLStart(line) {
			out[i] = "    " + line
		} else {
			out[i] = guardedLine(line)
		}
	}
	return out
}

func guardedLine(line string) string {
	hashes := 0
	for hashes < len(line) && line[hashes] == '#' {
		hashes++
	}
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}

	var firstMark byte
	markCount := 0
	rule := true
	for i := range len(line) {
		b := line[i]
		if b == ' ' || b == '\t' {
			continue
		}
		if firstMark == 0 {
			if b == '-' || b == '*' || b == '_' {
				firstMark = b
				markCount = 1
			} else {
				rule = false
				break
			}
		} else if b == firstMark {
			markCount++
		} else {
			rule = false
			break
		}
	}
	rule = rule && firstMark != 0 && markCount >= 3
	if len(line) > 0 && (allByte(line, '-') || allByte(line, '=')) {
		rule = true
	}

	numbered := false
	if digits >= 1 && digits <= 9 && digits < len(line) {
		d := line[digits]
		if d == '.' || d == ')' {
			if digits+1 == len(line) || line[digits+1] == ' ' || line[digits+1] == '\t' {
				numbered = true
			}
		}
	}

	afterHashes := line[hashes:]
	first := (hashes >= 1 && hashes <= 6 && (afterHashes == "" || afterHashes[0] == ' ' || afterHashes[0] == '\t')) ||
		strings.HasPrefix(line, ">") ||
		strings.HasPrefix(line, "|") ||
		strings.HasPrefix(line, "+ ") ||
		strings.HasPrefix(line, "- ") ||
		strings.HasPrefix(line, "+\t") ||
		strings.HasPrefix(line, "-\t") ||
		line == "+" ||
		line == "-" ||
		rule ||
		strings.HasPrefix(line, "~~~") ||
		strings.HasPrefix(line, "::") ||
		strings.HasPrefix(line, "%PMD:")

	delimits := false
	if strings.ContainsRune(line, '|') {
		delimits = true
		for i := range len(line) {
			switch line[i] {
			case '|', '-', ':', ' ', '\t':
			default:
				delimits = false
			}
		}
	}

	switch {
	case first:
		return `\` + line
	case numbered:
		return line[:digits] + `\` + line[digits:]
	case delimits:
		blanks := 0
		for blanks < len(line) && (line[blanks] == ' ' || line[blanks] == '\t') {
			blanks++
		}
		return line[:blanks] + `\` + line[blanks:]
	default:
		return line
	}
}

func writeCodeSpan(out *strings.Builder, text string) {
	longest, run := 0, 0
	for i := range len(text) {
		if text[i] == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	ticks := strings.Repeat("`", longest+1)
	nonSpace := false
	for i := range len(text) {
		if text[i] != ' ' {
			nonSpace = true
			break
		}
	}
	spaced := strings.HasPrefix(text, " ") && strings.HasSuffix(text, " ") && nonSpace
	pad := ""
	if spaced || strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		pad = " "
	}
	out.WriteString(ticks)
	out.WriteString(pad)
	out.WriteString(text)
	out.WriteString(pad)
	out.WriteString(ticks)
}

func pointedAutolink(target, title string, content []parser.Inline) (string, bool) {
	if len(content) != 1 || content[0].Kind != parser.InlineText || title != "" {
		return "", false
	}
	text := content[0].Text
	if text == target {
		scheme, rest, ok := strings.Cut(target, ":")
		if !ok || len(scheme) < 2 || len(scheme) > 32 || !isASCIIAlphaByte(scheme[0]) {
			return "", false
		}
		for i := range len(scheme) {
			b := scheme[i]
			if !isASCIIAlnumByte(b) && b != '+' && b != '.' && b != '-' {
				return "", false
			}
		}
		for i := range len(rest) {
			b := rest[i]
			if b <= 0x20 || b >= 0x7f || b == '<' || b == '>' || b == '\\' || b == '&' || b == '|' || b == '`' {
				return "", false
			}
		}
		return target, true
	}
	addr, ok := strings.CutPrefix(target, "mailto:")
	if !ok || addr != text {
		return "", false
	}
	name, host, ok := strings.Cut(addr, "@")
	if !ok || name == "" {
		return "", false
	}
	for i := range len(name) {
		b := name[i]
		if !isASCIIAlnumByte(b) && b != '.' && b != '_' && b != '+' && b != '-' {
			return "", false
		}
	}
	for part := range strings.SplitSeq(host, ".") {
		if len(part) < 1 || len(part) > 63 || !isASCIIAlnumByte(part[0]) || !isASCIIAlnumByte(part[len(part)-1]) {
			return "", false
		}
		for i := range len(part) {
			b := part[i]
			if !isASCIIAlnumByte(b) && b != '-' {
				return "", false
			}
		}
	}
	return addr, true
}

func writeDestination(out *strings.Builder, target, title string, place writePlace) {
	angled := strings.ContainsAny(target, " \t") || (target == "" && title != "")
	if angled {
		out.WriteByte('<')
	}
	for at, ch := range target {
		escape := false
		switch ch {
		case '\\':
			escape = true
		case '(', ')':
			escape = !angled
		case '<':
			escape = angled || at == 0
		case '>':
			escape = angled
		case '|':
			escape = place.cell
		case '&':
			escape = namesACharacter(target[at+1:])
		}
		if escape {
			out.WriteByte('\\')
		}
		out.WriteRune(ch)
	}
	if angled {
		out.WriteByte('>')
	}
	if title == "" {
		return
	}
	out.WriteString(` "`)
	for at, ch := range title {
		switch {
		case ch == '\n':
			out.WriteString("&#10;")
		case ch == '"' || ch == '\\' || ch == '`':
			out.WriteByte('\\')
			out.WriteRune(ch)
		case ch == '|' && place.cell:
			out.WriteString(`\|`)
		case ch == '&' && namesACharacter(title[at+1:]):
			out.WriteString(`\&`)
		default:
			out.WriteRune(ch)
		}
	}
	out.WriteByte('"')
}

func formatAttrs(attrs parser.Attrs) string {
	var parts []string
	if attrs.HasID {
		parts = append(parts, "#"+attrs.ID)
	}
	for _, cls := range attrs.Classes {
		parts = append(parts, "."+cls)
	}
	for _, p := range attrs.Pairs {
		bare := p.Value != "" && !strings.ContainsAny(p.Value, ` "{}\`)
		if bare {
			parts = append(parts, p.Key+"="+p.Value)
		} else {
			q := strings.ReplaceAll(p.Value, `\`, `\\`)
			q = strings.ReplaceAll(q, `"`, `\"`)
			parts = append(parts, fmt.Sprintf(`%s="%s"`, p.Key, q))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "{" + strings.Join(parts, " ") + "}"
}

func allByte(s string, b byte) bool {
	for i := range len(s) {
		if s[i] != b {
			return false
		}
	}
	return len(s) > 0
}

func isASCIIPunctByte(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') ||
		(b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

// AST equality & cloning helpers.

func blocksEqual(a, b []parser.Block) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !blockEqual(&a[i], &b[i]) {
			return false
		}
	}
	return true
}

func blockEqual(a, b *parser.Block) bool {
	if a.Line != b.Line || a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case parser.BlockHeading:
		return a.Level == b.Level && attrsEqual(a.Attrs, b.Attrs) && inlinesEqual(a.Content, b.Content)
	case parser.BlockParagraph:
		return inlinesEqual(a.Content, b.Content)
	case parser.BlockCode:
		return a.Info == b.Info && a.Text == b.Text && a.Open == b.Open
	case parser.BlockQuote:
		return blocksEqual(a.Children, b.Children)
	case parser.BlockList:
		if a.HasStart != b.HasStart || (a.HasStart && a.Start != b.Start) {
			return false
		}
		if len(a.Items) != len(b.Items) || !tickedEqual(a.Ticked, b.Ticked) {
			return false
		}
		for i := range a.Items {
			if !blocksEqual(a.Items[i], b.Items[i]) {
				return false
			}
		}
		return true
	case parser.BlockTable:
		if a.Bare != b.Bare || !slices.Equal(a.Align, b.Align) {
			return false
		}
		return rowsEqual(a.Head, b.Head) && rowsEqual(a.Rows, b.Rows)
	case parser.BlockRule:
		return true
	case parser.BlockHTML:
		return a.Text == b.Text
	case parser.BlockDirective:
		return a.Name == b.Name && attrsEqual(a.Attrs, b.Attrs) && blocksEqual(a.Children, b.Children)
	default:
		return false
	}
}

func tickedEqual(a, b []*bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if (a[i] == nil) != (b[i] == nil) {
			return false
		}
		if a[i] != nil && *a[i] != *b[i] {
			return false
		}
	}
	return true
}

func rowsEqual(a, b []parser.TableRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ra, rb := &a[i], &b[i]
		if ra.Line != rb.Line || ra.Bare != rb.Bare || !attrsEqual(ra.Attrs, rb.Attrs) {
			return false
		}
		if (ra.Written == nil) != (rb.Written == nil) {
			return false
		}
		if ra.Written != nil && *ra.Written != *rb.Written {
			return false
		}
		if len(ra.Cells) != len(rb.Cells) {
			return false
		}
		for j := range ra.Cells {
			ca, cb := &ra.Cells[j], &rb.Cells[j]
			if ca.Plain != cb.Plain || ca.Join != cb.Join || !inlinesEqual(ca.Content, cb.Content) {
				return false
			}
		}
	}
	return true
}

func attrsEqual(a, b parser.Attrs) bool {
	if a.HasID != b.HasID || (a.HasID && a.ID != b.ID) {
		return false
	}
	return slices.Equal(a.Classes, b.Classes) && slices.Equal(a.Pairs, b.Pairs)
}

func inlinesEqual(a, b []parser.Inline) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ia, ib := &a[i], &b[i]
		if ia.Kind != ib.Kind {
			return false
		}
		switch ia.Kind {
		case parser.InlineText, parser.InlineCode, parser.InlineHTML:
			if ia.Text != ib.Text {
				return false
			}
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike:
			if !inlinesEqual(ia.Content, ib.Content) {
				return false
			}
		case parser.InlineLink:
			if ia.Target != ib.Target || ia.Title != ib.Title || !inlinesEqual(ia.Content, ib.Content) {
				return false
			}
		case parser.InlineImage:
			if ia.Target != ib.Target || ia.Title != ib.Title || ia.Alt != ib.Alt {
				return false
			}
		case parser.InlineDirective:
			if ia.Name != ib.Name || !attrsEqual(ia.Attrs, ib.Attrs) || !inlinesEqual(ia.Content, ib.Content) {
				return false
			}
		}
	}
	return true
}

func cloneBlocks(blocks []parser.Block) []parser.Block {
	if blocks == nil {
		return nil
	}
	out := make([]parser.Block, len(blocks))
	for i := range blocks {
		out[i] = cloneBlock(blocks[i])
	}
	return out
}

func cloneBlock(b parser.Block) parser.Block {
	b.Attrs = cloneAttrs(b.Attrs)
	b.Content = cloneInlines(b.Content)
	b.Children = cloneBlocks(b.Children)
	if b.Items != nil {
		items := make([][]parser.Block, len(b.Items))
		for i, item := range b.Items {
			items[i] = cloneBlocks(item)
		}
		b.Items = items
	}
	b.Ticked = cloneTicked(b.Ticked)
	b.Align = slices.Clone(b.Align)
	b.Head = cloneRows(b.Head)
	b.Rows = cloneRows(b.Rows)
	return b
}

func cloneRows(rows []parser.TableRow) []parser.TableRow {
	if rows == nil {
		return nil
	}
	out := make([]parser.TableRow, len(rows))
	for i, r := range rows {
		r.Attrs = cloneAttrs(r.Attrs)
		if r.Written != nil {
			w := *r.Written
			r.Written = &w
		}
		cells := make([]parser.Cell, len(r.Cells))
		for j, c := range r.Cells {
			c.Content = cloneInlines(c.Content)
			cells[j] = c
		}
		r.Cells = cells
		out[i] = r
	}
	return out
}

func cloneTicked(ticked []*bool) []*bool {
	if ticked == nil {
		return nil
	}
	out := make([]*bool, len(ticked))
	for i, p := range ticked {
		if p != nil {
			v := *p
			out[i] = &v
		}
	}
	return out
}

func cloneAttrs(a parser.Attrs) parser.Attrs {
	a.Classes = slices.Clone(a.Classes)
	a.Pairs = slices.Clone(a.Pairs)
	return a
}

func cloneInlines(inlines []parser.Inline) []parser.Inline {
	if inlines == nil {
		return nil
	}
	out := make([]parser.Inline, len(inlines))
	for i := range inlines {
		out[i] = cloneInline(inlines[i])
	}
	return out
}

func cloneInline(in parser.Inline) parser.Inline {
	in.Attrs = cloneAttrs(in.Attrs)
	in.Content = cloneInlines(in.Content)
	return in
}
