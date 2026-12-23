package parser

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/internal/mdlex"
	"github.com/zchee/pmd-go/internal/ucd16"
)

// maxBlockDepth caps nesting of quotes, list items, and directives.
const maxBlockDepth = 32

type srcLine struct {
	no   int
	text string
}

// lineRest tracks the remainder of a line after stripping container markers.
type lineRest struct {
	pad  int // leftover spaces from a partially consumed tab
	col  int // column offset of text[0] (tabs stop at multiples of 4)
	text string
}

func (r lineRest) indent() (int, lineRest) {
	col := r.col
	bytes := 0
	for bytes < len(r.text) {
		switch r.text[bytes] {
		case ' ':
			col++
		case '\t':
			col += 4 - col%4
		default:
			return r.pad + col - r.col, lineRest{pad: 0, col: col, text: r.text[bytes:]}
		}
		bytes++
	}
	return r.pad + col - r.col, lineRest{pad: 0, col: col, text: r.text[bytes:]}
}

func (r lineRest) skip(columns int) lineRest {
	taken := min(r.pad, columns)
	r.pad -= taken
	columns -= taken
	for columns > 0 && len(r.text) > 0 {
		var width int
		switch r.text[0] {
		case ' ':
			width = 1
		case '\t':
			width = 4 - r.col%4
		default:
			return r
		}
		r.text = r.text[1:]
		r.col += width
		r.pad = max(width-columns, 0)
		columns = max(columns-width, 0)
	}
	return r
}

func (r lineRest) after(bytes int) lineRest {
	return lineRest{pad: 0, col: r.col + bytes, text: r.text[bytes:]}
}

type startKind uint8

const (
	startParagraph startKind = iota
	startFence
	startContainer
	startLeaf
	startHeading
	startRule
	startHTML
	startQuote
	startItem
)

type lineStart struct {
	kind    startKind
	fenceCh byte
	fenceN  int
	info    string
	colons  int
	name    string
	attrs   Attrs
	level   uint8
	text    string
	htmlEnd htmlEnds
	mark    byte
	hasNum  bool
	num     uint64
	width   int
}

type holdingKind uint8

const (
	holdBody holdingKind = iota
	holdQuote
	holdItem
	holdDirective
)

type holder struct {
	kind     holdingKind
	line     int
	blocks   []Block
	hasList  bool
	listMark byte
	defined  bool
	ticked   *bool
	// Item fields.
	itemMark byte
	hasStart bool
	start    uint64
	itemW    int
	// Directive fields.
	name  string
	attrs Attrs
}

type leafKind uint8

const (
	leafNone leafKind = iota
	leafParagraph
	leafCode
	leafIndented
	leafHTML
	leafTable
)

type leafState struct {
	kind      leafKind
	paraLines []srcLine
	line      int
	fenceCh   byte
	fenceN    int
	indent    int
	info      string
	lines     []string
	ends      htmlEnds
	tableRows []srcLine
}

type blockReader struct {
	open  []holder
	leaf  leafState
	named *definitions // nil during the definitions-only first pass
	found *definitions
	boxed bool
}

// parseBody parses a body or comments section. Because reference links may
// refer to definitions written later in the section, a definitions-only pass
// runs first when the content contains "]:".
func parseBody(content string, firstLine int) ([]Block, []Definition, error) {
	named := &definitions{}
	if strings.Contains(content, "]:") {
		if _, found, err := readBody(content, firstLine, nil); err == nil {
			named = found
		}
	}
	blocks, _, err := readBody(content, firstLine, named)
	if err != nil {
		return nil, nil, err
	}
	return blocks, named.intoList(), nil
}

