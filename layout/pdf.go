package layout

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/flatepng"
	"github.com/zchee/pmd-go/internal/num128"
	"github.com/zchee/pmd-go/internal/sfnt"
	"github.com/zchee/pmd-go/internal/svgdraw"
	"github.com/zchee/pmd-go/parser"
)

// pdfPack caps how many non-stream objects share one compressed ObjStm so a
// reader looking up a single object does not decompress the entire file.
const pdfPack = 200

// maxUnpackStreamBytes bounds zlib decompression in Unpack so malformed PDF
// streams cannot exhaust memory.
const maxUnpackStreamBytes = 256 << 20

func decompressZlibBounded(data []byte, limit int64) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(zr, limit+1))
	closeErr := zr.Close()
	if readErr != nil {
		return nil, readErr
	}
	if int64(len(out)) > limit {
		return nil, errors.New("zlib stream exceeds size limit")
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return out, nil
}

func pdfNotImplemented(what string) *parser.Error {
	return parser.NewError(0, "not-implemented", "PDF export: "+what)
}

// pdfPt formats layout units as PDF points with trailing zeros stripped.
func pdfPt(units Units) string {
	return thousandths(units)
}

// thousandths formats a value measured in thousandths as a minimal decimal string.
func thousandths(value int64) string {
	sign := ""
	var mag uint64
	if value < 0 {
		sign = "-"
		mag = uint64(-(value + 1)) + 1
	} else {
		mag = uint64(value)
	}
	text := fmt.Sprintf("%s%d.%03d", sign, mag/1000, mag%1000)
	text = strings.TrimRight(text, "0")
	text = strings.TrimRight(text, ".")
	return text
}

func pdfRGB(color parser.RGB) string {
	part := func(v uint8) string {
		return thousandths(num128.MulDivRound(int64(v), 1000, 255))
	}
	return part(color[0]) + " " + part(color[1]) + " " + part(color[2])
}

// pdfName encodes arbitrary text as a PDF name object using #XX escapes for
// bytes outside regular ASCII graphic characters or PDF delimiters.
func pdfName(text string) string {
	var out strings.Builder
	out.Grow(len(text) + 1)
	out.WriteByte('/')
	for i := range len(text) {
		b := text[i]
		if b > 0x20 && b < 0x7f && bytes.IndexByte([]byte("()<>[]{}/%#"), b) < 0 {
			out.WriteByte(b)
		} else {
			fmt.Fprintf(&out, "#%02X", b)
		}
	}
	return out.String()
}

// pdfFontName sanitizes an asset id for use as a PDF font name.
func pdfFontName(asset string) string {
	var out strings.Builder
	out.Grow(len(asset))
	for _, r := range asset {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			out.WriteRune(r)
		case r == '-' || r == '_' || r == '.':
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
	}
	return out.String()
}

// pdfDate converts an ISO-8601 date/time string from metadata to PDF date syntax.
func pdfDate(date string) string {
	digits := func(s string) string {
		var b strings.Builder
		for i := range len(s) {
			if s[i] >= '0' && s[i] <= '9' {
				b.WriteByte(s[i])
			}
		}
		return b.String()
	}
	day, rest, _ := strings.Cut(date, "T")
	zoneAt := strings.IndexAny(rest, "Z+-")
	if zoneAt < 0 {
		zoneAt = len(rest)
	}
	clock, zone := rest[:zoneAt], rest[zoneAt:]
	var out strings.Builder
	out.WriteString("D:")
	out.WriteString(digits(day))
	out.WriteString(digits(clock))
	if hours, mins, ok := strings.Cut(zone, ":"); ok {
		fmt.Fprintf(&out, "%s'%s'", hours, mins)
	} else {
		out.WriteString(zone)
	}
	return out.String()
}

// stream adds a PDF stream object whose dictionary entries (excluding /Length)
// are given in dict.
func (o *pdfObjects) stream(dict string, data []byte) int {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "<< %s /Length %d >>\nstream\n", dict, len(data))
	buf.Write(data)
	buf.WriteString("\nendstream")
	id := o.add(buf.Bytes())
	o.streams[id-1] = true
	return id
}

// packed compresses data with zlib and adds it as a /FlateDecode PDF stream.
func (o *pdfObjects) packed(dict string, data []byte) int {
	full := strings.TrimLeft(dict+" /Filter /FlateDecode", " ")
	return o.stream(full, flatepng.CompressZlib(data))
}

// finish serializes all objects into a PDF 1.7 file with compressed object
// streams and a cross-reference stream.
func (o *pdfObjects) finish(root, info int) []byte {
	out := append([]byte(nil), "%PDF-1.7\n%\xE2\xE3\xCF\xD3\n"...)
	count := len(o.bodies)
	left := 0
	for _, isStream := range o.streams {
		if !isStream {
			left++
		}
	}

	type xrefEntry struct {
		kind   byte
		place  int
		within int
	}
	places := make([]xrefEntry, 1, count+2)
	places[0] = xrefEntry{kind: 0, place: 0, within: 0xFFFF}

	type objStm struct {
		dict string
		data []byte
	}
	var packed []objStm
	var head strings.Builder
	var held []byte
	pack := count + 1
	within := 0

	for i, body := range o.bodies {
		if o.streams[i] {
			places = append(places, xrefEntry{kind: 1, place: len(out), within: 0})
			out = fmt.Appendf(out, "%d 0 obj\n", i+1)
			out = append(out, body...)
			out = append(out, "\nendobj\n"...)
			continue
		}
		places = append(places, xrefEntry{kind: 2, place: pack, within: within})
		fmt.Fprintf(&head, "%d %d ", i+1, len(held))
		held = append(held, body...)
		held = append(held, '\n')
		left--
		within++
		if within == pdfPack || left == 0 {
			header := head.String()
			dict := fmt.Sprintf("/Type /ObjStm /N %d /First %d", within, len(header))
			data := make([]byte, 0, len(header)+len(held))
			data = append(data, header...)
			data = append(data, held...)
			packed = append(packed, objStm{dict: dict, data: data})
			head.Reset()
			held = held[:0]
			pack++
			within = 0
		}
	}

	for _, stm := range packed {
		id := o.packed(stm.dict, stm.data)
		places = append(places, xrefEntry{kind: 1, place: len(out), within: 0})
		out = fmt.Appendf(out, "%d 0 obj\n", id)
		out = append(out, o.bodies[id-1]...)
		out = append(out, "\nendobj\n"...)
	}

	start := len(out)
	places = append(places, xrefEntry{kind: 1, place: start, within: 0})
	size := len(places)
	wide := 8
	limit := uint64(max(start, size))
	for bytesWide := 1; bytesWide < 8; bytesWide++ {
		if limit>>(8*bytesWide) == 0 {
			wide = bytesWide
			break
		}
	}
	table := make([]byte, 0, size*(3+wide))
	for _, entry := range places {
		table = append(table, entry.kind)
		p := uint64(entry.place)
		for shift := wide - 1; shift >= 0; shift-- {
			table = append(table, byte(p>>(8*shift)))
		}
		table = append(table, byte(entry.within>>8), byte(entry.within))
	}
	dict := fmt.Sprintf("/Type /XRef /Size %d /W [1 %d 2] /Root %d 0 R /Info %d 0 R", size, wide, root, info)
	id := o.packed(dict, table)
	out = fmt.Appendf(out, "%d 0 obj\n", id)
	out = append(out, o.bodies[id-1]...)
	out = fmt.Appendf(out, "\nendobj\nstartxref\n%d\n%%%%EOF\n", start)
	return out
}

// Unpack reads back every object of a PDF produced by (*Result).PDF through its
// cross-reference stream and compressed object streams, joined by newlines in
// object-number order. It returns nil if data cannot be read as such a PDF.
func Unpack(data []byte) []byte {
	objs, ok := unpackObjects(data)
	if !ok {
		return nil
	}
	return bytes.Join(objs, []byte{'\n'})
}

