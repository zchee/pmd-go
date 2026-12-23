package layout

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

func samplePMD(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "spec", "samples", name+".pmd"))
	if err != nil {
		t.Fatalf("read sample %s.pmd: %v", name, err)
	}
	return string(b)
}

// testDocument returns a document using article's fonts and base style (without
// its @page footer), the given body, extra style rules, and two embedded SVG
// images: `box` (40x20 px) and `wide` (1000x100 px).
func testDocument(t *testing.T, body, extraStyle string) string {
	t.Helper()
	article := samplePMD(t, "article")
	_, tail, ok := strings.Cut(article, "\n%PMD:style\n")
	if !ok {
		t.Fatal("article.pmd missing style section")
	}
	baseStyle, fonts, ok := strings.Cut(tail, "\n%PMD:asset ")
	if !ok {
		t.Fatal("article.pmd missing asset section")
	}
	var filtered []string
	for _, line := range strings.Split(baseStyle, "\n") {
		if !strings.HasPrefix(line, "@page") {
			filtered = append(filtered, line)
		}
	}
	images := "%PMD:asset box image/svg+xml utf8\n" +
		"<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"40\" height=\"20\"><rect width=\"40\" height=\"20\"/></svg>\n" +
		"%PMD:asset wide image/svg+xml utf8\n" +
		"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 1000 100\"><rect width=\"1000\" height=\"100\"/></svg>"
	return "%PMD-0.1\n%PMD:meta\ntitle: Test\n%PMD:body\n" + body +
		"\n%PMD:style\n" + strings.Join(filtered, "\n") + "\n" + extraStyle +
		"\n" + images + "\n%PMD:asset " + fonts
}

func tryLayout(t *testing.T, src string) (*Result, error) {
	t.Helper()
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse test document: %v", err)
	}
	return Compute(doc)
}

func lay(t *testing.T, body, extraStyle string) *Result {
	t.Helper()
	r, err := tryLayout(t, testDocument(t, body, extraStyle))
	if err != nil {
		t.Fatalf("Compute failed: %v", err)
	}
	return r
}

func codeOf(t *testing.T, body, extraStyle string) string {
	t.Helper()
	_, err := tryLayout(t, testDocument(t, body, extraStyle))
	if err == nil {
		t.Fatal("expected layout error, got nil")
	}
	pe, ok := err.(*parser.Error)
	if !ok {
		t.Fatalf("expected *parser.Error, got %T: %v", err, err)
	}
	return pe.Code
}

func allRuns(r *Result) []*TextRun {
	var out []*TextRun
	for _, pg := range r.Pages {
		for i := range pg {
			if pg[i].Kind == ItemText {
				out = append(out, &pg[i].Run)
			}
		}
	}
	return out
}

func findRun(t *testing.T, r *Result, text string) *TextRun {
	t.Helper()
	for _, run := range allRuns(r) {
		if run.Text == text {
			return run
		}
	}
	t.Fatalf("no run %q", text)
	return nil
}

func allTexts(r *Result) []string {
	runs := allRuns(r)
	out := make([]string, len(runs))
	for i, run := range runs {
		out[i] = run.Text
	}
	return out
}

func pageTexts(r *Result, idx int) []string {
	var out []string
	for _, it := range r.Pages[idx] {
		if it.Kind == ItemText {
			out = append(out, it.Run.Text)
		}
	}
	return out
}

type rectTuple struct {
	x, y, w, h Units
	color      parser.RGB
}

func allRects(r *Result) []rectTuple {
	var out []rectTuple
	for _, pg := range r.Pages {
		for _, it := range pg {
			if it.Kind == ItemRect {
				out = append(out, rectTuple{it.X, it.Y, it.Width, it.Height, it.Color})
			}
		}
	}
	return out
}

func allLinks(items []Item) []Item {
	var out []Item
	for _, it := range items {
		if it.Kind == ItemLink {
			out = append(out, it)
		}
	}
	return out
}

func allImages(r *Result) []Item {
	var out []Item
	for _, pg := range r.Pages {
		for _, it := range pg {
			if it.Kind == ItemImage {
				out = append(out, it)
			}
		}
	}
	return out
}

func allFields(r *Result) []Item {
	var out []Item
	for _, pg := range r.Pages {
		for _, it := range pg {
			if it.Kind == ItemField {
				out = append(out, it)
			}
		}
	}
	return out
}

type commentTuple struct {
	page       int
	x, y, w, h Units
	comment    int
}

func allComments(r *Result) []commentTuple {
	var out []commentTuple
	for p, pg := range r.Pages {
		for _, it := range pg {
			if it.Kind == ItemComment {
				out = append(out, commentTuple{p, it.X, it.Y, it.Width, it.Height, it.Comment})
			}
		}
	}
	return out
}

func filledDoc(t *testing.T, body, extraStyle, form string) *Result {
	t.Helper()
	src, ok := strings.CutSuffix(testDocument(t, body, extraStyle), "%PMD:end\n")
	if !ok {
		t.Fatal("test document missing end marker")
	}
	r, err := tryLayout(t, src+"%PMD:form\n"+form+"%PMD:end\n")
	if err != nil {
		t.Fatalf("filled form failed: %v", err)
	}
	return r
}

func commentedDoc(t *testing.T, body, extraStyle, comments string) (*Result, error) {
	t.Helper()
	src, ok := strings.CutSuffix(testDocument(t, body, extraStyle), "%PMD:end\n")
	if !ok {
		t.Fatal("test document missing end marker")
	}
	return tryLayout(t, src+"%PMD:comments\n"+comments+"\n%PMD:end\n")
}

func numbered(prefix string, from, to int) string {
	var parts []string
	for n := from; n <= to; n++ {
		parts = append(parts, fmt.Sprintf("%s%d", prefix, n))
	}
	return strings.Join(parts, "\n\n")
}

