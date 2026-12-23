package compile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func readSamplePMD(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "spec", "samples", name))
	if err != nil {
		t.Fatalf("read sample %s: %v", name, err)
	}
	return string(data)
}

func parseBodyBare(t *testing.T, text string) []parser.Block {
	t.Helper()
	file := "%PMD-0.1\n%PMD:meta\ntitle: -\n%PMD:body\n" + text + "\n%PMD:end\n"
	doc, err := parser.Parse(file)
	if err != nil {
		t.Fatalf("parser.Parse failed for %q: %v", text, err)
	}
	return Bare(doc.Body)
}

func tInline(s string) parser.Inline {
	return parser.Inline{Kind: parser.InlineText, Text: s}
}

func pBlock(content ...parser.Inline) parser.Block {
	return parser.Block{Kind: parser.BlockParagraph, Content: content}
}

func mustWrite(t *testing.T, blocks ...parser.Block) string {
	t.Helper()
	s, err := WriteBody(blocks)
	if err != nil {
		if uw, ok := errors.AsType[*Unwritable](err); ok {
			t.Fatalf("WriteBody failed at line %d: %s", uw.Line, uw.Reason)
		}
		t.Fatalf("WriteBody failed: %v", err)
	}
	return s
}

func mustWritePara(t *testing.T, content ...parser.Inline) string {
	t.Helper()
	return mustWrite(t, pBlock(content...))
}

func TestEverySampleRoundTrips(t *testing.T) {
	for _, name := range []string{"minimal", "article", "report", "invoice", "form"} {
		file := readSamplePMD(t, name+".pmd")
		doc, perr := parser.Parse(file)
		if perr != nil {
			t.Fatalf("%s: parser.Parse: %v", name, perr)
		}
		text, err := WriteBody(doc.Body)
		if err != nil {
			if uw, ok := errors.AsType[*Unwritable](err); ok {
				t.Fatalf("%s: WriteBody: line %d: %s", name, uw.Line, uw.Reason)
			}
			t.Fatalf("%s: WriteBody: %v", name, err)
		}
		got := parseBodyBare(t, text)
		want := Bare(doc.Body)
		if !blocksEqual(got, want) {
			t.Errorf("%s: round-trip mismatch\nwritten:\n%s", name, text)
		}
		tidied := Bare(Tidy(cloneBlocks(doc.Body)))
		if !blocksEqual(tidied, want) {
			t.Errorf("%s: Tidy modified sample body", name)
		}
	}
}

