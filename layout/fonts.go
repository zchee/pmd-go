package layout

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	"github.com/zchee/pmd-go/parser"
)

var (
	tagFvar = opentype.MustNewTag("fvar")
	tagGvar = opentype.MustNewTag("gvar")
	tagCFF2 = opentype.MustNewTag("CFF2")
	tagCOLR = opentype.MustNewTag("COLR")
	tagCPAL = opentype.MustNewTag("CPAL")
	tagCBDT = opentype.MustNewTag("CBDT")
	tagCBLC = opentype.MustNewTag("CBLC")
	tagSbix = opentype.MustNewTag("sbix")
	tagSVG  = opentype.MustNewTag("SVG ")
	tagGlyf = opentype.MustNewTag("glyf")
	tagCFF  = opentype.MustNewTag("CFF ")
	tagHhea = opentype.MustNewTag("hhea")

	variableTables    = [...]opentype.Tag{tagFvar, tagGvar, tagCFF2}
	colorBitmapTables = [...]opentype.Tag{tagCOLR, tagCPAL, tagCBDT, tagCBLC, tagSbix, tagSVG}
)

// Face is one embedded font face with the metrics layout needs in font units.
type Face struct {
	Asset          string
	Family         string
	Weight         uint16
	Italic         bool
	Font           *font.Font
	RawBytes       []byte
	UnitsPerEm     int64
	Ascent         int64
	Descent        int64
	UnderlinePos   int64
	UnderlineThick int64
	StrikePos      int64
	StrikeThick    int64
}

// Fonts holds the faces embedded by a document in declaration order.
type Fonts struct {
	Faces []Face
}

// LoadFontsFromAssets loads font faces named by asset IDs. line is the 1-based
// line number of the first asset ID in the document.
func LoadFontsFromAssets(doc *parser.Document, assets []string, line int) (*Fonts, error) {
	faces := make([]Face, 0, len(assets))
	for i, id := range assets {
		face, err := loadFace(doc, id, line+i)
		if err != nil {
			return nil, err
		}
		faces = append(faces, face)
	}
	return &Fonts{Faces: faces}, nil
}

// loadFace reads and validates the font face held by asset id. line is where
// the document references the asset.
func loadFace(doc *parser.Document, id string, line int) (Face, error) {
	bad := func(msg string) *parser.Error {
		return parser.NewError(line, "bad-font", msg)
	}
	asset, ok := doc.AssetByID(id)
	if !ok {
		return Face{}, parser.NewError(line, "unknown-asset", fmt.Sprintf("no asset has the id `%s`", id))
	}
	if asset.MediaType != "font/ttf" && asset.MediaType != "font/otf" {
		return Face{}, bad(fmt.Sprintf("asset `%s` is `%s`, not `font/ttf` or `font/otf`", asset.ID, asset.MediaType))
	}
	raw, err := asset.Bytes()
	if err != nil {
		return Face{}, err
	}
	if len(raw) < 12 {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	switch string(raw[:4]) {
	case "\x00\x01\x00\x00", "true", "OTTO":
	default:
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	loader, err := opentype.NewLoader(bytes.NewReader(raw))
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	for _, tag := range variableTables {
		if loader.HasTable(tag) {
			return Face{}, bad(fmt.Sprintf("asset `%s` is a variable font; embed one fixed style", asset.ID))
		}
	}
	for _, tag := range colorBitmapTables {
		if loader.HasTable(tag) {
			return Face{}, bad(fmt.Sprintf("asset `%s` is a colour or bitmap font, which this version does not support", asset.ID))
		}
	}
	if !loader.HasTable(tagGlyf) && !loader.HasTable(tagCFF) {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	rawHhea, err := loader.RawTable(tagHhea)
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` has no `hhea` table", asset.ID))
	}
	hhea, _, err := tables.ParseHhea(rawHhea)
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` has no `hhea` table", asset.ID))
	}
	f, err := font.NewFont(loader)
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	ff := font.NewFace(f)

	return Face{
		Asset:          id,
		Weight:         400,
		Italic:         false,
		Font:           f,
		RawBytes:       raw,
		UnitsPerEm:     int64(f.Upem()),
		Ascent:         int64(hhea.Ascender),
		Descent:        -int64(hhea.Descender),
		UnderlinePos:   int64(ff.LineMetric(font.UnderlinePosition)),
		UnderlineThick: int64(ff.LineMetric(font.UnderlineThickness)),
		StrikePos:      int64(ff.LineMetric(font.StrikethroughPosition)),
		StrikeThick:    int64(ff.LineMetric(font.StrikethroughThickness)),
	}, nil
}

// Primary returns the index of the first embedded face matching family,
// weight, and italic without allocating.
func (f *Fonts) Primary(family []string, weight uint16, italic bool) (int, bool) {
	for _, name := range family {
		for i := range f.Faces {
			face := &f.Faces[i]
			if face.Family == name && face.Weight == weight && face.Italic == italic {
				return i, true
			}
		}
	}
	return -1, false
}

// Candidates returns the indices of faces matching family, weight, and italic
// exactly, one per listed family, in order of preference.
func (f *Fonts) Candidates(family []string, weight uint16, italic bool) []int {
	var out []int
	for _, name := range family {
		for i := range f.Faces {
			face := &f.Faces[i]
			if face.Family == name && face.Weight == weight && face.Italic == italic {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// ForChar returns the index of the first candidate face containing a glyph for ch.
func (f *Fonts) ForChar(candidates []int, family []string, weight uint16, italic bool, ch rune) (int, *parser.Error) {
	if len(candidates) == 0 {
		slant := ""
		if italic {
			slant = " italic"
		}
		families := "no `font-family` is set"
		if len(family) > 0 {
			families = "`font-family` is " + strings.Join(family, ", ")
		}
		return -1, parser.NewError(
			0,
			"no-font",
			fmt.Sprintf("no embedded face at weight %d%s: %s", weight, slant, families),
		)
	}
	for _, idx := range candidates {
		if _, ok := f.Faces[idx].Font.NominalGlyph(ch); ok {
			return idx, nil
		}
	}
	return -1, parser.NewError(
		0,
		"missing-glyph",
		fmt.Sprintf("no embedded font has a glyph for `%c` (U+%04X)", ch, ch),
	)
}