func unpackObjects(pdf []byte) ([][]byte, bool) {
	readObject := func(at int) (int, []byte, bool) {
		if at < 0 || at > len(pdf) {
			return 0, nil, false
		}
		rel := bytes.Index(pdf[at:], []byte(" 0 obj\n"))
		if rel < 0 {
			return 0, nil, false
		}
		head := at + rel
		num, err := strconv.Atoi(string(pdf[at:head]))
		if err != nil || num < 0 {
			return 0, nil, false
		}
		bodyStart := head + len(" 0 obj\n")
		endObjRel := bytes.Index(pdf[bodyStart:], []byte("\nendobj\n"))
		end := -1
		if bytes.HasPrefix(pdf[bodyStart:], []byte("<< ")) {
			dictRel := bytes.Index(pdf[bodyStart:], []byte(" >>\nstream\n"))
			if dictRel >= 0 && (endObjRel < 0 || dictRel < endObjRel) {
				dict := string(pdf[bodyStart : bodyStart+dictRel])
				_, lenStr, ok := strings.CutLast(dict, "/Length ")
				if !ok {
					return 0, nil, false
				}
				length, err := strconv.Atoi(lenStr)
				streamStart := bodyStart + dictRel + len(" >>\nstream\n")
				if err != nil || length < 0 || length > len(pdf)-streamStart-len("\nendstream") {
					return 0, nil, false
				}
				end = streamStart + length + len("\nendstream")
			}
		}
		if end < 0 {
			if endObjRel < 0 {
				return 0, nil, false
			}
			end = bodyStart + endObjRel
		}
		if end > len(pdf) || !bytes.HasPrefix(pdf[end:], []byte("\nendobj\n")) {
			return 0, nil, false
		}
		return num, pdf[bodyStart:end], true
	}

	readPacked := func(body []byte) (string, []byte, bool) {
		dictEnd := bytes.Index(body, []byte(" >>\nstream\n"))
		if dictEnd < 0 || len(body) < dictEnd+len(" >>\nstream\n")+len("\nendstream") {
			return "", nil, false
		}
		if dictEnd < 3 {
			return "", nil, false
		}
		dict := string(body[3:dictEnd])
		prefix, _, ok := strings.CutLast(dict, " /Filter /FlateDecode /Length ")
		if !ok {
			return "", nil, false
		}
		dataStart := dictEnd + len(" >>\nstream\n")
		dataEnd := len(body) - len("\nendstream")
		inflated, err := decompressZlibBounded(body[dataStart:dataEnd], maxUnpackStreamBytes)
		if err != nil {
			return "", nil, false
		}
		return prefix, inflated, true
	}

	tail, ok := bytes.CutSuffix(pdf, []byte("\n%%EOF\n"))
	if !ok {
		return nil, false
	}
	line := bytes.LastIndexByte(tail, '\n')
	if line < 0 {
		return nil, false
	}
	start, err := strconv.Atoi(string(tail[line+1:]))
	if err != nil || start < 0 || !bytes.HasSuffix(tail[:line], []byte("\nendobj\nstartxref")) {
		return nil, false
	}
	last, body, ok := readObject(start)
	if !ok {
		return nil, false
	}
	said, table, ok := readPacked(body)
	if !ok {
		return nil, false
	}
	said, ok = strings.CutPrefix(said, "/Type /XRef /Size ")
	if !ok {
		return nil, false
	}
	sizeStr, said, ok := strings.Cut(said, " /W [1 ")
	if !ok {
		return nil, false
	}
	wideStr, _, ok := strings.Cut(said, " 2] /Root ")
	if !ok {
		return nil, false
	}
	size, err1 := strconv.Atoi(sizeStr)
	wide, err2 := strconv.Atoi(wideStr)
	if err1 != nil || err2 != nil || wide < 1 || wide > 8 {
		return nil, false
	}
	stride := 3 + wide
	if last < 0 || size < 1 || stride <= 0 || size > len(table)/stride || size != last+1 || len(table) != size*stride {
		return nil, false
	}
	decodeEntry := func(entry []byte) (int, int) {
		var p int
		for _, b := range entry[1 : 1+wide] {
			p = (p << 8) | int(b)
		}
		within := (int(entry[1+wide]) << 8) | int(entry[2+wide])
		return p, within
	}
	first := table[:stride]
	if first[0] != 0 || first[1+wide] != 0xFF || first[2+wide] != 0xFF {
		return nil, false
	}
	for _, b := range first[1 : 1+wide] {
		if b != 0 {
			return nil, false
		}
	}

	type packOffset struct {
		num int
		off int
	}
	type cachedPack struct {
		count   int
		first   int
		data    []byte
		offsets []packOffset
	}
	packs := make(map[int]cachedPack)
	objects := make([][]byte, 0, size-1)
	for i := 1; i < size; i++ {
		entry := table[i*stride : (i+1)*stride]
		at, within := decodeEntry(entry)
		var found int
		var objBody []byte
		switch entry[0] {
		case 1:
			var ok bool
			found, objBody, ok = readObject(at)
			if !ok {
				return nil, false
			}
			objBody = slices.Clone(objBody)
		case 2:
			p, exists := packs[at]
			if !exists {
				if at < 0 || at >= size {
					return nil, false
				}
				packEntry := table[at*stride : (at+1)*stride]
				if packEntry[0] != 1 {
					return nil, false
				}
				packAt, _ := decodeEntry(packEntry)
				_, packBody, ok := readObject(packAt)
				if !ok {
					return nil, false
				}
				packSaid, packData, ok := readPacked(packBody)
				if !ok {
					return nil, false
				}
				packSaid, ok = strings.CutPrefix(packSaid, "/Type /ObjStm /N ")
				if !ok {
					return nil, false
				}
				countStr, firstStr, ok := strings.Cut(packSaid, " /First ")
				if !ok {
					return nil, false
				}
				n, err1 := strconv.Atoi(countStr)
				off, err2 := strconv.Atoi(firstStr)
				if err1 != nil || err2 != nil || n < 0 || off < 0 || off > len(packData) {
					return nil, false
				}
				tokens := strings.Fields(string(packData[:off]))
				if n > len(tokens)/2 {
					return nil, false
				}
				offsets := make([]packOffset, n)
				for j := range n {
					objNum, err1 := strconv.Atoi(tokens[2*j])
					objOff, err2 := strconv.Atoi(tokens[2*j+1])
					if err1 != nil || err2 != nil || objOff < 0 {
						return nil, false
					}
					offsets[j] = packOffset{num: objNum, off: objOff}
				}
				p = cachedPack{count: n, first: off, data: packData, offsets: offsets}
				packs[at] = p
			}
			if within < 0 || within >= p.count || p.first < 0 || p.first > len(p.data) {
				return nil, false
			}
			found = p.offsets[within].num
			from := p.offsets[within].off
			to := len(p.data) - p.first
			if within+1 < p.count {
				to = p.offsets[within+1].off
			}
			if from < 0 || to < from || to > len(p.data)-p.first {
				return nil, false
			}
			trimmed, ok := bytes.CutSuffix(p.data[p.first+from:p.first+to], []byte{'\n'})
			if !ok {
				return nil, false
			}
			objBody = slices.Clone(trimmed)
		default:
			return nil, false
		}
		if found != i {
			return nil, false
		}
		objects = append(objects, objBody)
	}
	return objects, true
}

// fontUse tracks a face's raw bytes, advance widths, used glyphs, and ToUnicode
// mappings collected while writing pages.
type fontUse struct {
	bytes      []byte
	unitsPerEm int64
	advances   []uint16
	text       map[uint16]string
	used       map[uint16]struct{}
	hasSpace   bool
	space      uint16
}

func readFontUse(data []byte, id string) (*fontUse, *parser.Error) {
	bad := func() *parser.Error {
		return parser.NewError(0, "bad-font", fmt.Sprintf("asset `%s` lacks a table that a PDF needs", id))
	}
	f, ok := sfnt.Parse(data)
	if !ok {
		return nil, bad()
	}
	head := f.Table([4]byte{'h', 'e', 'a', 'd'})
	hhea := f.Table([4]byte{'h', 'h', 'e', 'a'})
	hmtx := f.Table([4]byte{'h', 'm', 't', 'x'})
	maxp := f.Table([4]byte{'m', 'a', 'x', 'p'})
	if head == nil || hhea == nil || hmtx == nil || maxp == nil {
		return nil, bad()
	}
	upem, ok := sfnt.U16At(head, 18)
	if !ok || upem == 0 {
		return nil, bad()
	}
	longMetrics, ok := sfnt.U16At(hhea, 34)
	if !ok || longMetrics == 0 {
		return nil, bad()
	}
	numGlyphs, ok := sfnt.U16At(maxp, 4)
	if !ok {
		return nil, bad()
	}
	advances := make([]uint16, numGlyphs)
	for g := range int(numGlyphs) {
		idx := min(g, int(longMetrics)-1)
		adv, ok := sfnt.U16At(hmtx, 4*idx)
		if !ok {
			return nil, bad()
		}
		advances[g] = adv
	}
	return &fontUse{
		bytes:      data,
		unitsPerEm: int64(upem),
		advances:   advances,
		text:       make(map[uint16]string),
		used:       make(map[uint16]struct{}),
	}, nil
}

// width returns glyph's advance in thousandths of PDF glyph space (1/1000 em).
func (f *fontUse) width(glyph uint16) int64 {
	var adv uint16
	if int(glyph) < len(f.advances) {
		adv = f.advances[glyph]
	}
	return num128.MulDivRound(int64(adv), 1_000_000, f.unitsPerEm)
}

