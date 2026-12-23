package compile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
)

// Note describes a change or omission the compiler made while reading Markdown.
type Note struct {
	Line int
	Text string
}

type markdownDoc struct {
	hasFront  bool
	frontLine int
	frontText string
	blocks    []parser.Block
	notes     []Note
}

const (
	maxBlockDepth = 32
	leftOutNote   = "a comment in HTML is left out"
)

type parseMode struct {
	pmdMode     bool
	gfmTables   bool
	gfmStrike   bool
	gfmTasklist bool
	gfmAlerts   bool
	footnotes   bool
	frontMatter bool
}

func readMarkdown(source string) markdownDoc {
	if !strings.HasSuffix(source, "\n") {
		source += "\n"
	}
	mode := parseMode{
		gfmTables:   true,
		gfmStrike:   true,
		gfmTasklist: true,
		gfmAlerts:   true,
		footnotes:   true,
		frontMatter: true,
	}
	res := parseBlocks(source, 1, mode)
	blocks := res.blocks
	notes := res.notes

	// In Markdown mode, convert unclosed fences (noted), HTML blocks, GFM alerts,
	// and check uneven table rows.
	blocks = postProcessMarkdownBlocks(blocks, res.footnotes, res.defs, &notes)

	// Report unused and duplicate reference definitions.
	for _, d := range res.defs.list {
		if d.First != 0 {
			notes = append(notes, Note{
				Line: d.Line,
				Text: "a second definition of a name is left out",
			})
		} else if !d.Used {
			notes = append(notes, Note{
				Line: d.Line,
				Text: "a definition that no link and no image names is left out",
			})
		}
	}

	slices.SortStableFunc(notes, func(a, b Note) int {
		return a.Line - b.Line
	})

	return markdownDoc{
		hasFront:  res.hasFront,
		frontLine: res.frontLine,
		frontText: res.frontText,
		blocks:    blocks,
		notes:     notes,
	}
}

func postProcessMarkdownBlocks(blocks []parser.Block, footnotes map[string]string, defs *defStore, notes *[]Note) []parser.Block {
	out := make([]parser.Block, 0, len(blocks))
	for _, blk := range blocks {
		switch blk.Kind {
		case parser.BlockCode:
			blk.Open = false
			out = append(out, blk)

		case parser.BlockHTML:
			html := withoutComments(blk.Text)
			if len(html) < len(blk.Text) {
				*notes = append(*notes, Note{Line: blk.Line, Text: leftOutNote})
			}
			var content []parser.Inline
			for _, line := range splitLines(html) {
				if strings.TrimSpace(line) == "" {
					continue
				}
				if len(content) > 0 {
					content = append(content, parser.Inline{Kind: parser.InlineSoftBreak})
				}
				content = append(content, parser.Inline{Kind: parser.InlineText, Text: line})
			}
			if len(content) == 0 {
				continue
			}
			*notes = append(*notes, Note{Line: blk.Line, Text: "HTML is kept as the text it is"})
			out = append(out, parser.Block{
				Line:    blk.Line,
				Kind:    parser.BlockParagraph,
				Content: content,
			})

		case parser.BlockParagraph:
			blk.Content = postProcessMarkdownInlines(blk.Content, blk.Line, notes)
			out = append(out, blk)

		case parser.BlockHeading:
			blk.Content = postProcessMarkdownInlines(blk.Content, blk.Line, notes)
			out = append(out, blk)

		case parser.BlockQuote:
			children := postProcessMarkdownBlocks(blk.Children, footnotes, defs, notes)
			if cls, ok := extractGFMAlert(children); ok {
				var attrs parser.Attrs
				if cls != "" {
					attrs.Classes = []string{cls}
				}
				out = append(out, parser.Block{
					Line:     blk.Line,
					Kind:     parser.BlockDirective,
					Name:     "note",
					Attrs:    attrs,
					Children: children,
				})
				continue
			}
			blk.Children = children
			out = append(out, blk)

		case parser.BlockDirective:
			blk.Children = postProcessMarkdownBlocks(blk.Children, footnotes, defs, notes)
			out = append(out, blk)

		case parser.BlockList:
			for i := range blk.Items {
				blk.Items[i] = postProcessMarkdownBlocks(blk.Items[i], footnotes, defs, notes)
			}
			out = append(out, blk)

		case parser.BlockTable:
			cols := len(blk.Align)
			fix := func(rows []parser.TableRow) {
				for i := range rows {
					r := &rows[i]
					for j := range r.Cells {
						r.Cells[j].Content = postProcessMarkdownInlines(r.Cells[j].Content, r.Line, notes)
					}
					if r.Written != nil {
						if *r.Written < cols {
							*notes = append(*notes, Note{
								Line: r.Line,
								Text: "a table row with fewer cells than the table has columns is filled with empty cells",
							})
						} else if *r.Written > cols {
							*notes = append(*notes, Note{
								Line: r.Line,
								Text: "a table row with more cells than the table has columns is cut: the cells that have no column are left out",
							})
						}
						r.Written = nil
					}
				}
			}
			fix(blk.Head)
			fix(blk.Rows)
			out = append(out, blk)

		default:
			out = append(out, blk)
		}
	}
	return out
}

func postProcessMarkdownInlines(inlines []parser.Inline, line int, notes *[]Note) []parser.Inline {
	out := make([]parser.Inline, 0, len(inlines))
	for _, in := range inlines {
		switch in.Kind {
		case parser.InlineHTML:
			if isBRTag(in.Text) {
				out = append(out, parser.Inline{Kind: parser.InlineHardBreak})
				continue
			}
			kept := withoutComments(in.Text)
			if len(kept) < len(in.Text) {
				*notes = append(*notes, Note{Line: line, Text: leftOutNote})
			}
			if kept != "" {
				*notes = append(*notes, Note{Line: line, Text: "HTML is kept as the text it is"})
				out = append(out, parser.Inline{Kind: parser.InlineText, Text: kept})
			}
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			in.Content = postProcessMarkdownInlines(in.Content, line, notes)
			out = append(out, in)
		default:
			out = append(out, in)
		}
	}
	return out
}

func extractGFMAlert(children []parser.Block) (string, bool) {
	if len(children) == 0 || children[0].Kind != parser.BlockParagraph {
		return "", false
	}
	p := &children[0]
	if len(p.Content) == 0 || p.Content[0].Kind != parser.InlineText {
		return "", false
	}
	text := p.Content[0].Text
	var alert, cls string
	for _, pair := range []struct{ marker, cls string }{
		{"[!NOTE]", ""},
		{"[!TIP]", "tip"},
		{"[!IMPORTANT]", "important"},
		{"[!WARNING]", "warning"},
		{"[!CAUTION]", "caution"},
	} {
		if len(text) >= len(pair.marker) && strings.EqualFold(text[:len(pair.marker)], pair.marker) {
			alert = pair.marker
			cls = pair.cls
			break
		}
	}
	if alert == "" {
		return "", false
	}
	rest := strings.TrimLeft(text[len(alert):], " \t")
	if rest == "" {
		if len(p.Content) == 1 {
			// Alert with no body text: keep empty paragraph or leave blank.
			p.Content = nil
			return cls, true
		}
		if p.Content[1].Kind == parser.InlineSoftBreak || p.Content[1].Kind == parser.InlineHardBreak {
			p.Content = p.Content[2:]
			return cls, true
		}
		return "", false
	}
	return "", false
}

// PMD 0.1 container parser and checker (self-contained until parser.Parse lands).

