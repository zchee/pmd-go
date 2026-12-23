package layout

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/zchee/pmd-go/internal/flatepng"
	"github.com/zchee/pmd-go/internal/num128"
	"github.com/zchee/pmd-go/internal/sfnt"
	"github.com/zchee/pmd-go/internal/svgdraw"
	"github.com/zchee/pmd-go/parser"
)

func pdfStreams(t *testing.T, pdf []byte) [][]byte {
	t.Helper()
	objs, ok := unpackObjects(pdf)
	if !ok {
		t.Fatal("unpackObjects failed")
	}
	var out [][]byte
	for _, body := range objs {
		body, ok := bytes.CutSuffix(body, []byte("\nendstream"))
		if !ok {
			continue
		}
		dictEnd := bytes.Index(body, []byte(" >>\nstream\n"))
		if dictEnd < 0 {
			t.Fatalf("missing stream delimiter in %q", body)
		}
		dict := string(body[:dictEnd+len(" >>\nstream\n")])
		data := body[dictEnd+len(" >>\nstream\n"):]
		if strings.HasPrefix(dict, "<< /Type /ObjStm ") || strings.HasPrefix(dict, "<< /Type /XRef ") {
			continue
		}
		wantLen := fmt.Sprintf("/Length %d >>", len(data))
		if !strings.Contains(dict, wantLen) {
			t.Fatalf("stream dict %q missing %q", dict, wantLen)
		}
		if strings.Contains(dict, "/Filter /FlateDecode") && !strings.Contains(dict, "/Predictor") {
			inflated, err := flatepng.DecompressZlib(data)
			if err != nil {
				t.Fatalf("decompress stream failed: %v", err)
			}
			out = append(out, inflated)
		} else {
			out = append(out, slices.Clone(data))
		}
	}
	return out
}

func makeRun(text string, glyphs [][2]uint32) TextRun {
	gs := make([]Glyph, len(glyphs))
	for i, g := range glyphs {
		gs[i] = Glyph{ID: g[0], Cluster: g[1]}
	}
	return TextRun{
		Size:   10_000,
		Text:   text,
		Glyphs: gs,
	}
}

func makeTestFontUse() *fontUse {
	adv := make([]uint16, 10)
	for i := range adv {
		adv[i] = 500
	}
	return &fontUse{
		unitsPerEm: 1000,
		advances:   adv,
		text:       make(map[uint16]string),
		used:       make(map[uint16]struct{}),
	}
}

func strPtr(s string) *string { return &s }

func testImageRGBA(x, y int) [4]byte {
	return [4]byte{
		byte(x*29 + y*3),
		byte(y*31 + x),
		byte(x * y * 7),
		byte(x*40 + y*20),
	}
}

func testPixels(width, height int, fn func(x, y int) []byte) []byte {
	var out []byte
	for y := range height {
		for x := range width {
			out = append(out, fn(x, y)...)
		}
	}
	return out
}

func testSmallPixels(width, height, bits int, fn func(x, y int) byte) []byte {
	stride := (width*bits + 7) / 8
	rows := make([]byte, stride*height)
	for y := range height {
		for x := range width {
			rows[y*stride+x*bits/8] |= fn(x, y) << (8 - bits - (x*bits)%8)
		}
	}
	return rows
}

func readTestImage(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "images", name))
	if err != nil {
		t.Fatalf("read test image %s: %v", name, err)
	}
	return data
}

func writeTestPNG(t *testing.T, name string) (string, [][]byte) {
	t.Helper()
	img := Image{
		ID:        strings.TrimSuffix(name, ".png"),
		MediaType: "image/png",
		Bytes:     readTestImage(t, name),
	}
	var objs pdfObjects
	id, err := writeImage(&objs, &img)
	if err != nil {
		t.Fatalf("writeImage(%s): %v", name, err)
	}
	if id != len(objs.bodies) {
		t.Fatalf("expected image object %d after mask, got %d", len(objs.bodies), id)
	}
	pdf := objs.finish(1, 1)
	return string(pdf), pdfStreams(t, pdf)
}

func loadCompileFont(t *testing.T, filename string) ([]byte, face) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "compile", "fonts", filename))
	if err != nil {
		t.Fatalf("read font %s: %v", filename, err)
	}
	loader, err := opentype.NewLoader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse font %s: %v", filename, err)
	}
	f, err := font.NewFont(loader)
	if err != nil {
		t.Fatalf("load font %s: %v", filename, err)
	}
	return raw, face{
		Asset:      strings.TrimSuffix(filename, ".ttf"),
		font:       f,
		rawBytes:   raw,
		UnitsPerEm: int64(f.Upem()),
	}
}

func shapeWord(t *testing.T, fc *face, faceIdx int, x, baseline, size Units, color parser.RGB, word string) TextRun {
	t.Helper()
	parsed, ok := sfnt.Parse(fc.rawBytes)
	if !ok {
		t.Fatalf("sfnt.Parse(%s) failed", fc.Asset)
	}
	var glyphs []Glyph
	var pen Units
	for byteIdx, r := range word {
		gid, ok := fc.font.NominalGlyph(r)
		if !ok {
			t.Fatalf("font %s missing glyph %q (U+%04X)", fc.Asset, r, r)
		}
		glyphs = append(glyphs, Glyph{
			ID:      uint32(gid),
			X:       pen,
			Cluster: uint32(byteIdx),
		})
		adv, _ := parsed.AdvanceWidth(uint16(gid))
		pen += num128.MulDivRound(int64(adv), size, fc.UnitsPerEm)
	}
	return TextRun{
		X:        x,
		Baseline: baseline,
		Face:     faceIdx,
		Size:     size,
		Color:    color,
		Text:     word,
		Glyphs:   glyphs,
	}
}

func makeSyntheticJPEG(components byte, width, height uint16) []byte {
	var buf []byte
	buf = append(buf, 0xff, 0xd8)             // SOI
	buf = append(buf, 0xff, 0xe0, 0, 4, 1, 2) // APP0
	sofLen := uint16(8 + 3*uint16(components))
	buf = append(buf, 0xff, 0xc0) // SOF0 marker
	buf = binary.BigEndian.AppendUint16(buf, sofLen)
	buf = append(buf, 8) // precision
	buf = binary.BigEndian.AppendUint16(buf, height)
	buf = binary.BigEndian.AppendUint16(buf, width)
	buf = append(buf, components)
	for i := range int(components) {
		buf = append(buf, byte(i+1), 0x11, 0)
	}
	buf = append(buf, 0xff, 0xd9) // EOI
	return buf
}

func TestFormattingHelpers(t *testing.T) {
	if got := thousandths(70866); got != "70.866" {
		t.Fatalf("thousandths(70866) = %q", got)
	}
	if got := thousandths(11000); got != "11" {
		t.Fatalf("thousandths(11000) = %q", got)
	}
	if got := thousandths(-500); got != "-0.5" {
		t.Fatalf("thousandths(-500) = %q", got)
	}
	if got := thousandths(0); got != "0" {
		t.Fatalf("thousandths(0) = %q", got)
	}
	if got := thousandths(1050); got != "1.05" {
		t.Fatalf("thousandths(1050) = %q", got)
	}
	if got := pdfTextString("Q3 (draft) \\ 1"); got != `(Q3 \(draft\) \\ 1)` {
		t.Fatalf("pdfTextString ASCII = %q", got)
	}
	if got := pdfTextString("Año"); got != "<FEFF004100F1006F>" {
		t.Fatalf("pdfTextString Latin = %q", got)
	}
	if got := pdfTextString("😀"); got != "<FEFFD83DDE00>" {
		t.Fatalf("pdfTextString emoji = %q", got)
	}
	if got := pdfDate("2026-10-05"); got != "D:20261005" {
		t.Fatalf("pdfDate = %q", got)
	}
	if got := pdfDate("2026-10-05T14:30:00Z"); got != "D:20261005143000Z" {
		t.Fatalf("pdfDate Z = %q", got)
	}
	if got := pdfDate("2026-10-05T14:30:00+02:00"); got != "D:20261005143000+02'00'" {
		t.Fatalf("pdfDate +02:00 = %q", got)
	}
	if got := pdfDate("2026-10-05T14:30:00-05:30"); got != "D:20261005143000-05'30'" {
		t.Fatalf("pdfDate -05:30 = %q", got)
	}
	if got := pdfFontName("serif bold/1"); got != "serif_bold_1" {
		t.Fatalf("pdfFontName = %q", got)
	}
	if got := pdfName("extra large"); got != "/extra#20large" {
		t.Fatalf("pdfName space = %q", got)
	}
	if got := pdfName("a/b#(c)"); got != "/a#2Fb#23#28c#29" {
		t.Fatalf("pdfName delims = %q", got)
	}
	if got := pdfName("café"); got != "/caf#C3#A9" {
		t.Fatalf("pdfName utf8 = %q", got)
	}
}

