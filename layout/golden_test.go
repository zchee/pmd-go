package layout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func checkRecordedGolden(t *testing.T, name string) {
	t.Helper()
	srcBytes, err := os.ReadFile(filepath.Join("..", "testdata", "spec", "samples", name+".pmd"))
	if err != nil {
		t.Fatalf("read sample %s.pmd: %v", name, err)
	}
	src := string(srcBytes)
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse %s.pmd: %v", name, err)
	}
	laid, err := Compute(doc)
	if err != nil {
		t.Fatalf("Compute(%s): %v", name, err)
	}
	if len(laid.Warnings) != 0 {
		t.Fatalf("Compute(%s) produced warnings: %v", name, laid.Warnings)
	}
	record := laid.Record()
	wantBytes, err := os.ReadFile(filepath.Join("..", "testdata", "recorded", name+".layout"))
	if err != nil {
		t.Fatalf("read golden %s.layout: %v", name, err)
	}
	gotLines := strings.Split(record, "\n")
	wantLines := strings.Split(strings.TrimSuffix(string(wantBytes), "\n"), "\n")
	n := min(len(gotLines), len(wantLines))
	for i := range n {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("%s line %d differs:\n got: %s\nwant: %s", name, i+1, gotLines[i], wantLines[i])
		}
	}
	if len(gotLines) != len(wantLines) {
		t.Fatalf("%s line count differs: got %d, want %d", name, len(gotLines), len(wantLines))
	}

	// Verify round-trip: WithLayout -> Parse -> Check -> Confirm -> Paint.
	withSection, err := parser.WithLayout(src, new(record))
	if err != nil {
		t.Fatalf("WithLayout(%s): %v", name, err)
	}
	docWith, err := parser.Parse(withSection)
	if err != nil {
		t.Fatalf("Parse recorded %s: %v", name, err)
	}
	if errs := parser.Check(docWith); len(errs) != 0 {
		t.Fatalf("Check recorded %s failed: %v", name, errs)
	}
	if docWith.Layout == nil {
		t.Fatalf("recorded %s has nil Layout", name)
	}
	recomputed, err := Compute(docWith)
	if err != nil {
		t.Fatalf("recompute recorded %s: %v", name, err)
	}
	if err := recomputed.Confirm(docWith.Layout); err != nil {
		t.Fatalf("Confirm(%s): %v", name, err)
	}
	painted, err := Paint(docWith)
	if err != nil {
		t.Fatalf("Paint(%s): %v", name, err)
	}
	if len(painted.Pages) != len(laid.Pages) {
		t.Fatalf("Paint(%s) page count: got %d, want %d", name, len(painted.Pages), len(laid.Pages))
	}
	for i := range laid.Pages {
		if len(painted.Pages[i]) != len(laid.Pages[i]) {
			t.Fatalf("Paint(%s) page %d item count: got %d, want %d", name, i, len(painted.Pages[i]), len(laid.Pages[i]))
		}
		for j := range laid.Pages[i] {
			if !equalItem(painted.Pages[i][j], laid.Pages[i][j]) {
				t.Fatalf("Paint(%s) page %d item %d differs:\n got: %+v\nwant: %+v", name, i, j, painted.Pages[i][j], laid.Pages[i][j])
			}
		}
	}
	if len(painted.Labels) != len(laid.Labels) {
		t.Fatalf("Paint(%s) labels len: got %d, want %d", name, len(painted.Labels), len(laid.Labels))
	}
	for i := range laid.Labels {
		if painted.Labels[i] != laid.Labels[i] {
			t.Fatalf("Paint(%s) label %d: got %q, want %q", name, i, painted.Labels[i], laid.Labels[i])
		}
	}
	if paintedRec := painted.Record(); paintedRec != record {
		t.Fatalf("Paint(%s).Record() differs from Compute(%s).Record()", name, name)
	}
}

func equalItem(a, b Item) bool {
	if a.Kind != b.Kind ||
		a.X != b.X || a.Y != b.Y || a.Width != b.Width || a.Height != b.Height || a.Color != b.Color ||
		a.Image != b.Image || a.ID != b.ID || a.Comment != b.Comment ||
		a.Heading != b.Heading || a.Target != b.Target || a.Part != b.Part ||
		a.HasLang != b.HasLang || a.Lang != b.Lang {
		return false
	}
	if (a.Field == nil) != (b.Field == nil) {
		return false
	}
	if a.Field != nil {
		fa, fb := a.Field, b.Field
		if fa.Name != fb.Name || fa.HasValue != fb.HasValue || fa.Value != fb.Value ||
			fa.Face != fb.Face || fa.Size != fb.Size || len(fa.Features) != len(fb.Features) {
			return false
		}
		for i := range fa.Features {
			if fa.Features[i] != fb.Features[i] {
				return false
			}
		}
	}
	ra, rb := a.Run, b.Run
	if ra.X != rb.X || ra.Baseline != rb.Baseline || ra.Face != rb.Face || ra.Size != rb.Size ||
		ra.Color != rb.Color || ra.Text != rb.Text {
		return false
	}
	if len(ra.Features) != len(rb.Features) {
		return false
	}
	for i := range ra.Features {
		if ra.Features[i] != rb.Features[i] {
			return false
		}
	}
	if len(ra.Glyphs) != len(rb.Glyphs) {
		return false
	}
	for i := range ra.Glyphs {
		if ra.Glyphs[i] != rb.Glyphs[i] {
			return false
		}
	}
	return true
}

func TestGoldenArticle(t *testing.T) { checkRecordedGolden(t, "article") }
func TestGoldenReport(t *testing.T)  { checkRecordedGolden(t, "report") }
func TestGoldenForm(t *testing.T)    { checkRecordedGolden(t, "form") }
func TestGoldenInvoice(t *testing.T) { checkRecordedGolden(t, "invoice") }
