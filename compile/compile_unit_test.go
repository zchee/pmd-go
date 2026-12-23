package compile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testChartSVG = "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\">\n  <rect width=\"10\" height=\"10\"/>\n</svg>\n"

func testLoad(origin Origin, path string) ([]byte, error) {
	switch {
	case origin == OriginMarkdown && (path == "chart.svg" || path == "img/my chart.svg"):
		return []byte(testChartSVG), nil
	case origin == OriginMarkdown && path == "marker.svg":
		return []byte(strings.Replace(testChartSVG, "</svg>", "<!--\n%PMD:end\n-->\n</svg>", 1)), nil
	case origin == OriginMarkdown && path == "dot.png":
		return []byte("\x89PNG\r\n\x1a\n"), nil
	case origin == OriginMarkdown && path == "notes.txt":
		return []byte("notes"), nil
	case origin == OriginStyle:
		return os.ReadFile(filepath.Join("fonts", path))
	default:
		return nil, errors.New("no such file")
	}
}

func compileWith(markdown string, style *string) (*Compiled, error) {
	return Compile(markdown, Sources{Style: style, Load: testLoad})
}

func mustCompile(t *testing.T, markdown string) *Compiled {
	t.Helper()
	c, err := compileWith(markdown, nil)
	if err != nil {
		t.Fatalf("Compile(%q) failed: %v", markdown, err)
	}
	return c
}

func pmdSection(t *testing.T, file, name string) string {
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

func compiledBody(t *testing.T, markdown string) string {
	t.Helper()
	return pmdSection(t, mustCompile(t, markdown).Text, "body")
}

func compiledNotes(t *testing.T, markdown string) []string {
	t.Helper()
	ns := mustCompile(t, markdown).Notes
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = fmt.Sprintf("%d: %s", n.Line, n.Text)
	}
	return out
}

func compiledAssets(file string) []string {
	var out []string
	for line := range strings.SplitSeq(file, "\n") {
		if rest, ok := strings.CutPrefix(line, "%PMD:asset "); ok {
			id, _, _ := strings.Cut(rest, " ")
			out = append(out, id)
		}
	}
	return out
}

func TestLooseFormsNormalized(t *testing.T) {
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
		{"[a][r] [r] [b](<https://x.test/a b> 'title')\n\n[r]: https://x.test/r", "[a](https://x.test/r) [r](https://x.test/r) [b](https://x.test/a%20b \"title\")"},
		{"<https://x.test> <a@x.test>", "<https://x.test> <a@x.test>"},
		{"a | b\n-|:-:\n1 | 2 | 3\n4", "| a | b |\n|---|:-:|\n| 1 | 2 |\n| 4 |  |"},
		{"&copy; &amp; &#8212; AT&T", "© & — AT&T"},
		{"# A {#top .wide lang=en}\n\nB {#b}\n===", "# A {#top .wide lang=en}\n\n# B {#b}"},
		{"### GET /users/{id}\n\n# Set {a, b}\n\n# C \\{#c}", "### GET /users/\\{id}\n\n# Set \\{a, b}\n\n# C \\{#c}"},
		{"> [!NOTE]\n> Mind it.\n\n> [!CAUTION]\n> Hot.", "::: note\nMind it.\n:::\n\n::: note {.caution}\nHot.\n:::"},
	}
	for _, tc := range cases {
		if got := compiledBody(t, tc[0]); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
	}
}

func TestMarkupEscapedInCompiledBody(t *testing.T) {
	cases := [][2]string{
		{":::\n:: note\n:x[y] :page{of=a}", "\\:::\n\\:: note\n\\:x[y] \\:page{of=a}"},
		{"%PMD:end", "\\%PMD:end"},
		{"| a |\n|---|\n| < |", "| a |\n|---|\n| < |"},
		{"\\# a\n\\- b\n1\\. c\n\\> d\n\\| e", "\\# a\n\\- b\n1\\. c\n\\> d\n\\| e"},
		{"a\\*b\\* \\[c\\](d) \\`e\\`", "a\\*b\\* [c\\](d) \\`e\\`"},
		{"$b$ H^2^O [^none]", "$b$ H^2^O [^none]"},
		{"- [ ] a\n- [x] b", "- [ ] a\n- [x] b"},
	}
	for _, tc := range cases {
		if got := compiledBody(t, tc[0]); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
	}
}

