package layout

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

// pageNumber holds a page's counter value, its counter style, and the last
// page number in its numbering run.
type pageNumber struct {
	number uint64
	style  style.CounterStyle
	last   uint64
}

// paintMargins adds page margin boxes to every page. Margin boxes are painted
// after body content and do not affect pagination.
func paintMargins(
	doc *parser.Document,
	sheet *style.Stylesheet,
	fonts *Fonts,
	sh *shaper,
	page style.Page,
	numbers []pageNumber,
	pages [][]Item,
	warnings *[]*parser.Error,
) error {
	left := page.MarginLeft
	contentWidth := page.Width - page.MarginLeft - page.MarginRight
	var reported []int

	for idx := range pages {
		for _, pos := range style.AllMarginPositions {
			mb := sheet.MarginBox(pos, idx == 0)
			if mb == nil {
				continue
			}
			line := mb.Line

			var content strings.Builder
			for _, part := range mb.Content {
				switch part.Kind {
				case style.ContentText:
					content.WriteString(part.Text)
				case style.ContentPage:
					cs := numbers[idx].style
					if part.HasStyle {
						cs = part.Style
					}
					content.WriteString(cs.Format(numbers[idx].number))
				case style.ContentPages:
					cs := numbers[idx].style
					if part.HasStyle {
						cs = part.Style
					}
					content.WriteString(cs.Format(numbers[idx].last))
				case style.ContentMeta:
					val, ok := doc.MetaValue(part.Key)
					if !ok {
						return parser.NewError(line, "unknown-meta", fmt.Sprintf("the meta section has no `%s`", part.Key))
					}
					content.WriteString(val)
				}
			}
			if content.Len() == 0 {
				continue
			}

			st := sheet.MarginBoxStyle(mb)
			b := newParaBuilder(true)
			sp := b.span(st, false, fonts)
			for _, ch := range content.String() {
				b.push(sp, ch)
			}
			prepared, err := prepare(b.finish(), fonts, sh)
			if err != nil {
				return withLine(line, err)
			}

			width := prepared.width()
			if width > contentWidth && !slices.Contains(reported, line) {
				reported = append(reported, line)
				*warnings = append(*warnings, parser.NewError(
					line,
					"overfull-line",
					"a margin box is wider than the page's content area",
				))
			}

			var x Units
			switch pos.Align() {
			case style.AlignCenter:
				x = left + divEuclid(contentWidth-width, 2)
			case style.AlignEnd:
				x = left + contentWidth - width
			default:
				x = left
			}

			var marginTop, margin Units
			if pos.IsTop() {
				marginTop, margin = 0, page.MarginTop
			} else {
				marginTop, margin = page.Height-page.MarginBottom, page.MarginBottom
			}
			lineTop := marginTop + divEuclid(margin-st.ResolvedLineHeight(), 2)
			base, err := baseline(&st, fonts)
			if err != nil {
				return withLine(line, err)
			}
			pages[idx] = append(pages[idx], prepared.placeAt(x, lineTop+base, fonts)...)
		}
	}
	return nil
}