func parsePMD(src string) (*parser.Document, *parser.Error) {
	if strings.HasPrefix(src, "\uFEFF") {
		return nil, parser.NewError(1, "bom", "file must not start with a UTF-8 byte order mark")
	}
	if strings.ContainsRune(src, '\r') {
		line := strings.Count(src[:strings.IndexRune(src, '\r')], "\n") + 1
		return nil, parser.NewError(line, "crlf", "file must use LF line endings")
	}
	if !strings.HasSuffix(src, "\n") {
		return nil, parser.NewError(strings.Count(src, "\n")+1, "missing-newline", "file must end with a newline")
	}
	lines := strings.Split(src[:len(src)-1], "\n")
	if len(lines) == 0 || lines[0] != "%PMD-0.1" {
		return nil, parser.NewError(1, "unsupported-version", "first line must be %PMD-0.1")
	}
	doc := &parser.Document{Version: parser.Version{Major: 0, Minor: 1}}

	i := 1
	if i >= len(lines) || lines[i] != "%PMD:meta" {
		return nil, parser.NewError(i+1, "section-order", "expected %PMD:meta")
	}
	i++
	for i < len(lines) && !strings.HasPrefix(lines[i], "%PMD:") {
		line := lines[i]
		if line != "" {
			k, v, ok := strings.Cut(line, ": ")
			if !ok {
				return nil, parser.NewError(i+1, "bad-meta", "expected `key: value`")
			}
			doc.Meta = append(doc.Meta, parser.Entry{Key: k, Value: v})
		}
		i++
	}
	if i >= len(lines) || lines[i] != "%PMD:body" {
		return nil, parser.NewError(i+1, "section-order", "expected %PMD:body")
	}
	bodyStartLine := i + 2
	i++
	var bodyLines []string
	for i < len(lines) {
		if strings.HasPrefix(lines[i], "%PMD:") {
			break
		}
		bodyLines = append(bodyLines, lines[i])
		i++
	}
	bodySrc := ""
	if len(bodyLines) > 0 {
		bodySrc = strings.Join(bodyLines, "\n") + "\n"
	}
	mode := parseMode{
		pmdMode:     true,
		gfmTables:   true,
		gfmStrike:   true,
		gfmTasklist: true,
	}
	res := parseBlocks(bodySrc, bodyStartLine, mode)
	if res.err != nil {
		return nil, res.err
	}
	doc.Body = res.blocks
	doc.Definitions = res.defs.list

	// Optional style, asset*, layout, form, comments, signature, end.
	if i < len(lines) && lines[i] == "%PMD:style" {
		sLine := i + 1
		i++
		var sl []string
		for i < len(lines) && !strings.HasPrefix(lines[i], "%PMD:") {
			sl = append(sl, lines[i])
			i++
		}
		doc.Style = &parser.Raw{Line: sLine, Text: strings.Join(sl, "\n")}
	}
	for i < len(lines) && strings.HasPrefix(lines[i], "%PMD:asset ") {
		aLine := i + 1
		fields := strings.Fields(strings.TrimPrefix(lines[i], "%PMD:asset "))
		if len(fields) != 3 {
			return nil, parser.NewError(aLine, "bad-asset", "expected id, media type, and encoding")
		}
		enc := parser.EncodingUTF8
		if fields[2] == "base64" {
			enc = parser.EncodingBase64
		} else if fields[2] != "utf8" {
			return nil, parser.NewError(aLine, "bad-asset", "unknown encoding")
		}
		i++
		var dl []string
		for i < len(lines) && !strings.HasPrefix(lines[i], "%PMD:") {
			dl = append(dl, lines[i])
			i++
		}
		doc.Assets = append(doc.Assets, parser.Asset{
			Line:      aLine,
			ID:        fields[0],
			MediaType: fields[1],
			Encoding:  enc,
			Data:      strings.Join(dl, "\n"),
		})
	}
	for i < len(lines) && (lines[i] == "%PMD:layout" || lines[i] == "%PMD:form" || lines[i] == "%PMD:comments" || strings.HasPrefix(lines[i], "%PMD:signature")) {
		i++
		for i < len(lines) && !strings.HasPrefix(lines[i], "%PMD:") {
			i++
		}
	}
	if i >= len(lines) || lines[i] != "%PMD:end" {
		return nil, parser.NewError(i+1, "missing-end", "expected %PMD:end")
	}
	return doc, nil
}

func checkPMD(doc *parser.Document) []*parser.Error {
	var errs []*parser.Error
	ids := make(map[string]bool)

	var addID func(a parser.Attrs, line int)
	addID = func(a parser.Attrs, line int) {
		if a.HasID {
			if ids[a.ID] {
				errs = append(errs, parser.NewError(line, "duplicate-id", fmt.Sprintf("id `%s` is used more than once", a.ID)))
			}
			ids[a.ID] = true
		}
	}
	var collectInlines func(inlines []parser.Inline, line int)
	collectInlines = func(inlines []parser.Inline, line int) {
		for i := range inlines {
			in := &inlines[i]
			if in.Kind == parser.InlineDirective {
				addID(in.Attrs, line)
				collectInlines(in.Content, line)
			} else if in.Kind == parser.InlineEmph || in.Kind == parser.InlineStrong || in.Kind == parser.InlineStrike || in.Kind == parser.InlineLink {
				collectInlines(in.Content, line)
			}
		}
	}
	var collectBlocks func(blocks []parser.Block)
	collectBlocks = func(blocks []parser.Block) {
		for i := range blocks {
			b := &blocks[i]
			switch b.Kind {
			case parser.BlockHeading:
				addID(b.Attrs, b.Line)
				collectInlines(b.Content, b.Line)
			case parser.BlockParagraph:
				collectInlines(b.Content, b.Line)
			case parser.BlockDirective:
				addID(b.Attrs, b.Line)
				collectBlocks(b.Children)
			case parser.BlockQuote:
				collectBlocks(b.Children)
			case parser.BlockList:
				for _, item := range b.Items {
					collectBlocks(item)
				}
			case parser.BlockTable:
				for _, r := range b.Head {
					addID(r.Attrs, r.Line)
					for _, c := range r.Cells {
						collectInlines(c.Content, r.Line)
					}
				}
				for _, r := range b.Rows {
					addID(r.Attrs, r.Line)
					for _, c := range r.Cells {
						collectInlines(c.Content, r.Line)
					}
				}
			}
		}
	}
	collectBlocks(doc.Body)

	// Meta checks.
	var seenMeta []string
	for idx, e := range doc.Meta {
		line := 3 + idx
		if slices.Contains(singleMetaKeys, e.Key) && slices.Contains(seenMeta, e.Key) {
			errs = append(errs, parser.NewError(line, "bad-meta", fmt.Sprintf("`%s` may appear only once", e.Key)))
		} else if e.Key == "date" && !isDate(e.Value) {
			errs = append(errs, parser.NewError(line, "bad-meta", fmt.Sprintf("`%s` is not a date such as `2026-10-05`", e.Value)))
		} else if e.Key == "lang" && !isLanguageTag(e.Value) {
			errs = append(errs, parser.NewError(line, "bad-meta", fmt.Sprintf("`%s` is not a language tag such as `en` or `pt-BR`", e.Value)))
		}
		seenMeta = append(seenMeta, e.Key)
	}

	// Block checks.
	var checkInlines func(inlines []parser.Inline, line int)
	checkInlines = func(inlines []parser.Inline, line int) {
		for i := range inlines {
			in := &inlines[i]
			switch in.Kind {
			case parser.InlineHTML:
				errs = append(errs, parser.NewError(line, "raw-html", "raw HTML is not allowed"))
			case parser.InlineLink:
				checkTarget(doc, ids, in.Target, false, line, &errs)
				checkInlines(in.Content, line)
			case parser.InlineImage:
				checkTarget(doc, ids, in.Target, true, line, &errs)
			case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineDirective:
				checkInlines(in.Content, line)
			}
		}
	}
	var checkBlocks func(blocks []parser.Block)
	checkBlocks = func(blocks []parser.Block) {
		for i := range blocks {
			b := &blocks[i]
			switch b.Kind {
			case parser.BlockCode:
				if b.Open {
					errs = append(errs, parser.NewError(b.Line, "unclosed-fence", "code block has no closing fence"))
				}
			case parser.BlockHTML:
				errs = append(errs, parser.NewError(b.Line, "raw-html", "raw HTML is not allowed"))
			case parser.BlockHeading:
				checkInlines(b.Content, b.Line)
			case parser.BlockParagraph:
				checkInlines(b.Content, b.Line)
			case parser.BlockQuote, parser.BlockDirective:
				checkBlocks(b.Children)
			case parser.BlockList:
				for _, item := range b.Items {
					checkBlocks(item)
				}
			case parser.BlockTable:
				for _, r := range b.Head {
					for _, c := range r.Cells {
						checkInlines(c.Content, r.Line)
					}
				}
				for _, r := range b.Rows {
					for _, c := range r.Cells {
						checkInlines(c.Content, r.Line)
					}
				}
			}
		}
	}
	checkBlocks(doc.Body)

	// Definitions.
	for _, d := range doc.Definitions {
		if d.First != 0 {
			errs = append(errs, parser.NewError(d.Line, "duplicate-definition", fmt.Sprintf("duplicate definition `%s`", d.Name)))
		} else if !d.Used {
			errs = append(errs, parser.NewError(d.Line, "unused-definition", fmt.Sprintf("unused definition `%s`", d.Name)))
		}
	}

	// Assets.
	for i := range doc.Assets {
		if _, err := doc.Assets[i].Bytes(); err != nil {
			if pe, ok := err.(*parser.Error); ok {
				errs = append(errs, pe)
			}
		}
	}

	slices.SortStableFunc(errs, func(a, b *parser.Error) int {
		return a.Line - b.Line
	})
	return errs
}

