package style

import (
	"errors"
	"slices"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func mustSheet(t *testing.T, css string) *Stylesheet {
	t.Helper()
	s, err := ParseStylesheet(&parser.Raw{Line: 9, Text: css})
	if err != nil {
		t.Fatalf("ParseStylesheet failed: %v", err)
	}
	return s
}

func expectError(t *testing.T, css string, wantCode string, wantLine int) {
	t.Helper()
	_, err := ParseStylesheet(&parser.Raw{Line: 9, Text: css})
	if err == nil {
		t.Fatalf("expected error for %q, got nil", css)
	}
	var perr *parser.Error
	if !errors.As(err, &perr) {
		t.Fatalf("expected *parser.Error for %q, got %T: %v", css, err, err)
	}
	if perr.Code != wantCode || perr.Line != wantLine {
		t.Errorf("for %q: got (%q, %d), want (%q, %d): %s", css, perr.Code, perr.Line, wantCode, wantLine, perr.Message)
	}
}

func el(name string) Element {
	return Element{Name: name}
}

func TestDefaultPageIsA4With25mmMargins(t *testing.T) {
	s, err := ParseStylesheet(nil)
	if err != nil {
		t.Fatalf("ParseStylesheet(nil) failed: %v", err)
	}
	if s.Page.Width != 595_276 || s.Page.Height != 841_890 {
		t.Errorf("got page size (%d, %d), want (595276, 841890)", s.Page.Width, s.Page.Height)
	}
	if s.Page.MarginTop != 70_866 || s.Page.MarginLeft != 70_866 ||
		s.Page.MarginRight != 70_866 || s.Page.MarginBottom != 70_866 {
		t.Errorf("got margins %+v, want all 70866", s.Page)
	}
}

func TestLengthConversionAndRounding(t *testing.T) {
	s := mustSheet(t, "p { margin-top: 1in; margin-bottom: 4px; padding-top: 1mm; padding-bottom: 0.0005pt; padding-inline-start: 1cm; text-indent: -1.5em; }")
	c := NewCascade(s)
	c.Enter(el("body"))
	p := c.Enter(el("p"))
	if p.Margin.Top == nil || *p.Margin.Top != 72_000 {
		t.Errorf("margin-top = %v, want 72000", p.Margin.Top)
	}
	if p.Margin.Bottom == nil || *p.Margin.Bottom != 3_000 {
		t.Errorf("margin-bottom = %v, want 3000", p.Margin.Bottom)
	}
	if p.Padding.Top != 2_835 {
		t.Errorf("padding-top (1mm) = %d, want 2835", p.Padding.Top)
	}
	if p.Padding.Bottom != 1 {
		t.Errorf("padding-bottom (0.0005pt) = %d, want 1", p.Padding.Bottom)
	}
	if p.Padding.Start != 28_346 {
		t.Errorf("padding-inline-start (1cm) = %d, want 28346", p.Padding.Start)
	}
	if p.TextIndent != -16_500 {
		t.Errorf("text-indent (-1.5em at 11pt) = %d, want -16500", p.TextIndent)
	}

	// Negative half-up Euclidean rounding.
	if got := DivRound(-1, 1, 2); got != 0 {
		t.Errorf("DivRound(-1, 1, 2) = %d, want 0", got)
	}
	if got := DivRound(-3, 1, 2); got != -1 {
		t.Errorf("DivRound(-3, 1, 2) = %d, want -1", got)
	}
	if got := DivRound(-5, 1, 4); got != -1 {
		t.Errorf("DivRound(-5, 1, 4) = %d, want -1", got)
	}
	if got := DivRound(-7, 1, 4); got != -2 {
		t.Errorf("DivRound(-7, 1, 4) = %d, want -2", got)
	}

	// Percentage size resolution.
	pctSheet := mustSheet(t, "img { width: 50%; height: 12pt; }")
	img := NewCascade(pctSheet).Resolve([]Element{el("body")}, el("img"), nil)
	if w, ok := img.Width.Resolve(200_000); !ok || w != 100_000 {
		t.Errorf("width 50%% of 200000 = (%d, %v), want (100000, true)", w, ok)
	}
	if h, ok := img.Height.Resolve(200_000); !ok || h != 12_000 {
		t.Errorf("height 12pt = (%d, %v), want (12000, true)", h, ok)
	}
	if _, ok := (Size{Kind: SizeAuto}).Resolve(200_000); ok {
		t.Errorf("SizeAuto.Resolve returned ok=true")
	}

	// Font-size percentage resolves against parent font size; em on other props resolves against self.
	emSheet := mustSheet(t, "p { font-size: 150%; margin-top: 1em; }")
	body := NewCascade(emSheet).Resolve(nil, el("body"), nil)
	ep := NewCascade(emSheet).Resolve([]Element{el("body")}, el("p"), &body)
	if ep.FontSize != 16_500 {
		t.Errorf("font-size 150%% of 11pt = %d, want 16500", ep.FontSize)
	}
	if ep.Margin.Top == nil || *ep.Margin.Top != 16_500 {
		t.Errorf("margin-top 1em = %v, want 16500", ep.Margin.Top)
	}
}

func TestNumberMarks(t *testing.T) {
	s := mustSheet(t, "table { number-decimal: \",\"; number-group: \".\"; number-minus: \"\u2212\"; }\ntd { number-group: none; }")
	c := NewCascade(s)
	body := c.Enter(el("body")).NumberMarks
	if got := body.Show("-1238.50"); got != "-1238.50" {
		t.Errorf("body.Show = %q, want -1238.50", got)
	}
	table := c.Enter(el("table")).NumberMarks
	cases := [][2]string{
		{"-1238.50", "\u22121.238,50"},
		{"1234567", "1.234.567"},
		{"123456.789000", "123.456,789000"},
		{"999", "999"},
		{"0.5", "0,5"},
	}
	for _, tc := range cases {
		if got := table.Show(tc[0]); got != tc[1] {
			t.Errorf("table.Show(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
	th := c.Enter(el("th")).NumberMarks
	if th != table {
		t.Errorf("th should inherit number marks: got %+v, want %+v", th, table)
	}
	c.Leave()
	td := c.Enter(el("td")).NumberMarks
	if got := td.Show("-1238.50"); got != "\u22121238,50" {
		t.Errorf("td.Show = %q, want \u22121238,50", got)
	}

	for _, bad := range []string{
		`p { number-decimal: none; }`,
		`p { number-decimal: ""; }`,
		`p { number-decimal: ,; }`,
		`p { number-group: ""; }`,
		`p { number-minus: minus; }`,
		`p { number-group: "0"; }`,
		"p { number-decimal: \"\u0662\"; }",
		"p { number-minus: \"\x07\"; }",
	} {
		expectError(t, bad, "bad-style", 10)
	}
}

func TestColumns(t *testing.T) {
	s := mustSheet(t, ".two { column-count: 2; }\n.three { column-count: 3; column-gap: 2em; column-fill: auto; }\nh2 { font-size: 20pt; column-span: all; break-before: column; }")
	c := NewCascade(s)
	body := c.Enter(el("body"))
	if body.ColumnCount != 1 || !body.ColumnBalance || body.ColumnSpanAll {
		t.Errorf("unexpected body columns: %+v", body)
	}
	two := c.Enter(Element{Name: "div", Classes: []string{"two"}})
	if two.ColumnCount != 2 || two.ResolvedColumnGap() != 11_000 {
		t.Errorf("two: count=%d gap=%d, want (2, 11000)", two.ColumnCount, two.ResolvedColumnGap())
	}
	p := c.Enter(el("p"))
	if p.ColumnCount != 1 {
		t.Errorf("columns should not be inherited, got %d", p.ColumnCount)
	}
	c.Leave()
	h2 := c.Enter(el("h2"))
	if !h2.ColumnSpanAll || h2.BreakBefore != BreakColumn {
		t.Errorf("h2: span=%v breakBefore=%v", h2.ColumnSpanAll, h2.BreakBefore)
	}
	c.Leave()
	c.Leave()
	three := c.Enter(Element{Name: "div", Classes: []string{"three"}})
	if three.ColumnCount != 3 || three.ResolvedColumnGap() != 22_000 || three.ColumnBalance {
		t.Errorf("three: count=%d gap=%d balance=%v", three.ColumnCount, three.ResolvedColumnGap(), three.ColumnBalance)
	}

	for _, bad := range []string{
		"p { column-count: 0; }",
		"p { column-count: auto; }",
		"p { column-count: 1.5; }",
		"p { column-count: -2; }",
		"p { column-gap: -1pt; }",
		"p { column-gap: 10%; }",
		"p { column-fill: balance-all; }",
		"p { column-span: 2; }",
		"p { column-width: 60mm; }",
		"p { columns: 2; }",
		"p { column-rule: 1pt solid #000; }",
		"p { break-inside: avoid-column; }",
	} {
		expectError(t, bad, "bad-style", 10)
	}
}

func TestPageLabels(t *testing.T) {
	s := mustSheet(t, ".front { page-label: lower-roman; }\n.main { page-label: decimal 7; }")
	c := NewCascade(s)
	if got := c.Enter(el("body")).PageLabel; got != nil {
		t.Errorf("body page-label = %v, want nil", got)
	}
	front := c.Enter(Element{Name: "note", Classes: []string{"front"}})
	if front.PageLabel == nil || front.PageLabel.Style != CounterLowerRoman || front.PageLabel.Start != 1 {
		t.Errorf("front page-label = %+v, want {LowerRoman 1}", front.PageLabel)
	}
	if got := c.Enter(el("p")).PageLabel; got != nil {
		t.Errorf("page-label should not inherit, got %+v", got)
	}
	c.Leave()
	c.Leave()
	main := c.Enter(Element{Name: "note", Classes: []string{"main"}})
	if main.PageLabel == nil || main.PageLabel.Style != CounterDecimal || main.PageLabel.Start != 7 {
		t.Errorf("main page-label = %+v, want {Decimal 7}", main.PageLabel)
	}

	for _, bad := range []string{"greek", "decimal 0", "decimal -1", "decimal 1 2", "decimal +3", "7", "decimal 1000000"} {
		expectError(t, "p { page-label: "+bad+"; }", "bad-style", 10)
	}
}

func TestDefaultsInheritAndReset(t *testing.T) {
	s, err := ParseStylesheet(nil)
	if err != nil {
		t.Fatalf("ParseStylesheet(nil) failed: %v", err)
	}
	c := NewCascade(s)
	body := c.Enter(el("body"))
	if body.FontSize != 11_000 || body.ResolvedLineHeight() != 15_400 {
		t.Errorf("body: size=%d lh=%d, want (11000, 15400)", body.FontSize, body.ResolvedLineHeight())
	}
	h1 := c.Enter(el("h1"))
	if h1.FontSize != 22_000 || h1.FontWeight != 700 || h1.ResolvedLineHeight() != 26_400 {
		t.Errorf("h1: size=%d weight=%d lh=%d", h1.FontSize, h1.FontWeight, h1.ResolvedLineHeight())
	}
	if *h1.Margin.Top != 30_800 || *h1.Margin.Bottom != 13_200 {
		t.Errorf("h1 margins: top=%d bottom=%d, want (30800, 13200)", *h1.Margin.Top, *h1.Margin.Bottom)
	}
	if h1.BreakAfter != BreakAvoid || !h1.BreakInsideAvoid {
		t.Errorf("h1 breaks: after=%v insideAvoid=%v", h1.BreakAfter, h1.BreakInsideAvoid)
	}
	em := c.Enter(el("em"))
	if !em.Italic || em.FontWeight != 700 {
		t.Errorf("em should inherit bold from h1: italic=%v weight=%d", em.Italic, em.FontWeight)
	}
	if em.Margin.Top == nil || *em.Margin.Top != 0 {
		t.Errorf("margins must not inherit, got %v", em.Margin.Top)
	}
	c.Leave()
	c.Leave()
	p := c.Enter(el("p"))
	if p.FontSize != 11_000 || *p.Margin.Top != 8_800 {
		t.Errorf("p: size=%d margin-top=%d, want (11000, 8800)", p.FontSize, *p.Margin.Top)
	}
}

func TestUnitlessLineHeightInheritance(t *testing.T) {
	s := mustSheet(t, "body { font-size: 10pt; line-height: 1.5; } p { font-size: 20pt; }")
	c := NewCascade(s)
	body := c.Resolve(nil, el("body"), nil)
	if body.ResolvedLineHeight() != 15_000 {
		t.Errorf("body lh = %d, want 15000", body.ResolvedLineHeight())
	}
	p := c.Resolve([]Element{el("body")}, el("p"), &body)
	if p.LineHeight.Kind != LineHeightNumber || p.ResolvedLineHeight() != 30_000 {
		t.Errorf("p lh = (%+v, %d), want (number, 30000)", p.LineHeight, p.ResolvedLineHeight())
	}
}

func TestSpecificityThenOrder(t *testing.T) {
	s := mustSheet(t, `p { color: #111; } .lead { color: #222; } p.lead { color: #333; } #x { color: #444; }
blockquote p { color: #555; } p { text-indent: 2pt; } p { text-indent: 3pt; }`)
	c := NewCascade(s)
	body := c.Resolve(nil, el("body"), nil)
	if got := c.Resolve([]Element{el("body")}, el("p"), &body).Color; got != (RGB{0x11, 0x11, 0x11}) {
		t.Errorf("p color = %v, want #111", got)
	}
	lead := c.Resolve([]Element{el("body")}, Element{Name: "p", Classes: []string{"lead"}}, &body)
	if lead.Color != (RGB{0x33, 0x33, 0x33}) || lead.TextIndent != 3_000 {
		t.Errorf("p.lead = (%v, %d), want (#333, 3000)", lead.Color, lead.TextIndent)
	}
	idEl := c.Resolve([]Element{el("body")}, Element{Name: "p", ID: "x", HasID: true, Classes: []string{"lead"}}, &body)
	if idEl.Color != (RGB{0x44, 0x44, 0x44}) {
		t.Errorf("#x color = %v, want #444", idEl.Color)
	}
	desc := c.Resolve([]Element{el("body"), el("blockquote"), el("note")}, el("p"), &body)
	if desc.Color != (RGB{0x55, 0x55, 0x55}) {
		t.Errorf("blockquote p color = %v, want #555", desc.Color)
	}
}

func TestTextDecoration(t *testing.T) {
	s := mustSheet(t, "h1 { text-decoration: line-through underline; } h1 em { text-decoration: none; }")
	c := NewCascade(s)
	c.Enter(el("body"))
	check := func(st Style, under, through bool, label string) {
		t.Helper()
		if st.Underline != under || st.LineThrough != through {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", label, st.Underline, st.LineThrough, under, through)
		}
	}
	check(c.Enter(el("p")), false, false, "p")
	check(c.Enter(el("del")), false, true, "del")
	check(c.Enter(el("strong")), false, true, "del strong")
	c.Leave()
	check(c.Enter(el("a")), true, true, "del a")
	c.Leave()
	c.Leave()
	check(c.Enter(el("a")), true, false, "a")
	check(c.Enter(el("del")), true, true, "a del")
	c.Leave()
	c.Leave()
	c.Leave()
	check(c.Enter(el("h1")), true, true, "h1")
	check(c.Enter(el("em")), false, false, "h1 em")

	for _, bad := range []string{"overline", "underline underline", "none underline"} {
		expectError(t, "p { text-decoration: "+bad+"; }", "bad-style", 10)
	}
	expectError(t, "p { text-decoration: ; }", "bad-style", 10)
}

func TestFontsAndPages(t *testing.T) {
	s := mustSheet(t, `/* fonts */ @font-face { font-family: "Plex"; src: url(asset:plex-bold); font-weight: bold; }
@page { size: letter landscape; margin: 1in 20mm; }
body { font-family: "Plex", "Other"; font-feature-settings: "tnum", "liga" 0; }`)
	wantFonts := []FontFace{{
		Line:   10,
		Family: "Plex",
		Asset:  "plex-bold",
		Weight: 700,
		Italic: false,
	}}
	if !slices.Equal(s.Fonts, wantFonts) {
		t.Errorf("fonts = %+v, want %+v", s.Fonts, wantFonts)
	}
	if s.Page.Width != 792_000 || s.Page.Height != 612_000 {
		t.Errorf("page size = (%d, %d), want (792000, 612000)", s.Page.Width, s.Page.Height)
	}
	if s.Page.MarginTop != 72_000 || s.Page.MarginRight != 56_693 ||
		s.Page.MarginBottom != 72_000 || s.Page.MarginLeft != 56_693 {
		t.Errorf("page margins = %+v", s.Page)
	}
	body := NewCascade(s).Resolve(nil, el("body"), nil)
	if !slices.Equal(body.FontFamily, []string{"Plex", "Other"}) {
		t.Errorf("font-family = %v", body.FontFamily)
	}
	wantFeats := []Feature{
		{Tag: [4]byte{'t', 'n', 'u', 'm'}, Value: 1},
		{Tag: [4]byte{'l', 'i', 'g', 'a'}, Value: 0},
	}
	if !slices.Equal(body.Features, wantFeats) {
		t.Errorf("features = %v, want %v", body.Features, wantFeats)
	}
}

func TestShorthandsAndBorders(t *testing.T) {
	s := mustSheet(t, `p { margin: 10pt auto; padding: 2pt 4pt; border: 1pt solid #0f0; }
blockquote { border-inline-start: 2pt solid #2e6e5a; border-top: none; background-color: transparent; }`)
	c := NewCascade(s)
	body := c.Resolve(nil, el("body"), nil)
	p := c.Resolve([]Element{el("body")}, el("p"), &body)
	if *p.Margin.Top != 10_000 || *p.Margin.Bottom != 10_000 || p.Margin.Start != nil || p.Margin.End != nil {
		t.Errorf("p margins = %+v", p.Margin)
	}
	if p.Padding.Top != 2_000 || p.Padding.Bottom != 2_000 || p.Padding.Start != 4_000 || p.Padding.End != 4_000 {
		t.Errorf("p padding = %+v", p.Padding)
	}
	if p.Border.Top == nil || p.Border.Top.Width != 1_000 || p.Border.Top.Color != (RGB{0, 255, 0}) {
		t.Errorf("p border = %+v", p.Border)
	}
	bq := c.Resolve([]Element{el("body")}, el("blockquote"), &body)
	if bq.Border.Start == nil || bq.Border.Start.Width != 2_000 || bq.Border.Start.Color != (RGB{0x2e, 0x6e, 0x5a}) {
		t.Errorf("blockquote border-inline-start = %+v", bq.Border.Start)
	}
	if bq.Border.Top != nil {
		t.Errorf("blockquote border-top = %+v, want nil", bq.Border.Top)
	}
	if bq.Background != nil {
		t.Errorf("blockquote background = %v, want nil", bq.Background)
	}
}

func TestMarginBoxes(t *testing.T) {
	css := `body { font-size: 10pt; color: #333; }
@page {
  margin: 20mm;
  @top-right { content: meta(title); font-size: 0.8em; }
  @bottom-center { content: "Page " counter(page) " of " counter(pages, upper-roman); color: #777; }
}`
	s := mustSheet(t, css)
	if s.Page.MarginTop != 56_693 {
		t.Errorf("margin-top = %d, want 56693", s.Page.MarginTop)
	}
	title := s.MarginBox(MarginTopRight, false)
	if title == nil || title.Line != 13 {
		t.Fatalf("top-right box = %+v, want line 13", title)
	}
	wantTitle := []ContentPart{{Kind: ContentMeta, Key: "title"}}
	if !slices.Equal(title.Content, wantTitle) {
		t.Errorf("top-right content = %+v, want %+v", title.Content, wantTitle)
	}
	titleStyle := s.MarginBoxStyle(title)
	if titleStyle.FontSize != 8_000 || titleStyle.Color != (RGB{0x33, 0x33, 0x33}) {
		t.Errorf("top-right style: size=%d color=%v", titleStyle.FontSize, titleStyle.Color)
	}
	footer := s.MarginBox(MarginBottomCenter, false)
	if footer == nil {
		t.Fatalf("bottom-center box is nil")
	}
	wantFooter := []ContentPart{
		{Kind: ContentText, Text: "Page "},
		{Kind: ContentPage},
		{Kind: ContentText, Text: " of "},
		{Kind: ContentPages, Style: CounterUpperRoman, HasStyle: true},
	}
	if !slices.Equal(footer.Content, wantFooter) {
		t.Errorf("bottom-center content = %+v, want %+v", footer.Content, wantFooter)
	}
	if s.MarginBoxStyle(footer).Color != (RGB{0x77, 0x77, 0x77}) {
		t.Errorf("footer color = %v, want #777", s.MarginBoxStyle(footer).Color)
	}
	if s.MarginBox(MarginTopLeft, false) != nil {
		t.Errorf("top-left box should be nil")
	}
}

func TestFirstPageAndReplacement(t *testing.T) {
	s := mustSheet(t, `@page { @top-left { content: "a"; } @top-right { content: "b"; } }
@page { @top-left { content: "c"; } }
@page :first { @top-right { content: none; } }`)
	check := func(pos MarginPosition, first bool, want []ContentPart) {
		t.Helper()
		box := s.MarginBox(pos, first)
		if box == nil {
			t.Fatalf("box(%v, %v) is nil", pos, first)
		}
		if !slices.Equal(box.Content, want) {
			t.Errorf("box(%v, %v) = %+v, want %+v", pos, first, box.Content, want)
		}
	}
	check(MarginTopLeft, false, []ContentPart{{Kind: ContentText, Text: "c"}})
	check(MarginTopLeft, true, []ContentPart{{Kind: ContentText, Text: "c"}})
	check(MarginTopRight, false, []ContentPart{{Kind: ContentText, Text: "b"}})
	check(MarginTopRight, true, nil)

	if !MarginTopLeft.IsTop() || MarginBottomRight.IsTop() {
		t.Errorf("MarginPosition.IsTop wrong")
	}
	if MarginTopLeft.Align() != AlignStart || MarginTopCenter.Align() != AlignCenter || MarginBottomRight.Align() != AlignEnd {
		t.Errorf("MarginPosition.Align wrong")
	}
}

func TestCounterStyles(t *testing.T) {
	if got := CounterDecimal.Format(12); got != "12" {
		t.Errorf("decimal(12) = %q", got)
	}
	roman := [][2]any{
		{uint64(0), "0"},
		{uint64(1), "i"},
		{uint64(4), "iv"},
		{uint64(9), "ix"},
		{uint64(14), "xiv"},
		{uint64(1994), "mcmxciv"},
		{uint64(4000), "4000"},
	}
	for _, tc := range roman {
		n := tc[0].(uint64)
		want := tc[1].(string)
		if got := CounterLowerRoman.Format(n); got != want {
			t.Errorf("LowerRoman.Format(%d) = %q, want %q", n, got, want)
		}
	}
	if got := CounterUpperRoman.Format(3999); got != "MMMCMXCIX" {
		t.Errorf("UpperRoman.Format(3999) = %q, want MMMCMXCIX", got)
	}
}

func TestRejectedSyntaxAndLineNumbers(t *testing.T) {
	cases := []struct {
		css  string
		line int
	}{
		{"p { colour: #000; }", 10},
		{"\n\np { margin-left: 1em; }", 12},
		{"p { text-align: left; }", 10},
		{"p { margin: 1pt 2pt 3pt 4pt; }", 10},
		{"p { margin: auto; }", 10},
		{"p { font-size: 12; }", 10},
		{"p { font-size: 1.23456pt; }", 10},
		{"p { color: red; }", 10},
		{"p { color: #000 !important; }", 10},
		{"p > em { color: #000; }", 10},
		{"p + em { color: #000; }", 10},
		{"p:first-child { color: #000; }", 10},
		{"p::before { color: #000; }", 10},
		{"p[lang] { color: #000; }", 10},
		{"p { color: #000;", 10},
		{"@media print { p { color: #000; } }", 10},
		{"@font-face { font-family: \"X\"; }", 10},
		{"p { @top-left { content: \"x\"; } }", 10},
		{"@page { @top-middle { content: \"x\"; } }", 10},
		{"@page { @top-left { color: #000; } }", 10},
		{"@page { @top-left { content: \"x\"; margin-top: 1pt; } }", 10},
		{"@page { @top-left { content: \"x\"; text-align: end; } }", 10},
		{"@page { @top-left { content: counter(chapter); } }", 10},
		{"@page { @top-left { content: counter(page, greek); } }", 10},
		{"@page { @top-left { content: \"a\"counter(page); } }", 10},
		{"@page { @top-left { content: \"a\\\\b\"; } }", 10},
		{"@page { @top-left { content: meta(); } }", 10},
		{"@page { @top-left { content: page; } }", 10},
		{"@page { @top-left { @top-right { content: \"x\"; } } }", 10},
		{"@page :first { size: A5; }", 10},
		{"@page :left { @top-left { content: \"x\"; } }", 10},
	}
	for _, tc := range cases {
		expectError(t, tc.css, "bad-style", tc.line)
	}
}

func TestRemainingPropertiesAndEnterAligned(t *testing.T) {
	css := `@page { size: A5; margin: 10mm 12mm 14mm; }
@page { size: legal; margin: 10pt 20pt 30pt 40pt; }
@page { size: 100mm 200mm; }
@page:first { @top-left { content: "First"; } }
@font-face { font-family: "Mono"; src: url(asset:mono); font-weight: 300; font-style: italic; }
p {
  font-weight: 500;
  font-style: italic;
  font-feature-settings: normal;
  line-height: 14pt;
  direction: rtl;
  text-align: justify;
  orphans: 3;
  widows: 4;
  list-style-type: decimal;
  background-color: #aabbcc;
  width: auto;
  height: auto;
  break-before: page;
  break-after: column;
  break-inside: avoid;
  column-gap: normal;
  margin-inline-start: auto;
  margin-inline-end: 5pt;
  padding-bottom: 3pt;
  border-bottom: 0.5pt solid #123456;
}`
	s := mustSheet(t, css)
	if s.Page.Width != 283_465 || s.Page.Height != 566_929 {
		t.Errorf("custom page size = (%d, %d), want (283465, 566929)", s.Page.Width, s.Page.Height)
	}
	if s.Page.MarginTop != 10_000 || s.Page.MarginRight != 20_000 ||
		s.Page.MarginBottom != 30_000 || s.Page.MarginLeft != 40_000 {
		t.Errorf("4-value page margins = %+v", s.Page)
	}
	if len(s.Fonts) != 1 || s.Fonts[0].Weight != 300 || !s.Fonts[0].Italic {
		t.Errorf("font face = %+v", s.Fonts)
	}
	if s.MarginBox(MarginTopLeft, true) == nil || s.MarginBox(MarginTopLeft, false) != nil {
		t.Errorf("@page:first without space failed")
	}

	c := NewCascade(s)
	c.Enter(el("body"))
	endAlign := AlignEnd
	p := c.EnterAligned(el("p"), &endAlign)
	if p.FontWeight != 500 || !p.Italic || len(p.Features) != 0 {
		t.Errorf("font fields = (%d, %v, %v)", p.FontWeight, p.Italic, p.Features)
	}
	if p.LineHeight.Kind != LineHeightLength || p.ResolvedLineHeight() != 14_000 {
		t.Errorf("line-height = %+v", p.LineHeight)
	}
	if p.Direction != DirectionRTL || p.TextAlign != AlignJustify {
		t.Errorf("dir/align = (%v, %v)", p.Direction, p.TextAlign)
	}
	if p.Orphans != 3 || p.Widows != 4 || p.ListStyle != ListDecimal {
		t.Errorf("orphans/widows/list = (%d, %d, %v)", p.Orphans, p.Widows, p.ListStyle)
	}
	if p.Background == nil || *p.Background != (RGB{0xaa, 0xbb, 0xcc}) {
		t.Errorf("background = %v", p.Background)
	}
	if p.Width.Kind != SizeAuto || p.Height.Kind != SizeAuto {
		t.Errorf("width/height = (%+v, %+v)", p.Width, p.Height)
	}
	if p.BreakBefore != BreakPage || p.BreakAfter != BreakColumn || !p.BreakInsideAvoid {
		t.Errorf("breaks = (%v, %v, %v)", p.BreakBefore, p.BreakAfter, p.BreakInsideAvoid)
	}
	if p.ColumnGap != nil || p.Margin.Start != nil || *p.Margin.End != 5_000 {
		t.Errorf("gap/margins = (%v, %v, %v)", p.ColumnGap, p.Margin.Start, p.Margin.End)
	}
	if p.Padding.Bottom != 3_000 || p.Border.Bottom == nil || p.Border.Bottom.Width != 500 {
		t.Errorf("padding/border bottom = (%d, %+v)", p.Padding.Bottom, p.Border.Bottom)
	}
	c.Leave()

	// Column alignment overrides inherited text-align when the cell rule does not set it.
	td := c.EnterAligned(el("td"), &endAlign)
	if td.TextAlign != AlignEnd {
		t.Errorf("td aligned = %v, want AlignEnd", td.TextAlign)
	}

	// Additional error branches.
	for _, bad := range []string{
		"/* unclosed comment",
		"p",
		"p { font-feature-settings: \"liga\" on extra; }",
		"p { font-feature-settings: \"liga\" abc; }",
		"p { font-feature-settings: \"ab\"; }",
		"p { font-weight: 450; }",
		"#a#b { color: #000; }",
		"@page { size: landscape; }",
		"@page { size: 1em 2em; }",
		"@page { margin: 1pt 2pt 3pt 4pt 5pt; }",
		"@page { unknown: 1; }",
		"@font-face { font-family: \"A\"; src: url(asset:a); unknown: 1; }",
		"@font-face { font-family: \"A\"; src: url(bad); }",
		"p { margin-top: -; }",
		"p { padding-top: -1pt; }",
		"p { border: 1pt dashed #000; }",
		"p { color: #12345; }",
		"p { color: #ggg; }",
		"p { text-indent: 5; }",
		"p { width: 10pt extra; }",
		"p { orphans: 0; }",
		"p { widows: -1; }",
	} {
		expectError(t, bad, "bad-style", 10)
	}
}

func TestMarginBoxContentRejectsControlCharacters(t *testing.T) {
	for _, ctrl := range []string{"\t", "\r", "\x00", "\x1f", "\x7f"} {
		css := "@page { @top-center { content: \"a" + ctrl + "b\"; } }"
		expectError(t, css, "bad-style", 10)
	}
}

func TestStyleSliceMutationIsolation(t *testing.T) {
	s := mustSheet(t, `body { font-family: "Plex", "Other"; font-feature-settings: "tnum", "liga" 0; }
@page { @top-center { content: "H"; font-family: "Head", "Alt"; font-feature-settings: "smcp"; } }`)
	wantFamily := []string{"Plex", "Other"}
	wantFeats := []Feature{
		{Tag: [4]byte{'t', 'n', 'u', 'm'}, Value: 1},
		{Tag: [4]byte{'l', 'i', 'g', 'a'}, Value: 0},
	}
	wantBoxFamily := []string{"Head", "Alt"}
	wantBoxFeats := []Feature{{Tag: [4]byte{'s', 'm', 'c', 'p'}, Value: 1}}

	mutate := func(st *Style) {
		st.FontFamily[0] = "MUTATED"
		st.FontFamily = append(st.FontFamily, "EXTRA")
		st.Features[0] = Feature{Tag: [4]byte{'x', 'x', 'x', 'x'}, Value: 99}
		st.Features = append(st.Features, Feature{Tag: [4]byte{'z', 'z', 'z', 'z'}, Value: 7})
	}

	c := NewCascade(s)
	entered := c.Enter(el("body"))
	mutate(&entered)

	child := c.Enter(el("p"))
	if !slices.Equal(child.FontFamily, wantFamily) {
		t.Errorf("child FontFamily after parent mutation = %v, want %v", child.FontFamily, wantFamily)
	}
	if !slices.Equal(child.Features, wantFeats) {
		t.Errorf("child Features after parent mutation = %v, want %v", child.Features, wantFeats)
	}
	mutate(&child)
	c.Leave()

	align := AlignEnd
	aligned := c.EnterAligned(el("td"), &align)
	if !slices.Equal(aligned.FontFamily, wantFamily) || !slices.Equal(aligned.Features, wantFeats) {
		t.Errorf("aligned slices corrupted: %v %v", aligned.FontFamily, aligned.Features)
	}
	mutate(&aligned)

	resolved := NewCascade(s).Resolve(nil, el("body"), nil)
	if !slices.Equal(resolved.FontFamily, wantFamily) || !slices.Equal(resolved.Features, wantFeats) {
		t.Errorf("resolved slices corrupted: %v %v", resolved.FontFamily, resolved.Features)
	}
	mutate(&resolved)

	again := NewCascade(s).Resolve(nil, el("body"), nil)
	if !slices.Equal(again.FontFamily, wantFamily) || !slices.Equal(again.Features, wantFeats) {
		t.Errorf("subsequent resolve slices corrupted: %v %v", again.FontFamily, again.Features)
	}

	box := s.MarginBox(MarginTopCenter, false)
	boxStyle := s.MarginBoxStyle(box)
	mutate(&boxStyle)
	boxAgain := s.MarginBoxStyle(box)
	if !slices.Equal(boxAgain.FontFamily, wantBoxFamily) || !slices.Equal(boxAgain.Features, wantBoxFeats) {
		t.Errorf("margin box slices corrupted: %v %v", boxAgain.FontFamily, boxAgain.Features)
	}
}

func BenchmarkCascade(b *testing.B) {
	walk := func(b *testing.B, s *Stylesheet) {
		c := NewCascade(s)
		body := el("body")
		h1 := el("h1")
		p := el("p")
		em := el("em")
		lead := Element{Name: "p", Classes: []string{"lead"}}
		div := el("blockquote")
		for b.Loop() {
			c.Enter(body)
			c.Enter(h1)
			c.Leave()
			c.Enter(p)
			c.Enter(em)
			c.Leave()
			c.Leave()
			c.Enter(div)
			c.Enter(lead)
			c.Leave()
			c.Leave()
			c.Leave()
		}
	}

	b.Run("Default", func(b *testing.B) {
		s, err := ParseStylesheet(nil)
		if err != nil {
			b.Fatal(err)
		}
		walk(b, s)
	})

	b.Run("WithFontSlices", func(b *testing.B) {
		s, err := ParseStylesheet(&parser.Raw{
			Line: 1,
			Text: `body { font-family: "Plex", "Fallback"; font-feature-settings: "tnum", "liga" 0; }
blockquote p.lead { color: #222; text-indent: 1em; }`,
		})
		if err != nil {
			b.Fatal(err)
		}
		walk(b, s)
	})
}
