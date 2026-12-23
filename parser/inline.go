package parser

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/ucd16"
)

const (
	// maxInlineDepth caps nesting of emphasis, links, and inline directives.
	maxInlineDepth uint8 = 32
	// maxLinkParens caps nested parentheses inside unbracketed link targets.
	maxLinkParens = 8
)

type inlineNodeKind uint8

const (
	nodeInline inlineNodeKind = iota
	nodeDelim
	nodeOpen
)

type openerKind uint8

const (
	openerLink openerKind = iota
	openerImage
	openerDirective
)

type inlineOpener struct {
	kind openerKind
	name string
}

func (o inlineOpener) literal() string {
	switch o.kind {
	case openerLink:
		return "["
	case openerImage:
		return "!["
	default:
		return ":" + o.name + "["
	}
}

type inlineNode struct {
	kind     inlineNodeKind
	inline   Inline
	depth    uint8
	ch       byte
	count    int
	orig     int
	canOpen  bool
	canClose bool
	opener   inlineOpener
}

type openBracket struct {
	node    int
	from    int
	holds   bool
	deepest uint8
}

type closedKind uint8

const (
	closedLink closedKind = iota
	closedImage
	closedDirective
)

type closedBracket struct {
	kind   closedKind
	target string
	title  string
	name   string
	attrs  Attrs
}

