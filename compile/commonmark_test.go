package compile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func loadCommonMarkExamples(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "commonmark", "examples.txt"))
	if err != nil {
		t.Fatalf("read examples.txt: %v", err)
	}
	fence := strings.Repeat("`", 32)
	var examples []string
	var buf strings.Builder
	inExample := false
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case !inExample && line == fence+" example":
			inExample = true
			buf.Reset()
		case inExample && line == fence:
			examples = append(examples, buf.String())
			inExample = false
		case inExample:
			buf.WriteString(strings.ReplaceAll(line, "→", "\t"))
			buf.WriteByte('\n')
		}
	}
	if inExample {
		t.Fatal("unclosed example in examples.txt")
	}
	return examples
}

func TestCommonMarkExamplesCompileOrRefuse(t *testing.T) {
	examples := loadCommonMarkExamples(t)
	if len(examples) != 652 {
		t.Fatalf("got %d examples, want 652", len(examples))
	}
	noLoad := func(Origin, string) ([]byte, error) {
		return nil, os.ErrNotExist
	}
	compiled, refused := 0, 0
	for i, ex := range examples {
		c, err := Compile(ex, Sources{Load: noLoad})
		if err != nil {
			refused++
			continue
		}
		compiled++
		doc, perr := parser.Parse(c.Text)
		if perr != nil {
			t.Fatalf("example %d produced unparseable PMD: %v\nmarkdown:\n%s\npmd:\n%s", i+1, perr, ex, c.Text)
		}
		if errs := parser.Check(doc); len(errs) > 0 {
			t.Fatalf("example %d produced invalid PMD: %v\nmarkdown:\n%s\npmd:\n%s", i+1, errs[0], ex, c.Text)
		}
	}
	t.Logf("CommonMark 652 examples: %d compiled, %d refused", compiled, refused)
}

type dice uint64

func (d *dice) roll(sides int) int {
	*d ^= *d << 13
	*d ^= *d >> 7
	*d ^= *d << 17
	return int(uint64(*d) % uint64(sides))
}

func (d *dice) pick(from []string) string {
	return from[d.roll(len(from))]
}

func scrambledMarkdown(seed *dice) string {
	pieces := []string{
		"a", "b", "word", " ", " ", " ", "\n", "\n", "\n\n",
		"*", "**", "_", "__", "`", "```", "~~~", "[", "]", "(", ")",
		"![", "](x.test)", "](https://x.test)", "](#a)", "[^1]", "[^1]: ",
		"!", ":", "::", ":::", ":note[", "{#a}", "{", "}", "|", "|-|",
		"\\", "#", "# ", "## ", "> ", "- ", "+ ", "* ", "1. ", "12) ",
		"-", "---", "===", "%PMD:", "%PMD:end", "<b>", "<!--", "-->",
		"<br>", "&amp;", "    ", "  ", "\t", "é", "\u00a0", "<", "^",
		"=", "\"", ".", "[!NOTE]", "<https://x.test>", "$",
	}
	count := 1 + seed.roll(40)
	var b strings.Builder
	for range count {
		b.WriteString(seed.pick(pieces))
	}
	return b.String()
}

func TestScrambledMarkdown(t *testing.T) {
	seed := dice(0x2545_f491_4f6c_dd1d)
	compiled, refused := 0, 0
	for round := range 1500 {
		md := scrambledMarkdown(&seed)
		c, err := compileWith(md, nil)
		if err != nil {
			ce, ok := err.(*Error)
			if !ok || ce.Line == nil {
				t.Fatalf("round %d: unexpected error %T %v\nmarkdown:\n%q", round, err, err, md)
			}
			refused++
			continue
		}
		doc, perr := parser.Parse(c.Text)
		if perr != nil {
			t.Fatalf("round %d: unparseable PMD: %v\nmarkdown:\n%q", round, perr, md)
		}
		if errs := parser.Check(doc); len(errs) > 0 {
			t.Fatalf("round %d: invalid PMD: %v\nmarkdown:\n%q", round, errs[0], md)
		}
		compiled++
	}
	t.Logf("scrambled 1500: %d compiled, %d refused", compiled, refused)
	if compiled < 1200 {
		t.Fatalf("too few compiled: %d compiled, %d refused", compiled, refused)
	}
}