func readBody(content string, firstLine int, named *definitions) ([]Block, *definitions, error) {
	r := &blockReader{
		open: []holder{
			{kind: holdBody, line: firstLine},
		},
		named: named,
		found: &definitions{},
	}
	if len(content) > 0 {
		i := 0
		for text := range strings.SplitSeq(content, "\n") {
			if err := r.line(srcLine{no: firstLine + i, text: text}); err != nil {
				return nil, nil, err
			}
			i++
		}
	}
	if err := r.closeTo(1); err != nil {
		return nil, nil, err
	}
	r.closeLeaf()
	return r.open[0].blocks, r.found, nil
}

func (r *blockReader) line(ln srcLine) error {
	rest := lineRest{text: ln.text}
	held := 1
	for held < len(r.open) {
		switch r.open[held].kind {
		case holdQuote:
			after, ok := stripQuote(rest)
			if !ok {
				goto doneHeld
			}
			rest = after
		case holdItem:
			blank := isBlankLine(rest.text)
			nothing := held+1 == len(r.open) &&
				len(r.open[held].blocks) == 0 &&
				!r.open[held].defined &&
				r.open[held].ticked == nil &&
				r.leaf.kind == leafNone
			if blank && nothing {
				goto doneHeld
			}
			ind, afterInd := rest.indent()
			if ind >= r.open[held].itemW {
				rest = rest.skip(r.open[held].itemW)
			} else if blank {
				rest = afterInd
			} else {
				goto doneHeld
			}
		}
		held++
	}
doneHeld:
	if held < len(r.open) {
		if r.leaf.kind == leafParagraph {
			if text, ok := lazyContinuation(rest); ok {
				r.leaf.paraLines = append(r.leaf.paraLines, srcLine{no: ln.no, text: text})
				return nil
			}
		}
		if err := r.closeTo(held); err != nil {
			return err
		}
	}

	if r.leaf.kind == leafCode {
		if isFenceCloser(rest, r.leaf.fenceCh, r.leaf.fenceN) {
			lf := r.leaf
			r.leaf = leafState{}
			r.push(Block{
				Line: lf.line,
				Kind: BlockCode,
				Info: ucd16.Unescape(lf.info),
				Text: strings.Join(lf.lines, "\n"),
			})
		} else {
			sl := rest.skip(r.leaf.indent)
			if sl.pad == 0 {
				r.leaf.lines = append(r.leaf.lines, codeLine(sl.text))
			} else {
				r.leaf.lines = append(r.leaf.lines, strings.Repeat(" ", sl.pad)+sl.text)
			}
		}
		return nil
	}

	if r.leaf.kind == leafIndented {
		ind, _ := rest.indent()
		if isBlankLine(rest.text) || ind >= 4 {
			r.leaf.lines = append(r.leaf.lines, indentedLine(rest))
			return nil
		}
		r.closeLeaf()
	}

	if r.leaf.kind == leafHTML {
		spaces, after := rest.indent()
		colons := leadingByteRun(after.text, ':')
		closesDir := spaces < 4 && colons >= 3 && isBlankLine(after.text[colons:])
		inDir := len(r.open) > 0 && r.open[len(r.open)-1].kind == holdDirective
		toBlank := r.leaf.ends == htmlEndsBlankInterrupt || r.leaf.ends == htmlEndsBlankNonInterrupt
		if (!closesDir || !inDir) && (!toBlank || !isBlankLine(rest.text)) {
			r.leaf.lines = append(r.leaf.lines, writtenLine(rest))
			if htmlBlockEnds(r.leaf.ends, rest.text) {
				r.closeLeaf()
			}
			return nil
		}
	}

	if isBlankLine(rest.text) {
		r.closeLeaf()
		return nil
	}

	if r.leaf.kind == leafTable {
		ind, row := rest.indent()
		if ind < 4 && (strings.HasPrefix(row.text, "|") || startOf(row.text, false).kind == startParagraph) {
			r.leaf.tableRows = append(r.leaf.tableRows, srcLine{no: ln.no, text: row.text})
			return nil
		}
		r.closeLeaf()
	}

	emptied := false
	for {
		inPara := emptied || r.leaf.kind == leafParagraph
		spaces, after := rest.indent()
		t := after.text
		if spaces >= 4 {
			if inPara {
				r.addText(srcLine{no: ln.no, text: t})
			} else {
				r.leaf = leafState{
					kind:  leafIndented,
					line:  ln.no,
					lines: []string{indentedLine(rest)},
				}
			}
			return nil
		}
		if inPara && !emptied {
			if level, ok := setextUnderline(t); ok {
				lines := r.leaf.paraLines
				r.leaf = leafState{}
				text := joinLines(lines)
				boxed := r.boxed
				r.boxed = false
				startLine, rem, ok := r.consumeDefinitions(lines[0].no, text, boxed)
				if !ok {
					emptied = true
					continue
				}
				content, attrs := SplitTrailingAttrs(rem)
				r.push(Block{
					Line:    startLine,
					Kind:    BlockHeading,
					Level:   level,
					Attrs:   attrs,
					Content: r.inlines(content),
				})
				return nil
			}
		}
		st := startOf(t, inPara)
		switch st.kind {
		case startFence:
			r.closeLeaf()
			r.leaf = leafState{
				kind:    leafCode,
				line:    ln.no,
				fenceCh: st.fenceCh,
				fenceN:  st.fenceN,
				indent:  spaces,
				info:    st.info,
			}
		case startContainer:
			if isBlankLine(t[st.colons:]) {
				r.closeLeaf()
				if len(r.open) == 0 || r.open[len(r.open)-1].kind != holdDirective {
					return NewError(ln.no, "bad-directive", "this line closes a directive, but none is open")
				}
				top := r.open[len(r.open)-1]
				r.open = r.open[:len(r.open)-1]
				children := top.blocks
				if top.name == "table" {
					for i := range children {
						joinCells(&children[i])
					}
				}
				r.push(Block{
					Line:     top.line,
					Kind:     BlockDirective,
					Name:     top.name,
					Attrs:    top.attrs,
					Children: children,
				})
			} else {
				name, attrs, ok := directiveHead(t[st.colons:])
				if !ok {
					return NewError(ln.no, "bad-directive", "expected `::: name {attributes}`")
				}
				r.closeLeaf()
				if err := r.hold(holder{
					kind:  holdDirective,
					line:  ln.no,
					name:  name,
					attrs: attrs,
				}); err != nil {
					return err
				}
			}
		case startLeaf:
			r.closeLeaf()
			r.push(Block{
				Line:  ln.no,
				Kind:  BlockDirective,
				Name:  st.name,
				Attrs: st.attrs,
			})
		case startHeading:
			r.closeLeaf()
			content, attrs := SplitTrailingAttrs(st.text)
			r.push(Block{
				Line:    ln.no,
				Kind:    BlockHeading,
				Level:   st.level,
				Attrs:   attrs,
				Content: r.inlines(stripClosingHashes(content)),
			})
		case startRule:
			r.closeLeaf()
			r.push(Block{Line: ln.no, Kind: BlockRule})
		case startHTML:
			r.closeLeaf()
			r.leaf = leafState{
				kind:  leafHTML,
				line:  ln.no,
				ends:  st.htmlEnd,
				lines: []string{writtenLine(rest)},
			}
			if htmlBlockEnds(st.htmlEnd, t) {
				r.closeLeaf()
			}
		case startQuote:
			r.closeLeaf()
			if err := r.hold(holder{kind: holdQuote, line: ln.no}); err != nil {
				return err
			}
			rest = after.after(1).skip(1)
			if !isBlankLine(rest.text) {
				continue
			}
		case startItem:
			r.closeLeaf()
			afterMark := after.after(st.width)
			more, textRest := afterMark.indent()
			var next lineRest
			if more >= 1 && more <= 4 && len(textRest.text) > 0 {
				next = textRest
			} else {
				more = 1
				next = afterMark.skip(1)
			}
			if err := r.hold(holder{
				kind:     holdItem,
				line:     ln.no,
				itemMark: st.mark,
				hasStart: st.hasNum,
				start:    st.num,
				itemW:    spaces + st.width + more,
			}); err != nil {
				return err
			}
			rest = next
			if ticked, tail, ok := taskBox(rest.text); ok {
				r.open[len(r.open)-1].ticked = new(ticked)
				if len(tail) > 0 {
					r.boxed = true
					r.addText(srcLine{no: ln.no, text: tail})
				}
			} else if !isBlankLine(rest.text) {
				continue
			}
		case startParagraph:
			r.addText(srcLine{no: ln.no, text: t})
		}
		return nil
	}
}

