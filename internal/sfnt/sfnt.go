// Package sfnt reads binary SFNT font tables and subsets TrueType glyf fonts
// for PDF embedding without third-party dependencies.
package sfnt

import (
	"encoding/binary"
	"unicode/utf16"
)

// Font wraps raw SFNT font bytes for table lookup and metric queries.
type Font struct {
	data []byte
}

// Parse validates an SFNT offset table header (or TTC collection header) and
// returns a Font view over data. The caller must not mutate data while Font is
// in use.
func Parse(data []byte) (*Font, bool) {
	if len(data) < 12 {
		return nil, false
	}
	sig := string(data[:4])
	if sig == "ttcf" {
		return &Font{data: data}, true
	}
	switch sig {
	case "\x00\x01\x00\x00", "OTTO", "true", "typ1":
	default:
		return nil, false
	}
	numTables, ok := U16At(data, 4)
	if !ok || len(data)-12 < 16*int(numTables) {
		return nil, false
	}
	return &Font{data: data}, true
}

// Data returns the underlying raw font bytes.
func (f *Font) Data() []byte {
	if f == nil {
		return nil
	}
	return f.data
}

// Table returns the slice for the named SFNT table, or nil if absent, out of
// bounds, or when f is a font collection.
func (f *Font) Table(tag [4]byte) []byte {
	if f == nil || f.IsCollection() {
		return nil
	}
	count, ok := U16At(f.data, 4)
	if !ok {
		return nil
	}
	for i := range int(count) {
		recOffset := 12 + 16*i
		if len(f.data)-recOffset < 16 {
			return nil
		}
		record := f.data[recOffset : recOffset+16]
		if [4]byte(record[:4]) != tag {
			continue
		}
		offset, ok1 := U32At(record, 8)
		length, ok2 := U32At(record, 12)
		if !ok1 || !ok2 {
			return nil
		}
		end := uint64(offset) + uint64(length)
		if end > uint64(len(f.data)) {
			return nil
		}
		return f.data[offset:end]
	}
	return nil
}

// IsCFF reports whether the font outlines are stored in a CFF table ("OTTO").
func (f *Font) IsCFF() bool {
	return f != nil && len(f.data) >= 4 && string(f.data[:4]) == "OTTO"
}

// IsCollection reports whether the data begins with a TTC header ("ttcf").
func (f *Font) IsCollection() bool {
	return f != nil && len(f.data) >= 4 && string(f.data[:4]) == "ttcf"
}

// IsVariable reports whether the font contains an fvar table.
func (f *Font) IsVariable() bool {
	return f.Table([4]byte{'f', 'v', 'a', 'r'}) != nil
}

// UnitsPerEm returns head.unitsPerEm, or 0 if the head table is missing or
// truncated.
func (f *Font) UnitsPerEm() uint16 {
	v, _ := U16At(f.Table([4]byte{'h', 'e', 'a', 'd'}), 18)
	return v
}

// NumGlyphs returns maxp.numGlyphs, or 0 if the maxp table is missing or
// truncated.
func (f *Font) NumGlyphs() uint16 {
	v, _ := U16At(f.Table([4]byte{'m', 'a', 'x', 'p'}), 4)
	return v
}

// AdvanceWidth returns the horizontal advance width in font units for gid.
func (f *Font) AdvanceWidth(gid uint16) (uint16, bool) {
	maxp := f.Table([4]byte{'m', 'a', 'x', 'p'})
	if numGlyphs, ok := U16At(maxp, 4); !ok || gid >= numGlyphs {
		return 0, false
	}
	longMetrics, ok := U16At(f.Table([4]byte{'h', 'h', 'e', 'a'}), 34)
	if !ok || longMetrics == 0 {
		return 0, false
	}
	idx := min(int(gid), int(longMetrics)-1)
	return U16At(f.Table([4]byte{'h', 'm', 't', 'x'}), 4*idx)
}

// BBox returns [xMin, yMin, xMax, yMax] from the head table in font units.
func (f *Font) BBox() ([4]int16, bool) {
	head := f.Table([4]byte{'h', 'e', 'a', 'd'})
	var box [4]int16
	for i, off := range [4]int{36, 38, 40, 42} {
		v, ok := I16At(head, off)
		if !ok {
			return [4]int16{}, false
		}
		box[i] = v
	}
	return box, true
}

// Ascender returns hhea.ascender in font units.
func (f *Font) Ascender() (int16, bool) {
	return I16At(f.Table([4]byte{'h', 'h', 'e', 'a'}), 4)
}

