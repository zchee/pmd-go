package compile_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/compile"
	"github.com/zchee/pmd-go/layout"
	"github.com/zchee/pmd-go/parser"
)

const e2eChartSVG = "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\">\n  <rect width=\"10\" height=\"10\"/>\n</svg>\n"

func e2eLoad(origin compile.Origin, path string) ([]byte, error) {
	switch {
	case origin == compile.OriginMarkdown && (path == "chart.svg" || path == "img/my chart.svg"):
		return []byte(e2eChartSVG), nil
	case origin == compile.OriginMarkdown && path == "marker.svg":
		return []byte(strings.Replace(e2eChartSVG, "</svg>", "<!--\n%PMD:end\n-->\n</svg>", 1)), nil
	case origin == compile.OriginMarkdown && path == "dot.png":
		return []byte("\x89PNG\r\n\x1a\n"), nil
	case origin == compile.OriginMarkdown && path == "sample.png":
		return os.ReadFile(filepath.Join("..", "testdata", "images", "rgba.png"))
	case origin == compile.OriginMarkdown && path == "notes.txt":
		return []byte("notes"), nil
	case origin == compile.OriginStyle:
		return os.ReadFile(filepath.Join("fonts", path))
	default:
		return nil, errors.New("no such file")
	}
}

func e2eCompileWith(markdown string, style *string) (*compile.Compiled, error) {
	return compile.Compile(markdown, compile.Sources{Style: style, Load: e2eLoad})
}

func e2eMustCompile(t *testing.T, markdown string) *compile.Compiled {
	t.Helper()
	c, err := e2eCompileWith(markdown, nil)
	if err != nil {
		t.Fatalf("Compile(%q) failed: %v", markdown, err)
	}
	return c
}

func e2eSection(t *testing.T, file, name string) string {
	t.Helper()
	marker := "%PMD:" + name + "\n"
	idx := strings.Index(file, marker)
	if idx < 0 {
		t.Fatalf("no %s section in:\n%s", name, file)
	}
	rest := file[idx+len(marker):]
	if strings.HasPrefix(rest, "%PMD:") {
		return ""
	}
	end := strings.Index(rest, "\n%PMD:")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func e2eBody(t *testing.T, markdown string) string {
	t.Helper()
	return e2eSection(t, e2eMustCompile(t, markdown).Text, "body")
}

func e2eNotes(t *testing.T, markdown string) []string {
	t.Helper()
	ns := e2eMustCompile(t, markdown).Notes
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = fmt.Sprintf("%d: %s", n.Line, n.Text)
	}
	return out
}

func e2eAssets(file string) []string {
	var out []string
	for line := range strings.SplitSeq(file, "\n") {
		if rest, ok := strings.CutPrefix(line, "%PMD:asset "); ok {
			id, _, _ := strings.Cut(rest, " ")
			out = append(out, id)
		}
	}
	return out
}

func e2eParseAndLayout(t *testing.T, file string) (*parser.Document, *layout.Result) {
	t.Helper()
	doc, err := parser.Parse(file)
	if err != nil {
		t.Fatalf("parser.Parse failed: %v\n%s", err, file)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("parser.Check returned %v\n%s", errs, file)
	}
	res, err := layout.Compute(doc)
	if err != nil {
		t.Fatalf("layout.Compute failed: %v\n%s", err, file)
	}
	return doc, res
}

func e2ePages(t *testing.T, file string) int {
	t.Helper()
	_, res := e2eParseAndLayout(t, file)
	return len(res.Pages)
}

func TestCompileE2ELooseFormsNormalized(t *testing.T) {
	cases := [][2]string{
		{"Title\n=====\n\nPart\n----", "# Title\n\n## Part"},
		{"# Title #", "# Title"},
		{"_a_ __b__ ___c___ *d* **e**", "*a* **b** ***c*** *d* **e**"},
		{"a\nlazy\n> quote\nlazy", "a\nlazy\n\n> quote\n> lazy"},
		{"* a\n* b\n\n+ c\n- d", "- a\n- b\n\n* c\n\n- d"},
		{"- a\n    - b\n\n      c\n- d", "- a\n  - b\n\n    c\n- d"},
		{"- a\n\n  b\n- c", "- a\n\n  b\n\n- c"},
		{"3) a\n4) b", "3. a\n4. b"},
		{"    code\n\ntext", "```\ncode\n```\n\ntext"},
		{"~~~rust\nfn a() {}\n~~~", "```rust\nfn a() {}\n```"},
		{"***\n\n___", "---\n\n---"},
		{"a  \nb\\\nc", "a\\\nb\\\nc"},
		{
			"[a][r] [r] [b](<https://x.test/a b> 'title')\n\n[r]: https://x.test/r",
			"[a](https://x.test/r) [r](https://x.test/r) [b](https://x.test/a%20b \"title\")",
		},
		{"<https://x.test> <a@x.test>", "<https://x.test> <a@x.test>"},
		{
			"a | b\n-|:-:\n1 | 2 | 3\n4",
			"| a | b |\n|---|:-:|\n| 1 | 2 |\n| 4 |  |",
		},
		{"&copy; &amp; &#8212; AT&T", "© & — AT&T"},
		{
			"# A {#top .wide lang=en}\n\nB {#b}\n===",
			"# A {#top .wide lang=en}\n\n# B {#b}",
		},
		{
			"### GET /users/{id}\n\n# Set {a, b}\n\n# C \\{#c}",
			"### GET /users/\\{id}\n\n# Set \\{a, b}\n\n# C \\{#c}",
		},
		{
			"> [!NOTE]\n> Mind it.\n\n> [!CAUTION]\n> Hot.",
			"::: note\nMind it.\n:::\n\n::: note {.caution}\nHot.\n:::",
		},
	}
	for _, tc := range cases {
		c := e2eMustCompile(t, tc[0])
		if got := e2eSection(t, c.Text, "body"); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
		if got := e2ePages(t, c.Text); got < 1 {
			t.Errorf("markdown %q: got %d pages, want >= 1", tc[0], got)
		}
	}
}