func (r *blockReader) addText(ln srcLine) {
	if r.leaf.kind != leafParagraph {
		r.leaf = leafState{kind: leafParagraph, paraLines: []srcLine{ln}}
		return
	}
	lines := append(r.leaf.paraLines, ln)
	r.leaf.paraLines = lines
	if len(lines) < 2 || !mayDelimit(ln.text) {
		return
	}
	cols, _, ok := delimiterRow(ln.text)
	if !ok {
		return
	}
	numCols := len(cols)
	header := splitTableRow(lines[len(lines)-2].text)
	if !header.pipes || len(header.cells) != numCols {
		return
	}
	above := 1
	for i := len(lines) - 3; i >= 0; i-- {
		if !strings.HasPrefix(lines[i].text, "|") {
			break
		}
		row := splitTableRow(lines[i].text)
		if row.bare || len(row.cells) != numCols {
			break
		}
		above++
	}
	split := len(lines) - above - 1
	rows := make([]srcLine, len(lines)-split)
	copy(rows, lines[split:])
	if split > 0 {
		prefix := lines[:split]
		r.leaf = leafState{}
		r.emitParagraph(prefix)
	}
	r.boxed = false
	r.leaf = leafState{kind: leafTable, tableRows: rows}
}

func (r *blockReader) push(b Block) {
	top := &r.open[len(r.open)-1]
	top.blocks = append(top.blocks, b)
	top.hasList = false
}

