package compile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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

func pmdFile(markdown string) string {
	body := strings.TrimSuffix(markdown, "\n")
	return "%PMD-0.1\n%PMD:meta\ntitle: -\n%PMD:body\n" + body + "\n%PMD:end\n"
}

func loadCommonMarkReadings(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "commonmark", "readings.txt"))
	if err != nil {
		t.Fatalf("read readings.txt: %v", err)
	}
	var readings []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		numStr, rest, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("malformed reading line: %q", line)
		}
		num, err := strconv.Atoi(numStr)
		if err != nil || num != len(readings)+1 {
			t.Fatalf("unexpected reading index in line %q (want %d)", line, len(readings)+1)
		}
		readings = append(readings, rest)
	}
	return readings
}

func outlineQuoted(text string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		"\n", `\n`,
		"\t", `\t`,
		`"`, `\"`,
	)
	return `"` + r.Replace(text) + `"`
}

func outlineTitled(target, title string) string {
	if title == "" {
		return outlineQuoted(target)
	}
	return outlineQuoted(target) + " " + outlineQuoted(title)
}

func outlineFlush(out, text *strings.Builder) {
	if text.Len() > 0 {
		out.WriteByte('t')
		out.WriteString(outlineQuoted(text.String()))
		out.WriteByte(' ')
		text.Reset()
	}
}

func outlineAlign(align []parser.Align) string {
	parts := make([]string, len(align))
	for i, a := range align {
		switch a {
		case parser.AlignNone:
			parts[i] = "none"
		case parser.AlignLeft:
			parts[i] = "left"
		case parser.AlignCenter:
			parts[i] = "center"
		case parser.AlignRight:
			parts[i] = "right"
		}
	}
	return strings.Join(parts, ",")
}

func outlineBlocks(blocks []parser.Block) string {
	var out strings.Builder
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockHeading:
			fmt.Fprintf(&out, "h%d[ %s] ", b.Level, outlineInlines(b.Content))
		case parser.BlockParagraph:
			fmt.Fprintf(&out, "p[ %s] ", outlineInlines(b.Content))
		case parser.BlockCode:
			fmt.Fprintf(&out, "code(%s)[ ", outlineQuoted(b.Info))
			if b.Text != "" {
				fmt.Fprintf(&out, "t%s ", outlineQuoted(b.Text+"\n"))
			}
			out.WriteString("] ")
		case parser.BlockQuote:
			fmt.Fprintf(&out, "quote[ %s] ", outlineBlocks(b.Children))
		case parser.BlockList:
			if b.HasStart {
				fmt.Fprintf(&out, "ol%d[ ", b.Start)
			} else {
				out.WriteString("ul[ ")
			}
			for j, item := range b.Items {
				said := ""
				if checked, ok := parser.TickedAt(b.Ticked, j); ok {
					if checked {
						said = "ticked "
					} else {
						said = "box "
					}
				}
				fmt.Fprintf(&out, "item[ %s%s] ", said, outlineBlocks(item))
			}
			out.WriteString("] ")
		case parser.BlockTable:
			fmt.Fprintf(&out, "table(%s)[ ", outlineAlign(b.Align))
			for _, g := range []struct {
				name string
				rows []parser.TableRow
			}{{"head", b.Head}, {"row", b.Rows}} {
				for _, row := range g.rows {
					fmt.Fprintf(&out, "%s[ ", g.name)
					for _, cell := range row.Cells {
						fmt.Fprintf(&out, "cell[ %s] ", outlineInlines(cell.Content))
					}
					out.WriteString("] ")
				}
			}
			out.WriteString("] ")
		case parser.BlockRule:
			out.WriteString("hr ")
		case parser.BlockHTML:
			fmt.Fprintf(&out, "htmlblock[ html%s ] ", outlineQuoted(b.Text+"\n"))
		case parser.BlockDirective:
			out.WriteString("directive ")
		}
	}
	return out.String()
}

func outlineInlines(content []parser.Inline) string {
	var out, text strings.Builder
	for i := range content {
		in := &content[i]
		switch in.Kind {
		case parser.InlineText:
			text.WriteString(in.Text)
		case parser.InlineSoftBreak:
			text.WriteByte('\n')
		default:
			outlineFlush(&out, &text)
			switch in.Kind {
			case parser.InlineCode:
				fmt.Fprintf(&out, "c%s ", outlineQuoted(in.Text))
			case parser.InlineHardBreak:
				out.WriteString("br ")
			case parser.InlineHTML:
				fmt.Fprintf(&out, "html%s ", outlineQuoted(in.Text))
			case parser.InlineEmph:
				fmt.Fprintf(&out, "em[ %s] ", outlineInlines(in.Content))
			case parser.InlineStrong:
				fmt.Fprintf(&out, "strong[ %s] ", outlineInlines(in.Content))
			case parser.InlineStrike:
				fmt.Fprintf(&out, "del[ %s] ", outlineInlines(in.Content))
			case parser.InlineLink:
				fmt.Fprintf(&out, "a(%s)[ %s] ", outlineTitled(in.Target, in.Title), outlineInlines(in.Content))
			case parser.InlineImage:
				fmt.Fprintf(&out, "img(%s)[ ", outlineTitled(in.Target, in.Title))
				if in.Alt != "" {
					fmt.Fprintf(&out, "t%s ", outlineQuoted(in.Alt))
				}
				out.WriteString("] ")
			default:
				out.WriteString("directive ")
			}
		}
	}
	outlineFlush(&out, &text)
	return out.String()
}