func checkTarget(doc *parser.Document, ids map[string]bool, target string, isImage bool, line int, errs *[]*parser.Error) {
	if id, ok := strings.CutPrefix(target, "asset:"); ok {
		if _, found := doc.AssetByID(id); !found {
			*errs = append(*errs, parser.NewError(line, "unknown-asset", fmt.Sprintf("no asset has the id `%s`", id)))
		}
	} else if isImage {
		*errs = append(*errs, parser.NewError(line, "external-image", fmt.Sprintf("images must be embedded: `%s` is not an `asset:<id>` target", target)))
	} else if id, ok := strings.CutPrefix(target, "#"); ok {
		if !ids[id] {
			*errs = append(*errs, parser.NewError(line, "unknown-id", fmt.Sprintf("nothing in the document has the id `%s`", id)))
		}
	} else if !hasURLScheme(target) {
		*errs = append(*errs, parser.NewError(line, "relative-link", fmt.Sprintf("`%s` is a relative link; a PMD file has nothing to resolve it against", target)))
	}
}

// --- CommonMark 0.31.2 + GFM + PMD block parser ---

type blockParseResult struct {
	blocks    []parser.Block
	defs      *defStore
	footnotes map[string]string
	hasFront  bool
	frontLine int
	frontText string
	notes     []Note
	err       *parser.Error
}

type cursor struct {
	line    string
	offset  int
	col     int
	partTab bool // remaining columns of a partially consumed tab
}

func newCursor(line string) cursor {
	return cursor{line: line}
}

func (c *cursor) peekSpace() bool {
	if c.partTab {
		return true
	}
	return c.offset < len(c.line) && (c.line[c.offset] == ' ' || c.line[c.offset] == '\t')
}

func (c *cursor) advanceSpaces(maxCols int) int {
	taken := 0
	for taken < maxCols {
		if c.partTab {
			c.col++
			taken++
			if c.col%4 == 0 {
				c.partTab = false
				c.offset++
			}
			continue
		}
		if c.offset >= len(c.line) {
			break
		}
		ch := c.line[c.offset]
		if ch == ' ' {
			c.offset++
			c.col++
			taken++
		} else if ch == '\t' {
			step := 4 - (c.col % 4)
			if taken+step <= maxCols {
				c.offset++
				c.col += step
				taken += step
			} else {
				// Partial consumption of tab.
				rem := maxCols - taken
				c.col += rem
				taken += rem
				c.partTab = true
			}
		} else {
			break
		}
	}
	return taken
}

func (c *cursor) skipAllSpaces() {
	for c.peekSpace() {
		c.advanceSpaces(1)
	}
}

func (c *cursor) indentWidth() int {
	tmp := *c
	n := 0
	for tmp.peekSpace() {
		n += tmp.advanceSpaces(1)
	}
	return n
}

func (c *cursor) rest() string {
	if c.partTab {
		spaces := 4 - (c.col % 4)
		return strings.Repeat(" ", spaces) + c.line[c.offset+1:]
	}
	if c.offset >= len(c.line) {
		return ""
	}
	return c.line[c.offset:]
}

func (c *cursor) restTrimmed() string {
	tmp := *c
	tmp.skipAllSpaces()
	return tmp.rest()
}

func (c *cursor) isBlank() bool {
	return c.restTrimmed() == ""
}

func (c *cursor) advanceBytes(n int) {
	c.partTab = false
	for range n {
		if c.offset >= len(c.line) {
			break
		}
		if c.line[c.offset] == '\t' {
			c.col += 4 - (c.col % 4)
		} else {
			c.col++
		}
		c.offset++
	}
}

type nodeKind uint8

const (
	bkDoc nodeKind = iota
	bkQuote
	bkList
	bkItem
	bkDirective
	bkFootnote
	bkParagraph
	bkHeading
	bkFencedCode
	bkIndentedCode
	bkHTML
	bkRule
	bkTable
)

type openBlock struct {
	kind       nodeKind
	line       int
	open       bool
	children   []*openBlock
	lines      []string // paragraph / code / html lines
	rawHeading string   // original source line(s) for trailing attrs

	// Heading
	level uint8
	attrs parser.Attrs

	// Fenced code
	fenceChar  byte
	fenceLen   int
	fenceInd   int
	fenceInfo  string
	fenceClose bool

	// HTML
	htmlEnd htmlBlockEnd

	// List / Item
	hasStart      bool
	start         uint64
	bullet        byte
	delim         byte
	listTight     bool
	itemIndent    int
	lastLineBlank bool
	hasBox        bool
	boxChecked    bool

	// Directive
	dirName string

	// Footnote
	fnLabel string

	// Table
	tableAlign []parser.Align
	tableHead  []parser.TableRow
	tableRows  []parser.TableRow
	tableBare  bool
	inTable    bool

	// Source line tracking for unclosed fence notes.
	lastLine int
	// Whether this paragraph has a line that could be a table header.
	hasBoxOnLine bool
}