const (
	smallPageCSS = "@page { size: 200pt 200pt; margin: 20pt; }\nbody { line-height: 20pt; }\np, h1 { margin: 0; font-size: 10pt; }"
	numbersTable = "::: table\n:: column\n:: column {type=number decimals=2}\n:: column {type=number .plain}\n| Item | Net | Count |\n|--|--|--|\n| a | -1234567.50 | 12345 |\n| 1234.5 | 0.25 | 999 |\n:::"
	simpleTable  = "| Head | y |\n|:--|:--|\n| one | two |"
	columnsCSS   = "p, h2 { margin: 0; line-height: 15.225pt; }\ncols { column-count: 2; column-gap: 10pt; }"
	colStep      = Units(231_772)
)

// --- Internal pagination and columnWidth tests ---

func testRow(h Units, c cut) row {
	return row{margin: 10, height: h, cut: c}
}

func pageTuples(rows []row, sets []columnsInfo, height Units) [][3]int {
	sheets, _ := paginate(rows, sets, height)
	out := make([][3]int, len(sheets))
	for i, s := range sheets {
		ov := 0
		if s.overfull {
			ov = 1
		}
		out[i] = [3]int{s.start, s.end, ov}
	}
	return out
}

func TestPaginateBasicRules(t *testing.T) {
	rows := make([]row, 6)
	for i := range rows {
		rows[i] = testRow(100, cutAllowed)
	}
	got := pageTuples(rows, nil, 320)
	want := [][3]int{{0, 3, 0}, {3, 6, 0}}
	if !slices.Equal(got, want) {
		t.Fatalf("320: got %v, want %v", got, want)
	}
	got = pageTuples(rows, nil, 319)
	want = [][3]int{{0, 2, 0}, {2, 4, 0}, {4, 6, 0}}
	if !slices.Equal(got, want) {
		t.Fatalf("319: got %v, want %v", got, want)
	}

	// Forced cut.
	forced := []row{testRow(100, cutAllowed), testRow(100, cutPage), testRow(100, cutAllowed)}
	if got := pageTuples(forced, nil, 1000); !slices.Equal(got, [][3]int{{0, 1, 0}, {1, 3, 0}}) {
		t.Fatalf("forced: got %v", got)
	}

	// Forbidden cut moves back.
	forb := []row{testRow(100, cutAllowed), testRow(100, cutAllowed), testRow(100, cutForbidden), testRow(100, cutForbidden)}
	if got := pageTuples(forb, nil, 350); !slices.Equal(got, [][3]int{{0, 1, 0}, {1, 4, 0}}) {
		t.Fatalf("forbidden: got %v", got)
	}

	// Unbreakable overflow.
	over := []row{testRow(100, cutAllowed), testRow(100, cutForbidden), testRow(100, cutForbidden), testRow(100, cutAllowed)}
	if got := pageTuples(over, nil, 250); !slices.Equal(got, [][3]int{{0, 3, 1}, {3, 4, 0}}) {
		t.Fatalf("overflow: got %v", got)
	}
	if got := pageTuples([]row{testRow(500, cutAllowed)}, nil, 250); !slices.Equal(got, [][3]int{{0, 1, 1}}) {
		t.Fatalf("single overflow: got %v", got)
	}

	// Repeated header consumes room on continuation pages.
	rep := make([]row, 6)
	for i := range rep {
		rep[i] = row{height: 100, cut: cutAllowed, header: i == 0, hasRepeat: i > 0, repeatStart: 0, repeatEnd: 1}
	}
	rep[1].cut = cutForbidden
	if got := pageTuples(rep, nil, 300); !slices.Equal(got, [][3]int{{0, 3, 0}, {3, 5, 0}, {5, 6, 0}}) {
		t.Fatalf("repeated header: got %v", got)
	}
}

func TestPaginateColumns(t *testing.T) {
	inCols := func(rows []row, start, end int, balance bool) ([]row, []columnsInfo) {
		for i := start; i < end; i++ {
			rows[i].hasColumns = true
			rows[i].columns = 0
		}
		return rows, []columnsInfo{{count: 2, step: 1000, balance: balance, start: start, end: end}}
	}
	mkRows := func(n int) []row {
		out := make([]row, n)
		for i := range out {
			out[i] = testRow(100, cutAllowed)
		}
		return out
	}
	stripSummary := func(rows []row, sets []columnsInfo, h Units) [][]struct {
		s, e int
		x    Units
	} {
		sheets, _ := paginate(rows, sets, h)
		out := make([][]struct {
			s, e int
			x    Units
		}, len(sheets))
		for i, sh := range sheets {
			for _, st := range sh.strips {
				out[i] = append(out[i], struct {
					s, e int
					x    Units
				}{st.start, st.end, st.x})
			}
		}
		return out
	}

	rows, sets := inCols(mkRows(10), 0, 10, true)
	ss := stripSummary(rows, sets, 350)
	if len(ss) != 2 || len(ss[0]) != 2 || ss[0][0].s != 0 || ss[0][0].e != 3 || ss[0][1].s != 3 || ss[0][1].e != 6 ||
		ss[1][0].s != 6 || ss[1][0].e != 8 || ss[1][1].s != 8 || ss[1][1].e != 10 {
		t.Fatalf("balanced columns: %+v", ss)
	}

	rows, sets = inCols(mkRows(4), 0, 4, false)
	ss = stripSummary(rows, sets, 350)
	if len(ss) != 1 || ss[0][0].e != 3 || ss[0][1].s != 3 || ss[0][1].e != 4 {
		t.Fatalf("unbalanced columns: %+v", ss)
	}

	// Lead and trail outside columns.
	rows, sets = inCols(mkRows(4), 0, 4, true)
	rows[0].lead = 30
	sets[0].lead = 23
	rows[3].trail = 20
	sets[0].trail = 5
	sheets, spots := paginate(rows, sets, 1000)
	if spots[0].top != 0 || spots[0].content != 30 || spots[1].bottom != 240 {
		t.Fatalf("col 0 spots: %+v %+v", spots[0], spots[1])
	}
	if spots[2].top != 23 || spots[2].content != 23 || spots[3].bottom != 238 {
		t.Fatalf("col 1 spots: %+v %+v", spots[2], spots[3])
	}
	if sheets[0].strips[1].floor != 240 || sheets[0].strips[1].bottom != 255 {
		t.Fatalf("col 1 floor/bottom: %+v", sheets[0].strips[1])
	}
}

