package layout

import (
	"encoding/base64"
	"errors"
	"os"
	"testing"

	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

func loadTestFonts(t *testing.T, paths ...string) *fonts {
	t.Helper()
	var assets []parser.Asset
	ids := make([]string, len(paths))
	for i, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read font %s: %v", path, err)
		}
		id := path
		ids[i] = id
		assets = append(assets, parser.Asset{
			Line:      1 + i,
			ID:        id,
			MediaType: "font/ttf",
			Encoding:  parser.EncodingBase64,
			Data:      base64.StdEncoding.EncodeToString(raw),
		})
	}
	doc := &parser.Document{Assets: assets}
	loaded, err := loadFontsFromAssets(doc, ids, 1)
	if err != nil {
		t.Fatalf("loadFontsFromAssets: %v", err)
	}
	return loaded
}

func TestScaleUnitsHalfUp(t *testing.T) {
	cases := []struct {
		fontUnits, size, upem int64
		want                  Units
	}{
		{0, 10_500, 1000, 0},
		{500, 1000, 1000, 500},
		{1, 1, 2, 1},   // +0.5 -> +1
		{-1, 1, 2, 0},  // -0.5 -> 0 (Euclidean half-up)
		{3, 1, 2, 2},   // +1.5 -> +2
		{-3, 1, 2, -1}, // -1.5 -> -1
		{-120, 10_500, 1000, -1260},
		{1_000_000_000, 1_000_000_000, 1_000_000_000, 1_000_000_000},
	}
	for _, tc := range cases {
		got := scaleUnits(tc.fontUnits, tc.size, tc.upem)
		if got != tc.want {
			t.Errorf("scaleUnits(%d, %d, %d) = %d, want %d", tc.fontUnits, tc.size, tc.upem, got, tc.want)
		}
	}
}

func TestStrongScript(t *testing.T) {
	if _, ok := strongScript(' '); ok {
		t.Fatal("space should not have strong script")
	}
	if _, ok := strongScript('\u0301'); ok {
		t.Fatal("combining acute accent should not have strong script")
	}
	if _, ok := strongScript('\ue000'); ok {
		t.Fatal("private use code point should not have strong script")
	}
	if got, ok := strongScript('A'); !ok || got != ucd16.ScriptLatin {
		t.Fatalf("strongScript('A') = (%v, %v), want (Latin, true)", got, ok)
	}
	if got, ok := strongScript('漢'); !ok || got != ucd16.ScriptHan {
		t.Fatalf("strongScript('漢') = (%v, %v), want (Han, true)", got, ok)
	}
}

func TestCheckScript(t *testing.T) {
	allowed := []rune{' ', '\u0301', 'A', 'Ω', 'Д', 'Ա', 'ა', '漢', 'あ', 'ア', '한'}
	for _, r := range allowed {
		if err := checkScript(r); err != nil {
			t.Errorf("checkScript(%q U+%04X) unexpected error: %v", r, r, err)
		}
	}

	hebrewErr := checkScript('א')
	if hebrewErr == nil || hebrewErr.Code != "not-implemented" || hebrewErr.Message != "right-to-left text is not implemented yet" {
		t.Fatalf("checkScript(Hebrew) = %+v, want not-implemented", hebrewErr)
	}

	for _, tc := range []struct {
		r    rune
		want string
	}{
		{'ع', "`ع` (U+0639) is Arabic, which layout version 1 does not support"},
		{'ก', "`ก` (U+0E01) is Thai, which layout version 1 does not support"},
	} {
		err := checkScript(tc.r)
		if err == nil || err.Code != "unsupported-script" || err.Message != tc.want {
			t.Errorf("checkScript(%q) = %+v, want unsupported-script %q", tc.r, err, tc.want)
		}
	}
}

