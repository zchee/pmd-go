package layout

import (
	"encoding/binary"
	"fmt"
	"unicode/utf8"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"
	"github.com/zchee/pmd-go/internal/num128"
	"github.com/zchee/pmd-go/internal/ucd16"
	"github.com/zchee/pmd-go/parser"
)

// scaleUnits converts font design units to layout units at the given point size
// using Euclidean half-up rounding without floating point.
func scaleUnits(fontUnits, size, unitsPerEm int64) Units {
	return num128.MulDivRound(fontUnits, size, unitsPerEm)
}

// strongScript returns the Unicode script of r if it determines shaping
// behavior. Common, Inherited, and Unknown return ok=false.
func strongScript(r rune) (ucd16.Script, bool) {
	switch script := ucd16.LookupScript(r); script {
	case ucd16.ScriptCommon, ucd16.ScriptInherited, ucd16.ScriptUnknown:
		return 0, false
	default:
		return script, true
	}
}

// checkScript validates r against the scripts supported by layout version 1.
func checkScript(r rune) *parser.Error {
	script := ucd16.LookupScript(r)
	switch script {
	case ucd16.ScriptCommon,
		ucd16.ScriptInherited,
		ucd16.ScriptLatin,
		ucd16.ScriptGreek,
		ucd16.ScriptCyrillic,
		ucd16.ScriptArmenian,
		ucd16.ScriptGeorgian,
		ucd16.ScriptHan,
		ucd16.ScriptHiragana,
		ucd16.ScriptKatakana,
		ucd16.ScriptHangul:
		return nil
	case ucd16.ScriptHebrew:
		return parser.NewError(0, "not-implemented", "right-to-left text is not implemented yet")
	default:
		return parser.NewError(
			0,
			"unsupported-script",
			fmt.Sprintf("`%c` (U+%04X) is %s, which layout version 1 does not support", r, uint32(r), script.FullName()),
		)
	}
}

type shapedGlyph struct {
	id uint32
	x  int64
	y  int64
}

type glyphStart struct {
	cluster uint32
	pen     int64
}

// shaped holds one shaped string in font design units.
type shaped struct {
	glyphs  []shapedGlyph
	starts  []glyphStart
	advance int64
}

// xAt returns how far along the shaped string the text at UTF-8 byte offset
// starts. An offset inside a ligature or multi-character cluster returns the
// start of the next cluster, or advance if none follows.
func (s *shaped) xAt(offset int) int64 {
	for _, st := range s.starts {
		if int(st.cluster) >= offset {
			return st.pen
		}
	}
	return s.advance
}

// placed scales the shaped glyphs to size in layout units relative to the
// start of the string.
func (s *shaped) placed(size, unitsPerEm int64) []Glyph {
	out := make([]Glyph, len(s.glyphs))
	for i, g := range s.glyphs {
		out[i] = Glyph{
			ID:      g.id,
			X:       scaleUnits(g.x, size, unitsPerEm),
			Y:       scaleUnits(g.y, size, unitsPerEm),
			Cluster: s.starts[i].cluster,
		}
	}
	return out
}

const inlineFeatureLimit = 4

type shapeKey struct {
	face     int
	nfeat    uint8
	inline   [inlineFeatureLimit]parser.Feature
	features string
}

// shaper shapes strings with HarfBuzz and caches results per face, feature
// list, and text.
type shaper struct {
	cache   map[shapeKey]map[string]*shaped
	buf     *harfbuzz.Buffer
	hbFonts map[*font.Font]*harfbuzz.Font
}

func newShaper() *shaper {
	return &shaper{
		cache:   make(map[shapeKey]map[string]*shaped),
		buf:     harfbuzz.NewBuffer(),
		hbFonts: make(map[*font.Font]*harfbuzz.Font),
	}
}

func (s *shaper) ensureInit() {
	if s.cache == nil {
		s.cache = make(map[shapeKey]map[string]*shaped)
	}
	if s.buf == nil {
		s.buf = harfbuzz.NewBuffer()
	}
	if s.hbFonts == nil {
		s.hbFonts = make(map[*font.Font]*harfbuzz.Font)
	}
}