func (r *blockReader) emitParagraph(lines []srcLine) {
	text := joinLines(lines)
	boxed := r.boxed
	r.boxed = false
	if startLine, rem, ok := r.consumeDefinitions(lines[0].no, text, boxed); ok {
		r.push(Block{
			Line:    startLine,
			Kind:    BlockParagraph,
			Content: r.inlines(rem),
		})
	}
}

func (r *blockReader) inlines(text string) []Inline {
	if r.named == nil {
		return nil
	}
	return parseInlines(text, r.named)
}

func (r *blockReader) consumeDefinitions(line int, text string, boxed bool) (int, string, bool) {
	start := 0
	if !boxed {
		start = r.found.leading(text, line)
	}
	rem := strings.TrimLeft(text[start:], " \t")
	rem = strings.TrimRight(rem, " \t")
	if len(rem) == 0 {
		top := &r.open[len(r.open)-1]
		top.hasList = false
		top.defined = true
		return 0, "", false
	}
	return line + strings.Count(text[:start], "\n"), rem, true
}

func (r *blockReader) hold(h holder) error {
	if len(r.open) > maxBlockDepth {
		return NewError(h.line, "too-deep", fmt.Sprintf("blocks are nested more than %d levels deep", maxBlockDepth))
	}
	r.open = append(r.open, h)
	return nil
}

