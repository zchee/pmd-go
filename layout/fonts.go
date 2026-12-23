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
	tagHhea = opentype.MustNewTag("hhea")
	tagPost = opentype.MustNewTag("post")
	tagOS2  = opentype.MustNewTag("OS/2")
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
	if len(raw) >= 4 && string(raw[:4]) == "ttcf" {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	loader, err := opentype.NewLoader(bytes.NewReader(raw))
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	f, err := font.NewFont(loader)
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` is not a font this version can read", asset.ID))
	}
	if loader.HasTable(tagFvar) {
		rawFvar, err := loader.RawTable(tagFvar)
		if err == nil {
			if fvar, _, err := tables.ParseFvar(rawFvar); err == nil && len(fvar.Axis) > 0 {
				return Face{}, bad(fmt.Sprintf("asset `%s` is a variable font; embed one fixed style", asset.ID))
			}
		}
	}
	rawHhea, err := loader.RawTable(tagHhea)
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` has no `hhea` table", asset.ID))
	}
	hhea, _, err := tables.ParseHhea(rawHhea)
	if err != nil {
		return Face{}, bad(fmt.Sprintf("asset `%s` has no `hhea` table", asset.ID))
	}

	var underlinePos, underlineThick int64
	if rawPost, err := loader.RawTable(tagPost); err == nil {
		if post, _, err := tables.ParsePost(rawPost); err == nil {
			underlinePos = int64(post.UnderlinePosition)
			underlineThick = int64(post.UnderlineThickness)
		}
	}

	var strikePos, strikeThick int64
	if rawOS2, err := loader.RawTable(tagOS2); err == nil {
		if os2, _, err := tables.ParseOs2(rawOS2); err == nil {
			strikePos = int64(os2.YStrikeoutPosition)
			strikeThick = int64(os2.YStrikeoutSize)
		}
	}

	return Face{
		Asset:          id,
		Weight:         400,
		Italic:         false,
		Font:           f,
		RawBytes:       raw,
		UnitsPerEm:     int64(f.Upem()),
		Ascent:         int64(hhea.Ascender),
		Descent:        -int64(hhea.Descender),
		UnderlinePos:   underlinePos,
		UnderlineThick: underlineThick,
		StrikePos:      strikePos,
		StrikeThick:    strikeThick,
	}, nil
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
