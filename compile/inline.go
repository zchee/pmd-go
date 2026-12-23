package compile

import (
	"strings"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/mdlex"
	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
)

const maxInlineDepth = 32

type defStore struct {
	list  []parser.Definition
	first map[string]int
}

func newDefStore() *defStore {
	return &defStore{first: make(map[string]int)}
}

func (d *defStore) get(label string) (string, string, bool) {
	if len(label) > 4*mdlex.MaxLabelChars {
		return "", "", false
	}
	idx, ok := d.first[mdlex.NormalizeLabel(label)]
	if !ok {
		return "", "", false
	}
	d.list[idx].Used = true
	return d.list[idx].Target, d.list[idx].Title, true
}

func (d *defStore) leading(text string, line int) int {
	at := 0
	for {
		label, target, title, end, ok := mdlex.ParseDefinition(text, at)
		if !ok {
			break
		}
		key := mdlex.NormalizeLabel(label)
		first := 0
		if idx, exists := d.first[key]; exists {
			first = d.list[idx].Line
		} else {
			d.first[key] = len(d.list)
		}
		d.list = append(d.list, parser.Definition{
			Line:   line,
			Name:   label,
			Target: target,
			Title:  title,
			First:  first,
		})
		line += strings.Count(text[at:end], "\n")
		at = end
	}
	return at
}

type inlineNodeKind uint8

const (
	nodeInline inlineNodeKind = iota
	nodeDelim
	nodeOpen
)

type openerKind uint8

const (
	openLink openerKind = iota
	openImage
)

type inlineNode struct {
	kind     inlineNodeKind
	inline   parser.Inline
	depth    uint8
	ch       byte
	count    int
	orig     int
	canOpen  bool
	canClose bool
	opener   openerKind
}

func (n inlineNode) openerLiteral() string {
	if n.opener == openImage {
		return "!["
	}
	return "["
}

type bracketEntry struct {
	node    int
	from    int
	holds   bool
	deepest uint8
}

type inlineOptions struct {
	gfmStrike bool
	footnotes map[string]string // raw label -> directive id
}

