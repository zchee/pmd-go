package layout

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

func fontAsset(id, mediaType string, data []byte) parser.Asset {
	return parser.Asset{
		Line:      1,
		ID:        id,
		MediaType: mediaType,
		Encoding:  parser.EncodingBase64,
		Data:      base64.StdEncoding.EncodeToString(data),
	}
}

func mustReadFont(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "compile", "fonts", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func TestLoadBundledFonts(t *testing.T) {
	files := []string{
		"mono-regular.ttf",
		"serif-bold-italic.ttf",
		"serif-bold.ttf",
		"serif-italic.ttf",
		"serif-regular.ttf",
	}
	doc := &parser.Document{}
	ids := make([]string, len(files))
	for i, name := range files {
		id := strings.TrimSuffix(name, ".ttf")
		ids[i] = id
		doc.Assets = append(doc.Assets, fontAsset(id, "font/ttf", mustReadFont(t, name)))
	}

	loadedFonts, err := loadFontsFromAssets(doc, ids, 10)
	if err != nil {
		t.Fatalf("loadFontsFromAssets: %v", err)
	}
	if len(loadedFonts.Faces) != len(files) {
		t.Fatalf("got %d faces, want %d", len(loadedFonts.Faces), len(files))
	}
	for i := range loadedFonts.Faces {
		f := &loadedFonts.Faces[i]
		if f.Asset != ids[i] {
			t.Errorf("face[%d].Asset = %q, want %q", i, f.Asset, ids[i])
		}
		if f.font == nil {
			t.Errorf("face[%d].font is nil", i)
		}
		if f.UnitsPerEm <= 0 {
			t.Errorf("face[%d].UnitsPerEm = %d, want > 0", i, f.UnitsPerEm)
		}
		if f.Ascent <= 0 {
			t.Errorf("face[%d].Ascent = %d, want > 0", i, f.Ascent)
		}
		if f.Descent <= 0 {
			t.Errorf("face[%d].Descent = %d, want > 0", i, f.Descent)
		}
		if f.UnderlineThick <= 0 {
			t.Errorf("face[%d].UnderlineThick = %d, want > 0", i, f.UnderlineThick)
		}
		if f.StrikeThick <= 0 {
			t.Errorf("face[%d].StrikeThick = %d, want > 0", i, f.StrikeThick)
		}
		if len(f.rawBytes) == 0 {
			t.Errorf("face[%d].rawBytes is empty", i)
		}
	}
}

// patchSFNT returns a copy of src with addTag/addData inserted or replaced and
// dropTag removed. Used to synthesize fonts with an fvar table or without hhea.
func patchSFNT(t *testing.T, src []byte, addTag [4]byte, addData []byte, dropTag [4]byte) []byte {
	t.Helper()
	if len(src) < 12 {
		t.Fatalf("font too short: %d", len(src))
	}
	sfntVersion := binary.BigEndian.Uint32(src[0:4])
	numTables := int(binary.BigEndian.Uint16(src[4:6]))

	type tbl struct {
		tag  [4]byte
		data []byte
	}
	var tables []tbl
	hasAdd := false
	for i := range numTables {
		off := 12 + i*16
		var tag [4]byte
		copy(tag[:], src[off:off+4])
		if dropTag != [4]byte{} && tag == dropTag {
			continue
		}
		tOff := binary.BigEndian.Uint32(src[off+8 : off+12])
		tLen := binary.BigEndian.Uint32(src[off+12 : off+16])
		data := slices.Clone(src[tOff : tOff+tLen])
		if addTag != [4]byte{} && tag == addTag {
			data = addData
			hasAdd = true
		}
		tables = append(tables, tbl{tag: tag, data: data})
	}
	if addTag != [4]byte{} && !hasAdd {
		tables = append(tables, tbl{tag: addTag, data: addData})
	}
	slices.SortFunc(tables, func(a, b tbl) int {
		return strings.Compare(string(a.tag[:]), string(b.tag[:]))
	})

	n := uint16(len(tables))
	entrySelector := uint16(0)
	searchRange := uint16(16)
	for searchRange*2 <= n*16 {
		searchRange *= 2
		entrySelector++
	}
	rangeShift := n*16 - searchRange

	var out []byte
	hdr := make([]byte, 12+len(tables)*16)
	binary.BigEndian.PutUint32(hdr[0:4], sfntVersion)
	binary.BigEndian.PutUint16(hdr[4:6], n)
	binary.BigEndian.PutUint16(hdr[6:8], searchRange)
	binary.BigEndian.PutUint16(hdr[8:10], entrySelector)
	binary.BigEndian.PutUint16(hdr[10:12], rangeShift)
	out = append(out, hdr...)

	for i, tb := range tables {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		tOff := uint32(len(out))
		out = append(out, tb.data...)
		rec := 12 + i*16
		copy(out[rec:rec+4], tb.tag[:])
		binary.BigEndian.PutUint32(out[rec+8:rec+12], tOff)
		binary.BigEndian.PutUint32(out[rec+12:rec+16], uint32(len(tb.data)))
	}
	return out
}

func makeMinimalFvar() []byte {
	// 16-byte fvar header + one 20-byte VariationAxisRecord.
	buf := make([]byte, 36)
	binary.BigEndian.PutUint16(buf[0:2], 1)  // majorVersion
	binary.BigEndian.PutUint16(buf[2:4], 0)  // minorVersion
	binary.BigEndian.PutUint16(buf[4:6], 16) // axesArrayOffset
	binary.BigEndian.PutUint16(buf[6:8], 2)  // countSizePairs
	binary.BigEndian.PutUint16(buf[8:10], 1) // axisCount
	binary.BigEndian.PutUint16(buf[10:12], 20)
	binary.BigEndian.PutUint16(buf[12:14], 0) // instanceCount
	binary.BigEndian.PutUint16(buf[14:16], 4) // instanceSize
	copy(buf[16:20], "wght")
	binary.BigEndian.PutUint32(buf[20:24], 100<<16)
	binary.BigEndian.PutUint32(buf[24:28], 400<<16)
	binary.BigEndian.PutUint32(buf[28:32], 900<<16)
	binary.BigEndian.PutUint16(buf[34:36], 256)
	return buf
}

func TestLoadFontValidation(t *testing.T) {
	validTTF := mustReadFont(t, "serif-regular.ttf")
	varTTF := patchSFNT(t, validTTF, [4]byte{'f', 'v', 'a', 'r'}, makeMinimalFvar(), [4]byte{})
	badFvarTTF := patchSFNT(t, validTTF, [4]byte{'f', 'v', 'a', 'r'}, []byte{0, 1}, [4]byte{})
	gvarTTF := patchSFNT(t, validTTF, [4]byte{'g', 'v', 'a', 'r'}, []byte{0, 1, 0, 0}, [4]byte{})
	cff2TTF := patchSFNT(t, validTTF, [4]byte{'C', 'F', 'F', '2'}, []byte{2, 0, 5, 0}, [4]byte{})
	colrTTF := patchSFNT(t, validTTF, [4]byte{'C', 'O', 'L', 'R'}, []byte{0, 0, 0, 0}, [4]byte{})
	cpalTTF := patchSFNT(t, validTTF, [4]byte{'C', 'P', 'A', 'L'}, []byte{0, 0, 0, 0}, [4]byte{})
	cbdtTTF := patchSFNT(t, validTTF, [4]byte{'C', 'B', 'D', 'T'}, []byte{0, 3, 0, 0}, [4]byte{})
	cblcTTF := patchSFNT(t, validTTF, [4]byte{'C', 'B', 'L', 'C'}, []byte{0, 3, 0, 0}, [4]byte{})
	sbixTTF := patchSFNT(t, validTTF, [4]byte{'s', 'b', 'i', 'x'}, []byte{0, 1, 0, 0}, [4]byte{})
	svgTTF := patchSFNT(t, validTTF, [4]byte{'S', 'V', 'G', ' '}, []byte{0, 0, 0, 0}, [4]byte{})
	noOutlinesTTF := patchSFNT(t, validTTF, [4]byte{}, nil, [4]byte{'g', 'l', 'y', 'f'})
	noHheaTTF := patchSFNT(t, validTTF, [4]byte{}, nil, [4]byte{'h', 'h', 'e', 'a'})

	tests := []struct {
		name     string
		assets   []parser.Asset
		reqID    string
		wantCode string
		wantMsg  string
	}{
		{
			name:     "missing asset",
			assets:   nil,
			reqID:    "nope",
			wantCode: "unknown-asset",
			wantMsg:  "no asset has the id `nope`",
		},
		{
			name:     "wrong media type",
			assets:   []parser.Asset{fontAsset("f1", "image/png", validTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is `image/png`, not `font/ttf` or `font/otf`",
		},
		{
			name:     "font collection rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", []byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x00"))},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "woff rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", []byte("wOFF\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"))},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "woff2 rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/otf", []byte("wOF2\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"))},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "typ1 rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/otf", []byte("typ1\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"))},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "short sfnt rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", []byte("\x00\x01\x00\x00short"))},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "unreadable font",
			assets:   []parser.Asset{fontAsset("f1", "font/otf", []byte("not a font"))},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "variable font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", varTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a variable font; embed one fixed style",
		},
		{
			name:     "malformed fvar table still rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", badFvarTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a variable font; embed one fixed style",
		},
		{
			name:     "gvar font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", gvarTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a variable font; embed one fixed style",
		},
		{
			name:     "CFF2 font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/otf", cff2TTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a variable font; embed one fixed style",
		},
		{
			name:     "COLR font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", colrTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a colour or bitmap font, which this version does not support",
		},
		{
			name:     "CPAL font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", cpalTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a colour or bitmap font, which this version does not support",
		},
		{
			name:     "CBDT font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", cbdtTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a colour or bitmap font, which this version does not support",
		},
		{
			name:     "CBLC font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", cblcTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a colour or bitmap font, which this version does not support",
		},
		{
			name:     "sbix font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", sbixTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a colour or bitmap font, which this version does not support",
		},
		{
			name:     "SVG font rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", svgTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is a colour or bitmap font, which this version does not support",
		},
		{
			name:     "missing outline table rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", noOutlinesTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` is not a font this version can read",
		},
		{
			name:     "missing hhea rejected",
			assets:   []parser.Asset{fontAsset("f1", "font/ttf", noHheaTTF)},
			reqID:    "f1",
			wantCode: "bad-font",
			wantMsg:  "asset `f1` has no `hhea` table",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := &parser.Document{Assets: tc.assets}
			_, err := loadFontsFromAssets(doc, []string{tc.reqID}, 42)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.wantCode)
			}
			var perr *parser.Error
			if !errors.As(err, &perr) {
				t.Fatalf("expected *parser.Error, got %T: %v", err, err)
			}
			if perr.Line != 42 {
				t.Errorf("Line = %d, want 42", perr.Line)
			}
			if perr.Code != tc.wantCode {
				t.Errorf("Code = %q, want %q", perr.Code, tc.wantCode)
			}
			if perr.Message != tc.wantMsg {
				t.Errorf("Message = %q, want %q", perr.Message, tc.wantMsg)
			}
		})
	}
}

func TestCandidatesAndForChar(t *testing.T) {
	doc := &parser.Document{
		Assets: []parser.Asset{
			fontAsset("serif", "font/ttf", mustReadFont(t, "serif-regular.ttf")),
			fontAsset("mono", "font/ttf", mustReadFont(t, "mono-regular.ttf")),
		},
	}
	fonts, err := loadFontsFromAssets(doc, []string{"serif", "mono"}, 1)
	if err != nil {
		t.Fatalf("loadFontsFromAssets: %v", err)
	}
	fonts.Faces[0].Family = "Serif"
	fonts.Faces[1].Family = "Mono"

	cands := fonts.Candidates([]string{"Missing", "Mono", "Serif"}, 400, false)
	if !slices.Equal(cands, []int{1, 0}) {
		t.Fatalf("Candidates = %v, want [1 0]", cands)
	}
	if got, ok := fonts.Primary([]string{"Missing", "Mono", "Serif"}, 400, false); !ok || got != 1 {
		t.Fatalf("Primary = (%d, %v), want (1, true)", got, ok)
	}
	if got, ok := fonts.Primary([]string{"Missing"}, 400, false); ok || got != -1 {
		t.Fatalf("Primary(missing) = (%d, %v), want (-1, false)", got, ok)
	}

	idx, perr := fonts.ForChar(cands, []string{"Mono", "Serif"}, 400, false, 'A')
	if perr != nil {
		t.Fatalf("ForChar('A'): %v", perr)
	}
	if idx != 1 {
		t.Errorf("ForChar('A') = %d, want 1", idx)
	}

	// Empty candidates without font-family.
	if _, perr := fonts.ForChar(nil, nil, 700, true, 'A'); perr == nil ||
		perr.Code != "no-font" ||
		perr.Message != "no embedded face at weight 700 italic: no `font-family` is set" {
		t.Errorf("ForChar(no family) = %v", perr)
	}

	// Empty candidates with font-family.
	if _, perr := fonts.ForChar(nil, []string{"Foo", "Bar"}, 400, false, 'A'); perr == nil ||
		perr.Code != "no-font" ||
		perr.Message != "no embedded face at weight 400: `font-family` is Foo, Bar" {
		t.Errorf("ForChar(with family) = %v", perr)
	}

	// Glyph absent from bundled subset fonts.
	if _, perr := fonts.ForChar(cands, []string{"Mono", "Serif"}, 400, false, '\u3042'); perr == nil ||
		perr.Code != "missing-glyph" ||
		perr.Message != "no embedded font has a glyph for `\u3042` (U+3042)" {
		t.Errorf("ForChar(U+3042) = %v", perr)
	}
}

func TestPageSVG(t *testing.T) {
	doc := &parser.Document{
		Assets: []parser.Asset{
			fontAsset("serif", "font/ttf", mustReadFont(t, "serif-regular.ttf")),
		},
	}
	loadedFonts, err := loadFontsFromAssets(doc, []string{"serif"}, 1)
	if err != nil {
		t.Fatalf("loadFontsFromAssets: %v", err)
	}
	gidA, ok := loadedFonts.Faces[0].font.NominalGlyph('A')
	if !ok {
		t.Fatalf("serif font missing glyph 'A'")
	}
	imgBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}

	res := &Result{
		Page:  Page{Width: 612000, Height: 792000},
		fonts: loadedFonts,
		Images: []Image{
			{ID: "logo", MediaType: "image/png", Bytes: imgBytes, Width: 10000, Height: 5000},
		},
		Pages: [][]Item{
			{
				{Kind: ItemPart, Part: Part{Kind: PartText, Line: 1}},
				{Kind: ItemLang, HasLang: true, Lang: "en"},
				{Kind: ItemAnchor, X: 72000, Y: 72000, ID: "top"},
				{Kind: ItemRect, X: 10000, Y: 20000, Width: 30000, Height: 4000, Color: parser.RGB{0x11, 0x22, 0x33}},
				{
					Kind: ItemText,
					Run: TextRun{
						X:        72000,
						Baseline: 100000,
						Face:     0,
						Size:     12000,
						Color:    parser.RGB{0x00, 0x00, 0x00},
						Text:     "AA",
						Glyphs: []Glyph{
							{ID: uint32(gidA), X: 0, Y: 0, Cluster: 0},
							{ID: uint32(gidA), X: 8000, Y: 1000, Cluster: 1},
						},
					},
				},
				{Kind: ItemImage, X: 50000, Y: 60000, Width: 10000, Height: 5000, Image: 0},
				{Kind: ItemLink, X: 72000, Y: 88000, Width: 16000, Height: 12000, Target: "https://example.com"},
			},
		},
	}

	svg := res.PageSVG(0)
	wantSubstrings := []string{
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 612.000 792.000" width="612.000pt" height="792.000pt">`,
		`<rect width="612.000" height="792.000" fill="#fff"/>`,
		`<defs>`,
		`<path id="f0g`,
		`d="M`,
		`<rect x="10.000" y="20.000" width="30.000" height="4.000" fill="#112233"/>`,
		`<g fill="#000000"><use href="#f0g`,
		`transform="translate(72.000 100.000) scale(`,
		`transform="translate(80.000 99.000) scale(`,
		`<image x="50.000" y="60.000" width="10.000" height="5.000" preserveAspectRatio="none" href="data:image/png;base64,` + base64.StdEncoding.EncodeToString(imgBytes) + `"/>`,
		`</svg>`,
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(svg, want) {
			t.Errorf("PageSVG missing %q\nSVG:\n%s", want, svg)
		}
	}
	if strings.Count(svg, `<path id="f0g`) != 1 {
		t.Errorf("expected distinct glyph outline defined once, SVG:\n%s", svg)
	}
	for _, unwanted := range []string{"<a ", "example.com", "top"} {
		if strings.Contains(svg, unwanted) {
			t.Errorf("PageSVG should omit non-visual item %q", unwanted)
		}
	}
}

func TestPageSVGEdgeCases(t *testing.T) {
	doc := &parser.Document{
		Assets: []parser.Asset{
			fontAsset("serif", "font/ttf", mustReadFont(t, "serif-regular.ttf")),
		},
	}
	loadedFonts, err := loadFontsFromAssets(doc, []string{"serif"}, 1)
	if err != nil {
		t.Fatalf("loadFontsFromAssets: %v", err)
	}
	gidA, ok := loadedFonts.Faces[0].font.NominalGlyph('A')
	if !ok {
		t.Fatal("serif font missing glyph 'A'")
	}

	// UnitsPerEm == 0 must skip drawing without panic or Inf/NaN.
	zeroFonts := &fonts{
		Faces: []face{{
			Asset:      "zero",
			font:       loadedFonts.Faces[0].font,
			UnitsPerEm: 0,
		}},
	}
	resZero := &Result{
		Page:  Page{Width: 100000, Height: 100000},
		fonts: zeroFonts,
		Pages: [][]Item{{
			{
				Kind: ItemText,
				Run: TextRun{
					X:        10000,
					Baseline: 20000,
					Face:     0,
					Size:     12000,
					Glyphs:   []Glyph{{ID: uint32(gidA)}},
				},
			},
		}},
	}
	svgZero := resZero.PageSVG(0)
	if strings.Contains(svgZero, "Inf") || strings.Contains(svgZero, "NaN") || strings.Contains(svgZero, "<use ") {
		t.Fatalf("unexpected output for UnitsPerEm == 0:\n%s", svgZero)
	}

	// Negative size must format scale without double minus; zero size without -0;
	// image MediaType must be XML-escaped.
	resEdge := &Result{
		Page:  Page{Width: 100000, Height: 100000},
		fonts: loadedFonts,
		Images: []Image{{
			ID:        "img",
			MediaType: `image/svg+xml" onload="x&<y'>`,
			Bytes:     []byte{1, 2, 3},
		}},
		Pages: [][]Item{{
			{
				Kind: ItemText,
				Run: TextRun{
					X:        10000,
					Baseline: 20000,
					Face:     0,
					Size:     -1000,
					Glyphs:   []Glyph{{ID: uint32(gidA)}},
				},
			},
			{
				Kind: ItemText,
				Run: TextRun{
					X:        10000,
					Baseline: 40000,
					Face:     0,
					Size:     0,
					Glyphs:   []Glyph{{ID: uint32(gidA)}},
				},
			},
			{Kind: ItemImage, X: 0, Y: 0, Width: 10000, Height: 10000, Image: 0},
		}},
	}
	svgEdge := resEdge.PageSVG(0)
	if strings.Contains(svgEdge, "--") {
		t.Fatalf("negative scale produced double minus:\n%s", svgEdge)
	}
	if strings.Contains(svgEdge, "scale(0 -0)") {
		t.Fatalf("zero scale produced -0:\n%s", svgEdge)
	}
	if strings.Contains(svgEdge, `onload="x`) {
		t.Fatalf("MediaType was not XML-escaped:\n%s", svgEdge)
	}
	if !strings.Contains(svgEdge, `data:image/svg+xml&#34; onload=&#34;x&amp;&lt;y&#39;&gt;;base64,`) {
		t.Fatalf("expected XML-escaped MediaType:\n%s", svgEdge)
	}
}
