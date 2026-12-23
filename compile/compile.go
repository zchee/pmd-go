package compile

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/mdlex"
	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
)

// Origin identifies which input file a relative path belongs to.
type Origin uint8

const (
	OriginMarkdown Origin = iota
	OriginStyle
)

// Load reads the bytes at path relative to origin.
type Load func(origin Origin, path string) ([]byte, error)

// Sources provides optional stylesheet override and asset loader for Compile.
type Sources struct {
	Style *string
	Load  Load
}

type linePair struct {
	written  int
	markdown int
}

// Compiled is the output of Compile together with notes and line mappings.
type Compiled struct {
	Text    string
	Notes   []Note
	lines   []linePair
	bodyEnd int
}

// MarkdownLine returns the 1-based Markdown line corresponding to a 1-based
// line in the compiled PMD body.
func (c *Compiled) MarkdownLine(line int) (int, bool) {
	before, _ := slices.BinarySearchFunc(c.lines, line, func(p linePair, target int) int {
		if p.written <= target {
			return -1
		}
		return 1
	})
	if before == 0 || line >= c.bodyEnd {
		return 0, false
	}
	return c.lines[before-1].markdown, true
}

// Error reports why a Markdown document could not be compiled.
type Error struct {
	Line *int
	Text string
}

// Error formats the error identically to pmd-compile's Display.
func (e *Error) Error() string {
	if e.Line != nil {
		return fmt.Sprintf("%d: %s", *e.Line, e.Text)
	}
	return e.Text
}

type assetKind uint8

const (
	assetKindImage assetKind = iota
	assetKindFont
)

type embeddedAsset struct {
	id        string
	mediaType string
	isText    bool
	text      string
	bytes     []byte
}

type assetKey struct {
	isStyle bool
	path    string
}

type assetStore struct {
	list  []embeddedAsset
	paths map[assetKey]string
}

func newAssetStore() *assetStore {
	return &assetStore{paths: make(map[assetKey]string)}
}