// parseInlines parses inline content of a paragraph, heading, or table cell.
func parseInlines(src string, named *definitions) []Inline {
	var nodes []inlineNode
	var brackets []openBracket
	opens := func(nodeIdx, from int) {
		if len(brackets) > 0 {
			brackets[len(brackets)-1].holds = true
		}
		brackets = append(brackets, openBracket{node: nodeIdx, from: from})
	}
	deepen := func(level uint8) {
		if len(brackets) > 0 && level > brackets[len(brackets)-1].deepest {
			brackets[len(brackets)-1].deepest = level
		}
	}
	around := 0
	var text strings.Builder
	var noCloser []bool
	var missing htmlMissing
	pos := 0

	flush := func() {
		if text.Len() > 0 {
			nodes = append(nodes, inlineNode{
				kind:   nodeInline,
				inline: Inline{Kind: InlineText, Text: text.String()},
			})
			text.Reset()
		}
	}
	pushBreak := func(kind InlineKind) {
		s := strings.TrimRight(text.String(), " \t")
		text.Reset()
		if len(s) > 0 {
			nodes = append(nodes, inlineNode{
				kind:   nodeInline,
				inline: Inline{Kind: InlineText, Text: s},
			})
		}
		nodes = append(nodes, inlineNode{
			kind:   nodeInline,
			inline: Inline{Kind: kind},
		})
	}

	for pos < len(src) {
		c := src[pos]
		switch c {
		case '\\':
			if pos+1 < len(src) && src[pos+1] == '\n' {
				pushBreak(InlineHardBreak)
				pos = skipSpaces(src, pos+2)
			} else if pos+1 < len(src) && isASCIIPunct(src[pos+1]) {
				text.WriteByte(src[pos+1])
				pos += 2
			} else {
				text.WriteByte('\\')
				pos++
			}
		case '\n':
			br := InlineSoftBreak
			if strings.HasSuffix(src[:pos], "  ") {
				br = InlineHardBreak
			}
			pushBreak(br)
			pos = skipSpaces(src, pos+1)
		case '`':
			n := byteRun(src, pos, '`')
			start := pos + n
			if closePos, ok := findCodeClose(src, start, n, &noCloser); ok {
				flush()
				nodes = append(nodes, inlineNode{
					kind:   nodeInline,
					inline: Inline{Kind: InlineCode, Text: codeSpanText(src[start:closePos])},
				})
				pos = closePos + n
			} else {
				text.WriteString(src[pos:start])
				pos = start
			}
		case '*', '_', '~':
			n := byteRun(src, pos, c)
			before, after := NoRune, NoRune
			if pos > 0 {
				before, _ = utf8.DecodeLastRuneInString(src[:pos])
			}
			if pos+n < len(src) {
				after, _ = utf8.DecodeRuneInString(src[pos+n:])
			}
			canOpen, canClose := Flanking(rune(c), before, after)
			marks := c != '~' || n <= 2
			if marks && (canOpen || canClose) {
				flush()
				nodes = append(nodes, inlineNode{
					kind:     nodeDelim,
					ch:       c,
					count:    n,
					orig:     n,
					canOpen:  canOpen,
					canClose: canClose,
				})
			} else {
				text.WriteString(src[pos : pos+n])
			}
			pos += n
		case '!':
			if pos+1 < len(src) && src[pos+1] == '[' {
				flush()
				opens(len(nodes), pos+2)
				nodes = append(nodes, inlineNode{kind: nodeOpen, opener: inlineOpener{kind: openerImage}})
				pos += 2
			} else {
				text.WriteByte('!')
				pos++
			}
		case '[':
			flush()
			opens(len(nodes), pos+1)
			nodes = append(nodes, inlineNode{kind: nodeOpen, opener: inlineOpener{kind: openerLink}})
			pos++
		case ':':
			joined := false
			if pos > 0 {
				prev, _ := utf8.DecodeLastRuneInString(src[:pos])
				joined = unicode.IsLetter(prev) || unicode.IsNumber(prev) || prev == ':'
			}
			after := pos + 1
			if !joined {
				after += directiveNameLen(src[pos+1:])
			}
			name := src[pos+1 : after]
			var leafAttrs Attrs
			var leafLen int
			hasLeaf := false
			if len(name) > 0 && after < len(src) && src[after] == '{' {
				leafAttrs, leafLen, hasLeaf = parseAttrsAt(src[after:])
			}
			switch {
			case hasLeaf:
				flush()
				nodes = append(nodes, inlineNode{
					kind: nodeInline,
					inline: Inline{
						Kind:  InlineDirective,
						Name:  name,
						Attrs: leafAttrs,
					},
				})
				pos = after + leafLen
			case len(name) > 0 && after < len(src) && src[after] == '[':
				flush()
				opens(len(nodes), after+1)
				nodes = append(nodes, inlineNode{
					kind:   nodeOpen,
					opener: inlineOpener{kind: openerDirective, name: name},
				})
				pos = after + 1
			default:
				text.WriteByte(':')
				pos++
			}
		case ']':
			if len(brackets) == 0 {
				text.WriteByte(']')
				pos++
				continue
			}
			br := brackets[len(brackets)-1]
			brackets = brackets[:len(brackets)-1]
			open := br.node
			opener := nodes[open].opener
			active := len(brackets) >= around || opener.kind != openerLink
			if len(brackets) < around {
				around = len(brackets)
			}
			var closed closedBracket
			var end int
			hasClosed := false
			if active && br.deepest < maxInlineDepth {
				switch opener.kind {
				case openerLink:
					target, title, nextPos, ok := destination(src, pos+1)
					if !ok {
						target, title, nextPos, ok = referenceAt(src, br.from, pos, br.holds, named)
					}
					if ok {
						closed = closedBracket{kind: closedLink, target: target, title: title}
						end = nextPos
						hasClosed = true
					}
				case openerImage:
					target, title, nextPos, ok := destination(src, pos+1)
					if !ok {
						target, title, nextPos, ok = referenceAt(src, br.from, pos, br.holds, named)
					}
					if ok {
						closed = closedBracket{kind: closedImage, target: target, title: title}
						end = nextPos
						hasClosed = true
					}
				case openerDirective:
					attrs, attrLen, ok := parseAttrsAt(src[pos+1:])
					if !ok {
						attrs = Attrs{}
						attrLen = 0
					}
					closed = closedBracket{kind: closedDirective, name: opener.name, attrs: attrs}
					end = pos + 1 + attrLen
					hasClosed = true
				}
			}
			if hasClosed {
				flush()
				inner := make([]inlineNode, len(nodes)-(open+1))
				copy(inner, nodes[open+1:])
				nodes = nodes[:open]
				level := br.deepest + 1
				content := resolveEmphasis(inner)
				var in Inline
				switch closed.kind {
				case closedLink:
					around = len(brackets)
					in = Inline{
						Kind:    InlineLink,
						Target:  closed.target,
						Title:   closed.title,
						Content: content,
					}
				case closedImage:
					in = Inline{
						Kind:   InlineImage,
						Target: closed.target,
						Title:  closed.title,
						Alt:    inlinePlainText(content),
					}
				case closedDirective:
					in = Inline{
						Kind:    InlineDirective,
						Name:    closed.name,
						Attrs:   closed.attrs,
						Content: content,
					}
				}
				nodes = append(nodes, inlineNode{kind: nodeInline, inline: in, depth: level})
				deepen(level)
				pos = end
			} else {
				nodes[open] = inlineNode{
					kind:   nodeInline,
					inline: Inline{Kind: InlineText, Text: opener.literal()},
				}
				deepen(br.deepest)
				text.WriteByte(']')
				pos++
			}
		case '&':
			if chars, n, ok := ucd16.Reference(src[pos:]); ok {
				if strings.HasSuffix(chars, " ") || strings.HasSuffix(chars, "\t") {
					flush()
					nodes = append(nodes, inlineNode{
						kind:   nodeInline,
						inline: Inline{Kind: InlineText, Text: chars},
					})
				} else {
					text.WriteString(chars)
				}
				pos += n
			} else {
				text.WriteByte('&')
				pos++
			}
		case '<':
			if target, n, ok := parseAutolink(src[pos:]); ok {
				flush()
				around = len(brackets)
				in := Inline{
					Kind:    InlineLink,
					Target:  target,
					Content: []Inline{{Kind: InlineText, Text: src[pos+1 : pos+n-1]}},
				}
				nodes = append(nodes, inlineNode{kind: nodeInline, inline: in, depth: 1})
				deepen(1)
				pos += n
			} else if n, ok := htmlInline(src, pos, &missing); ok {
				flush()
				nodes = append(nodes, inlineNode{
					kind:   nodeInline,
					inline: Inline{Kind: InlineHTML, Text: src[pos : pos+n]},
				})
				pos += n
			} else {
				text.WriteByte('<')
				pos++
			}
		default:
			end := pos + 1
			for end < len(src) && !isInlineSpecial(src[end]) {
				end++
			}
			text.WriteString(src[pos:end])
			pos = end
		}
	}
	flush()
	return resolveEmphasis(nodes)
}