func TestShaperClustersLigatureAndFeatures(t *testing.T) {
	fonts := loadTestFonts(t, "../compile/fonts/serif-regular.ttf")
	s := newShaper()

	// Multi-byte UTF-8 byte offsets as clusters.
	mbText := "éa" // 'é' is 2 bytes (0..2), 'a' is at byte 2.
	mb, err := s.shape(fonts, 0, nil, mbText)
	if err != nil {
		t.Fatalf("shape(%q): %v", mbText, err)
	}
	if len(mb.starts) != 2 {
		t.Fatalf("shape(%q) got %d glyphs, want 2", mbText, len(mb.starts))
	}
	if mb.starts[0].cluster != 0 || mb.starts[1].cluster != 2 {
		t.Fatalf("shape(%q) clusters = %v, want [0, 2]", mbText, mb.starts)
	}
	if got := mb.xAt(0); got != 0 {
		t.Errorf("xAt(0) = %d, want 0", got)
	}
	if got := mb.xAt(1); got != mb.starts[1].pen {
		t.Errorf("xAt(1) = %d, want next cluster pen %d", got, mb.starts[1].pen)
	}
	if got := mb.xAt(2); got != mb.starts[1].pen {
		t.Errorf("xAt(2) = %d, want %d", got, mb.starts[1].pen)
	}
	if got := mb.xAt(len(mbText)); got != mb.advance {
		t.Errorf("xAt(end) = %d, want advance %d", got, mb.advance)
	}

	// Ligature "fi" and liga=0 override.
	fiDefault, err := s.shape(fonts, 0, nil, "fi")
	if err != nil {
		t.Fatalf("shape(fi): %v", err)
	}
	ligaOff := []parser.Feature{{Tag: [4]byte{'l', 'i', 'g', 'a'}, Value: 0}}
	fiNoLiga, err := s.shape(fonts, 0, ligaOff, "fi")
	if err != nil {
		t.Fatalf("shape(fi, liga=0): %v", err)
	}
	if len(fiDefault.glyphs) != 1 {
		t.Fatalf("shape(fi) got %d glyphs, want 1 ligature glyph", len(fiDefault.glyphs))
	}
	if fiDefault.xAt(1) != fiDefault.advance {
		t.Errorf("xAt(1) inside fi ligature = %d, want advance %d", fiDefault.xAt(1), fiDefault.advance)
	}
	if len(fiNoLiga.glyphs) != 2 {
		t.Fatalf("shape(fi, liga=0) got %d glyphs, want 2", len(fiNoLiga.glyphs))
	}
	if fiNoLiga.starts[0].cluster != 0 || fiNoLiga.starts[1].cluster != 1 {
		t.Errorf("shape(fi, liga=0) clusters = %v, want [0, 1]", fiNoLiga.starts)
	}

	// Kerning pairs "AV" and "To".
	kernOff := []parser.Feature{{Tag: [4]byte{'k', 'e', 'r', 'n'}, Value: 0}}
	for _, pair := range []string{"AV", "To"} {
		withKern, err := s.shape(fonts, 0, nil, pair)
		if err != nil {
			t.Fatalf("shape(%s): %v", pair, err)
		}
		noKern, err := s.shape(fonts, 0, kernOff, pair)
		if err != nil {
			t.Fatalf("shape(%s, kern=0): %v", pair, err)
		}
		if withKern.advance >= noKern.advance {
			t.Errorf("pair %s advance with kern (%d) should be < without kern (%d)", pair, withKern.advance, noKern.advance)
		}
	}

	// Word cache and HarfBuzz font cache reuse.
	again, err := s.shape(fonts, 0, nil, "fi")
	if err != nil {
		t.Fatalf("second shape(fi): %v", err)
	}
	if again != fiDefault {
		t.Fatal("expected cached *shaped pointer to be reused")
	}
	if len(s.hbFonts) != 1 {
		t.Fatalf("expected 1 cached HarfBuzz font, got %d", len(s.hbFonts))
	}
	if fiNoLiga == fiDefault {
		t.Fatal("expected distinct cache entries for different features")
	}

	// Inline key (<= 4 features) vs fallback string key (> 4 features).
	four := []parser.Feature{
		{Tag: [4]byte{'l', 'i', 'g', 'a'}, Value: 0},
		{Tag: [4]byte{'c', 'l', 'i', 'g'}, Value: 0},
		{Tag: [4]byte{'c', 'a', 'l', 't'}, Value: 0},
		{Tag: [4]byte{'k', 'e', 'r', 'n'}, Value: 1},
	}
	five := append(append([]parser.Feature(nil), four...), parser.Feature{Tag: [4]byte{'s', 'm', 'c', 'p'}, Value: 1})
	fiveAlt := append(append([]parser.Feature(nil), four...), parser.Feature{Tag: [4]byte{'s', 'm', 'c', 'p'}, Value: 0})
	sh4a, err := s.shape(fonts, 0, four, "fi")
	if err != nil {
		t.Fatalf("shape(4 features): %v", err)
	}
	sh4b, err := s.shape(fonts, 0, four, "fi")
	if err != nil {
		t.Fatalf("shape(4 features) cached: %v", err)
	}
	if sh4a != sh4b {
		t.Fatal("expected cache hit for 4-feature inline key")
	}
	if allocs := testing.AllocsPerRun(10, func() {
		if _, err := s.shape(fonts, 0, four, "fi"); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs on 4-feature cache hit, got %v", allocs)
	}
	sh5a, err := s.shape(fonts, 0, five, "fi")
	if err != nil {
		t.Fatalf("shape(5 features): %v", err)
	}
	sh5b, err := s.shape(fonts, 0, fiveAlt, "fi")
	if err != nil {
		t.Fatalf("shape(5 features alt): %v", err)
	}
	if sh5a == sh4a || sh5a == sh5b {
		t.Fatal("expected distinct cache entries for 5-feature fallback keys")
	}

	// word() checks script and scales glyphs.
	glyphs, err := s.word(fonts, TextRun{
		Face: 0,
		Size: 10_500,
		Text: "Why",
	})
	if err != nil {
		t.Fatalf("word(Why): %v", err)
	}
	if len(glyphs) != 3 {
		t.Fatalf("word(Why) got %d glyphs, want 3", len(glyphs))
	}
	if _, err := s.word(fonts, TextRun{Face: 0, Size: 10_500, Text: "שלום"}); err == nil || err.Code != "not-implemented" {
		t.Fatalf("word(Hebrew) = %v, want not-implemented", err)
	}
}

func TestShaperMatchesRecordedArticleLine(t *testing.T) {
	fonts := loadTestFonts(t, "../compile/fonts/serif-regular.ttf")
	s := newShaper()
	upem := fonts.Faces[0].UnitsPerEm

	// From testdata/recorded/article.layout:
	//   font 0 10500 1a4f8b
	//   text 198952 70866 Why 96980 fixed 124805 layout
	why, err := s.shape(fonts, 0, nil, "Why ")
	if err != nil {
		t.Fatalf("shape(Why ): %v", err)
	}
	gotWhy := scaleUnits(why.advance, 10_500, upem)
	if want := int64(96980 - 70866); gotWhy != want {
		t.Errorf("scaled advance of %q = %d, want %d", "Why ", gotWhy, want)
	}

	fixed, err := s.shape(fonts, 0, nil, "fixed ")
	if err != nil {
		t.Fatalf("shape(fixed ): %v", err)
	}
	gotFixed := scaleUnits(fixed.advance, 10_500, upem)
	if want := int64(124805 - 96980); gotFixed != want {
		t.Errorf("scaled advance of %q = %d, want %d", "fixed ", gotFixed, want)
	}
}

func TestImageLoaderFormatsPlacementAndErrors(t *testing.T) {
	pngData := []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0, 0, 0, 13, 'I', 'H', 'D', 'R',
		0, 0, 0, 100, // width = 100px -> 75000 units
		0, 0, 0, 50, // height = 50px -> 37500 units
	}
	jpegData := []byte{
		0xff, 0xd8,
		0xff, 0xe0, 0, 4, 1, 2,
		0xff, 0xff, 0xc2, 0, 11, 8,
		0, 0x60, // height = 96px -> 72000 units
		1, 0x40, // width = 320px -> 240000 units
		1, 1, 0x11, 0,
	}
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 40"></svg>`)
	zeroPNG := []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0, 0, 0, 13, 'I', 'H', 'D', 'R',
		0, 0, 0, 0,
		0, 0, 0, 10,
	}

	doc := &parser.Document{
		Assets: []parser.Asset{
			{Line: 1, ID: "p", MediaType: "image/png", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString(pngData)},
			{Line: 2, ID: "j", MediaType: "image/jpeg", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString(jpegData)},
			{Line: 3, ID: "s", MediaType: "image/svg+xml", Encoding: parser.EncodingUTF8, Data: string(svgData)},
			{Line: 4, ID: "g", MediaType: "image/gif", Encoding: parser.EncodingUTF8, Data: "GIF89a"},
			{Line: 5, ID: "badpng", MediaType: "image/png", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString([]byte("nope"))},
			{Line: 6, ID: "zero", MediaType: "image/png", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString(zeroPNG)},
		},
	}

	var loader imageLoader
	var st style.Style

	// PNG natural size and cache hit.
	w, h, idx, err := loader.place(doc, "asset:p", &st, 500_000)
	if err != nil {
		t.Fatalf("place(p): %v", err)
	}
	if w != 75_000 || h != 37_500 || idx != 0 {
		t.Fatalf("place(p) = (%d, %d, %d), want (75000, 37500, 0)", w, h, idx)
	}
	idx2, err := loader.index(doc, "p")
	if err != nil || idx2 != 0 || len(loader.list) != 1 {
		t.Fatalf("index(p) second call = (%d, %v), len=%d", idx2, err, len(loader.list))
	}

	// Width-only preserves aspect ratio.
	stW := style.Style{Width: style.Size{Kind: style.SizeLength, Value: 50_000}}
	w, h, idx, err = loader.place(doc, "asset:p", &stW, 500_000)
	if err != nil || w != 50_000 || h != 25_000 || idx != 0 {
		t.Fatalf("place(p, width=50000) = (%d, %d, %d, %v)", w, h, idx, err)
	}

	// Height-only preserves aspect ratio.
	stH := style.Style{Height: style.Size{Kind: style.SizeLength, Value: 15_000}}
	w, h, idx, err = loader.place(doc, "asset:p", &stH, 500_000)
	if err != nil || w != 30_000 || h != 15_000 || idx != 0 {
		t.Fatalf("place(p, height=15000) = (%d, %d, %d, %v)", w, h, idx, err)
	}

	// JPEG clamped to available width preserving aspect ratio (240000x72000 -> 100000x30000).
	w, h, idx, err = loader.place(doc, "asset:j", &st, 100_000)
	if err != nil || w != 100_000 || h != 30_000 || idx != 1 {
		t.Fatalf("place(j, avail=100000) = (%d, %d, %d, %v)", w, h, idx, err)
	}

	// SVG uses viewBox already scaled to 1/1000pt (80px x 40px -> 60000 x 30000).
	w, h, idx, err = loader.place(doc, "asset:s", &st, 500_000)
	if err != nil || w != 60_000 || h != 30_000 || idx != 2 {
		t.Fatalf("place(s) = (%d, %d, %d, %v)", w, h, idx, err)
	}

	// Error cases.
	for _, tc := range []struct {
		target string
		code   string
	}{
		{"https://example.com/a.png", "external-image"},
		{"asset:missing", "unknown-asset"},
		{"asset:g", "bad-image"},
		{"asset:badpng", "bad-image"},
		{"asset:zero", "bad-image"},
	} {
		_, _, _, err := loader.place(doc, tc.target, &st, 500_000)
		var pe *parser.Error
		if !errors.As(err, &pe) || pe.Code != tc.code {
			t.Errorf("place(%q) err = %v, want code %q", tc.target, err, tc.code)
		}
	}
}
