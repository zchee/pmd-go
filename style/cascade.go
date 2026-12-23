package style

import (
	"cmp"
	"slices"
)

// Element carries the identity and classes needed to match CSS selectors.
type Element struct {
	Name    string
	ID      string
	HasID   bool
	Classes []string
}

type cascadeFrame struct {
	elem  Element
	style Style
}

// Cascade resolves element styles against a Stylesheet. Callers can either
// compute styles statelessly with Resolve or walk the element tree with
// Enter / EnterAligned / Leave.
type Cascade struct {
	sheet   *Stylesheet
	stack   []cascadeFrame
	matched []int
}

// NewCascade returns a Cascade bound to sheet.
func NewCascade(sheet *Stylesheet) *Cascade {
	return &Cascade{sheet: sheet}
}

func (c compound) matches(elem Element) bool {
	if c.hasName && c.name != elem.Name {
		return false
	}
	if c.hasID && (!elem.HasID || c.id != elem.ID) {
		return false
	}
	for _, class := range c.classes {
		if !slices.Contains(elem.Classes, class) {
			return false
		}
	}
	return true
}

func selectorMatches(selector []compound, ancestors []Element, elem Element) bool {
	if len(selector) == 0 {
		return false
	}
	if !selector[len(selector)-1].matches(elem) {
		return false
	}
	// Each remaining compound must match some ancestor, in order, going outward.
	want := len(selector) - 2
	for i := len(ancestors) - 1; i >= 0 && want >= 0; i-- {
		if selector[want].matches(ancestors[i]) {
			want--
		}
	}
	return want < 0
}

func selectorMatchesStack(selector []compound, stack []cascadeFrame) bool {
	if len(selector) == 0 || len(stack) == 0 {
		return false
	}
	if !selector[len(selector)-1].matches(stack[len(stack)-1].elem) {
		return false
	}
	want := len(selector) - 2
	for i := len(stack) - 2; i >= 0 && want >= 0; i-- {
		if selector[want].matches(stack[i].elem) {
			want--
		}
	}
	return want < 0
}

// Resolve computes the style for elem given its ancestors (outermost first)
// and optional parent style. If parent is nil, CSS initial values are used.
func (c *Cascade) Resolve(ancestors []Element, elem Element, parent *Style) Style {
	var base Style
	if parent != nil {
		base = *parent
	} else {
		base = initialStyle()
	}
	return cloneSlices(c.resolveMatched(base, nil, func(sel []compound) bool {
		return selectorMatches(sel, ancestors, elem)
	}))
}

// Enter pushes elem onto the cascade stack and returns its computed style.
func (c *Cascade) Enter(elem Element) Style {
	return c.EnterAligned(elem, nil)
}

// EnterAligned pushes elem onto the cascade stack, optionally overriding the
// inherited text-align with a column alignment before applying matched rules.
func (c *Cascade) EnterAligned(elem Element, align *TextAlign) Style {
	var parent Style
	if len(c.stack) > 0 {
		parent = c.stack[len(c.stack)-1].style
	} else {
		parent = initialStyle()
	}
	c.stack = append(c.stack, cascadeFrame{elem: elem})
	style := c.resolveMatched(parent, align, func(sel []compound) bool {
		return selectorMatchesStack(sel, c.stack)
	})
	c.stack[len(c.stack)-1].style = style
	return cloneSlices(style)
}

// Leave pops the innermost element from the cascade stack.
func (c *Cascade) Leave() {
	if len(c.stack) > 0 {
		c.stack = c.stack[:len(c.stack)-1]
	}
}

func (c *Cascade) resolveMatched(parent Style, align *TextAlign, match func([]compound) bool) Style {
	matched := c.matched[:0]
	for i := range c.sheet.rules {
		if match(c.sheet.rules[i].selector) {
			matched = append(matched, i)
		}
	}
	c.matched = matched
	slices.SortFunc(matched, func(a, b int) int {
		sa, sb := c.sheet.rules[a].specificity, c.sheet.rules[b].specificity
		if d := cmp.Compare(sa[0], sb[0]); d != 0 {
			return d
		}
		if d := cmp.Compare(sa[1], sb[1]); d != 0 {
			return d
		}
		if d := cmp.Compare(sa[2], sb[2]); d != 0 {
			return d
		}
		return cmp.Compare(a, b)
	})

	style := parent.inherit()
	if align != nil {
		style.TextAlign = *align
	}

	// Resolve font-size across matched rules first because em units in every
	// other property refer to the element's final computed font size.
	for _, idx := range matched {
		decls := c.sheet.rules[idx].decls
		for i := range decls {
			if decls[i].kind == declFontSize {
				style.FontSize = decls[i].length.resolve(parent.FontSize, parent.FontSize)
			}
		}
	}
	for _, idx := range matched {
		decls := c.sheet.rules[idx].decls
		for i := range decls {
			applyDecl(&style, &decls[i])
		}
	}
	return style
}

