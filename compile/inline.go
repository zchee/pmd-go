package compile

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
)

const (
	maxInlineDepth = 32
	maxLinkParens  = 8
	maxLabelChars  = 999
)

type defStore struct {
	list  []parser.Definition
	first map[string]int
}

func newDefStore() *defStore {
	return &defStore{first: make(map[string]int)}
}

func (d *defStore) get(label string) (string, string, bool) {
	if len(label) > 4*maxLabelChars {
		return "", "", false
	}
	idx, ok := d.first[normalizeLabel(label)]
	if !ok {
		return "", "", false
	}
	d.list[idx].Used = true
	return d.list[idx].Target, d.list[idx].Title, true
}

func (d *defStore) leading(text string, line int) int {
	at := 0
	for {
		label, target, title, end, ok := parseDefinitionAt(text, at)
		if !ok {
			break
		}
		key := normalizeLabel(label)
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

func normalizeLabel(label string) string {
	var out strings.Builder
	out.Grow(len(label))
	first := true
	inWord := false
	start := 0
	flush := func(end int) {
		if !inWord {
			return
		}
		if !first {
			out.WriteByte(' ')
		}
		first = false
		for _, r := range label[start:end] {
			foldLabelRune(&out, r)
		}
		inWord = false
	}
	for i := range len(label) {
		c := label[i]
		if c == ' ' || c == '\t' || c == '\n' {
			flush(i)
		} else if !inWord {
			start = i
			inWord = true
		}
	}
	flush(len(label))
	return out.String()
}

func foldLabelRune(out *strings.Builder, r rune) {
	switch r {
	case 'ı':
		out.WriteRune('ı')
	case 'ß', 'ẞ':
		out.WriteString("SS")
	case 'İ':
		out.WriteString("I\u0307")
	case 'ﬀ':
		out.WriteString("FF")
	case 'ﬁ':
		out.WriteString("FI")
	case 'ﬂ':
		out.WriteString("FL")
	case 'ﬃ':
		out.WriteString("FFI")
	case 'ﬄ':
		out.WriteString("FFL")
	case 'ﬅ', 'ﬆ':
		out.WriteString("ST")
	case 'ŉ':
		out.WriteString("\u02BCN")
	case 'ǰ':
		out.WriteString("J\u030C")
	case 'ΐ':
		out.WriteString("\u0399\u0308\u0301")
	case 'ΰ':
		out.WriteString("\u03A5\u0308\u0301")
	case 'և':
		out.WriteString("\u0535\u0552")
	case 'ẖ':
		out.WriteString("H\u0331")
	case 'ẗ':
		out.WriteString("T\u0308")
	case 'ẘ':
		out.WriteString("W\u030A")
	case 'ẙ':
		out.WriteString("Y\u030A")
	case 'ẚ':
		out.WriteString("A\u02BE")
	case 'ὐ':
		out.WriteString("\u03A5\u0313")
	case 'ὒ':
		out.WriteString("\u03A5\u0313\u0300")
	case 'ὔ':
		out.WriteString("\u03A5\u0313\u0301")
	case 'ὖ':
		out.WriteString("\u03A5\u0313\u0342")
	default:
		out.WriteRune(unicode.ToUpper(unicode.ToLower(r)))
	}
}

func labelAt(src string, at int) (int, bool) {
	if at >= len(src) || src[at] != '[' {
		return 0, false
	}
	i := at + 1
	chars := 0
	blank := true
	for i < len(src) {
		c := src[i]
		switch c {
		case ']':
			if blank {
				return 0, false
			}
			return i + 1, true
		case '[':
			return 0, false
		case '\\':
			if i+1 < len(src) && (src[i+1] == '[' || src[i+1] == ']' || src[i+1] == '\\') {
				i += 2
				chars += 2
				blank = false
				if chars > maxLabelChars {
					return 0, false
				}
				continue
			}
			chars++
			blank = false
			i++
		default:
			if c&0xC0 != 0x80 {
				chars++
			}
			if c != ' ' && c != '\t' && c != '\n' {
				blank = false
			}
			i++
		}
		if chars > maxLabelChars {
			return 0, false
		}
	}
	return 0, false
}

func parseDefinitionAt(text string, at int) (label, target, title string, next int, ok bool) {
	blanks := func(p int) int {
		for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
			p++
		}
		return p
	}
	lineEnd := func(p int) (int, bool) {
		e := blanks(p)
		if e == len(text) {
			return e, true
		}
		if text[e] == '\n' {
			return e + 1, true
		}
		return 0, false
	}
	start := blanks(at)
	closeIdx, ok := labelAt(text, start)
	if !ok || closeIdx >= len(text) || text[closeIdx] != ':' {
		return "", "", "", 0, false
	}
	from := skipBlank(text, closeIdx+1)
	target, end, ok := targetAt(text, from)
	if !ok || end == from {
		return "", "", "", 0, false
	}
	label = text[start+1 : closeIdx-1]
	after := skipBlank(text, end)
	if after > end {
		if t, tClose, tok := titleAt(text, after); tok {
			if n, nok := lineEnd(tClose); nok {
				return label, target, t, n, true
			}
		}
	}
	if n, nok := lineEnd(end); nok {
		return label, target, "", n, true
	}
	return "", "", "", 0, false
}

func skipBlank(s string, at int) int {
	for at < len(s) && (s[at] == ' ' || s[at] == '\t') {
		at++
	}
	if at < len(s) && s[at] == '\n' {
		at++
		for at < len(s) && (s[at] == ' ' || s[at] == '\t') {
			at++
		}
	}
	return at
}

func targetAt(s string, at int) (string, int, bool) {
	if at < len(s) && s[at] == '<' {
		i := at + 1
		for i < len(s) {
			c := s[i]
			switch c {
			case '>':
				return ucd16.Unescape(s[at+1 : i]), i + 1, true
			case '<', '\n':
				return "", 0, false
			case '\\':
				if i+1 < len(s) && isASCIIPunctByte(s[i+1]) {
					i += 2
				} else {
					i++
				}
			default:
				i++
			}
		}
		return "", 0, false
	}
	i := at
	depth := 0
	for i < len(s) {
		c := s[i]
		if c == '\\' && i+1 < len(s) && isASCIIPunctByte(s[i+1]) {
			i += 2
			continue
		}
		if c == '(' {
			depth++
			if depth > maxLinkParens {
				return "", 0, false
			}
			i++
			continue
		}
		if c == ')' {
			if depth == 0 {
				break
			}
			depth--
			i++
			continue
		}
		if c <= ' ' || c == 0x7f {
			break
		}
		i++
	}
	if depth != 0 {
		return "", 0, false
	}
	return ucd16.Unescape(s[at:i]), i, true
}

func titleAt(s string, at int) (string, int, bool) {
	if at >= len(s) {
		return "", 0, false
	}
	var closeCh byte
	switch s[at] {
	case '"':
		closeCh = '"'
	case '\'':
		closeCh = '\''
	case '(':
		closeCh = ')'
	default:
		return "", 0, false
	}
	i := at + 1
	for i < len(s) {
		c := s[i]
		if c == '\\' && i+1 < len(s) && isASCIIPunctByte(s[i+1]) {
			i += 2
			continue
		}
		if c == closeCh {
			return ucd16.Unescape(s[at+1 : i]), i + 1, true
		}
		if closeCh == ')' && c == '(' {
			return "", 0, false
		}
		i++
	}
	return "", 0, false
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
	openDirective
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
	dirName  string
}

func (n inlineNode) openerLiteral() string {
	switch n.opener {
	case openLink:
		return "["
	case openImage:
		return "!["
	default:
		return ":" + n.dirName + "["
	}
}

type bracketEntry struct {
	node    int
	from    int
	holds   bool
	deepest uint8
}

type inlineOptions struct {
	pmdMode   bool
	gfmStrike bool
	footnotes map[string]string // raw label -> directive id (markdown mode only)
}

func parseInlines(src string, defs *defStore, opts inlineOptions) []parser.Inline {
	var nodes []inlineNode
	var brackets []bracketEntry
	around := 0
	var text strings.Builder
	textTrimFloor := 0
	var noCloser []bool
	var missing htmlMissing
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
				if isASCIIPunctByte(next) {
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
			if n, ok := matchInlineHTML(src, pos, &missing); ok {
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
			if !opts.pmdMode && !opts.gfmStrike {
				text.WriteString(src[pos:end])
				pos = end
				continue
			}
			if run > 2 {
				text.WriteString(src[pos:end])
				pos = end
				continue
			}
			flushText()
			bCh, bHas := decodeBefore(src, pos)
			aCh, aHas := decodeAt(src, end)
			var canOpen, canClose bool
			if opts.pmdMode {
				canOpen, canClose = parser.Flanking('*', bCh, aCh)
			} else if run == 1 {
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

		case ':':
			if opts.pmdMode {
				n := directiveNameLen(src[pos+1:])
				if n > 0 {
					name := src[pos+1 : pos+1+n]
					after := pos + 1 + n
					if after < len(src) && src[after] == '[' {
						flushText()
						opens(len(nodes), after+1)
						nodes = append(nodes, inlineNode{kind: nodeOpen, opener: openDirective, dirName: name})
						pos = after + 1
						continue
					}
					if after < len(src) && src[after] == '{' {
						if attrs, end, ok := parseAttrsAt(src[after:]); ok {
							flushText()
							deepen(1)
							nodes = append(nodes, inlineNode{
								kind:   nodeInline,
								depth:  1,
								inline: parser.Inline{Kind: parser.InlineDirective, Name: name, Attrs: attrs},
							})
							pos = after + end
							continue
						}
					}
				}
			}
			text.WriteByte(':')
			pos++

		case '[':
			// Footnote reference in Markdown mode: [^label]
			if !opts.pmdMode && len(opts.footnotes) > 0 && pos+1 < len(src) && src[pos+1] == '^' {
				if closeIdx := strings.IndexByte(src[pos+2:], ']'); closeIdx > 0 {
					label := src[pos+2 : pos+2+closeIdx]
					if !strings.ContainsAny(label, "[\n") {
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
			case openDirective:
				if allowed && pos+1 < len(src) && src[pos+1] == '{' {
					if attrs, aEnd, ok := parseAttrsAt(src[pos+1:]); ok {
						inner := resolveEmphasis(nodes[br.node+1:], opts)
						closedInline = parser.Inline{
							Kind:    parser.InlineDirective,
							Name:    opNode.dirName,
							Attrs:   attrs,
							Content: inner,
						}
						nextPos = pos + 1 + aEnd
						matched = true
					}
				} else if allowed {
					inner := resolveEmphasis(nodes[br.node+1:], opts)
					closedInline = parser.Inline{
						Kind:    parser.InlineDirective,
						Name:    opNode.dirName,
						Content: inner,
					}
					nextPos = pos + 1
					matched = true
				}
			case openLink, openImage:
				if allowed && pos+1 < len(src) && src[pos+1] == '(' {
					if target, title, endPos, ok := parseInlineLinkTail(src, pos+2); ok {
						inner := resolveEmphasis(nodes[br.node+1:], opts)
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
						} else if lEnd, lok := labelAt(src, pos+1); lok {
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
							inner := resolveEmphasis(nodes[br.node+1:], opts)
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
	return resolveEmphasis(nodes, opts)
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
	i := skipBlank(src, from)
	if i < len(src) && src[i] == ')' {
		return "", "", i + 1, true
	}
	t, afterTarget, tok := targetAt(src, i)
	if !tok {
		return "", "", 0, false
	}
	afterSpace := skipBlank(src, afterTarget)
	if afterSpace < len(src) && src[afterSpace] == ')' {
		return t, "", afterSpace + 1, true
	}
	if afterSpace > afterTarget {
		if ttl, afterTitle, ttlOK := titleAt(src, afterSpace); ttlOK {
			fin := skipBlank(src, afterTitle)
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
		if len(scheme) >= 2 && len(scheme) <= 32 && isASCIIAlphaByte(scheme[0]) {
			valid := true
			for i := range len(scheme) {
				b := scheme[i]
				if !isASCIIAlnumByte(b) && b != '+' && b != '.' && b != '-' {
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
		if !isASCIIAlnumByte(b) && !strings.ContainsRune(".!#$%&'*+/=?^_`{|}~-", rune(b)) {
			return false
		}
	}
	for part := range strings.SplitSeq(host, ".") {
		if len(part) == 0 || len(part) > 63 || !isASCIIAlnumByte(part[0]) || !isASCIIAlnumByte(part[len(part)-1]) {
			return false
		}
		for i := range len(part) {
			b := part[i]
			if !isASCIIAlnumByte(b) && b != '-' {
				return false
			}
		}
	}
	return true
}

func resolveEmphasis(nodes []inlineNode, opts inlineOptions) []parser.Inline {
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