func TestCompileE2EMarkupEscaped(t *testing.T) {
	cases := [][2]string{
		{
			":::\n:: note\n:x[y] :page{of=a}",
			"\\:::\n\\:: note\n\\:x[y] \\:page{of=a}",
		},
		{"%PMD:end", "\\%PMD:end"},
		{"| a |\n|---|\n| < |", "| a |\n|---|\n| < |"},
		{
			"\\# a\n\\- b\n1\\. c\n\\> d\n\\| e",
			"\\# a\n\\- b\n1\\. c\n\\> d\n\\| e",
		},
		{"a\\*b\\* \\[c\\](d) \\`e\\`", "a\\*b\\* [c\\](d) \\`e\\`"},
		{"$b$ H^2^O [^none]", "$b$ H^2^O [^none]"},
		{"- [ ] a\n- [x] b", "- [ ] a\n- [x] b"},
	}
	for _, tc := range cases {
		c := e2eMustCompile(t, tc[0])
		if got := e2eSection(t, c.Text, "body"); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
		if got := e2ePages(t, c.Text); got < 1 {
			t.Errorf("markdown %q: got %d pages, want >= 1", tc[0], got)
		}
	}
}

func TestCompileE2EStrikethrough(t *testing.T) {
	cases := [][2]string{
		{"Was ~~20~~ now ~15~.", "Was ~~20~~ now ~~15~~."},
		{"~~*a* and `b`~~", "~~*a* and `b`~~"},
		{"| a |\n|---|\n| ~~b~~ |", "| a |\n|---|\n| ~~b~~ |"},
		{"a ~ b ~~~ c", `a \~ b \~\~\~ c`},
		{`about \~5 and ~~~~`, `about \~5 and \~\~\~\~`},
		{"H~2~O", `H\~2\~O`},
	}
	for _, tc := range cases {
		c := e2eMustCompile(t, tc[0])
		if got := e2eSection(t, c.Text, "body"); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
		if ns := e2eNotes(t, tc[0]); len(ns) != 0 {
			t.Errorf("markdown %q: unexpected notes %v", tc[0], ns)
		}
		if got := e2ePages(t, c.Text); got < 1 {
			t.Errorf("markdown %q: got %d pages, want >= 1", tc[0], got)
		}
	}

	_, err := e2eCompileWith("a~~!b~~", nil)
	ce, ok := errors.AsType[*compile.Error](err)
	if !ok {
		t.Fatalf("expected *compile.Error for a~~!b~~, got %T: %v", err, err)
	}
	if ce.Line == nil || *ce.Line != 1 || !strings.Contains(ce.Text, "struck text starts or ends") {
		t.Errorf("unexpected error: %v", ce)
	}
}

func TestCompileE2ETaskLists(t *testing.T) {
	cases := [][2]string{
		{"- [ ] a\n- [x] b\n- c", "- [ ] a\n- [x] b\n- c"},
		{"* [X] a", "- [x] a"},
		{"1. [ ] a\n2. [x] b", "1. [ ] a\n2. [x] b"},
		{"- [ ] a\n  - [x] b", "- [ ] a\n  - [x] b"},
		{"- [ ] a\n\n  b", "- [ ] a\n\n  b"},
		{"- [ ]", "- [ ]"},
		{"- [x]\n- a", "- [x]\n- a"},
		{"- [ ]\n  > a", "- [ ]\n  > a"},
		{"- [x] # a", "- [x] \\# a"},
		{"- [ ] a\n  ---", "- [ ]\n  ## a"},
		{"- [-] a\n- [ ]b", "- [-] a\n- [ ]b"},
		{`- \[ ] a`, `- \[ ] a`},
		{"-\n  [x] a", `- \[x] a`},
	}
	for _, tc := range cases {
		c := e2eMustCompile(t, tc[0])
		if got := e2eSection(t, c.Text, "body"); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
		if ns := e2eNotes(t, tc[0]); len(ns) != 0 {
			t.Errorf("markdown %q: unexpected notes %v", tc[0], ns)
		}
		if got := e2ePages(t, c.Text); got < 1 {
			t.Errorf("markdown %q: got %d pages, want >= 1", tc[0], got)
		}
	}

	named := "- [x] a\n\n[x]: https://a.example/"
	c := e2eMustCompile(t, named)
	if got := e2eSection(t, c.Text, "body"); got != "- [x] a" {
		t.Errorf("got %q", got)
	}
	if len(c.Notes) != 1 {
		t.Errorf("expected 1 note, got %v", c.Notes)
	}
	e2eParseAndLayout(t, c.Text)
}