func TestTextEscaping(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2 * 3 * 4", `2 \* 3 \* 4`},
		{`a ` + "`b`" + ` c\d`, "a \\`b\\` c\\\\d"},
		{"see [1] and [2](x)", `see [1] and [2\](x)`},
		{"at 10:30, :note[x] and :b{c=d}", `at 10:30, \:note[x] and \:b{c=d}`},
		{"snake_case_name and a_b", "snake_case_name and a_b"},
		{"&copy; &#169; &#xA9; & AT&T &a b; &;", `\&copy; \&#169; \&#xA9; & AT&T &a b; &;`},
		{"a _b_ c", `a \_b\_ c`},
		{"a_ and (_b)", `a\_ and (\_b)`},
		{"_a", `\_a`},
		{"a __ b_", `a __ b\_`},
	}
	for _, tc := range cases {
		if got := mustWritePara(t, tInline(tc.in)); got != tc.want {
			t.Errorf("escape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWhitespaceEntities(t *testing.T) {
	if got := mustWritePara(t, tInline(" a ")); got != "&#32;a&#32;" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, tInline("\ta  b\t")); got != "&#9;a  b&#9;" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, tInline(" ")); got != "&#32;" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, tInline("   ")); got != "&#32; &#32;" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, tInline(" - no item")); got != "&#32;- no item" {
		t.Errorf("got %q", got)
	}
	lines := mustWritePara(t,
		tInline("a "),
		parser.Inline{Kind: parser.InlineSoftBreak},
		tInline(" b "),
		parser.Inline{Kind: parser.InlineHardBreak},
		tInline(" c"),
	)
	if lines != "a&#32;\n&#32;b&#32;\\\n&#32;c" {
		t.Errorf("lines = %q", lines)
	}
	if got := mustWritePara(t, tInline("\u00a0a\u00a0")); got != "\u00a0a\u00a0" {
		t.Errorf("nbsp = %q", got)
	}
	if got := mustWritePara(t, tInline("a\nb\r")); got != "a&#10;b&#13;" {
		t.Errorf("newlines = %q", got)
	}
	emph := parser.Inline{Kind: parser.InlineEmph, Content: []parser.Inline{tInline(" a\u00a0")}}
	if got := mustWritePara(t, tInline("b "), emph); got != "b *&#32;a&#160;*" {
		t.Errorf("emph = %q", got)
	}
	strong := parser.Inline{Kind: parser.InlineStrong, Content: []parser.Inline{tInline("\ta ")}}
	if got := mustWritePara(t, strong); got != "**&#9;a&#32;**" {
		t.Errorf("strong = %q", got)
	}
	link := parser.Inline{Kind: parser.InlineLink, Target: "x:b", Content: []parser.Inline{tInline(" a ")}}
	if got := mustWritePara(t, link); got != "[ a ](x:b)" {
		t.Errorf("link = %q", got)
	}
	h := parser.Block{Kind: parser.BlockHeading, Level: 2, Content: []parser.Inline{tInline(" a ")}}
	if got := mustWrite(t, h); got != "## &#32;a&#32;" {
		t.Errorf("heading = %q", got)
	}
	tbl := parser.Block{
		Kind:  parser.BlockTable,
		Align: []parser.Align{parser.AlignNone},
		Head:  []parser.TableRow{{Cells: []parser.Cell{{Content: []parser.Inline{tInline(" a ")}}}}},
	}
	if got := mustWrite(t, tbl); got != "| &#32;a&#32; |\n|---|" {
		t.Errorf("table = %q", got)
	}
}

func TestLineStartEscaping(t *testing.T) {
	cases := [][2]string{
		{"# no heading", `\# no heading`},
		{"#hashtag", "#hashtag"},
		{"##", `\##`},
		{"#\tno heading", "\\#\tno heading"},
		{"> no quote", `\> no quote`},
		{"- no list", `\- no list`},
		{"-5 degrees", "-5 degrees"},
		{"+ no list", `\+ no list`},
		{"1986. A year", `1986\. A year`},
		{"1986) A year", `1986\) A year`},
		{"(1986) A year", "(1986) A year"},
		{"3.14 is near", "3.14 is near"},
		{"---", `\---`},
		{"-----", `\-----`},
		{"--", `\--`},
		{"=", `\=`},
		{"====", `\====`},
		{"= =", "= ="},
		{"_ _ _", `\_ _ \_`},
		{"__", `\_\_`},
		{"a__b _ c", "a__b _ c"},
		{"+", `\+`},
		{"-\tno item", "\\-\tno item"},
		{"+\tno item", "\\+\tno item"},
		{"1.\tno item", "1\\.\tno item"},
		{"| no | table |", `\| no | table |`},
		{":: note", `\:: note`},
		{"~~~ no code", `\~\~\~ no code`},
		{"~~ no code", `\~\~ no code`},
		{"%PMD:end", `\%PMD:end`},
	}
	for _, tc := range cases {
		if got := mustWritePara(t, tInline(tc[0])); got != tc[1] {
			t.Errorf("line %q -> %q, want %q", tc[0], got, tc[1])
		}
		got2 := mustWritePara(t, tInline("Before"), parser.Inline{Kind: parser.InlineSoftBreak}, tInline(tc[0]))
		want2 := "Before\n" + tc[1]
		if got2 != want2 {
			t.Errorf("second line %q -> %q, want %q", tc[0], got2, want2)
		}
	}
}