func TestStrikethroughCompilation(t *testing.T) {
	cases := [][2]string{
		{"Was ~~20~~ now ~15~.", "Was ~~20~~ now ~~15~~."},
		{"~~*a* and `b`~~", "~~*a* and `b`~~"},
		{"| a |\n|---|\n| ~~b~~ |", "| a |\n|---|\n| ~~b~~ |"},
		{"a ~ b ~~~ c", `a \~ b \~\~\~ c`},
		{`about \~5 and ~~~~`, `about \~5 and \~\~\~\~`},
		{"H~2~O", `H\~2\~O`},
	}
	for _, tc := range cases {
		if got := compiledBody(t, tc[0]); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
		if ns := compiledNotes(t, tc[0]); len(ns) != 0 {
			t.Errorf("markdown %q: unexpected notes %v", tc[0], ns)
		}
	}
	_, err := compileWith("a~~!b~~", nil)
	if err == nil {
		t.Fatal("expected error for a~~!b~~")
	}
	ce := err.(*Error)
	if ce.Line == nil || *ce.Line != 1 || !strings.Contains(ce.Text, "struck text starts or ends") {
		t.Errorf("unexpected error: %v", ce)
	}
}

func TestTaskListCompilation(t *testing.T) {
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
		{"- [-] a\n- [ ]b", "- [-] a\n- [ ]b"},
		{`- \[ ] a`, `- \[ ] a`},
		{"-\n  [x] a", `- \[x] a`},
	}
	for _, tc := range cases {
		if got := compiledBody(t, tc[0]); got != tc[1] {
			t.Errorf("markdown %q:\ngot:  %q\nwant: %q", tc[0], got, tc[1])
		}
		if ns := compiledNotes(t, tc[0]); len(ns) != 0 {
			t.Errorf("markdown %q: unexpected notes %v", tc[0], ns)
		}
	}
	named := "- [x] a\n\n[x]: https://a.example/"
	if got := compiledBody(t, named); got != "- [x] a" {
		t.Errorf("got %q", got)
	}
	if ns := compiledNotes(t, named); len(ns) != 1 {
		t.Errorf("expected 1 note, got %v", ns)
	}
}

func TestBareAddressesLinkedAndNoted(t *testing.T) {
	md := "See https://a.example/b, www.a.example and me@a.example.\n\n| a |\n|---|\n| (http://a.example) |"
	want := "See <https://a.example/b>, [www.a.example](http://www.a.example) and <me@a.example>.\n\n| a |\n|---|\n| (<http://a.example>) |"
	if got := compiledBody(t, md); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"1: the address `https://a.example/b` is written as a link",
		"1: the address `www.a.example` is written as a link",
		"1: the address `me@a.example` is written as a link",
		"5: the address `http://a.example` is written as a link",
	}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	noLink := "a*https://a.example*b"
	if got := compiledBody(t, noLink); got != noLink {
		t.Errorf("got %q", got)
	}
	if ns := compiledNotes(t, noLink); len(ns) != 0 {
		t.Errorf("unexpected notes: %v", ns)
	}
}

func TestFootnotes(t *testing.T) {
	md := "Said[^1] and done[^a b].\n\n[^1]: By *whom*.\n\n    And when.\n\n[^a b]:\n    - a list"
	want := "Said[\\[1\\]](#fn-1) and done[\\[a b\\]](#fn-a-b).\n\n::: footnote {#fn-1}\n[1] By *whom*.\n\nAnd when.\n:::\n\n::: footnote {#fn-a-b}\n[a b]\n\n- a list\n:::"
	if got := compiledBody(t, md); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestHTMLCommentsAndBreaks(t *testing.T) {
	md := "a<br>b <!-- c --> <b>d</b>\n\n<!-- e -->\n\n<div>\nf\n</div>"
	if got := compiledBody(t, md); got != "a\\\nb  \\<b>d\\</b>\n\n\\<div>\nf\n\\</div>" {
		t.Errorf("got %q", got)
	}
	wantNotes := []string{
		"1: a comment in HTML is left out",
		"1: HTML is kept as the text it is",
		"3: a comment in HTML is left out",
		"5: HTML is kept as the text it is",
	}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
}

func TestUnclosedFences(t *testing.T) {
	md := "> ```\n> a\n\nb\n\n```\nc\n```\n\n~~~~ sh\nd\n~~~\n\n"
	want := "> ```\n> a\n> ```\n\nb\n\n```\nc\n```\n\n```sh\nd\n~~~\n\n```"
	if got := compiledBody(t, md); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"1: a code block with no closing line is closed after line 2",
		"10: a code block with no closing line is closed after line 13",
	}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
}