func TestCompileE2EAutolinks(t *testing.T) {
	md := "See https://a.example/b, www.a.example and me@a.example.\n\n| a |\n|---|\n| (http://a.example) |"
	want := "See <https://a.example/b>, [www.a.example](http://www.a.example) and <me@a.example>.\n\n| a |\n|---|\n| (<http://a.example>) |"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"1: the address `https://a.example/b` is written as a link",
		"1: the address `www.a.example` is written as a link",
		"1: the address `me@a.example` is written as a link",
		"5: the address `http://a.example` is written as a link",
	}
	if got := e2eNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	e2eParseAndLayout(t, c.Text)

	emph := "*https://a.example* ~~me@a.example~~\nwww.a.example [https://b.example](https://c.example) `https://d.example` <https://e.example>"
	wantEmph := "*<https://a.example>* ~~<me@a.example>~~\n[www.a.example](http://www.a.example) [https://b.example](https://c.example) `https://d.example` <https://e.example>"
	ce := e2eMustCompile(t, emph)
	if got := e2eSection(t, ce.Text, "body"); got != wantEmph {
		t.Errorf("emph autolinks:\ngot:\n%s\nwant:\n%s", got, wantEmph)
	}
	if len(ce.Notes) != 3 {
		t.Errorf("emph notes len = %d, want 3: %v", len(ce.Notes), ce.Notes)
	}
	e2eParseAndLayout(t, ce.Text)

	plain := "xhttps://a.example \"https://a.example\" `a`https://a.example http://localhost:3000"
	cp := e2eMustCompile(t, plain)
	if got := e2eSection(t, cp.Text, "body"); got != plain {
		t.Errorf("plain got %q, want %q", got, plain)
	}
	if len(cp.Notes) != 0 {
		t.Errorf("plain unexpected notes: %v", cp.Notes)
	}

	noLink := "a*https://a.example*b"
	cn := e2eMustCompile(t, noLink)
	if got := e2eSection(t, cn.Text, "body"); got != noLink {
		t.Errorf("noLink got %q, want %q", got, noLink)
	}
	if len(cn.Notes) != 0 {
		t.Errorf("noLink unexpected notes: %v", cn.Notes)
	}
}

func TestCompileE2EFootnotes(t *testing.T) {
	md := "Said[^1] and done[^a b].\n\n[^1]: By *whom*.\n\n    And when.\n\n[^a b]:\n    - a list"
	want := "Said[\\[1\\]](#fn-1) and done[\\[a b\\]](#fn-a-b).\n\n::: footnote {#fn-1}\n[1] By *whom*.\n\nAnd when.\n:::\n\n::: footnote {#fn-a-b}\n[a b]\n\n- a list\n:::"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := e2ePages(t, c.Text); got != 1 {
		t.Errorf("pages = %d, want 1", got)
	}
}

func TestCompileE2EHTMLCommentsAndBreaks(t *testing.T) {
	md := "a<br>b <!-- c --> <b>d</b>\n\n<!-- e -->\n\n<div>\nf\n</div>"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != "a\\\nb  \\<b>d\\</b>\n\n\\<div>\nf\n\\</div>" {
		t.Errorf("got %q", got)
	}
	wantNotes := []string{
		"1: a comment in HTML is left out",
		"1: HTML is kept as the text it is",
		"3: a comment in HTML is left out",
		"5: HTML is kept as the text it is",
	}
	if got := e2eNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	e2eParseAndLayout(t, c.Text)
}

func TestCompileE2EUnclosedFences(t *testing.T) {
	md := "> ```\n> a\n\nb\n\n```\nc\n```\n\n~~~~ sh\nd\n~~~\n\n"
	want := "> ```\n> a\n> ```\n\nb\n\n```\nc\n```\n\n```sh\nd\n~~~\n\n```"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"1: a code block with no closing line is closed after line 2",
		"10: a code block with no closing line is closed after line 13",
	}
	if got := e2eNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	e2eParseAndLayout(t, c.Text)
}

func TestCompileE2EDefinitionsLeftOut(t *testing.T) {
	md := "See [the spec][SPEC] and [c  d][].\n\n[spec]: to:spec\n[Spec]: to:other\n[old]: to:old \"t\"\n[C D]:\n  to:c\n\n- [c d]: to:third\n  [spec]: to:fourth\n"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != "See [the spec](to:spec) and [c  d](to:c).\n\n-" {
		t.Errorf("got %q", got)
	}
	wantNotes := []string{
		"4: a second definition of a name is left out",
		"5: a definition that no link and no image names is left out",
		"9: a second definition of a name is left out",
		"10: a second definition of a name is left out",
	}
	if got := e2eNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	e2eParseAndLayout(t, c.Text)

	if ns := e2eNotes(t, "[a] and [x][B]\n\n[a]: to:a\n[b]: to:b"); len(ns) != 0 {
		t.Errorf("unexpected notes: %v", ns)
	}
}