// note records every glyph in run and its source text slice. It returns false
// when the mapping is not one-to-one (e.g., combining marks or reused glyphs),
// requiring /ActualText on the content stream span.
func (f *fontUse) note(run *TextRun) bool {
	plain := true
	for i, g := range run.Glyphs {
		id := uint16(g.ID)
		f.used[id] = struct{}{}
		start := int(g.Cluster)
		end := len(run.Text)
		if i+1 < len(run.Glyphs) {
			end = int(run.Glyphs[i+1].Cluster)
		}
		validBounds := start >= 0 && start < end && end <= len(run.Text) &&
			utf8.RuneStart(run.Text[start]) &&
			(end == len(run.Text) || utf8.RuneStart(run.Text[end]))
		if !validBounds || !utf8.ValidString(run.Text[start:end]) {
			plain = false
			continue
		}
		text := run.Text[start:end]
		if known, exists := f.text[id]; exists {
			if known != text {
				plain = false
			}
		} else {
			f.text[id] = text
		}
	}
	return plain
}

// spaceAfter returns the font's space glyph if the next word of the same body
// part starts on another line or after a horizontal gap.
func (f *fontUse) spaceAfter(run *TextRun, after []Item) (uint16, bool) {
	if !f.hasSpace || len(run.Glyphs) == 0 {
		return 0, false
	}
	last := run.Glyphs[len(run.Glyphs)-1]
	end := run.X + last.X + num128.MulDivRound(f.width(uint16(last.ID)), run.Size, 1_000_000)
	apart := false
	decided := false
	for i := range after {
		switch after[i].Kind {
		case ItemText:
			next := &after[i].Run
			apart = next.Baseline != run.Baseline || next.X > end+run.Size/20
			decided = true
		case ItemPart:
			apart = false
			decided = true
		}
		if decided {
			break
		}
	}
	if !apart {
		return 0, false
	}
	if known, exists := f.text[f.space]; exists && known != " " {
		return 0, false
	}
	f.text[f.space] = " "
	f.used[f.space] = struct{}{}
	return f.space, true
}

// pdfContent accumulates PDF operators for a page or form-field appearance stream.
type pdfContent struct {
	out     strings.Builder
	height  Units
	inText  bool
	hasFill bool
	fill    parser.RGB
	hasFont bool
	face    int
	size    Units
}

func newPDFContent(height Units) *pdfContent {
	return &pdfContent{height: height}
}

func (c *pdfContent) text(on bool) {
	if on != c.inText {
		if on {
			c.out.WriteString("BT\n")
		} else {
			c.out.WriteString("ET\n")
		}
		c.inText = on
	}
}

func (c *pdfContent) setFill(color parser.RGB) {
	if !c.hasFill || c.fill != color {
		fmt.Fprintf(&c.out, "%s rg\n", pdfRGB(color))
		c.hasFill = true
		c.fill = color
	}
}

func (c *pdfContent) rect(x, y, width, height Units, color parser.RGB) {
	c.text(false)
	c.setFill(color)
	bottom := c.height - y - height
	fmt.Fprintf(&c.out, "%s %s %s %s re f\n", pdfPt(x), pdfPt(bottom), pdfPt(width), pdfPt(height))
}

func (c *pdfContent) image(place [4]Units, imgIndex int, drawing *svgdraw.Drawing) {
	c.text(false)
	x, y, width, height := place[0], place[1], place[2], place[3]
	bottom := c.height - y - height
	if drawing == nil {
		fmt.Fprintf(&c.out, "q %s 0 0 %s %s %s cm /Im%d Do Q\n",
			pdfPt(width), pdfPt(height), pdfPt(x), pdfPt(bottom), imgIndex)
		return
	}
	w := float64(width) / 1000.0
	h := float64(height) / 1000.0
	across := w / drawing.Width
	up := h / drawing.Height
	if !drawing.Stretch {
		scale := min(across, up)
		across, up = scale, scale
	}
	tx := float64(x)/1000.0 + (w-across*drawing.Width)/2.0
	ty := float64(bottom)/1000.0 + (h-up*drawing.Height)/2.0
	fmt.Fprintf(&c.out, "q %s 0 0 %s %s %s cm /Im%d Do Q\n",
		svgdraw.FormatNumber(across, 6),
		svgdraw.FormatNumber(up, 6),
		svgdraw.FormatNumber(tx, 4),
		svgdraw.FormatNumber(ty, 4),
		imgIndex,
	)
}

func (c *pdfContent) run(run *TextRun, font *fontUse, plain bool, hasSpace bool, space uint16) {
	if run.Size <= 0 {
		return
	}
	c.text(true)
	c.setFill(run.Color)
	if !c.hasFont || c.face != run.Face || c.size != run.Size {
		fmt.Fprintf(&c.out, "/F%d %s Tf\n", run.Face, pdfPt(run.Size))
		c.hasFont = true
		c.face = run.Face
		c.size = run.Size
	}
	baseline := c.height - run.Baseline
	fmt.Fprintf(&c.out, "1 0 0 1 %s %s Tm\n", pdfPt(run.X), pdfPt(baseline))
	if !plain {
		actual := utf16Hex(run.Text)
		if hasSpace {
			actual += "0020"
		}
		fmt.Fprintf(&c.out, "/Span << /ActualText <FEFF%s> >> BDC\n", actual)
	}
	size := run.Size
	pen := run.X * 1_000_000
	open := false
	c.out.WriteByte('[')
	for _, g := range run.Glyphs {
		wanted := (run.X + g.X) * 1_000_000
		tenths := num128.MulDivRound(pen-wanted, 1, size*100)
		if tenths != 0 || g.Y != 0 {
			if open {
				c.out.WriteByte('>')
				open = false
			}
			if tenths != 0 {
				sign := ""
				mag := uint64(tenths)
				if tenths < 0 {
					sign = "-"
					mag = uint64(-(tenths + 1)) + 1
				}
				fmt.Fprintf(&c.out, "%s%d", sign, mag/10)
				if mag%10 != 0 {
					fmt.Fprintf(&c.out, ".%d", mag%10)
				}
				pen -= tenths * size * 100
			}
		}
		id := uint16(g.ID)
		if g.Y != 0 {
			fmt.Fprintf(&c.out, "] TJ %s Ts [<%04X>] TJ 0 Ts [", pdfPt(g.Y), id)
		} else {
			if !open {
				c.out.WriteByte('<')
				open = true
			}
			fmt.Fprintf(&c.out, "%04X", id)
		}
		pen += font.width(id) * size
	}
	if hasSpace {
		if !open {
			c.out.WriteByte('<')
			open = true
		}
		fmt.Fprintf(&c.out, "%04X", space)
	}
	if open {
		c.out.WriteByte('>')
	}
	c.out.WriteString("] TJ\n")
	if !plain {
		c.out.WriteString("EMC\n")
	}
}

// writeFont emits the five PDF objects for a Type0 CIDFont (subset TrueType or
// whole CFF OpenType) and its ToUnicode CMap.
func writeFont(objs *pdfObjects, font *fontUse, asset string) int {
	parsed, _ := sfnt.Parse(font.bytes)
	perEm := func(v int64) int64 {
		return num128.MulDivRound(v, 1000, font.unitsPerEm)
	}
	var bbox [4]int64
	if rawBox, ok := parsed.BBox(); ok {
		for i, v := range rawBox {
			bbox[i] = perEm(int64(v))
		}
	}
	var ascent, descent int64
	if v, ok := parsed.Ascender(); ok {
		ascent = perEm(int64(v))
	}
	if v, ok := parsed.Descender(); ok {
		descent = perEm(int64(v))
	}
	capHeight := ascent
	if v, ok := parsed.CapHeight(); ok {
		capHeight = perEm(int64(v))
	}
	angle := 0
	if rawAngle, ok := parsed.ItalicAngle(); ok {
		angle = int(rawAngle >> 16)
	}
	flags := parsed.Flags()

	usedSorted := slices.Sorted(maps.Keys(font.used))
	name := pdfFontName(asset)
	fontBytes := font.bytes
	if !parsed.IsCFF() {
		if sub, ok := sfnt.SubsetTrueType(font.bytes, usedSorted); ok {
			name = sub.Tag + "+" + name
			fontBytes = sub.Bytes
		}
	}

	var fileKey, fileDict, kind, cidMap string
	if parsed.IsCFF() {
		fileKey = "FontFile3"
		fileDict = "/Subtype /OpenType"
		kind = "CIDFontType0"
	} else {
		fileKey = "FontFile2"
		fileDict = fmt.Sprintf("/Length1 %d", len(fontBytes))
		kind = "CIDFontType2"
		cidMap = " /CIDToGIDMap /Identity"
	}
	fileID := objs.packed(fileDict, fontBytes)
	descriptor := objs.addString(fmt.Sprintf(
		"<< /Type /FontDescriptor /FontName /%s /Flags %d "+
			"/FontBBox [%d %d %d %d] /ItalicAngle %d /Ascent %d /Descent %d "+
			"/CapHeight %d /StemV 80 /%s %d 0 R >>",
		name, flags, bbox[0], bbox[1], bbox[2], bbox[3],
		angle, ascent, descent, capHeight, fileKey, fileID,
	))

	var widths strings.Builder
	hasLast := false
	var last uint16
	for _, g := range usedSorted {
		if !hasLast || last+1 != g {
			if hasLast {
				widths.WriteString("] ")
			}
			fmt.Fprintf(&widths, "%d [", g)
		} else {
			widths.WriteByte(' ')
		}
		widths.WriteString(thousandths(font.width(g)))
		last = g
		hasLast = true
	}
	if hasLast {
		widths.WriteByte(']')
	}
	descendant := objs.addString(fmt.Sprintf(
		"<< /Type /Font /Subtype /%s /BaseFont /%s "+
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> "+
			"/FontDescriptor %d 0 R /DW 0 /W [%s]%s >>",
		kind, name, descriptor, widths.String(), cidMap,
	))

	var cmap strings.Builder
	cmap.WriteString(
		"/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
			"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
			"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n",
	)
	textKeys := slices.Sorted(maps.Keys(font.text))
	for start := 0; start < len(textKeys); start += 100 {
		chunk := textKeys[start:min(start+100, len(textKeys))]
		fmt.Fprintf(&cmap, "%d beginbfchar\n", len(chunk))
		for _, g := range chunk {
			fmt.Fprintf(&cmap, "<%04X> <%s>\n", g, utf16Hex(font.text[g]))
		}
		cmap.WriteString("endbfchar\n")
	}
	cmap.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend")
	toUnicode := objs.packed("", []byte(cmap.String()))

	return objs.addString(fmt.Sprintf(
		"<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H "+
			"/DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>",
		name, descendant, toUnicode,
	))
}