func parseBlocks(src string, startLine int, mode parseMode) blockParseResult {
	var rawLines []string
	if src != "" {
		s := strings.TrimSuffix(src, "\n")
		rawLines = strings.Split(s, "\n")
	}

	res := blockParseResult{
		defs:      newDefStore(),
		footnotes: make(map[string]string),
	}

	// Extract YAML front matter if present on line 1.
	lineIdx := 0
	if mode.frontMatter && len(rawLines) > 0 {
		if isFrontMatterDelim(rawLines[0], "---") {
			for j := 1; j < len(rawLines); j++ {
				if isFrontMatterDelim(rawLines[j], "---") || isFrontMatterDelim(rawLines[j], "...") {
					res.hasFront = true
					res.frontLine = startLine
					if j > 1 {
						res.frontText = strings.Join(rawLines[1:j], "\n") + "\n"
					}
					lineIdx = j + 1
					break
				}
			}
		}
	}

	root := &openBlock{kind: bkDoc, line: startLine, open: true}
	stack := []*openBlock{root}
	allMatched := true

	lastOpen := func() *openBlock {
		return stack[len(stack)-1]
	}

	finalize := func(b *openBlock, endLine int) {
		b.open = false
		switch b.kind {
		case bkParagraph:
			text := strings.Join(b.lines, "\n")
			consumed := res.defs.leading(text, b.line)
			if consumed > 0 {
				text = text[consumed:]
			}
			if strings.TrimSpace(text) == "" {
				b.lines = nil
			} else {
				b.lines = []string{strings.TrimRight(text, " \t")}
			}
		case bkFencedCode:
			if !b.fenceClose && !mode.pmdMode {
				last := max(b.lastLine, b.line)
				res.notes = append(res.notes, Note{
					Line: b.line,
					Text: fmt.Sprintf("a code block with no closing line is closed after line %d", last),
				})
			}
		case bkIndentedCode:
			// Strip trailing blank lines.
			for len(b.lines) > 0 && strings.Trim(b.lines[len(b.lines)-1], " \t") == "" {
				b.lines = b.lines[:len(b.lines)-1]
			}
		case bkHTML:
			// Trim trailing blank lines at container end (matching pmd-parser & readings.txt).
			for len(b.lines) > 0 && strings.Trim(b.lines[len(b.lines)-1], " \t") == "" {
				b.lines = b.lines[:len(b.lines)-1]
			}
		case bkList:
			b.listTight = computeListTight(b)
		case bkFootnote:
			res.footnotes[b.fnLabel] = footnoteID(b.fnLabel)
		}
	}

	closeUnmatched := func(matched int, endLine int) {
		for len(stack) > matched {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			finalize(top, endLine)
		}
	}

	addChild := func(parent, child *openBlock, curLine int) {
		if parent.kind == bkList && child.kind != bkItem {
			// Shouldn't happen when managed carefully.
		}
		parent.children = append(parent.children, child)
		child.lastLine = curLine
		stack = append(stack, child)
	}

	var matched int
	closeForOpener := func(curLine int, forListItem bool) {
		if !allMatched {
			closeUnmatched(matched, curLine)
		} else if lastOpen().kind == bkParagraph {
			closeUnmatched(len(stack)-1, curLine)
		}
		if !forListItem {
			for lastOpen().kind == bkList {
				closeUnmatched(len(stack)-1, curLine)
			}
		}
		allMatched = true
	}

	for ; lineIdx < len(rawLines); lineIdx++ {
		rawLine := rawLines[lineIdx]
		curLine := startLine + lineIdx
		cur := newCursor(rawLine)
		allMatched = true
		var container *openBlock

		// Check open blocks from root downward (skipping root at index 0).
		matched = 1
		for matched < len(stack) {
			b := stack[matched]
			ind := cur.indentWidth()
			switch b.kind {
			case bkQuote:
				if ind < 4 {
					tmp := cur
					tmp.advanceSpaces(ind)
					if tmp.offset < len(tmp.line) && tmp.line[tmp.offset] == '>' {
						cur = tmp
						cur.advanceBytes(1)
						if cur.peekSpace() {
							cur.advanceSpaces(1)
						}
						b.lastLine = curLine
						matched++
						continue
					}
				}
				allMatched = false

			case bkDirective:
				if ind < 4 && !hasInnerDirectiveOrVerbatim(stack[matched+1:]) {
					tmp := cur
					tmp.advanceSpaces(ind)
					r := tmp.rest()
					if r == ":::" || (strings.HasPrefix(r, ":::") && strings.Trim(r[3:], " \t") == "") {
						// Closing directive fence closes the innermost open directive.
						cur = tmp
						cur.advanceBytes(len(r))
						closeUnmatched(matched, curLine)
						allMatched = false
						goto nextLine
					}
				}
				b.lastLine = curLine
				matched++
				continue

			case bkFootnote:
				if cur.isBlank() {
					b.lastLine = curLine
					matched++
					continue
				}
				if ind >= 4 {
					cur.advanceSpaces(4)
					b.lastLine = curLine
					matched++
					continue
				}
				allMatched = false

			case bkList:
				b.lastLine = curLine
				matched++
				continue

			case bkItem:
				if cur.isBlank() {
					if len(b.children) == 0 {
						// Blank line after empty item: ends item unless it's first blank line.
						if b.lastLineBlank {
							allMatched = false
							break
						}
					}
					cur.skipAllSpaces()
					b.lastLineBlank = true
					b.lastLine = curLine
					matched++
					continue
				}
				if ind >= b.itemIndent {
					cur.advanceSpaces(b.itemIndent)
					b.lastLineBlank = false
					b.lastLine = curLine
					matched++
					continue
				}
				allMatched = false

			case bkFencedCode:
				if ind < 4 {
					tmp := cur
					tmp.advanceSpaces(ind)
					if isFenceClose(tmp.rest(), b.fenceChar, b.fenceLen) {
						b.fenceClose = true
						closeUnmatched(matched, curLine)
						goto nextLine
					}
				}
				cur.advanceSpaces(b.fenceInd)
				b.lines = append(b.lines, cur.rest())
				b.lastLine = curLine
				goto nextLine

			case bkIndentedCode:
				if ind >= 4 {
					cur.advanceSpaces(4)
					b.lines = append(b.lines, cur.rest())
					b.lastLine = curLine
					goto nextLine
				}
				if cur.isBlank() {
					cur.advanceSpaces(min(ind, 4))
					b.lines = append(b.lines, cur.rest())
					b.lastLine = curLine
					goto nextLine
				}
				allMatched = false

			case bkHTML:
				if b.htmlEnd == htmlEndBlank || b.htmlEnd == htmlEndBlankNoParaInt {
					if cur.isBlank() {
						allMatched = false
						break
					}
				}
				if mode.pmdMode && ind < 4 && insideDirective(stack[:matched]) {
					tmp := cur
					tmp.advanceSpaces(ind)
					if r := tmp.rest(); r == ":::" || (strings.HasPrefix(r, ":::") && strings.Trim(r[3:], " \t") == "") {
						allMatched = false
						break
					}
				}
				lineText := cur.rest()
				b.lines = append(b.lines, lineText)
				b.lastLine = curLine
				if htmlBlockEnds(b.htmlEnd, lineText) {
					closeUnmatched(matched, curLine)
				}
				goto nextLine

			case bkTable:
				if cur.isBlank() {
					allMatched = false
					break
				}
				if ind < 4 {
					tmp := cur
					tmp.advanceSpaces(ind)
					r := tmp.rest()
					if isBlockStartInterruptingTable(r, mode) {
						allMatched = false
						break
					}
					row := parseTableRow(curLine, r, len(b.tableAlign), mode)
					b.tableRows = append(b.tableRows, row)
					b.lastLine = curLine
					goto nextLine
				}
				allMatched = false

			case bkParagraph:
				if cur.isBlank() {
					allMatched = false
					break
				}
				b.lastLine = curLine
				matched++
				continue

			default:
				allMatched = false
			}
			if !allMatched {
				break
			}
		}

		// Check if line starts new block structures.
		container = stack[matched-1]
		if !allMatched && lastOpen().kind == bkParagraph && !cur.isBlank() {
			// Check for lazy continuation or new block interrupting paragraph.
		}

	// Parse new block openers.
		for {
			tip := lastOpen()
			if tip.kind == bkFencedCode || tip.kind == bkIndentedCode || tip.kind == bkHTML || tip.kind == bkTable {
				break
			}
			ind := cur.indentWidth()
			if ind >= 4 {
				// Indented code block (cannot interrupt paragraph).
				if allMatched && container.kind != bkParagraph && !cur.isBlank() {
					closeUnmatched(matched, curLine)
					cur.advanceSpaces(4)
					cb := &openBlock{
						kind:     bkIndentedCode,
						line:     curLine,
						open:     true,
						lines:    []string{cur.rest()},
						lastLine: curLine,
					}
					addChild(lastOpen(), cb, curLine)
					goto nextLine
				}
				break
			}

			// Not indented >= 4.
			tmp := cur
			tmp.advanceSpaces(ind)
			r := tmp.rest()
			if r == "" {
				break
			}

			// Footnote definition in Markdown mode: [^label]:
			if mode.footnotes && matched == 1 && !(allMatched && container.kind == bkParagraph) {
				if label, after, ok := matchFootnoteDef(r); ok {
					closeForOpener(curLine, false)
					fb := &openBlock{
						kind:     bkFootnote,
						line:     curLine,
						open:     true,
						fnLabel:  label,
						lastLine: curLine,
					}
					addChild(lastOpen(), fb, curLine)
					// Continue parsing remainder of line as content of footnote.
					rem := strings.TrimLeft(after, " \t")
					if rem == "" {
						goto nextLine
					}
					cur = newCursor(rem)
					matched = len(stack)
					allMatched = true
					container = lastOpen()
					continue
				}
			}

			// PMD directives: `::: name {attrs}` or `:: name {attrs}`
			if mode.pmdMode {
				if strings.HasPrefix(r, "::: ") {
					if name, attrs, ok := parseDirectiveHeader(strings.TrimPrefix(r, "::: ")); ok {
						closeForOpener(curLine, false)
						if countDepth(stack) >= maxBlockDepth {
							res.err = parser.NewError(curLine, "too-deep", "blocks nested too deeply")
							return res
						}
						db := &openBlock{
							kind:     bkDirective,
							line:     curLine,
							open:     true,
							dirName:  name,
							attrs:    attrs,
							inTable:  name == "table",
							lastLine: curLine,
						}
						addChild(lastOpen(), db, curLine)
						goto nextLine
					}
				}
				if strings.HasPrefix(r, ":: ") {
					if name, attrs, ok := parseDirectiveHeader(strings.TrimPrefix(r, ":: ")); ok {
						closeForOpener(curLine, false)
						db := &openBlock{
							kind:     bkDirective,
							line:     curLine,
							open:     false,
							dirName:  name,
							attrs:    attrs,
							lastLine: curLine,
						}
						lastOpen().children = append(lastOpen().children, db)
						goto nextLine
					}
				}
			}

			// Blockquote: >
			if r[0] == '>' {
				closeForOpener(curLine, false)
				if mode.pmdMode && countDepth(stack) >= maxBlockDepth {
					res.err = parser.NewError(curLine, "too-deep", "blocks nested too deeply")
					return res
				}
				cur = tmp
				cur.advanceBytes(1)
				if cur.peekSpace() {
					cur.advanceSpaces(1)
				}
				qb := &openBlock{kind: bkQuote, line: curLine, open: true, lastLine: curLine}
				addChild(lastOpen(), qb, curLine)
				matched = len(stack)
				allMatched = true
				container = qb
				continue
			}

			// ATX heading: 1..6 '#'
			if lvl, content, rawHead, ok := matchATXHeading(r); ok {
				closeForOpener(curLine, false)
				hb := &openBlock{
					kind:       bkHeading,
					line:       curLine,
					open:       false,
					level:      lvl,
					lines:      []string{content},
					rawHeading: rawHead,
					lastLine:   curLine,
				}
				lastOpen().children = append(lastOpen().children, hb)
				goto nextLine
			}

			// Fenced code block: ``` or ~~~
			if fc, fl, info, ok := matchFenceOpen(r); ok {
				closeForOpener(curLine, false)
				cb := &openBlock{
					kind:      bkFencedCode,
					line:      curLine,
					open:      true,
					fenceChar: fc,
					fenceLen:  fl,
					fenceInd:  ind,
					fenceInfo: info,
					lastLine:  curLine,
				}
				addChild(lastOpen(), cb, curLine)
				goto nextLine
			}

			// Setext heading underline (only when matching paragraph is open at same level).
			if allMatched && container.kind == bkParagraph && len(container.lines) > 0 {
				if lvl, ok := matchSetextUnderline(r); ok {
					text := strings.Join(container.lines, "\n")
					consumed := res.defs.leading(text, container.line)
					if consumed > 0 {
						text = text[consumed:]
					}
					if strings.TrimSpace(text) != "" {
						container.kind = bkHeading
						container.level = lvl
						container.rawHeading = text
						container.lines = []string{strings.TrimRight(text, " \t")}
						container.lastLine = curLine
						closeUnmatched(matched-1, curLine)
						goto nextLine
					}
				}
			}

			// GFM pipe table delimiter row (ONLY when paragraph has 1 line — matches pulldown-cmark & pmd-parser!).
			if mode.gfmTables && allMatched && container.kind == bkParagraph && len(container.lines) == 1 {
				if align, delimBare, ok := parseDelimiterRow(r); ok {
					pr := splitTableRow(container.lines[0])
					if pr.hasPipe && len(pr.rawCells) == len(align) {
						hdr := parseTableRow(container.line, container.lines[0], len(align), mode)
						container.kind = bkTable
						container.tableAlign = align
						container.tableHead = []parser.TableRow{hdr}
						container.tableBare = delimBare
						container.lines = nil
						container.lastLine = curLine
						goto nextLine
					}
				}
			}

			// Thematic break: ---, ***, ___
			if isThematicBreak(r) {
				closeForOpener(curLine, false)
				lastOpen().children = append(lastOpen().children, &openBlock{
					kind:     bkRule,
					line:     curLine,
					open:     false,
					lastLine: curLine,
				})
				goto nextLine
			}

			// HTML block conditions 1-7.
			if hEnd := htmlBlockStart(r); hEnd != htmlEndNone {
				paraOpen := allMatched && container.kind == bkParagraph
				if hEnd != htmlEndBlankNoParaInt || !paraOpen {
					closeForOpener(curLine, false)
					hb := &openBlock{
						kind:     bkHTML,
						line:     curLine,
						open:     true,
						htmlEnd:  hEnd,
						lines:    []string{cur.rest()},
						lastLine: curLine,
					}
					addChild(lastOpen(), hb, curLine)
					if htmlBlockEnds(hEnd, cur.rest()) {
						closeUnmatched(len(stack)-1, curLine)
					}
					goto nextLine
				}
			}

			// List item: -, +, *, or 1-9 digits + . / )
			if isBullet, bullet, delim, startNum, markerLen, isEmptyAfter, ok := matchListMarker(tmp, mode); ok {
				paraOpen := allMatched && container.kind == bkParagraph
				canInterrupt := true
				if paraOpen {
					if isEmptyAfter {
						canInterrupt = false
					} else if !isBullet && startNum != 1 {
						canInterrupt = false
					}
				}
				if canInterrupt {
					closeForOpener(curLine, true)
					if mode.pmdMode && countDepth(stack) >= maxBlockDepth {
						res.err = parser.NewError(curLine, "too-deep", "blocks nested too deeply")
						return res
					}
					cur = tmp
					cur.advanceBytes(markerLen)
					afterSpaces := cur.indentWidth()
					var contentIndent int
					if cur.isBlank() {
						contentIndent = ind + markerLen + 1
						cur.skipAllSpaces()
					} else if afterSpaces >= 5 {
						contentIndent = ind + markerLen + 1
						cur.advanceSpaces(1)
					} else {
						contentIndent = ind + markerLen + max(afterSpaces, 1)
						cur.advanceSpaces(afterSpaces)
					}

					// Reuse open list if same marker/delim; otherwise close it so the new list is a sibling.
					var list *openBlock
					parent := lastOpen()
					if parent.kind == bkList {
						if (isBullet && !parent.hasStart && parent.bullet == bullet) ||
							(!isBullet && parent.hasStart && parent.delim == delim) {
							list = parent
						} else {
							closeUnmatched(len(stack)-1, curLine)
							parent = lastOpen()
						}
					}
					if list == nil {
						list = &openBlock{
							kind:     bkList,
							line:     curLine,
							open:     true,
							hasStart: !isBullet,
							start:    startNum,
							bullet:   bullet,
							delim:    delim,
							lastLine: curLine,
						}
						addChild(parent, list, curLine)
					}

					item := &openBlock{
						kind:       bkItem,
						line:       curLine,
						open:       true,
						itemIndent: contentIndent,
						lastLine:   curLine,
					}
					// GFM task list box check.
					if mode.gfmTasklist {
						rem := cur.rest()
						if checked, skip, hasBox := matchTaskBox(rem, mode.pmdMode); hasBox {
							item.hasBox = true
							item.boxChecked = checked
							cur.advanceBytes(skip)
							if cur.isBlank() {
								cur.skipAllSpaces()
							} else if !mode.pmdMode {
								// In pulldown-cmark, text immediately after a task box starts a paragraph.
								addChild(list, item, curLine)
								p := &openBlock{
									kind:     bkParagraph,
									line:     curLine,
									open:     true,
									lines:    []string{cur.restTrimmed()},
									lastLine: curLine,
								}
								addChild(item, p, curLine)
								goto nextLine
							}
						}
					}
					addChild(list, item, curLine)
					matched = len(stack)
					allMatched = true
					container = item
					continue
				}
			}
			break
		}

		// Handle remaining text on line.
		if !allMatched && !cur.isBlank() && lastOpen().kind == bkParagraph {
			// Lazy paragraph continuation!
			p := lastOpen()
			p.lines = append(p.lines, cur.restTrimmed())
			p.lastLine = curLine
			continue
		}

		// Close any unmatched blocks.
		closeUnmatched(matched, curLine)

		if cur.isBlank() {
			// Track blank line on parent item/list.
			if len(stack) > 1 {
				lastOpen().lastLineBlank = true
			}
			continue
		}

		// A list container can only hold list items.
		for lastOpen().kind == bkList {
			closeUnmatched(len(stack)-1, curLine)
		}

		if lastOpen().kind == bkParagraph {
			p := lastOpen()
			p.lines = append(p.lines, cur.restTrimmed())
			p.lastLine = curLine
		} else {
			p := &openBlock{
				kind:     bkParagraph,
				line:     curLine,
				open:     true,
				lines:    []string{cur.restTrimmed()},
				lastLine: curLine,
			}
			addChild(lastOpen(), p, curLine)
		}

	nextLine:
	}

	closeUnmatched(1, startLine+len(rawLines))
	finalize(root, startLine+len(rawLines))

	// Phase 2: convert openBlocks to parser.Blocks, parsing all inlines with
	// the complete defStore and footnote map.
	inOpts := inlineOptions{
		pmdMode:   mode.pmdMode,
		gfmStrike: mode.gfmStrike,
		footnotes: res.footnotes,
	}
	res.blocks = convertBlocks(root.children, res.defs, inOpts, false)
	return res
}