func (r *blockReader) closeLeaf() {
	lf := r.leaf
	r.leaf = leafState{}
	switch lf.kind {
	case leafParagraph:
		r.emitParagraph(lf.paraLines)
	case leafIndented:
		lines := lf.lines
		for len(lines) > 0 && isBlankLine(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		r.push(Block{
			Line: lf.line,
			Kind: BlockCode,
			Text: strings.Join(lines, "\n"),
		})
	case leafHTML:
		lines := lf.lines
		for len(lines) > 0 && isBlankLine(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		r.push(Block{
			Line: lf.line,
			Kind: BlockHTML,
			Text: strings.Join(lines, "\n"),
		})
	case leafCode:
		r.push(Block{
			Line: lf.line,
			Kind: BlockCode,
			Info: ucd16.Unescape(lf.info),
			Text: strings.Join(lf.lines, "\n"),
			Open: true,
		})
	case leafTable:
		if r.named == nil {
			r.push(Block{Line: lf.tableRows[0].no, Kind: BlockRule})
		} else {
			r.push(parseTable(lf.tableRows, r.named))
		}
	}
}

func (r *blockReader) closeTo(held int) error {
	limit := max(held, 1)
	for len(r.open) > limit {
		r.closeLeaf()
		top := r.open[len(r.open)-1]
		r.open = r.open[:len(r.open)-1]
		switch top.kind {
		case holdQuote:
			r.push(Block{
				Line:     top.line,
				Kind:     BlockQuote,
				Children: top.blocks,
			})
		case holdItem:
			parent := &r.open[len(r.open)-1]
			if parent.hasList && parent.listMark == top.itemMark && len(parent.blocks) > 0 && parent.blocks[len(parent.blocks)-1].Kind == BlockList {
				lst := &parent.blocks[len(parent.blocks)-1]
				if top.ticked != nil || len(lst.Ticked) > 0 {
					for len(lst.Ticked) < len(lst.Items) {
						lst.Ticked = append(lst.Ticked, nil)
					}
					lst.Ticked = append(lst.Ticked, top.ticked)
				}
				lst.Items = append(lst.Items, top.blocks)
			} else {
				var ticked []*bool
				if top.ticked != nil {
					ticked = []*bool{top.ticked}
				}
				parent.blocks = append(parent.blocks, Block{
					Line:     top.line,
					Kind:     BlockList,
					HasStart: top.hasStart,
					Start:    top.start,
					Items:    [][]Block{top.blocks},
					Ticked:   ticked,
				})
				parent.hasList = true
				parent.listMark = top.itemMark
			}
		case holdDirective:
			if codeLine, ok := findOpenCode(top.blocks); ok {
				return NewError(top.line, "unclosed-directive",
					fmt.Sprintf("`%s` directive is never closed, and neither is the code block of line %d in it", top.name, codeLine))
			}
			return NewError(top.line, "unclosed-directive",
				fmt.Sprintf("`%s` directive is never closed", top.name))
		}
	}
	return nil
}

func findOpenCode(blocks []Block) (int, bool) {
	if len(blocks) == 0 {
		return 0, false
	}
	last := &blocks[len(blocks)-1]
	switch last.Kind {
	case BlockCode:
		if last.Open {
			return last.Line, true
		}
	case BlockQuote, BlockDirective:
		return findOpenCode(last.Children)
	case BlockList:
		if len(last.Items) > 0 {
			return findOpenCode(last.Items[len(last.Items)-1])
		}
	}
	return 0, false
}

func joinLines(lines []srcLine) string {
	if len(lines) == 1 {
		return lines[0].text
	}
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(l.text)
	}
	return b.String()
}

func writtenLine(rest lineRest) string {
	if rest.pad == 0 {
		return rest.text
	}
	return strings.Repeat(" ", rest.pad) + rest.text
}

func indentedLine(rest lineRest) string {
	line := rest.skip(4)
	if line.pad == 0 {
		return line.text
	}
	return strings.Repeat(" ", line.pad) + line.text
}

func stripQuote(rest lineRest) (lineRest, bool) {
	ind, mark := rest.indent()
	if ind >= 4 || !strings.HasPrefix(mark.text, ">") {
		return lineRest{}, false
	}
	return mark.after(1).skip(1), true
}

func lazyContinuation(rest lineRest) (string, bool) {
	ind, after := rest.indent()
	if len(after.text) == 0 {
		return "", false
	}
	if ind >= 4 {
		return after.text, true
	}
	st := startOf(after.text, false)
	if st.kind == startParagraph || (st.kind == startHTML && st.htmlEnd == htmlEndsBlankNonInterrupt) {
		return after.text, true
	}
	return "", false
}

func startOf(t string, inPara bool) lineStart {
	if ends, ok := htmlBlockStart(t); ok && (!inPara || ends != htmlEndsBlankNonInterrupt) {
		return lineStart{kind: startHTML, htmlEnd: ends}
	}
	if ch, n, info, ok := fenceOpen(t); ok {
		return lineStart{kind: startFence, fenceCh: ch, fenceN: n, info: info}
	}
	colons := leadingByteRun(t, ':')
	if colons >= 3 {
		return lineStart{kind: startContainer, colons: colons}
	}
	if colons == 2 && strings.HasPrefix(t[2:], " ") {
		if name, attrs, ok := directiveHead(t[2:]); ok {
			return lineStart{kind: startLeaf, name: name, attrs: attrs}
		}
	}
	if level, rest, ok := atxHeading(t); ok {
		return lineStart{kind: startHeading, level: level, text: rest}
	}
	if isRuleLine(t) {
		return lineStart{kind: startRule}
	}
	if strings.HasPrefix(t, ">") {
		return lineStart{kind: startQuote}
	}
	if mark, hasNum, num, width, ok := listMarker(t); ok {
		empty := isBlankLine(t[width:])
		if !inPara || (!empty && (!hasNum || num == 1)) {
			return lineStart{kind: startItem, mark: mark, hasNum: hasNum, num: num, width: width}
		}
	}
	return lineStart{kind: startParagraph}
}

func setextUnderline(t string) (uint8, bool) {
	t = strings.TrimRight(t, " \t")
	if len(t) == 0 {
		return 0, false
	}
	first := t[0]
	if first != '=' && first != '-' {
		return 0, false
	}
	for i := 1; i < len(t); i++ {
		if t[i] != first {
			return 0, false
		}
	}
	if first == '=' {
		return 1, true
	}
	return 2, true
}

func isRuleLine(t string) bool {
	var first byte
	count := 0
	for i := range len(t) {
		c := t[i]
		if c == ' ' || c == '\t' {
			continue
		}
		if first == 0 {
			if c != '-' && c != '*' && c != '_' {
				return false
			}
			first = c
		} else if c != first {
			return false
		}
		count++
	}
	return count >= 3
}

func isBlankLine(t string) bool {
	for i := range len(t) {
		if t[i] != ' ' && t[i] != '\t' {
			return false
		}
	}
	return true
}

func leadingByteRun(t string, ch byte) int {
	n := 0
	for n < len(t) && t[n] == ch {
		n++
	}
	return n
}

func codeLine(t string) string {
	slashes := leadingByteRun(t, '\\')
	if slashes > 0 && strings.HasPrefix(t[slashes:], "%PMD:") {
		return t[1:]
	}
	return t
}

func fenceOpen(t string) (ch byte, n int, info string, ok bool) {
	if len(t) == 0 || (t[0] != '`' && t[0] != '~') {
		return 0, 0, "", false
	}
	ch = t[0]
	n = leadingByteRun(t, ch)
	if n < 3 {
		return 0, 0, "", false
	}
	info = strings.Trim(t[n:], " \t")
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", false
	}
	return ch, n, info, true
}