func TestObjectsPackAndUnpack(t *testing.T) {
	var objs pdfObjects
	first := objs.reserve()
	second := objs.stream("/Kind /Test", []byte("data"))
	objs.setString(first, "<< /Next 2 0 R >>")
	for i := range pdfPack {
		objs.addString(fmt.Sprintf("<< /Number %d >>", i))
	}
	bodies := slices.Clone(objs.bodies)
	pdf := objs.finish(first, second)

	if !bytes.HasPrefix(pdf, []byte("%PDF-1.7\n")) {
		t.Fatal("missing PDF 1.7 header")
	}
	rawStream := "2 0 obj\n<< /Kind /Test /Length 4 >>\nstream\ndata\nendstream\nendobj\n"
	if idx := bytes.Index(pdf, []byte(rawStream)); idx != 15 {
		t.Fatalf("stream offset = %d, want 15", idx)
	}
	if bytes.Contains(pdf, []byte("/Next")) {
		t.Fatal("non-stream object should be compressed inside ObjStm")
	}

	read, ok := unpackObjects(pdf)
	if !ok {
		t.Fatal("unpackObjects failed")
	}
	if len(read) != len(bodies)+3 {
		t.Fatalf("unpacked len = %d, want %d", len(read), len(bodies)+3)
	}
	for i := range bodies {
		if !bytes.Equal(read[i], bodies[i]) {
			t.Fatalf("object %d mismatch: got %q want %q", i+1, read[i], bodies[i])
		}
	}
	if got := string(read[len(bodies)]); !strings.HasPrefix(got, "<< /Type /ObjStm /N 200 /First 1626 /Filter") {
		t.Fatalf("ObjStm 0 = %q", got)
	}
	if got := string(read[len(bodies)+1]); !strings.HasPrefix(got, "<< /Type /ObjStm /N 1 /First 6 /Filter") {
		t.Fatalf("ObjStm 1 = %q", got)
	}
	if got := string(read[len(bodies)+2]); !strings.HasPrefix(got, "<< /Type /XRef /Size 206 /W [1 2 2] /Root 1 0 R /Info 2 0 R /Filter") {
		t.Fatalf("XRef = %q", got)
	}
	tableIdx := bytes.Index(pdf, []byte("205 0 obj\n<< /Type /XRef "))
	wantTail := fmt.Sprintf("\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", tableIdx)
	if !bytes.HasSuffix(pdf, []byte(wantTail)) {
		t.Fatalf("bad PDF trailer, want suffix %q", wantTail)
	}
	if got := Unpack(pdf); !bytes.Contains(got, []byte("<< /Next 2 0 R >>")) {
		t.Fatal("Unpack missing unpacked object body")
	}
	if Unpack(pdf[:len(pdf)-1]) != nil {
		t.Fatal("truncated PDF should return nil")
	}
	moved := bytes.Replace(pdf, []byte(fmt.Sprintf("startxref\n%d\n", tableIdx)), []byte("startxref\n15\n"), 1)
	if Unpack(moved) != nil {
		t.Fatal("corrupted startxref should return nil")
	}
}

func TestFontUseAndContentRun(t *testing.T) {
	fu := makeTestFontUse()
	r1 := makeRun("office", [][2]uint32{{1, 0}, {2, 1}, {3, 4}, {4, 5}})
	if !fu.note(&r1) {
		t.Fatal("expected plain ligature mapping")
	}
	if fu.text[2] != "ffi" || fu.text[4] != "e" {
		t.Fatalf("unexpected text map: %v", fu.text)
	}
	r2 := makeRun("é", [][2]uint32{{4, 0}, {5, 0}})
	if fu.note(&r2) {
		t.Fatal("expected non-plain combining mapping")
	}
	r3 := makeRun(" ", [][2]uint32{{6, 0}})
	if !fu.note(&r3) {
		t.Fatal("expected plain space mapping")
	}
	r4 := makeRun("\u00a0", [][2]uint32{{6, 0}})
	if fu.note(&r4) {
		t.Fatal("expected non-plain conflicting glyph mapping")
	}
	if len(fu.used) != 6 {
		t.Fatalf("used count = %d, want 6", len(fu.used))
	}

	// Glyph positioning and raised glyph / ActualText.
	fu2 := makeTestFontUse()
	c := newPDFContent(100_000)
	word := makeRun("abc", [][2]uint32{{1, 0}, {2, 1}, {3, 2}})
	word.X, word.Baseline = 20_000, 30_000
	word.Glyphs[1].X, word.Glyphs[2].X = 5_000, 9_000
	c.run(&word, fu2, true, false, 0)
	c.text(false)
	want := "BT\n0 0 0 rg\n/F0 10 Tf\n1 0 0 1 20 70 Tm\n[<00010002>100<0003>] TJ\nET\n"
	if c.out.String() != want {
		t.Fatalf("got %q, want %q", c.out.String(), want)
	}
	c.out.Reset()
	word.Glyphs[1].Y = 2_000
	c.run(&word, fu2, false, false, 0)
	wantRaised := "BT\n1 0 0 1 20 70 Tm\n/Span << /ActualText <FEFF006100620063> >> BDC\n[<0001>] TJ 2 Ts [<0002>] TJ 0 Ts [100<0003>] TJ\nEMC\n"
	if c.out.String() != wantRaised {
		t.Fatalf("got %q, want %q", c.out.String(), wantRaised)
	}

	// Space insertion after words.
	fuSpace := makeTestFontUse()
	fuSpace.hasSpace = true
	fuSpace.space = 3
	makeWord := func(x, baseline Units) TextRun {
		r := makeRun("a", [][2]uint32{{5, 0}})
		r.X, r.Baseline = x, baseline
		return r
	}
	first := makeWord(0, 0)
	if g, ok := fuSpace.spaceAfter(&first, []Item{{Kind: ItemText, Run: makeWord(8000, 0)}}); !ok || g != 3 {
		t.Fatalf("expected space after gap, got (%d, %v)", g, ok)
	}
	if g, ok := fuSpace.spaceAfter(&first, []Item{{Kind: ItemText, Run: makeWord(0, 12_000)}}); !ok || g != 3 {
		t.Fatalf("expected space after newline, got (%d, %v)", g, ok)
	}
	if _, ok := fuSpace.spaceAfter(&first, []Item{{Kind: ItemText, Run: makeWord(5000, 0)}}); ok {
		t.Fatal("unexpected space for continuing word")
	}
	if _, ok := fuSpace.spaceAfter(&first, []Item{{Kind: ItemPart, Part: Part{Kind: PartText, Line: 4}}, {Kind: ItemText, Run: makeWord(8000, 0)}}); ok {
		t.Fatal("unexpected space across part boundary")
	}
	if _, ok := fuSpace.spaceAfter(&first, nil); ok {
		t.Fatal("unexpected space at end of page")
	}
}