func convertBlocks(nodes []*openBlock, defs *defStore, opts inlineOptions, inTable bool) []parser.Block {
	var out []parser.Block
	for _, n := range nodes {
		switch n.kind {
		case bkParagraph:
			if len(n.lines) == 0 || (len(n.lines) == 1 && n.lines[0] == "") {
				continue
			}
			in := parseInlines(n.lines[0], defs, opts)
			out = append(out, parser.Block{
				Line:    n.line,
				Kind:    parser.BlockParagraph,
				Content: in,
			})

		case bkHeading:
			raw := ""
			if len(n.lines) > 0 {
				raw = n.lines[0]
			}
			in := parseInlines(raw, defs, opts)
			attrs := n.attrs
			if opts.pmdMode {
				var stripped string
				stripped, attrs = splitTrailingAttrs(raw)
				if attrs.HasID || len(attrs.Classes) > 0 || len(attrs.Pairs) > 0 {
					in = parseInlines(stripped, defs, opts)
				}
			} else {
				attrs = extractHeadingTrailingAttrs(in, n.rawHeading)
			}
			out = append(out, parser.Block{
				Line:    n.line,
				Kind:    parser.BlockHeading,
				Level:   n.level,
				Attrs:   attrs,
				Content: in,
			})

		case bkFencedCode:
			info := ucd16.Unescape(strings.TrimSpace(n.fenceInfo))
			text := strings.Join(n.lines, "\n")
			if opts.pmdMode {
				text = unescapePMDMarkers(text)
			}
			out = append(out, parser.Block{
				Line: n.line,
				Kind: parser.BlockCode,
				Info: info,
				Text: text,
				Open: !n.fenceClose && opts.pmdMode,
			})

		case bkIndentedCode:
			out = append(out, parser.Block{
				Line: n.line,
				Kind: parser.BlockCode,
				Text: strings.Join(n.lines, "\n"),
			})

		case bkHTML:
			if len(n.lines) == 0 {
				continue
			}
			out = append(out, parser.Block{
				Line: n.line,
				Kind: parser.BlockHTML,
				Text: strings.Join(n.lines, "\n"),
			})

		case bkRule:
			out = append(out, parser.Block{
				Line: n.line,
				Kind: parser.BlockRule,
			})

		case bkQuote:
			out = append(out, parser.Block{
				Line:     n.line,
				Kind:     parser.BlockQuote,
				Children: convertBlocks(n.children, defs, opts, false),
			})

		case bkDirective:
			out = append(out, parser.Block{
				Line:     n.line,
				Kind:     parser.BlockDirective,
				Name:     n.dirName,
				Attrs:    n.attrs,
				Children: convertBlocks(n.children, defs, opts, n.inTable),
			})

		case bkFootnote:
			children := convertBlocks(n.children, defs, opts, false)
			mark := parser.Inline{Kind: parser.InlineText, Text: "[" + n.fnLabel + "] "}
			if len(children) > 0 && children[0].Kind == parser.BlockParagraph {
				children[0].Content = slices.Insert(children[0].Content, 0, mark)
			} else {
				children = slices.Insert(children, 0, parser.Block{
					Line:    n.line,
					Kind:    parser.BlockParagraph,
					Content: []parser.Inline{mark},
				})
			}
			out = append(out, parser.Block{
				Line: n.line,
				Kind: parser.BlockDirective,
				Name: "footnote",
				Attrs: parser.Attrs{
					HasID: true,
					ID:    footnoteID(n.fnLabel),
				},
				Children: children,
			})

		case bkList:
			items := make([][]parser.Block, 0, len(n.children))
			var ticked []*bool
			hasAnyBox := false
			for _, it := range n.children {
				items = append(items, convertBlocks(it.children, defs, opts, false))
				if it.hasBox {
					hasAnyBox = true
					v := it.boxChecked
					ticked = append(ticked, &v)
				} else {
					ticked = append(ticked, nil)
				}
			}
			if !hasAnyBox {
				ticked = nil
			}
			out = append(out, parser.Block{
				Line:     n.line,
				Kind:     parser.BlockList,
				HasStart: n.hasStart,
				Start:    n.start,
				Items:    items,
				Ticked:   ticked,
			})

		case bkTable:
			cols := len(n.tableAlign)
			head := make([]parser.TableRow, len(n.tableHead))
			for i, r := range n.tableHead {
				head[i] = finishTableRow(r, cols, defs, opts, inTable)
			}
			rows := make([]parser.TableRow, len(n.tableRows))
			for i, r := range n.tableRows {
				rows[i] = finishTableRow(r, cols, defs, opts, inTable)
			}
			out = append(out, parser.Block{
				Line:  n.line,
				Kind:  parser.BlockTable,
				Align: n.tableAlign,
				Head:  head,
				Rows:  rows,
				Bare:  n.tableBare,
			})
		}
	}
	return out
}