func TestRandomTidyTreeRoundTrips(t *testing.T) {
	d := dice(0x9e37_79b9_7f4a_7c15)
	textPieces := []string{
		"a", "b", "word", " ", " ", " ", "*", "**", "`", "```", "[", "]", "(", ")",
		"!", ":", "::", ":::", "note", "{", "}", "{#a}", "|", "\\", "#", "# ",
		"> ", "- ", "+ ", "1. ", "12.", "-", "---", "%PMD:", "<", "^", "_", "~~",
		"~", "é", "\u00a0", "\t", "=", "\"", ".", "&", "&amp;", "&#", "1;", ";",
		"[ ]", "[x]",
	}
	randText := func() string {
		var b strings.Builder
		for range 1 + d.roll(6) {
			b.WriteString(d.pick(textPieces))
		}
		return b.String()
	}
	randTitle := func() string {
		if d.roll(3) == 0 {
			return randText()
		}
		return ""
	}
	randAttrs := func() parser.Attrs {
		var a parser.Attrs
		if d.roll(3) == 0 {
			a.HasID = true
			a.ID = "id-" + string(rune('a'+d.roll(26)))
		}
		if d.roll(4) == 0 {
			a.Classes = []string{"wide"}
		}
		if d.roll(4) == 0 {
			a.Pairs = []parser.Entry{{Key: "key", Value: strings.ReplaceAll(randText(), "\n", "")}}
		}
		return a
	}
	var randInlines func(depth int) []parser.Inline
	randInlines = func(depth int) []parser.Inline {
		var out []parser.Inline
		for range d.roll(5) {
			kinds := 13
			if depth == 0 {
				kinds = 4
			}
			switch d.roll(kinds) {
			case 0, 1:
				out = append(out, parser.Inline{Kind: parser.InlineText, Text: randText()})
			case 2:
				out = append(out, parser.Inline{Kind: parser.InlineCode, Text: randText()})
			case 3:
				out = append(out, parser.Inline{Kind: parser.InlineSoftBreak})
			case 4:
				out = append(out, parser.Inline{Kind: parser.InlineHardBreak})
			case 5, 6, 7, 8:
				k := parser.InlineEmph
				if d.roll(2) == 1 {
					k = parser.InlineStrong
				}
				out = append(out, parser.Inline{Kind: k, Content: randInlines(depth - 1)})
			case 9, 10:
				out = append(out, parser.Inline{Kind: parser.InlineStrike, Content: randInlines(depth - 1)})
			case 11:
				out = append(out, parser.Inline{Kind: parser.InlineLink, Target: "https://x.test/" + randText(), Title: randTitle(), Content: randInlines(depth - 1)})
			default:
				out = append(out, parser.Inline{Kind: parser.InlineImage, Target: "asset:logo", Title: randTitle(), Alt: randText()})
			}
		}
		return out
	}
	var randBlocks func(depth int) []parser.Block
	var randBlock func(depth int) parser.Block
	randBlock = func(depth int) parser.Block {
		kinds := 9
		if depth == 0 {
			kinds = 5
		}
		switch d.roll(kinds) {
		case 0, 1:
			return parser.Block{Kind: parser.BlockParagraph, Content: randInlines(3)}
		case 2:
			return parser.Block{Kind: parser.BlockHeading, Level: uint8(1 + d.roll(6)), Attrs: randAttrs(), Content: randInlines(2)}
		case 3:
			lines := make([]string, d.roll(4))
			for i := range lines {
				lines[i] = randText()
			}
			return parser.Block{Kind: parser.BlockCode, Info: d.pick([]string{"", "rust", "a b", `a\+b &amp; c\\`}), Text: strings.Join(lines, "\n")}
		case 4:
			cols := 1 + d.roll(3)
			makeRow := func() parser.TableRow {
				cells := make([]parser.Cell, cols)
				for i := range cols {
					cells[i] = parser.Cell{Content: randInlines(2)}
				}
				return parser.TableRow{Cells: cells}
			}
			align := make([]parser.Align, cols)
			rows := make([]parser.TableRow, d.roll(3))
			for i := range rows {
				rows[i] = makeRow()
			}
			return parser.Block{Kind: parser.BlockTable, Align: align, Head: []parser.TableRow{makeRow()}, Rows: rows}
		case 5:
			return parser.Block{Kind: parser.BlockQuote, Children: randBlocks(depth - 1)}
		case 6, 7:
			starts := []struct {
				has bool
				val uint64
			}{{false, 0}, {true, 1}, {true, 7}}
			st := starts[d.roll(3)]
			items := make([][]parser.Block, 1+d.roll(3))
			for i := range items {
				items[i] = randBlocks(depth - 1)
			}
			var ticked []*bool
			if d.roll(3) == 0 {
				hasAny := false
				ticked = make([]*bool, len(items))
				for i := range items {
					switch d.roll(3) {
					case 1:
						v := false
						ticked[i] = &v
						hasAny = true
					case 2:
						v := true
						ticked[i] = &v
						hasAny = true
					}
				}
				if !hasAny {
					ticked = nil
				}
			}
			return parser.Block{Kind: parser.BlockList, HasStart: st.has, Start: st.val, Items: items, Ticked: ticked}
		default:
			return parser.Block{Kind: parser.BlockDirective, Name: d.pick([]string{"note", "figure"}), Attrs: randAttrs(), Children: randBlocks(depth - 1)}
		}
	}
	randBlocks = func(depth int) []parser.Block {
		out := make([]parser.Block, 1+d.roll(4))
		for i := range out {
			out[i] = randBlock(depth)
		}
		return out
	}

	written, nested, beside, struck, other := 0, 0, 0, 0, 0
	for range 1000 {
		blocks := Tidy(randBlocks(2))
		text, uw := WriteBody(blocks)
		if uw == nil {
			got := parseBodyBare(t, text)
			if !blocksEqual(got, Bare(blocks)) {
				t.Fatalf("round-trip mismatch:\n%s", text)
			}
			written++
			continue
		}
		switch {
		case strings.HasPrefix(uw.Reason, "emphasis is nested"):
			nested++
		case strings.HasPrefix(uw.Reason, "emphasis starts or ends"):
			beside++
		case strings.HasPrefix(uw.Reason, "struck text starts or ends"):
			struck++
		default:
			other++
		}
	}
	t.Logf("tidy 1000: written=%d nested=%d beside=%d struck=%d other=%d", written, nested, beside, struck, other)
	if written < 700 {
		t.Fatalf("too few random tidy trees written: %d", written)
	}
}