func parseInlines(src string, defs *defStore, opts inlineOptions) []parser.Inline {
	var nodes []inlineNode
	var brackets []bracketEntry
	around := 0
	var text strings.Builder
	textTrimFloor := 0
	var noCloser []bool
	var missing mdlex.HTMLMissing
	pos := 0

	flushText := func() {
		if text.Len() > 0 {
			nodes = append(nodes, inlineNode{
				kind:   nodeInline,
				inline: parser.Inline{Kind: parser.InlineText, Text: text.String()},
			})
			text.Reset()
			textTrimFloor = 0
		}
	}
	pushBreak := func(k parser.InlineKind) {
		flushText()
		nodes = append(nodes, inlineNode{
			kind:   nodeInline,
			inline: parser.Inline{Kind: k},
		})
	}
	opens := func(nodeIdx, from int) {
		if len(brackets) > 0 {
			brackets[len(brackets)-1].holds = true
		}
		brackets = append(brackets, bracketEntry{node: nodeIdx, from: from})
	}
	deepen := func(lvl uint8) {
		if len(brackets) > 0 && lvl > brackets[len(brackets)-1].deepest {
			brackets[len(brackets)-1].deepest = lvl
		}
	}

	for pos < len(src) {
		c := src[pos]
		switch c {
		case '\\':
			if pos+1 < len(src) {
				next := src[pos+1]
				if next == '\n' {
					pushBreak(parser.InlineHardBreak)
					pos += 2
					for pos < len(src) && src[pos] == ' ' {
						pos++
					}
					continue
				}
				if mdlex.IsASCIIPunct(next) {
					text.WriteByte(next)
					textTrimFloor = text.Len()
					pos += 2
					continue
				}
			}
			text.WriteByte('\\')
			pos++

		case '\n':
			s := text.String()
			trimEnd := len(s)
			for trimEnd > textTrimFloor && s[trimEnd-1] == ' ' {
				trimEnd--
			}
			trailing := len(s) - trimEnd
			text.Reset()
			text.WriteString(s[:trimEnd])
			textTrimFloor = min(textTrimFloor, trimEnd)
			if trailing >= 2 {
				pushBreak(parser.InlineHardBreak)
			} else {
				pushBreak(parser.InlineSoftBreak)
			}
			pos++
			for pos < len(src) && src[pos] == ' ' {
				pos++
			}

		case '`':
			end := pos
			for end < len(src) && src[end] == '`' {
				end++
			}
			ticks := end - pos
			if ticks >= len(noCloser) {
				grown := make([]bool, ticks+1)
				copy(grown, noCloser)
				noCloser = grown
			}
			if !noCloser[ticks] {
				if closePos, ok := findCodeClose(src, end, ticks); ok {
					raw := strings.ReplaceAll(src[end:closePos], "\n", " ")
					if len(raw) >= 2 && raw[0] == ' ' && raw[len(raw)-1] == ' ' && strings.Trim(raw, " ") != "" {
						raw = raw[1 : len(raw)-1]
					}
					flushText()
					nodes = append(nodes, inlineNode{
						kind:   nodeInline,
						inline: parser.Inline{Kind: parser.InlineCode, Text: raw},
					})
					pos = closePos + ticks
					continue
				}
				noCloser[ticks] = true
			}
			text.WriteString(src[pos:end])
			pos = end

		case '&':
			if decoded, n, ok := ucd16.Reference(src[pos:]); ok {
				text.WriteString(decoded)
				textTrimFloor = text.Len()
				pos += n
				continue
			}
			text.WriteByte('&')
			pos++

		case '<':
			if addr, n, isMail, ok := matchAutolink(src, pos); ok {
				flushText()
				target := addr
				if isMail {
					target = "mailto:" + addr
				}
				nodes = append(nodes, inlineNode{
					kind: nodeInline,
					inline: parser.Inline{
						Kind:    parser.InlineLink,
						Target:  target,
						Content: []parser.Inline{{Kind: parser.InlineText, Text: addr}},
					},
				})
				pos += n
				continue
			}
			if n, ok := mdlex.HTMLInline(src, pos, &missing); ok {
				flushText()
				nodes = append(nodes, inlineNode{
					kind:   nodeInline,
					inline: parser.Inline{Kind: parser.InlineHTML, Text: src[pos : pos+n]},
				})
				pos += n
				continue
			}
			text.WriteByte('<')
			pos++

		case '*':
			end := pos
			for end < len(src) && src[end] == '*' {
				end++
			}
			flushText()
			bCh, _ := decodeBefore(src, pos)
			aCh, _ := decodeAt(src, end)
			canOpen, canClose := parser.Flanking('*', bCh, aCh)
			nodes = append(nodes, inlineNode{
				kind:     nodeDelim,
				ch:       '*',
				count:    end - pos,
				orig:     end - pos,
				canOpen:  canOpen,
				canClose: canClose,
			})
			pos = end

		case '_':
			end := pos
			for end < len(src) && src[end] == '_' {
				end++
			}
			flushText()
			bCh, _ := decodeBefore(src, pos)
			aCh, _ := decodeAt(src, end)
			canOpen, canClose := parser.Flanking('_', bCh, aCh)
			nodes = append(nodes, inlineNode{
				kind:     nodeDelim,
				ch:       '_',
				count:    end - pos,
				orig:     end - pos,
				canOpen:  canOpen,
				canClose: canClose,
			})
			pos = end

		case '~':
			end := pos
			for end < len(src) && src[end] == '~' {
				end++
			}
			run := end - pos
			if !opts.gfmStrike || run > 2 {
				text.WriteString(src[pos:end])
				pos = end
				continue
			}
			flushText()
			bCh, bHas := decodeBefore(src, pos)
			aCh, aHas := decodeAt(src, end)
			var canOpen, canClose bool
			if run == 1 {
				// Single tilde in GFM uses underscore-like intraword rule.
				canOpen, canClose = parser.Flanking('_', bCh, aCh)
			} else {
				// Double tilde in pulldown-cmark GFM allows opening/closing adjacent to punctuation & word.
				canOpen = aHas && !ucd16.IsWhitespace(aCh)
				canClose = bHas && !ucd16.IsWhitespace(bCh)
			}
			nodes = append(nodes, inlineNode{
				kind:     nodeDelim,
				ch:       '~',
				count:    run,
				orig:     run,
				canOpen:  canOpen,
				canClose: canClose,
			})
			pos = end

		case '!':
			if pos+1 < len(src) && src[pos+1] == '[' {
				flushText()
				opens(len(nodes), pos+2)
				nodes = append(nodes, inlineNode{kind: nodeOpen, opener: openImage})
				pos += 2
				continue
			}
			text.WriteByte('!')
			pos++

		case '[':
			// Footnote reference: [^label]
			if len(opts.footnotes) > 0 && pos+1 < len(src) && src[pos+1] == '^' {
				if closeIdx, ok := findFootnoteClose(src[pos+2:]); ok {
					label := src[pos+2 : pos+2+closeIdx]
					if id, ok := opts.footnotes[label]; ok {
						flushText()
						nodes = append(nodes, inlineNode{
							kind: nodeInline,
							inline: parser.Inline{
								Kind:    parser.InlineLink,
								Target:  "#" + id,
								Content: []parser.Inline{{Kind: parser.InlineText, Text: "[" + label + "]"}},
							},
						})
						pos = pos + 2 + closeIdx + 1
						continue
					}
				}
			}
			flushText()
			opens(len(nodes), pos+1)
			nodes = append(nodes, inlineNode{kind: nodeOpen, opener: openLink})
			pos++

		case ']':
			if len(brackets) == 0 {
				text.WriteByte(']')
				pos++
				continue
			}
			flushText()
			bi := len(brackets) - 1
			br := brackets[bi]
			brackets = brackets[:bi]
			opNode := nodes[br.node]
			isLink := opNode.opener == openLink
			allowed := br.deepest < maxInlineDepth
			if isLink && (bi < around || !allowed) {
				if around > len(brackets) {
					around = len(brackets)
				}
				nodes[br.node] = inlineNode{
					kind:   nodeInline,
					inline: parser.Inline{Kind: parser.InlineText, Text: opNode.openerLiteral()},
				}
				deepen(br.deepest)
				text.WriteByte(']')
				pos++
				continue
			}
			if around > len(brackets) {
				around = len(brackets)
			}

			var matched bool
			var closedInline parser.Inline
			var nextPos int

			switch opNode.opener {
			case openLink, openImage:
				if allowed && pos+1 < len(src) && src[pos+1] == '(' {
					if target, title, endPos, ok := parseInlineLinkTail(src, pos+2); ok {
						inner := resolveEmphasis(nodes[br.node+1:])
						if opNode.opener == openLink {
							closedInline = parser.Inline{
								Kind:    parser.InlineLink,
								Target:  target,
								Title:   title,
								Content: inner,
							}
						} else {
							closedInline = parser.Inline{
								Kind:   parser.InlineImage,
								Target: target,
								Title:  title,
								Alt:    plainText(inner),
							}
						}
						nextPos = endPos
						matched = true
					}
				}
				if !matched && allowed && defs != nil && len(defs.list) > 0 {
					var refLabel string
					var refEnd int
					hasRef := false
					if pos+1 < len(src) && src[pos+1] == '[' {
						if pos+2 < len(src) && src[pos+2] == ']' {
							// Collapsed reference link: [foo][]
							if !br.holds {
								refLabel = src[br.from:pos]
								refEnd = pos + 3
								hasRef = true
							}
						} else if lEnd, lok := mdlex.LabelAt(src, pos+1); lok {
							// Full reference link: [foo][bar]
							refLabel = src[pos+2 : lEnd-1]
							refEnd = lEnd
							hasRef = true
						}
					} else if !br.holds {
						// Shortcut reference link: [foo]
						refLabel = src[br.from:pos]
						refEnd = pos + 1
						hasRef = true
					}
					if hasRef {
						if target, title, dok := defs.get(refLabel); dok {
							inner := resolveEmphasis(nodes[br.node+1:])
							if opNode.opener == openLink {
								closedInline = parser.Inline{
									Kind:    parser.InlineLink,
									Target:  target,
									Title:   title,
									Content: inner,
								}
							} else {
								closedInline = parser.Inline{
									Kind:   parser.InlineImage,
									Target: target,
									Title:  title,
									Alt:    plainText(inner),
								}
							}
							nextPos = refEnd
							matched = true
						}
					}
				}
			}

			if matched {
				newDepth := br.deepest + 1
				nodes = nodes[:br.node]
				nodes = append(nodes, inlineNode{
					kind:   nodeInline,
					inline: closedInline,
					depth:  newDepth,
				})
				deepen(newDepth)
				if opNode.opener == openLink {
					around = len(brackets)
				}
				pos = nextPos
				continue
			}

			nodes[br.node] = inlineNode{
				kind:   nodeInline,
				inline: parser.Inline{Kind: parser.InlineText, Text: opNode.openerLiteral()},
			}
			deepen(br.deepest)
			text.WriteByte(']')
			pos++

		default:
			text.WriteByte(c)
			pos++
		}
	}

	flushText()
	for _, br := range brackets {
		nodes[br.node] = inlineNode{
			kind:   nodeInline,
			inline: parser.Inline{Kind: parser.InlineText, Text: nodes[br.node].openerLiteral()},
		}
	}
	return resolveEmphasis(nodes)
}