func finishTableRow(r parser.TableRow, cols int, defs *defStore, opts inlineOptions, inTable bool) parser.TableRow {
	cells := make([]parser.Cell, cols)
	for j := range cols {
		if j < len(r.Cells) {
			raw := ""
			if len(r.Cells[j].Content) > 0 {
				raw = r.Cells[j].Content[0].Text
			}
			in := parseInlines(raw, defs, opts)
			unescapeCodePipes(in)
			plain := len(in) == 0 || (len(in) == 1 && in[0].Kind == parser.InlineText && in[0].Text == raw)
			cell := parser.Cell{Content: in, Plain: plain}
			if inTable && plain {
				if txt, ok := cell.Text(); ok {
					if txt == "<" {
						cell.Join = parser.JoinBefore
						cell.Content = nil
					} else if txt == "^" {
						cell.Join = parser.JoinAbove
						cell.Content = nil
					}
				}
			}
			cells[j] = cell
		} else {
			cells[j] = parser.Cell{Plain: true}
		}
	}
	return parser.TableRow{
		Line:    r.Line,
		Attrs:   r.Attrs,
		Cells:   cells,
		Written: r.Written,
		Bare:    r.Bare,
	}
}

func unescapeCodePipes(inlines []parser.Inline) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case parser.InlineCode:
			in.Text = strings.ReplaceAll(in.Text, `\|`, "|")
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			unescapeCodePipes(in.Content)
		}
	}
}