func isInlineSpecial(b byte) bool {
	switch b {
	case '\\', '\n', '`', '*', '_', '~', '[', ']', '!', ':', '<', '&':
		return true
	}
	return false
}

// parseAutolink parses a CommonMark autolink (<scheme:...> or <email>) at s[0].
func parseAutolink(s string) (string, int, bool) {
	if len(s) < 3 || s[0] != '<' {
		return "", 0, false
	}
	end := 1
	for end < len(s) {
		b := s[end]
		if b == '<' || b == '>' || b == ' ' || isASCIIControl(b) {
			break
		}
		end++
	}
	if end >= len(s) || s[end] != '>' {
		return "", 0, false
	}
	inner := s[1:end]
	scheme := 0
	for scheme < len(inner) && (isASCIIAlnum(inner[scheme]) || inner[scheme] == '+' || inner[scheme] == '.' || inner[scheme] == '-') {
		scheme++
	}
	if scheme >= 2 && scheme <= 32 && isASCIIAlpha(inner[0]) && scheme < len(inner) && inner[scheme] == ':' {
		return inner, end + 1, true
	}
	local, host, ok := strings.Cut(inner, "@")
	if !ok || len(local) == 0 {
		return "", 0, false
	}
	for i := range len(local) {
		c := local[i]
		if !isASCIIAlnum(c) && !strings.ContainsRune(".!#$%&'*+/=?^_`{|}~-", rune(c)) {
			return "", 0, false
		}
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", 0, false
		}
		for i := range len(label) {
			c := label[i]
			if !isASCIIAlnum(c) && c != '-' {
				return "", 0, false
			}
		}
	}
	return "mailto:" + inner, end + 1, true
}

