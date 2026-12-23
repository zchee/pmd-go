package layout

import (
	"cmp"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/zchee/pmd-go/parser"
)

type outlineKey struct {
	face int
	id   uint32
}

// PageSVG draws page index (0-based) as a standalone SVG document. Glyphs are
// embedded as vector outlines so the output needs no external fonts.
func (r *Result) PageSVG(index int) string {
	items := r.Pages[index]
	width, height := pt(r.Page.Width), pt(r.Page.Height)

	// Extract each distinct glyph outline once in font design units.
	outlines := make(map[outlineKey]string)
	var keys []outlineKey
	var faces []*font.Face
	if r.fonts != nil {
		faces = make([]*font.Face, len(r.fonts.Faces))
	}
	for i := range items {
		if items[i].Kind != ItemText {
			continue
		}
		run := &items[i].Run
		if r.fonts == nil || run.Face < 0 || run.Face >= len(r.fonts.Faces) || r.fonts.Faces[run.Face].UnitsPerEm == 0 {
			continue
		}
		if faces[run.Face] == nil {
			faces[run.Face] = font.NewFace(r.fonts.Faces[run.Face].font)
		}
		ff := faces[run.Face]
		for _, g := range run.Glyphs {
			k := outlineKey{face: run.Face, id: g.ID}
			if _, ok := outlines[k]; ok {
				continue
			}
			outlines[k] = formatOutline(ff, g.ID)
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b outlineKey) int {
		if c := cmp.Compare(a.face, b.face); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})

	var out strings.Builder
	fmt.Fprintf(&out,
		"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %s %s\" width=\"%spt\" height=\"%spt\">\n"+
			"<rect width=\"%s\" height=\"%s\" fill=\"#fff\"/>\n<defs>\n",
		width, height, width, height, width, height,
	)
	for _, k := range keys {
		fmt.Fprintf(&out, "<path id=\"f%dg%d\" d=\"%s\"/>\n", k.face, k.id, outlines[k])
	}
	out.WriteString("</defs>\n")

	for i := range items {
		it := &items[i]
		switch it.Kind {
		case ItemRect:
			fmt.Fprintf(&out,
				"<rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" fill=\"#%s\"/>\n",
				pt(it.X), pt(it.Y), pt(it.Width), pt(it.Height), hexColor(it.Color),
			)
		case ItemText:
			run := &it.Run
			if r.fonts == nil || run.Face < 0 || run.Face >= len(r.fonts.Faces) {
				continue
			}
			upem := r.fonts.Faces[run.Face].UnitsPerEm
			if upem == 0 {
				continue
			}
			scale := float64(run.Size) / 1000.0 / float64(upem)
			negScale := -scale
			if scale == 0 {
				negScale = 0
			}
			scaleStr := strconv.FormatFloat(scale, 'f', -1, 64)
			negScaleStr := strconv.FormatFloat(negScale, 'f', -1, 64)
			fmt.Fprintf(&out, "<g fill=\"#%s\">", hexColor(run.Color))
			for _, g := range run.Glyphs {
				fmt.Fprintf(&out,
					"<use href=\"#f%dg%d\" transform=\"translate(%s %s) scale(%s %s)\"/>",
					run.Face, g.ID,
					pt(run.X+g.X), pt(run.Baseline-g.Y),
					scaleStr, negScaleStr,
				)
			}
			out.WriteString("</g>\n")
		case ItemImage:
			img := &r.Images[it.Image]
			var mediaType strings.Builder
			_ = xml.EscapeText(&mediaType, []byte(img.MediaType))
			fmt.Fprintf(&out,
				"<image x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" preserveAspectRatio=\"none\" href=\"data:%s;base64,%s\"/>\n",
				pt(it.X), pt(it.Y), pt(it.Width), pt(it.Height),
				mediaType.String(), base64.StdEncoding.EncodeToString(img.Bytes),
			)
		case ItemAnchor, ItemField, ItemComment, ItemHeading, ItemLink, ItemPart, ItemLang:
		}
	}
	out.WriteString("</svg>\n")
	return out.String()
}

// formatOutline serializes a glyph's vector outline as SVG path commands in
// font design units.
func formatOutline(f *font.Face, id uint32) string {
	outline, ok := f.GlyphDataOutline(font.GID(id))
	if !ok || len(outline.Segments) == 0 {
		return ""
	}
	var b strings.Builder
	open := false
	for i := range outline.Segments {
		seg := &outline.Segments[i]
		switch seg.Op {
		case opentype.SegmentOpMoveTo:
			if open {
				b.WriteByte('Z')
			}
			fmt.Fprintf(&b, "M%s,%s", formatCoord(seg.Args[0].X), formatCoord(seg.Args[0].Y))
			open = true
		case opentype.SegmentOpLineTo:
			fmt.Fprintf(&b, "L%s,%s", formatCoord(seg.Args[0].X), formatCoord(seg.Args[0].Y))
		case opentype.SegmentOpQuadTo:
			fmt.Fprintf(&b, "Q%s,%s %s,%s",
				formatCoord(seg.Args[0].X), formatCoord(seg.Args[0].Y),
				formatCoord(seg.Args[1].X), formatCoord(seg.Args[1].Y),
			)
		case opentype.SegmentOpCubeTo:
			fmt.Fprintf(&b, "C%s,%s %s,%s %s,%s",
				formatCoord(seg.Args[0].X), formatCoord(seg.Args[0].Y),
				formatCoord(seg.Args[1].X), formatCoord(seg.Args[1].Y),
				formatCoord(seg.Args[2].X), formatCoord(seg.Args[2].Y),
			)
		}
	}
	if open {
		b.WriteByte('Z')
	}
	return b.String()
}

func formatCoord(v float32) string {
	return strconv.FormatFloat(float64(v), 'f', -1, 32)
}

func hexColor(c parser.RGB) string {
	return fmt.Sprintf("%02x%02x%02x", c[0], c[1], c[2])
}

// pt formats layout units as points with three decimal places.
func pt(units Units) string {
	sign := ""
	var mag uint64
	if units < 0 {
		sign = "-"
		mag = uint64(-(units + 1)) + 1
	} else {
		mag = uint64(units)
	}
	return fmt.Sprintf("%s%d.%03d", sign, mag/1000, mag%1000)
}