func TestDefinitionsLeftOut(t *testing.T) {
	md := "See [the spec][SPEC] and [c  d][].\n\n[spec]: to:spec\n[Spec]: to:other\n[old]: to:old \"t\"\n[C D]:\n  to:c\n\n- [c d]: to:third\n  [spec]: to:fourth\n"
	if got := compiledBody(t, md); got != "See [the spec](to:spec) and [c  d](to:c).\n\n-" {
		t.Errorf("got %q", got)
	}
	wantNotes := []string{
		"4: a second definition of a name is left out",
		"5: a definition that no link and no image names is left out",
		"9: a second definition of a name is left out",
		"10: a second definition of a name is left out",
	}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	if ns := compiledNotes(t, "[a] and [x][B]\n\n[a]: to:a\n[b]: to:b"); len(ns) != 0 {
		t.Errorf("unexpected notes: %v", ns)
	}
}

func TestUnevenTableRows(t *testing.T) {
	md := "| Item | Qty | Price |\n|:--|--:|--:|\n| Paper | 2 |\n| Ink | 1 | 9.00 | extra |\n| Pens | 3 | 4.50 |\n"
	want := "| Item | Qty | Price |\n|:--|--:|--:|\n| Paper | 2 |  |\n| Ink | 1 | 9.00 |\n| Pens | 3 | 4.50 |"
	if got := compiledBody(t, md); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	wantNotes := []string{
		"3: a table row with fewer cells than the table has columns is filled with empty cells",
		"4: a table row with more cells than the table has columns is cut: the cells that have no column are left out",
	}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Errorf("notes = %v, want %v", got, wantNotes)
	}
	// Bare table only at paragraph start.
	if got := compiledBody(t, "Sizes:\nItem | Qty\n--- | --:\n"); got != "Sizes:\nItem | Qty\n\\--- | --:" {
		t.Errorf("got %q", got)
	}
}

func TestFrontMatter(t *testing.T) {
	md := "---\ntitle: \"On: colons\"\nauthors: [Ada, 'Charles B.']\nkeywords:\n  - one\n  - two\ndate: 2026-12-12\nlang: en\nCustom_Key: yes\n---\n\n# Not the title\n"
	file := mustCompile(t, md).Text
	wantMeta := "title: On: colons\nauthor: Ada\nauthor: Charles B.\nkeyword: one\nkeyword: two\ndate: 2026-12-12\nlang: en\ncustom-key: yes"
	if got := pmdSection(t, file, "meta"); got != wantMeta {
		t.Errorf("meta:\ngot:\n%s\nwant:\n%s", got, wantMeta)
	}
	if got := pmdSection(t, file, "body"); got != "# Not the title" {
		t.Errorf("body = %q", got)
	}
	if ns := compiledNotes(t, md); len(ns) != 0 {
		t.Errorf("unexpected notes: %v", ns)
	}

	folded := "---\ntitle: T\ndescription: >\n  A long\n  \"text\": here.\nsummary: |- # kept\n  One\n  two\nabstract: >\n  One\n\n  two\nlang: en\n---\ntext"
	if got := pmdSection(t, mustCompile(t, folded).Text, "meta"); got != "title: T\ndescription: A long \"text\": here.\nsummary: One two\nabstract: One two\nlang: en" {
		t.Errorf("folded meta = %q", got)
	}
	wantNotes := []string{
		"6: the lines of `summary` are one line in its entry, with a space between them",
		"9: the lines of `abstract` are one line in its entry, with a space between them",
	}
	if got := compiledNotes(t, folded); !slices.Equal(got, wantNotes) {
		t.Errorf("folded notes = %v, want %v", got, wantNotes)
	}

	bad := "---\ndate: 12 December 2026\ntitle: A\ntitle: B\nnested:\n  key: value\n9lives: no\n---\ntext"
	if got := pmdSection(t, mustCompile(t, bad).Text, "meta"); got != "title: A" {
		t.Errorf("bad meta = %q", got)
	}
	wantBad := []string{
		"2: `date: 12 December 2026` is not a meta entry that PMD holds: it is left out",
		"4: a file has one `title`: this one is left out",
		"6: this line of the front matter is not `key: value`: it is left out",
		"7: `9lives: no` is not a meta entry that PMD holds: it is left out",
	}
	if got := compiledNotes(t, bad); !slices.Equal(got, wantBad) {
		t.Errorf("bad notes = %v, want %v", got, wantBad)
	}
}