func TestCompileE2ETableRowsAndPipes(t *testing.T) {
	md := "| Item | Qty | Price |\n|:--|--:|--:|\n| Paper | 2 |\n| Ink | 1 | 9.00 | extra |\n| Pens | 3 | 4.50 |\n"
	want := "| Item | Qty | Price |\n|:--|--:|--:|\n| Paper | 2 |  |\n| Ink | 1 | 9.00 |\n| Pens | 3 | 4.50 |"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"3: a table row with fewer cells than the table has columns is filled with empty cells",
		"4: a table row with more cells than the table has columns is cut: the cells that have no column are left out",
	}
	if got := e2eNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	e2eParseAndLayout(t, c.Text)

	pipeCell := "Type | Use\n--- | ---\n`a | b` | either\n`a \\| b` | either\n"
	wantPipe := []string{
		"3: a table row with more cells than the table has columns is cut: the cells that have no column are left out",
	}
	if got := e2eNotes(t, pipeCell); !slices.Equal(got, wantPipe) {
		t.Errorf("pipe notes = %v, want %v", got, wantPipe)
	}
	if ns := e2eNotes(t, "| a | b |\n|---|\n| 1 |\n"); len(ns) != 0 {
		t.Errorf("unexpected notes: %v", ns)
	}

	bare := "Item | Qty\n--- | --:\nPaper | 2\n| Ink | 1\nPens | 3 |\n"
	wantBare := "| Item | Qty |\n|---|--:|\n| Paper | 2 |\n| Ink | 1 |\n| Pens | 3 |"
	cb := e2eMustCompile(t, bare)
	if got := e2eSection(t, cb.Text, "body"); got != wantBare {
		t.Errorf("bare table:\ngot:\n%s\nwant:\n%s", got, wantBare)
	}
	if len(cb.Notes) != 0 {
		t.Errorf("bare table notes = %v", cb.Notes)
	}
	e2eParseAndLayout(t, cb.Text)

	if got := e2eBody(t, "Sizes:\nItem | Qty\n--- | --:\n"); got != "Sizes:\nItem | Qty\n\\--- | --:" {
		t.Errorf("mid-paragraph table = %q", got)
	}
}

func TestCompileE2EFrontMatterAndTitleDerivation(t *testing.T) {
	md := "---\ntitle: \"On: colons\"\nauthors: [Ada, 'Charles B.']\nkeywords:\n  - one\n  - two\ndate: 2026-12-12\nlang: en\nCustom_Key: yes\n---\n\n# Not the title\n"
	c := e2eMustCompile(t, md)
	wantMeta := "title: On: colons\nauthor: Ada\nauthor: Charles B.\nkeyword: one\nkeyword: two\ndate: 2026-12-12\nlang: en\ncustom-key: yes"
	if got := e2eSection(t, c.Text, "meta"); got != wantMeta {
		t.Errorf("meta:\ngot:\n%s\nwant:\n%s", got, wantMeta)
	}
	if got := e2eSection(t, c.Text, "body"); got != "# Not the title" {
		t.Errorf("body = %q", got)
	}
	if len(c.Notes) != 0 {
		t.Errorf("unexpected notes: %v", c.Notes)
	}
	doc, _ := e2eParseAndLayout(t, c.Text)
	if got := len(doc.Meta); got != 8 {
		t.Errorf("doc.Meta len = %d, want 8", got)
	}

	dup := "---\ntitle: T\nauthor: Ada\nauthors: [Ada, Charles]\nkeyword: a\nkeywords: [b, a]\n---\ntext"
	cd := e2eMustCompile(t, dup)
	if got := e2eSection(t, cd.Text, "meta"); got != "title: T\nauthor: Ada\nauthor: Charles\nkeyword: a\nkeyword: b" {
		t.Errorf("dup meta = %q", got)
	}
	if len(cd.Notes) != 0 {
		t.Errorf("dup unexpected notes: %v", cd.Notes)
	}

	folded := "---\ntitle: T\ndescription: >\n  A long\n  \"text\": here.\nsummary: |- # kept\n  One\n  two\nabstract: >\n  One\n\n  two\nlang: en\n---\ntext"
	cf := e2eMustCompile(t, folded)
	if got := e2eSection(t, cf.Text, "meta"); got != "title: T\ndescription: A long \"text\": here.\nsummary: One two\nabstract: One two\nlang: en" {
		t.Errorf("folded meta = %q", got)
	}
	wantFolded := []string{
		"6: the lines of `summary` are one line in its entry, with a space between them",
		"9: the lines of `abstract` are one line in its entry, with a space between them",
	}
	if got := e2eNotes(t, folded); !slices.Equal(got, wantFolded) {
		t.Errorf("folded notes = %v, want %v", got, wantFolded)
	}

	emptyDesc := "---\ntitle: T\nnote: > 3\ndescription: >\nlang: en\n---\ntext"
	if got := e2eSection(t, e2eMustCompile(t, emptyDesc).Text, "meta"); got != "title: T\nnote: > 3\nlang: en" {
		t.Errorf("emptyDesc meta = %q", got)
	}
	if got := e2eNotes(t, emptyDesc); !slices.Equal(got, []string{"4: `description: ` is not a meta entry that PMD holds: it is left out"}) {
		t.Errorf("emptyDesc notes = %v", got)
	}

	bad := "---\ndate: 12 December 2026\ntitle: A\ntitle: B\nnested:\n  key: value\n9lives: no\n---\ntext"
	if got := e2eSection(t, e2eMustCompile(t, bad).Text, "meta"); got != "title: A" {
		t.Errorf("bad meta = %q", got)
	}
	wantBad := []string{
		"2: `date: 12 December 2026` is not a meta entry that PMD holds: it is left out",
		"4: a file has one `title`: this one is left out",
		"6: this line of the front matter is not `key: value`: it is left out",
		"7: `9lives: no` is not a meta entry that PMD holds: it is left out",
	}
	if got := e2eNotes(t, bad); !slices.Equal(got, wantBad) {
		t.Errorf("bad notes = %v, want %v", got, wantBad)
	}

	derived := e2eMustCompile(t, "Intro.\n\n# The *first* heading\n\n# The second")
	if got := e2eSection(t, derived.Text, "meta"); got != "title: The first heading" {
		t.Errorf("derived meta = %q", got)
	}
	e2eParseAndLayout(t, derived.Text)

	noHeading := e2eMustCompile(t, "No heading.")
	if !strings.HasPrefix(noHeading.Text, "%PMD-0.1\n%PMD:meta\n%PMD:body\nNo heading.\n%PMD:style\n") {
		t.Errorf("unexpected prefix:\n%s", noHeading.Text)
	}
	e2eParseAndLayout(t, noHeading.Text)
}