func jpegComponents(data []byte) (byte, bool) {
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return 0, false
	}
	at := 2
	for {
		if at >= len(data) || data[at] != 0xff {
			return 0, false
		}
		for at+1 < len(data) && data[at+1] == 0xff {
			at++
		}
		if at+1 >= len(data) {
			return 0, false
		}
		marker := data[at+1]
		at += 2
		if marker == 0x01 || (marker >= 0xd0 && marker <= 0xd8) {
			continue
		}
		if marker == 0xd9 || marker == 0xda {
			return 0, false
		}
		if at+2 > len(data) {
			return 0, false
		}
		length, ok := sfnt.U16At(data, at)
		if !ok || int(length) < 2 || int(length) > len(data)-at {
			return 0, false
		}
		if marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc {
			if at+7 >= len(data) {
				return 0, false
			}
			return data[at+7], true
		}
		at += int(length)
	}
}

func readDrawing(img *Image) (*svgdraw.Drawing, *parser.Error) {
	bad := func(why string) *parser.Error {
		return parser.NewError(0, "bad-image", fmt.Sprintf("asset `%s` cannot be read: %s", img.ID, why))
	}
	d, err := svgdraw.Read(string(img.Bytes))
	if err != nil {
		if ref, ok := errors.AsType[*svgdraw.RefusalError](err); ok {
			if ref.Kind == svgdraw.ErrUnsupported {
				return nil, pdfNotImplemented(fmt.Sprintf(
					"asset `%s` is an SVG image with %s, and only shapes with plain colours are drawn",
					img.ID, ref.Reason,
				))
			}
			return nil, bad(ref.Reason)
		}
		return nil, bad(err.Error())
	}
	return d, nil
}

func writeDrawing(objs *pdfObjects, d *svgdraw.Drawing) int {
	var states strings.Builder
	for i, op := range d.Opacities {
		fmt.Fprintf(&states, "/G%d << /ca %s /CA %s >> ", i, op[0], op[1])
	}
	dict := fmt.Sprintf(
		"/Type /XObject /Subtype /Form /BBox [0 0 %s %s] /Resources << /ExtGState << %s>> >>",
		svgdraw.FormatNumber(d.Width, 4),
		svgdraw.FormatNumber(d.Height, 4),
		states.String(),
	)
	return objs.packed(dict, []byte(strings.TrimRight(d.Content, " \t\r\n")))
}

func writeImage(objs *pdfObjects, img *Image) (int, *parser.Error) {
	bad := func() *parser.Error {
		return parser.NewError(0, "bad-image", fmt.Sprintf("asset `%s` cannot be read", img.ID))
	}
	switch img.MediaType {
	case "image/jpeg":
		components, ok := jpegComponents(img.Bytes)
		if !ok {
			return 0, bad()
		}
		var space string
		switch components {
		case 1:
			space = "/DeviceGray"
		case 3:
			space = "/DeviceRGB"
		case 4:
			space = "/DeviceCMYK /Decode [1 0 1 0 1 0 1 0]"
		default:
			return 0, bad()
		}
		width, height := img.Width/750, img.Height/750
		if width == 0 || height == 0 {
			if w, h, ok := flatepng.JPEGSize(img.Bytes); ok {
				width, height = int64(w), int64(h)
			}
		}
		if width <= 0 || height <= 0 {
			return 0, bad()
		}
		dict := fmt.Sprintf(
			"/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode",
			width, height, space,
		)
		return objs.stream(dict, img.Bytes), nil
	case "image/png":
		png, err := flatepng.UnpackPNG(img.Bytes)
		if err != nil || png.Width == 0 || png.Height == 0 {
			return 0, bad()
		}
		size := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d", png.Width, png.Height)
		var dict strings.Builder
		fmt.Fprintf(&dict, "%s /ColorSpace %s /BitsPerComponent %d", size, png.ColorSpace, png.BitsPerComponent)
		if len(png.ColorKey) > 0 {
			dict.WriteString(" /Mask [")
			for _, v := range png.ColorKey {
				fmt.Fprintf(&dict, "%d %d ", v, v)
			}
			dict.WriteByte(']')
		}
		if len(png.RawIDAT) > 0 {
			fmt.Fprintf(&dict,
				" /Filter /FlateDecode /DecodeParms << /Predictor 15 /Colors %d /BitsPerComponent %d /Columns %d >>",
				png.Colors, png.BitsPerComponent, png.Width,
			)
			return objs.stream(dict.String(), png.RawIDAT), nil
		}
		if len(png.SMask) > 0 {
			maskDict := fmt.Sprintf("%s /ColorSpace /DeviceGray /BitsPerComponent %d", size, png.SMaskBits)
			maskID := objs.packed(maskDict, png.SMask)
			fmt.Fprintf(&dict, " /SMask %d 0 R", maskID)
		}
		return objs.packed(dict.String(), png.Pixels), nil
	default:
		return 0, pdfNotImplemented(fmt.Sprintf(
			"asset `%s` is `%s`, and only JPEG, PNG and SVG images are written",
			img.ID, img.MediaType,
		))
	}
}

// blockPlainText renders blocks as plain text with one line per paragraph,
// omitting object replacement placeholders and prefixing task items with
// Unicode ballot box characters.
func blockPlainText(blocks []parser.Block, out *strings.Builder) {
	appendLine := func(text string) {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		for _, r := range text {
			if r != objectChar {
				out.WriteRune(r)
			}
		}
	}
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockHeading, parser.BlockParagraph:
			appendLine(textOfInlines(b.Content))
		case parser.BlockCode, parser.BlockHTML:
			appendLine(strings.TrimRight(b.Text, " \t\r\n"))
		case parser.BlockQuote, parser.BlockDirective:
			blockPlainText(b.Children, out)
		case parser.BlockList:
			for idx, item := range b.Items {
				before := out.Len()
				blockPlainText(item, out)
				if checked, ok := parser.TickedAt(b.Ticked, idx); ok {
					prefix := "\u2610 "
					if checked {
						prefix = "\u2612 "
					}
					full := out.String()
					at := before
					if strings.HasPrefix(full[before:], "\n") {
						at++
					}
					out.Reset()
					out.WriteString(full[:at])
					out.WriteString(prefix)
					out.WriteString(full[at:])
				}
			}
		case parser.BlockTable:
			allRows := make([]parser.TableRow, 0, len(b.Head)+len(b.Rows))
			allRows = append(allRows, b.Head...)
			allRows = append(allRows, b.Rows...)
			for r := range allRows {
				cells := make([]string, len(allRows[r].Cells))
				for c, cell := range allRows[r].Cells {
					cells[c] = textOfInlines(cell.Content)
				}
				appendLine(strings.Join(cells, " | "))
			}
		case parser.BlockRule:
		}
	}
}

const noteColor = "/C [1 0.914 0.541]"