func (a *assetStore) uniqueID(name string) string {
	stem := name
	if idx := strings.LastIndexAny(stem, `/\`); idx >= 0 {
		stem = stem[idx+1:]
	}
	if before, _, ok := strings.CutLast(stem, "."); ok {
		stem = before
	}
	var b strings.Builder
	for _, ch := range stem {
		lo := unicode.ToLower(ch)
		if (lo >= 'a' && lo <= 'z') || (lo >= '0' && lo <= '9') || lo == '.' || lo == '_' || lo == '-' {
			b.WriteRune(lo)
		} else {
			b.WriteByte('-')
		}
	}
	id := strings.Trim(b.String(), "-._")
	if id == "" {
		id = "file"
	}
	taken := func(candidate string) bool {
		return slices.ContainsFunc(a.list, func(x embeddedAsset) bool { return x.id == candidate })
	}
	unique := id
	count := 1
	for taken(unique) {
		count++
		unique = fmt.Sprintf("%s-%d", id, count)
	}
	return unique
}

func (a *assetStore) embed(sources Sources, origin Origin, path string, kind assetKind) (string, error) {
	key := assetKey{isStyle: origin == OriginStyle, path: path}
	if id, ok := a.paths[key]; ok {
		return id, nil
	}
	if sources.Load == nil {
		return "", fmt.Errorf("`%s`: no loader provided", path)
	}
	data, err := sources.Load(origin, path)
	if err != nil {
		return "", fmt.Errorf("`%s`: %s", path, err.Error())
	}
	var family, wanted string
	switch kind {
	case assetKindImage:
		family, wanted = "image/", "a PNG, JPEG or SVG image"
	case assetKindFont:
		family, wanted = "font/", "a TrueType or OpenType font"
	}
	mt := sniffMediaType(data)
	if !strings.HasPrefix(mt, family) {
		return "", fmt.Errorf("`%s` is not %s", path, wanted)
	}
	asset := embeddedAsset{
		id:        a.uniqueID(path),
		mediaType: mt,
	}
	if mt == "image/svg+xml" {
		if !utf8.Valid(data) {
			return "", fmt.Errorf("`%s` is not UTF-8", path)
		}
		text := normalizeNewlines(string(data))
		hasMarker := false
		for line := range strings.SplitSeq(text, "\n") {
			if strings.HasPrefix(line, "%PMD:") {
				hasMarker = true
				break
			}
		}
		if hasMarker {
			asset.bytes = data
		} else {
			asset.isText = true
			asset.text = strings.TrimRight(text, "\n")
		}
	} else {
		asset.bytes = data
	}
	a.list = append(a.list, asset)
	a.paths[key] = asset.id
	return asset.id, nil
}

func sniffMediaType(data []byte) string {
	switch {
	case len(data) >= 4 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G':
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 4 && ((data[0] == 0 && data[1] == 1 && data[2] == 0 && data[3] == 0) ||
		string(data[:4]) == "true"):
		return "font/ttf"
	case len(data) >= 4 && string(data[:4]) == "OTTO":
		return "font/otf"
	case utf8.Valid(data) && bytes.Contains(data, []byte("<svg")):
		return "image/svg+xml"
	default:
		return ""
	}
}

func normalizeNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func normalizeInput(s string) string {
	s = normalizeNewlines(s)
	if strings.ContainsRune(s, '\x00') {
		s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	}
	return s
}

// Compile compiles a Markdown document into a strict, valid PMD 0.1 document.
func Compile(source string, sources Sources) (*Compiled, error) {
	if !utf8.ValidString(source) {
		return nil, &Error{Text: "the Markdown input is not valid UTF-8"}
	}
	if sources.Style != nil && !utf8.ValidString(*sources.Style) {
		return nil, &Error{Text: "the style sheet is not valid UTF-8"}
	}
	markdown := normalizeInput(source)
	md := readMarkdown(markdown)
	notes := md.notes

	assets := newAssetStore()
	targets := targetRewriter{
		sources: sources,
		assets:  assets,
		anchors: collectAnchors(md.blocks),
		named:   collectNamed(md.blocks),
		notes:   &notes,
	}
	blocks, err := targets.blocks(md.blocks)
	if err != nil {
		return nil, err
	}
	blocks = Tidy(blocks)
	anchorIdx := 0
	nameHeadings(blocks, targets.anchors, &anchorIdx)

	var meta []parser.Entry
	if md.hasFront {
		meta = frontMatterMeta(md.frontText, md.frontLine, &notes)
	}
	hasTitle := slices.ContainsFunc(meta, func(e parser.Entry) bool { return e.Key == "title" })
	if !hasTitle {
		if t, ok := firstHeadingTitle(blocks); ok {
			meta = slices.Insert(meta, 0, parser.Entry{Key: "title", Value: t})
		}
	}

	linked := cloneBlocks(blocks)
	var found []Note
	linkAddresses(linked, &found)
	var body string
	wroteWithLinks := false
	if len(found) > 0 {
		if b, uw := WriteBody(linked); uw == nil {
			blocks = linked
			notes = append(notes, found...)
			body = b
			wroteWithLinks = true
		}
	}
	if !wroteWithLinks {
		var err error
		body, err = WriteBody(blocks)
		if err != nil {
			if uw, ok := errors.AsType[*Unwritable](err); ok {
				return nil, &Error{Line: new(uw.Line), Text: uw.Reason}
			}
			return nil, &Error{Text: err.Error()}
		}
	}

	var style string
	var serr error
	if sources.Style != nil {
		style, serr = givenStyle(*sources.Style, sources, assets)
	} else {
		style = builtInStyle(blocks, assets)
	}
	if serr != nil {
		return nil, &Error{Text: serr.Error()}
	}

	var out strings.Builder
	out.WriteString("%PMD-0.1\n%PMD:meta\n")
	for _, e := range meta {
		out.WriteString(e.Key)
		out.WriteString(": ")
		out.WriteString(e.Value)
		out.WriteByte('\n')
	}
	out.WriteString("%PMD:body\n")
	for _, section := range []string{body, "%PMD:style", style} {
		if section != "" {
			out.WriteString(section)
			out.WriteByte('\n')
		}
	}
	for _, asset := range assets.list {
		var encoding, data string
		if asset.isText {
			encoding = "utf8"
			data = asset.text
		} else {
			encoding = "base64"
			data = encodeBase64Lines(asset.bytes)
		}
		fmt.Fprintf(&out, "%%PMD:asset %s %s %s\n", asset.id, asset.mediaType, encoding)
		if data != "" {
			out.WriteString(data)
			out.WriteByte('\n')
		}
	}
	out.WriteString("%PMD:end\n")
	text := out.String()

	var lines []linePair
	var problem *parser.Error
	doc, perr := parser.Parse(text)
	if perr != nil {
		if pe, ok := errors.AsType[*parser.Error](perr); ok {
			problem = pe
		} else {
			return nil, &Error{Text: fmt.Sprintf("the file would not be valid PMD: %v", perr)}
		}
	} else {
		pairLines(doc.Body, blocks, &lines)
		if errs := parser.Check(doc); len(errs) > 0 {
			problem = errs[0]
		}
	}
	slices.SortFunc(lines, func(a, b linePair) int {
		if c := cmp.Compare(a.written, b.written); c != 0 {
			return c
		}
		return cmp.Compare(a.markdown, b.markdown)
	})
	compiled := &Compiled{
		Text:    text,
		lines:   lines,
		bodyEnd: len(meta) + 4 + strings.Count(body, "\n") + 1,
	}
	if problem != nil {
		mdLine, ok := compiled.MarkdownLine(problem.Line)
		var msg string
		var linePtr *int
		if ok {
			msg = fmt.Sprintf("%s [%s]", problem.Message, problem.Code)
			linePtr = new(mdLine)
		} else {
			msg = fmt.Sprintf("the file would not be valid PMD: at its line %s", problem.Error())
		}
		return nil, &Error{Line: linePtr, Text: msg}
	}

	slices.SortStableFunc(notes, func(a, b Note) int {
		return cmp.Compare(a.Line, b.Line)
	})
	notes = slices.Compact(notes)
	compiled.Notes = notes
	return compiled, nil
}

func pairLines(written, markdown []parser.Block, lines *[]linePair) {
	n := min(len(written), len(markdown))
	for i := range n {
		w, m := &written[i], &markdown[i]
		*lines = append(*lines, linePair{written: w.Line, markdown: m.Line})
		switch {
		case (w.Kind == parser.BlockQuote && m.Kind == parser.BlockQuote) ||
			(w.Kind == parser.BlockDirective && m.Kind == parser.BlockDirective):
			pairLines(w.Children, m.Children, lines)
		case w.Kind == parser.BlockList && m.Kind == parser.BlockList:
			k := min(len(w.Items), len(m.Items))
			for j := range k {
				pairLines(w.Items[j], m.Items[j], lines)
			}
		case w.Kind == parser.BlockTable && m.Kind == parser.BlockTable:
			wRows := make([]parser.TableRow, 0, len(w.Head)+len(w.Rows))
			wRows = append(wRows, w.Head...)
			wRows = append(wRows, w.Rows...)
			mRows := make([]parser.TableRow, 0, len(m.Head)+len(m.Rows))
			mRows = append(mRows, m.Head...)
			mRows = append(mRows, m.Rows...)
			k := min(len(wRows), len(mRows))
			for j := range k {
				*lines = append(*lines, linePair{written: wRows[j].Line, markdown: mRows[j].Line})
			}
		}
	}
}

func firstHeadingTitle(blocks []parser.Block) (string, bool) {
	for i := range blocks {
		if blocks[i].Kind == parser.BlockHeading && blocks[i].Level == 1 {
			t := strings.Join(strings.Fields(plainText(blocks[i].Content)), " ")
			if t != "" {
				return t, true
			}
			return "", false
		}
	}
	return "", false
}

const base64Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

func encodeBase64Lines(data []byte) string {
	var out strings.Builder
	out.Grow(len(data)/3*4 + len(data)/57 + 4)
	for index := 0; index*3 < len(data); index++ {
		if index > 0 && index%19 == 0 {
			out.WriteByte('\n')
		}
		start := index * 3
		end := min(start+3, len(data))
		chunk := data[start:end]
		var word uint32
		for _, b := range chunk {
			word = (word << 8) | uint32(b)
		}
		word <<= uint(24 - 8*len(chunk))
		for place := range 4 {
			if place <= len(chunk) {
				out.WriteByte(base64Alphabet[(word>>uint(18-6*place))&63])
			} else {
				out.WriteByte('=')
			}
		}
	}
	return out.String()
}

type headingAnchor struct {
	id    string
	given bool
	used  bool
}

func collectAnchors(blocks []parser.Block) []headingAnchor {
	var out []headingAnchor
	seen := make(map[string]int)
	var collect func(bs []parser.Block)
	collect = func(bs []parser.Block) {
		for i := range bs {
			b := &bs[i]
			switch b.Kind {
			case parser.BlockHeading:
				given := b.Attrs.HasID
				var id string
				if given {
					id = b.Attrs.ID
				} else {
					raw := strings.TrimSpace(strings.ToLower(plainText(b.Content)))
					var slug strings.Builder
					for _, ch := range raw {
						if ucd16.IsAlphanumeric(ch) || ch == ' ' || ch == '-' || ch == '_' {
							if ch == ' ' {
								slug.WriteByte('-')
							} else {
								slug.WriteRune(ch)
							}
						}
					}
					s := slug.String()
					seen[s]++
					if seen[s] == 1 {
						id = s
					} else {
						id = fmt.Sprintf("%s-%d", s, seen[s]-1)
					}
				}
				out = append(out, headingAnchor{id: id, given: given})
			case parser.BlockQuote, parser.BlockDirective:
				collect(b.Children)
			case parser.BlockList:
				for _, item := range b.Items {
					collect(item)
				}
			}
		}
	}
	collect(blocks)

	var givenIDs []string
	for _, a := range out {
		if a.given {
			givenIDs = append(givenIDs, a.id)
		}
	}
	for i := range out {
		if !out[i].given {
			if slices.Contains(givenIDs, out[i].id) || !isAttrName(out[i].id) {
				out[i].id = ""
			}
		}
	}
	return out
}

func collectNamed(blocks []parser.Block) []string {
	var out []string
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockDirective:
			if b.Attrs.HasID {
				out = append(out, b.Attrs.ID)
			}
			out = append(out, collectNamed(b.Children)...)
		case parser.BlockQuote:
			out = append(out, collectNamed(b.Children)...)
		case parser.BlockList:
			for _, item := range b.Items {
				out = append(out, collectNamed(item)...)
			}
		}
	}
	return out
}

func nameHeadings(blocks []parser.Block, anchors []headingAnchor, idx *int) {
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockHeading:
			if *idx < len(anchors) {
				a := anchors[*idx]
				*idx++
				if a.used && !a.given {
					b.Attrs.HasID = true
					b.Attrs.ID = a.id
				}
			}
		case parser.BlockQuote, parser.BlockDirective:
			nameHeadings(b.Children, anchors, idx)
		case parser.BlockList:
			for _, item := range b.Items {
				nameHeadings(item, anchors, idx)
			}
		}
	}
}

type targetRewriter struct {
	sources Sources
	assets  *assetStore
	anchors []headingAnchor
	named   []string
	notes   *[]Note
}

func (t *targetRewriter) note(line int, text string) {
	*t.notes = append(*t.notes, Note{Line: line, Text: text})
}

func (t *targetRewriter) blocks(blocks []parser.Block) ([]parser.Block, error) {
	out := make([]parser.Block, len(blocks))
	for i, blk := range blocks {
		switch blk.Kind {
		case parser.BlockHeading, parser.BlockParagraph:
			in, err := t.inlines(blk.Content, blk.Line, false)
			if err != nil {
				return nil, err
			}
			blk.Content = in
		case parser.BlockQuote, parser.BlockDirective:
			ch, err := t.blocks(blk.Children)
			if err != nil {
				return nil, err
			}
			blk.Children = ch
		case parser.BlockList:
			items := make([][]parser.Block, len(blk.Items))
			for j, item := range blk.Items {
				ch, err := t.blocks(item)
				if err != nil {
					return nil, err
				}
				items[j] = ch
			}
			blk.Items = items
		case parser.BlockTable:
			for r := range blk.Head {
				for c := range blk.Head[r].Cells {
					in, err := t.inlines(blk.Head[r].Cells[c].Content, blk.Head[r].Line, true)
					if err != nil {
						return nil, err
					}
					blk.Head[r].Cells[c].Content = in
				}
			}
			for r := range blk.Rows {
				for c := range blk.Rows[r].Cells {
					in, err := t.inlines(blk.Rows[r].Cells[c].Content, blk.Rows[r].Line, true)
					if err != nil {
						return nil, err
					}
					blk.Rows[r].Cells[c].Content = in
				}
			}
		}
		out[i] = blk
	}
	return out, nil
}

func (t *targetRewriter) inlines(inlines []parser.Inline, line int, isCell bool) ([]parser.Inline, error) {
	out := make([]parser.Inline, 0, len(inlines))
	for _, in := range inlines {
		switch in.Kind {
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineDirective:
			content, err := t.inlines(in.Content, line, isCell)
			if err != nil {
				return nil, err
			}
			in.Content = content
			out = append(out, in)
		case parser.InlineCode:
			if isCell && strings.Contains(strings.ReplaceAll(in.Text, `\\`, ""), `\|`) {
				t.note(line, "a code span with `\\|` in a table cell is written as text")
				out = append(out, parser.Inline{Kind: parser.InlineText, Text: in.Text})
			} else {
				out = append(out, in)
			}
		case parser.InlineLink:
			content, err := t.inlines(in.Content, line, isCell)
			if err != nil {
				return nil, err
			}
			var kept bool
			if id, ok := strings.CutPrefix(in.Target, "#"); ok {
				if slices.Contains(t.named, id) {
					kept = true
				} else if id != "" {
					for i := range t.anchors {
						if t.anchors[i].id == id {
							t.anchors[i].used = true
							kept = true
							break
						}
					}
				}
			} else {
				kept = hasURLScheme(in.Target)
			}
			if kept {
				in.Content = content
				out = append(out, in)
				continue
			}
			why := "a PMD file has nothing to resolve a relative link against"
			if strings.HasPrefix(in.Target, "#") {
				why = "no heading has that name"
			}
			t.note(line, fmt.Sprintf("the link to `%s` is left as its text: %s", in.Target, why))
			out = append(out, content...)
		case parser.InlineImage:
			switch {
			case strings.HasPrefix(in.Target, "asset:"):
				out = append(out, in)
			case hasURLScheme(in.Target):
				t.note(line, fmt.Sprintf("the image at `%s` is not in a file to embed: it is left as a link", in.Target))
				shown := in.Alt
				if strings.TrimSpace(shown) == "" {
					shown = in.Target
				}
				out = append(out, parser.Inline{
					Kind:    parser.InlineLink,
					Target:  in.Target,
					Title:   in.Title,
					Content: []parser.Inline{{Kind: parser.InlineText, Text: shown}},
				})
			default:
				path := percentDecode(in.Target)
				id, err := t.assets.embed(t.sources, OriginMarkdown, path, assetKindImage)
				if err != nil {
					return nil, &Error{Line: new(line), Text: "image " + err.Error()}
				}
				out = append(out, parser.Inline{
					Kind:   parser.InlineImage,
					Target: "asset:" + id,
					Title:  in.Title,
					Alt:    in.Alt,
				})
			}
		default:
			out = append(out, in)
		}
	}
	return out, nil
}

func linkAddresses(blocks []parser.Block, notes *[]Note) {
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockHeading, parser.BlockParagraph:
			b.Content = linkInlines(b.Content, b.Line, notes)
		case parser.BlockQuote, parser.BlockDirective:
			linkAddresses(b.Children, notes)
		case parser.BlockList:
			for _, item := range b.Items {
				linkAddresses(item, notes)
			}
		case parser.BlockTable:
			for r := range b.Head {
				for c := range b.Head[r].Cells {
					b.Head[r].Cells[c].Content = linkInlines(b.Head[r].Cells[c].Content, b.Head[r].Line, notes)
				}
			}
			for r := range b.Rows {
				for c := range b.Rows[r].Cells {
					b.Rows[r].Cells[c].Content = linkInlines(b.Rows[r].Cells[c].Content, b.Rows[r].Line, notes)
				}
			}
		}
	}
}

func linkInlines(content []parser.Inline, line int, notes *[]Note) []parser.Inline {
	out := make([]parser.Inline, 0, len(content))
	starts := true
	for _, in := range content {
		after := in.Kind == parser.InlineSoftBreak ||
			in.Kind == parser.InlineHardBreak ||
			in.Kind == parser.InlineEmph ||
			in.Kind == parser.InlineStrong ||
			in.Kind == parser.InlineStrike
		switch in.Kind {
		case parser.InlineText:
			at := 0
			for _, addr := range Addresses(in.Text, starts) {
				if addr.Start > at {
					out = append(out, parser.Inline{Kind: parser.InlineText, Text: in.Text[at:addr.Start]})
				}
				found := in.Text[addr.Start:addr.End]
				*notes = append(*notes, Note{
					Line: line,
					Text: fmt.Sprintf("the address `%s` is written as a link", found),
				})
				out = append(out, parser.Inline{
					Kind:    parser.InlineLink,
					Target:  addr.Target,
					Content: []parser.Inline{{Kind: parser.InlineText, Text: found}},
				})
				at = addr.End
			}
			if at < len(in.Text) {
				out = append(out, parser.Inline{Kind: parser.InlineText, Text: in.Text[at:]})
			}
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike:
			in.Content = linkInlines(in.Content, line, notes)
			out = append(out, in)
		default:
			out = append(out, in)
		}
		starts = after
	}
	return out
}

func isAttrName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !mdlex.IsASCIIAlnum(b) && b != '-' && b != '_' && b != ':' {
			return false
		}
	}
	return true
}

func hasURLScheme(target string) bool {
	scheme, _, ok := strings.Cut(target, ":")
	if !ok || scheme == "" || !mdlex.IsASCIIAlpha(scheme[0]) {
		return false
	}
	for i := range len(scheme) {
		b := scheme[i]
		if !mdlex.IsASCIIAlnum(b) && b != '+' && b != '.' && b != '-' {
			return false
		}
	}
	return true
}

func percentDecode(path string) string {
	out := make([]byte, 0, len(path))
	for i := 0; i < len(path); {
		if path[i] == '%' && i+2 < len(path) {
			if val, err := strconv.ParseUint(path[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(val))
				i += 3
				continue
			}
		}
		out = append(out, path[i])
		i++
	}
	if utf8.Valid(out) {
		return string(out)
	}
	return path
}
