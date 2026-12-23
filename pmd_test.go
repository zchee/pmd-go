package pmd_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zchee/pmd-go"
)

const samplesDir = "testdata/spec/samples"

func assertType[T any](T) {}

func readSample(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(samplesDir, name))
	if err != nil {
		t.Fatalf("read sample %s: %v", name, err)
	}
	return string(data)
}

func TestFacadeConstantsAndTypes(t *testing.T) {
	if pmd.LayoutVersion != 1 {
		t.Fatalf("LayoutVersion = %d, want 1", pmd.LayoutVersion)
	}
	if pmd.DefaultStylesheet == "" {
		t.Fatal("DefaultStylesheet must not be empty")
	}
	if pmd.EncodingUTF8 == pmd.EncodingBase64 {
		t.Fatal("EncodingUTF8 and EncodingBase64 must differ")
	}
	if pmd.OriginMarkdown == pmd.OriginStyle {
		t.Fatal("OriginMarkdown and OriginStyle must differ")
	}
	if _, err := pmd.ParseStylesheet(nil); err != nil {
		t.Fatalf("ParseStylesheet(nil): %v", err)
	}
	// Compile-time checks for re-exported layout and compile facade symbols.
	assertType[pmd.ItemKind](pmd.ItemRect)
	assertType[pmd.ItemKind](pmd.ItemText)
	assertType[pmd.ItemKind](pmd.ItemImage)
	assertType[pmd.ItemKind](pmd.ItemAnchor)
	assertType[pmd.ItemKind](pmd.ItemComment)
	assertType[pmd.ItemKind](pmd.ItemField)
	assertType[pmd.ItemKind](pmd.ItemHeading)
	assertType[pmd.ItemKind](pmd.ItemLink)
	assertType[pmd.ItemKind](pmd.ItemPart)
	assertType[pmd.ItemKind](pmd.ItemLang)
	assertType[pmd.PartKind](pmd.PartNone)
	assertType[pmd.PartKind](pmd.PartText)
	assertType[pmd.PartKind](pmd.PartCell)
	assertType[pmd.PartKind](pmd.PartMarker)
	assertType[func([]pmd.Block) (string, error)](pmd.WriteBody)
	assertType[func([]pmd.Block) []pmd.Block](pmd.Tidy)
	var (
		_ pmd.Item
		_ pmd.FieldItem
		_ pmd.Part
		_ pmd.TextRun
		_ pmd.Glyph
		_ pmd.Image
		_ pmd.CompileLoad
		_ pmd.Unwritable
	)
}

func TestSamplesParseCheckJSON(t *testing.T) {
	entries, err := os.ReadDir(samplesDir)
	if err != nil {
		t.Fatalf("read samples dir: %v", err)
	}
	var count int
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".pmd") {
			continue
		}
		count++
		t.Run(entry.Name(), func(t *testing.T) {
			src := readSample(t, entry.Name())
			doc, err := pmd.Parse(src)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if errs := pmd.Check(doc); len(errs) != 0 {
				t.Fatalf("Check returned %d errors, first: %v", len(errs), errs[0])
			}
			if _, err := pmd.ParseStylesheet(doc.Style); err != nil {
				t.Fatalf("ParseStylesheet: %v", err)
			}
			if doc.Layout != nil {
				if _, err := pmd.ParseRecorded(doc.Layout); err != nil {
					t.Fatalf("ParseRecorded: %v", err)
				}
			}
			rawJSON := pmd.ToJSON(doc)
			if !json.Valid([]byte(rawJSON)) {
				t.Fatalf("ToJSON produced invalid JSON: %.120s", rawJSON)
			}
		})
	}
	if count == 0 {
		t.Fatal("no .pmd sample files found")
	}
}

func TestSamplesLayoutRecordConfirmPaintExport(t *testing.T) {
	samples := []string{"article.pmd", "form.pmd", "invoice.pmd", "report.pmd"}
	for _, name := range samples {
		t.Run(name, func(t *testing.T) {
			src := readSample(t, name)
			doc, err := pmd.Parse(src)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if errs := pmd.Check(doc); len(errs) != 0 {
				t.Fatalf("Check: %v", errs)
			}

			lay, err := pmd.ComputeLayout(doc)
			if err != nil {
				t.Fatalf("ComputeLayout: %v", err)
			}
			assertType[pmd.Page](lay.Page)
			assertType[pmd.Units](lay.Page.Width)
			if len(lay.Pages) == 0 {
				t.Fatal("ComputeLayout produced zero pages")
			}

			recorded := lay.Record()
			if recorded == "" {
				t.Fatal("Record returned empty string")
			}
			withLayout, err := pmd.WithLayout(src, new(recorded))
			if err != nil {
				t.Fatalf("WithLayout(set): %v", err)
			}
			reDoc, err := pmd.Parse(withLayout)
			if err != nil {
				t.Fatalf("Parse after WithLayout: %v", err)
			}
			if errs := pmd.Check(reDoc); len(errs) != 0 {
				t.Fatalf("Check after WithLayout: %v", errs)
			}
			if reDoc.Layout == nil {
				t.Fatal("expected layout section after WithLayout")
			}
			parsedRec, err := pmd.ParseRecorded(reDoc.Layout)
			if err != nil {
				t.Fatalf("ParseRecorded: %v", err)
			}
			if parsedRec.Version != pmd.LayoutVersion {
				t.Fatalf("recorded version = %d, want %d", parsedRec.Version, pmd.LayoutVersion)
			}
			if len(parsedRec.Pages) != len(lay.Pages) {
				t.Fatalf("recorded pages = %d, want %d", len(parsedRec.Pages), len(lay.Pages))
			}

			reLay, err := pmd.ComputeLayout(reDoc)
			if err != nil {
				t.Fatalf("ComputeLayout(reDoc): %v", err)
			}
			if err := reLay.Confirm(reDoc.Layout); err != nil {
				t.Fatalf("Confirm: %v", err)
			}

			stripped, err := pmd.WithLayout(withLayout, nil)
			if err != nil {
				t.Fatalf("WithLayout(nil): %v", err)
			}
			strippedDoc, err := pmd.Parse(stripped)
			if err != nil {
				t.Fatalf("Parse(stripped): %v", err)
			}
			if strippedDoc.Layout != nil {
				t.Fatal("expected layout section to be removed by WithLayout(nil)")
			}

			painted, err := pmd.Paint(reDoc)
			if err != nil {
				t.Fatalf("Paint: %v", err)
			}
			if len(painted.Pages) != len(lay.Pages) {
				t.Fatalf("Paint pages = %d, want %d", len(painted.Pages), len(lay.Pages))
			}

			pdfBytes, err := painted.PDF(reDoc)
			if err != nil {
				t.Fatalf("PDF: %v", err)
			}
			if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
				t.Fatalf("PDF missing %%PDF- header, got %.16q", pdfBytes)
			}
			if !bytes.Contains(pdfBytes, []byte("%%EOF")) {
				t.Fatalf("PDF missing %%%%EOF trailer")
			}

			for i := range len(painted.Pages) {
				svg := painted.PageSVG(i)
				if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "</svg>") {
					t.Fatalf("PageSVG(%d) missing svg envelope", i)
				}
			}
		})
	}
}