func isFenceCloser(rest lineRest, ch byte, n int) bool {
	ind, after := rest.indent()
	t := strings.TrimRight(after.text, " \t")
	return ind < 4 && len(t) >= n && leadingByteRun(t, ch) == len(t)
}

func atxHeading(t string) (uint8, string, bool) {
	n := leadingByteRun(t, '#')
	if n < 1 || n > 6 {
		return 0, "", false
	}
	rest := t[n:]
	if len(rest) > 0 && rest[0] != ' ' && rest[0] != '\t' {
		return 0, "", false
	}
	return uint8(n), strings.Trim(rest, " \t"), true
}

func stripClosingHashes(text string) string {
	before := strings.TrimRight(text, "#")
	if len(before) == 0 || (len(before) < len(text) && (before[len(before)-1] == ' ' || before[len(before)-1] == '\t')) {
		return strings.TrimRight(before, " \t")
	}
	return text
}

func directiveHead(rest string) (string, Attrs, bool) {
	rest = strings.Trim(rest, " \t")
	split := strings.IndexAny(rest, " {")
	if split < 0 {
		split = len(rest)
	}
	name := rest[:split]
	tail := strings.Trim(rest[split:], " \t")
	if len(name) == 0 || !mdlex.IsASCIILower(name[0]) {
		return "", Attrs{}, false
	}
	for i := range len(name) {
		c := name[i]
		if !mdlex.IsASCIILower(c) && !mdlex.IsASCIIDigit(c) && c != '-' {
			return "", Attrs{}, false
		}
	}
	if len(tail) == 0 {
		return name, Attrs{}, true
	}
	attrs, ok := ParseAttrs(tail)
	if !ok {
		return "", Attrs{}, false
	}
	return name, attrs, true
}

