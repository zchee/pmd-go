package sfnt

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var fontFixtures = []struct {
	file   string
	italic bool
	bold   bool
}{
	{file: "mono-regular.ttf", italic: false, bold: false},
	{file: "serif-regular.ttf", italic: false, bold: false},
	{file: "serif-italic.ttf", italic: true, bold: false},
	{file: "serif-bold.ttf", italic: false, bold: true},
	{file: "serif-bold-italic.ttf", italic: true, bold: true},
}

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "compile", "fonts", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func outlines(t *testing.T, data []byte) [][]byte {
	t.Helper()
	f, ok := Parse(data)
	if !ok {
		t.Fatal("Parse failed")
	}
	head := f.Table([4]byte{'h', 'e', 'a', 'd'})
	loca := f.Table([4]byte{'l', 'o', 'c', 'a'})
	maxp := f.Table([4]byte{'m', 'a', 'x', 'p'})
	glyf := f.Table([4]byte{'g', 'l', 'y', 'f'})
	if head == nil || loca == nil || maxp == nil || glyf == nil {
		t.Fatal("missing required table")
	}
	locFmt, ok := I16At(head, 50)
	if !ok {
		t.Fatal("missing head.indexToLocFormat")
	}
	longLoca := locFmt != 0
	count, ok := U16At(maxp, 4)
	if !ok {
		t.Fatal("missing maxp.numGlyphs")
	}
	off := func(gid int) int {
		if longLoca {
			v, ok := U32At(loca, 4*gid)
			if !ok {
				t.Fatalf("loca out of bounds for gid %d", gid)
			}
			return int(v)
		}
		v, ok := U16At(loca, 2*gid)
		if !ok {
			t.Fatalf("loca out of bounds for gid %d", gid)
		}
		return int(v) * 2
	}
	res := make([][]byte, int(count))
	for i := range int(count) {
		res[i] = glyf[off(i):off(i+1)]
	}
	return res
}

func buildSFNT(tables map[[4]byte][]byte) []byte {
	tags := make([][4]byte, 0, len(tables))
	for tag := range tables {
		tags = append(tags, tag)
	}
	slices.SortFunc(tags, func(a, b [4]byte) int {
		return bytes.Compare(a[:], b[:])
	})
	var out []byte
	out = append(out, 0, 1, 0, 0)
	out = binary.BigEndian.AppendUint16(out, uint16(len(tags)))
	out = binary.BigEndian.AppendUint16(out, 0)
	out = binary.BigEndian.AppendUint16(out, 0)
	out = binary.BigEndian.AppendUint16(out, 0)
	place := 12 + 16*len(tags)
	for _, tag := range tags {
		data := tables[tag]
		out = append(out, tag[:]...)
		out = binary.BigEndian.AppendUint32(out, checksum(data))
		out = binary.BigEndian.AppendUint32(out, uint32(place))
		out = binary.BigEndian.AppendUint32(out, uint32(len(data)))
		place += align4(len(data))
	}
	for _, tag := range tags {
		out = append(out, tables[tag]...)
		out = pad4(out)
	}
	return out
}

func TestHelpers(t *testing.T) {
	buf := []byte{0x80, 0x01, 0x02, 0x03}
	if v, ok := U16At(buf, 0); !ok || v != 0x8001 {
		t.Fatalf("U16At(0) = %#x, %v; want 0x8001, true", v, ok)
	}
	if v, ok := I16At(buf, 0); !ok || v != -32767 {
		t.Fatalf("I16At(0) = %d, %v; want -32767, true", v, ok)
	}
	if v, ok := U32At(buf, 0); !ok || v != 0x80010203 {
		t.Fatalf("U32At(0) = %#x, %v; want 0x80010203, true", v, ok)
	}
	for _, bad := range []int{-1, 3, 4, 100} {
		if _, ok := U16At(buf, bad); ok {
			t.Fatalf("U16At(%d) unexpectedly succeeded", bad)
		}
		if _, ok := I16At(buf, bad); ok {
			t.Fatalf("I16At(%d) unexpectedly succeeded", bad)
		}
	}
	for _, bad := range []int{-1, 1, 4, 100} {
		if _, ok := U32At(buf, bad); ok {
			t.Fatalf("U32At(%d) unexpectedly succeeded", bad)
		}
	}
}