func TestAllPNGTestImages(t *testing.T) {
	for _, name := range []string{"rgba.png", "rgba-interlaced.png"} {
		pdf, streams := writeTestPNG(t, name)
		if !strings.Contains(pdf, "/Width 11 /Height 9 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 1 0 R") {
			t.Fatalf("%s missing SMask image dict", name)
		}
		if !strings.Contains(pdf, "/Width 11 /Height 9 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter") {
			t.Fatalf("%s missing gray SMask dict", name)
		}
		opacity := testPixels(11, 9, func(x, y int) []byte { return []byte{testImageRGBA(x, y)[3]} })
		colors := testPixels(11, 9, func(x, y int) []byte { p := testImageRGBA(x, y); return p[:3] })
		if len(streams) != 2 || !bytes.Equal(streams[0], opacity) || !bytes.Equal(streams[1], colors) {
			t.Fatalf("%s decoded pixel mismatch", name)
		}
	}

	pdf, streams := writeTestPNG(t, "graya16-interlaced.png")
	if strings.Count(pdf, "/ColorSpace /DeviceGray /BitsPerComponent 16") != 2 {
		t.Fatalf("graya16-interlaced missing 16-bit gray dicts")
	}
	gray := testPixels(5, 6, func(x, y int) []byte {
		return binary.BigEndian.AppendUint16(nil, uint16(x*4099+y*257))
	})
	opacity := testPixels(5, 6, func(x, y int) []byte {
		return binary.BigEndian.AppendUint16(nil, uint16(x*9000+y*5000))
	})
	if len(streams) != 2 || !bytes.Equal(streams[0], opacity) || !bytes.Equal(streams[1], gray) {
		t.Fatal("graya16-interlaced pixel mismatch")
	}

	for _, name := range []string{"palette.png", "palette-interlaced.png"} {
		pdf, streams := writeTestPNG(t, name)
		wantDict := "/ColorSpace [/Indexed /DeviceRGB 3 <FF000000FF000000FFFFFFFF>] /BitsPerComponent 2 /SMask 1 0 R"
		if !strings.Contains(pdf, wantDict) {
			t.Fatalf("%s missing indexed palette dict", name)
		}
		alphaTable := [4]byte{0, 128, 255, 255}
		wantAlpha := testPixels(7, 5, func(x, y int) []byte { return []byte{alphaTable[(x+2*y)%4]} })
		wantIdx := testSmallPixels(7, 5, 2, func(x, y int) byte { return byte((x + 2*y) % 4) })
		if len(streams) != 2 || !bytes.Equal(streams[0], wantAlpha) || !bytes.Equal(streams[1], wantIdx) {
			t.Fatalf("%s pixel mismatch", name)
		}
	}

	pdf, streams = writeTestPNG(t, "rgb-key.png")
	if !strings.Contains(pdf, "/Mask [32 32 32 32 7 7 ] /Filter /FlateDecode /DecodeParms << /Predictor 15 ") {
		t.Fatalf("rgb-key missing /Mask or /Predictor 15")
	}
	if len(streams) != 1 {
		t.Fatalf("rgb-key stream count = %d, want 1", len(streams))
	}

	pdf, streams = writeTestPNG(t, "rgb-interlaced.png")
	if strings.Contains(pdf, "/SMask") || strings.Contains(pdf, "/Predictor") {
		t.Fatal("rgb-interlaced should have no SMask or Predictor")
	}
	rgb := testPixels(11, 9, func(x, y int) []byte { p := testImageRGBA(x, y); return p[:3] })
	if len(streams) != 1 || !bytes.Equal(streams[0], rgb) {
		t.Fatal("rgb-interlaced pixel mismatch")
	}

	pdf, streams = writeTestPNG(t, "gray1-interlaced.png")
	if !strings.Contains(pdf, "/Width 13 /Height 10 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter") {
		t.Fatal("gray1-interlaced missing dict")
	}
	gray1 := testSmallPixels(13, 10, 1, func(x, y int) byte { return byte((x ^ y) & 1) })
	if len(streams) != 1 || !bytes.Equal(streams[0], gray1) {
		t.Fatal("gray1-interlaced pixel mismatch")
	}

	// Malformed PNGs report bad-image.
	good := readTestImage(t, "rgba.png")
	checkBad := func(label string, b []byte) {
		t.Helper()
		var objs pdfObjects
		_, err := writeImage(&objs, &Image{ID: "pic", MediaType: "image/png", Bytes: b})
		if err == nil || err.Code != "bad-image" {
			t.Fatalf("%s: got err %v, want bad-image", label, err)
		}
	}
	badType := slices.Clone(good)
	badType[25] = 5
	checkBad("invalid color type", badType)
	taller := slices.Clone(good)
	taller[23] = 10
	checkBad("taller than IDAT", taller)
	damaged := slices.Clone(good)
	damaged[60] ^= 0x55
	checkBad("corrupted IDAT", damaged)
	checkBad("truncated", good[:40])
}

func TestJPEGAndSVGDrawing(t *testing.T) {
	for _, tc := range []struct {
		comps byte
		space string
	}{
		{1, "/DeviceGray"},
		{3, "/DeviceRGB"},
		{4, "/DeviceCMYK /Decode [1 0 1 0 1 0 1 0]"},
	} {
		jpg := makeSyntheticJPEG(tc.comps, 32, 16)
		if _, _, c, ok := flatepng.JPEGInfo(jpg); !ok || c != tc.comps {
			t.Fatalf("JPEGInfo components = (%d, %v), want %d", c, ok, tc.comps)
		}
		var objs pdfObjects
		_, err := writeImage(&objs, &Image{
			ID:        "photo",
			MediaType: "image/jpeg",
			Bytes:     jpg,
			Width:     32 * 750,
			Height:    16 * 750,
		})
		if err != nil {
			t.Fatalf("writeImage jpeg(%d): %v", tc.comps, err)
		}
		body := string(objs.bodies[0])
		want := fmt.Sprintf("/Width 32 /Height 16 /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode", tc.space)
		if !strings.Contains(body, want) {
			t.Fatalf("jpeg dict %q missing %q", body, want)
		}
	}

	// Drawing aspect ratio and ExtGState.
	c := newPDFContent(100_000)
	place := [4]Units{10_000, 20_000, 30_000, 30_000}
	c.image(place, 3, nil)
	if c.out.String() != "q 30 0 0 30 10 50 cm /Im3 Do Q\n" {
		t.Fatalf("raster image op = %q", c.out.String())
	}
	d, err := svgdraw.Read(`<svg viewBox="5 5 40 20"><circle r="9" fill-opacity=".5"/></svg>`)
	if err != nil {
		t.Fatal(err)
	}
	c.out.Reset()
	c.image(place, 3, d)
	if c.out.String() != "q 0.75 0 0 0.75 10 57.5 cm /Im3 Do Q\n" {
		t.Fatalf("centered SVG op = %q", c.out.String())
	}
	d.Stretch = true
	c.out.Reset()
	c.image(place, 3, d)
	if c.out.String() != "q 0.75 0 0 1.5 10 50 cm /Im3 Do Q\n" {
		t.Fatalf("stretched SVG op = %q", c.out.String())
	}
	var objs pdfObjects
	writeDrawing(&objs, d)
	pdf := objs.finish(1, 1)
	wantDict := "/Subtype /Form /BBox [0 0 40 20] /Resources << /ExtGState << /G0 << /ca 0.5 /CA 1 >> >> >>"
	if !strings.Contains(string(pdf), wantDict) {
		t.Fatalf("drawing PDF missing %q", wantDict)
	}
	shapes := string(pdfStreams(t, pdf)[0])
	if !strings.HasPrefix(shapes, "1 0 0 -1 -5 25 cm\nq\nq\n/G0 gs\n0 0 0 rg\n9 0 m\n") || !strings.HasSuffix(shapes, "h\nf\nQ\nQ") {
		t.Fatalf("unexpected drawing stream %q", shapes)
	}

	// Unsupported SVG element -> not-implemented, malformed XML -> bad-image.
	if _, ferr := readDrawing(&Image{ID: "box", MediaType: "image/svg+xml", Bytes: []byte(`<svg width="10" height="10"><text>Hi</text></svg>`)}); ferr == nil || ferr.Code != "not-implemented" {
		t.Fatalf("expected not-implemented, got %v", ferr)
	}
	if _, ferr := readDrawing(&Image{ID: "box", MediaType: "image/svg+xml", Bytes: []byte(`<svg width="10" height="10"><rect></svg>`)}); ferr == nil || ferr.Code != "bad-image" {
		t.Fatalf("expected bad-image, got %v", ferr)
	}
}