func unescapePMDMarkers(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, `\`) && strings.HasPrefix(strings.TrimLeft(line, `\`), "%PMD:") {
			lines[i] = line[1:]
		}
	}
	return strings.Join(lines, "\n")
}

func extractHeadingTrailingAttrs(inlines []parser.Inline, source string) parser.Attrs {
	if len(inlines) == 0 {
		return parser.Attrs{}
	}
	last := &inlines[len(inlines)-1]
	if last.Kind != parser.InlineText || !strings.HasSuffix(last.Text, "}") {
		return parser.Attrs{}
	}
	text := last.Text
	for i := range len(text) {
		if text[i] != '{' {
			continue
		}
		block := text[i:]
		attrs, ok := parseAttrs(block)
		if !ok || attrs.IsEmpty() {
			continue
		}
		written := false
		for line := range strings.SplitSeq(source, "\n") {
			trimmed := strings.TrimRight(line, " \t")
			if before, has := strings.CutSuffix(trimmed, block); has && strings.HasSuffix(before, " ") {
				written = true
				break
			}
		}
		if written {
			last.Text = text[:i]
			return attrs
		}
	}
	return parser.Attrs{}
}

// --- Block syntax matchers ---

func isFrontMatterDelim(line, delim string) bool {
	if !strings.HasPrefix(line, delim) {
		return false
	}
	return strings.Trim(line[len(delim):], " \t") == ""
}

func footnoteID(label string) string {
	var b strings.Builder
	b.WriteString("fn-")
	for _, ch := range label {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			b.WriteRune(ch)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func matchFootnoteDef(r string) (label, rest string, ok bool) {
	if !strings.HasPrefix(r, "[^") {
		return "", "", false
	}
	closeIdx := strings.Index(r[2:], "]:")
	if closeIdx <= 0 {
		return "", "", false
	}
	label = r[2 : 2+closeIdx]
	if strings.ContainsAny(label, "[\n") {
		return "", "", false
	}
	return label, r[2+closeIdx+2:], true
}

func parseDirectiveHeader(rest string) (name string, attrs parser.Attrs, ok bool) {
	rest = strings.TrimSpace(rest)
	n := directiveNameLen(rest)
	if n == 0 {
		return "", parser.Attrs{}, false
	}
	name = rest[:n]
	after := strings.TrimSpace(rest[n:])
	if after == "" {
		return name, parser.Attrs{}, true
	}
	attrs, ok = parseAttrs(after)
	return name, attrs, ok
}

func matchATXHeading(r string) (level uint8, content, rawHead string, ok bool) {
	hashes := 0
	for hashes < len(r) && r[hashes] == '#' {
		hashes++
	}
	if hashes < 1 || hashes > 6 {
		return 0, "", "", false
	}
	after := r[hashes:]
	if after != "" && after[0] != ' ' && after[0] != '\t' {
		return 0, "", "", false
	}
	content = strings.TrimLeft(after, " \t")
	rawHead = content
	// Strip optional closing sequence of '#'.
	trimmed := strings.TrimRight(content, " \t")
	end := len(trimmed)
	for end > 0 && trimmed[end-1] == '#' {
		end--
	}
	if end < len(trimmed) && (end == 0 || trimmed[end-1] == ' ' || trimmed[end-1] == '\t') {
		content = strings.TrimRight(trimmed[:end], " \t")
	} else {
		content = trimmed
	}
	return uint8(hashes), content, rawHead, true
}

func matchSetextUnderline(r string) (uint8, bool) {
	if len(r) == 0 || (r[0] != '=' && r[0] != '-') {
		return 0, false
	}
	ch := r[0]
	i := 0
	for i < len(r) && r[i] == ch {
		i++
	}
	if strings.Trim(r[i:], " \t") != "" {
		return 0, false
	}
	if ch == '=' {
		return 1, true
	}
	return 2, true
}

func matchFenceOpen(r string) (char byte, length int, info string, ok bool) {
	if len(r) < 3 || (r[0] != '`' && r[0] != '~') {
		return 0, 0, "", false
	}
	ch := r[0]
	n := 0
	for n < len(r) && r[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	info = strings.Trim(r[n:], " \t")
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", false
	}
	return ch, n, info, true
}

