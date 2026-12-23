package parser_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func TestRecordedFixturesRoundTrip(t *testing.T) {
	entries, err := os.ReadDir("../testdata/recorded")
	if err != nil {
		t.Fatalf("readdir recorded: %v", err)
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".layout") {
			continue
		}
		count++
		b, err := os.ReadFile(filepath.Join("../testdata/recorded", entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		want := strings.TrimSuffix(string(b), "\n")
		rec, err := parser.ParseRecorded(&parser.Raw{Line: 1, Text: want})
		if err != nil {
			t.Fatalf("%s: ParseRecorded failed: %v", entry.Name(), err)
		}
		got := rec.String()
		if got != want {
			t.Fatalf("%s: round-trip mismatch\ngot len=%d want len=%d", entry.Name(), len(got), len(want))
		}
	}
	if count == 0 {
		t.Fatal("no .layout fixtures found")
	}
}

func TestRecordedSyntaxAndValidation(t *testing.T) {
	section := "version 1\nface serif\nface serif\\sbold\npage 595276 841890 iv\n" +
		"rect 70866 -500 453544 1000 00ff7f\nanchor 70866 70866 top\n" +
		"font 1 20000 000000\ntext 90626 70866 Invoice 150846 2026-0412\n" +
		"font 0 11000 1a4f8b tnum=1 liga=0 s\\s01=2\ntext 118834 70866 a\\sb 80000 c:\\\\d\n" +
		"image 0 0 40000 20000 chart\ncomment 1 2 0 0 3\n" +
		"field 1 2 3 4 full-name\nfield 1 2 3 4 size extra\\slarge\n" +
		"link 5 6 7 8 #top\nlink 5 6 7 8 https://example.org/a\\sb\n" +
		"heading 70866 70866 0\n" +
		"block 12\nblock 14 2\nmarker 9\nblock 0\n" +
		"lang pt-BR\nlang\n" +
		"page 595276 841890 v"

	rec, err := parser.ParseRecorded(&parser.Raw{Line: 20, Text: section})
	if err != nil {
		t.Fatalf("ParseRecorded failed: %v", err)
	}
	if got := rec.String(); got != section {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", got, section)
	}
	if rec.Version != 1 || len(rec.Faces) != 2 || len(rec.Pages) != 2 {
		t.Fatalf("unexpected header: %+v", rec)
	}
	if rec.Faces[1] != "serif bold" {
		t.Fatalf("face[1] = %q, want serif bold", rec.Faces[1])
	}
	fontRec := rec.Pages[0].Records[4]
	if fontRec.Kind != parser.RecordFont || fontRec.Color != (parser.RGB{0x1a, 0x4f, 0x8b}) || len(fontRec.Features) != 3 {
		t.Fatalf("unexpected font record: %+v", fontRec)
	}
	if fontRec.Features[2].Tag != [4]byte{'s', ' ', '0', '1'} || fontRec.Features[2].Value != 2 {
		t.Fatalf("unexpected feature[2]: %+v", fontRec.Features[2])
	}

	pagePrefix := "version 1\nface f\npage 10 10 1\n"
	badRecords := []string{
		"rect 0 0 1 1 FFFFFF",
		"rect 0 0 1 1 fff",
		"rect 0 0 -1 1 000000",
		"rect 0 0 1 1 000000 ",
		"rect 0  0 1 1 000000",
		"rect 00 0 1 1 000000",
		"rect -0 0 1 1 000000",
		"rect +1 0 1 1 000000",
		"text 5 0 word",
		"font 1 1000 000000\ntext 5 0 word",
		"font 0 0 000000",
		"font 0 1000 000000 liga\ntext 5 0 word",
		"font 0 1000 000000 ligature=1",
		"font 0 1000 000000\ntext 5 0 a\\x",
		"font 0 1000 000000\ntext 5 0 a\\",
		"block 0 1",
		"marker 0",
		"lang fr_FR",
		"link 0 0 1 -1 #a",
		"glyph 0 0",
	}
	for _, r := range badRecords {
		_, err := parser.ParseRecorded(&parser.Raw{Line: 20, Text: pagePrefix + r})
		if err == nil {
			t.Errorf("expected error for %q", r)
			continue
		}
		if pe, ok := err.(*parser.Error); !ok || pe.Code != "bad-layout" {
			t.Errorf("%q: got %v, want bad-layout", r, err)
		}
	}
	if _, err := parser.ParseRecorded(&parser.Raw{Line: 20, Text: "version 2"}); err == nil {
		t.Fatal("expected unsupported-layout for version 2")
	} else if pe := err.(*parser.Error); pe.Code != "unsupported-layout" || pe.Line != 21 {
		t.Fatalf("version 2: got %v, want 21 unsupported-layout", pe)
	}
}