func TestCompileE2EImagesAndRemoteFallback(t *testing.T) {
	md := "![A chart](chart.svg) ![Again](chart.svg \"title\")\n\n![Spaced](img/my%20chart.svg) ![](dot.png)"
	file := e2eMustCompile(t, md).Text
	wantBody := "![A chart](asset:chart) ![Again](asset:chart \"title\")\n\n![Spaced](asset:my-chart) ![](asset:dot)"
	if got := e2eSection(t, file, "body"); got != wantBody {
		t.Errorf("body = %q, want %q", got, wantBody)
	}
	if got := e2eAssets(file); !slices.Equal(got, []string{"chart", "my-chart", "dot", "serif-regular"}) {
		t.Errorf("assets = %v", got)
	}
	if got := e2eSection(t, file, "asset chart image/svg+xml utf8"); got != strings.TrimRight(e2eChartSVG, "\n") {
		t.Errorf("chart svg = %q", got)
	}
	if got := e2eSection(t, file, "asset dot image/png base64"); got != "iVBORw0KGgo=" {
		t.Errorf("dot png base64 = %q", got)
	}

	// Real PNG and SVG images go all the way through Parse, Check, Compute, PDF, and PageSVG.
	realMD := "![Chart](chart.svg)\n\n![Sample](sample.png)"
	realCompiled := e2eMustCompile(t, realMD)
	doc, res := e2eParseAndLayout(t, realCompiled.Text)
	if len(res.Pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(res.Pages))
	}
	if len(res.Images) != 2 {
		t.Fatalf("images = %d, want 2", len(res.Images))
	}
	pdf, err := res.PDF(doc)
	if err != nil {
		t.Fatalf("res.PDF failed: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Errorf("PDF missing %%PDF- header")
	}
	svg := res.PageSVG(0)
	if !strings.HasPrefix(svg, "<svg ") || !strings.Contains(svg, "</svg>") {
		t.Errorf("unexpected PageSVG output")
	}

	// Remote URL images fall back to links with notes.
	remote := "text\n\n![Remote](https://x.test/a.png) ![](https://x.test/b.png)"
	rc := e2eMustCompile(t, remote)
	if got := e2eSection(t, rc.Text, "body"); got != "text\n\n[Remote](https://x.test/a.png) <https://x.test/b.png>" {
		t.Errorf("remote body = %q", got)
	}
	if len(rc.Notes) != 2 {
		t.Errorf("remote notes len = %d, want 2: %v", len(rc.Notes), rc.Notes)
	}
	e2eParseAndLayout(t, rc.Text)

	if _, err := e2eCompileWith("text\n\n![x](missing.png)", nil); err == nil || err.Error() != "3: image `missing.png`: no such file" {
		t.Errorf("missing error = %v", err)
	}
	if _, err := e2eCompileWith("![x](notes.txt)", nil); err == nil || err.Error() != "1: image `notes.txt` is not a PNG, JPEG or SVG image" {
		t.Errorf("wrong type error = %v", err)
	}
}