func TestOutlineLinksNotesAndFields(t *testing.T) {
	// Outline hierarchy.
	headings := []parser.Heading{
		{Level: 1, Content: []parser.Inline{{Kind: parser.InlineText, Text: "One"}}},
		{Level: 2, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Two"}}},
		{Level: 4, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Three"}}},
		{Level: 2, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Four "}, {Kind: parser.InlineEmph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "again"}}}}},
		{Level: 1, Content: []parser.Inline{{Kind: parser.InlineImage, Alt: "x"}}},
		{Level: 1, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Five (5)"}}},
	}
	var objs pdfObjects
	root, ok := writeOutline(&objs, headings[:5], []outlinePlace{
		{0, "[0]"}, {1, "[1]"}, {2, "[2]"}, {3, "[3]"}, {4, "[4]"},
	})
	if !ok || root != 1 {
		t.Fatalf("writeOutline = (%d, %v)", root, ok)
	}
	wantOutline := []string{
		"<< /Type /Outlines /First 2 0 R /Last 2 0 R /Count 4 >>",
		"<< /Title (One) /Parent 1 0 R /Dest [0] /First 3 0 R /Last 5 0 R /Count 3 >>",
		"<< /Title (Two) /Parent 2 0 R /Dest [1] /Next 5 0 R /First 4 0 R /Last 4 0 R /Count 1 >>",
		"<< /Title (Three) /Parent 3 0 R /Dest [2] >>",
		"<< /Title (Four again) /Parent 2 0 R /Dest [3] /Prev 3 0 R >>",
	}
	for i, w := range wantOutline {
		if got := string(objs.bodies[i]); got != w {
			t.Fatalf("outline[%d] = %q, want %q", i, got, w)
		}
	}

	// Link actions.
	if got, ok := linkAction("#total"); !ok || got != "/Dest (total)" {
		t.Fatalf("linkAction #total = (%q, %v)", got, ok)
	}
	if got, ok := linkAction("#café"); !ok || got != "/Dest <FEFF00630061006600E9>" {
		t.Fatalf("linkAction utf16 = (%q, %v)", got, ok)
	}
	if got, ok := linkAction("https://example.org/a (b)?q=café"); !ok || got != `/A << /S /URI /URI (https://example.org/a%20\(b\)?q=caf%C3%A9) >>` {
		t.Fatalf("linkAction url = (%q, %v)", got, ok)
	}
	if _, ok := linkAction("asset:chart"); ok {
		t.Fatal("asset link should be skipped")
	}

	// Notes and highlights.
	checked, unchecked := true, false
	comment := parser.Comment{
		By:   strPtr("Sam (QA)"),
		Date: strPtr("2026-10-06T09:30:00+02:00"),
		Content: []parser.Block{
			{Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "First "}, {Kind: parser.InlineEmph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "line"}}}, {Kind: parser.InlineText, Text: "."}}},
			{Kind: parser.BlockList, Ticked: []*bool{&checked, &unchecked}, Items: [][]parser.Block{
				{{Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "seen"}}}},
				{{Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "agreed"}}}},
			}},
		},
	}
	entries := noteEntries(7, &comment)
	wantEntries := " /NM (comment-7) /Contents <FEFF004600690072007300740020006C0069006E0065002E000A26120020007300650065006E000A26100020006100670072006500650064> /T (Sam \\(QA\\)) /M (D:20261006093000+02'00')"
	if entries != wantEntries {
		t.Fatalf("noteEntries =\n%q\nwant\n%q", entries, wantEntries)
	}
	var noteObjs pdfObjects
	noteID, rect := writeNote(&noteObjs, " /NM (n)", [][4]Units{
		{100_000, 200_000, 50_000, 12_000},
		{70_000, 214_000, 30_000, 12_000},
	}, 800_000, 9)
	if noteID != 1 || rect != "[70 574 150 600]" {
		t.Fatalf("highlight note = (%d, %q)", noteID, rect)
	}
	wantHL := "<< /Type /Annot /Subtype /Highlight /Rect [70 574 150 600] /QuadPoints [100 600 150 600 100 588 150 588 70 586 100 586 70 574 100 574] /C [1 0.914 0.541] /CA 0 /AP << /N 9 0 R >> /NM (n) >>"
	if got := string(noteObjs.bodies[0]); got != wantHL {
		t.Fatalf("highlight body = %q, want %q", got, wantHL)
	}
	noteID2, rect2 := writeNote(&noteObjs, " /NM (n)", [][4]Units{{70_866, 100_000, 0, 0}}, 800_000, 9)
	if noteID2 != 2 || rect2 != "[48.866 680 68.866 700]" {
		t.Fatalf("block note = (%d, %q)", noteID2, rect2)
	}

	// valueWords and writeMark.
	wordItem := func(text string) Item { return Item{Kind: ItemText, Run: makeRun(text, nil)} }
	rectItem := Item{Kind: ItemRect, Width: 1, Height: 1}
	after := []Item{rectItem, wordItem("Ada"), rectItem, wordItem("Lovelace"), wordItem("Ada"), rectItem}
	if got := valueWords(after, "Ada  Lovelace"); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("valueWords = %v, want [1 3]", got)
	}
	if got := valueWords(after, "Adam"); len(got) != 0 {
		t.Fatalf("valueWords mismatch = %v, want empty", got)
	}
	var markObjs pdfObjects
	if id := writeMark(&markObjs, 9000, 9000, true, parser.RGB{255, 0, 0}); id != 1 {
		t.Fatalf("writeMark id = %d", id)
	}
	wantMark := "<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << >> /Length 31 >>\nstream\n1 0 0 rg 2.25 2.25 4.5 4.5 re f\nendstream"
	if got := string(markObjs.bodies[0]); got != wantMark {
		t.Fatalf("writeMark = %q, want %q", got, wantMark)
	}

	// writeFields with single, multi-widget, checkbox, named choice, and numbered choice.
	formDoc := &parser.Document{
		Form: &parser.Form{
			Entries: []parser.Entry{
				{Key: "who", Value: "Ada (L)"},
				{Key: "ok", Value: "yes"},
				{Key: "size", Value: "extra large"},
				{Key: "mode", Value: "Off"},
			},
		},
	}
	var fObjs pdfObjects
	mkField := func(kind, name, typed string, opts ...string) formField {
		ws := make([]formWidget, len(opts))
		for i, opt := range opts {
			var states *markPair
			if kind != "field" {
				states = &markPair{marked: 20, empty: 21}
			}
			ws[i] = formWidget{
				object:    fObjs.reserve(),
				entries:   "/W",
				states:    states,
				hasOption: kind == "choice",
				option:    opt,
			}
		}
		return formField{kind: kind, name: name, typed: typed, widgets: ws}
	}
	roots := writeFields(&fObjs, []formField{
		mkField("field", "who", "/Helv 9 Tf 0 0 0 rg", ""),
		mkField("field", "notes", "/Helv 9 Tf 0 0 0 rg", "", ""),
		mkField("check", "ok", "/ZaDb 0 Tf 1 0 0 rg", ""),
		mkField("choice", "size", "/ZaDb 0 Tf 0 g", "s", "extra large"),
		mkField("choice", "mode", "/ZaDb 0 Tf 0 g", "On", "Off"),
	}, formDoc)
	if roots != "1 0 R 9 0 R 4 0 R 10 0 R 11 0 R " {
		t.Fatalf("writeFields roots = %q", roots)
	}
	if got := string(fObjs.bodies[0]); got != "<< /W /FT /Tx /T (who) /TU (who) /DA (/Helv 9 Tf 0 0 0 rg) /V (Ada \\(L\\)) >>" {
		t.Fatalf("who field = %q", got)
	}
	if got := string(fObjs.bodies[10]); got != "<< /FT /Btn /Ff 32768 /T (mode) /TU (mode) /DA (/ZaDb 0 Tf 0 g) /V /1 /Opt [(On) (Off)] /Kids [7 0 R 8 0 R] >>" {
		t.Fatalf("mode field = %q", got)
	}
}