func findFootnoteClose(s string) (int, bool) {
	for i := 0; i < len(s); {
		switch s[i] {
		case '\\':
			if i+1 < len(s) && (s[i+1] == ']' || s[i+1] == '[' || s[i+1] == '\\') {
				i += 2
				continue
			}
			i++
		case ']':
			if i == 0 {
				return 0, false
			}
			return i, true
		case '[', '\n':
			return 0, false
		default:
			i++
		}
	}
	return 0, false
}

func findCodeClose(src string, start, ticks int) (int, bool) {
	i := start
	for i < len(src) {
		if src[i] != '`' {
			i++
			continue
		}
		end := i
		for end < len(src) && src[end] == '`' {
			end++
		}
		if end-i == ticks {
			return i, true
		}
		i = end
	}
	return 0, false
}

func parseInlineLinkTail(src string, from int) (target, title string, end int, ok bool) {
	i := mdlex.SkipBlank(src, from)
	if i < len(src) && src[i] == ')' {
		return "", "", i + 1, true
	}
	t, afterTarget, tok := mdlex.TargetAt(src, i)
	if !tok {
		return "", "", 0, false
	}
	afterSpace := mdlex.SkipBlank(src, afterTarget)
	if afterSpace < len(src) && src[afterSpace] == ')' {
		return t, "", afterSpace + 1, true
	}
	if afterSpace > afterTarget {
		if ttl, afterTitle, ttlOK := mdlex.TitleAt(src, afterSpace); ttlOK {
			fin := mdlex.SkipBlank(src, afterTitle)
			if fin < len(src) && src[fin] == ')' {
				return t, ttl, fin + 1, true
			}
		}
	}
	return "", "", 0, false
}