func isFenceClose(r string, ch byte, minLen int) bool {
	n := 0
	for n < len(r) && r[n] == ch {
		n++
	}
	return n >= minLen && strings.Trim(r[n:], " \t") == ""
}

func isThematicBreak(r string) bool {
	if len(r) < 3 {
		return false
	}
	var mark byte
	count := 0
	for i := range len(r) {
		b := r[i]
		if b == ' ' || b == '\t' {
			continue
		}
		if mark == 0 {
			if b != '-' && b != '_' && b != '*' {
				return false
			}
			mark = b
			count = 1
		} else if b == mark {
			count++
		} else {
			return false
		}
	}
	return count >= 3
}

func matchListMarker(cur cursor, mode parseMode) (isBullet bool, bullet, delim byte, start uint64, markerLen int, emptyAfter bool, ok bool) {
	r := cur.rest()
	if r == "" {
		return false, 0, 0, 0, 0, false, false
	}
	if r[0] == '-' || r[0] == '+' || r[0] == '*' {
		if len(r) > 1 && r[1] != ' ' && r[1] != '\t' {
			return false, 0, 0, 0, 0, false, false
		}
		empty := strings.Trim(r[1:], " \t") == ""
		return true, r[0], 0, 0, 1, empty, true
	}
	digits := 0
	for digits < len(r) && r[digits] >= '0' && r[digits] <= '9' {
		digits++
	}
	if digits < 1 || digits > 9 || digits >= len(r) {
		return false, 0, 0, 0, 0, false, false
	}
	d := r[digits]
	if d != '.' && d != ')' {
		return false, 0, 0, 0, 0, false, false
	}
	if digits+1 < len(r) && r[digits+1] != ' ' && r[digits+1] != '\t' {
		return false, 0, 0, 0, 0, false, false
	}
	n, err := strconv.ParseUint(r[:digits], 10, 64)
	if err != nil {
		return false, 0, 0, 0, 0, false, false
	}
	empty := strings.Trim(r[digits+1:], " \t") == ""
	return false, 0, d, n, digits + 1, empty, true
}

func matchTaskBox(r string, pmdMode bool) (checked bool, skip int, ok bool) {
	if len(r) < 3 || r[0] != '[' || r[2] != ']' {
		return false, 0, false
	}
	switch r[1] {
	case ' ', '\t':
		checked = false
	case 'x', 'X':
		checked = true
	default:
		return false, 0, false
	}
	if len(r) == 3 {
		return checked, 3, true
	}
	if r[3] == ' ' || r[3] == '\t' {
		skip = 4
		for skip < len(r) && (r[skip] == ' ' || r[skip] == '\t') {
			skip++
		}
		return checked, skip, true
	}
	return false, 0, false
}

type parsedTableRow struct {
	line     int
	attrs    parser.Attrs
	rawCells []string
	hasPipe  bool
	bare     bool
}

func splitTableRow(t string) parsedTableRow {
	t = strings.Trim(t, " \t")
	opened := strings.HasPrefix(t, "|")
	var cells []string
	start := 0
	if opened {
		start = 1
	}
	hasPipe := opened
	i := start
	for i < len(t) {
		switch t[i] {
		case '\\':
			i += 2
		case '|':
			cells = append(cells, strings.Trim(t[start:i], " \t"))
			hasPipe = true
			start = i + 1
			i++
			rest := strings.TrimLeft(t[start:], " \t")
			if strings.HasPrefix(rest, "{") {
				if attrs, ok := parseAttrs(rest); ok {
					return parsedTableRow{
						attrs:    attrs,
						rawCells: cells,
						hasPipe:  hasPipe,
						bare:     !opened,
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
	return parsedTableRow{
		rawCells: cells,
		hasPipe:  hasPipe,
		bare:     !(opened && closed && len(t) > 1),
	}
}

func parseTableRow(line int, t string, colCount int, mode parseMode) parser.TableRow {
	pr := splitTableRow(t)
	cells := make([]parser.Cell, len(pr.rawCells))
	for i, s := range pr.rawCells {
		cells[i] = parser.Cell{
			Content: []parser.Inline{{Kind: parser.InlineText, Text: s}},
		}
	}
	var written *int
	if len(pr.rawCells) != colCount {
		w := len(pr.rawCells)
		written = &w
	}
	return parser.TableRow{
		Line:    line,
		Attrs:   pr.attrs,
		Cells:   cells,
		Written: written,
		Bare:    pr.bare,
	}
}

func parseDelimiterRow(t string) ([]parser.Align, bool, bool) {
	if !strings.ContainsRune(t, '|') {
		return nil, false, false
	}
	for i := range len(t) {
		switch t[i] {
		case '|', '-', ':', ' ', '\t':
		default:
			return nil, false, false
		}
	}
	pr := splitTableRow(t)
	if !pr.hasPipe || len(pr.rawCells) == 0 || !pr.attrs.IsEmpty() {
		return nil, false, false
	}
	align := make([]parser.Align, len(pr.rawCells))
	for i, cell := range pr.rawCells {
		left := strings.HasPrefix(cell, ":")
		right := len(cell) > 1 && strings.HasSuffix(cell, ":")
		start := 0
		if left {
			start = 1
		}
		end := len(cell)
		if right {
			end--
		}
		dashes := cell[start:end]
		if len(dashes) == 0 || !allByte(dashes, '-') {
			return nil, false, false
		}
		switch {
		case left && right:
			align[i] = parser.AlignCenter
		case left:
			align[i] = parser.AlignLeft
		case right:
			align[i] = parser.AlignRight
		default:
			align[i] = parser.AlignNone
		}
	}
	return align, pr.bare, true
}

func isBlockStartInterruptingTable(r string, mode parseMode) bool {
	if r == "" {
		return true
	}
	if r[0] == '>' || isThematicBreak(r) {
		return true
	}
	if _, _, _, ok := matchATXHeading(r); ok {
		return true
	}
	if _, _, _, ok := matchFenceOpen(r); ok {
		return true
	}
	if mode.pmdMode && (strings.HasPrefix(r, "::: ") || strings.HasPrefix(r, ":: ") || r == ":::") {
		return true
	}
	if h := htmlBlockStart(r); h != htmlEndNone && h != htmlEndBlankNoParaInt {
		return true
	}
	return false
}

func insideDirective(stack []*openBlock) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].kind == bkDirective {
			return true
		}
	}
	return false
}

func hasInnerDirectiveOrVerbatim(stack []*openBlock) bool {
	for _, b := range stack {
		if b.kind == bkDirective || b.kind == bkFencedCode || b.kind == bkIndentedCode || b.kind == bkHTML {
			return true
		}
	}
	return false
}

func countDepth(stack []*openBlock) int {
	n := 0
	for _, b := range stack {
		if b.kind == bkQuote || b.kind == bkItem || b.kind == bkDirective {
			n++
		}
	}
	return n
}

func computeListTight(list *openBlock) bool {
	for idx, item := range list.children {
		if idx > 0 && item.lastLineBlank {
			// Check if previous item ended with blank line separating items.
		}
		for cIdx, child := range item.children {
			if cIdx > 0 && child.line > item.children[cIdx-1].lastLine+1 {
				return false
			}
		}
		if idx > 0 && item.line > list.children[idx-1].lastLine+1 {
			return false
		}
	}
	return true
}