func noteEntries(number int, comment *parser.Comment) string {
	var text strings.Builder
	blockPlainText(comment.Content, &text)
	var out strings.Builder
	fmt.Fprintf(&out, " /NM (comment-%d) /Contents %s", number, pdfTextString(text.String()))
	if comment.By != nil {
		fmt.Fprintf(&out, " /T %s", pdfTextString(*comment.By))
	}
	if comment.Date != nil {
		fmt.Fprintf(&out, " /M (%s)", pdfDate(*comment.Date))
	}
	return out.String()
}

func writeNote(objs *pdfObjects, entries string, places [][4]Units, pageHeight Units, blank int) (int, string) {
	var boxes [][4]Units
	for _, p := range places {
		if p[2] > 0 {
			boxes = append(boxes, p)
		}
	}
	if len(boxes) == 0 {
		var x, y Units
		if len(places) > 0 {
			x, y = places[0][0], places[0][1]
		}
		right := max(x-2000, 20_000)
		top := pageHeight - y
		rect := fmt.Sprintf("[%s %s %s %s]", pdfPt(right-20_000), pdfPt(top-20_000), pdfPt(right), pdfPt(top))
		body := fmt.Sprintf("<< /Type /Annot /Subtype /Text /Rect %s /Name /Comment %s%s >>", rect, noteColor, entries)
		return objs.addString(body), rect
	}
	first := boxes[0]
	around := [4]Units{first[0], first[1], first[0] + first[2], first[1] + first[3]}
	var corners strings.Builder
	for _, box := range boxes {
		x, y, w, h := box[0], box[1], box[2], box[3]
		left, right := pdfPt(x), pdfPt(x+w)
		top, bottom := pdfPt(pageHeight-y), pdfPt(pageHeight-y-h)
		fmt.Fprintf(&corners, "%s %s %s %s %s %s %s %s ", left, top, right, top, left, bottom, right, bottom)
		around[0] = min(around[0], x)
		around[1] = min(around[1], y)
		around[2] = max(around[2], x+w)
		around[3] = max(around[3], y+h)
	}
	rect := fmt.Sprintf("[%s %s %s %s]",
		pdfPt(around[0]), pdfPt(pageHeight-around[3]), pdfPt(around[2]), pdfPt(pageHeight-around[1]),
	)
	body := fmt.Sprintf(
		"<< /Type /Annot /Subtype /Highlight /Rect %s /QuadPoints [%s] %s /CA 0 /AP << /N %d 0 R >>%s >>",
		rect, strings.TrimRight(corners.String(), " "), noteColor, blank, entries,
	)
	return objs.addString(body), rect
}

type outlinePlace struct {
	heading int
	dest    string
}

func writeOutline(objs *pdfObjects, headings []parser.Heading, places []outlinePlace) (int, bool) {
	type outlineEntry struct {
		level uint8
		title string
		dest  string
	}
	var entries []outlineEntry
	for _, p := range places {
		if p.heading < 0 || p.heading >= len(headings) {
			continue
		}
		raw := textOfInlines(headings[p.heading].Content)
		title := strings.TrimSpace(strings.ReplaceAll(raw, string(objectChar), ""))
		if title != "" {
			entries = append(entries, outlineEntry{
				level: headings[p.heading].Level,
				title: title,
				dest:  p.dest,
			})
		}
	}
	if len(entries) == 0 {
		return 0, false
	}
	root := objs.reserve()
	ids := make([]int, len(entries))
	for i := range ids {
		ids[i] = objs.reserve()
	}
	under := make([][]int, len(entries)+1)
	parents := make([]int, len(entries))
	var open []int
	for i, e := range entries {
		for len(open) > 0 && entries[open[len(open)-1]].level >= e.level {
			open = open[:len(open)-1]
		}
		parent := len(entries)
		if len(open) > 0 {
			parent = open[len(open)-1]
		}
		under[parent] = append(under[parent], i)
		parents[i] = parent
		open = append(open, i)
	}
	below := make([]int, len(entries)+1)
	for i := len(entries) - 1; i >= 0; i-- {
		below[parents[i]] += 1 + below[i]
	}
	objOf := func(i int) int {
		if i >= 0 && i < len(ids) {
			return ids[i]
		}
		return root
	}
	ends := func(i int) string {
		list := under[i]
		if len(list) == 0 {
			return ""
		}
		return fmt.Sprintf(" /First %d 0 R /Last %d 0 R /Count %d", ids[list[0]], ids[list[len(list)-1]], below[i])
	}
	for i, e := range entries {
		beside := under[parents[i]]
		at := slices.Index(beside, i)
		var body strings.Builder
		fmt.Fprintf(&body, "<< /Title %s /Parent %d 0 R /Dest %s", pdfTextString(e.title), objOf(parents[i]), e.dest)
		if at > 0 {
			fmt.Fprintf(&body, " /Prev %d 0 R", ids[beside[at-1]])
		}
		if at+1 < len(beside) {
			fmt.Fprintf(&body, " /Next %d 0 R", ids[beside[at+1]])
		}
		body.WriteString(ends(i))
		body.WriteString(" >>")
		objs.setString(ids[i], body.String())
	}
	objs.setString(root, fmt.Sprintf("<< /Type /Outlines%s >>", ends(len(entries))))
	return root, true
}

type markPair struct {
	marked int
	empty  int
}

type formWidget struct {
	object    int
	entries   string
	states    *markPair
	hasOption bool
	option    string
}

type formField struct {
	kind    string
	name    string
	typed   string
	widgets []formWidget
}

type openKind uint8

const (
	openNothing openKind = iota
	openDecoration
	openElem
)

type openState struct {
	kind openKind
	elem int
}

type linkBox struct {
	place   [4]Units
	target  string
	hasLeaf bool
	leaf    int
	hasElem bool
	elem    int
	object  int
	body    string
	text    string
}

type lastLink struct {
	leaf   int
	elem   int
	target string
	words  bool
	left   bool
}

type langSpan struct {
	owner int
	lang  string
	elem  int
}

type pdfTagger struct {
	tree    *tagTree
	on      bool
	pages   int
	hasLeaf bool
	leaf    int
	open    openState
	marked  [][]int
	held    []int
	links   []linkBox
	last    *lastLink
	hasLang bool
	lang    string
	span    *langSpan
	notes   map[int]int
}

func (t *pdfTagger) page() int {
	return len(t.marked) - 1
}

func (t *pdfTagger) enter(c *pdfContent, hasElem bool, elem int) {
	wanted := openState{kind: openDecoration}
	if hasElem {
		wanted = openState{kind: openElem, elem: elem}
	}
	if t.open == wanted || !t.on {
		return
	}
	t.leave(c)
	if !hasElem {
		c.out.WriteString("/Artifact BMC\n")
	} else {
		p := t.page()
		mark := len(t.marked[p])
		t.marked[p] = append(t.marked[p], elem)
		t.tree.mark(elem, p, mark)
		fmt.Fprintf(&c.out, "/%s << /MCID %d >> BDC\n", t.tree.tag(elem), mark)
	}
	t.open = wanted
}

func (t *pdfTagger) leave(c *pdfContent) {
	if t.open.kind != openNothing {
		c.text(false)
		c.out.WriteString("EMC\n")
		t.open = openState{kind: openNothing}
	}
}

func (t *pdfTagger) nextKey() string {
	if t.on {
		return fmt.Sprintf(" /StructParent %d", t.pages+len(t.held))
	}
	return ""
}

func (t *pdfTagger) notesAt(run *TextRun, marked map[int][][4]Units, c *pdfContent) {
	if !t.hasLeaf || len(marked) == 0 {
		return
	}
	var reach Units
	if len(run.Glyphs) > 0 {
		reach = run.Glyphs[len(run.Glyphs)-1].X
	}
	keys := slices.Sorted(maps.Keys(marked))
	for _, num := range keys {
		if _, exists := t.notes[num]; exists {
			continue
		}
		starts := false
		for _, place := range marked[num] {
			x, y, w, h := place[0], place[1], place[2], place[3]
			over := run.X < x+w && run.X+reach >= x
			if w == 0 || (over && run.Baseline >= y && run.Baseline <= y+h) {
				starts = true
				break
			}
		}
		if !starts {
			continue
		}
		t.leave(c)
		elem := t.tree.child(t.leaf, "Annot", "")
		t.tree.hold(elem)
		t.notes[num] = elem
		t.span = nil
	}
}

func (t *pdfTagger) note(comment, page, noteObj int) {
	if !t.on {
		return
	}
	elem, exists := t.notes[comment]
	if !exists {
		elem = t.tree.child(t.tree.root(), "Annot", "")
		t.tree.hold(elem)
		t.notes[comment] = elem
	}
	t.tree.object(elem, page, noteObj)
	t.held = append(t.held, elem)
}

func (t *pdfTagger) reply(comment, answered int) {
	if elem, ok := t.notes[answered]; ok {
		t.notes[comment] = elem
	}
}