func matchAutolink(src string, pos int) (addr string, length int, isMail bool, ok bool) {
	s := src[pos:]
	if len(s) < 4 || s[0] != '<' {
		return "", 0, false, false
	}
	end := -1
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '>' {
			end = i
			break
		}
		if c == '<' || c <= ' ' {
			return "", 0, false, false
		}
	}
	if end < 2 {
		return "", 0, false, false
	}
	inner := s[1:end]
	if scheme, _, hasColon := strings.Cut(inner, ":"); hasColon {
		if len(scheme) >= 2 && len(scheme) <= 32 && mdlex.IsASCIIAlpha(scheme[0]) {
			valid := true
			for i := range len(scheme) {
				b := scheme[i]
				if !mdlex.IsASCIIAlnum(b) && b != '+' && b != '.' && b != '-' {
					valid = false
					break
				}
			}
			if valid && !strings.ContainsRune(inner, 0x7f) {
				return inner, end + 1, false, true
			}
		}
	}
	if local, host, hasAt := strings.Cut(inner, "@"); hasAt && local != "" && host != "" {
		if isValidAutolinkEmail(local, host) {
			return inner, end + 1, true, true
		}
	}
	return "", 0, false, false
}

func isValidAutolinkEmail(local, host string) bool {
	if len(local) == 0 || len(host) == 0 {
		return false
	}
	for i := range len(local) {
		b := local[i]
		if !mdlex.IsASCIIAlnum(b) && !strings.ContainsRune(".!#$%&'*+/=?^_`{|}~-", rune(b)) {
			return false
		}
	}
	for part := range strings.SplitSeq(host, ".") {
		if len(part) == 0 || len(part) > 63 || !mdlex.IsASCIIAlnum(part[0]) || !mdlex.IsASCIIAlnum(part[len(part)-1]) {
			return false
		}
		for i := range len(part) {
			b := part[i]
			if !mdlex.IsASCIIAlnum(b) && b != '-' {
				return false
			}
		}
	}
	return true
}