func TestStructureTreeBuilder(t *testing.T) {
	checked, unchecked := true, false
	doc := &parser.Document{
		Meta: []parser.Entry{{Key: "title", Value: "T"}},
		Body: []parser.Block{
			{Line: 5, Kind: parser.BlockHeading, Level: 1, Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "lang", Value: "fr"}}}, Content: []parser.Inline{{Kind: parser.InlineText, Text: "One"}}},
			{Line: 7, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Text "}, {Kind: parser.InlineImage, Alt: "a chart"}}},
			{Line: 9, Kind: parser.BlockList, Items: [][]parser.Block{
				{{Line: 9, Kind: parser.BlockList, Items: [][]parser.Block{
					{{Line: 9, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "inner"}}}},
				}}},
				{{Line: 10, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "second"}}}},
			}},
			{Line: 11, Kind: parser.BlockList, Ticked: []*bool{&checked, &unchecked}, Items: [][]parser.Block{
				{{Line: 11, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "done"}}}},
				{{Line: 12, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "open"}}}},
			}},
			{Line: 13, Kind: parser.BlockDirective, Name: "table", Children: []parser.Block{
				{Line: 14, Kind: parser.BlockTable, Align: []parser.Align{parser.AlignLeft, parser.AlignLeft},
					Head: []parser.TableRow{{Line: 14, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineText, Text: "A"}}}, {Join: parser.JoinBefore}}}},
					Rows: []parser.TableRow{{Line: 16, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineText, Text: "c"}}}, {Content: []parser.Inline{{Kind: parser.InlineText, Text: "d"}}}}}},
				},
			}},
			{Line: 19, Kind: parser.BlockDirective, Name: "note", Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "lang", Value: "de"}}}, Children: []parser.Block{
				{Line: 20, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "In a note."}}},
			}},
			{Line: 22, Kind: parser.BlockCode, Text: "code"},
			{Line: 24, Kind: parser.BlockRule},
		},
	}

	tree := newTagTree(doc)
	if _, ok := tree.write(&pdfObjects{}, nil, nil, nil); ok {
		t.Fatal("empty tree should not be written")
	}

	heading, _ := tree.part(Part{Kind: PartText, Line: 1})
	text, _ := tree.part(Part{Kind: PartText, Line: 3})
	outer, _ := tree.part(Part{Kind: PartMarker, Line: 5})
	inner, _ := tree.part(Part{Kind: PartMarker, Line: 5})
	if outer == inner {
		t.Fatal("nested markers on same line must return distinct elements")
	}
	item, _ := tree.part(Part{Kind: PartText, Line: 5})
	head, okHead := tree.part(Part{Kind: PartCell, Line: 10, Cell: 0})
	if !okHead {
		t.Fatal("expected TH cell")
	}
	if _, okJoined := tree.part(Part{Kind: PartCell, Line: 10, Cell: 1}); okJoined {
		t.Fatal("joined cell placeholder should have no element")
	}
	note, _ := tree.part(Part{Kind: PartText, Line: 16})
	if alt, ok := tree.nextSaid(text); !ok || alt != "a chart" {
		t.Fatalf("nextSaid = (%q, %v)", alt, ok)
	}
	if _, ok := tree.nextSaid(text); ok {
		t.Fatal("expected alt queue to be drained")
	}

	tree.mark(heading, 0, 0)
	tree.mark(text, 0, 1)
	link := tree.child(text, "Link", "")
	tree.hold(link)
	tree.mark(link, 0, 2)
	tree.object(link, 0, 50)
	tree.mark(outer, 0, 3)
	tree.mark(inner, 0, 4)
	tree.mark(item, 0, 5)
	tree.mark(head, 1, 0)
	tree.mark(note, 1, 1)

	var objs pdfObjects
	p0, p1 := objs.reserve(), objs.reserve()
	marked := [][]int{{heading, text, link, outer, inner, item}, {head, note}}
	root, ok := tree.write(&objs, []int{p0, p1}, marked, []int{link})
	if !ok || root != 3 {
		t.Fatalf("tree.write = (%d, %v)", root, ok)
	}
	joined := string(bytes.Join(objs.bodies[2:], []byte("\n")))
	for _, want := range []string{
		"<< /Type /StructTreeRoot /K 4 0 R /ParentTree ",
		"<< /S /H1 /P 4 0 R /Pg 1 0 R /Lang (fr) /K 0 >>",
		"<< /S /Lbl /P ",
		" /ActualText <FEFF2612> >>",
		" /ActualText <FEFF2610> >>",
		"/A << /O /List /ListNumbering /Disc >>",
		"/A << /O /Table /Scope /Column /ColSpan 2 >>",
		"<< /S /Div /P 4 0 R /Lang (de) /K ",
		"<< /Type /OBJR /Obj 50 0 R >>",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("structure tree missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "/S /Code") {
		t.Fatalf("unused Code element should be pruned:\n%s", joined)
	}
}

