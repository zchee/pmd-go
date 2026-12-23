package layout

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/internal/flatepng"
	"github.com/zchee/pmd-go/internal/sfnt"
	"github.com/zchee/pmd-go/internal/svgdraw"
	"github.com/zchee/pmd-go/parser"
)

// pdfPack caps how many non-stream objects share one compressed ObjStm so a
// reader looking up a single object does not decompress the entire file.
const pdfPack = 200

func pdfNotImplemented(what string) *parser.Error {
	return parser.NewError(0, "not-implemented", "PDF export: "+what)
}

// divRound computes Euclidean (2*num + den) / (2*den), matching pmd-style's
// div_round for both positive and negative numerators.
func divRound(num, den int64) int64 {
	const safeLimit = 1 << 61
	if den > 0 && num > -safeLimit && num < safeLimit && den < safeLimit {
		x := 2*num + den
		y := 2 * den
		q := x / y
		if x%y < 0 {
			q--
		}
		return q
	}
	return divRoundBig(big.NewInt(num), big.NewInt(den))
}

func mulDivRound(a, b, den int64) int64 {
	const safeMul = 1 << 30
	if a > -safeMul && a < safeMul && b > -safeMul && b < safeMul {
		return divRound(a*b, den)
	}
	num := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	return divRoundBig(num, big.NewInt(den))
}

func divRoundBig(num, den *big.Int) int64 {
	x := new(big.Int).Lsh(num, 1)
	x.Add(x, den)
	y := new(big.Int).Lsh(den, 1)
	var q, r big.Int
	q.QuoRem(x, y, &r)
	if r.Sign() < 0 {
		if y.Sign() > 0 {
			q.Sub(&q, big.NewInt(1))
		} else {
			q.Add(&q, big.NewInt(1))
		}
	}
	return q.Int64()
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
		return thousandths(mulDivRound(int64(v), 1000, 255))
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
	out = fmt.Appendf(out, "\nendobj\nstartxref\n%d\n%%EOF\n", start)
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
				if err != nil || length < 0 {
					return 0, nil, false
				}
				end = bodyStart + dictRel + len(" >>\nstream\n") + length + len("\nendstream")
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
		inflated, err := flatepng.DecompressZlib(body[dataStart:dataEnd])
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
	if size != last+1 || len(table) != size*stride {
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

	type cachedPack struct {
		count int
		first int
		data  []byte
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
				if err1 != nil || err2 != nil || off < 0 || off > len(packData) {
					return nil, false
				}
				p = cachedPack{count: n, first: off, data: packData}
				packs[at] = p
			}
			if within < 0 || within >= p.count {
				return nil, false
			}
			tokens := strings.Split(string(p.data[:p.first]), " ")
			if 2*within+1 >= len(tokens) {
				return nil, false
			}
			var err error
			found, err = strconv.Atoi(tokens[2*within])
			if err != nil {
				return nil, false
			}
			from, err := strconv.Atoi(tokens[2*within+1])
			if err != nil || from < 0 {
				return nil, false
			}
			to := len(p.data) - p.first
			if within+1 < p.count {
				if 2*within+3 >= len(tokens) {
					return nil, false
				}
				to, err = strconv.Atoi(tokens[2*within+3])
				if err != nil || to < from {
					return nil, false
				}
			}
			if p.first+from > len(p.data) || p.first+to > len(p.data) || from > to {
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
	return mulDivRound(int64(adv), 1_000_000, f.unitsPerEm)
}

// note records every glyph in run and its source text slice. It returns false
// when the mapping is not one-to-one (e.g., combining marks or reused glyphs),
// requiring /ActualText on the content stream span.
func (f *fontUse) note(run *TextRun) bool {
	plain := true
	for i, g := range run.Glyphs {
		id := uint16(g.ID)
		f.used[id] = struct{}{}
		from := int(g.Cluster)
		to := len(run.Text)
		if i+1 < len(run.Glyphs) {
			to = int(run.Glyphs[i+1].Cluster)
		}
		if from < 0 || to < from || to > len(run.Text) || from == to {
			plain = false
			continue
		}
		text := run.Text[from:to]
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
	end := run.X + last.X + mulDivRound(f.width(uint16(last.ID)), run.Size, 1_000_000)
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
		tenths := divRound(pen-wanted, size*100)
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
		return mulDivRound(v, 1000, font.unitsPerEm)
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
	stemV := parsed.StemV()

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
			"/CapHeight %d /StemV %d /%s %d 0 R >>",
		name, flags, bbox[0], bbox[1], bbox[2], bbox[3],
		angle, ascent, descent, capHeight, stemV, fileKey, fileID,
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
		dict := fmt.Sprintf(
			"/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode",
			width, height, space,
		)
		return objs.stream(dict, img.Bytes), nil
	case "image/png":
		png, err := flatepng.UnpackPNG(img.Bytes)
		if err != nil {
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