func TestColumnWidths(t *testing.T) {
	if w, ov := columnWidths([]Units{10, 20}, []Units{30, 60}, 100, false); ov || !slices.Equal(w, []Units{30, 60}) {
		t.Fatalf("auto fit: %v %v", w, ov)
	}
	if w, ov := columnWidths([]Units{10, 20}, []Units{30, 60}, 100, true); ov || !slices.Equal(w, []Units{34, 66}) {
		t.Fatalf("fill fit: %v %v", w, ov)
	}
	if w, ov := columnWidths([]Units{10, 20}, []Units{30, 80}, 70, true); ov || !slices.Equal(w, []Units{30, 40}) {
		t.Fatalf("settled: %v %v", w, ov)
	}
	if w, ov := columnWidths([]Units{10, 20}, []Units{40, 110}, 70, true); ov || !slices.Equal(w, []Units{20, 50}) {
		t.Fatalf("proportional: %v %v", w, ov)
	}
	if w, ov := columnWidths([]Units{20, 30, 25}, []Units{35, 600, 25}, 300, true); ov || !slices.Equal(w, []Units{35, 240, 25}) {
		t.Fatalf("short+long: %v %v", w, ov)
	}
	if w, ov := columnWidths([]Units{5, 5, 5}, []Units{6, 6, 6}, 16, false); ov || !slices.Equal(w, []Units{6, 5, 5}) {
		t.Fatalf("remainder: %v %v", w, ov)
	}
	if w, ov := columnWidths([]Units{10, 20}, []Units{30, 80}, 29, false); !ov || !slices.Equal(w, []Units{10, 20}) {
		t.Fatalf("overfull: %v %v", w, ov)
	}
}

// --- End-to-end layout tests ---

func TestLayoutIsRepeatable(t *testing.T) {
	src := samplePMD(t, "article")
	first, err := tryLayout(t, src)
	if err != nil {
		t.Fatal(err)
	}
	second, err := tryLayout(t, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", first.Warnings)
	}
	if len(first.Pages) != 4 {
		t.Fatalf("pages: got %d, want 4", len(first.Pages))
	}
	if first.Record() != second.Record() {
		t.Fatal("layout not repeatable")
	}
}

func TestEveryPageStaysInsideContentArea(t *testing.T) {
	r, err := tryLayout(t, samplePMD(t, "article"))
	if err != nil {
		t.Fatal(err)
	}
	page := r.Page
	bottom := page.Height - page.MarginBottom
	for _, run := range allRuns(r) {
		if run.X < page.MarginLeft {
			t.Fatalf("%q starts left of margin: %d < %d", run.Text, run.X, page.MarginLeft)
		}
		if run.Baseline <= page.MarginTop {
			t.Fatalf("%q above top margin: %d", run.Text, run.Baseline)
		}
		if run.Baseline >= bottom && run.Size != 9_000 {
			t.Fatalf("%q below bottom margin: %d >= %d", run.Text, run.Baseline, bottom)
		}
	}
}

func TestLigaturesAndFeatures(t *testing.T) {
	l := lay(t, "office `office`", "")
	runs := allRuns(l)
	if len(runs) != 2 || runs[0].Text != "office" || runs[1].Text != "office" {
		t.Fatalf("unexpected runs: %+v", runs)
	}
	if len(runs[0].Glyphs) >= 6 {
		t.Fatalf("expected ligature in prose, got %d glyphs", len(runs[0].Glyphs))
	}
	if len(runs[1].Glyphs) != 6 {
		t.Fatalf("expected no ligature in code, got %d glyphs", len(runs[1].Glyphs))
	}
	if runs[0].Face == runs[1].Face {
		t.Fatal("expected distinct faces for text and code")
	}

	noLiga := lay(t, "office", `p { font-feature-settings: "liga" 0; }`)
	if got := len(findRun(t, noLiga, "office").Glyphs); got != 6 {
		t.Fatalf("expected 6 glyphs with liga=0, got %d", got)
	}
}

func TestSpacesCollapseAndHardBreak(t *testing.T) {
	l := lay(t, "one   two\\\nthree", "")
	one, two, three := findRun(t, l, "one"), findRun(t, l, "two"), findRun(t, l, "three")
	if one.Baseline != two.Baseline || two.X <= one.X || three.X != one.X {
		t.Fatalf("bad positions: one=%v two=%v three=%v", one, two, three)
	}
	if d := three.Baseline - one.Baseline; d != 15_225 {
		t.Fatalf("baseline delta: got %d, want 15225", d)
	}
}

func TestAlignmentAndJustify(t *testing.T) {
	start := lay(t, "word", "")
	end := lay(t, "word", "p { text-align: end; }")
	center := lay(t, "word", "p { text-align: center; }")
	sx, ex, cx := findRun(t, start, "word").X, findRun(t, end, "word").X, findRun(t, center, "word").X
	free := ex - sx
	if sx != start.Page.MarginLeft || free <= 0 || cx != start.Page.MarginLeft+divEuclid(free, 2) {
		t.Fatalf("alignment: start=%d end=%d center=%d", sx, ex, cx)
	}

	words := strings.Repeat("wide words fill every line of this block to its end ", 6)
	plain := lay(t, words, "")
	just := lay(t, words, "p { text-align: justify; }")
	firstLineXs := func(r *Result) []Units {
		runs := allRuns(r)
		var xs []Units
		for _, run := range runs {
			if run.Baseline == runs[0].Baseline {
				xs = append(xs, run.X)
			}
		}
		return xs
	}
	a, b := firstLineXs(plain), firstLineXs(just)
	if len(a) != len(b) || a[0] != b[0] {
		t.Fatalf("justify line mismatch: %v vs %v", a, b)
	}
	for i := 1; i < len(a); i++ {
		if b[i] <= a[i] {
			t.Fatalf("word %d not stretched: plain=%d just=%d", i, a[i], b[i])
		}
	}
	pa, ja := allRuns(plain), allRuns(just)
	if pa[len(pa)-1].X != ja[len(ja)-1].X {
		t.Fatal("last line should not be stretched")
	}
}