func TestEndToEndSyntheticPDF(t *testing.T) {
	regBytes, regFace := loadCompileFont(t, "serif-regular.ttf")
	boldBytes, boldFace := loadCompileFont(t, "serif-bold.ttf")
	monoBytes, monoFace := loadCompileFont(t, "mono-regular.ttf")
	loadedFonts := &fonts{Faces: []face{regFace, boldFace, monoFace}}

	checked, unchecked := true, false
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 20"><rect width="40" height="20" fill="#1a4f8b" fill-opacity="0.5"/></svg>`)
	jpegBytes := makeSyntheticJPEG(3, 16, 12)
	pngNames := []string{
		"rgba.png",
		"rgba-interlaced.png",
		"graya16-interlaced.png",
		"palette.png",
		"palette-interlaced.png",
		"rgb-key.png",
		"rgb-interlaced.png",
		"gray1-interlaced.png",
	}

	images := make([]Image, 0, len(pngNames)+2)
	for _, name := range pngNames {
		raw := readTestImage(t, name)
		w, h, ok := flatepng.PNGSize(raw)
		if !ok {
			t.Fatalf("PNGSize(%s) failed", name)
		}
		images = append(images, Image{
			ID:        strings.TrimSuffix(name, ".png"),
			MediaType: "image/png",
			Bytes:     raw,
			Width:     int64(w) * 750,
			Height:    int64(h) * 750,
		})
	}
	images = append(images,
		Image{ID: "photo", MediaType: "image/jpeg", Bytes: jpegBytes, Width: 16 * 750, Height: 12 * 750},
		Image{ID: "badge", MediaType: "image/svg+xml", Bytes: svgBytes, Width: 30_000, Height: 15_000},
	)

	doc := &parser.Document{
		Meta: []parser.Entry{
			{Key: "title", Value: "Quarterly Report"},
			{Key: "author", Value: "Ada Lovelace"},
			{Key: "author", Value: "Grace Hopper"},
			{Key: "subject", Value: "PDF Export"},
			{Key: "keyword", Value: "pmd"},
			{Key: "keyword", Value: "pdf"},
			{Key: "date", Value: "2026-10-05T14:30:00Z"},
			{Key: "lang", Value: "en"},
		},
		Assets: []parser.Asset{
			{ID: regFace.Asset, MediaType: "font/ttf", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString(regBytes)},
			{ID: boldFace.Asset, MediaType: "font/ttf", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString(boldBytes)},
			{ID: monoFace.Asset, MediaType: "font/ttf", Encoding: parser.EncodingBase64, Data: base64.StdEncoding.EncodeToString(monoBytes)},
		},
		Form: &parser.Form{
			Entries: []parser.Entry{
				{Key: "full-name", Value: "Ada Lovelace"},
				{Key: "agree", Value: "yes"},
				{Key: "size", Value: "extra large"},
			},
		},
		Body: []parser.Block{
			// body line 1 -> file line 12 (len(Meta)=8, +3+1=12)
			{Line: 12, Kind: parser.BlockHeading, Level: 1, Attrs: parser.Attrs{HasID: true, ID: "top"}, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Quarterly Report"}}},
			// body line 2 -> file line 13
			{Line: 13, Kind: parser.BlockParagraph, Content: []parser.Inline{
				{Kind: parser.InlineText, Text: "Visit "},
				{Kind: parser.InlineLink, Target: "https://example.org/doc", Content: []parser.Inline{{Kind: parser.InlineText, Text: "site"}}},
				{Kind: parser.InlineText, Text: " "},
				{Kind: parser.InlineImage, Alt: "Vector badge", Target: "asset:badge"},
			}},
			// body line 3 -> file line 14
			{Line: 14, Kind: parser.BlockList, Ticked: []*bool{&checked, &unchecked}, Items: [][]parser.Block{
				{{Line: 14, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "done"}}}},
				{{Line: 15, Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "open"}}}},
			}},
			// body line 5 -> file line 16
			{Line: 16, Kind: parser.BlockHeading, Level: 2, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Details"}}},
			// body line 6 -> file line 17
			{Line: 17, Kind: parser.BlockDirective, Name: "table", Children: []parser.Block{
				{Line: 18, Kind: parser.BlockTable, Align: []parser.Align{parser.AlignLeft, parser.AlignLeft},
					Head: []parser.TableRow{{Line: 18, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineText, Text: "K"}}}, {Content: []parser.Inline{{Kind: parser.InlineText, Text: "V"}}}}}},
					Rows: []parser.TableRow{{Line: 20, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineText, Text: "a"}}}, {Content: []parser.Inline{{Kind: parser.InlineText, Text: "b"}}}}}},
				},
			}},
			// body line 10 -> file line 21
			{Line: 21, Kind: parser.BlockParagraph, Content: []parser.Inline{
				{Kind: parser.InlineDirective, Name: "field", Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "name", Value: "full-name"}}}},
				{Kind: parser.InlineDirective, Name: "check", Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "name", Value: "agree"}}}},
				{Kind: parser.InlineDirective, Name: "choice", Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "name", Value: "size"}, {Key: "value", Value: "s"}}}},
				{Kind: parser.InlineDirective, Name: "choice", Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "name", Value: "size"}, {Key: "value", Value: "extra large"}}}},
			}},
		},
		Comments: &parser.Comments{
			Blocks: []parser.Block{
				{
					Line: 30, Kind: parser.BlockDirective, Name: "comment",
					Attrs: parser.Attrs{HasID: true, ID: "c1", Pairs: []parser.Entry{{Key: "by", Value: "Sam"}, {Key: "date", Value: "2026-10-06"}}},
					Children: []parser.Block{
						{Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Check figures."}}},
					},
				},
				{
					Line: 34, Kind: parser.BlockDirective, Name: "comment",
					Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "by", Value: "Jane"}, {Key: "re", Value: "c1"}}},
					Children: []parser.Block{
						{Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Confirmed."}}},
					},
				},
				{
					Line: 38, Kind: parser.BlockDirective, Name: "comment",
					Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "by", Value: "Ann"}}},
					Children: []parser.Block{
						{Kind: parser.BlockParagraph, Content: []parser.Inline{{Kind: parser.InlineText, Text: "Document note."}}},
					},
				},
			},
		},
	}

	accent := parser.RGB{0x1a, 0x4f, 0x8b}
	page1 := []Item{
		{Kind: ItemRect, X: 0, Y: 0, Width: 595_276, Height: 20_000, Color: parser.RGB{0xee, 0xee, 0xee}},
		{Kind: ItemPart, Part: Part{Kind: PartText, Line: 1}},
		{Kind: ItemAnchor, X: 70_000, Y: 70_000, ID: "top"},
		{Kind: ItemHeading, X: 70_000, Y: 70_000, Heading: 0},
		{Kind: ItemText, Run: shapeWord(t, &boldFace, 1, 70_000, 90_000, 18_000, parser.RGB{0, 0, 0}, "Quarterly")},
		{Kind: ItemText, Run: shapeWord(t, &boldFace, 1, 160_000, 90_000, 18_000, parser.RGB{0, 0, 0}, "Report")},

		{Kind: ItemPart, Part: Part{Kind: PartText, Line: 2}},
		{Kind: ItemComment, X: 70_000, Y: 110_000, Width: 40_000, Height: 14_000, Comment: 0},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 70_000, 120_000, 11_000, parser.RGB{0, 0, 0}, "Visit")},
		{Kind: ItemLang, HasLang: true, Lang: "fr"},
		{Kind: ItemLink, X: 105_000, Y: 108_000, Width: 35_000, Height: 16_000, Target: "https://example.org/doc"},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 108_000, 120_000, 11_000, accent, "site")},
		{Kind: ItemLang, HasLang: false},
		{Kind: ItemImage, X: 150_000, Y: 105_000, Width: 30_000, Height: 15_000, Image: len(images) - 1},

		// All 8 PNG images + JPEG on page 1 as decorative figures.
		{Kind: ItemImage, X: 70_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 0},
		{Kind: ItemImage, X: 95_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 1},
		{Kind: ItemImage, X: 120_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 2},
		{Kind: ItemImage, X: 145_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 3},
		{Kind: ItemImage, X: 170_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 4},
		{Kind: ItemImage, X: 195_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 5},
		{Kind: ItemImage, X: 220_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 6},
		{Kind: ItemImage, X: 245_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 7},
		{Kind: ItemImage, X: 270_000, Y: 140_000, Width: 20_000, Height: 20_000, Image: 8},

		// Task list items.
		{Kind: ItemPart, Part: Part{Kind: PartText, Line: 3}},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 90_000, 180_000, 11_000, parser.RGB{0, 0, 0}, "done")},
		{Kind: ItemPart, Part: Part{Kind: PartText, Line: 4}},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 90_000, 198_000, 11_000, parser.RGB{0, 0, 0}, "open")},
	}

	page2 := []Item{
		{Kind: ItemPart, Part: Part{Kind: PartText, Line: 5}},
		{Kind: ItemHeading, X: 70_000, Y: 70_000, Heading: 1},
		{Kind: ItemText, Run: shapeWord(t, &boldFace, 1, 70_000, 90_000, 14_000, parser.RGB{0, 0, 0}, "Details")},
		{Kind: ItemPart, Part: Part{Kind: PartCell, Line: 7, Cell: 0}},
		{Kind: ItemText, Run: shapeWord(t, &boldFace, 1, 70_000, 115_000, 10_000, parser.RGB{0, 0, 0}, "K")},
		{Kind: ItemPart, Part: Part{Kind: PartCell, Line: 7, Cell: 1}},
		{Kind: ItemText, Run: shapeWord(t, &boldFace, 1, 130_000, 115_000, 10_000, parser.RGB{0, 0, 0}, "V")},
		{Kind: ItemPart, Part: Part{Kind: PartCell, Line: 9, Cell: 0}},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 70_000, 132_000, 10_000, parser.RGB{0, 0, 0}, "a")},
		{Kind: ItemPart, Part: Part{Kind: PartCell, Line: 9, Cell: 1}},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 130_000, 132_000, 10_000, parser.RGB{0, 0, 0}, "b")},

		// Interactive form fields: text + check + radio choice group.
		{Kind: ItemPart, Part: Part{Kind: PartText, Line: 10}},
		{Kind: ItemLink, X: 70_000, Y: 150_000, Width: 30_000, Height: 12_000, Target: "#top"},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 70_000, 160_000, 10_000, accent, "Top")},
		{Kind: ItemField, X: 70_000, Y: 180_000, Width: 180_000, Height: 16_000, Color: accent, Field: &FieldItem{Name: "full-name", Size: 10_500}},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 74_000, 192_000, 10_500, accent, "Ada")},
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 98_000, 192_000, 10_500, accent, "Lovelace")},
		{Kind: ItemField, X: 70_000, Y: 210_000, Width: 9_000, Height: 9_000, Color: accent, Field: &FieldItem{Name: "agree", Size: 10_500}},
		{Kind: ItemRect, X: 72_250, Y: 212_250, Width: 4_500, Height: 4_500, Color: accent},
		{Kind: ItemField, X: 90_000, Y: 210_000, Width: 9_000, Height: 9_000, Color: accent, Field: &FieldItem{Name: "size", HasValue: true, Value: "s", Size: 10_500}},
		{Kind: ItemField, X: 110_000, Y: 210_000, Width: 9_000, Height: 9_000, Color: accent, Field: &FieldItem{Name: "size", HasValue: true, Value: "extra large", Size: 10_500}},
		{Kind: ItemRect, X: 112_250, Y: 212_250, Width: 4_500, Height: 4_500, Color: accent},
		// Unused monospace face should be omitted from PDF font table.
	}

	res := &Result{
		Page:   Page{Width: 595_276, Height: 841_890, MarginTop: 70_000, MarginRight: 70_000, MarginBottom: 70_000, MarginLeft: 70_000},
		Pages:  [][]Item{page1, page2},
		Labels: []string{"1", "2"},
		fonts:  loadedFonts,
		Images: images,
	}

	pdf, err := res.PDF(doc)
	if err != nil {
		t.Fatalf("PDF export failed: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.7\n")) || !bytes.HasSuffix(pdf, []byte("\n%%EOF\n")) {
		t.Fatal("invalid PDF 1.7 framing")
	}
	loose := string(Unpack(pdf))
	if loose == "" {
		t.Fatal("Unpack returned nil/empty")
	}

	for _, want := range []string{
		"/Type /Pages /Count 2 ",
		"/MediaBox [0 0 595.276 841.89]",
		"/Title (Quarterly Report)",
		"/Author (Ada Lovelace, Grace Hopper)",
		"/Subject (PDF Export)",
		"/Keywords (pmd, pdf)",
		"/CreationDate (D:20261005143000Z)",
		"/Lang (en)",
		"/PageLabels << /Nums [0 << /P (1) >> 1 << /P (2) >> ]",
		"/ViewerPreferences << /DisplayDocTitle true >>",
		// Embedded subset fonts (serif-regular + serif-bold), mono omitted.
		"+serif-regular /Encoding /Identity-H",
		"+serif-bold /Encoding /Identity-H",
		"/Subtype /CIDFontType2",
		"/CIDToGIDMap /Identity",
		"/StemV 80",
		"/FontFile2 ",
		// Images: PNG SMask, indexed palette, color key, JPEG DCTDecode, SVG Form.
		"/SMask ",
		"/Indexed /DeviceRGB 3 <FF000000FF000000FFFFFFFF>",
		"/Mask [32 32 32 32 7 7 ]",
		"/Filter /DCTDecode",
		"/Subtype /Form /BBox [0 0 40 20] /Resources << /ExtGState << /G0 << /ca 0.5 /CA 1 >> >> >>",
		// Outlines and named destinations.
		"/Outlines ",
		"/Title (Quarterly Report)",
		"/Title (Details)",
		"(top) [",
		// Links.
		"/Subtype /Link",
		"/A << /S /URI /URI (https://example.org/doc) >> /Contents (site)",
		"/Dest (top) /Contents (Top)",
		// Comments: highlight, reply with /IRT, loose note.
		"/Subtype /Highlight",
		"/NM (comment-0) /Contents (Check figures.) /T (Sam) /M (D:20261006)",
		"/IRT ",
		"/NM (comment-1) /Contents (Confirmed.) /T (Jane)",
		"/NM (comment-2) /Contents (Document note.) /T (Ann)",
		// AcroForm interactive fields.
		"/AcroForm << /Fields [",
		"/BaseFont /Helvetica /Encoding /WinAnsiEncoding",
		"/BaseFont /ZapfDingbats",
		"/FT /Tx /T (full-name) /TU (full-name) /DA (/Helv 10.5 Tf 0.102 0.31 0.545 rg) /V (Ada Lovelace) >>",
		"/AS /Yes /FT /Btn /T (agree) /TU (agree) /DA (/ZaDb 0 Tf 0.102 0.31 0.545 rg) /V /Yes >>",
		"/FT /Btn /Ff 32768 /T (size) /TU (size) /DA (/ZaDb 0 Tf 0.102 0.31 0.545 rg) /V /extra#20large /Kids [",
		// Tagged PDF structure tree.
		"/MarkInfo << /Marked true >> /StructTreeRoot ",
		"/StructParents 0 /Tabs /S",
		"/StructParents 1 /Tabs /S",
		"/S /Document",
		"/S /H1",
		"/S /H2",
		"/S /P",
		"/S /L ",
		"/S /LI",
		"/S /Lbl",
		"/ActualText <FEFF2612>",
		"/ActualText <FEFF2610>",
		"/S /Table",
		"/S /THead",
		"/S /TBody",
		"/S /TH",
		"/S /TD",
		"/S /Figure",
		"/Alt (Vector badge)",
		"/S /Span",
		"/Lang (fr)",
		"/S /Link",
		"/S /Form",
		"/S /Annot",
	} {
		if !strings.Contains(loose, want) {
			t.Errorf("PDF missing %q", want)
		}
	}
	if strings.Contains(loose, "mono-regular") {
		t.Error("unused font mono-regular should not be embedded")
	}

	// Verify content stream marked-content nesting and form value separation.
	streams := pdfStreams(t, pdf)
	txStreams := 0
	for _, s := range streams {
		text := string(s)
		if strings.HasPrefix(text, "/Tx BMC\nq\n") {
			txStreams++
			if !strings.HasSuffix(text, "Q\nEMC") {
				t.Fatalf("bad form appearance stream: %q", text)
			}
			if strings.Count(text, "] TJ\n") != 2 {
				t.Fatalf("expected 2 words in text field appearance, got %q", text)
			}
		}
		if strings.HasPrefix(text, "/Artifact BMC\n") {
			depth := 0
			textDepth := -1
			for line := range strings.SplitSeq(text, "\n") {
				switch {
				case line == "BT":
					textDepth = depth
				case line == "ET":
					if textDepth != depth {
						t.Fatalf("mismatched BT/ET at depth %d (BT at %d)", depth, textDepth)
					}
					textDepth = -1
				case line == "EMC":
					depth--
				case strings.HasSuffix(line, " BDC") || strings.HasSuffix(line, " BMC"):
					depth++
				default:
					if depth <= 0 {
						t.Fatalf("unmarked operator %q", line)
					}
				}
			}
			if depth != 0 || textDepth != -1 {
				t.Fatalf("unbalanced marked content depth=%d textDepth=%d", depth, textDepth)
			}
		}
	}
	if txStreams != 1 {
		t.Fatalf("expected 1 /Tx appearance stream, got %d", txStreams)
	}

	// Deterministic output.
	pdf2, err := res.PDF(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pdf, pdf2) {
		t.Fatal("PDF output is not deterministic")
	}

	// Untagged fallback when items carry no Part markers.
	untagged := *res
	untagged.Pages = [][]Item{{
		{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 70_000, 90_000, 11_000, parser.RGB{0, 0, 0}, "plain")},
	}}
	plainPDF, err := untagged.PDF(doc)
	if err != nil {
		t.Fatal(err)
	}
	plainLoose := string(Unpack(plainPDF))
	for _, forbidden := range []string{"/StructTreeRoot", "/MarkInfo", "/StructParent", "/S /P "} {
		if strings.Contains(plainLoose, forbidden) {
			t.Errorf("untagged PDF should not contain %q", forbidden)
		}
	}
}