func resolveEmphasis(nodes []inlineNode) []parser.Inline {
	out := make([]inlineNode, 0, len(nodes))
	// floor[mark][canOpen][origMod3]
	var floor [3][2][3]int
	markIdx := func(ch byte) int {
		switch ch {
		case '*':
			return 0
		case '_':
			return 1
		default:
			return 2
		}
	}

	for _, n := range nodes {
		if n.kind != nodeDelim {
			out = append(out, n)
			continue
		}
		if !n.canClose {
			out = append(out, n)
			continue
		}
		closer := n
		m := markIdx(closer.ch)
		for closer.count > 0 {
			openBit := 0
			if closer.canOpen {
				openBit = 1
			}
			minIdx := floor[m][openBit][closer.orig%3]
			openerIdx := -1
			for j := len(out) - 1; j >= minIdx; j-- {
				cand := &out[j]
				if cand.kind != nodeDelim || cand.ch != closer.ch || !cand.canOpen || cand.count == 0 {
					continue
				}
				if closer.ch == '~' {
					if cand.count != closer.count {
						continue
					}
				} else if (cand.canClose || closer.canOpen) &&
					(cand.orig+closer.orig)%3 == 0 &&
					(cand.orig%3 != 0 || closer.orig%3 != 0) {
					continue
				}
				openerIdx = j
				break
			}
			if openerIdx < 0 {
				floor[m][openBit][closer.orig%3] = len(out)
				break
			}

			opener := &out[openerIdx]
			var use int
			var wrapKind parser.InlineKind
			switch {
			case closer.ch == '~':
				use = closer.count
				wrapKind = parser.InlineStrike
			case opener.count >= 2 && closer.count >= 2:
				use = 2
				wrapKind = parser.InlineStrong
			default:
				use = 1
				wrapKind = parser.InlineEmph
			}

			var inner []parser.Inline
			var maxInnerDepth uint8
			for _, mid := range out[openerIdx+1:] {
				if mid.depth > maxInnerDepth {
					maxInnerDepth = mid.depth
				}
				switch mid.kind {
				case nodeInline:
					inner = appendMergedInline(inner, mid.inline)
				case nodeDelim:
					inner = appendMergedInline(inner, parser.Inline{
						Kind: parser.InlineText,
						Text: strings.Repeat(string(mid.ch), mid.count),
					})
				}
			}

			opener.count -= use
			closer.count -= use
			out = out[:openerIdx+1]
			if maxInnerDepth >= maxInlineDepth {
				// Flatten back to literal text beyond nesting limit.
				mark := strings.Repeat(string(closer.ch), use)
				out = append(out, inlineNode{
					kind:   nodeInline,
					inline: parser.Inline{Kind: parser.InlineText, Text: mark},
				})
				for _, in := range inner {
					out = append(out, inlineNode{kind: nodeInline, inline: in, depth: maxInnerDepth})
				}
				out = append(out, inlineNode{
					kind:   nodeInline,
					inline: parser.Inline{Kind: parser.InlineText, Text: mark},
				})
			} else {
				wrapped := parser.Inline{Kind: wrapKind, Content: inner}
				if opener.count == 0 {
					out[openerIdx] = inlineNode{kind: nodeInline, inline: wrapped, depth: maxInnerDepth + 1}
				} else {
					out = append(out, inlineNode{kind: nodeInline, inline: wrapped, depth: maxInnerDepth + 1})
				}
			}
		}
		if closer.count > 0 && closer.canOpen {
			out = append(out, closer)
		} else if closer.count > 0 {
			out = append(out, inlineNode{
				kind:   nodeInline,
				inline: parser.Inline{Kind: parser.InlineText, Text: strings.Repeat(string(closer.ch), closer.count)},
			})
		}
	}

	var result []parser.Inline
	for _, n := range out {
		switch n.kind {
		case nodeInline:
			result = appendMergedInline(result, n.inline)
		case nodeDelim:
			result = appendMergedInline(result, parser.Inline{
				Kind: parser.InlineText,
				Text: strings.Repeat(string(n.ch), n.count),
			})
		}
	}
	return result
}

func appendMergedInline(out []parser.Inline, in parser.Inline) []parser.Inline {
	if in.Kind == parser.InlineText && in.Text == "" {
		return out
	}
	if len(out) > 0 && out[len(out)-1].Kind == parser.InlineText && in.Kind == parser.InlineText {
		out[len(out)-1].Text += in.Text
		return out
	}
	return append(out, in)
}

func decodeBefore(src string, pos int) (rune, bool) {
	if pos <= 0 {
		return parser.NoRune, false
	}
	r, _ := utf8.DecodeLastRuneInString(src[:pos])
	return r, true
}

func decodeAt(src string, pos int) (rune, bool) {
	if pos >= len(src) {
		return parser.NoRune, false
	}
	r, _ := utf8.DecodeRuneInString(src[pos:])
	return r, true
}

// plainText extracts unformatted text from inlines (used for titles & image alt).
func plainText(inlines []parser.Inline) string {
	var b strings.Builder
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case parser.InlineText, parser.InlineCode, parser.InlineHTML:
			b.WriteString(in.Text)
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			b.WriteString(plainText(in.Content))
		case parser.InlineImage:
			b.WriteString(in.Alt)
		case parser.InlineSoftBreak, parser.InlineHardBreak:
			b.WriteByte(' ')
		}
	}
	return b.String()
}