func directiveNameLen(s string) int {
	if len(s) == 0 || !isASCIILower(s[0]) {
		return 0
	}
	i := 0
	for i < len(s) && (isASCIILower(s[i]) || isASCIIDigit(s[i]) || s[i] == '-') {
		i++
	}
	return i
}

func byteRun(s string, at int, ch byte) int {
	n := 0
	for at+n < len(s) && s[at+n] == ch {
		n++
	}
	return n
}

func skipSpaces(s string, at int) int {
	for at < len(s) && s[at] == ' ' {
		at++
	}
	return at
}

func inlineMaxDepth(nodes []inlineNode) uint8 {
	var best uint8
	for i := range nodes {
		if nodes[i].kind == nodeInline && nodes[i].depth > best {
			best = nodes[i].depth
		}
	}
	return best
}

func findCodeClose(s string, from, n int, noCloser *[]bool) (int, bool) {
	if n < len(*noCloser) && (*noCloser)[n] {
		return 0, false
	}
	i := from
	for i < len(s) {
		if s[i] == '`' {
			m := byteRun(s, i, '`')
			if m == n {
				return i, true
			}
			i += m
		} else {
			i++
		}
	}
	if len(*noCloser) <= n {
		grown := make([]bool, n+1)
		copy(grown, *noCloser)
		*noCloser = grown
	}
	(*noCloser)[n] = true
	return 0, false
}

func codeSpanText(raw string) string {
	s := strings.ReplaceAll(raw, "\n", " ")
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' {
		for i := range len(s) {
			if s[i] != ' ' {
				return s[1 : len(s)-1]
			}
		}
	}
	return s
}

func destination(src string, at int) (target, title string, next int, ok bool) {
	if at >= len(src) || src[at] != '(' {
		return "", "", 0, false
	}
	target, i, ok := targetAt(src, skipBlank(src, at+1))
	if !ok {
		return "", "", 0, false
	}
	after := skipBlank(src, i)
	if after < len(src) && src[after] == ')' {
		return target, "", after + 1, true
	}
	if after == i {
		return "", "", 0, false
	}
	title, i, ok = titleAt(src, after)
	if !ok {
		return "", "", 0, false
	}
	i = skipBlank(src, i)
	if i >= len(src) || src[i] != ')' {
		return "", "", 0, false
	}
	return target, title, i + 1, true
}

func referenceAt(src string, textFrom, textTo int, holds bool, named *definitions) (target, title string, next int, ok bool) {
	if named == nil || named.isEmpty() {
		return "", "", 0, false
	}
	after := textTo + 1
	var label string
	var end int
	if closePos, found := labelAt(src, after); found {
		label = src[after+1 : closePos-1]
		end = closePos
	} else if holds {
		return "", "", 0, false
	} else if strings.HasPrefix(src[after:], "[]") {
		label = src[textFrom:textTo]
		end = after + 2
	} else {
		label = src[textFrom:textTo]
		end = after
	}
	target, title, found := named.get(label)
	if !found {
		return "", "", 0, false
	}
	return target, title, end, true
}

func writeOneTargetChar(src string, out *strings.Builder, i *int) {
	c := src[*i]
	switch {
	case c == '\\' && *i+1 < len(src) && isASCIIPunct(src[*i+1]):
		out.WriteByte(src[*i+1])
		*i += 2
	case c == '&':
		if chars, n, ok := ucd16.Reference(src[*i:]); ok {
			out.WriteString(chars)
			*i += n
		} else {
			out.WriteByte('&')
			*i++
		}
	default:
		r, size := utf8.DecodeRuneInString(src[*i:])
		out.WriteRune(r)
		if size < 1 {
			size = 1
		}
		*i += size
	}
}