func TestValueWordsStopsOnMismatch(t *testing.T) {
	wordItem := func(text string) Item { return Item{Kind: ItemText, Run: makeRun(text, nil)} }
	// Mismatched adjacent word must stop scanning instead of stealing a later matching word.
	after := []Item{wordItem("other"), wordItem("secret")}
	if got := valueWords(after, "secret"); len(got) != 0 {
		t.Fatalf("valueWords stole later word: got %v, want empty", got)
	}
	// Empty/whitespace-only word between field and value also stops scanning.
	if got := valueWords([]Item{wordItem("   "), wordItem("secret")}, "secret"); len(got) != 0 {
		t.Fatalf("valueWords skipped empty run: got %v, want empty", got)
	}
	// Unicode whitespace (e.g. ideographic space) is stripped consistently.
	if got := valueWords([]Item{wordItem("Ada"), wordItem("Lovelace")}, "Ada\u3000Lovelace"); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("valueWords unicode space = %v, want [0 1]", got)
	}

	// End-to-end: "secret" after adjacent "other" stays in the page stream, not in /AP.
	_, regFace := loadCompileFont(t, "serif-regular.ttf")
	doc := &parser.Document{
		Form: &parser.Form{
			Entries: []parser.Entry{{Key: "x", Value: "secret"}},
		},
	}
	res := &Result{
		Page:  Page{Width: 595_276, Height: 841_890},
		fonts: &fonts{Faces: []face{regFace}},
		Pages: [][]Item{{
			{Kind: ItemField, X: 70_000, Y: 100_000, Width: 100_000, Height: 16_000, Field: &FieldItem{Name: "x", Size: 10_000}},
			{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 180_000, 112_000, 10_000, parser.RGB{0, 0, 0}, "other")},
			{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 220_000, 112_000, 10_000, parser.RGB{0, 0, 0}, "secret")},
		}},
	}
	pdf, err := res.PDF(doc)
	if err != nil {
		t.Fatalf("PDF export failed: %v", err)
	}
	streams := pdfStreams(t, pdf)
	txStreams := 0
	pageWords := 0
	for _, s := range streams {
		text := string(s)
		if strings.HasPrefix(text, "/Tx BMC\nq\n") {
			txStreams++
			if strings.Contains(text, " TJ") {
				t.Fatalf("unexpected text stolen into /AP stream: %q", text)
			}
			continue
		}
		if strings.Contains(text, "BT\n") {
			pageWords += strings.Count(text, "] TJ\n")
		}
	}
	if txStreams != 1 {
		t.Fatalf("expected 1 /Tx appearance stream, got %d", txStreams)
	}
	if pageWords != 2 {
		t.Fatalf("expected both body words in page stream, got %d", pageWords)
	}
}

