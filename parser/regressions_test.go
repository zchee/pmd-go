package parser_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/internal/mdlex"
	"github.com/zchee/pmd-go/parser"
)

func wantErrorCode(t *testing.T, err error, code string, line int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %q (line %d), got nil", code, line)
	}
	pe, ok := errors.AsType[*parser.Error](err)
	if !ok {
		t.Fatalf("expected *parser.Error, got %T: %v", err, err)
	}
	if pe.Code != code || (line > 0 && pe.Line != line) {
		t.Fatalf("got %s (line %d): %s; want %s (line %d)", pe.Code, pe.Line, pe.Message, code, line)
	}
}

func TestInvalidUTF8Rejected(t *testing.T) {
	validDoc := "%PMD-0.1\n%PMD:meta\ntitle: OK\n%PMD:body\nhello\n%PMD:end\n"
	badDoc := "%PMD-0.1\n%PMD:meta\n\xff\n%PMD:body\n%PMD:end\n"

	_, err := parser.Parse(badDoc)
	wantErrorCode(t, err, "bad-encoding", 3)

	_, err = parser.WithField(badDoc, "f", new("v"))
	wantErrorCode(t, err, "bad-encoding", 3)
	_, err = parser.WithField(validDoc, "bad\xffname", new("v"))
	wantErrorCode(t, err, "bad-encoding", 1)
	_, err = parser.WithField(validDoc, "f", new("line1\nline2\xfe"))
	wantErrorCode(t, err, "bad-encoding", 2)

	_, err = parser.WithLayout(badDoc, new("version 1\npage 1 1 1"))
	wantErrorCode(t, err, "bad-encoding", 3)
	_, err = parser.WithLayout(validDoc, new("version 1\npage 1 1 \x80"))
	wantErrorCode(t, err, "bad-encoding", 2)

	_, err = parser.ParseRecorded(&parser.Raw{Line: 20, Text: "version 1\npage 1 1 \xff"})
	wantErrorCode(t, err, "bad-encoding", 22)
}

func TestLabelContinuationByteBypassAndGreekFold(t *testing.T) {
	if _, ok := mdlex.LabelAt("["+strings.Repeat("\x80", 1000)+"]", 0); ok {
		t.Fatal("LabelAt accepted 1000 standalone continuation bytes")
	}

	okLabel := strings.Repeat("é", mdlex.MaxLabelChars)
	okSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n[" + okLabel + "]\n\n[" + okLabel + "]: https://example.org\n%PMD:end\n"
	doc, err := parser.Parse(okSrc)
	if err != nil {
		t.Fatalf("Parse(999-rune label) failed: %v", err)
	}
	if errs := parser.Check(doc); len(errs) != 0 {
		t.Fatalf("Check(999-rune label) = %v", errs)
	}

	tooLong := strings.Repeat("é", mdlex.MaxLabelChars+1)
	longSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n[" + tooLong + "]\n\n[" + tooLong + "]: https://example.org\n%PMD:end\n"
	longDoc, err := parser.Parse(longSrc)
	if err != nil {
		t.Fatalf("Parse(1000-rune label) failed: %v", err)
	}
	if len(longDoc.Definitions) != 0 {
		t.Fatalf("expected 1000-rune definition to be rejected, got %d", len(longDoc.Definitions))
	}

	greekSrc := "%PMD-0.1\n%PMD:meta\n%PMD:body\n[αι]\n\n[ᾳ]: https://example.org/first\n[αι]: https://example.org/second\n%PMD:end\n"
	greekDoc, err := parser.Parse(greekSrc)
	if err != nil {
		t.Fatalf("Parse(greek defs) failed: %v", err)
	}
	if len(greekDoc.Body) == 0 || len(greekDoc.Body[0].Content) == 0 ||
		greekDoc.Body[0].Content[0].Kind != parser.InlineLink ||
		greekDoc.Body[0].Content[0].Target != "https://example.org/first" {
		t.Fatalf("expected [αι] to resolve to [ᾳ], got %+v", greekDoc.Body[0].Content)
	}
	errs := parser.Check(greekDoc)
	if len(errs) != 1 || errs[0].Code != "duplicate-definition" {
		t.Fatalf("expected single duplicate-definition for [ᾳ] vs [αι], got %v", errs)
	}
}

