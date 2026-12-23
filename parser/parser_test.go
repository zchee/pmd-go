package parser_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func TestWithFieldAndWithLayout(t *testing.T) {
	formSrc := "%PMD-0.1\n%PMD:meta\ntitle: Form\n%PMD:body\n" +
		"Name: :field{name=full-name}\n\n:check{name=terms} I accept.\n" +
		"%PMD:form\nfull-name: Ada\n%PMD:comments\n%PMD:end\n"

	filled, err := parser.WithField(formSrc, "full-name", new(" Ada Lovelace "))
	if err != nil {
		t.Fatalf("WithField replace failed: %v", err)
	}
	if want := strings.Replace(formSrc, "full-name: Ada\n", "full-name: Ada Lovelace\n", 1); filled != want {
		t.Fatalf("WithField replace mismatch:\ngot:\n%s\nwant:\n%s", filled, want)
	}
	ticked, err := parser.WithField(formSrc, "terms", new("yes"))
	if err != nil {
		t.Fatalf("WithField add failed: %v", err)
	}
	if doc, err := parser.Parse(ticked); err != nil || len(parser.Check(doc)) != 0 {
		t.Fatalf("ticked invalid: err=%v check=%v", err, parser.Check(doc))
	}
	emptied, err := parser.WithField(formSrc, "full-name", new("  "))
	if err != nil || emptied != strings.Replace(formSrc, "full-name: Ada\n", "", 1) {
		t.Fatalf("WithField clear failed: err=%v got=%q", err, emptied)
	}
	same, err := parser.WithField(formSrc, "terms", nil)
	if err != nil || same != formSrc {
		t.Fatalf("WithField nil absent failed: err=%v", err)
	}
	bare := strings.Replace(formSrc, "%PMD:form\nfull-name: Ada\n", "", 1)
	if added, err := parser.WithField(bare, "full-name", new("Ada")); err != nil || added != formSrc {
		t.Fatalf("WithField add section failed: err=%v got=%q", err, added)
	}
	if _, err := parser.WithField(formSrc, "full-name", new("two\nlines")); err == nil {
		t.Fatal("expected error for multiline field value")
	} else if pe := err.(*parser.Error); pe.Code != "bad-form" || pe.Line != 8 {
		t.Fatalf("multiline field error = %v, want 8 bad-form", pe)
	}

	minimal := "%PMD-0.1\n%PMD:meta\ntitle: T\n%PMD:body\ntext\n%PMD:end\n"
	layoutStr := "version 1\npage 1 1 1"
	withLay, err := parser.WithLayout(minimal, new(layoutStr))
	if err != nil {
		t.Fatalf("WithLayout add failed: %v", err)
	}
	wantLay := "%PMD-0.1\n%PMD:meta\ntitle: T\n%PMD:body\ntext\n%PMD:layout\nversion 1\npage 1 1 1\n%PMD:end\n"
	if withLay != wantLay {
		t.Fatalf("WithLayout add mismatch:\ngot:\n%s\nwant:\n%s", withLay, wantLay)
	}
	if removed, err := parser.WithLayout(withLay, nil); err != nil || removed != minimal {
		t.Fatalf("WithLayout remove failed: err=%v got=%q", err, removed)
	}
	full := "%PMD-0.1\n%PMD:meta\n%PMD:body\ntext\n%PMD:style\np {}\n%PMD:asset a text/plain utf8\nx\n%PMD:layout\nold\n%PMD:form\nn: v\n%PMD:end\n"
	if rep, err := parser.WithLayout(full, new("new")); err != nil || rep != strings.Replace(full, "old", "new", 1) {
		t.Fatalf("WithLayout replace failed: err=%v", err)
	}
}