func TestAutolinkWriting(t *testing.T) {
	link := func(target, title, shown string) parser.Inline {
		return parser.Inline{Kind: parser.InlineLink, Target: target, Title: title, Content: []parser.Inline{tInline(shown)}}
	}
	addr := "https://a.example/b_c?d=*e*#f"
	cases := []struct {
		in   parser.Inline
		want string
	}{
		{link(addr, "", addr), "<" + addr + ">"},
		{link("mailto:me@a.example", "", "me@a.example"), "<me@a.example>"},
		{link("mailto:me@a.example", "", "mailto:me@a.example"), "<mailto:me@a.example>"},
		{link("https://a.example", "t", "https://a.example"), `[https://a.example](https://a.example "t")`},
		{link("https://a.example/b c", "", "https://a.example/b c"), `[https://a.example/b c](<https://a.example/b c>)`},
		{link("https://a.example/é", "", "https://a.example/é"), `[https://a.example/é](https://a.example/é)`},
		{link("mailto:me@a_b.example", "", "me@a_b.example"), `[me@a_b.example](mailto:me@a_b.example)`},
		{link("a:b", "", "a:b"), `[a:b](a:b)`},
		{link("https://a.example", "", "A"), `[A](https://a.example)`},
	}
	for _, tc := range cases {
		if got := mustWritePara(t, tc.in); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
		if got := mustWritePara(t, tInline("See "), tc.in, tInline(".")); got != "See "+tc.want+"." {
			t.Errorf("in line: got %q, want %q", got, "See "+tc.want+".")
		}
		tbl := parser.Block{
			Kind:  parser.BlockTable,
			Align: []parser.Align{parser.AlignNone},
			Head:  []parser.TableRow{{Cells: []parser.Cell{{Content: []parser.Inline{tc.in}}}}},
		}
		if got := mustWrite(t, tbl); got != "| "+tc.want+" |\n|---|" {
			t.Errorf("in table: got %q, want %q", got, "| "+tc.want+" |\n|---|")
		}
	}
}

func TestCodeSpansAndBlocks(t *testing.T) {
	code := func(s string) string {
		return mustWritePara(t, parser.Inline{Kind: parser.InlineCode, Text: s})
	}
	if got := code("a"); got != "`a`" {
		t.Errorf("got %q", got)
	}
	if got := code("a `b` c"); got != "``a `b` c``" {
		t.Errorf("got %q", got)
	}
	if got := code("`a"); got != "`` `a ``" {
		t.Errorf("got %q", got)
	}
	if got := code(" a "); got != "`  a  `" {
		t.Errorf("got %q", got)
	}
	if got := code("  "); got != "`  `" {
		t.Errorf("got %q", got)
	}

	cblk := func(info, text string) parser.Block {
		return parser.Block{Kind: parser.BlockCode, Info: info, Text: text}
	}
	if got := mustWrite(t, cblk("md", "a\n```\nb")); got != "````md\na\n```\nb\n````" {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, cblk("md", "a\n   ````\nb")); got != "`````md\na\n   ````\nb\n`````" {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, cblk("md", "a\n    ````\nb")); got != "```md\na\n    ````\nb\n```" {
		t.Errorf("got %q", got)
	}
	list := parser.Block{
		Kind:     parser.BlockList,
		HasStart: true,
		Start:    1,
		Items:    [][]parser.Block{{cblk("md", "\t```")}},
	}
	if got := mustWrite(t, list); got != "1. ````md\n   \t```\n   ````" {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, cblk("a `b` ~c", "d\n```\n~~~")); got != "~~~~ a `b` ~c\nd\n```\n~~~\n~~~~" {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, cblk(" a b\t", "c")); got != "```&#32;a b&#9;\nc\n```" {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, cblk("", "%PMD:end\n\\%PMD:end\n \\%PMD:end\n\\%PMD")); got != "```\n\\%PMD:end\n\\\\%PMD:end\n \\%PMD:end\n\\%PMD\n```" {
		t.Errorf("marker escape: got %q", got)
	}
}

