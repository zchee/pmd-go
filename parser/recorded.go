package parser

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/zchee/pmd-go/internal/mdlex"
)

func writeRecordWord(out *strings.Builder, word string) {
	for i := range len(word) {
		switch word[i] {
		case ' ':
			out.WriteString(`\s`)
		case '\\':
			out.WriteString(`\\`)
		default:
			out.WriteByte(word[i])
		}
	}
}

func readRecordWord(word string) (string, bool) {
	if len(word) == 0 {
		return "", false
	}
	for _, r := range word {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	if !strings.ContainsRune(word, '\\') {
		return word, true
	}
	var out strings.Builder
	out.Grow(len(word))
	for i := 0; i < len(word); i++ {
		if word[i] == '\\' {
			if i+1 >= len(word) {
				return "", false
			}
			i++
			switch word[i] {
			case 's':
				out.WriteByte(' ')
			case '\\':
				out.WriteByte('\\')
			default:
				return "", false
			}
		} else {
			out.WriteByte(word[i])
		}
	}
	return out.String(), true
}

func parseRecordNumber(word string) (int64, bool) {
	digits, _ := strings.CutPrefix(word, "-")
	if len(digits) == 0 || len(digits) > 15 {
		return 0, false
	}
	for i := range len(digits) {
		if !mdlex.IsASCIIDigit(digits[i]) {
			return 0, false
		}
	}
	if (digits != "0" && digits[0] == '0') || word == "-0" {
		return 0, false
	}
	v, err := strconv.ParseInt(word, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseRecordCount(word string) (int, bool) {
	v, ok := parseRecordNumber(word)
	if !ok || v < 0 || v > math.MaxInt {
		return 0, false
	}
	return int(v), true
}

func parseRecordColor(word string) (RGB, bool) {
	if len(word) != 6 {
		return RGB{}, false
	}
	for i := range 6 {
		b := word[i]
		if !mdlex.IsASCIIDigit(b) && (b < 'a' || b > 'f') {
			return RGB{}, false
		}
	}
	r, err1 := strconv.ParseUint(word[0:2], 16, 8)
	g, err2 := strconv.ParseUint(word[2:4], 16, 8)
	b, err3 := strconv.ParseUint(word[4:6], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return RGB{}, false
	}
	return RGB{uint8(r), uint8(g), uint8(b)}, true
}

func parseRecordFeature(word string) (Feature, bool) {
	rawTag, rawVal, ok := strings.CutLast(word, "=")
	if !ok {
		return Feature{}, false
	}
	tagStr, ok := readRecordWord(rawTag)
	if !ok || len(tagStr) != 4 {
		return Feature{}, false
	}
	var tag [4]byte
	for i := range 4 {
		if tagStr[i] < 0x20 || tagStr[i] >= 0x7f {
			return Feature{}, false
		}
		tag[i] = tagStr[i]
	}
	val, ok := parseRecordNumber(rawVal)
	if !ok || val < 0 || val > math.MaxUint32 {
		return Feature{}, false
	}
	return Feature{Tag: tag, Value: uint32(val)}, true
}

func writeRecordColor(out *strings.Builder, c RGB) {
	fmt.Fprintf(out, "%02x%02x%02x", c[0], c[1], c[2])
}

// ParseRecorded parses a %PMD:layout section (LAYOUT.md §10).
func ParseRecorded(raw *Raw) (*Recorded, error) {
	if raw == nil {
		return nil, NewError(1, "bad-layout", "missing layout section")
	}
	if err := checkUTF8(raw.Text); err != nil {
		if pe, ok := errors.AsType[*Error](err); ok && raw.Line > 0 {
			pe.Line += raw.Line
		}
		return nil, err
	}
	rec := &Recorded{}
	hasFont := false
	lines := strings.Split(raw.Text, "\n")
	for index, text := range lines {
		line := raw.Line + 1 + index
		bad := func(msg string) error {
			return NewError(line, "bad-layout", fmt.Sprintf("%s: `%s`", msg, text))
		}
		parts := strings.Split(text, " ")
		name := parts[0]
		rest := parts[1:]
		if index == 0 {
			if name != "version" || len(rest) != 1 {
				return nil, bad("the layout section starts with `version <n>`")
			}
			ver, ok := parseRecordCount(rest[0])
			if !ok || uint64(ver) > math.MaxUint32 {
				return nil, bad("the layout section starts with `version <n>`")
			}
			rec.Version = uint32(ver)
			if rec.Version != LayoutVersion {
				return nil, NewError(line, "unsupported-layout", fmt.Sprintf("layout version %d is not supported", rec.Version))
			}
			continue
		}
		if name == "face" {
			if len(rest) != 1 || len(rec.Pages) > 0 {
				return nil, bad("expected `face <asset>` before the pages")
			}
			asset, ok := readRecordWord(rest[0])
			if !ok {
				return nil, bad("expected `face <asset>` before the pages")
			}
			rec.Faces = append(rec.Faces, asset)
			continue
		}
		if name == "page" {
			if len(rest) != 3 {
				return nil, bad("expected `page <width> <height> <label>`")
			}
			w, ok1 := parseRecordNumber(rest[0])
			h, ok2 := parseRecordNumber(rest[1])
			label, ok3 := readRecordWord(rest[2])
			if !ok1 || !ok2 || !ok3 || w <= 0 || h <= 0 {
				return nil, bad("expected `page <width> <height> <label>`")
			}
			if len(rec.Pages) > 0 && (w != rec.Pages[0].Width || h != rec.Pages[0].Height) {
				return nil, bad("all pages must have the same size")
			}
			rec.Pages = append(rec.Pages, RecordedPage{
				Line:   line,
				Width:  w,
				Height: h,
				Label:  label,
			})
			hasFont = false
			continue
		}
		if len(rec.Pages) == 0 {
			return nil, bad("expected a `face` or a `page` record")
		}
		page := &rec.Pages[len(rec.Pages)-1]
		boxed := func(args []string) (x, y, w, h int64, ok bool) {
			if len(args) < 4 {
				return 0, 0, 0, 0, false
			}
			x, ok1 := parseRecordNumber(args[0])
			y, ok2 := parseRecordNumber(args[1])
			w, ok3 := parseRecordNumber(args[2])
			h, ok4 := parseRecordNumber(args[3])
			if !ok1 || !ok2 || !ok3 || !ok4 || w < 0 || h < 0 {
				return 0, 0, 0, 0, false
			}
			return x, y, w, h, true
		}

		var r Record
		switch name {
		case "rect":
			x, y, w, h, ok1 := boxed(rest)
			if !ok1 || len(rest) != 5 {
				return nil, bad("expected `rect <x> <y> <width> <height> <colour>`")
			}
			c, ok2 := parseRecordColor(rest[4])
			if !ok2 {
				return nil, bad("expected `rect <x> <y> <width> <height> <colour>`")
			}
			r = Record{Kind: RecordRect, X: x, Y: y, Width: w, Height: h, Color: c}
		case "font":
			hasFont = true
			if len(rest) < 3 {
				return nil, bad("expected `font <face> <size> <colour>` and features as `tag=value`")
			}
			face, ok1 := parseRecordCount(rest[0])
			size, ok2 := parseRecordNumber(rest[1])
			c, ok3 := parseRecordColor(rest[2])
			if !ok1 || !ok2 || !ok3 || face >= len(rec.Faces) || size <= 0 {
				return nil, bad("expected `font <face> <size> <colour>` and features as `tag=value`")
			}
			var features []Feature
			for _, w := range rest[3:] {
				feat, ok := parseRecordFeature(w)
				if !ok {
					return nil, bad("expected `font <face> <size> <colour>` and features as `tag=value`")
				}
				features = append(features, feat)
			}
			r = Record{Kind: RecordFont, Face: face, Size: size, Color: c, Features: features}
		case "text":
			if !hasFont || len(rest) < 3 || len(rest[1:])%2 != 0 {
				return nil, bad("expected `text <baseline>` and pairs of `<x> <word>`, after a `font`")
			}
			baseline, ok := parseRecordNumber(rest[0])
			if !ok {
				return nil, bad("expected `text <baseline>` and pairs of `<x> <word>`, after a `font`")
			}
			words := make([]WordPos, 0, len(rest[1:])/2)
			for i := 1; i < len(rest); i += 2 {
				x, ok1 := parseRecordNumber(rest[i])
				word, ok2 := readRecordWord(rest[i+1])
				if !ok1 || !ok2 {
					return nil, bad("expected `text <baseline>` and pairs of `<x> <word>`, after a `font`")
				}
				words = append(words, WordPos{X: x, Text: word})
			}
			r = Record{Kind: RecordText, Baseline: baseline, Words: words}
		case "image":
			x, y, w, h, ok1 := boxed(rest)
			if !ok1 || len(rest) != 5 {
				return nil, bad("expected `image <x> <y> <width> <height> <asset>`")
			}
			asset, ok2 := readRecordWord(rest[4])
			if !ok2 {
				return nil, bad("expected `image <x> <y> <width> <height> <asset>`")
			}
			r = Record{Kind: RecordImage, X: x, Y: y, Width: w, Height: h, Asset: asset}
		case "anchor":
			if len(rest) != 3 {
				return nil, bad("expected `anchor <x> <y> <id>`")
			}
			x, ok1 := parseRecordNumber(rest[0])
			y, ok2 := parseRecordNumber(rest[1])
			id, ok3 := readRecordWord(rest[2])
			if !ok1 || !ok2 || !ok3 {
				return nil, bad("expected `anchor <x> <y> <id>`")
			}
			r = Record{Kind: RecordAnchor, X: x, Y: y, ID: id}
		case "comment":
			x, y, w, h, ok1 := boxed(rest)
			if !ok1 || len(rest) != 5 {
				return nil, bad("expected `comment <x> <y> <width> <height> <number>`")
			}
			idx, ok2 := parseRecordCount(rest[4])
			if !ok2 {
				return nil, bad("expected `comment <x> <y> <width> <height> <number>`")
			}
			r = Record{Kind: RecordComment, X: x, Y: y, Width: w, Height: h, Index: idx}
		case "field":
			x, y, w, h, ok1 := boxed(rest)
			if !ok1 || !hasFont || (len(rest) != 5 && len(rest) != 6) {
				return nil, bad("expected `field <x> <y> <width> <height> <name> [<value>]`, after a `font`")
			}
			fieldName, ok2 := readRecordWord(rest[4])
			if !ok2 {
				return nil, bad("expected `field <x> <y> <width> <height> <name> [<value>]`, after a `font`")
			}
			var hasVal bool
			var val string
			if len(rest) == 6 {
				var ok3 bool
				val, ok3 = readRecordWord(rest[5])
				if !ok3 {
					return nil, bad("expected `field <x> <y> <width> <height> <name> [<value>]`, after a `font`")
				}
				hasVal = true
			}
			r = Record{Kind: RecordField, X: x, Y: y, Width: w, Height: h, Name: fieldName, HasValue: hasVal, Value: val}
		case "heading":
			if len(rest) != 3 {
				return nil, bad("expected `heading <x> <y> <number>`")
			}
			x, ok1 := parseRecordNumber(rest[0])
			y, ok2 := parseRecordNumber(rest[1])
			idx, ok3 := parseRecordCount(rest[2])
			if !ok1 || !ok2 || !ok3 {
				return nil, bad("expected `heading <x> <y> <number>`")
			}
			r = Record{Kind: RecordHeading, X: x, Y: y, Index: idx}
		case "block":
			if len(rest) < 1 || len(rest) > 2 {
				return nil, bad("expected `block <line>`, `block <line> <cell>` or `block 0`")
			}
			ln, ok1 := parseRecordCount(rest[0])
			if !ok1 {
				return nil, bad("expected `block <line>`, `block <line> <cell>` or `block 0`")
			}
			var hasCell bool
			var cell int
			if len(rest) == 2 {
				if ln == 0 {
					return nil, bad("expected `block <line>`, `block <line> <cell>` or `block 0`")
				}
				var ok2 bool
				cell, ok2 = parseRecordCount(rest[1])
				if !ok2 {
					return nil, bad("expected `block <line>`, `block <line> <cell>` or `block 0`")
				}
				hasCell = true
			}
			r = Record{Kind: RecordBlock, Line: ln, HasCell: hasCell, Cell: cell}
		case "marker":
			if len(rest) != 1 {
				return nil, bad("expected `marker <line>`")
			}
			ln, ok := parseRecordCount(rest[0])
			if !ok || ln == 0 {
				return nil, bad("expected `marker <line>`")
			}
			r = Record{Kind: RecordMarker, Line: ln}
		case "lang":
			switch len(rest) {
			case 0:
				r = Record{Kind: RecordLang}
			case 1:
				if !IsLanguageTag(rest[0]) {
					return nil, bad("expected `lang` or `lang <language tag>`")
				}
				r = Record{Kind: RecordLang, HasTag: true, Tag: rest[0]}
			default:
				return nil, bad("expected `lang` or `lang <language tag>`")
			}
		case "link":
			x, y, w, h, ok1 := boxed(rest)
			if !ok1 || len(rest) != 5 {
				return nil, bad("expected `link <x> <y> <width> <height> <target>`")
			}
			target, ok2 := readRecordWord(rest[4])
			if !ok2 {
				return nil, bad("expected `link <x> <y> <width> <height> <target>`")
			}
			r = Record{Kind: RecordLink, X: x, Y: y, Width: w, Height: h, Target: target}
		default:
			return nil, bad("this is not a record of the layout section")
		}
		page.Records = append(page.Records, r)
	}
	if len(rec.Pages) == 0 {
		return nil, NewError(raw.Line, "bad-layout", "the layout section has no page")
	}
	return rec, nil
}

// String serializes the recorded layout without its marker line or a trailing newline.
func (rec *Recorded) String() string {
	var out strings.Builder
	fmt.Fprintf(&out, "version %d", rec.Version)
	for _, face := range rec.Faces {
		out.WriteString("\nface ")
		writeRecordWord(&out, face)
	}
	for _, page := range rec.Pages {
		fmt.Fprintf(&out, "\npage %d %d ", page.Width, page.Height)
		writeRecordWord(&out, page.Label)
		for _, r := range page.Records {
			out.WriteByte('\n')
			switch r.Kind {
			case RecordRect:
				fmt.Fprintf(&out, "rect %d %d %d %d ", r.X, r.Y, r.Width, r.Height)
				writeRecordColor(&out, r.Color)
			case RecordFont:
				fmt.Fprintf(&out, "font %d %d ", r.Face, r.Size)
				writeRecordColor(&out, r.Color)
				for _, feat := range r.Features {
					out.WriteByte(' ')
					writeRecordWord(&out, string(feat.Tag[:]))
					fmt.Fprintf(&out, "=%d", feat.Value)
				}
			case RecordText:
				fmt.Fprintf(&out, "text %d", r.Baseline)
				for _, wp := range r.Words {
					fmt.Fprintf(&out, " %d ", wp.X)
					writeRecordWord(&out, wp.Text)
				}
			case RecordImage:
				fmt.Fprintf(&out, "image %d %d %d %d ", r.X, r.Y, r.Width, r.Height)
				writeRecordWord(&out, r.Asset)
			case RecordAnchor:
				fmt.Fprintf(&out, "anchor %d %d ", r.X, r.Y)
				writeRecordWord(&out, r.ID)
			case RecordComment:
				fmt.Fprintf(&out, "comment %d %d %d %d %d", r.X, r.Y, r.Width, r.Height, r.Index)
			case RecordField:
				fmt.Fprintf(&out, "field %d %d %d %d ", r.X, r.Y, r.Width, r.Height)
				writeRecordWord(&out, r.Name)
				if r.HasValue {
					out.WriteByte(' ')
					writeRecordWord(&out, r.Value)
				}
			case RecordHeading:
				fmt.Fprintf(&out, "heading %d %d %d", r.X, r.Y, r.Index)
			case RecordBlock:
				if r.HasCell {
					fmt.Fprintf(&out, "block %d %d", r.Line, r.Cell)
				} else {
					fmt.Fprintf(&out, "block %d", r.Line)
				}
			case RecordMarker:
				fmt.Fprintf(&out, "marker %d", r.Line)
			case RecordLang:
				if r.HasTag {
					fmt.Fprintf(&out, "lang %s", r.Tag)
				} else {
					out.WriteString("lang")
				}
			case RecordLink:
				fmt.Fprintf(&out, "link %d %d %d %d ", r.X, r.Y, r.Width, r.Height)
				writeRecordWord(&out, r.Target)
			}
		}
	}
	return out.String()
}