func TestWithFieldRoundTrip(t *testing.T) {
	src := readSample(t, "form.pmd")

	updated, err := pmd.WithField(src, "full-name", new("Ada Lovelace"))
	if err != nil {
		t.Fatalf("WithField(set): %v", err)
	}
	doc, err := pmd.Parse(updated)
	if err != nil {
		t.Fatalf("Parse(updated): %v", err)
	}
	if errs := pmd.Check(doc); len(errs) != 0 {
		t.Fatalf("Check(updated): %v", errs)
	}
	got, ok := doc.FormValue("full-name")
	if !ok || got != "Ada Lovelace" {
		t.Fatalf("FormValue(full-name) = (%q, %v), want (\"Ada Lovelace\", true)", got, ok)
	}

	cleared, err := pmd.WithField(updated, "full-name", nil)
	if err != nil {
		t.Fatalf("WithField(nil): %v", err)
	}
	clearedDoc, err := pmd.Parse(cleared)
	if err != nil {
		t.Fatalf("Parse(cleared): %v", err)
	}
	if _, ok := clearedDoc.FormValue("full-name"); ok {
		t.Fatal("expected full-name to be removed by WithField(nil)")
	}
}

func TestRecalculatedInvoice(t *testing.T) {
	src := readSample(t, "invoice.pmd")
	recalc, err := pmd.Recalculated(src)
	if err != nil {
		t.Fatalf("Recalculated(valid): %v", err)
	}
	if recalc != src {
		t.Fatal("Recalculated modified an already valid invoice.pmd")
	}

	stale := strings.Replace(src, "8127.64", "9999.99", 1)
	if stale == src {
		t.Fatal("expected invoice.pmd to contain 8127.64")
	}
	staleDoc, err := pmd.Parse(stale)
	if err != nil {
		t.Fatalf("Parse(stale): %v", err)
	}
	if errs := pmd.Check(staleDoc); len(errs) == 0 {
		t.Fatal("expected Check to report wrong-value on stale invoice")
	}

	fixed, err := pmd.Recalculated(stale)
	if err != nil {
		t.Fatalf("Recalculated(stale): %v", err)
	}
	fixedDoc, err := pmd.Parse(fixed)
	if err != nil {
		t.Fatalf("Parse(fixed): %v", err)
	}
	if errs := pmd.Check(fixedDoc); len(errs) != 0 {
		t.Fatalf("Check(fixed): %v", errs)
	}
	if !strings.Contains(fixed, "8127.64") {
		t.Fatal("expected Recalculated to restore 8127.64")
	}
}

func TestCompileToLayoutPipeline(t *testing.T) {
	const markdown = `---
title: Facade Pipeline
author: PMD Go
date: 2026-12-23
lang: en
---

# Facade Pipeline

A short document with *emphasis*, **bold**, and ` + "`code`" + `.

- First item
- Second item

| Item | Count |
| :--- | ----: |
| A    |     1 |
| B    |     2 |
`
	compiled, err := pmd.Compile(markdown, pmd.CompileSources{})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if compiled.Text == "" {
		t.Fatal("Compile returned empty text")
	}

	doc, err := pmd.Parse(compiled.Text)
	if err != nil {
		t.Fatalf("Parse(compiled): %v", err)
	}
	if errs := pmd.Check(doc); len(errs) != 0 {
		t.Fatalf("Check(compiled): %v", errs)
	}
	title, ok := doc.MetaValue("title")
	if !ok || title != "Facade Pipeline" {
		t.Fatalf("MetaValue(title) = (%q, %v), want (\"Facade Pipeline\", true)", title, ok)
	}

	lay, err := pmd.ComputeLayout(doc)
	if err != nil {
		t.Fatalf("ComputeLayout(compiled): %v", err)
	}
	if len(lay.Pages) == 0 {
		t.Fatal("ComputeLayout(compiled) produced zero pages")
	}
}