func cloneSlices(s Style) Style {
	if len(s.FontFamily) > 0 {
		s.FontFamily = slices.Clone(s.FontFamily)
	}
	if len(s.Features) > 0 {
		s.Features = slices.Clone(s.Features)
	}
	return s
}

// MarginBoxStyle computes the text style of marginBox: the computed style of
// body with the margin box's own declarations applied on top.
func (s *Stylesheet) MarginBoxStyle(marginBox *MarginBox) Style {
	body := NewCascade(s).Resolve(nil, Element{Name: "body"}, nil)
	style := body.inherit()
	applyAll(&style, body.FontSize, marginBox.decls)
	return cloneSlices(style)
}

// applyAll applies declarations in order so later declarations win. Font size
// is resolved first because em units in every other property refer to it.
func applyAll(style *Style, parentFontSize Units, decls []decl) {
	for i := range decls {
		if decls[i].kind == declFontSize {
			style.FontSize = decls[i].length.resolve(parentFontSize, parentFontSize)
		}
	}
	for i := range decls {
		applyDecl(style, &decls[i])
	}
}

func applyDecl(style *Style, d *decl) {
	em := style.FontSize
	switch d.kind {
	case declFontSize:
		// Already applied in the first pass.
	case declFontFamily:
		style.FontFamily = d.fontFamily
	case declFontWeight:
		style.FontWeight = d.weight
	case declItalic:
		style.Italic = d.flag
	case declFeatures:
		style.Features = d.features
	case declLineHeightNumber:
		style.LineHeight = LineHeight{Kind: LineHeightNumber, Value: d.scaled}
	case declLineHeightLength:
		style.LineHeight = LineHeight{Kind: LineHeightLength, Value: d.length.resolve(em, 0)}
	case declColor:
		style.Color = d.color
	case declDirection:
		style.Direction = d.direction
	case declTextAlign:
		style.TextAlign = d.textAlign
	case declTextIndent:
		style.TextIndent = d.length.resolve(em, 0)
	case declDecoration:
		style.Underline = d.flag
		style.LineThrough = d.through
	case declOrphans:
		style.Orphans = d.count
	case declWidows:
		style.Widows = d.count
	case declListStyle:
		style.ListStyle = d.listStyle
	case declNumberDecimal:
		style.NumberMarks.Decimal = d.text
	case declNumberGroup:
		style.NumberMarks.Group = d.text
	case declNumberMinus:
		style.NumberMarks.Minus = d.text
	case declBackground:
		if d.hasColor {
			style.Background = new(d.color)
		} else {
			style.Background = nil
		}
	case declMargin:
		if d.hasLength {
			style.Margin.set(d.side, new(d.length.resolve(em, 0)))
		} else {
			style.Margin.set(d.side, nil)
		}
	case declPadding:
		style.Padding.set(d.side, d.length.resolve(em, 0))
	case declBorder:
		if d.hasBorder {
			style.Border.set(d.side, new(Border{
				Width: d.borderWidth.resolve(em, 0),
				Color: d.color,
			}))
		} else {
			style.Border.set(d.side, nil)
		}
	case declWidth:
		style.Width = resolveSize(d.length, d.hasLength, em)
	case declHeight:
		style.Height = resolveSize(d.length, d.hasLength, em)
	case declBreakBefore:
		style.BreakBefore = d.brk
	case declBreakAfter:
		style.BreakAfter = d.brk
	case declBreakInsideAvoid:
		style.BreakInsideAvoid = d.flag
	case declPageLabel:
		style.PageLabel = new(d.pageLabel)
	case declColumnCount:
		style.ColumnCount = d.count
	case declColumnGap:
		if d.hasLength {
			style.ColumnGap = new(d.length.resolve(em, 0))
		} else {
			style.ColumnGap = nil
		}
	case declColumnBalance:
		style.ColumnBalance = d.flag
	case declColumnSpanAll:
		style.ColumnSpanAll = d.flag
	}
}

func resolveSize(l length, has bool, em Units) Size {
	if !has {
		return Size{Kind: SizeAuto}
	}
	if l.unit == unitPercent {
		return Size{Kind: SizePercent, Value: l.scaled}
	}
	return Size{Kind: SizeLength, Value: l.resolve(em, 0)}
}
