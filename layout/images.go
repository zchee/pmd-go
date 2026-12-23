package layout

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/flatepng"
	"github.com/zchee/pmd-go/internal/num128"
	"github.com/zchee/pmd-go/internal/svgdraw"
	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

// imagePX is the number of layout units in one image pixel (one CSS px).
const imagePX int64 = 750

// imageLoader caches embedded images used by a document in order of first use.
type imageLoader struct {
	list []Image
}

func badImage(id, why string) *parser.Error {
	return parser.NewError(0, "bad-image", fmt.Sprintf("asset `%s` %s", id, why))
}

// index returns the index in list of the image with asset id, loading it if
// it has not been seen yet.
func (l *imageLoader) index(doc *parser.Document, id string) (int, error) {
	for i := range l.list {
		if l.list[i].ID == id {
			return i, nil
		}
	}
	img, err := loadImage(doc, id)
	if err != nil {
		return 0, err
	}
	l.list = append(l.list, img)
	return len(l.list) - 1, nil
}

// place resolves an image target, loads the embedded asset, computes its
// placed dimensions preserving aspect ratio, and clamps its width to available.
func (l *imageLoader) place(doc *parser.Document, target string, st *style.Style, available Units) (width, height Units, imgIdx int, err error) {
	id, ok := strings.CutPrefix(target, "asset:")
	if !ok {
		return 0, 0, 0, parser.NewError(
			0,
			"external-image",
			fmt.Sprintf("image `%s` is not an embedded asset", target),
		)
	}
	imgIdx, err = l.index(doc, id)
	if err != nil {
		return 0, 0, 0, err
	}
	natW, natH := l.list[imgIdx].Width, l.list[imgIdx].Height
	wantedW, hasW := st.Width.Resolve(available)
	wantedH, hasH := st.Height.Resolve(available)
	switch {
	case !hasW && !hasH:
		width, height = natW, natH
	case hasW && !hasH:
		width = wantedW
		height = num128.MulDivRound(natH, wantedW, natW)
	case !hasW && hasH:
		width = num128.MulDivRound(natW, wantedH, natH)
		height = wantedH
	default:
		width, height = wantedW, wantedH
	}
	if available < 0 {
		available = 0
	}
	if width > available {
		height = num128.MulDivRound(height, available, width)
		width = available
	}
	return width, height, imgIdx, nil
}

func loadImage(doc *parser.Document, id string) (Image, error) {
	asset, ok := doc.AssetByID(id)
	if !ok {
		return Image{}, parser.NewError(0, "unknown-asset", fmt.Sprintf("no asset has the id `%s`", id))
	}
	data, err := asset.Bytes()
	if err != nil {
		return Image{}, err
	}
	var width, height Units
	var sizeOK bool
	switch asset.MediaType {
	case "image/png":
		if w, h, ok := flatepng.PNGSize(data); ok {
			width, height, sizeOK = int64(w)*imagePX, int64(h)*imagePX, true
		}
	case "image/jpeg":
		if w, h, ok := flatepng.JPEGSize(data); ok {
			width, height, sizeOK = int64(w)*imagePX, int64(h)*imagePX, true
		}
	case "image/svg+xml":
		if utf8.Valid(data) {
			width, height, sizeOK = svgdraw.SVGSize(string(data))
		}
	default:
		return Image{}, badImage(id, fmt.Sprintf("is `%s`, not a PNG, JPEG or SVG image", asset.MediaType))
	}
	if !sizeOK {
		return Image{}, badImage(id, "does not say how large it is")
	}
	if width <= 0 || height <= 0 {
		return Image{}, badImage(id, "has no width or no height")
	}
	return Image{
		ID:        id,
		MediaType: asset.MediaType,
		Bytes:     data,
		Width:     width,
		Height:    height,
	}, nil
}