func (s *shaper) fontFor(f *font.Font) *harfbuzz.Font {
	if hbFont, ok := s.hbFonts[f]; ok {
		return hbFont
	}
	hbFont := harfbuzz.NewFont(font.NewFace(f))
	s.hbFonts[f] = hbFont
	return hbFont
}

func makeShapeKey(face int, features []parser.Feature) shapeKey {
	if len(features) <= inlineFeatureLimit {
		k := shapeKey{
			face:  face,
			nfeat: uint8(len(features)),
		}
		copy(k.inline[:], features)
		return k
	}
	buf := make([]byte, len(features)*8)
	for i, f := range features {
		off := i * 8
		copy(buf[off:off+4], f.Tag[:])
		binary.LittleEndian.PutUint32(buf[off+4:off+8], f.Value)
	}
	return shapeKey{
		face:     face,
		nfeat:    0xff,
		features: string(buf),
	}
}

func firstStrongScript(text string) (ucd16.Script, bool) {
	for _, r := range text {
		if script, ok := strongScript(r); ok {
			return script, true
		}
	}
	return 0, false
}

// word shapes a text run recorded by a layout section and returns its placed
// glyphs.
func (s *shaper) word(fonts *Fonts, run TextRun) ([]Glyph, *parser.Error) {
	for _, r := range run.Text {
		if err := checkScript(r); err != nil {
			return nil, err
		}
	}
	sh, err := s.shape(fonts, run.Face, run.Features, run.Text)
	if err != nil {
		return nil, err
	}
	return sh.placed(run.Size, fonts.Faces[run.Face].UnitsPerEm), nil
}

func (s *shaper) shape(fonts *Fonts, face int, features []parser.Feature, text string) (*shaped, *parser.Error) {
	s.ensureInit()
	if fonts == nil || face < 0 || face >= len(fonts.Faces) {
		return nil, parser.NewError(0, "bad-font", fmt.Sprintf("font face index %d is out of range", face))
	}

	key := makeShapeKey(face, features)
	if byText, ok := s.cache[key]; ok {
		if cached, ok := byText[text]; ok {
			return cached, nil
		}
	}

	var hbFeatures []harfbuzz.Feature
	if len(features) > 0 {
		hbFeatures = make([]harfbuzz.Feature, len(features))
		for i, feat := range features {
			hbFeatures[i] = harfbuzz.Feature{
				Tag:   ot.NewTag(feat.Tag[0], feat.Tag[1], feat.Tag[2], feat.Tag[3]),
				Value: feat.Value,
				Start: harfbuzz.FeatureGlobalStart,
				End:   harfbuzz.FeatureGlobalEnd,
			}
		}
	}

	buf := s.buf
	buf.Clear()
	for offset := 0; offset < len(text); {
		r, size := utf8.DecodeRuneInString(text[offset:])
		buf.AddRune(r, offset)
		offset += size
	}
	buf.Props.Direction = harfbuzz.LeftToRight
	buf.Props.Language = ""
	if script, ok := firstStrongScript(text); ok {
		tag := script.ShortTag()
		buf.Props.Script = language.Script(binary.BigEndian.Uint32(tag[:]))
	} else {
		buf.Props.Script = language.Unknown
	}

	hbFont := s.fontFor(fonts.Faces[face].Font)
	buf.Shape(hbFont, hbFeatures)

	var pen int64
	glyphs := make([]shapedGlyph, len(buf.Info))
	starts := make([]glyphStart, len(buf.Info))
	for i := range buf.Info {
		info := &buf.Info[i]
		pos := &buf.Pos[i]
		glyphs[i] = shapedGlyph{
			id: uint32(info.Glyph),
			x:  pen + int64(pos.XOffset),
			y:  int64(pos.YOffset),
		}
		starts[i] = glyphStart{
			cluster: uint32(info.Cluster),
			pen:     pen,
		}
		pen += int64(pos.XAdvance)
	}

	sh := &shaped{
		glyphs:  glyphs,
		starts:  starts,
		advance: pen,
	}
	byText := s.cache[key]
	if byText == nil {
		byText = make(map[string]*shaped)
		s.cache[key] = byText
	}
	byText[text] = sh
	return sh, nil
}