func targetAt(src string, at int) (string, int, bool) {
	var out strings.Builder
	i := at
	if i < len(src) && src[i] == '<' {
		i++
		for {
			if i >= len(src) {
				return "", 0, false
			}
			switch src[i] {
			case '>':
				return out.String(), i + 1, true
			case '<', '\n':
				return "", 0, false
			default:
				writeOneTargetChar(src, &out, &i)
			}
		}
	}
	parens := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ')' && parens == 0:
			return out.String(), i, true
		case c == ')':
			parens--
			out.WriteByte(')')
			i++
		case c == '(' && parens == maxLinkParens:
			return "", 0, false
		case c == '(':
			parens++
			out.WriteByte('(')
			i++
		case c == ' ' || isASCIIControl(c):
			if parens != 0 {
				return "", 0, false
			}
			return out.String(), i, true
		default:
			writeOneTargetChar(src, &out, &i)
		}
	}
	if parens != 0 {
		return "", 0, false
	}
	return out.String(), i, true
}

func titleAt(src string, at int) (string, int, bool) {
	if at >= len(src) {
		return "", 0, false
	}
	var closeByte byte
	switch src[at] {
	case '(':
		closeByte = ')'
	case '"', '\'':
		closeByte = src[at]
	default:
		return "", 0, false
	}
	var title strings.Builder
	i := at + 1
	for {
		if i >= len(src) {
			return "", 0, false
		}
		c := src[i]
		switch {
		case c == closeByte:
			return title.String(), i + 1, true
		case c == '(' && closeByte == ')':
			return "", 0, false
		case c == '\n':
			next := skipBlank(src, i)
			if next < len(src) && src[next] == '\n' {
				return "", 0, false
			}
			writeOneTargetChar(src, &title, &i)
		default:
			writeOneTargetChar(src, &title, &i)
		}
	}
}

func skipBlank(s string, at int) int {
	blank := func(pos int) int {
		for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
			pos++
		}
		return pos
	}
	end := blank(at)
	if end < len(s) && s[end] == '\n' {
		return blank(end + 1)
	}
	return end
}

// Flanking reports whether a delimiter run of mark ('*', '_', or '~') can open
// and/or close emphasis or strikethrough given the adjacent runes (SPEC.md §3.3).
// Pass NoRune for before or after to represent the start or end of text.
func Flanking(mark, before, after rune) (canOpen, canClose bool) {
	beforeSpace := before == NoRune || ucd16.IsWhitespace(before)
	afterSpace := after == NoRune || ucd16.IsWhitespace(after)
	beforePunct := before != NoRune && ucd16.IsPunctuation(before)
	afterPunct := after != NoRune && ucd16.IsPunctuation(after)
	left := !afterSpace && (!afterPunct || beforeSpace || beforePunct)
	right := !beforeSpace && (!beforePunct || afterSpace || afterPunct)
	if mark == '_' {
		return left && (!right || beforePunct), right && (!left || afterPunct)
	}
	return left, right
}