func TestParseFixturesAndMetrics(t *testing.T) {
	var regularStemV, boldStemV int
	for _, tc := range fontFixtures {
		t.Run(tc.file, func(t *testing.T) {
			data := loadFixture(t, tc.file)
			f, ok := Parse(data)
			if !ok {
				t.Fatalf("Parse(%s) failed", tc.file)
			}
			if f.IsCFF() {
				t.Fatal("expected TrueType font, got CFF")
			}
			if f.IsCollection() {
				t.Fatal("expected single font, got collection")
			}
			if f.IsVariable() {
				t.Fatal("expected static font, got variable")
			}
			if upm := f.UnitsPerEm(); upm == 0 {
				t.Fatal("UnitsPerEm = 0")
			}
			ng := f.NumGlyphs()
			if ng == 0 {
				t.Fatal("NumGlyphs = 0")
			}
			if _, ok := f.AdvanceWidth(0); !ok {
				t.Fatal("AdvanceWidth(0) failed")
			}
			if _, ok := f.AdvanceWidth(ng); ok {
				t.Fatalf("AdvanceWidth(%d) succeeded past numGlyphs", ng)
			}
			bbox, ok := f.BBox()
			if !ok || bbox[0] >= bbox[2] || bbox[1] >= bbox[3] {
				t.Fatalf("invalid BBox: %v, %v", bbox, ok)
			}
			asc, ok := f.Ascender()
			if !ok || asc <= 0 {
				t.Fatalf("invalid Ascender: %d, %v", asc, ok)
			}
			desc, ok := f.Descender()
			if !ok || desc >= 0 {
				t.Fatalf("invalid Descender: %d, %v", desc, ok)
			}
			if capH, ok := f.CapHeight(); ok && capH <= 0 {
				t.Fatalf("invalid CapHeight: %d", capH)
			}
			angle, ok := f.ItalicAngle()
			if !ok {
				t.Fatal("missing ItalicAngle")
			}
			flags := f.Flags()
			if flags&4 == 0 {
				t.Fatalf("expected symbolic flag bit 4, got %d", flags)
			}
			if tc.italic && (angle == 0 || flags&64 == 0) {
				t.Fatalf("expected italic angle and flag 64, got angle=%d flags=%d", angle, flags)
			}
			if !tc.italic && (angle != 0 || flags&64 != 0) {
				t.Fatalf("expected upright angle and no flag 64, got angle=%d flags=%d", angle, flags)
			}
			ps := f.PostScriptName()
			if ps == "" {
				t.Fatal("empty PostScriptName")
			}
			stemV := f.StemV()
			if stemV <= 0 {
				t.Fatalf("invalid StemV: %d", stemV)
			}
			if tc.file == "serif-regular.ttf" {
				regularStemV = stemV
			}
			if tc.file == "serif-bold.ttf" {
				boldStemV = stemV
			}
			t.Logf("%s: ps=%s upm=%d glyphs=%d asc=%d desc=%d angle=%d flags=%d stemV=%d bbox=%v",
				tc.file, ps, f.UnitsPerEm(), ng, asc, desc, angle, flags, stemV, bbox)
		})
	}
	if boldStemV <= regularStemV {
		t.Fatalf("expected bold StemV (%d) > regular StemV (%d)", boldStemV, regularStemV)
	}
}