func TestCommonMarkExamplesMatchReadings(t *testing.T) {
	examples := loadCommonMarkExamples(t)
	readings := loadCommonMarkReadings(t)
	if len(examples) != len(readings) {
		t.Fatalf("examples=%d readings=%d", len(examples), len(readings))
	}
	for i, ex := range examples {
		want := readings[i]
		doc, err := parser.Parse(pmdFile(ex))
		var got string
		if err != nil {
			if pe, ok := err.(*parser.Error); ok {
				got = "refused " + pe.Code
			} else {
				t.Fatalf("example %d: unexpected error %T: %v", i+1, err, err)
			}
		} else {
			got = "same"
			if errs := parser.Check(doc); len(errs) > 0 {
				got += " " + errs[0].Code
			}
			// Cross-check against compile's block parser in PMD mode.
			body := strings.TrimSuffix(ex, "\n") + "\n"
			res := parseBlocks(body, 5, parseMode{
				pmdMode:     true,
				gfmTables:   true,
				gfmStrike:   true,
				gfmTasklist: true,
			})
			if res.err != nil {
				t.Errorf("example %d: compile parseBlocks error: %v\nmarkdown: %q", i+1, res.err, ex)
			} else {
				gotParser := outlineBlocks(doc.Body)
				gotCompile := outlineBlocks(res.blocks)
				if gotParser != gotCompile {
					t.Errorf("example %d: outline mismatch\n  markdown: %q\n  parser:   %s\n  compile:  %s", i+1, ex, gotParser, gotCompile)
				}
			}
		}
		if got != want {
			t.Errorf("example %d: reading = %q, want %q\n  markdown: %q", i+1, got, want, ex)
		}
	}
}

func startsWithATag(blocks []parser.Block) bool {
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockParagraph:
			if len(b.Content) == 1 && b.Content[0].Kind == parser.InlineHTML {
				return true
			}
			if len(b.Content) >= 2 && b.Content[0].Kind == parser.InlineHTML &&
				(b.Content[1].Kind == parser.InlineSoftBreak || b.Content[1].Kind == parser.InlineHardBreak) {
				return true
			}
		case parser.BlockQuote, parser.BlockDirective:
			if startsWithATag(b.Children) {
				return true
			}
		case parser.BlockList:
			for _, item := range b.Items {
				if startsWithATag(item) {
					return true
				}
			}
		}
	}
	return false
}

func TestCommonMarkExamplesRoundTrip(t *testing.T) {
	examples := loadCommonMarkExamples(t)
	read, tags := 0, 0
	for i, ex := range examples {
		doc, err := parser.Parse(pmdFile(ex))
		if err != nil {
			continue
		}
		read++
		text, err := WriteBody(doc.Body)
		if err != nil {
			if startsWithATag(doc.Body) {
				tags++
				continue
			}
			if uw, ok := errors.AsType[*Unwritable](err); ok {
				t.Errorf("example %d: read and not written (%s)\n  markdown: %q", i+1, uw.Reason, ex)
			} else {
				t.Errorf("example %d: read and not written (%v)\n  markdown: %q", i+1, err, ex)
			}
			continue
		}
		again, err := parser.Parse(pmdFile(text))
		if err != nil {
			t.Errorf("example %d: re-parse failed: %v\n  markdown: %q\n  written:  %q", i+1, err, ex, text)
			continue
		}
		if outlineBlocks(again.Body) != outlineBlocks(doc.Body) {
			t.Errorf("example %d: round-trip mismatch\n  markdown: %q\n  written:  %q\n  want: %s\n  got:  %s",
				i+1, ex, text, outlineBlocks(doc.Body), outlineBlocks(again.Body))
		}
	}
	t.Logf("CommonMark round-trip: read=%d tags=%d", read, tags)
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
		text, err := WriteBody(blocks)
		if err == nil {
			got := parseBodyBare(t, text)
			if !blocksEqual(got, Bare(blocks)) {
				t.Fatalf("round-trip mismatch:\n%s", text)
			}
			written++
			continue
		}
		uw, ok := errors.AsType[*Unwritable](err)
		if !ok {
			t.Fatalf("unexpected error type %T: %v", err, err)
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
