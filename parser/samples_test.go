package parser_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

const samplesDir = "../testdata/spec/samples"

func readSample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(samplesDir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func errorCodes(errs []*parser.Error) []string {
	codes := make([]string, len(errs))
	for i, e := range errs {
		codes[i] = e.Code
	}
	return codes
}

func TestMinimalSample(t *testing.T) {
	doc, err := parser.Parse(readSample(t, "minimal.pmd"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check failed: %v", errs)
	}
	if v, ok := doc.MetaValue("title"); !ok || v != "Hello" {
		t.Fatalf("MetaValue(title) = (%q, %v), want (\"Hello\", true)", v, ok)
	}
	if len(doc.Body) != 2 {
		t.Fatalf("len(Body) = %d, want 2", len(doc.Body))
	}
}

func TestArticleSample(t *testing.T) {
	doc, err := parser.Parse(readSample(t, "article.pmd"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check failed: %v", errs)
	}
	if len(doc.HeadingList()) == 0 {
		t.Fatal("expected headings in article.pmd")
	}
}

func TestFormSample(t *testing.T) {
	doc, err := parser.Parse(readSample(t, "form.pmd"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check failed: %v", errs)
	}
	if v, ok := doc.FormValue("full-name"); !ok || v != "Ada Lovelace" {
		t.Fatalf("FormValue(full-name) = (%q, %v)", v, ok)
	}
	if v, ok := doc.FormValue("lunch"); !ok || v != "vegetarian" {
		t.Fatalf("FormValue(lunch) = (%q, %v)", v, ok)
	}
	if _, ok := doc.FormValue("organisation"); ok {
		t.Fatal("expected organisation to be absent")
	}
	if got := parser.ToJSON(doc); !strings.Contains(got, `"form":[["full-name","Ada Lovelace"],`) {
		t.Fatalf("unexpected JSON form prefix: %s", got)
	}
}

func TestReportSample(t *testing.T) {
	doc, err := parser.Parse(readSample(t, "report.pmd"))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check failed: %v", errs)
	}
	if v, ok := doc.MetaValue("title"); !ok || v != "Q3 2026 revenue report" {
		t.Fatalf("MetaValue(title) = (%q, %v)", v, ok)
	}
	var authors []string
	for _, e := range doc.Meta {
		if e.Key == "author" {
			authors = append(authors, e.Value)
		}
	}
	wantAuthors := []string{"Jane Doe", "Sam Lee"}
	if !slices.Equal(authors, wantAuthors) {
		t.Fatalf("authors = %v, want %v", authors, wantAuthors)
	}

	kinds := make([]string, len(doc.Body))
	for i := range doc.Body {
		b := &doc.Body[i]
		switch b.Kind {
		case parser.BlockHeading:
			kinds[i] = "heading"
		case parser.BlockParagraph:
			kinds[i] = "paragraph"
		case parser.BlockCode:
			kinds[i] = "code"
		case parser.BlockQuote:
			kinds[i] = "quote"
		case parser.BlockList:
			kinds[i] = "list"
		case parser.BlockTable:
			kinds[i] = "table"
		case parser.BlockRule:
			kinds[i] = "rule"
		case parser.BlockHTML:
			kinds[i] = "html"
		case parser.BlockDirective:
			kinds[i] = b.Name
		}
	}
	wantKinds := []string{
		"heading", "paragraph", "heading", "table", "figure", "paragraph",
		"list", "note", "page-break", "heading", "paragraph", "code", "quote", "paragraph",
	}
	if !slices.Equal(kinds, wantKinds) {
		t.Fatalf("kinds = %v, want %v", kinds, wantKinds)
	}

	if len(doc.Body[3].Rows) != 3 {
		t.Fatalf("table rows = %d, want 3", len(doc.Body[3].Rows))
	}
	list := &doc.Body[6]
	if !list.HasStart || list.Start != 1 || len(list.Items) != 3 {
		t.Fatalf("unexpected list: %+v", list)
	}
	if len(list.Items[1]) < 2 || list.Items[1][1].Kind != parser.BlockList || list.Items[1][1].HasStart || len(list.Items[1][1].Items) != 2 {
		t.Fatalf("unexpected nested list: %+v", list.Items[1])
	}
	if doc.Style == nil || !strings.Contains(doc.Style.Text, "\nh1 { font-size: 20pt; }\n") {
		t.Fatalf("unexpected style: %v", doc.Style)
	}
	chart, ok := doc.AssetByID("revenue-chart")
	if !ok || chart.MediaType != "image/svg+xml" || chart.Encoding != parser.EncodingUTF8 {
		t.Fatalf("unexpected chart asset: %+v (ok=%v)", chart, ok)
	}
	if !strings.HasPrefix(chart.Data, "<svg") || !strings.HasSuffix(chart.Data, "</svg>") {
		t.Fatalf("unexpected chart SVG boundaries")
	}
	logoAsset, ok := doc.AssetByID("logo")
	if !ok {
		t.Fatal("missing logo asset")
	}
	logo, err := logoAsset.Bytes()
	if err != nil {
		t.Fatalf("logo.Bytes(): %v", err)
	}
	if !bytes.Equal(logo[:8], []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("unexpected PNG header: %x", logo[:8])
	}
	jsonOut := parser.ToJSON(doc)
	if !strings.HasPrefix(jsonOut, `{"pmd":"0.1","meta":[["title","Q3 2026 revenue report"]`) {
		t.Fatalf("unexpected JSON prefix: %s", jsonOut[:min(len(jsonOut), 120)])
	}
	if !strings.Contains(jsonOut, `"type":"directive","name":"figure","id":"fig-revenue"`) {
		t.Fatalf("missing figure directive in JSON")
	}
}

func TestInvoiceSample(t *testing.T) {
	src := readSample(t, "invoice.pmd")
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check failed: %v", errs)
	}
	b := &doc.Body[3]
	if b.Kind != parser.BlockDirective {
		t.Fatalf("body[3] kind = %v, want directive", b.Kind)
	}
	tbl, err := parser.ReadTable(b.Line, b.Attrs, b.Children)
	if err != nil {
		t.Fatalf("ReadTable failed: %v", err)
	}
	names := make([]string, len(tbl.Columns))
	for i, c := range tbl.Columns {
		names[i] = c.Name
	}
	if !slices.Equal(names, []string{"item", "qty", "price", "net"}) {
		t.Fatalf("column names = %v", names)
	}
	if tbl.Columns[3].Kind != parser.ColumnNumber || tbl.Columns[3].Decimals != 2 {
		t.Fatalf("net column kind = (%v, %d)", tbl.Columns[3].Kind, tbl.Columns[3].Decimals)
	}
	if !tbl.Columns[3].HasUnit || tbl.Columns[3].Unit != "EUR" {
		t.Fatalf("net column unit = (%q, %v)", tbl.Columns[3].Unit, tbl.Columns[3].HasUnit)
	}
	netCol := &tbl.Columns[3]
	if v, ok := netCol.Number(tbl.Rows[0].Cells[3]); !ok || v != "5400.00" {
		t.Fatalf("first net = (%q, %v), want 5400.00", v, ok)
	}
	if v, ok := netCol.Number(tbl.Rows[len(tbl.Rows)-1].Cells[3]); !ok || v != "8127.64" {
		t.Fatalf("last net = (%q, %v), want 8127.64", v, ok)
	}
	sp, err := tbl.Spans()
	if err != nil || sp == nil {
		t.Fatalf("Spans() = (%v, %v), want non-nil spans", sp, err)
	}
	total := sp.Rows[len(sp.Rows)-1]
	if total[0].Cols != 3 || total[1].Cols != 0 || total[3].Cols != 1 {
		t.Fatalf("total spans = %+v", total)
	}

	wrong := strings.Replace(src, "|  8127.64 |", "|  8127.65 |", 1)
	wdoc, err := parser.Parse(wrong)
	if err != nil {
		t.Fatalf("Parse(wrong) failed: %v", err)
	}
	errs := parser.Check(wdoc)
	if len(errs) != 1 || errs[0].Code != "wrong-value" {
		t.Fatalf("Check(wrong) = %v, want [wrong-value]", errs)
	}
}

func TestInvalidSamples(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(samplesDir, "invalid"))
	if err != nil {
		t.Fatalf("readdir invalid: %v", err)
	}
	seen := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".pmd") {
			continue
		}
		seen++
		expected := strings.TrimSuffix(entry.Name(), ".pmd")
		raw, err := os.ReadFile(filepath.Join(samplesDir, "invalid", entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		var codes []string
		doc, err := parser.Parse(string(raw))
		if err != nil {
			perr, ok := err.(*parser.Error)
			if !ok {
				t.Fatalf("%s: unexpected error type %T: %v", entry.Name(), err, err)
			}
			codes = []string{perr.Code}
		} else {
			codes = errorCodes(parser.Check(doc))
		}
		if !slices.Equal(codes, []string{expected}) {
			t.Errorf("%s: got codes %v, want [%s]", entry.Name(), codes, expected)
		}
	}
	if seen != 24 {
		t.Fatalf("expected 24 invalid samples, found %d", seen)
	}
}

func TestHeadingListAndFieldList(t *testing.T) {
	src := "%PMD-0.1\n%PMD:meta\ntitle: Headings\n%PMD:body\n# One *first*\n\nText.\n\n" +
		"> ## Two\n\n- ### Three\n\n::: note\n#### Four\n:::\n%PMD:end\n"
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check failed: %v", errs)
	}
	hs := doc.HeadingList()
	if len(hs) != 4 {
		t.Fatalf("len(headings) = %d, want 4", len(hs))
	}
	if hs[0].Level != 1 || hs[1].Level != 2 || hs[2].Level != 3 || hs[3].Level != 4 {
		t.Fatalf("unexpected levels: %+v", hs)
	}
	if hs[0].Line != 5 || hs[1].Line != 9 || hs[2].Line != 11 || hs[3].Line != 14 {
		t.Fatalf("unexpected lines: %+v", hs)
	}
	if got := parser.TextOf(hs[0].Content); got != "One first" {
		t.Fatalf("TextOf(hs[0]) = %q, want One first", got)
	}
	if got := parser.TextOf(hs[3].Content); got != "Four" {
		t.Fatalf("TextOf(hs[3]) = %q, want Four", got)
	}

	fsrc := "%PMD-0.1\n%PMD:meta\ntitle: Fields\n%PMD:body\n# Name :field{name=who}\n\n" +
		"| Day | Coming |\n|:--|:--|\n| One | :check{name=day-1} |\n\n" +
		"> - *:choice{name=size value=s} small* [:choice{name=size value=\"extra large\"}](#top)\n\n" +
		"::: note\n:page{of=top} :field{name=notes}\n:::\n%PMD:end\n"
	fdoc, err := parser.Parse(fsrc)
	if err != nil {
		t.Fatalf("Parse(fsrc) failed: %v", err)
	}
	fields := fdoc.FieldList()
	if len(fields) != 5 {
		t.Fatalf("len(fields) = %d, want 5: %+v", len(fields), fields)
	}
	want := []parser.Field{
		{Kind: "field", Name: "who"},
		{Kind: "check", Name: "day-1"},
		{Kind: "choice", Name: "size", Option: "s", HasOpt: true},
		{Kind: "choice", Name: "size", Option: "extra large", HasOpt: true},
		{Kind: "field", Name: "notes"},
	}
	if !slices.Equal(fields, want) {
		t.Fatalf("fields = %+v, want %+v", fields, want)
	}
}
