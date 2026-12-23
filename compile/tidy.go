package compile

import (
	"slices"
	"strings"
	"unicode"

	"github.com/zchee/pmd-go/parser"
)

const lastListNumber uint64 = 999_999_999

// Tidy returns the nearest block tree that canonical PMD body text can express:
// flattening nested emphasis of the same kind, merging adjacent spans, moving
// edge spaces outside emphasis, dropping empty elements and raw HTML blocks,
// placing heading and cell content on a single line, and resizing table rows to
// match the column count.
func Tidy(blocks []parser.Block) []parser.Block {
	out := make([]parser.Block, 0, len(blocks))
	for _, blk := range blocks {
		switch blk.Kind {
		case parser.BlockHeading:
			lvl := max(uint8(1), min(blk.Level, uint8(6)))
			blk.Level = lvl
			blk.Content = tidyLineOf(blk.Content)
		case parser.BlockParagraph:
			content := tidyInlines(blk.Content, false)
			if len(content) == 0 {
				continue
			}
			blk.Content = content
		case parser.BlockCode:
			info := strings.ReplaceAll(blk.Info, "\n", " ")
			info = strings.ReplaceAll(info, "\r", " ")
			blk.Info = strings.TrimSpace(info)
			blk.Text = strings.ReplaceAll(blk.Text, "\r", "")
			blk.Open = false
		case parser.BlockHTML:
			var content []parser.Inline
			for _, line := range splitLines(blk.Text) {
				if strings.TrimSpace(line) == "" {
					continue
				}
				if len(content) > 0 {
					content = append(content, parser.Inline{Kind: parser.InlineSoftBreak})
				}
				content = append(content, parser.Inline{Kind: parser.InlineText, Text: line})
			}
			content = tidyInlines(content, false)
			if len(content) == 0 {
				continue
			}
			blk = parser.Block{
				Line:    blk.Line,
				Kind:    parser.BlockParagraph,
				Content: content,
			}
		case parser.BlockQuote:
			blk.Children = Tidy(blk.Children)
		case parser.BlockList:
			items := make([][]parser.Block, len(blk.Items))
			for i, item := range blk.Items {
				items[i] = Tidy(item)
			}
			if len(items) == 0 {
				continue
			}
			hasBox := slices.ContainsFunc(blk.Ticked, func(p *bool) bool { return p != nil })
			var ticked []*bool
			if hasBox {
				ticked = make([]*bool, len(items))
				copy(ticked, blk.Ticked)
			}
			if blk.HasStart {
				room := lastListNumber
				sub := uint64(len(items) - 1)
				if room > sub {
					room -= sub
				} else {
					room = 0
				}
				if blk.Start > room {
					blk.Start = room
				}
			}
			blk.Items = items
			blk.Ticked = ticked
		case parser.BlockTable:
			if len(blk.Head) == 0 {
				continue
			}
			colCount := len(blk.Align)
			fixRow := func(r parser.TableRow) parser.TableRow {
				cells := make([]parser.Cell, colCount)
				for i := range colCount {
					if i < len(r.Cells) {
						c := r.Cells[i]
						c.Content = tidyLineOf(c.Content)
						cells[i] = c
					} else {
						cells[i] = parser.Cell{Plain: true}
					}
				}
				r.Cells = cells
				return r
			}
			head := make([]parser.TableRow, len(blk.Head))
			for i, r := range blk.Head {
				head[i] = fixRow(r)
			}
			rows := make([]parser.TableRow, len(blk.Rows))
			for i, r := range blk.Rows {
				rows[i] = fixRow(r)
			}
			blk.Head = head
			blk.Rows = rows
		case parser.BlockRule:
		case parser.BlockDirective:
			blk.Children = Tidy(blk.Children)
		}
		out = append(out, blk)
	}
	return out
}

func tidyLineOf(content []parser.Inline) []parser.Inline {
	return tidyInlines(content, true)
}

func tidyInlines(content []parser.Inline, oneLine bool) []parser.Inline {
	s := settledInlines(content, oneLine)
	if !hasNestedEmph(s) || canWriteInlines(s) {
		return s
	}
	var partial []parser.Inline
	for i := range s {
		one := s[i : i+1]
		if hasNestedEmph(one) && !canWriteInlines(one) {
			for _, part := range splitEmphApart(one) {
				partial = joinInline(partial, part)
			}
		} else {
			partial = joinInline(partial, cloneInline(s[i]))
		}
	}
	if canWriteInlines(partial) {
		return partial
	}
	all := splitEmphApart(s)
	if canWriteInlines(all) {
		return all
	}
	return s
}