func (t *pdfTagger) hold(elem, object int) int {
	p := t.page()
	t.tree.hold(elem)
	t.tree.object(elem, p, object)
	t.held = append(t.held, elem)
	return t.pages + len(t.held) - 1
}

func (t *pdfTagger) word(run *TextRun) (int, bool) {
	owner, hasOwner := t.owner(run)
	if !hasOwner || !t.hasLang {
		t.span = nil
		return owner, hasOwner
	}
	if t.span != nil && t.span.owner == owner && t.span.lang == t.lang {
		return t.span.elem, true
	}
	says := " /Lang " + pdfTextString(t.lang)
	elem := t.tree.child(owner, "Span", says)
	t.tree.hold(elem)
	t.span = &langSpan{owner: owner, lang: t.lang, elem: elem}
	return elem, true
}

func (t *pdfTagger) owner(run *TextRun) (int, bool) {
	linkIdx := -1
	for i := range t.links {
		l := &t.links[i]
		x, y, w, h := l.place[0], l.place[1], l.place[2], l.place[3]
		inside := run.X >= x && run.X < x+w && run.Baseline >= y && run.Baseline <= y+h
		if l.hasLeaf == t.hasLeaf && (!l.hasLeaf || l.leaf == t.leaf) && inside {
			linkIdx = i
			break
		}
	}
	if linkIdx < 0 {
		if t.last != nil {
			t.last.left = true
		}
		return t.leaf, t.hasLeaf
	}
	link := &t.links[linkIdx]
	if link.text != "" {
		link.text += " "
	}
	link.text += run.Text
	if !link.hasElem {
		return 0, false
	}
	t.tree.hold(link.elem)
	if t.last != nil {
		if t.last.elem == link.elem {
			t.last.words = true
			t.last.left = false
		} else {
			t.last.left = true
		}
	}
	return link.elem, true
}

func (t *pdfTagger) link(place [4]Units, target string, object int, body string) {
	var hasElem bool
	var elem int
	if t.hasLeaf {
		hasElem = true
		if t.last != nil && t.last.leaf == t.leaf && t.last.target == target && t.last.words && !t.last.left {
			elem = t.last.elem
		} else {
			elem = t.tree.child(t.leaf, "Link", "")
		}
		t.last = &lastLink{
			leaf:   t.leaf,
			elem:   elem,
			target: target,
			words:  false,
			left:   false,
		}
	}
	t.links = append(t.links, linkBox{
		place:   place,
		target:  target,
		hasLeaf: t.hasLeaf,
		leaf:    t.leaf,
		hasElem: hasElem,
		elem:    elem,
		object:  object,
		body:    body,
	})
}

func (t *pdfTagger) endPage(c *pdfContent, objs *pdfObjects) {
	t.leave(c)
	links := t.links
	t.links = nil
	for i := range links {
		link := &links[i]
		body := link.body
		said := link.text
		if said == "" {
			said = strings.TrimLeft(link.target, "#")
		}
		body += " /Contents " + pdfTextString(said)
		if link.hasElem {
			key := t.hold(link.elem, link.object)
			body += fmt.Sprintf(" /StructParent %d", key)
		}
		body += " >>"
		objs.setString(link.object, body)
	}
}

// valueWords returns the relative indices within after of text runs that spell
// value with whitespace ignored.
func valueWords(after []Item, value string) []int {
	stripSpace := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s)
	}
	rest := stripSpace(value)
	var words []int
loop:
	for i := range after {
		switch after[i].Kind {
		case ItemRect:
			continue
		case ItemText:
			word := stripSpace(after[i].Run.Text)
			if word == "" {
				break loop
			}
			left, ok := strings.CutPrefix(rest, word)
			if !ok {
				break loop
			}
			rest = left
			words = append(words, i)
		default:
			break loop
		}
	}
	if rest == "" {
		return words
	}
	return nil
}

func writeMark(objs *pdfObjects, width, height Units, hasColor bool, color parser.RGB) int {
	var content strings.Builder
	if hasColor {
		inset := num128.MulDivRound(width, 1, 4)
		side := width - 2*inset
		fmt.Fprintf(&content, "%s rg %s %s %s %s re f",
			pdfRGB(color), pdfPt(inset), pdfPt(height-inset-side), pdfPt(side), pdfPt(side),
		)
	}
	dict := fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %s %s] /Resources << >>", pdfPt(width), pdfPt(height))
	return objs.stream(dict, []byte(content.String()))
}

func writeFields(objs *pdfObjects, fields []formField, doc *parser.Document) string {
	var roots strings.Builder
	for i := range fields {
		field := &fields[i]
		filled, hasFilled := doc.FormValue(field.name)
		title := pdfTextString(field.name)
		options := make([]string, len(field.widgets))
		for j := range field.widgets {
			options[j] = field.widgets[j].option
		}

		var onStates []string
		var entries string
		switch field.kind {
		case "check":
			state := "/Off"
			if hasFilled && filled == "yes" {
				state = "/Yes"
			}
			onStates = make([]string, len(options))
			for j := range onStates {
				onStates[j] = "/Yes"
			}
			entries = fmt.Sprintf("/FT /Btn /T %s /TU %s /DA (%s) /V %s", title, title, field.typed, state)
		case "choice":
			named := true
			for _, opt := range options {
				if opt == "" || opt == "Off" || len(opt) > 127 {
					named = false
					break
				}
			}
			onStates = make([]string, len(options))
			for j, opt := range options {
				if named {
					onStates[j] = pdfName(opt)
				} else {
					onStates[j] = fmt.Sprintf("/%d", j)
				}
			}
			state := "/Off"
			if hasFilled {
				for j, opt := range options {
					if opt == filled {
						state = onStates[j]
						break
					}
				}
			}
			entries = fmt.Sprintf("/FT /Btn /Ff 32768 /T %s /TU %s /DA (%s) /V %s", title, title, field.typed, state)
			if !named {
				vals := make([]string, len(options))
				for j, opt := range options {
					vals[j] = pdfTextString(opt)
				}
				entries += fmt.Sprintf(" /Opt [%s]", strings.Join(vals, " "))
			}
		default:
			val := ""
			if hasFilled {
				val = " /V " + pdfTextString(filled)
			}
			entries = fmt.Sprintf("/FT /Tx /T %s /TU %s /DA (%s)%s", title, title, field.typed, val)
		}

		parent := 0
		if field.kind == "choice" || len(field.widgets) > 1 {
			parent = objs.reserve()
		}
		var kids strings.Builder
		for j := range field.widgets {
			w := &field.widgets[j]
			var body strings.Builder
			fmt.Fprintf(&body, "<< %s", w.entries)
			if w.states != nil && j < len(onStates) {
				state := onStates[j]
				isOn := false
				if field.kind == "check" {
					isOn = hasFilled && filled == "yes"
				} else {
					isOn = w.hasOption && hasFilled && filled == w.option
				}
				shown := "/Off"
				if isOn {
					shown = state
				}
				fmt.Fprintf(&body, " /AP << /N << %s %d 0 R /Off %d 0 R >> >> /AS %s",
					state, w.states.marked, w.states.empty, shown,
				)
			}
			if parent > 0 {
				fmt.Fprintf(&body, " /Parent %d 0 R >>", parent)
				fmt.Fprintf(&kids, "%d 0 R ", w.object)
			} else {
				fmt.Fprintf(&body, " %s >>", entries)
				fmt.Fprintf(&roots, "%d 0 R ", w.object)
			}
			objs.setString(w.object, body.String())
		}
		if parent > 0 {
			objs.setString(parent, fmt.Sprintf("<< %s /Kids [%s] >>", entries, strings.TrimRight(kids.String(), " ")))
			fmt.Fprintf(&roots, "%d 0 R ", parent)
		}
	}
	return roots.String()
}

func linkAction(target string) (string, bool) {
	if id, ok := strings.CutPrefix(target, "#"); ok {
		return "/Dest " + pdfTextString(id), true
	}
	if strings.HasPrefix(target, "asset:") {
		return "", false
	}
	var url strings.Builder
	url.Grow(len(target))
	for i := range len(target) {
		b := target[i]
		switch {
		case b == '(' || b == ')' || b == '\\':
			url.WriteByte('\\')
			url.WriteByte(b)
		case b >= 0x21 && b <= 0x7e:
			url.WriteByte(b)
		default:
			fmt.Fprintf(&url, "%%%02X", b)
		}
	}
	return fmt.Sprintf("/A << /S /URI /URI (%s) >>", url.String()), true
}