func TestToJSONFormatting(t *testing.T) {
	src := "%PMD-0.1\n%PMD:meta\ntitle: A \"B\"\n%PMD:body\n# T {#t .c k=v}\n\na\\\n`b\\c`\n%PMD:asset p text/plain utf8\nx\n%PMD:form\nn: v\n%PMD:end\n"
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	want := `{"pmd":"0.1","meta":[["title","A \"B\""]],"body":[` +
		`{"line":5,"type":"heading","level":1,"id":"t","classes":["c"],"attrs":{"k":"v"},"content":[{"type":"text","text":"T"}]},` +
		`{"line":7,"type":"paragraph","content":[{"type":"text","text":"a"},{"type":"hardbreak"},{"type":"code","text":"b\\c"}]}` +
		`],"assets":[{"id":"p","mediaType":"text/plain","encoding":"utf8","line":9}],` +
		`"form":[["n","v"]],` +
		`"hasStyle":false,"hasLayout":false,"hasSignature":false}`
	if got := parser.ToJSON(doc); got != want {
		t.Fatalf("ToJSON mismatch:\ngot:  %s\nwant: %s", got, want)
	}

	taskSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n- a\n- [ ] b\n- [x] c\n\n1. d\n%PMD:end\n"
	taskDoc, err := parser.Parse(taskSrc)
	if err != nil {
		t.Fatalf("Parse(task) failed: %v", err)
	}
	taskJSON := parser.ToJSON(taskDoc)
	wantBoxed := `{"line":4,"type":"list","ordered":false,"items":[` +
		`[{"line":4,"type":"paragraph","content":[{"type":"text","text":"a"}]}],` +
		`[{"line":5,"type":"paragraph","content":[{"type":"text","text":"b"}]}],` +
		`[{"line":6,"type":"paragraph","content":[{"type":"text","text":"c"}]}]],` +
		`"ticked":[null,false,true]}`
	if !strings.Contains(taskJSON, wantBoxed) || strings.Count(taskJSON, `"ticked"`) != 1 {
		t.Fatalf("unexpected task list JSON: %s", taskJSON)
	}

	joinSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n::: table\n| a | < |\n|--|--|\n| b | c |\n| ^ | \\^ |\n:::\n%PMD:end\n"
	joinDoc, err := parser.Parse(joinSrc)
	if err != nil {
		t.Fatalf("Parse(join) failed: %v", err)
	}
	joinJSON := parser.ToJSON(joinDoc)
	if !strings.Contains(joinJSON, `"cells":[[{"type":"text","text":"a"}],{"join":"before"}]`) ||
		!strings.Contains(joinJSON, `"cells":[{"join":"above"},[{"type":"text","text":"^"}]]`) {
		t.Fatalf("unexpected joined table JSON: %s", joinJSON)
	}
}

func TestContainerEdgeCasesAndUnicodeDefinitions(t *testing.T) {
	// Reject UTF-8 BOM.
	bomSrc := "\xef\xbb\xbf%PMD-0.1\n%PMD:meta\n%PMD:body\n%PMD:end\n"
	if _, err := parser.Parse(bomSrc); err == nil {
		t.Fatal("expected error for UTF-8 BOM")
	}
	// Reject CR anywhere.
	crSrc := "%PMD-0.1\n%PMD:meta\r\n%PMD:body\n%PMD:end\n"
	if _, err := parser.Parse(crSrc); err == nil {
		t.Fatal("expected error for CR")
	} else if pe := err.(*parser.Error); pe.Code != "carriage-return" || pe.Line != 2 {
		t.Fatalf("CR error = %v, want 2 carriage-return", pe)
	}
	// Require trailing newline after %PMD:end.
	if _, err := parser.Parse("%PMD-0.1\n%PMD:meta\n%PMD:body\n%PMD:end"); err == nil {
		t.Fatal("expected error for missing final newline")
	} else if pe := err.(*parser.Error); pe.Code != "bad-end" {
		t.Fatalf("bad-end got %v", pe)
	}

	// Unescaped %PMD: inside a fenced code block ends the body section; escaped \%PMD: unescapes.
	escSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n```\n\\%PMD:end\n\\\\%PMD:end\n```\n%PMD:end\n"
	doc, err := parser.Parse(escSrc)
	if err != nil {
		t.Fatalf("Parse escaped marker failed: %v", err)
	}
	if doc.Body[0].Text != "%PMD:end\n\\%PMD:end" {
		t.Fatalf("code text = %q", doc.Body[0].Text)
	}

	// Unicode case-folding in reference link labels (ß / ẞ / SS, dotless ı distinct from I).
	defSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n[ss] [ß] [ı] [i]\n\n[ẞ]: to:sharp\n[ı]: to:dotless\n[I]: to:dotted\n%PMD:end\n"
	defDoc, err := parser.Parse(defSrc)
	if err != nil {
		t.Fatalf("Parse defs failed: %v", err)
	}
	if errs := parser.Check(defDoc); len(errs) != 0 {
		t.Fatalf("Check defs failed: %v", errs)
	}
	targets := make([]string, 0, 4)
	for _, in := range defDoc.Body[0].Content {
		if in.Kind == parser.InlineLink {
			targets = append(targets, in.Target)
		}
	}
	wantTargets := []string{"to:sharp", "to:sharp", "to:dotless", "to:dotted"}
	if !slices.Equal(targets, wantTargets) {
		t.Fatalf("targets = %v, want %v", targets, wantTargets)
	}
}