func joinInline(out []parser.Inline, in parser.Inline) []parser.Inline {
	if len(out) > 0 && out[len(out)-1].Kind == parser.InlineText && in.Kind == parser.InlineText {
		out[len(out)-1].Text += in.Text
		return out
	}
	return append(out, in)
}

func hasNestedEmph(content []parser.Inline) bool {
	return hasNestedEmphRec(content, false)
}

func hasNestedEmphRec(content []parser.Inline, within bool) bool {
	for i := range content {
		in := &content[i]
		switch in.Kind {
		case parser.InlineEmph, parser.InlineStrong:
			if within || hasNestedEmphRec(in.Content, true) {
				return true
			}
		case parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			if hasNestedEmphRec(in.Content, within) {
				return true
			}
		}
	}
	return false
}

func canWriteInlines(content []parser.Inline) bool {
	p := parser.Block{Kind: parser.BlockParagraph, Content: content}
	_, err := WriteBody([]parser.Block{p})
	return err == nil
}

type emphWithin struct {
	emph   bool
	strong bool
	strike bool
	link   bool
}

type emphRun struct {
	within  emphWithin
	stretch []parser.Inline
}

func splitEmphApart(content []parser.Inline) []parser.Inline {
	var runs []emphRun
	var collect func(inlines []parser.Inline, w emphWithin)
	collect = func(inlines []parser.Inline, w emphWithin) {
		for _, in := range inlines {
			itemWithin := w
			switch in.Kind {
			case parser.InlineEmph:
				nw := w
				nw.emph = true
				collect(in.Content, nw)
				continue
			case parser.InlineStrong:
				nw := w
				nw.strong = true
				collect(in.Content, nw)
				continue
			case parser.InlineStrike:
				in.Content = splitEmphApart(in.Content)
			case parser.InlineLink:
				in.Content = splitEmphApart(in.Content)
			case parser.InlineDirective:
				in.Content = splitEmphApart(in.Content)
			case parser.InlineSoftBreak, parser.InlineHardBreak:
				itemWithin = emphWithin{}
			}
			if len(runs) > 0 && runs[len(runs)-1].within == itemWithin {
				runs[len(runs)-1].stretch = pushInline(runs[len(runs)-1].stretch, in)
			} else {
				runs = append(runs, emphRun{within: itemWithin, stretch: []parser.Inline{in}})
			}
		}
	}
	collect(content, emphWithin{})

	var out []parser.Inline
	for _, r := range runs {
		var wrapped []parser.Inline
		switch {
		case !r.within.emph && !r.within.strong:
			wrapped = r.stretch
		case r.within.emph && !r.within.strong:
			wrapped = wrapEmph(wrapped, r.stretch, parser.InlineEmph)
		case !r.within.emph && r.within.strong:
			wrapped = wrapEmph(wrapped, r.stretch, parser.InlineStrong)
		default:
			wrapped = wrapEmphWith(wrapped, r.stretch, func(c []parser.Inline) parser.Inline {
				return parser.Inline{
					Kind: parser.InlineEmph,
					Content: []parser.Inline{
						{Kind: parser.InlineStrong, Content: c},
					},
				}
			})
		}
		for _, in := range wrapped {
			out = joinInline(out, in)
		}
	}
	return out
}