// Descender returns hhea.descender in font units.
func (f *Font) Descender() (int16, bool) {
	return I16At(f.Table([4]byte{'h', 'h', 'e', 'a'}), 6)
}

// CapHeight returns OS/2.sCapHeight in font units when OS/2 version >= 2.
func (f *Font) CapHeight() (int16, bool) {
	os2 := f.Table([4]byte{'O', 'S', '/', '2'})
	ver, ok := U16At(os2, 0)
	if !ok || ver < 2 {
		return 0, false
	}
	return I16At(os2, 88)
}

// ItalicAngle returns post.italicAngle as a signed 16.16 fixed-point integer.
func (f *Font) ItalicAngle() (int32, bool) {
	v, ok := U32At(f.Table([4]byte{'p', 'o', 's', 't'}), 4)
	if !ok {
		return 0, false
	}
	return int32(v), true
}

// Flags returns PDF FontDescriptor flags. Every font is referenced by glyph ID
// (symbolic flag 4), plus the italic flag (64) when post.italicAngle is
// non-zero.
func (f *Font) Flags() uint32 {
	flags := uint32(4)
	if angle, ok := f.ItalicAngle(); ok && angle != 0 {
		flags |= 64
	}
	return flags
}

// StemV estimates the PDF FontDescriptor StemV value from OS/2.usWeightClass,
// returning 80 for regular weight (400) or when OS/2 is unavailable.
func (f *Font) StemV() int {
	weight, ok := U16At(f.Table([4]byte{'O', 'S', '/', '2'}), 4)
	if !ok || weight == 0 {
		return 80
	}
	return int(weight) / 5
}

// PostScriptName returns nameID 6 from the SFNT name table, or "" if absent.
// It prefers Windows Unicode (en-US), then any Windows Unicode record, then
// Unicode platform, then Mac Roman.
func (f *Font) PostScriptName() string {
	name := f.Table([4]byte{'n', 'a', 'm', 'e'})
	count, ok := U16At(name, 2)
	if !ok {
		return ""
	}
	storageOffset, ok := U16At(name, 4)
	if !ok || int(storageOffset) > len(name) {
		return ""
	}
	storage := name[storageOffset:]

	bestScore := 0
	var bestBytes []byte
	var bestUTF16 bool

	for i := range int(count) {
		recOffset := 6 + 12*i
		if len(name)-recOffset < 12 {
			break
		}
		rec := name[recOffset : recOffset+12]
		platformID, _ := U16At(rec, 0)
		encodingID, _ := U16At(rec, 2)
		languageID, _ := U16At(rec, 4)
		nameID, _ := U16At(rec, 6)
		length, _ := U16At(rec, 8)
		strOffset, _ := U16At(rec, 10)
		if nameID != 6 {
			continue
		}
		end := int(strOffset) + int(length)
		if end > len(storage) {
			continue
		}
		var score int
		var isUTF16 bool
		switch {
		case platformID == 3 && (encodingID == 1 || encodingID == 10) && languageID == 0x0409:
			score, isUTF16 = 4, true
		case platformID == 3 && (encodingID == 1 || encodingID == 10):
			score, isUTF16 = 3, true
		case platformID == 0:
			score, isUTF16 = 2, true
		case platformID == 1 && encodingID == 0:
			score, isUTF16 = 1, false
		default:
			continue
		}
		if score > bestScore {
			bestScore = score
			bestBytes = storage[strOffset:end]
			bestUTF16 = isUTF16
		}
	}
	if bestScore == 0 {
		return ""
	}
	if !bestUTF16 {
		return string(bestBytes)
	}
	n := len(bestBytes) / 2
	units := make([]uint16, n)
	for i := range n {
		units[i] = binary.BigEndian.Uint16(bestBytes[2*i : 2*i+2])
	}
	return string(utf16.Decode(units))
}

// U16At reads a big-endian uint16 at byte offset at.
func U16At(data []byte, at int) (uint16, bool) {
	if at < 0 || len(data)-at < 2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(data[at : at+2]), true
}

// I16At reads a big-endian int16 at byte offset at.
func I16At(data []byte, at int) (int16, bool) {
	v, ok := U16At(data, at)
	if !ok {
		return 0, false
	}
	return int16(v), true
}

// U32At reads a big-endian uint32 at byte offset at.
func U32At(data []byte, at int) (uint32, bool) {
	if at < 0 || len(data)-at < 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(data[at : at+4]), true
}