func TestParseSpecialAndMalformed(t *testing.T) {
	if _, ok := Parse(nil); ok {
		t.Fatal("expected nil input to fail")
	}
	if _, ok := Parse([]byte("short")); ok {
		t.Fatal("expected short input to fail")
	}
	if _, ok := Parse([]byte("NOPE\x00\x00\x00\x00\x00\x00\x00\x00")); ok {
		t.Fatal("expected unknown signature to fail")
	}
	// numTables=1 requires 28 bytes.
	if _, ok := Parse([]byte("\x00\x01\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00")); ok {
		t.Fatal("expected truncated directory to fail")
	}
	// TTC collection header.
	ttc, ok := Parse([]byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x00"))
	if !ok || !ttc.IsCollection() || ttc.IsCFF() {
		t.Fatalf("unexpected TTC parse result: ok=%v col=%v cff=%v", ok, ttc.IsCollection(), ttc.IsCFF())
	}
	if ttc.Table([4]byte{'h', 'e', 'a', 'd'}) != nil {
		t.Fatal("expected nil table from TTC collection")
	}
	// CFF header.
	cff, ok := Parse([]byte("OTTO\x00\x00\x00\x00\x00\x00\x00\x00"))
	if !ok || !cff.IsCFF() || cff.IsCollection() {
		t.Fatalf("unexpected CFF parse result: ok=%v col=%v cff=%v", ok, cff.IsCollection(), cff.IsCFF())
	}
	// Variable font detection.
	varData := buildSFNT(map[[4]byte][]byte{
		{'f', 'v', 'a', 'r'}: {0, 1, 0, 0},
	})
	vf, ok := Parse(varData)
	if !ok || !vf.IsVariable() {
		t.Fatalf("expected variable font detection: ok=%v var=%v", ok, vf.IsVariable())
	}
	// Out-of-bounds table record.
	var badDir []byte
	badDir = append(badDir, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0)
	badDir = append(badDir, 'h', 'e', 'a', 'd')
	badDir = binary.BigEndian.AppendUint32(badDir, 0)
	badDir = binary.BigEndian.AppendUint32(badDir, 9999)
	badDir = binary.BigEndian.AppendUint32(badDir, 54)
	bf, ok := Parse(badDir)
	if !ok {
		t.Fatal("expected valid directory header to parse")
	}
	if bf.Table([4]byte{'h', 'e', 'a', 'd'}) != nil {
		t.Fatal("expected out-of-bounds table to return nil")
	}
}

func TestPostScriptNamePriority(t *testing.T) {
	// Build a name table containing Mac Roman, Unicode, Windows non-en-US, and
	// Windows en-US records, and verify Windows en-US wins.
	encodeUTF16BE := func(s string) []byte {
		var b []byte
		for _, r := range s {
			b = binary.BigEndian.AppendUint16(b, uint16(r))
		}
		return b
	}
	type entry struct {
		plat, enc, lang uint16
		data            []byte
	}
	makeName := func(entries []entry) []byte {
		storageOff := 6 + 12*len(entries)
		var out []byte
		out = binary.BigEndian.AppendUint16(out, 0)
		out = binary.BigEndian.AppendUint16(out, uint16(len(entries)))
		out = binary.BigEndian.AppendUint16(out, uint16(storageOff))
		var storage []byte
		for _, e := range entries {
			out = binary.BigEndian.AppendUint16(out, e.plat)
			out = binary.BigEndian.AppendUint16(out, e.enc)
			out = binary.BigEndian.AppendUint16(out, e.lang)
			out = binary.BigEndian.AppendUint16(out, 6)
			out = binary.BigEndian.AppendUint16(out, uint16(len(e.data)))
			out = binary.BigEndian.AppendUint16(out, uint16(len(storage)))
			storage = append(storage, e.data...)
		}
		return append(out, storage...)
	}
	cases := []struct {
		want    string
		entries []entry
	}{
		{"MacPS", []entry{{1, 0, 0, []byte("MacPS")}}},
		{"UniPS", []entry{{1, 0, 0, []byte("MacPS")}, {0, 3, 0, encodeUTF16BE("UniPS")}}},
		{"WinFR", []entry{{0, 3, 0, encodeUTF16BE("UniPS")}, {3, 1, 0x040c, encodeUTF16BE("WinFR")}}},
		{"WinEN", []entry{{3, 1, 0x040c, encodeUTF16BE("WinFR")}, {3, 1, 0x0409, encodeUTF16BE("WinEN")}}},
	}
	for _, tc := range cases {
		raw := buildSFNT(map[[4]byte][]byte{{'n', 'a', 'm', 'e'}: makeName(tc.entries)})
		f, ok := Parse(raw)
		if !ok {
			t.Fatal("Parse failed")
		}
		if got := f.PostScriptName(); got != tc.want {
			t.Fatalf("PostScriptName() = %q; want %q", got, tc.want)
		}
	}
}

func TestSubsetTrueTypeFixtures(t *testing.T) {
	for _, tc := range fontFixtures {
		t.Run(tc.file, func(t *testing.T) {
			whole := loadFixture(t, tc.file)
			before := outlines(t, whole)
			used := []uint16{1, 2, 3, 10, 40, 41, 42}
			sub, ok := SubsetTrueType(whole, used)
			if !ok {
				t.Fatalf("SubsetTrueType(%s) failed", tc.file)
			}
			after := outlines(t, sub.Bytes)
			if len(after) != len(before) {
				t.Fatalf("glyph count = %d; want %d", len(after), len(before))
			}
			for _, gid := range append(slices.Clone(used), 0) {
				if int(gid) >= len(before) {
					continue
				}
				b, a := before[gid], after[gid]
				if len(b) > 0 && !bytes.HasPrefix(a, b) {
					t.Fatalf("gid %d outline changed", gid)
				}
				if len(a) >= len(b)+4 {
					t.Fatalf("gid %d excessive padding: %d vs %d", gid, len(a), len(b))
				}
			}

			// Verify table directory is sorted, contains expected tables, and
			// all checksums match.
			origFont, _ := Parse(whole)
			subFont, ok := Parse(sub.Bytes)
			if !ok {
				t.Fatal("Parse(subset) failed")
			}
			drawing := [][4]byte{
				{'g', 'l', 'y', 'f'},
				{'h', 'e', 'a', 'd'},
				{'h', 'h', 'e', 'a'},
				{'h', 'm', 't', 'x'},
				{'l', 'o', 'c', 'a'},
				{'m', 'a', 'x', 'p'},
			}
			hints := [][4]byte{
				{'c', 'v', 't', ' '},
				{'f', 'p', 'g', 'm'},
				{'p', 'r', 'e', 'p'},
			}
			expectedTables := len(drawing)
			for _, tag := range drawing {
				if subFont.Table(tag) == nil {
					t.Fatalf("missing table %q", string(tag[:]))
				}
			}
			for _, tag := range hints {
				if origFont.Table(tag) != nil {
					expectedTables++
					if subFont.Table(tag) == nil {
						t.Fatalf("missing hint table %q", string(tag[:]))
					}
				}
			}
			numTables, _ := U16At(sub.Bytes, 4)
			if int(numTables) != expectedTables {
				t.Fatalf("numTables = %d; want %d", numTables, expectedTables)
			}
			var prevTag [4]byte
			for i := range int(numTables) {
				rec := sub.Bytes[12+16*i : 28+16*i]
				tag := [4]byte(rec[:4])
				if i > 0 && bytes.Compare(prevTag[:], tag[:]) >= 0 {
					t.Fatalf("tables not strictly sorted: %q before %q", string(prevTag[:]), string(tag[:]))
				}
				prevTag = tag
				wantSum, _ := U32At(rec, 4)
				if tag != [4]byte{'h', 'e', 'a', 'd'} {
					gotSum := checksum(subFont.Table(tag))
					if gotSum != wantSum {
						t.Fatalf("checksum mismatch for %q: got %#x want %#x", string(tag[:]), gotSum, wantSum)
					}
				}
			}
			if subFont.Table([4]byte{'c', 'm', 'a', 'p'}) != nil || subFont.Table([4]byte{'G', 'S', 'U', 'B'}) != nil {
				t.Fatal("unexpected non-drawing table retained")
			}
			head := subFont.Table([4]byte{'h', 'e', 'a', 'd'})
			if head[50] != 0 || head[51] != 1 {
				t.Fatalf("head.indexToLocFormat = [%d, %d]; want [0, 1]", head[50], head[51])
			}
			if len(sub.Bytes)%4 != 0 {
				t.Fatalf("subset length %d not divisible by 4", len(sub.Bytes))
			}
			if got := checksum(sub.Bytes); got != wholeChecksum {
				t.Fatalf("whole checksum = %#x; want %#x", got, wholeChecksum)
			}

			// Verify unused hmtx entries (empty outline in subset) before the
			// last long metric are zeroed, while kept glyphs (including
			// composite components) keep their original hmtx record.
			hhea := subFont.Table([4]byte{'h', 'h', 'e', 'a'})
			hmtx := subFont.Table([4]byte{'h', 'm', 't', 'x'})
			origHmtx := origFont.Table([4]byte{'h', 'm', 't', 'x'})
			longMetrics, _ := U16At(hhea, 34)
			for g := range int(longMetrics) - 1 {
				if len(hmtx) < 4*g+4 {
					continue
				}
				rec := hmtx[4*g : 4*g+4]
				if len(after[g]) == 0 && len(before[g]) > 0 {
					if rec[0]|rec[1]|rec[2]|rec[3] != 0 {
						t.Fatalf("unused hmtx long metric %d not zeroed: %v", g, rec)
					}
				} else if len(after[g]) > 0 {
					if !bytes.Equal(rec, origHmtx[4*g:4*g+4]) {
						t.Fatalf("kept hmtx long metric %d altered: %v vs %v", g, rec, origHmtx[4*g:4*g+4])
					}
				}
			}
			// Last long metric must remain intact.
			last := int(longMetrics) - 1
			if last >= 0 && len(hmtx) >= 4*last+4 {
				if !bytes.Equal(hmtx[4*last:4*last+4], origHmtx[4*last:4*last+4]) {
					t.Fatalf("last long metric %d was altered", last)
				}
			}

			// Verify determinism, deduplication, and tag format.
			again, ok := SubsetTrueType(whole, []uint16{42, 41, 40, 10, 3, 2, 1, 1, 42})
			if !ok {
				t.Fatal("second SubsetTrueType failed")
			}
			if !bytes.Equal(again.Bytes, sub.Bytes) || again.Tag != sub.Tag {
				t.Fatalf("subset not deterministic: tag %q vs %q", again.Tag, sub.Tag)
			}
			if len(sub.Tag) != 6 {
				t.Fatalf("tag length = %d; want 6", len(sub.Tag))
			}
			for i := range 6 {
				if sub.Tag[i] < 'A' || sub.Tag[i] > 'Z' {
					t.Fatalf("tag %q has non-uppercase ASCII byte", sub.Tag)
				}
			}
			other, ok := SubsetTrueType(whole, []uint16{1})
			if !ok || other.Tag == sub.Tag {
				t.Fatalf("expected different tag for different glyph set: %q vs %q", other.Tag, sub.Tag)
			}
		})
	}
}

func TestSubsetCompositeGlyphClosure(t *testing.T) {
	// Also test fixtures if any composite glyphs are present, plus a synthetic
	// font exercising transitive composite closure and all transform flag forms.
	foundInFixture := false
	for _, tc := range fontFixtures {
		whole := loadFixture(t, tc.file)
		before := outlines(t, whole)
		for gid, out := range before {
			c, ok := I16At(out, 0)
			if !ok || c >= 0 {
				continue
			}
			foundInFixture = true
			part, ok := U16At(out, 12)
			if !ok {
				t.Fatalf("%s gid %d: missing component gid", tc.file, gid)
			}
			sub, ok := SubsetTrueType(whole, []uint16{uint16(gid)})
			if !ok {
				t.Fatalf("SubsetTrueType(%s, [%d]) failed", tc.file, gid)
			}
			after := outlines(t, sub.Bytes)
			if !bytes.HasPrefix(after[gid], before[gid]) {
				t.Fatalf("%s gid %d outline lost", tc.file, gid)
			}
			if len(before[part]) > 0 && !bytes.HasPrefix(after[part], before[part]) {
				t.Fatalf("%s component gid %d of %d not retained", tc.file, part, gid)
			}
			break
		}
	}
	t.Logf("fixture composite glyph exercised: %v", foundInFixture)

	// Synthetic font:
	// gid 0: simple (.notdef)
	// gid 1: simple leaf
	// gid 2: simple leaf (referenced with WE_HAVE_A_TWO_BY_TWO)
	// gid 3: composite -> gid 1 (ARGS_ARE_WORDS | WE_HAVE_A_SCALE | MORE_COMPONENTS)
	//                   + gid 2 (WE_HAVE_A_TWO_BY_TWO)
	// gid 4: composite -> gid 3 (WE_HAVE_AN_X_AND_Y_SCALE)
	// gid 5: unused simple glyph (must be stripped)
	simple := func(marker byte) []byte {
		return []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, marker, 0}
	}
	var comp3 []byte
	comp3 = binary.BigEndian.AppendUint16(comp3, 0xffff)
	comp3 = append(comp3, 0, 0, 0, 0, 0, 0, 0, 0)
	// Part 1: flags=0x01|0x08|0x20, gid=1, 4-byte args, 2-byte scale
	comp3 = binary.BigEndian.AppendUint16(comp3, 0x0029)
	comp3 = binary.BigEndian.AppendUint16(comp3, 1)
	comp3 = append(comp3, 0, 0, 0, 0, 0x40, 0)
	// Part 2: flags=0x80, gid=2, 2-byte args, 8-byte 2x2 matrix
	comp3 = binary.BigEndian.AppendUint16(comp3, 0x0080)
	comp3 = binary.BigEndian.AppendUint16(comp3, 2)
	comp3 = append(comp3, 0, 0, 0x40, 0, 0, 0, 0, 0, 0x40, 0)

	var comp4 []byte
	comp4 = binary.BigEndian.AppendUint16(comp4, 0xffff)
	comp4 = append(comp4, 0, 0, 0, 0, 0, 0, 0, 0)
	// Part 1: flags=0x40, gid=3, 2-byte args, 4-byte xy scale
	comp4 = binary.BigEndian.AppendUint16(comp4, 0x0040)
	comp4 = binary.BigEndian.AppendUint16(comp4, 3)
	comp4 = append(comp4, 0, 0, 0x40, 0, 0x40, 0)

	glyphs := [][]byte{simple(0), simple(1), simple(2), comp3, comp4, simple(5)}
	var glyf, loca []byte
	for _, g := range glyphs {
		loca = binary.BigEndian.AppendUint16(loca, uint16(len(glyf)/2))
		glyf = append(glyf, g...)
	}
	loca = binary.BigEndian.AppendUint16(loca, uint16(len(glyf)/2))

	head := make([]byte, 54)
	// indexToLocFormat = 0 (short loca)
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[34:36], 4) // 4 long metrics, 2 short
	hmtx := make([]byte, 4*4+2*2)
	for i := range len(hmtx) {
		hmtx[i] = byte(i + 1)
	}
	maxp := make([]byte, 6)
	binary.BigEndian.PutUint16(maxp[4:6], uint16(len(glyphs)))

	raw := buildSFNT(map[[4]byte][]byte{
		{'g', 'l', 'y', 'f'}: glyf,
		{'h', 'e', 'a', 'd'}: head,
		{'h', 'h', 'e', 'a'}: hhea,
		{'h', 'm', 't', 'x'}: hmtx,
		{'l', 'o', 'c', 'a'}: loca,
		{'m', 'a', 'x', 'p'}: maxp,
	})
	sub, ok := SubsetTrueType(raw, []uint16{4})
	if !ok {
		t.Fatal("SubsetTrueType on synthetic composite font failed")
	}
	after := outlines(t, sub.Bytes)
	for _, kept := range []int{0, 1, 2, 3, 4} {
		if !bytes.HasPrefix(after[kept], glyphs[kept]) {
			t.Fatalf("expected gid %d to be kept", kept)
		}
	}
	if len(after[5]) != 0 {
		t.Fatalf("expected unused gid 5 to be empty, got %d bytes", len(after[5]))
	}
	if got := checksum(sub.Bytes); got != wholeChecksum {
		t.Fatalf("whole checksum = %#x; want %#x", got, wholeChecksum)
	}
	// Verify short hmtx entry for unused gid 5 was zeroed.
	subFont, _ := Parse(sub.Bytes)
	subHmtx := subFont.Table([4]byte{'h', 'm', 't', 'x'})
	off5 := 2 * (5 + 4)
	if subHmtx[off5] != 0 || subHmtx[off5+1] != 0 {
		t.Fatalf("unused short hmtx entry for gid 5 not zeroed: %v", subHmtx[off5:off5+2])
	}
	// Verify last long metric (gid 3) and used short metric (gid 4) stayed intact.
	if !bytes.Equal(subHmtx[12:16], hmtx[12:16]) {
		t.Fatal("gid 3 hmtx entry altered")
	}
	off4 := 2 * (4 + 4)
	if !bytes.Equal(subHmtx[off4:off4+2], hmtx[off4:off4+2]) {
		t.Fatal("gid 4 hmtx entry altered")
	}
}