func settledInlines(content []parser.Inline, oneLine bool) []parser.Inline {
	s := settleInlines(content, oneLine, emphWithin{})
	start := true
	trimInlineStarts(s, &start)
	end := true
	trimInlineEnds(s, &end)
	s = settleInlines(s, oneLine, emphWithin{})
	isBreak := func(in parser.Inline) bool {
		return in.Kind == parser.InlineSoftBreak || in.Kind == parser.InlineHardBreak
	}
	for len(s) > 0 && isBreak(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	lead := 0
	for lead < len(s) && isBreak(s[lead]) {
		lead++
	}
	return s[lead:]
}

func settleInlines(content []parser.Inline, oneLine bool, w emphWithin) []parser.Inline {
	var out []parser.Inline
	for _, in := range content {
		switch in.Kind {
		case parser.InlineText, parser.InlineHTML:
			out = pushInline(out, parser.Inline{Kind: parser.InlineText, Text: onOneLine(in.Text)})
		case parser.InlineCode:
			out = pushInline(out, parser.Inline{Kind: parser.InlineCode, Text: onOneLine(in.Text)})
		case parser.InlineSoftBreak, parser.InlineHardBreak:
			if oneLine {
				out = pushInline(out, parser.Inline{Kind: parser.InlineText, Text: " "})
			} else {
				out = pushInline(out, in)
			}
		case parser.InlineEmph:
			inner := settleInlines(in.Content, oneLine, emphWithin{emph: true, strong: w.strong, strike: w.strike, link: w.link})
			if w.emph {
				for _, x := range inner {
					out = pushInline(out, x)
				}
			} else {
				out = wrapEmph(out, inner, parser.InlineEmph)
			}
		case parser.InlineStrong:
			inner := settleInlines(in.Content, oneLine, emphWithin{emph: w.emph, strong: true, strike: w.strike, link: w.link})
			if w.strong {
				for _, x := range inner {
					out = pushInline(out, x)
				}
			} else {
				out = wrapEmph(out, inner, parser.InlineStrong)
			}
		case parser.InlineStrike:
			inner := settleInlines(in.Content, oneLine, emphWithin{emph: w.emph, strong: w.strong, strike: true, link: w.link})
			if w.strike {
				for _, x := range inner {
					out = pushInline(out, x)
				}
			} else {
				out = wrapEmph(out, inner, parser.InlineStrike)
			}
		case parser.InlineLink:
			inner := settleInlines(in.Content, oneLine, emphWithin{emph: w.emph, strong: w.strong, strike: w.strike, link: true})
			target, ok := cleanAddress(in.Target)
			if ok && !w.link {
				out = pushInline(out, parser.Inline{
					Kind:    parser.InlineLink,
					Target:  target,
					Title:   in.Title,
					Content: inner,
				})
			} else {
				for _, x := range inner {
					out = pushInline(out, x)
				}
			}
		case parser.InlineImage:
			alt := onOneLine(in.Alt)
			if target, ok := cleanAddress(in.Target); ok {
				out = pushInline(out, parser.Inline{
					Kind:   parser.InlineImage,
					Target: target,
					Title:  in.Title,
					Alt:    alt,
				})
			} else {
				out = pushInline(out, parser.Inline{Kind: parser.InlineText, Text: alt})
			}
		case parser.InlineDirective:
			inner := settleInlines(in.Content, oneLine, w)
			out = pushInline(out, parser.Inline{
				Kind:    parser.InlineDirective,
				Name:    in.Name,
				Attrs:   in.Attrs,
				Content: inner,
			})
		}
	}
	return out
}

func onOneLine(text string) string {
	text = strings.ReplaceAll(text, "\r", "")
	return strings.ReplaceAll(text, "\n", " ")
}

func cleanAddress(target string) (string, bool) {
	var b strings.Builder
	for _, ch := range strings.TrimSpace(target) {
		switch {
		case ch == ' ':
			b.WriteString("%20")
		case unicode.IsSpace(ch):
		default:
			b.WriteRune(ch)
		}
	}
	if b.Len() == 0 {
		return "", false
	}
	return b.String(), true
}

func wrapEmph(out []parser.Inline, content []parser.Inline, kind parser.InlineKind) []parser.Inline {
	return wrapEmphWith(out, content, func(c []parser.Inline) parser.Inline {
		if kind == parser.InlineStrong && len(c) == 1 && c[0].Kind == parser.InlineEmph {
			return parser.Inline{
				Kind: parser.InlineEmph,
				Content: []parser.Inline{
					{Kind: parser.InlineStrong, Content: c[0].Content},
				},
			}
		}
		return parser.Inline{Kind: kind, Content: c}
	})
}

func wrapEmphWith(out []parser.Inline, content []parser.Inline, build func([]parser.Inline) parser.Inline) []parser.Inline {
	isBreak := func(in parser.Inline) bool {
		return in.Kind == parser.InlineSoftBreak || in.Kind == parser.InlineHardBreak
	}
	var before []parser.Inline
	for len(content) > 0 {
		if isBreak(content[0]) {
			before = append(before, content[0])
			content = content[1:]
			continue
		}
		if content[0].Kind == parser.InlineText {
			t := content[0].Text
			trimmed := strings.TrimLeftFunc(t, unicode.IsSpace)
			if len(trimmed) == len(t) {
				break
			}
			before = append(before, parser.Inline{Kind: parser.InlineText, Text: t[:len(t)-len(trimmed)]})
			if trimmed == "" {
				content = content[1:]
			} else {
				content[0].Text = trimmed
				break
			}
			continue
		}
		break
	}
	var after []parser.Inline
	for len(content) > 0 {
		last := len(content) - 1
		if isBreak(content[last]) {
			after = append(after, content[last])
			content = content[:last]
			continue
		}
		if content[last].Kind == parser.InlineText {
			t := content[last].Text
			trimmed := strings.TrimRightFunc(t, unicode.IsSpace)
			if len(trimmed) == len(t) {
				break
			}
			after = append(after, parser.Inline{Kind: parser.InlineText, Text: t[len(trimmed):]})
			if trimmed == "" {
				content = content[:last]
			} else {
				content[last].Text = trimmed
				break
			}
			continue
		}
		break
	}
	for _, in := range before {
		out = pushInline(out, in)
	}
	if len(content) > 0 {
		out = pushInline(out, build(content))
	}
	for i := len(after) - 1; i >= 0; i-- {
		out = pushInline(out, after[i])
	}
	return out
}

func pushInline(out []parser.Inline, in parser.Inline) []parser.Inline {
	if (in.Kind == parser.InlineText || in.Kind == parser.InlineCode) && in.Text == "" {
		return out
	}
	if len(out) > 0 {
		last := &out[len(out)-1]
		switch {
		case last.Kind == parser.InlineText && in.Kind == parser.InlineText:
			last.Text += in.Text
			return out
		case last.Kind == parser.InlineCode && in.Kind == parser.InlineCode:
			last.Text += in.Text
			return out
		case (last.Kind == parser.InlineEmph && in.Kind == parser.InlineEmph) ||
			(last.Kind == parser.InlineStrong && in.Kind == parser.InlineStrong) ||
			(last.Kind == parser.InlineStrike && in.Kind == parser.InlineStrike):
			for _, child := range in.Content {
				last.Content = pushInline(last.Content, child)
			}
			return out
		case last.Kind == parser.InlineSoftBreak && in.Kind == parser.InlineHardBreak:
			last.Kind = parser.InlineHardBreak
			return out
		case (last.Kind == parser.InlineSoftBreak || last.Kind == parser.InlineHardBreak) &&
			(in.Kind == parser.InlineSoftBreak || in.Kind == parser.InlineHardBreak):
			return out
		}
	}
	return append(out, in)
}

func trimInlineStarts(content []parser.Inline, start *bool) {
	for i := range content {
		in := &content[i]
		switch in.Kind {
		case parser.InlineText:
			if *start {
				in.Text = strings.TrimLeftFunc(in.Text, unicode.IsSpace)
			}
			*start = *start && in.Text == ""
		case parser.InlineSoftBreak, parser.InlineHardBreak:
			*start = true
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike:
			trimInlineStarts(in.Content, start)
		case parser.InlineLink, parser.InlineDirective:
			*start = false
			trimInlineStarts(in.Content, start)
			*start = false
		default:
			*start = false
		}
	}
}

func trimInlineEnds(content []parser.Inline, end *bool) {
	for i := len(content) - 1; i >= 0; i-- {
		in := &content[i]
		switch in.Kind {
		case parser.InlineText:
			if *end {
				in.Text = strings.TrimRightFunc(in.Text, unicode.IsSpace)
			}
			*end = *end && in.Text == ""
		case parser.InlineSoftBreak, parser.InlineHardBreak:
			*end = true
		case parser.InlineEmph, parser.InlineStrong, parser.InlineStrike:
			trimInlineEnds(in.Content, end)
		case parser.InlineLink, parser.InlineDirective:
			*end = false
			trimInlineEnds(in.Content, end)
			*end = false
		default:
			*end = false
		}
	}
}