func TestFlankingAndTextOf(t *testing.T) {
	if open, close := parser.Flanking('*', 'a', '"'); open || !close {
		t.Fatalf("Flanking(*, a, \") = (%v, %v), want (false, true)", open, close)
	}
	if open, close := parser.Flanking('_', 'a', 'b'); open || close {
		t.Fatalf("Flanking(_, a, b) = (%v, %v), want (false, false)", open, close)
	}
	src := "%PMD-0.1\n%PMD:meta\n%PMD:body\na ![alt](asset:p) :page{of=x} :field{name=n} b\\\nc\n%PMD:end\n"
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	want := "a \uFFFC \uFFFC \uFFFC b\nc"
	if got := parser.TextOf(doc.Body[0].Content); got != want {
		t.Fatalf("TextOf = %q, want %q", got, want)
	}
}

func TestRecalculatedInvoiceAlignment(t *testing.T) {
	invoice := "%PMD-0.1\n%PMD:meta\ntitle: Invoice\n%PMD:body\n" +
		"::: table\n" +
		":: column {name=item}\n" +
		":: column {name=qty type=number}\n" +
		":: column {name=price type=number decimals=2}\n" +
		":: column {name=net type=number decimals=2 is=\"qty * price\"}\n\n" +
		"| Item  | Qty | Price |     Net |\n" +
		"|:------|----:|------:|--------:|\n" +
		"| Paper |  12 |  4.50 |   54.00 |\n" +
		"| Toner |  20 | 61.90 | 1238.00 |\n" +
		"| Sum   |   < |     < | 1292.00 | {name=subtotal for=net is=\"sum(above)\"}\n" +
		"| VAT   |   < |     < |  284.24 | {name=vat for=net is=\"round(subtotal * 0.22, 2)\"}\n" +
		"| Total |   < |     < | 1576.24 | {for=net is=\"subtotal + vat\"}\n" +
		":::\n%PMD:end\n"
	changed := strings.Replace(invoice, "|  20 |", "|  21 |", 1)
	settled, err := parser.Recalculated(changed)
	if err != nil {
		t.Fatalf("Recalculated failed: %v", err)
	}
	doc, err := parser.Parse(settled)
	if err != nil || len(parser.Check(doc)) != 0 {
		t.Fatalf("settled invalid: err=%v check=%v", err, parser.Check(doc))
	}
	if !strings.Contains(settled, "| Toner |  21 | 61.90 | 1299.90 |") ||
		!strings.Contains(settled, "| Total |   < |     < | 1651.76 | {for=net is=\"subtotal + vat\"}") {
		t.Fatalf("unexpected settled invoice:\n%s", settled)
	}
}

func BenchmarkParseAndCheckArticle(b *testing.B) {
	raw, err := os.ReadFile("../testdata/spec/samples/article.pmd")
	if err != nil {
		b.Fatal(err)
	}
	src := string(raw)
	for b.Loop() {
		doc, err := parser.Parse(src)
		if err != nil {
			b.Fatal(err)
		}
		if errs := parser.Check(doc); len(errs) != 0 {
			b.Fatal(errs)
		}
	}
}

func BenchmarkParseAndCheckInvoice(b *testing.B) {
	raw, err := os.ReadFile("../testdata/spec/samples/invoice.pmd")
	if err != nil {
		b.Fatal(err)
	}
	src := string(raw)
	for b.Loop() {
		doc, err := parser.Parse(src)
		if err != nil {
			b.Fatal(err)
		}
		if errs := parser.Check(doc); len(errs) != 0 {
			b.Fatal(errs)
		}
	}
}