// PDF writes the laid-out document as a PDF 1.7 file using metadata, assets,
// headings, form fields, and comments from doc.
func (r *Result) PDF(doc *parser.Document) ([]byte, error) {
	var faces []Face
	if r.Fonts != nil {
		faces = r.Fonts.Faces
	}
	fonts := make([]*fontUse, 0, len(faces))
	for i := range faces {
		face := &faces[i]
		raw := face.RawBytes
		if len(raw) == 0 {
			asset, ok := doc.AssetByID(face.Asset)
			if !ok {
				return nil, parser.NewError(0, "unknown-asset", fmt.Sprintf("no asset has the id `%s`", face.Asset))
			}
			var err error
			raw, err = asset.Bytes()
			if err != nil {
				return nil, err
			}
		}
		fu, ferr := readFontUse(raw, face.Asset)
		if ferr != nil {
			return nil, ferr
		}
		if face.Font != nil {
			if gid, ok := face.Font.NominalGlyph(' '); ok && gid <= 0xffff {
				fu.space = uint16(gid)
				fu.hasSpace = true
			}
		}
		fonts = append(fonts, fu)
	}

	drawings := make([]*svgdraw.Drawing, len(r.Images))
	for i := range r.Images {
		if r.Images[i].MediaType == "image/svg+xml" {
			d, err := readDrawing(&r.Images[i])
			if err != nil {
				return nil, err
			}
			drawings[i] = d
		}
	}

	var objs pdfObjects
	catalog := objs.reserve()
	pagesObj := objs.reserve()
	infoObj := objs.reserve()
	resourcesObj := objs.reserve()

	kids := make([]int, 0, len(r.Pages))
	places := make(map[string]string)
	var headings []outlinePlace
	type writtenPage struct {
		obj    int
		stream int
		annots string
	}
	written := make([]writtenPage, 0, len(r.Pages))
	comments := doc.CommentList()
	blank := 0
	if len(comments) > 0 {
		blank = objs.stream("/Type /XObject /Subtype /Form /BBox [0 0 0 0]", nil)
	}
	type notedInfo struct {
		page int
		obj  int
		rect string
	}
	noted := make(map[int]notedInfo)

	var form []formField
	named := make(map[string]int)
	fieldList := doc.FieldList()
	kinds := make(map[string]string, len(fieldList))
	for i := range fieldList {
		kinds[fieldList[i].Name] = fieldList[i].Kind
	}
	type markKey struct {
		width    Units
		height   Units
		hasColor bool
		color    parser.RGB
	}
	marks := make(map[markKey]int)

	hasTaggedPart := false
	for _, items := range r.Pages {
		for i := range items {
			if items[i].Kind == ItemPart && items[i].Part.Kind != PartNone {
				hasTaggedPart = true
				break
			}
		}
		if hasTaggedPart {
			break
		}
	}
	tagger := pdfTagger{
		tree:   newTagTree(doc),
		on:     hasTaggedPart,
		pages:  len(r.Pages),
		marked: make([][]int, 0, len(r.Pages)),
		notes:  make(map[int]int),
	}

	for _, items := range r.Pages {
		pageObj := objs.reserve()
		tagger.marked = append(tagger.marked, nil)
		tagger.hasLeaf = false
		tagger.leaf = 0
		tagger.hasLang = false
		tagger.lang = ""
		var annots strings.Builder
		marked := make(map[int][][4]Units)
		content := newPDFContent(r.Page.Height)
		taken := make([]bool, len(items))

		for idx := range items {
			if taken[idx] {
				continue
			}
			it := &items[idx]
			switch it.Kind {
			case ItemRect:
				tagger.enter(content, false, 0)
				content.rect(it.X, it.Y, it.Width, it.Height, it.Color)
			case ItemText:
				run := &it.Run
				if run.Size <= 0 {
					continue
				}
				tagger.notesAt(run, marked, content)
				elem, hasElem := tagger.word(run)
				tagger.enter(content, hasElem, elem)
				fu := fonts[run.Face]
				plain := fu.note(run)
				space, hasSpace := fu.spaceAfter(run, items[idx+1:])
				content.run(run, fu, plain, hasSpace, space)
			case ItemImage:
				hasFigure := false
				figure := 0
				if tagger.hasLeaf {
					if said, ok := tagger.tree.nextSaid(tagger.leaf); ok && strings.TrimSpace(said) != "" {
						top := r.Page.Height - it.Y
						bottom := r.Page.Height - it.Y - it.Height
						langEntry := ""
						if tagger.hasLang {
							langEntry = " /Lang " + pdfTextString(tagger.lang)
						}
						entries := fmt.Sprintf(
							"%s /Alt %s /A << /O /Layout /BBox [%s %s %s %s] >>",
							langEntry, pdfTextString(said),
							pdfPt(it.X), pdfPt(bottom), pdfPt(it.X+it.Width), pdfPt(top),
						)
						figure = tagger.tree.child(tagger.leaf, "Figure", entries)
						tagger.tree.hold(figure)
						tagger.span = nil
						hasFigure = true
					}
				}
				tagger.enter(content, hasFigure, figure)
				content.image([4]Units{it.X, it.Y, it.Width, it.Height}, it.Image, drawings[it.Image])
			case ItemAnchor:
				top := pdfPt(r.Page.Height - it.Y)
				if _, exists := places[it.ID]; !exists {
					places[it.ID] = fmt.Sprintf("[%d 0 R /XYZ %s %s null]", pageObj, pdfPt(it.X), top)
				}
			case ItemLink:
				action, ok := linkAction(it.Target)
				if !ok {
					continue
				}
				top := r.Page.Height - it.Y
				bottom := r.Page.Height - it.Y - it.Height
				linkObj := objs.reserve()
				body := fmt.Sprintf(
					"<< /Type /Annot /Subtype /Link /Rect [%s %s %s %s] /Border [0 0 0] %s",
					pdfPt(it.X), pdfPt(bottom), pdfPt(it.X+it.Width), pdfPt(top), action,
				)
				tagger.link([4]Units{it.X, it.Y, it.Width, it.Height}, it.Target, linkObj, body)
				fmt.Fprintf(&annots, "%d 0 R ", linkObj)
			case ItemHeading:
				top := pdfPt(r.Page.Height - it.Y)
				dest := fmt.Sprintf("[%d 0 R /XYZ %s %s null]", pageObj, pdfPt(it.X), top)
				headings = append(headings, outlinePlace{heading: it.Heading, dest: dest})
			case ItemComment:
				marked[it.Comment] = append(marked[it.Comment], [4]Units{it.X, it.Y, it.Width, it.Height})
			case ItemPart:
				tagger.leaf, tagger.hasLeaf = tagger.tree.part(it.Part)
			case ItemLang:
				tagger.hasLang = it.HasLang
				tagger.lang = it.Lang
			case ItemField:
				x, y, w, h := it.X, it.Y, it.Width, it.Height
				top := r.Page.Height - y
				bottom := r.Page.Height - y - h
				rect := fmt.Sprintf("[%s %s %s %s]", pdfPt(x), pdfPt(bottom), pdfPt(x+w), pdfPt(top))
				widgetObj := objs.reserve()
				fmt.Fprintf(&annots, "%d 0 R ", widgetObj)
				entries := fmt.Sprintf("/Type /Annot /Subtype /Widget /Rect %s /F 4 /P %d 0 R", rect, pageObj)
				if tagger.hasLeaf {
					elem := tagger.tree.child(tagger.leaf, "Form", "")
					key := tagger.hold(elem, widgetObj)
					tagger.span = nil
					entries += fmt.Sprintf(" /StructParent %d", key)
				}
				kind := "field"
				if it.HasValue {
					kind = "choice"
				}
				if known, ok := kinds[it.Name]; ok {
					kind = known
				}
				after := items[idx+1:]
				var states *markPair
				if kind == "field" {
					shown := newPDFContent(r.Page.Height)
					filled, _ := doc.FormValue(it.Name)
					for _, at := range valueWords(after, filled) {
						run := &after[at].Run
						fu := fonts[run.Face]
						plain := fu.note(run)
						shown.run(run, fu, plain, false, 0)
						taken[idx+1+at] = true
					}
					shown.text(false)
					dict := fmt.Sprintf("/Type /XObject /Subtype /Form /BBox %s /Resources %d 0 R", rect, resourcesObj)
					body := "/Tx BMC\nq\n" + shown.out.String() + "Q\nEMC"
					painted := objs.packed(dict, []byte(body))
					entries += fmt.Sprintf(" /AP << /N %d 0 R >>", painted)
				} else {
					inset := num128.MulDivRound(w, 1, 4)
					side := w - 2*inset
					square := Item{
						Kind:   ItemRect,
						X:      x + inset,
						Y:      y + inset,
						Width:  side,
						Height: side,
						Color:  it.Color,
					}
					lastRect := -1
					for k := range after {
						if after[k].Kind != ItemRect {
							break
						}
						a := &after[k]
						if a.X == square.X && a.Y == square.Y && a.Width == square.Width && a.Height == square.Height && a.Color == square.Color {
							lastRect = k
						}
					}
					if lastRect >= 0 {
						taken[idx+1+lastRect] = true
					}
					getMark := func(hasColor bool, color parser.RGB) int {
						mk := markKey{width: w, height: h, hasColor: hasColor, color: color}
						if id, ok := marks[mk]; ok {
							return id
						}
						id := writeMark(&objs, w, h, hasColor, color)
						marks[mk] = id
						return id
					}
					entries += " /MK << /CA (n) >>"
					states = &markPair{
						marked: getMark(true, it.Color),
						empty:  getMark(false, parser.RGB{}),
					}
				}
				fieldIdx, exists := named[it.Name]
				if !exists {
					typed := fmt.Sprintf("/ZaDb 0 Tf %s rg", pdfRGB(it.Color))
					if kind == "field" {
						typed = fmt.Sprintf("/Helv %s Tf %s rg", pdfPt(it.Size), pdfRGB(it.Color))
					}
					fieldIdx = len(form)
					named[it.Name] = fieldIdx
					form = append(form, formField{
						kind:  kind,
						name:  it.Name,
						typed: typed,
					})
				}
				form[fieldIdx].widgets = append(form[fieldIdx].widgets, formWidget{
					object:    widgetObj,
					entries:   entries,
					states:    states,
					hasOption: it.HasValue,
					option:    it.Value,
				})
			}
		}

		tagger.endPage(content, &objs)
		content.text(false)
		streamObj := objs.packed("", []byte(strings.TrimRight(content.out.String(), " \t\r\n")))
		commentKeys := slices.Sorted(maps.Keys(marked))
		for _, num := range commentKeys {
			if num < 0 || num >= len(comments) {
				continue
			}
			key := tagger.nextKey()
			entries := noteEntries(num, &comments[num]) + key
			noteObj, rect := writeNote(&objs, entries, marked[num], r.Page.Height, blank)
			tagger.note(num, tagger.page(), noteObj)
			fmt.Fprintf(&annots, "%d 0 R ", noteObj)
			if _, exists := noted[num]; !exists {
				noted[num] = notedInfo{page: len(written), obj: noteObj, rect: rect}
			}
		}
		written = append(written, writtenPage{obj: pageObj, stream: streamObj, annots: annots.String()})
		kids = append(kids, pageObj)
	}

	// Unanchored comments: replies attach to their target comment; others sit
	// stacked near the top-left corner of the first page.
	loose := Units(0)
	found := len(written) > 0
	for found {
		found = false
		for num := range comments {
			if _, exists := noted[num]; exists {
				continue
			}
			c := &comments[num]
			entries := noteEntries(num, c) + tagger.nextKey()
			var (
				pageIdx int
				body    string
				rect    string
			)
			if c.Re != nil {
				answered := -1
				for j := range comments {
					if comments[j].ID != nil && *comments[j].ID == *c.Re {
						answered = j
						break
					}
				}
				info, ok := noted[answered]
				if answered < 0 || !ok {
					continue
				}
				tagger.reply(num, answered)
				pageIdx = info.page
				rect = info.rect
				body = fmt.Sprintf(
					"<< /Type /Annot /Subtype /Text /Rect %s /IRT %d 0 R /AP << /N %d 0 R >>%s >>",
					rect, info.obj, blank, entries,
				)
			} else {
				top := r.Page.Height - 8000 - 22_000*loose
				loose++
				rect = fmt.Sprintf("[8 %s 28 %s]", pdfPt(top-20_000), pdfPt(top))
				body = fmt.Sprintf(
					"<< /Type /Annot /Subtype /Text /Rect %s /Name /Comment %s%s >>",
					rect, noteColor, entries,
				)
				pageIdx = 0
			}
			noteObj := objs.addString(body)
			tagger.note(num, pageIdx, noteObj)
			written[pageIdx].annots += fmt.Sprintf("%d 0 R ", noteObj)
			noted[num] = notedInfo{page: pageIdx, obj: noteObj, rect: rect}
			found = true
		}
	}

	structRoot, hasStruct := tagger.tree.write(&objs, kids, tagger.marked, tagger.held)
	for i := range written {
		wp := &written[i]
		annotStr := ""
		if wp.annots != "" {
			annotStr = fmt.Sprintf(" /Annots [%s]", strings.TrimRight(wp.annots, " "))
		}
		tagged := ""
		if hasStruct {
			tagged = fmt.Sprintf(" /StructParents %d /Tabs /S", i)
		}
		objs.setString(wp.obj, fmt.Sprintf(
			"<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s] /Resources %d 0 R /Contents %d 0 R%s%s >>",
			pagesObj, pdfPt(r.Page.Width), pdfPt(r.Page.Height), resourcesObj, wp.stream, annotStr, tagged,
		))
	}

	var fontList strings.Builder
	for i, fu := range fonts {
		if len(fu.used) > 0 {
			id := writeFont(&objs, fu, faces[i].Asset)
			fmt.Fprintf(&fontList, "/F%d %d 0 R ", i, id)
		}
	}
	var imageList strings.Builder
	for i := range r.Images {
		var id int
		if drawings[i] != nil {
			id = writeDrawing(&objs, drawings[i])
		} else {
			var err *parser.Error
			id, err = writeImage(&objs, &r.Images[i])
			if err != nil {
				return nil, err
			}
		}
		fmt.Fprintf(&imageList, "/Im%d %d 0 R ", i, id)
	}
	objs.setString(resourcesObj, fmt.Sprintf("<< /Font << %s>> /XObject << %s>> >>", fontList.String(), imageList.String()))

	kidRefs := make([]string, len(kids))
	for i, k := range kids {
		kidRefs[i] = fmt.Sprintf("%d 0 R", k)
	}
	objs.setString(pagesObj, fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(kids), strings.Join(kidRefs, " ")))

	var labels strings.Builder
	for i, label := range r.Labels {
		fmt.Fprintf(&labels, "%d << /P %s >> ", i, pdfTextString(label))
	}
	var names strings.Builder
	for _, id := range slices.Sorted(maps.Keys(places)) {
		fmt.Fprintf(&names, "%s %s ", pdfTextString(id), places[id])
	}
	langEntry := ""
	if lang, ok := doc.MetaValue("lang"); ok {
		langEntry = " /Lang " + pdfTextString(lang)
	}
	treeEntry := ""
	if hasStruct {
		treeEntry = fmt.Sprintf(" /MarkInfo << /Marked true >> /StructTreeRoot %d 0 R", structRoot)
	}
	if _, ok := doc.MetaValue("title"); ok {
		treeEntry += " /ViewerPreferences << /DisplayDocTitle true >>"
	}
	outlineEntry := ""
	if outlineRoot, ok := writeOutline(&objs, doc.HeadingList(), headings); ok {
		outlineEntry = fmt.Sprintf(" /Outlines %d 0 R", outlineRoot)
	}
	fieldRoots := writeFields(&objs, form, doc)
	formEntry := ""
	if fieldRoots != "" {
		typed := objs.addString("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
		marked := objs.addString("<< /Type /Font /Subtype /Type1 /BaseFont /ZapfDingbats >>")
		formEntry = fmt.Sprintf(
			" /AcroForm << /Fields [%s] /DR << /Font << /Helv %d 0 R /ZaDb %d 0 R >> >> /DA (/Helv 0 Tf 0 g) >>",
			strings.TrimRight(fieldRoots, " "), typed, marked,
		)
	}
	objs.setString(catalog, fmt.Sprintf(
		"<< /Type /Catalog /Pages %d 0 R /PageLabels << /Nums [%s] >> /Names << /Dests << /Names [%s] >> >>%s%s%s%s >>",
		pagesObj, labels.String(), names.String(), outlineEntry, formEntry, treeEntry, langEntry,
	))

	allMeta := func(key string) (string, bool) {
		var vals []string
		for _, e := range doc.Meta {
			if e.Key == key {
				vals = append(vals, e.Value)
			}
		}
		if len(vals) == 0 {
			return "", false
		}
		return strings.Join(vals, ", "), true
	}
	var infoEntries strings.Builder
	for _, pair := range [4][2]string{
		{"title", "Title"},
		{"author", "Author"},
		{"subject", "Subject"},
		{"keyword", "Keywords"},
	} {
		if val, ok := allMeta(pair[0]); ok {
			fmt.Fprintf(&infoEntries, "/%s %s ", pair[1], pdfTextString(val))
		}
	}
	if date, ok := doc.MetaValue("date"); ok {
		fmt.Fprintf(&infoEntries, "/CreationDate (%s) ", pdfDate(date))
	}
	objs.setString(infoObj, fmt.Sprintf("<< %s/Producer (pmd) >>", infoEntries.String()))

	return objs.finish(catalog, infoObj), nil
}