func TestCompileE2EHeadingSlugsAndRelativeLinks(t *testing.T) {
	md := "# Getting started\n\n## Getting started\n\n## Named {#here}\n\n## Unlinked\n\n[one](#getting-started) [two](#getting-started-1) [three](#here) [four](#nowhere) [five](other.md) [six](#)"
	want := "# Getting started {#getting-started}\n\n## Getting started {#getting-started-1}\n\n## Named {#here}\n\n## Unlinked\n\n[one](#getting-started) [two](#getting-started-1) [three](#here) four five six"
	c := e2eMustCompile(t, md)
	if got := e2eSection(t, c.Text, "body"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"9: the link to `#nowhere` is left as its text: no heading has that name",
		"9: the link to `other.md` is left as its text: a PMD file has nothing to resolve a relative link against",
		"9: the link to `#` is left as its text: no heading has that name",
	}
	if got := e2eNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	e2eParseAndLayout(t, c.Text)
}

func TestCompileE2EBuiltInStyleFaces(t *testing.T) {
	faces := func(markdown string) string {
		t.Helper()
		file := e2eMustCompile(t, markdown).Text
		if got := e2ePages(t, file); got < 1 {
			t.Errorf("markdown %q: pages = %d, want >= 1", markdown, got)
		}
		return strings.Join(e2eAssets(file), " ")
	}
	cases := [][2]string{
		{"Plain text.", "serif-regular"},
		{"Some *emphasis*.", "serif-regular serif-italic"},
		{"# A heading", "serif-regular serif-bold"},
		{"# A *heading*", "serif-regular serif-bold serif-bold-italic"},
		{"***Both***, `code`.", "serif-regular serif-bold-italic mono-regular"},
		{"| a |\n|---|\n| *b* |", "serif-regular serif-italic serif-bold"},
		{"# `a` and **`b`** and *`c`*\n\n    d", "serif-regular serif-bold mono-regular"},
		{"![x](chart.svg)\n\n![y](sample.png)", "chart sample serif-regular"},
	}
	for _, tc := range cases {
		if got := faces(tc[0]); got != tc[1] {
			t.Errorf("faces(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
	// An image named after a built-in face does not replace it.
	if got := strings.Join(e2eAssets(e2eMustCompile(t, "![x](chart.svg)\n\n![y](dot.png)").Text), " "); got != "chart dot serif-regular" {
		t.Errorf("faces with dot.png = %q, want %q", got, "chart dot serif-regular")
	}
}

func TestCompileE2ECustomStylesheetFonts(t *testing.T) {
	style := "/* url(not-this.ttf) */\n@font-face { font-family: \"Body\"; src: url(serif-regular.ttf); font-weight: 400; font-style: normal; }\n@font-face { font-family: \"Body\"; src: url(\"serif-bold.ttf\"); font-weight: 700; font-style: normal; }\nbody { font-family: \"Body\"; }\n"
	c, err := e2eCompileWith("# Title\n\nText.", &style)
	if err != nil {
		t.Fatalf("custom style failed: %v", err)
	}
	wantStyle := "/* url(not-this.ttf) */\n@font-face { font-family: \"Body\"; src: url(asset:serif-regular); font-weight: 400; font-style: normal; }\n@font-face { font-family: \"Body\"; src: url(asset:serif-bold); font-weight: 700; font-style: normal; }\nbody { font-family: \"Body\"; }"
	if got := e2eSection(t, c.Text, "style"); got != wantStyle {
		t.Errorf("style:\ngot:\n%s\nwant:\n%s", got, wantStyle)
	}
	if got := e2eAssets(c.Text); !slices.Equal(got, []string{"serif-regular", "serif-bold"}) {
		t.Errorf("assets = %v", got)
	}
	doc, res := e2eParseAndLayout(t, c.Text)
	if len(res.Pages) != 1 {
		t.Errorf("pages = %d, want 1", len(res.Pages))
	}
	pdf, err := res.PDF(doc)
	if err != nil {
		t.Fatalf("res.PDF failed: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Errorf("PDF missing %%PDF- header")
	}

	missingStyle := "@font-face { src: url(none.ttf); }"
	if _, err := e2eCompileWith("Text.", &missingStyle); err == nil || !strings.HasPrefix(err.Error(), "`none.ttf`: ") {
		t.Errorf("missing font error = %v", err)
	}
	otherStyle := "@font-face { src: url(OFL.txt); }"
	if _, err := e2eCompileWith("Text.", &otherStyle); err == nil || err.Error() != "`OFL.txt` is not a TrueType or OpenType font" {
		t.Errorf("wrong font error = %v", err)
	}
}

func TestCompileE2EPMDSpecificSyntaxAndErrors(t *testing.T) {
	if got := e2eBody(t, "text\n\n```\n%PMD:end\n\\%PMD:end\n```"); got != "text\n\n```\n\\%PMD:end\n\\\\%PMD:end\n```" {
		t.Errorf("escaped marker in code block = %q", got)
	}
	tilde := "text\n\n~~~ a `b`\nc\n~~~"
	if got := e2eBody(t, tilde); got != tilde {
		t.Errorf("tilde info string = %q", got)
	}
	pipe := "| a |\n|---|\n| `b\\|c` |"
	if got := e2eBody(t, pipe); got != pipe {
		t.Errorf("escaped pipe in code span = %q", got)
	}
	if ns := e2eNotes(t, pipe); len(ns) != 0 {
		t.Errorf("unexpected notes: %v", ns)
	}
	if got := e2eBody(t, "_**a**b**c**_ and *a **b** c*"); got != "_**a**b**c**_ and _a **b** c_" {
		t.Errorf("underscore emphasis = %q", got)
	}
	if got := e2eBody(t, "*a **b** c* and __d__"); got != "*a **b** c* and **d**" {
		t.Errorf("asterisk emphasis = %q", got)
	}
	if got := e2eBody(t, "*a*__*b*__**c**"); got != "_a**b**_**c**" {
		t.Errorf("touching emphasis = %q", got)
	}
	if got := e2eBody(t, "x*a*__*b*__**c**y"); got != "x*a*_**b**_**c**y" {
		t.Errorf("word-bounded touching emphasis = %q", got)
	}
	if got := e2eBody(t, "## Sets {#sets k=\"a {b} c\"}\n\n## GET /users/{id} {.get}"); got != "## Sets {#sets k=\"a {b} c\"}\n\n## GET /users/\\{id} {.get}" {
		t.Errorf("heading braces = %q", got)
	}
	indentedBlank := "- ```\n  a\n     \n  b\n  ```"
	if got := e2eBody(t, indentedBlank); got != indentedBlank {
		t.Errorf("indented blank in code block = %q", got)
	}

	deep := "text\n\n" + strings.Repeat("> ", 33) + "a"
	_, err := e2eCompileWith(deep, nil)
	ce, ok := errors.AsType[*compile.Error](err)
	if !ok {
		t.Fatalf("expected *compile.Error, got %T: %v", err, err)
	}
	if ce.Line == nil || *ce.Line != 3 || !strings.HasSuffix(ce.Text, "[too-deep]") {
		t.Errorf("deep error = %v", ce)
	}

	codePipe := "| a |\n|---|\n| `b\\\\|c` |"
	if got := e2eBody(t, codePipe); got != "| a |\n|---|\n| b\\\\\\|c |" {
		t.Errorf("codePipe = %q", got)
	}
	wantCodePipeNotes := []string{"3: a code span with `\\|` in a table cell is written as text"}
	if got := e2eNotes(t, codePipe); !slices.Equal(got, wantCodePipeNotes) {
		t.Errorf("codePipe notes = %v, want %v", got, wantCodePipeNotes)
	}
}

func TestCompileE2EMarkerLinesKeptOut(t *testing.T) {
	file := e2eMustCompile(t, "![x](marker.svg)").Text
	if !strings.Contains(file, "%PMD:asset marker image/svg+xml base64\n") {
		t.Errorf("marker.svg not embedded as base64:\n%s", file)
	}
	if got := e2ePages(t, file); got != 1 {
		t.Errorf("marker.svg pages = %d, want 1", got)
	}

	style := "body { font-family: \"Body\"; }\n@font-face { font-family: \"Body\"; src: url(serif-regular.ttf); font-weight: 400; font-style: normal; }\n/*\n%PMD:end\n*/"
	c, err := e2eCompileWith("Text.", &style)
	if err != nil {
		t.Fatalf("marked style failed: %v", err)
	}
	if got := e2eSection(t, c.Text, "style"); !strings.HasSuffix(got, "/*\n %PMD:end\n*/") {
		t.Errorf("marked style = %q", got)
	}
	if got := e2ePages(t, c.Text); got != 1 {
		t.Errorf("marked style pages = %d, want 1", got)
	}
}

func TestCompileE2EMarkdownLineMappingAndLayoutError(t *testing.T) {
	md := "---\ntitle: T\n---\n\nOne\n=\n\n* a\n* b\n\n  c\n\n| h |\n|-|\n| d |\n"
	c := e2eMustCompile(t, md)
	lines := strings.Split(c.Text, "\n")
	trace := func(want string) (int, bool) {
		for i, l := range lines {
			if l == want {
				return c.MarkdownLine(i + 1)
			}
		}
		t.Fatalf("line %q not found in:\n%s", want, c.Text)
		return 0, false
	}
	for _, tc := range []struct {
		text string
		want int
		ok   bool
	}{
		{"# One", 5, true},
		{"- a", 8, true},
		{"  c", 11, true},
		{"| d |", 15, true},
		{"title: T", 0, false},
		{"%PMD:style", 0, false},
	} {
		got, ok := trace(tc.text)
		if got != tc.want || ok != tc.ok {
			t.Errorf("MarkdownLine(%q) = (%d, %v), want (%d, %v)", tc.text, got, ok, tc.want, tc.ok)
		}
	}

	// Verify MarkdownLine maps a layout missing-glyph error back to its Markdown line.
	glyphMD := "---\ntitle: T\n---\n\nFirst paragraph.\n\nBad glyph: 漢\n"
	gc := e2eMustCompile(t, glyphMD)
	doc, err := parser.Parse(gc.Text)
	if err != nil {
		t.Fatalf("parser.Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("parser.Check returned %v", errs)
	}
	_, err = layout.Compute(doc)
	pe, ok := errors.AsType[*parser.Error](err)
	if !ok {
		t.Fatalf("expected *parser.Error from layout.Compute, got %T: %v", err, err)
	}
	if pe.Code != "missing-glyph" {
		t.Fatalf("error code = %q, want missing-glyph (%v)", pe.Code, pe)
	}
	mdLine, ok := gc.MarkdownLine(pe.Line)
	if !ok || mdLine != 7 {
		t.Errorf("MarkdownLine(%d) = (%d, %v), want (7, true)", pe.Line, mdLine, ok)
	}
}

func TestCompileE2ECRLFAndEmpty(t *testing.T) {
	c := e2eMustCompile(t, "# A\r\n\r\ntext\r\nmore\r\n\r\n    code\r\n")
	if got := e2eSection(t, c.Text, "body"); got != "# A\n\ntext\nmore\n\n```\ncode\n```" {
		t.Errorf("got %q", got)
	}
	e2eParseAndLayout(t, c.Text)

	empty := e2eMustCompile(t, "")
	if got := e2eSection(t, empty.Text, "body"); got != "" {
		t.Errorf("empty body = %q", got)
	}
	e2eParseAndLayout(t, empty.Text)
}

func TestCompileE2ESpecification(t *testing.T) {
	path := filepath.Join("..", "spec", "SPEC.md")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("specification file %s is not present", path)
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	c := e2eMustCompile(t, string(data))
	if !strings.Contains(c.Text, "\n```\n%PMD-0.1\n\\%PMD:meta\n") {
		t.Errorf("compiled specification missing escaped marker in code block")
	}
	if got := e2ePages(t, c.Text); got <= 5 {
		t.Errorf("specification pages = %d, want > 5", got)
	}
	if got := e2eSection(t, c.Text, "meta"); got != "title: Portable Markdown (PMD) 0.1" {
		t.Errorf("specification meta = %q", got)
	}
}

func e2eScrambled(seed *uint64) string {
	pieces := [...]string{
		"a", "b", "word", " ", " ", " ", "\n", "\n", "\n\n",
		"*", "**", "_", "__", "`", "```", "~~~",
		"[", "]", "(", ")", "![", "](x.test)", "](https://x.test)", "](#a)",
		"[^1]", "[^1]: ", "!", ":", "::", ":::", ":note[",
		"{#a}", "{", "}", "|", "|-|", "\\",
		"#", "# ", "## ", "> ", "- ", "+ ", "* ", "1. ", "12) ",
		"-", "---", "===", "%PMD:", "%PMD:end",
		"<b>", "<!--", "-->", "<br>", "&amp;",
		"    ", "  ", "\t", "é", "\u00a0", "<", "^", "=", "\"", ".",
		"[!NOTE]", "<https://x.test>", "$",
	}
	roll := func(sides int) int {
		*seed ^= *seed << 13
		*seed ^= *seed >> 7
		*seed ^= *seed << 17
		return int(*seed % uint64(sides))
	}
	count := 1 + roll(40)
	var b strings.Builder
	for range count {
		b.WriteString(pieces[roll(len(pieces))])
	}
	return b.String()
}

func TestCompileE2EAnyMarkdownCompiledOrRefused(t *testing.T) {
	seed := uint64(0x2545_f491_4f6c_dd1d)
	var compiled, refused int
	known := [...]string{"emphasis is nested", "[duplicate-id]", "image `"}

	for round := range 1500 {
		markdown := e2eScrambled(&seed)
		done, err := e2eCompileWith(markdown, nil)
		if err == nil {
			doc, perr := parser.Parse(done.Text)
			if perr != nil {
				t.Fatalf("round %d: parser.Parse failed: %v\n%s", round, perr, markdown)
			}
			if errs := parser.Check(doc); len(errs) != 0 {
				t.Fatalf("round %d: parser.Check failed: %v\n%s", round, errs, markdown)
			}
			compiled++
			continue
		}
		ce, ok := errors.AsType[*compile.Error](err)
		if !ok {
			t.Fatalf("round %d: expected *compile.Error, got %T: %v\n%s", round, err, err, markdown)
		}
		matched := slices.ContainsFunc(known[:], func(k string) bool {
			return strings.Contains(ce.Text, k)
		})
		if !matched || ce.Line == nil {
			t.Fatalf("round %d: unexpected error %v\n%s", round, ce, markdown)
		}
		refused++
	}
	if compiled <= 1200 {
		t.Errorf("compiled = %d, refused = %d; want compiled > 1200", compiled, refused)
	}
}