func TestUnpackMalformedNoPanic(t *testing.T) {
	wrapXRef := func(xrefDict string, xrefData []byte) []byte {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
		start := buf.Len()
		compressed := flatepng.CompressZlib(xrefData)
		fmt.Fprintf(&buf, "1 0 obj\n<< %s /Filter /FlateDecode /Length %d >>\nstream\n", xrefDict, len(compressed))
		buf.Write(compressed)
		fmt.Fprintf(&buf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", start)
		return buf.Bytes()
	}

	t.Run("length-overflow", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
		start := buf.Len()
		buf.WriteString("1 0 obj\n<< /Type /XRef /Size 2 /W [1 1 2] /Root 1 0 R /Filter /FlateDecode /Length 9223372036854775800 >>\nstream\nx\nendstream\nendobj\n")
		fmt.Fprintf(&buf, "startxref\n%d\n%%%%EOF\n", start)
		if got := Unpack(buf.Bytes()); got != nil {
			t.Fatalf("expected nil for overflowing /Length, got %q", got)
		}
	})

	t.Run("xref-size-overflow", func(t *testing.T) {
		// /Size 4611686018427387904 * 4 overflows int64 to 0.
		pdf := wrapXRef("/Type /XRef /Size 4611686018427387904 /W [1 1 2] /Root 1 0 R", nil)
		if got := Unpack(pdf); got != nil {
			t.Fatalf("expected nil for overflowing /Size, got %q", got)
		}
	})

	t.Run("objstm-offset-overflow", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
		objStmOff := buf.Len()
		objStmData := []byte("1 9223372036854775800 << >>\n")
		first := len("1 9223372036854775800 ")
		packedStm := flatepng.CompressZlib(objStmData)
		fmt.Fprintf(&buf, "2 0 obj\n<< /Type /ObjStm /N 1 /First %d /Filter /FlateDecode /Length %d >>\nstream\n", first, len(packedStm))
		buf.Write(packedStm)
		buf.WriteString("\nendstream\nendobj\n")

		xrefOff := buf.Len()
		// Entries: 0 (free), 1 (type 2 in obj 2 idx 0), 2 (type 1 at objStmOff), 3 (type 1 at xrefOff)
		table := []byte{
			0, 0, 0, 0xFF, 0xFF,
			2, 0, 2, 0, 0,
			1, byte(objStmOff >> 8), byte(objStmOff), 0, 0,
			1, byte(xrefOff >> 8), byte(xrefOff), 0, 0,
		}
		packedXRef := flatepng.CompressZlib(table)
		fmt.Fprintf(&buf, "3 0 obj\n<< /Type /XRef /Size 4 /W [1 2 2] /Root 1 0 R /Filter /FlateDecode /Length %d >>\nstream\n", len(packedXRef))
		buf.Write(packedXRef)
		fmt.Fprintf(&buf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefOff)
		if got := Unpack(buf.Bytes()); got != nil {
			t.Fatalf("expected nil for overflowing ObjStm offset, got %q", got)
		}
	})

	t.Run("objstm-count-overflow", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
		objStmOff := buf.Len()
		packedStm := flatepng.CompressZlib([]byte("1 0 << >>\n"))
		fmt.Fprintf(&buf, "2 0 obj\n<< /Type /ObjStm /N 9223372036854775800 /First 4 /Filter /FlateDecode /Length %d >>\nstream\n", len(packedStm))
		buf.Write(packedStm)
		buf.WriteString("\nendstream\nendobj\n")

		xrefOff := buf.Len()
		table := []byte{
			0, 0, 0, 0xFF, 0xFF,
			2, 0, 2, 0, 0,
			1, byte(objStmOff >> 8), byte(objStmOff), 0, 0,
			1, byte(xrefOff >> 8), byte(xrefOff), 0, 0,
		}
		packedXRef := flatepng.CompressZlib(table)
		fmt.Fprintf(&buf, "3 0 obj\n<< /Type /XRef /Size 4 /W [1 2 2] /Root 1 0 R /Filter /FlateDecode /Length %d >>\nstream\n", len(packedXRef))
		buf.Write(packedXRef)
		fmt.Fprintf(&buf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefOff)
		if got := Unpack(buf.Bytes()); got != nil {
			t.Fatalf("expected nil for overflowing ObjStm /N, got %q", got)
		}
	})
}

func TestZeroSizeRunAndInvalidInputs(t *testing.T) {
	_, regFace := loadCompileFont(t, "serif-regular.ttf")
	// TextRun with Size 0 must not panic in PDF export or direct pdfContent.run.
	c := newPDFContent(100_000)
	zeroRun := TextRun{Size: 0, Text: "a", Glyphs: []Glyph{{ID: 1, Cluster: 0}}}
	c.run(&zeroRun, makeTestFontUse(), true, false, 0)
	if c.out.Len() != 0 {
		t.Fatalf("expected empty output for zero-size run, got %q", c.out.String())
	}

	// Reuses face.rawBytes even when doc.Assets does not contain the font.
	doc := &parser.Document{}
	res := &Result{
		Page:  Page{Width: 595_276, Height: 841_890},
		fonts: &fonts{Faces: []face{regFace}},
		Pages: [][]Item{{
			{Kind: ItemText, Run: zeroRun},
			{Kind: ItemText, Run: shapeWord(t, &regFace, 0, 70_000, 90_000, 11_000, parser.RGB{0, 0, 0}, "ok")},
		}},
	}
	pdf, err := res.PDF(doc)
	if err != nil {
		t.Fatalf("PDF export with rawBytes failed: %v", err)
	}
	if !strings.Contains(string(Unpack(pdf)), "/StemV 80") {
		t.Fatal("emitted PDF missing /StemV 80")
	}

	// fontUse.note rejects mid-rune cluster boundaries and invalid UTF-8.
	fu := makeTestFontUse()
	badBoundary := makeRun("é", [][2]uint32{{1, 0}, {2, 1}})
	if fu.note(&badBoundary) {
		t.Fatal("expected non-plain for mid-rune cluster boundary")
	}
	badUTF8 := makeRun("\xff", [][2]uint32{{3, 0}})
	if fu.note(&badUTF8) {
		t.Fatal("expected non-plain for invalid UTF-8")
	}

	// writeImage rejects 0x0 JPEG and 0x0 PNG.
	var objs pdfObjects
	zeroJPG := makeSyntheticJPEG(3, 0, 0)
	if _, ferr := writeImage(&objs, &Image{ID: "zjpg", MediaType: "image/jpeg", Bytes: zeroJPG}); ferr == nil || ferr.Code != "bad-image" {
		t.Fatalf("expected bad-image for 0x0 JPEG, got %v", ferr)
	}
}

func TestInvalidTableColumnFallsBackToDiv(t *testing.T) {
	doc := &parser.Document{
		Body: []parser.Block{
			{
				Line:  1,
				Kind:  parser.BlockDirective,
				Name:  "table",
				Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "lang", Value: "en"}}},
				Children: []parser.Block{
					{
						Line:  2,
						Kind:  parser.BlockDirective,
						Name:  "column",
						Attrs: parser.Attrs{Pairs: []parser.Entry{{Key: "type", Value: "bogus"}}},
					},
					{
						Line:  3,
						Kind:  parser.BlockTable,
						Align: []parser.Align{parser.AlignLeft},
						Head:  []parser.TableRow{{Line: 3, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineText, Text: "H"}}}}}},
						Rows:  []parser.TableRow{{Line: 5, Cells: []parser.Cell{{Content: []parser.Inline{{Kind: parser.InlineText, Text: "v"}}}}}},
					},
				},
			},
		},
	}
	tree := newTagTree(doc)
	cellElem, ok := tree.part(Part{Kind: PartCell, Line: 2, Cell: 0})
	if !ok {
		t.Fatal("expected table inside Div fallback to keep its cell")
	}
	tree.mark(cellElem, 0, 0)
	var objs pdfObjects
	p0 := objs.reserve()
	root, ok := tree.write(&objs, []int{p0}, [][]int{{cellElem}}, nil)
	if !ok || root == 0 {
		t.Fatal("expected non-empty structure tree")
	}
	joined := string(bytes.Join(objs.bodies[1:], []byte("\n")))
	if !strings.Contains(joined, "/S /Div") || !strings.Contains(joined, "/Lang (en)") {
		t.Fatalf("expected invalid table directive to fall back to /Div:\n%s", joined)
	}
}