func TestSoftHyphenAndOverfullWarning(t *testing.T) {
	unbroken := lay(t, "extra\u00adordinary", "")
	if got := allTexts(unbroken); !slices.Equal(got, []string{"extra", "ordinary"}) {
		t.Fatalf("unbroken: %v", got)
	}
	broken := lay(t, "extra\u00adordinary", "p { width: 60pt; }")
	if got := allTexts(broken); !slices.Equal(got, []string{"extra", "-", "ordinary"}) {
		t.Fatalf("broken: %v", got)
	}
	if len(broken.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", broken.Warnings)
	}
	over := lay(t, "incomprehensibilities", "p { width: 40pt; }")
	if len(over.Warnings) != 1 || over.Warnings[0].Code != "overfull-line" {
		t.Fatalf("expected overfull-line warning, got %v", over.Warnings)
	}
}

func TestCodeTabsAndPaginationRules(t *testing.T) {
	code := lay(t, "```\na\n    b\n\tc\n```", "")
	a, b, c := findRun(t, code, "a"), findRun(t, code, "b"), findRun(t, code, "c")
	if b.Baseline <= a.Baseline || c.Baseline <= b.Baseline || c.X-a.X != 2*(b.X-a.X) {
		t.Fatalf("bad code tab stops: a=%v b=%v c=%v", a.X, b.X, c.X)
	}

	pb := lay(t, "one\n\n:: page-break\n\ntwo", "")
	if len(pb.Pages) != 2 || findRun(t, pb, "one").Baseline != findRun(t, pb, "two").Baseline {
		t.Fatalf("page break failed: pages=%d", len(pb.Pages))
	}

	filler := strings.Repeat("x\\\n", 43) + "x"
	hd := lay(t, filler+"\n\n## Heading\n\nbody", "p, h2 { margin: 0; line-height: 15.225pt; }")
	if len(hd.Pages) != 2 || findRun(t, hd, "Heading").Baseline >= allRuns(hd)[0].Baseline+15_225 {
		t.Fatalf("heading should move to page 2")
	}

	widow := lay(t, filler+"\n\na\\\nb\\\nc", "p { margin: 0; line-height: 15.225pt; }")
	if len(widow.Pages) != 2 || findRun(t, widow, "a").Baseline != allRuns(widow)[0].Baseline {
		t.Fatalf("orphans/widows should move paragraph to page 2")
	}
	allow := lay(t, filler+"\n\na\\\nb\\\nc", "p { margin: 0; line-height: 15.225pt; orphans: 1; widows: 1; }")
	if findRun(t, allow, "b").Baseline != allRuns(allow)[0].Baseline {
		t.Fatalf("orphans=1 widows=1 should keep line a on page 1")
	}
}

func TestSplitBoxBackground(t *testing.T) {
	body := "::: note\n" + strings.Repeat("line\\\n", 59) + "line\n:::"
	l := lay(t, body, "")
	if len(l.Pages) != 2 {
		t.Fatalf("expected 2 pages, got %d", len(l.Pages))
	}
	findBG := func(idx int) (Units, Units) {
		for _, it := range l.Pages[idx] {
			if it.Kind == ItemRect && it.Color == (parser.RGB{0xee, 0xf5, 0xf2}) {
				return it.Y, it.Height
			}
		}
		t.Fatalf("page %d missing note background", idx)
		return 0, 0
	}
	y0, h0 := findBG(0)
	y1, _ := findBG(1)
	if y0 != l.Page.MarginTop || y0+h0 > l.Page.Height-l.Page.MarginBottom || y1 != l.Page.MarginTop {
		t.Fatalf("bad split box: p0=(%d,%d) p1=(%d)", y0, h0, y1)
	}
}

func TestErrorsAndLineNumbers(t *testing.T) {
	for _, tc := range []struct{ body, style, code string }{
		{"text", "p { direction: rtl; }", "not-implemented"},
		{"שלום", "", "not-implemented"},
		{"مرحبا", "", "unsupported-script"},
		{"漢字", "", "missing-glyph"},
		{"***bold italic***", "", "no-font"},
		{"text", `p { font-family: "Helvetica"; }`, "no-font"},
		{"text", `@font-face { font-family: "X"; src: url(asset:nope); font-weight: 400; font-style: normal; }`, "unknown-asset"},
		{"text", "p { colour: red; }", "bad-style"},
		{"![x](asset:nope)", "", "unknown-asset"},
		{"![x](https://example.com/x.png)", "", "external-image"},
		{"![x](asset:serif-regular)", "", "bad-image"},
		{"a :em[b]", "", "reserved-name"},
		{"::: tr\na\n:::", "", "reserved-name"},
		{":: caption", "", "reserved-name"},
		{"a :table[b]", "", "reserved-name"},
		{"::: table\na\n:::", "", "bad-table"},
		{":field{.wide}", "", "bad-field"},
		{":check[x]{name=a}", "", "bad-field"},
		{":choice{name=a}", "", "bad-field"},
		{"a :page{of=nowhere}", "", "unknown-id"},
		{"a :page[b]{of=a}\n\n# A {#a}", "", "bad-directive"},
		{"a :page{to=a}\n\n# A {#a}", "", "bad-directive"},
		{"x", `@page { @top-left { content: meta(subtitle); } }`, "unknown-meta"},
		{"x", `@page { @top-left { content: "漢"; } }`, "missing-glyph"},
	} {
		if got := codeOf(t, tc.body, tc.style); got != tc.code {
			t.Errorf("codeOf(%q, %q) = %q, want %q", tc.body, tc.style, got, tc.code)
		}
	}

	lineOf := func(src, target string) int {
		for i, line := range strings.Split(src, "\n") {
			if line == target {
				return i + 1
			}
		}
		t.Fatalf("line %q not found", target)
		return 0
	}
	src := testDocument(t, "fine\n\nnot 漢 fine", "")
	_, err := tryLayout(t, src)
	pe := err.(*parser.Error)
	if pe.Line != lineOf(src, "not 漢 fine") || pe.Code != "missing-glyph" {
		t.Fatalf("unexpected error: %v", pe)
	}
	src = testDocument(t, "| a |\n|:--|\n| b |\n| 漢 |", "")
	_, err = tryLayout(t, src)
	pe = err.(*parser.Error)
	if pe.Line != lineOf(src, "| 漢 |") || pe.Code != "missing-glyph" {
		t.Fatalf("unexpected table error: %v", pe)
	}
}