func TestRaggedTableSpansCheckAndDuplicateRowOverwrite(t *testing.T) {
	shortRow := parser.TableRow{
		Line:  10,
		Cells: []parser.Cell{{Join: parser.JoinBefore}},
	}
	longRow := parser.TableRow{
		Line: 11,
		Cells: []parser.Cell{
			{Content: []parser.Inline{{Kind: parser.InlineText, Text: "a"}}, Plain: true},
			{Content: []parser.Inline{{Kind: parser.InlineText, Text: "b"}}, Plain: true},
			{Content: []parser.Inline{{Kind: parser.InlineText, Text: "c"}}, Plain: true},
		},
	}
	tbl := &parser.Table{
		Line:  9,
		Align: []parser.Align{parser.AlignNone, parser.AlignNone},
		Rows:  []parser.TableRow{shortRow, longRow},
	}
	_, err := tbl.Spans()
	wantErrorCode(t, err, "bad-table", 10)

	var checkErrs []*parser.Error
	tbl.Check(&checkErrs)
	if len(checkErrs) == 0 || checkErrs[0].Code != "bad-table" {
		t.Fatalf("expected bad-table from Check on ragged table, got %v", checkErrs)
	}

	// Zero-width table with a joined cell on a non-empty row must fail cleanly.
	zeroTbl := &parser.Table{
		Line: 1,
		Rows: []parser.TableRow{{Line: 2, Cells: []parser.Cell{{Join: parser.JoinBefore}}}},
	}
	_, err = zeroTbl.Spans()
	wantErrorCode(t, err, "bad-table", 2)

	// Ragged formula table + duplicate row name must not panic, and duplicate
	// row name overwrites the earlier index (so r@dup resolves to row 1).
	formulaTbl := &parser.Table{
		Line:  1,
		Align: []parser.Align{parser.AlignRight, parser.AlignRight},
		Columns: []parser.Column{
			{Line: 2, HasName: true, Name: "a", Kind: parser.ColumnNumber},
			{Line: 3, HasName: true, Name: "b", Kind: parser.ColumnNumber, HasForm: true, Formula: "a + 1"},
		},
		Rows: []parser.TableRow{
			{
				Line:  4,
				Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "name", Value: "dup"}}},
				Cells: []parser.Cell{
					{Content: []parser.Inline{{Kind: parser.InlineText, Text: "1"}}, Plain: true},
				},
			},
			{
				Line:  5,
				Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "name", Value: "dup"}}},
				Cells: []parser.Cell{
					{Content: []parser.Inline{{Kind: parser.InlineText, Text: "2"}}, Plain: true},
					{Content: []parser.Inline{{Kind: parser.InlineText, Text: "3"}}, Plain: true},
				},
			},
			{
				Line:  6,
				Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "for", Value: "a"}, {Key: "is", Value: "dup"}}},
				Cells: []parser.Cell{
					{Content: []parser.Inline{{Kind: parser.InlineText, Text: "2"}}, Plain: true},
					{Content: []parser.Inline{{Kind: parser.InlineText, Text: "3"}}, Plain: true},
				},
			},
		},
	}
	var fErrs []*parser.Error
	formulaTbl.Check(&fErrs)
	codes := make([]string, len(fErrs))
	for i, e := range fErrs {
		codes[i] = e.Code
	}
	if !slices.Contains(codes, "bad-table") {
		t.Fatalf("expected bad-table for duplicate row name, got %v", fErrs)
	}
	if slices.Contains(codes, "wrong-value") {
		t.Fatalf("expected overwritten dup row to hold 2 (no wrong-value), got %v", fErrs)
	}
}

func TestBase64MidStreamAndEOFOffsets(t *testing.T) {
	asset := parser.Asset{Line: 10, Encoding: parser.EncodingBase64, Data: "aGVs\nbG8h\n"}
	got, err := asset.Bytes()
	if err != nil || !bytes.Equal(got, []byte("hello!")) {
		t.Fatalf("valid multiline base64: got=%q err=%v", got, err)
	}

	asset.Data = "YQ==\nYQ=="
	_, err = asset.Bytes()
	wantErrorCode(t, err, "bad-base64", 12)

	asset.Data = "YQ"
	_, err = asset.Bytes()
	wantErrorCode(t, err, "bad-base64", 11)

	asset.Data = "aGVsbG9=\n"
	_, err = asset.Bytes()
	wantErrorCode(t, err, "bad-base64", 12)
}

func TestInlineDirectiveCombiningMarkBoundary(t *testing.T) {
	src := "%PMD-0.1\n%PMD:meta\n%PMD:body\nका:span[x]\n%PMD:end\n"
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	inlines := doc.Body[0].Content
	if len(inlines) != 1 || inlines[0].Kind != parser.InlineText || inlines[0].Text != "का:span[x]" {
		t.Fatalf("expected plain text for combining-mark boundary, got %+v", inlines)
	}
}

func TestCommentIDIsolationAndFieldOverwrite(t *testing.T) {
	src := "%PMD-0.1\n%PMD:meta\n%PMD:body\n# Heading {#dup}\n\n[jump](#c1) :page{of=c1}\n\n:field{name=x} :check{name=x}\n%PMD:form\nx: maybe\n%PMD:comments\n::: comment {#c1 by=Ada}\nNote\n:::\n::: comment {#dup by=Ada}\nDup\n:::\n%PMD:end\n"
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	errs := parser.Check(doc)
	unknownCount := 0
	dupID := false
	dupField := false
	checkForm := false
	for _, e := range errs {
		switch {
		case e.Code == "unknown-id":
			unknownCount++
		case e.Code == "duplicate-id":
			dupID = true
		case e.Code == "bad-field" && strings.Contains(e.Message, "more than one field"):
			dupField = true
		case e.Code == "bad-form" && strings.Contains(e.Message, "is a check"):
			checkForm = true
		}
	}
	if unknownCount != 2 || !dupID || !dupField || !checkForm {
		t.Fatalf("unexpected check errors (unknown=%d dupID=%v dupField=%v checkForm=%v): %v",
			unknownCount, dupID, dupField, checkForm, errs)
	}
}

func TestRecordedNonUniformPageSize(t *testing.T) {
	_, err := parser.ParseRecorded(&parser.Raw{
		Line: 20,
		Text: "version 1\npage 100 200 1\npage 100 201 2",
	})
	wantErrorCode(t, err, "bad-layout", 23)

	_, err = parser.ParseRecorded(&parser.Raw{
		Line: 20,
		Text: "version 1\npage 100 200 1\npage 101 200 2",
	})
	wantErrorCode(t, err, "bad-layout", 23)
}

func TestTextOfManyHardBreaks(t *testing.T) {
	const count = 5000
	inlines := make([]parser.Inline, 0, count*2)
	for range count {
		inlines = append(inlines,
			parser.Inline{Kind: parser.InlineText, Text: "a "},
			parser.Inline{Kind: parser.InlineHardBreak},
		)
	}
	want := strings.Repeat("a\n", count)
	if got := parser.TextOf(inlines); got != want {
		t.Fatalf("TextOf len=%d want=%d (prefix=%q)", len(got), len(want), got[:min(len(got), 20)])
	}
}