func TestTaskListsAndIndentation(t *testing.T) {
	f, tr := false, true
	a := []parser.Block{pBlock(tInline("a"))}
	boxes := parser.Block{
		Kind:   parser.BlockList,
		Items:  [][]parser.Block{a, a, a},
		Ticked: []*bool{&f, nil, &tr},
	}
	if got := mustWrite(t, boxes); got != "- [ ] a\n- a\n- [x] a" {
		t.Errorf("got %q", got)
	}
	if got := parseBodyBare(t, "- [ ] a\n- a\n- [X] a"); !blocksEqual(got, []parser.Block{boxes}) {
		t.Errorf("task list round-trip mismatch")
	}
	for _, start := range []string{"[ ] a", "[x]", "[X] a", "[\t] a"} {
		item := parser.Block{
			Kind:  parser.BlockList,
			Items: [][]parser.Block{{pBlock(tInline(start))}},
		}
		got := mustWrite(t, item)
		if got != "- \\"+start {
			t.Errorf("start %q: got %q", start, got)
		}
		if rt := parseBodyBare(t, got); !blocksEqual(rt, []parser.Block{item}) {
			t.Errorf("start %q: round-trip mismatch", start)
		}
	}
	// Nested empty bullet lists must alternate markers.
	empty := parser.Block{Kind: parser.BlockList, Items: [][]parser.Block{{}}}
	inside := parser.Block{Kind: parser.BlockList, Items: [][]parser.Block{{empty}}}
	deep := parser.Block{Kind: parser.BlockList, Items: [][]parser.Block{{inside}}}
	if got := mustWrite(t, deep); got != "- * -" {
		t.Errorf("deep empty lists: got %q", got)
	}
}

func TestTablesAndDelimiters(t *testing.T) {
	named := parser.Attrs{
		HasID:   true,
		ID:      "total",
		Classes: []string{"sum"},
		Pairs:   []parser.Entry{{Key: "is", Value: "a + b"}},
	}
	tbl := parser.Block{
		Kind:  parser.BlockTable,
		Align: []parser.Align{parser.AlignLeft, parser.AlignRight, parser.AlignCenter, parser.AlignNone},
		Head: []parser.TableRow{{
			Cells: []parser.Cell{
				{Content: []parser.Inline{tInline("a|b")}},
				{},
				{Content: []parser.Inline{tInline("c")}},
				{Content: []parser.Inline{tInline("<")}},
			},
		}},
		Rows: []parser.TableRow{{
			Attrs: named,
			Cells: []parser.Cell{
				{Content: []parser.Inline{{Kind: parser.InlineLink, Target: "https://x.test/a|b", Content: []parser.Inline{tInline("x")}}}},
				{Content: []parser.Inline{tInline("1")}},
				{Content: []parser.Inline{{Kind: parser.InlineStrong, Content: []parser.Inline{tInline("2")}}}},
				{Content: []parser.Inline{tInline("{k=v}")}},
			},
		}},
	}
	want := "| a\\|b |  | c | < |\n|:--|--:|:-:|---|\n| [x](https://x.test/a\\|b) | 1 | **2** | {k=v} | {#total .sum is=\"a + b\"}"
	if got := mustWrite(t, tbl); got != want {
		t.Errorf("table:\ngot:  %q\nwant: %q", got, want)
	}

	for _, tc := range [][2]string{
		{"-|-", `\-|-`},
		{"--- | :-:", `\--- | :-:`},
		{":-|-", `\:-|-`},
		{"|-|-|", `\|-|-|`},
		{"a | b", "a | b"},
		{":-:", ":-:"},
	} {
		blk := pBlock(tInline("a | b"), parser.Inline{Kind: parser.InlineSoftBreak}, tInline(tc[0]))
		got := mustWrite(t, blk)
		want := "a | b\n" + tc[1]
		if got != want {
			t.Errorf("delim %q: got %q, want %q", tc[0], got, want)
		}
		if rt := parseBodyBare(t, got); !blocksEqual(rt, Bare([]parser.Block{blk})) {
			t.Errorf("delim %q: round-trip mismatch", tc[0])
		}
	}
}