func TestSubsetTagMatchesFNV1a(t *testing.T) {
	// Verify tag formula for kept = {0} (bytes 0x00, 0x00).
	var hash uint64 = 0xcbf29ce484222325
	hash = (hash ^ 0) * 0x0100000001b3
	hash = (hash ^ 0) * 0x0100000001b3
	var want [6]byte
	for i := range 6 {
		want[i] = 'A' + byte(hash%26)
		hash /= 26
	}
	whole := loadFixture(t, "mono-regular.ttf")
	sub, ok := SubsetTrueType(whole, nil)
	if !ok {
		t.Fatal("SubsetTrueType(nil) failed")
	}
	if sub.Tag != string(want[:]) {
		t.Fatalf("Tag = %q; want %q", sub.Tag, string(want[:]))
	}
}

func TestSubsetRejectsUnusableFonts(t *testing.T) {
	whole := loadFixture(t, "serif-regular.ttf")
	if _, ok := SubsetTrueType([]byte("OTTO\x00\x00\x00\x00\x00\x00\x00\x00"), []uint16{1}); ok {
		t.Fatal("expected CFF font to be rejected")
	}
	if _, ok := SubsetTrueType(whole[:len(whole)/2], []uint16{1}); ok {
		t.Fatal("expected truncated font to be rejected")
	}
	if _, ok := SubsetTrueType(nil, []uint16{1}); ok {
		t.Fatal("expected empty data to be rejected")
	}
	if _, ok := SubsetTrueType(whole, []uint16{65535}); !ok {
		t.Fatal("expected out-of-range glyph ID to be skipped cleanly")
	}
}