func taskBox(t string) (ticked bool, tail string, ok bool) {
	if len(t) < 3 || t[0] != '[' || t[2] != ']' {
		return false, "", false
	}
	switch t[1] {
	case ' ', '\t':
		ticked = false
	case 'x', 'X':
		ticked = true
	default:
		return false, "", false
	}
	if len(t) > 3 && t[3] != ' ' && t[3] != '\t' {
		return false, "", false
	}
	return ticked, strings.TrimLeft(t[3:], " \t"), true
}

func listMarker(t string) (mark byte, hasNum bool, num uint64, width int, ok bool) {
	ends := func(at int) bool {
		return at >= len(t) || t[at] == ' ' || t[at] == '\t'
	}
	if len(t) >= 1 && (t[0] == '-' || t[0] == '*' || t[0] == '+') && ends(1) {
		return t[0], false, 0, 1, true
	}
	digits := 0
	for digits < len(t) && mdlex.IsASCIIDigit(t[digits]) {
		digits++
	}
	if digits >= 1 && digits <= 9 && digits < len(t) && (t[digits] == '.' || t[digits] == ')') && ends(digits+1) {
		v, err := strconv.ParseUint(t[:digits], 10, 64)
		if err != nil {
			return 0, false, 0, 0, false
		}
		return t[digits], true, v, digits + 1, true
	}
	return 0, false, 0, 0, false
}

type rawTableRow struct {
	cells []string
	attrs Attrs
	pipes bool
	bare  bool
}

func splitTableRow(t string) rawTableRow {
	t = strings.Trim(t, " \t")
	opened := len(t) > 0 && t[0] == '|'
	start := 0
	if opened {
		start = 1
	}
	pipes := opened
	var cells []string
	i := start
	for i < len(t) {
		switch t[i] {
		case '\\':
			i += 2
		case '|':
			cells = append(cells, strings.Trim(t[start:i], " \t"))
			pipes = true
			start = i + 1
			i++
			rest := strings.TrimLeft(t[start:], " \t")
			if strings.HasPrefix(rest, "{") {
				if attrs, ok := ParseAttrs(rest); ok {
					return rawTableRow{
						cells: cells,
						attrs: attrs,
						pipes: pipes,
						bare:  !opened,
					}
				}
			}
		default:
			i++
		}
	}
	closed := start >= len(t)
	if !closed {
		cells = append(cells, strings.TrimLeft(t[start:], " \t"))
	}
	return rawTableRow{
		cells: cells,
		pipes: pipes,
		bare:  !opened || !closed || len(t) <= 1,
	}
}