func TestAngleBracketsAndHTML(t *testing.T) {
	for _, tc := range [][2]string{
		{"<https://example.org/>", `\<https://example.org/>`},
		{"<me@example.org> and <b>", `\<me@example.org> and \<b>`},
		{"a < b > c, 1<2, <", "a < b > c, 1<2, <"},
		{"if a<b and c>d", `if a\<b and c>d`},
		{"</b> <!-- c --> <?d?> <!E> <![CDATA[f]]>", `\</b> \<!-- c --> \<?d?> \<!E> \<![CDATA[f]]>`},
		{"<div>", `\<div>`},
	} {
		blk := pBlock(tInline(tc[0]))
		got := mustWrite(t, blk)
		if got != tc[1] {
			t.Errorf("%q: got %q, want %q", tc[0], got, tc[1])
		}
		if rt := parseBodyBare(t, got); !blocksEqual(rt, Bare([]parser.Block{blk})) {
			t.Errorf("%q: round-trip mismatch", tc[0])
		}
	}

	blocks := []parser.Block{
		pBlock(
			tInline("a "),
			parser.Inline{Kind: parser.InlineHTML, Text: `<b c="d">`},
			tInline("e"),
			parser.Inline{Kind: parser.InlineHTML, Text: "</b>"},
		),
		{Kind: parser.BlockHTML, Text: "<div>\n  f\n</div>"},
		{Kind: parser.BlockHTML, Text: "<!-- g\n\nh -->"},
	}
	wantHTML := "a <b c=\"d\">e</b>\n\n<div>\n  f\n</div>\n\n<!-- g\n\nh -->"
	if got := mustWrite(t, blocks...); got != wantHTML {
		t.Errorf("raw html:\ngot:  %q\nwant: %q", got, wantHTML)
	}
	tidied := Tidy(blocks)
	wantTidied := "a \\<b c=\"d\">e\\</b>\n\n\\<div>\nf\n\\</div>\n\n\\<!-- g\nh -->"
	if got := mustWrite(t, tidied...); got != wantTidied {
		t.Errorf("tidied html:\ngot:  %q\nwant: %q", got, wantTidied)
	}
}

func TestHeadingsAndEmphasisAlternation(t *testing.T) {
	h := func(lvl uint8, attrs parser.Attrs, in ...parser.Inline) parser.Block {
		return parser.Block{Kind: parser.BlockHeading, Level: lvl, Attrs: attrs, Content: in}
	}
	if got := mustWrite(t, h(2, parser.Attrs{}, tInline("C#"))); got != `## C\#` {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, h(2, parser.Attrs{}, tInline("The set {#a}"))); got != `## The set \{#a}` {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, h(1, parser.Attrs{}, tInline("a"), parser.Inline{Kind: parser.InlineSoftBreak}, tInline("# b #"))); got != "a\n\\# b #\n===" {
		t.Errorf("got %q", got)
	}
	emph := func(in ...parser.Inline) parser.Inline { return parser.Inline{Kind: parser.InlineEmph, Content: in} }
	strong := func(in ...parser.Inline) parser.Inline { return parser.Inline{Kind: parser.InlineStrong, Content: in} }

	if got := mustWritePara(t, emph(emph(tInline("a")))); got != "*_a_*" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, strong(strong(tInline("a")))); got != "****a****" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, emph(strong(tInline("a")), tInline("b"), strong(tInline("c")))); got != "_**a**b**c**_" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, emph(tInline("a")), emph(strong(tInline("b"))), strong(tInline("c"))); got != "*a*_**b**_**c**" {
		t.Errorf("got %q", got)
	}
	if got := mustWritePara(t, strong(emph(tInline("d")))); got != "**_d_**" {
		t.Errorf("got %q", got)
	}
}