func TestImagesAndStyles(t *testing.T) {
	md := "![A chart](chart.svg) ![Again](chart.svg \"title\")\n\n![Spaced](img/my%20chart.svg) ![](dot.png)"
	file := mustCompile(t, md).Text
	if got := pmdSection(t, file, "body"); got != "![A chart](asset:chart) ![Again](asset:chart \"title\")\n\n![Spaced](asset:my-chart) ![](asset:dot)" {
		t.Errorf("body = %q", got)
	}
	if got := compiledAssets(file); !slices.Equal(got, []string{"chart", "my-chart", "dot", "serif-regular"}) {
		t.Errorf("assets = %v", got)
	}
	if got := pmdSection(t, file, "asset dot image/png base64"); got != "iVBORw0KGgo=" {
		t.Errorf("png base64 = %q", got)
	}
	if _, err := compileWith("text\n\n![x](missing.png)", nil); err == nil || err.Error() != "3: image `missing.png`: no such file" {
		t.Errorf("missing error = %v", err)
	}
	if _, err := compileWith("![x](notes.txt)", nil); err == nil || err.Error() != "1: image `notes.txt` is not a PNG, JPEG or SVG image" {
		t.Errorf("wrong type error = %v", err)
	}

	faces := func(m string) string {
		return strings.Join(compiledAssets(mustCompile(t, m).Text), " ")
	}
	if got := faces("Plain text."); got != "serif-regular" {
		t.Errorf("plain faces = %q", got)
	}
	if got := faces("Some *emphasis*."); got != "serif-regular serif-italic" {
		t.Errorf("italic faces = %q", got)
	}
	if got := faces("# A *heading*"); got != "serif-regular serif-bold serif-bold-italic" {
		t.Errorf("heading faces = %q", got)
	}
	if got := faces("***Both***, `code`."); got != "serif-regular serif-bold-italic mono-regular" {
		t.Errorf("both+code faces = %q", got)
	}

	custom := "/* url(not-this.ttf) */\n@font-face { font-family: \"Body\"; src: url(serif-regular.ttf); font-weight: 400; font-style: normal; }\n@font-face { font-family: \"Body\"; src: url(\"serif-bold.ttf\"); font-weight: 700; font-style: normal; }\nbody { font-family: \"Body\"; }\n"
	c, err := compileWith("# Title\n\nText.", &custom)
	if err != nil {
		t.Fatalf("custom style failed: %v", err)
	}
	if got := compiledAssets(c.Text); !slices.Equal(got, []string{"serif-regular", "serif-bold"}) {
		t.Errorf("custom assets = %v", got)
	}
	// %PMD: line inside stylesheet comment gets space-indented.
	markedStyle := "body { font-family: \"Body\"; }\n/*\n%PMD:end\n*/"
	c2, err := compileWith("Text.", &markedStyle)
	if err != nil {
		t.Fatalf("marked style failed: %v", err)
	}
	if got := pmdSection(t, c2.Text, "style"); !strings.HasSuffix(got, "/*\n %PMD:end\n*/") {
		t.Errorf("style = %q", got)
	}
	// SVG containing %PMD: is embedded as base64.
	if got := mustCompile(t, "![x](marker.svg)").Text; !strings.Contains(got, "%PMD:asset marker image/svg+xml base64\n") {
		t.Errorf("marker.svg not base64-encoded")
	}
}

func TestHeadingAnchorsAndLineTracing(t *testing.T) {
	md := "# Getting started\n\n## Getting started\n\n## Named {#here}\n\n## Unlinked\n\n[one](#getting-started) [two](#getting-started-1) [three](#here) [four](#nowhere) [five](other.md) [six](#)"
	want := "# Getting started {#getting-started}\n\n## Getting started {#getting-started-1}\n\n## Named {#here}\n\n## Unlinked\n\n[one](#getting-started) [two](#getting-started-1) [three](#here) four five six"
	if got := compiledBody(t, md); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	traceMD := "---\ntitle: T\n---\n\nOne\n=\n\n* a\n* b\n\n  c\n\n| h |\n|-|\n| d |\n"
	c := mustCompile(t, traceMD)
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
}

func TestCRLFAndEmpty(t *testing.T) {
	if got := compiledBody(t, "# A\r\n\r\ntext\r\nmore\r\n\r\n    code\r\n"); got != "# A\n\ntext\nmore\n\n```\ncode\n```" {
		t.Errorf("got %q", got)
	}
	if got := compiledBody(t, ""); got != "" {
		t.Errorf("empty = %q", got)
	}
}