func mayDelimit(t string) bool {
	hasPipe := false
	for i := range len(t) {
		switch t[i] {
		case '|':
			hasPipe = true
		case '-', ':', ' ', '\t':
		default:
			return false
		}
	}
	return hasPipe
}

func delimiterRow(t string) ([]Align, bool, bool) {
	row := splitTableRow(t)
	if !row.pipes || len(row.cells) == 0 || !row.attrs.IsEmpty() {
		return nil, false, false
	}
	align := make([]Align, len(row.cells))
	for i, c := range row.cells {
		left := strings.HasPrefix(c, ":")
		right := len(c) > 1 && strings.HasSuffix(c, ":")
		from := 0
		if left {
			from = 1
		}
		to := len(c)
		if right {
			to--
		}
		dashes := c[from:to]
		if len(dashes) == 0 {
			return nil, false, false
		}
		for j := range len(dashes) {
			if dashes[j] != '-' {
				return nil, false, false
			}
		}
		switch {
		case left && right:
			align[i] = AlignCenter
		case left:
			align[i] = AlignLeft
		case right:
			align[i] = AlignRight
		default:
			align[i] = AlignNone
		}
	}
	return align, row.bare, true
}

func parseCell(text string, named *definitions) Cell {
	content := parseInlines(text, named)
	unescapePipesInCode(content)
	plain := false
	if len(content) == 0 {
		plain = true
	} else if len(content) == 1 && content[0].Kind == InlineText && content[0].Text == text {
		plain = true
	}
	return Cell{Content: content, Plain: plain}
}

func unescapePipesInCode(content []Inline) {
	for i := range content {
		in := &content[i]
		switch in.Kind {
		case InlineCode:
			in.Text = strings.ReplaceAll(in.Text, `\|`, "|")
		case InlineEmph, InlineStrong, InlineStrike, InlineLink, InlineDirective:
			unescapePipesInCode(in.Content)
		}
	}
}

func joinCells(b *Block) {
	if b.Kind != BlockTable {
		return
	}
	mark := func(rows []TableRow) {
		for r := range rows {
			for c := range rows[r].Cells {
				cell := &rows[r].Cells[c]
				txt, ok := cell.Text()
				if !ok {
					continue
				}
				switch txt {
				case "<":
					cell.Join = JoinBefore
					cell.Content = nil
				case "^":
					cell.Join = JoinAbove
					cell.Content = nil
				}
			}
		}
	}
	mark(b.Head)
	mark(b.Rows)
}

func parseTable(lines []srcLine, named *definitions) Block {
	buildRow := func(ln srcLine, numCols int) TableRow {
		raw := splitTableRow(ln.text)
		written := len(raw.cells)
		cols := numCols
		if cols < 0 {
			cols = written
		}
		cells := make([]Cell, cols)
		limit := min(written, cols)
		for i := range limit {
			cells[i] = parseCell(raw.cells[i], named)
		}
		for i := limit; i < cols; i++ {
			cells[i] = parseCell("", named)
		}
		var writtenPtr *int
		if written != cols {
			writtenPtr = new(written)
		}
		return TableRow{
			Line:    ln.no,
			Attrs:   raw.attrs,
			Cells:   cells,
			Written: writtenPtr,
			Bare:    raw.bare,
		}
	}

	var head []TableRow
	var align []Align
	var bare bool
	i := 0
	for i < len(lines) {
		if a, b, ok := delimiterRow(lines[i].text); ok && len(head) > 0 {
			align = a
			bare = b
			i++
			break
		}
		head = append(head, buildRow(lines[i], -1))
		i++
	}
	rows := make([]TableRow, 0, len(lines)-i)
	for ; i < len(lines); i++ {
		rows = append(rows, buildRow(lines[i], len(align)))
	}
	return Block{
		Line:  lines[0].no,
		Kind:  BlockTable,
		Align: align,
		Head:  head,
		Rows:  rows,
		Bare:  bare,
	}
}