func TestUnwritableCauses(t *testing.T) {
	strong := func(s string) parser.Inline {
		return parser.Inline{Kind: parser.InlineStrong, Content: []parser.Inline{tInline(s)}}
	}
	nested := pBlock(
		tInline("x"),
		parser.Inline{Kind: parser.InlineEmph, Content: []parser.Inline{tInline("a"), strong("b")}},
		strong("c"),
		tInline("y"),
	)
	if _, err := WriteBody([]parser.Block{nested}); err == nil {
		t.Errorf("expected nested error")
	} else if uw, ok := errors.AsType[*Unwritable](err); !ok || !strings.HasPrefix(uw.Reason, "emphasis is nested") {
		t.Errorf("nested error = %v", err)
	}

	tbl := func(code string) parser.Block {
		return parser.Block{
			Line:  7,
			Kind:  parser.BlockTable,
			Align: []parser.Align{parser.AlignNone},
			Head:  []parser.TableRow{{Line: 7, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineCode, Text: code}}}}}},
		}
	}
	if got := mustWrite(t, tbl("a|b")); got != "| `a\\|b` |\n|---|" {
		t.Errorf("got %q", got)
	}
	if got := mustWrite(t, tbl(`a\\|b`)); got != "| `a\\\\\\|b` |\n|---|" {
		t.Errorf("got %q", got)
	}
	if _, err := WriteBody([]parser.Block{tbl(`a\|b`)}); err == nil {
		t.Errorf("expected pipe error")
	} else if uw, ok := errors.AsType[*Unwritable](err); !ok || uw.Line != 7 || !strings.Contains(uw.Reason, "code span") {
		t.Errorf("pipe error = %v", err)
	}

	deep := pBlock(tInline("a"))
	for range 33 {
		deep = parser.Block{Kind: parser.BlockQuote, Children: []parser.Block{deep}}
	}
	if _, err := WriteBody([]parser.Block{deep}); err == nil {
		t.Errorf("expected deep error")
	} else if uw, ok := errors.AsType[*Unwritable](err); !ok || !strings.HasSuffix(uw.Reason, "[too-deep]") {
		t.Errorf("deep error = %v", err)
	}
}

func TestTidy(t *testing.T) {
	emph := func(in ...parser.Inline) parser.Inline { return parser.Inline{Kind: parser.InlineEmph, Content: in} }
	strong := func(in ...parser.Inline) parser.Inline { return parser.Inline{Kind: parser.InlineStrong, Content: in} }

	cases := []struct {
		in   []parser.Inline
		want string
	}{
		{[]parser.Inline{emph(tInline("a ")), tInline("b")}, "*a* b"},
		{[]parser.Inline{emph(tInline("a "), emph(tInline("b"))), emph(tInline("c"))}, "*a bc*"},
		{[]parser.Inline{strong(emph(tInline("a")))}, "***a***"},
		{[]parser.Inline{{Kind: parser.InlineCode, Text: "a"}, {Kind: parser.InlineCode, Text: "b"}}, "`ab`"},
		{[]parser.Inline{tInline(" a "), {Kind: parser.InlineSoftBreak}, tInline(" b "), {Kind: parser.InlineHardBreak}}, "a\nb"},
		{[]parser.Inline{{Kind: parser.InlineLink, Target: " ", Content: []parser.Inline{tInline("a")}}, tInline(" b")}, "a b"},
		{[]parser.Inline{{Kind: parser.InlineLink, Target: "https://x.test/a b", Content: []parser.Inline{tInline("a")}}}, "[a](https://x.test/a%20b)"},
	}
	for _, tc := range cases {
		tidied := Tidy([]parser.Block{pBlock(tc.in...)})
		if got := mustWrite(t, tidied...); got != tc.want {
			t.Errorf("Tidy -> %q, want %q", got, tc.want)
		}
	}
	if got := Tidy([]parser.Block{pBlock(tInline("  "), parser.Inline{Kind: parser.InlineSoftBreak})}); len(got) != 0 {
		t.Errorf("expected empty paragraph dropped, got %d blocks", len(got))
	}
	numbered := []parser.Block{
		{Kind: parser.BlockList, HasStart: true, Start: 1, Items: [][]parser.Block{{pBlock(tInline("a"))}}},
		{Kind: parser.BlockList, HasStart: true, Start: 1, Items: [][]parser.Block{{pBlock(tInline("b"))}}},
		{Kind: parser.BlockList, HasStart: true, Start: 4, Items: [][]parser.Block{{pBlock(tInline("c"))}}},
	}
	if got := mustWrite(t, numbered...); got != "1. a\n\n1) b\n\n4. c" {
		t.Errorf("numbered = %q", got)
	}
}