func resolveEmphasis(nodes []inlineNode) []Inline {
	out := make([]inlineNode, 0, len(nodes))
	// floor[markIdx][canOpenIdx][orig%3] stores the minimum index in out to search.
	var floor [3][2][3]int
	markOf := func(ch byte) int {
		switch ch {
		case '*':
			return 0
		case '_':
			return 1
		default:
			return 2
		}
	}
	clampFloorMax := func(limit int) {
		for m := range 3 {
			for o := range 2 {
				for r := range 3 {
					if floor[m][o][r] > limit {
						floor[m][o][r] = limit
					}
				}
			}
		}
	}
	raiseFloorMin := func(wall int) {
		for m := range 3 {
			for o := range 2 {
				for r := range 3 {
					if floor[m][o][r] < wall {
						floor[m][o][r] = wall
					}
				}
			}
		}
	}

	for _, node := range nodes {
		if node.kind != nodeDelim {
			out = append(out, node)
			continue
		}
		ch := node.ch
		count := node.count
		orig := node.orig
		canOpen := node.canOpen
		canClose := node.canClose
		openIdx := 0
		if canOpen {
			openIdx = 1
		}
		mIdx := markOf(ch)

		for canClose && count > 0 {
			low := floor[mIdx][openIdx][orig%3]
			found := -1
			have := 0
			for k := len(out) - 1; k >= low; k-- {
				cand := &out[k]
				if cand.kind != nodeDelim || cand.ch != ch || !cand.canOpen {
					continue
				}
				if ch == '~' {
					if cand.count != count {
						continue
					}
				} else {
					// CommonMark Rule of Three for delimiters that can both open and close.
					if (cand.canClose || canOpen) && (cand.orig+orig)%3 == 0 && (cand.orig%3 != 0 || orig%3 != 0) {
						continue
					}
				}
				found = k
				have = cand.count
				break
			}
			if found < 0 {
				floor[mIdx][openIdx][orig%3] = len(out)
				break
			}
			level := inlineMaxDepth(out[found+1:]) + 1
			if level > maxInlineDepth {
				wall := 0
				for k := len(out) - 1; k >= 0; k-- {
					if out[k].kind == nodeInline && out[k].depth >= maxInlineDepth {
						wall = k + 1
						break
					}
				}
				raiseFloorMin(wall)
				break
			}
			used := 1
			if ch == '~' {
				used = count
			} else if count >= 2 && have >= 2 {
				used = 2
			}
			inner := finishInlines(out[found+1:])
			out = out[:found+1]
			if have == used {
				out = out[:found]
			} else {
				out[found].count -= used
			}
			var kind InlineKind
			switch {
			case ch == '~':
				kind = InlineStrike
			case used == 2:
				kind = InlineStrong
			default:
				kind = InlineEmph
			}
			out = append(out, inlineNode{
				kind:   nodeInline,
				inline: Inline{Kind: kind, Content: inner},
				depth:  level,
			})
			count -= used
			clampFloorMax(len(out))
		}
		if count > 0 {
			if canOpen {
				out = append(out, inlineNode{
					kind:     nodeDelim,
					ch:       ch,
					count:    count,
					orig:     orig,
					canOpen:  canOpen,
					canClose: canClose,
				})
			} else {
				out = append(out, inlineNode{
					kind:   nodeInline,
					inline: Inline{Kind: InlineText, Text: strings.Repeat(string(ch), count)},
				})
			}
		}
	}
	return finishInlines(out)
}

func finishInlines(nodes []inlineNode) []Inline {
	out := make([]Inline, 0, len(nodes))
	for _, node := range nodes {
		var in Inline
		switch node.kind {
		case nodeInline:
			in = node.inline
		case nodeDelim:
			in = Inline{Kind: InlineText, Text: strings.Repeat(string(node.ch), node.count)}
		case nodeOpen:
			in = Inline{Kind: InlineText, Text: node.opener.literal()}
		}
		if in.Kind == InlineText && len(out) > 0 && out[len(out)-1].Kind == InlineText {
			out[len(out)-1].Text += in.Text
		} else {
			out = append(out, in)
		}
	}
	return out
}

func inlinePlainText(inlines []Inline) string {
	var out strings.Builder
	collectInlinePlainText(inlines, &out)
	return out.String()
}

func collectInlinePlainText(inlines []Inline, out *strings.Builder) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case InlineText, InlineCode, InlineHTML:
			out.WriteString(in.Text)
		case InlineEmph, InlineStrong, InlineStrike, InlineLink, InlineDirective:
			collectInlinePlainText(in.Content, out)
		case InlineImage:
			out.WriteString(in.Alt)
		case InlineSoftBreak, InlineHardBreak:
			out.WriteByte(' ')
		}
	}
}