func TestHeadingsLinksAndStrike(t *testing.T) {
	hd := lay(t, "# One {#one}\n\nText.\n\n::: note\n## Two\n:::\n\nMore text.\n\n- ### Three", "")
	var nums []int
	for _, it := range hd.Pages[0] {
		if it.Kind == ItemHeading {
			nums = append(nums, it.Heading)
		}
	}
	if !slices.Equal(nums, []int{0, 1, 2}) {
		t.Fatalf("headings: %v", nums)
	}

	body := "# Top {#top}\n\nSee [the *whole* site](https://example.org/a) and page :page{of=top}."
	lnk := lay(t, body, "")
	found := allLinks(lnk.Pages[0])
	if len(found) != 2 || found[0].Target != "https://example.org/a" || found[1].Target != "#top" {
		t.Fatalf("links: %+v", found)
	}
	if len(allRects(lay(t, "was twenty euros, now ten", ""))) != 0 {
		t.Fatal("unexpected rect in plain text")
	}
	struck := lay(t, "was ~~twenty euros~~, now ten", "")
	if len(allRects(struck)) != 3 {
		t.Fatalf("expected 3 strikeout rects, got %d", len(allRects(struck)))
	}
}

func TestPartsAndLanguages(t *testing.T) {
	body := "# Title\n\nSome *words*\nhere.\n\n- - inner\n- second\n\n| A | B |\n|:--|:--|\n| c | d |\n\n```\ncode\n```"
	l := lay(t, body, `@page { @bottom-center { content: "foot"; } }`)
	type partWord struct {
		p Part
		w string
	}
	var got []partWord
	cur := Part{Kind: PartNone}
	for _, it := range l.Pages[0] {
		switch it.Kind {
		case ItemPart:
			cur = it.Part
		case ItemText:
			got = append(got, partWord{cur, it.Run.Text})
		}
	}
	bullet := "\u2022"
	want := []partWord{
		{Part{Kind: PartText, Line: 1}, "Title"},
		{Part{Kind: PartText, Line: 3}, "Some"},
		{Part{Kind: PartText, Line: 3}, "words"},
		{Part{Kind: PartText, Line: 3}, "here."},
		{Part{Kind: PartMarker, Line: 6}, bullet},
		{Part{Kind: PartMarker, Line: 6}, bullet},
		{Part{Kind: PartText, Line: 6}, "inner"},
		{Part{Kind: PartMarker, Line: 7}, bullet},
		{Part{Kind: PartText, Line: 7}, "second"},
		{Part{Kind: PartCell, Line: 9, Cell: 0}, "A"},
		{Part{Kind: PartCell, Line: 9, Cell: 1}, "B"},
		{Part{Kind: PartCell, Line: 11, Cell: 0}, "c"},
		{Part{Kind: PartCell, Line: 11, Cell: 1}, "d"},
		{Part{Kind: PartText, Line: 13}, "code"},
		{Part{Kind: PartNone}, "foot"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("parts mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	langBody := "Said :span[bonjour à tous]{lang=fr} and :span[*ciao*]{lang=it}, then left.\n\n:span[Fin]{lang=fr}\n\nNext :span[x]{lang=q}."
	ll := lay(t, langBody, "")
	var stated []string
	for _, line := range strings.Split(ll.Record(), "\n") {
		if strings.HasPrefix(line, "lang") {
			stated = append(stated, line)
		}
	}
	if !slices.Equal(stated, []string{"lang fr", "lang", "lang it", "lang", "lang fr", "lang"}) {
		t.Fatalf("lang records: %v", stated)
	}
}

func TestListsAndTaskBoxes(t *testing.T) {
	ord := lay(t, "9. nine\n10. ten\n    - inner\n11. eleven", "")
	if got := allTexts(ord); !slices.Equal(got, []string{"9.", "nine", "10.", "ten", "\u2022", "inner", "11.", "eleven"}) {
		t.Fatalf("ordered list: %v", got)
	}
	none := lay(t, "1. one", "ol { list-style-type: none; }")
	if got := allTexts(none); !slices.Equal(got, []string{"one"}) {
		t.Fatalf("list-style none: %v", got)
	}
	task := lay(t, "- [ ] open\n- [x] done\n- plain\n\n1. [x] first\n2. second", "")
	if got := allTexts(task); !slices.Equal(got, []string{"open", "done", "\u2022", "plain", "first", "2.", "second"}) {
		t.Fatalf("task list texts: %v", got)
	}
	rects := allRects(task)
	if len(rects) != 3*4+2 {
		t.Fatalf("task box rects: got %d, want %d", len(rects), 3*4+2)
	}
}

func TestTablesSpansNumbersAndCaptions(t *testing.T) {
	// Number formatting.
	style := `table { number-decimal: ","; number-group: "."; number-minus: "- "; } .plain { number-group: none; }`
	num := lay(t, numbersTable, style)
	texts := allTexts(num)
	for _, want := range []string{"- 1.234.567,50", "0,25", "12345", "999", "1234.5"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("missing formatted number %q in %v", want, texts)
		}
	}

	// Quote in formatted number marks whole number.
	r, err := commentedDoc(t, numbersTable, `table { number-group: ","; }`, `:: comment {at=5 quote="4567" by=A}`)
	if err != nil {
		t.Fatalf("quote in number failed: %v", err)
	}
	if cs := allComments(r); len(cs) != 1 || cs[0].x != findRun(t, r, "-1,234,567.50").X {
		t.Fatalf("bad number quote comment: %+v", cs)
	}
	if _, err := commentedDoc(t, numbersTable, `table { number-group: ","; }`, `:: comment {at=5 quote="1,234" by=A}`); err == nil || err.(*parser.Error).Code != "bad-comment" {
		t.Fatalf("expected bad-comment for formatted-only quote, got %v", err)
	}

	// Row/col spans and header repetition.
	var pairs strings.Builder
	for i := range 40 {
		fmt.Fprintf(&pairs, "| pair%d | a%d |\n| ^ | b%d |\n", i, i, i)
	}
	spanned := lay(t, "::: table\n| Head | y |\n|--|--|\n"+pairs.String()+":::", "")
	if len(spanned.Pages) < 2 {
		t.Fatal("expected multi-page spanned table")
	}
	for p := range spanned.Pages {
		pt := pageTexts(spanned, p)
		cnt := func(prefix string) int {
			n := 0
			for _, s := range pt {
				if strings.HasPrefix(s, prefix) {
					n++
				}
			}
			return n
		}
		if cnt("a") != cnt("b") || cnt("a") != cnt("pair") || cnt("Head") != 1 {
			t.Fatalf("bad rowspan cut on page %d: a=%d b=%d pair=%d Head=%d", p, cnt("a"), cnt("b"), cnt("pair"), cnt("Head"))
		}
	}

	// Captions stay with table.
	filler := strings.Repeat("line\\\n", 6) + "line"
	capStyle := smallPageCSS + "\ntd, th { padding: 0; } table, caption { margin: 0; }"
	above := lay(t, filler+"\n\n::: table\nCaption\n\n| a |\n|--|\n| b |\n:::", capStyle)
	if !slices.Equal(pageTexts(above, 1), []string{"Caption", "a", "b"}) {
		t.Fatalf("caption above split: %v", pageTexts(above, 1))
	}
}

func TestImagesAndMarginBoxes(t *testing.T) {
	img := lay(t, "![box](asset:box)", "")
	imgs := allImages(img)
	if len(imgs) != 1 || imgs[0].Width != 30_000 || imgs[0].Height != 15_000 {
		t.Fatalf("box image: %+v", imgs)
	}
	wide := lay(t, "![wide](asset:wide)", "")
	content := wide.Page.Width - wide.Page.MarginLeft - wide.Page.MarginRight
	if imgs := allImages(wide); imgs[0].Width != content || imgs[0].Height != 45_354 {
		t.Fatalf("wide image: %+v", imgs[0])
	}

	mb := lay(t, "one\n\n:: page-break\n\ntwo", `@page { @bottom-center { content: counter(page) " / " counter(pages); } }`)
	if !slices.Equal(pageTexts(mb, 0), []string{"one", "1 /", "2"}) || !slices.Equal(pageTexts(mb, 1), []string{"two", "2 /", "2"}) {
		t.Fatalf("margin boxes: p0=%v p1=%v", pageTexts(mb, 0), pageTexts(mb, 1))
	}

	first := lay(t, "one\n\n:: page-break\n\ntwo", `@page { @top-left { content: "running"; } @bottom-left { content: "foot"; } } @page :first { @top-left { content: none; } }`)
	if !slices.Equal(pageTexts(first, 0), []string{"one", "foot"}) || !slices.Equal(pageTexts(first, 1), []string{"two", "running", "foot"}) {
		t.Fatalf("first page margin box: p0=%v p1=%v", pageTexts(first, 0), pageTexts(first, 1))
	}
}

func TestPageLabelsAndReferenceConvergence(t *testing.T) {
	filler := strings.Repeat("x\n\n", 6)
	body := "::: narrow\na :page{of=t}\n:::\n\n" + filler + "# T {#t}"
	convStyle := smallPageCSS + "\nbody { page-label: decimal 100; }\nnarrow { width: 20pt; }"
	l := lay(t, body, convStyle)
	if !slices.Equal(l.Labels, []string{"100", "101"}) {
		t.Fatalf("labels: %v", l.Labels)
	}
	if pt := pageTexts(l, 0); !slices.Equal(pt[:2], []string{"a", "101"}) {
		t.Fatalf("ref text: %v", pt)
	}

	unstableStyle := smallPageCSS + "\nbody { page-label: lower-roman 8; }\nnarrow { width: 20pt; }"
	if got := codeOf(t, body, unstableStyle); got != "unstable-reference" {
		t.Fatalf("expected unstable-reference, got %q", got)
	}
}

func TestFormsAndFields(t *testing.T) {
	body := "Name: :field{name=who} and :check{name=ok} yes\n\n:choice{name=size value=s} S :choice{name=size value=l} L\n\nafter"
	blank := lay(t, body, "")
	done := filledDoc(t, body, "", "who: Ada Lovelace\nok: yes\nsize: l\n")
	if len(done.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", done.Warnings)
	}
	if len(allFields(blank)) != len(allFields(done)) {
		t.Fatal("filling moved fields")
	}
	if len(allRects(done)) != len(allRects(blank))+2 {
		t.Fatalf("expected 2 check squares, got %d vs %d", len(allRects(done)), len(allRects(blank)))
	}
	over := filledDoc(t, "a\n\n:field{name=a}", "field { width: 20pt; }", "a: a long value for a short field\n")
	if len(over.Warnings) != 1 || over.Warnings[0].Code != "overfull-field" {
		t.Fatalf("expected overfull-field warning, got %v", over.Warnings)
	}
}

func TestInlineBackgroundsAndComments(t *testing.T) {
	bg := lay(t, "a :mark[b c *d*] e", "")
	rects := allRects(bg)
	if len(rects) != 1 || rects[0].color != (parser.RGB{0xff, 0xe9, 0x8a}) {
		t.Fatalf("unexpected mark background: %+v", rects)
	}

	c, err := commentedDoc(t, "Some plain text here.", "", `:: comment {at=1 quote="plain text" by=A}`)
	if err != nil {
		t.Fatal(err)
	}
	cs := allComments(c)
	if len(cs) != 1 || cs[0].x != findRun(t, c, "plain").X {
		t.Fatalf("bad comment highlight: %+v", cs)
	}

	if _, err := commentedDoc(t, "text\n\n```\ncode\n```", "", ":: comment {at=3 quote=code by=A}"); err == nil || err.(*parser.Error).Code != "bad-comment" {
		t.Fatalf("expected bad-comment, got %v", err)
	}
}

func TestMultiColumnLayout(t *testing.T) {
	body := "::: cols\n" + numbered("p", 1, 100) + "\n:::"
	l := lay(t, body, columnsCSS)
	left := l.Page.MarginLeft
	if findRun(t, l, "p1").X != left || findRun(t, l, "p45").X != left || findRun(t, l, "p46").X != left+colStep {
		t.Fatal("bad column flow")
	}
	if len(l.Pages) != 2 {
		t.Fatalf("pages: got %d, want 2", len(l.Pages))
	}
	if got := codeOf(t, "::: cols\ntext\n:::", columnsCSS+"\ncols p { column-count: 2; }"); got != "nested-columns" {
		t.Fatalf("expected nested-columns, got %q", got)
	}

	// Column-span: all balances columns before it.
	spanBody := "before\n\n::: cols\n" + numbered("p", 1, 6) + "\n\n## Across {.wide}\n\n" + numbered("q", 1, 5) + "\n:::\n\nafter"
	spanStyle := columnsCSS + "\nh2.wide { column-span: all; text-align: center; }"
	sp := lay(t, spanBody, spanStyle)
	if findRun(t, sp, "p4").X != left+colStep || findRun(t, sp, "q4").X != left+colStep {
		t.Fatal("expected balanced columns above and below column-span: all")
	}
}

func TestStaleLayoutConfirmAndRecordFormat(t *testing.T) {
	src := testDocument(t, "One line of text.\n\nAnother.", "")
	laid, err := tryLayout(t, src)
	if err != nil {
		t.Fatal(err)
	}
	record := laid.Record()
	recorded, err := parser.WithLayout(src, new(record))
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(recorded, "\nAnother.\n", "\nAnother one.\n", 1)
	doc, err := parser.Parse(changed)
	if err != nil {
		t.Fatal(err)
	}
	relaid, err := Compute(doc)
	if err != nil {
		t.Fatal(err)
	}
	err = relaid.Confirm(doc.Layout)
	if err == nil || err.(*parser.Error).Code != "stale-layout" {
		t.Fatalf("expected stale-layout, got %v", err)
	}

	// No layout section returns no-layout.
	plainDoc, _ := parser.Parse(src)
	if _, err := Paint(plainDoc); err == nil || err.(*parser.Error).Code != "no-layout" {
		t.Fatalf("expected no-layout, got %v", err)
	}

	// Escaped spaces and code features in record.
	numRec := lay(t, numbersTable, `table { number-group: " "; }`).Record()
	if !strings.Contains(numRec, ` -1\s234\s567.50`) {
		t.Fatalf("missing escaped space in record")
	}
	codeRec := lay(t, "office `office`", "").Record()
	if !strings.Contains(codeRec, " liga=0 clig=0 calt=0") {
		t.Fatalf("missing code features in record:\n%s", codeRec)
	}
}

func TestBalancedColumnsNegativeMarginTerminates(t *testing.T) {
	// A cutForbidden cluster whose final reach is pulled back by a negative
	// margin must still advance using its peak overshoot (or bail out) instead
	// of looping forever.
	rows := []row{
		{height: 100, cut: cutAllowed, hasColumns: true, columns: 0},
		{margin: 10, height: 120, cut: cutAllowed, hasColumns: true, columns: 0},
		{margin: -180, height: 20, cut: cutForbidden, hasColumns: true, columns: 0},
		{height: 100, cut: cutAllowed, hasColumns: true, columns: 0},
	}
	sets := []columnsInfo{{count: 2, step: 1000, balance: true, start: 0, end: len(rows)}}

	col := fillColumn(rows, sets, 0, len(rows), 100)
	if !col.hasMore || col.more <= 100 {
		t.Fatalf("fillColumn peak more = %d (hasMore=%v), want > 100", col.more, col.hasMore)
	}

	// Ensure balancedColumns terminates cleanly.
	_, _ = balancedColumns(rows, sets, 0, len(rows), 2, 1000)

	// Same scenario end-to-end with negative margin-top across break-after: avoid.
	body := "::: cols\n" +
		"one\n\n" +
		"## Keep\n\n" +
		"two\n\n" +
		"three\n\n" +
		"four\n" +
		":::"
	css := "p, h2 { margin: 0; line-height: 20pt; }\n" +
		"h2 { break-after: avoid; }\n" +
		"cols { column-count: 2; column-gap: 10pt; }\n" +
		"cols p { margin-top: -15pt; }"
	r := lay(t, body, css)
	if len(r.Pages) == 0 {
		t.Fatal("expected at least one page")
	}
}

func TestColumnGapOverflow(t *testing.T) {
	gap := Units(math.MaxInt64/2 + 100)
	st := style.Style{
		ColumnCount: 3,
		ColumnGap:   &gap,
	}
	var gotWidth Units
	var fl flow
	err := fl.boxed(1, &st, area{x: 0, width: 500_000}, func(inner area) error {
		gotWidth = inner.width
		return nil
	})
	if err != nil {
		t.Fatalf("boxed returned unexpected error: %v", err)
	}
	if gotWidth != 0 {
		t.Fatalf("column width on overflow = %d, want 0", gotWidth)
	}
}

func TestTableDirectionRTL(t *testing.T) {
	tbl := "| A | B |\n|:--|:--|\n| one | two |"

	if got := codeOf(t, tbl, "td { direction: rtl; }"); got != "not-implemented" {
		t.Fatalf("td direction: rtl = %q, want not-implemented", got)
	}
	if got := codeOf(t, tbl, "th { direction: rtl; }"); got != "not-implemented" {
		t.Fatalf("th direction: rtl = %q, want not-implemented", got)
	}
	if got := codeOf(t, tbl, "tr { direction: rtl; } td { direction: rtl; }"); got != "not-implemented" {
		t.Fatalf("tr+td direction: rtl = %q, want not-implemented", got)
	}
	if got := codeOf(t, "::: table\n| A |\n|--|\n| one | {.rtl}\n:::", "tr.rtl td { direction: rtl; }"); got != "not-implemented" {
		t.Fatalf("tr.rtl td direction: rtl = %q, want not-implemented", got)
	}

	// tr { direction: rtl } alone must be ignored while cell styles still apply.
	plainRes := lay(t, tbl, "")
	res := lay(t, tbl, "tr { direction: rtl; } td { font-weight: 700; }")
	if len(res.Pages) != 1 {
		t.Fatalf("expected 1 page, got %d", len(res.Pages))
	}
	if findRun(t, res, "one").Face == findRun(t, plainRes, "one").Face {
		t.Fatal("expected td font-weight: 700 to apply even with tr { direction: rtl }")
	}
}

func TestConfirmNilAndPaintMismatchedPageSizes(t *testing.T) {
	src := testDocument(t, "one\n\n:: page-break\n\ntwo", "")
	laid, err := tryLayout(t, src)
	if err != nil {
		t.Fatal(err)
	}
	err = laid.Confirm(nil)
	pe, ok := err.(*parser.Error)
	if !ok || pe.Code != "no-layout" || pe.Line != 1 {
		t.Fatalf("Confirm(nil) = %v, want no-layout at line 1", err)
	}

	record := laid.Record()
	lines := strings.Split(record, "\n")
	changed := false
	pageSeen := 0
	for i, line := range lines {
		if strings.HasPrefix(line, "page ") {
			pageSeen++
			if pageSeen == 2 {
				lines[i] = "page 500000 700000 2"
				changed = true
				break
			}
		}
	}
	if !changed {
		t.Fatalf("expected 2 pages in recorded layout:\n%s", record)
	}
	withRec, err := parser.WithLayout(src, new(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parser.Parse(withRec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Paint(doc); err == nil || err.(*parser.Error).Code != "bad-layout" {
		t.Fatalf("Paint mismatched page sizes = %v, want bad-layout", err)
	}
}

func TestMultiColumnRepeatedTableHeaderPartNone(t *testing.T) {
	var body strings.Builder
	body.WriteString("::: cols\n| ColHead |\n|--|\n")
	for i := range 60 {
		fmt.Fprintf(&body, "| r%d |\n", i)
	}
	body.WriteString(":::")
	l := lay(t, body.String(), columnsCSS+"\ntd, th { padding: 2pt; }")
	if len(l.Pages) == 0 {
		t.Fatal("expected pages")
	}

	// Find repeated ColHead items on page 1 (first in col 1, second in col 2).
	var headIndices []int
	var lastPart Part
	var headParts []Part
	for i, it := range l.Pages[0] {
		switch it.Kind {
		case ItemPart:
			lastPart = it.Part
		case ItemText:
			if it.Run.Text == "ColHead" {
				headIndices = append(headIndices, i)
				headParts = append(headParts, lastPart)
			}
		}
	}
	if len(headIndices) != 2 {
		t.Fatalf("expected 2 ColHead occurrences on page 1, got %d", len(headIndices))
	}
	if headParts[0].Kind != PartCell {
		t.Fatalf("column 1 ColHead part = %+v, want PartCell", headParts[0])
	}
	if headParts[1].Kind != PartNone {
		t.Fatalf("column 2 repeated ColHead part = %+v, want PartNone", headParts[1])
	}
	// Verify canonical record emits "block 0" before column 2's repeated header.
	rec := l.Record()
	if !strings.Contains(rec, "block 0\n") {
		t.Fatalf("expected block 0 before repeated header in column 2:\n%s", rec)
	}
}

func BenchmarkComputeArticle(b *testing.B) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "spec", "samples", "article.pmd"))
	if err != nil {
		b.Fatal(err)
	}
	doc, err := parser.Parse(string(raw))
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := Compute(doc); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkComputeInvoice(b *testing.B) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "spec", "samples", "invoice.pmd"))
	if err != nil {
		b.Fatal(err)
	}
	doc, err := parser.Parse(string(raw))
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := Compute(doc); err != nil {
			b.Fatal(err)
		}
	}
}

func TestItemSize(t *testing.T) {
	if got := unsafe.Sizeof(Item{}); got > 248 {
		t.Fatalf("unsafe.Sizeof(Item{}) = %d, want <= 248", got)
	}
}
