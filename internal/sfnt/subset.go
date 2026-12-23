package sfnt

import (
	"encoding/binary"
	"maps"
	"math"
	"math/bits"
	"slices"
)

// wholeChecksum is the required sum of all big-endian 32-bit words in a valid
// TrueType/OpenType font file once head.checkSumAdjustment is populated.
const wholeChecksum uint32 = 0xB1B0AFBA

func checksum(data []byte) uint32 {
	var sum uint32
	for len(data) >= 4 {
		sum += binary.BigEndian.Uint32(data[:4])
		data = data[4:]
	}
	if len(data) > 0 {
		var word [4]byte
		copy(word[:], data)
		sum += binary.BigEndian.Uint32(word[:])
	}
	return sum
}

// Subset holds a subsetted TrueType font file and its deterministic 6-letter
// uppercase subset tag.
type Subset struct {
	Bytes []byte
	Tag   string
}

// SubsetTrueType shrinks a TrueType glyf font to keep only the drawing tables
// and the outlines of glyph 0, used, and any composite glyph components they
// reference. Every kept glyph retains its original glyph ID. It returns
// (nil, false) for CFF ("OTTO") fonts or unreadable inputs.
func SubsetTrueType(data []byte, used []uint16) (*Subset, bool) {
	font, ok := Parse(data)
	if !ok || font.IsCFF() {
		return nil, false
	}
	head := font.Table([4]byte{'h', 'e', 'a', 'd'})
	hhea := font.Table([4]byte{'h', 'h', 'e', 'a'})
	hmtx := font.Table([4]byte{'h', 'm', 't', 'x'})
	maxp := font.Table([4]byte{'m', 'a', 'x', 'p'})
	loca := font.Table([4]byte{'l', 'o', 'c', 'a'})
	glyf := font.Table([4]byte{'g', 'l', 'y', 'f'})
	if head == nil || hhea == nil || hmtx == nil || maxp == nil || loca == nil || glyf == nil {
		return nil, false
	}
	if len(head) < 52 {
		return nil, false
	}

	countU16, ok := U16At(maxp, 4)
	if !ok {
		return nil, false
	}
	count := int(countU16)

	locFormat, ok := I16At(head, 50)
	if !ok {
		return nil, false
	}
	longLoca := locFormat != 0
	if longLoca && len(loca) < 4*(count+1) {
		return nil, false
	}
	if !longLoca && len(loca) < 2*(count+1) {
		return nil, false
	}

	offset := func(glyph int) (uint64, bool) {
		if longLoca {
			v, ok := U32At(loca, 4*glyph)
			if !ok {
				return 0, false
			}
			return uint64(v), true
		}
		v, ok := U16At(loca, 2*glyph)
		if !ok {
			return 0, false
		}
		return uint64(v) * 2, true
	}

	// Verify loca is non-decreasing and stays within glyf across all glyphs.
	prev, ok := offset(0)
	if !ok || prev > uint64(len(glyf)) {
		return nil, false
	}
	for glyph := range count {
		next, ok := offset(glyph + 1)
		if !ok || next < prev || next > uint64(len(glyf)) {
			return nil, false
		}
		prev = next
	}

	outline := func(glyph int) ([]byte, bool) {
		start, ok1 := offset(glyph)
		end, ok2 := offset(glyph + 1)
		if !ok1 || !ok2 || start > end || end > uint64(len(glyf)) {
			return nil, false
		}
		return glyf[start:end], true
	}

	// Keep glyph 0 (.notdef), all used glyphs, and their composite components.
	kept := make(map[uint16]struct{}, len(used)+1)
	stack := make([]int, 0, len(used)+1)
	for _, g := range used {
		stack = append(stack, int(g))
	}
	stack = append(stack, 0)

	for len(stack) > 0 {
		glyph := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if glyph >= count {
			continue
		}
		gid := uint16(glyph)
		if _, exists := kept[gid]; exists {
			continue
		}
		kept[gid] = struct{}{}

		out, ok := outline(glyph)
		if !ok {
			return nil, false
		}
		contours, ok := I16At(out, 0)
		if !ok || contours >= 0 {
			continue
		}

		at := 10
		for {
			flags, ok := U16At(out, at)
			if !ok {
				return nil, false
			}
			comp, ok := U16At(out, at+2)
			if !ok {
				return nil, false
			}
			stack = append(stack, int(comp))

			// Argument offsets (x/y or point indices), then transform matrix.
			at += 4
			if flags&0x01 != 0 {
				at += 4
			} else {
				at += 2
			}
			switch {
			case flags&0x08 != 0:
				at += 2
			case flags&0x40 != 0:
				at += 4
			case flags&0x80 != 0:
				at += 8
			}
			if flags&0x20 == 0 {
				break
			}
		}
	}

	newGlyf := make([]byte, 0)
	newLoca := make([]byte, 0, 4*(count+1))
	for glyph := range count {
		if uint64(len(newGlyf)) > math.MaxUint32 {
			return nil, false
		}
		newLoca = binary.BigEndian.AppendUint32(newLoca, uint32(len(newGlyf)))
		if _, ok := kept[uint16(glyph)]; ok {
			out, ok := outline(glyph)
			if !ok {
				return nil, false
			}
			newGlyf = append(newGlyf, out...)
			newGlyf = pad4(newGlyf)
		}
	}
	if uint64(len(newGlyf)) > math.MaxUint32 {
		return nil, false
	}
	newLoca = binary.BigEndian.AppendUint32(newLoca, uint32(len(newGlyf)))

	// Switch to 32-bit loca offsets and clear checkSumAdjustment before hashing.
	newHead := slices.Clone(head)
	newHead[50], newHead[51] = 0, 1
	clear(newHead[8:12])

	// Zero unused hmtx entries so they compress away; retain the last long
	// metric record because subsequent glyphs share its advance width.
	longRecordsU16, ok := U16At(hhea, 34)
	if !ok {
		return nil, false
	}
	longRecords := int(longRecordsU16)
	newHmtx := slices.Clone(hmtx)
	for glyph := range count {
		if _, ok := kept[uint16(glyph)]; ok {
			continue
		}
		var start, end int
		switch {
		case glyph+1 < longRecords:
			start, end = 4*glyph, 4*glyph+4
		case glyph < longRecords:
			continue
		default:
			start, end = 2*(glyph+longRecords), 2*(glyph+longRecords)+2
		}
		if start >= 0 && end <= len(newHmtx) {
			clear(newHmtx[start:end])
		}
	}

	type namedTable struct {
		tag  [4]byte
		data []byte
	}
	candidates := [9]namedTable{
		{[4]byte{'c', 'v', 't', ' '}, slices.Clone(font.Table([4]byte{'c', 'v', 't', ' '}))},
		{[4]byte{'f', 'p', 'g', 'm'}, slices.Clone(font.Table([4]byte{'f', 'p', 'g', 'm'}))},
		{[4]byte{'g', 'l', 'y', 'f'}, newGlyf},
		{[4]byte{'h', 'e', 'a', 'd'}, newHead},
		{[4]byte{'h', 'h', 'e', 'a'}, slices.Clone(hhea)},
		{[4]byte{'h', 'm', 't', 'x'}, newHmtx},
		{[4]byte{'l', 'o', 'c', 'a'}, newLoca},
		{[4]byte{'m', 'a', 'x', 'p'}, slices.Clone(maxp)},
		{[4]byte{'p', 'r', 'e', 'p'}, slices.Clone(font.Table([4]byte{'p', 'r', 'e', 'p'}))},
	}
	tables := make([]namedTable, 0, len(candidates))
	for _, t := range candidates {
		if t.data != nil {
			tables = append(tables, t)
		}
	}

	number := uint16(len(tables))
	power := uint16(15 - bits.LeadingZeros16(number))
	searchRange := uint16(16) << power
	rangeShift := 16*number - searchRange

	bytes := make([]byte, 0, 12+16*len(tables)+len(newGlyf)+len(newLoca)+len(newHmtx)+len(newHead))
	bytes = append(bytes, 0, 1, 0, 0)
	bytes = binary.BigEndian.AppendUint16(bytes, number)
	bytes = binary.BigEndian.AppendUint16(bytes, searchRange)
	bytes = binary.BigEndian.AppendUint16(bytes, power)
	bytes = binary.BigEndian.AppendUint16(bytes, rangeShift)

	place := uint64(12 + 16*len(tables))
	headPlace := 0
	for _, t := range tables {
		if place > math.MaxUint32 || uint64(len(t.data)) > math.MaxUint32 {
			return nil, false
		}
		if t.tag == [4]byte{'h', 'e', 'a', 'd'} {
			headPlace = int(place)
		}
		bytes = append(bytes, t.tag[:]...)
		bytes = binary.BigEndian.AppendUint32(bytes, checksum(t.data))
		bytes = binary.BigEndian.AppendUint32(bytes, uint32(place))
		bytes = binary.BigEndian.AppendUint32(bytes, uint32(len(t.data)))
		place += (uint64(len(t.data)) + 3) &^ 3
	}
	for _, t := range tables {
		bytes = append(bytes, t.data...)
		bytes = pad4(bytes)
	}
	rest := wholeChecksum - checksum(bytes)
	binary.BigEndian.PutUint32(bytes[headPlace+8:headPlace+12], rest)

	// Deterministic 6-letter uppercase tag from sorted kept glyph IDs (FNV-1a).
	sortedKept := slices.Sorted(maps.Keys(kept))
	var hash uint64 = 0xcbf29ce484222325
	for _, gid := range sortedKept {
		hash = (hash ^ uint64(gid>>8)) * 0x0100000001b3
		hash = (hash ^ uint64(gid&0xff)) * 0x0100000001b3
	}
	var tag [6]byte
	for i := range 6 {
		tag[i] = 'A' + byte(hash%26)
		hash /= 26
	}
	return &Subset{
		Bytes: bytes,
		Tag:   string(tag[:]),
	}, true
}

func align4(n int) int {
	return (n + 3) &^ 3
}

func pad4(b []byte) []byte {
	if rem := len(b) % 4; rem != 0 {
		b = append(b, make([]byte, 4-rem)...)
	}
	return b
}
