package layout

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/zchee/pmd-go/parser"
	"github.com/zchee/pmd-go/style"
)

// maxPasses limits how many passes layout may run to settle :page references.
const maxPasses = 8

// loadFontsFromStylesheet loads all @font-face assets declared in sheet.
func loadFontsFromStylesheet(doc *parser.Document, sheet *style.Stylesheet) (*fonts, error) {
	faces := make([]face, 0, len(sheet.Fonts))
	for _, decl := range sheet.Fonts {
		f, err := loadFace(doc, decl.Asset, decl.Line)
		if err != nil {
			return nil, err
		}
		f.Family = decl.Family
		f.Weight = decl.Weight
		f.Italic = decl.Italic
		faces = append(faces, f)
	}
	return &fonts{Faces: faces}, nil
}

// Compute lays out doc using its stylesheet and embedded fonts, repeating
// until page references converge or maxPasses is exceeded.
func Compute(doc *parser.Document) (*Result, error) {
	sheet, err := style.ParseStylesheet(doc.Style)
	if err != nil {
		return nil, err
	}
	fonts, err := loadFontsFromStylesheet(doc, sheet)
	if err != nil {
		return nil, err
	}
	sh := newShaper()
	refs := make(map[string]string)
	unsettled := 0
	for range maxPasses {
		pass, err := layOutOnce(doc, sheet, fonts, sh, refs)
		if err != nil {
			return nil, err
		}
		changedLine := -1
		for _, r := range pass.refs {
			prev, ok := refs[r.id]
			if !ok || prev != r.label {
				changedLine = r.line
				break
			}
		}
		if changedLine < 0 {
			return &Result{
				Page:     sheet.Page,
				Pages:    pass.pages,
				Labels:   pass.labels,
				Warnings: pass.warnings,
				fonts:    fonts,
				Images:   pass.images,
			}, nil
		}
		unsettled = changedLine
		next := make(map[string]string, len(pass.refs))
		for _, r := range pass.refs {
			next[r.id] = r.label
		}
		refs = next
	}
	return nil, parser.NewError(unsettled, "unstable-reference", fmt.Sprintf("the page references did not settle in %d passes", maxPasses))
}

type resolvedRef struct {
	id    string
	label string
	line  int
}

type passResult struct {
	pages    [][]Item
	labels   []string
	warnings []*parser.Error
	images   []Image
	refs     []resolvedRef
}

func numberPages(sheets []sheet, starts []labelStart) []pageNumber {
	numbers := make([]pageNumber, 0, len(sheets))
	runs := []int{0}
	startIdx := 0
	cs := style.CounterDecimal
	num := uint64(1)
	for i, s := range sheets {
		restarted := false
		for startIdx < len(starts) && starts[startIdx].row < s.end {
			cs = starts[startIdx].label.Style
			num = starts[startIdx].label.Start
			startIdx++
			restarted = true
		}
		if restarted && i > 0 {
			runs = append(runs, i)
		}
		numbers = append(numbers, pageNumber{number: num, style: cs, last: num})
		num++
	}
	runs = append(runs, len(numbers))
	for i := range len(runs) - 1 {
		lo, hi := runs[i], runs[i+1]
		if hi <= lo {
			continue
		}
		last := numbers[hi-1].number
		for j := lo; j < hi; j++ {
			numbers[j].last = last
		}
	}
	return numbers
}

// settleParts keeps part and lang markers only where subsequent items require
// them, while preserving every Marker part.
func settleParts(items []Item) []Item {
	wanted := Part{Kind: PartNone}
	stated := Part{Kind: PartNone}
	again := false
	var hasLang, hasSaid bool
	var lang, said string
	settled := items[:0]
	for _, it := range items {
		switch it.Kind {
		case ItemPart:
			wanted = it.Part
			again = it.Part.Kind == PartMarker
			continue
		case ItemLang:
			hasLang = it.HasLang
			lang = it.Lang
			continue
		case ItemText, ItemImage, ItemField, ItemLink:
			if wanted != stated || again {
				settled = append(settled, Item{Kind: ItemPart, Part: wanted})
				stated = wanted
				again = false
			}
		}
		if (it.Kind == ItemText || it.Kind == ItemImage) && (hasLang != hasSaid || (hasLang && lang != said)) {
			settled = append(settled, Item{Kind: ItemLang, HasLang: hasLang, Lang: lang})
			hasSaid = hasLang
			said = lang
		}
		settled = append(settled, it)
	}
	clear(items[len(settled):])
	return settled
}

func layOutOnce(doc *parser.Document, sheet *style.Stylesheet, fonts *fonts, sh *shaper, refs map[string]string) (*passResult, error) {
	page := sheet.Page
	a := area{
		x:     page.MarginLeft,
		width: page.Width - page.MarginLeft - page.MarginRight,
	}
	contentHeight := page.Height - page.MarginTop - page.MarginBottom

	fl := newFlow(doc, fonts, style.NewCascade(sheet), sh, refs)
	if err := fl.body(a); err != nil {
		return nil, err
	}

	rows := fl.rows
	decos := fl.decos
	columns := fl.columns
	warnings := fl.warnings

	// Paint outer boxes before inner boxes.
	slices.SortStableFunc(decos, func(x, y deco) int {
		if c := cmp.Compare(x.start, y.start); c != 0 {
			return c
		}
		return cmp.Compare(y.end, x.end)
	})

	sheets, spots := paginate(rows, columns, contentHeight)
	numbers := numberPages(sheets, fl.labels)
	pages := make([][]Item, 0, len(sheets))

	for num, s := range sheets {
		if s.overfull {
			warnings = append(warnings, parser.NewError(0, "overfull-page", fmt.Sprintf("page %d is taller than the page's content area", num+1)))
		}
		at := func(index int) (top, content, bottom Units) {
			sp := spots[index]
			down := page.MarginTop
			return down + sp.top, down + sp.content, down + sp.bottom
		}
		columnOf := func(index int) *strip {
			for i := range s.strips {
				st := &s.strips[i]
				if st.hasColumns && index >= st.start && index < st.end {
					return st
				}
			}
			return nil
		}

		capItems := 1
		for _, d := range decos {
			if d.start < s.end && d.end > s.start {
				capItems += 5
			}
		}
		for _, st := range s.strips {
			if r0 := &rows[st.start]; r0.hasRepeat {
				capItems++
				for i := r0.repeatStart; i < r0.repeatEnd; i++ {
					capItems += len(rows[i].items)
				}
			}
			for i := st.start; i < st.end; i++ {
				capItems += len(rows[i].items)
			}
		}
		items := make([]Item, 0, capItems)
		for _, d := range decos {
			if d.start >= s.end || d.end <= s.start {
				continue
			}
			whole := strip{start: s.start, end: s.end}
			var parts []strip
			if d.hasColumns {
				for _, st := range s.strips {
					if st.hasColumns && st.columns == d.columns && d.start < st.end && d.end > st.start {
						parts = append(parts, st)
					}
				}
			} else {
				parts = []strip{whole}
			}
			for _, part := range parts {
				startsHere := d.start >= part.start
				endsHere := d.end <= part.end
				first := max(d.start, part.start)
				last := min(d.end, part.end) - 1
				top, _, _ := at(first)
				if startsHere {
					top += d.leadBefore
				}
				bw := borderWidth(d.borders.bottom)
				var around *strip
				if !d.hasColumns {
					around = columnOf(last)
				}
				var bottom Units
				switch {
				case endsHere && around == nil:
					_, content, _ := at(last)
					bottom = content + rows[last].height + d.trailBefore + d.paddingBottom + bw
				case endsHere && around != nil:
					var insideUnits Units
					if around.hasColumns {
						insideUnits = columns[around.columns].trail
					}
					under := d.trailBefore - insideUnits + d.paddingBottom + bw
					bottom = page.MarginTop + around.floor + under
				case !endsHere && around == nil:
					_, _, bottom = at(last)
				default:
					bottom = page.MarginTop + around.bottom
				}
				b := d.borders
				if !startsHere {
					b.top = nil
				}
				if !endsHere {
					b.bottom = nil
				}
				paintBox(&items, d.x+part.x, d.width, top, bottom, d.background, b)
			}
		}

		for _, st := range s.strips {
			r0 := &rows[st.start]
			if r0.hasRepeat {
				items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartNone}})
				repTop, _, _ := at(st.start)
				for i := r0.repeatStart; i < r0.repeatEnd; i++ {
					hr := &rows[i]
					for _, it := range hr.items {
						if it.Kind == ItemAnchor || it.Kind == ItemComment || it.Kind == ItemPart {
							continue
						}
						copied := it
						copied.Offset(st.x, repTop)
						items = append(items, copied)
					}
					repTop += hr.height
				}
			}
			for i := st.start; i < st.end; i++ {
				_, content, _ := at(i)
				var rowItems []Item
				if rows[i].header {
					rowItems = rows[i].items
				} else {
					rowItems = rows[i].items
					rows[i].items = nil
				}
				for _, it := range rowItems {
					copied := it
					copied.Offset(st.x, content)
					items = append(items, copied)
				}
			}
		}
		items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartNone}})
		pages = append(pages, items)
	}

	if len(pages) == 0 {
		pages = append(pages, nil)
	}
	if len(numbers) == 0 {
		numbers = []pageNumber{{number: 1, style: style.CounterDecimal, last: 1}}
	}
	labels := make([]string, len(numbers))
	for i, n := range numbers {
		labels[i] = n.style.Format(n.number)
	}

	places := make(map[string]int)
	for i, items := range pages {
		for _, it := range items {
			if it.Kind == ItemAnchor {
				if _, exists := places[it.ID]; !exists {
					places[it.ID] = i
				}
			}
		}
	}
	found := make([]resolvedRef, 0, len(fl.wanted))
	for _, w := range fl.wanted {
		idx, ok := places[w.id]
		if !ok {
			return nil, parser.NewError(w.line, "unknown-id", fmt.Sprintf("nothing in the document has the id `%s`", w.id))
		}
		found = append(found, resolvedRef{id: w.id, label: labels[idx], line: w.line})
	}

	if err := paintMargins(doc, sheet, fonts, sh, page, numbers, pages, &warnings); err != nil {
		return nil, err
	}
	for i := range pages {
		pages[i] = settleParts(pages[i])
	}
	return &passResult{
		pages:    pages,
		labels:   labels,
		warnings: warnings,
		images:   fl.images.list,
		refs:     found,
	}, nil
}

type fontState struct {
	face     int
	size     Units
	color    parser.RGB
	features []parser.Feature
}

func (fs fontState) equals(face int, size Units, color parser.RGB, features []parser.Feature) bool {
	return fs.face == face && fs.size == size && fs.color == color && slices.Equal(fs.features, features)
}

// recorded converts the layout into canonical parser.Recorded records.
func (r *Result) recorded() *parser.Recorded {
	faces := r.Faces()
	pages := make([]parser.RecordedPage, len(r.Pages))
	for i, items := range r.Pages {
		recs := make([]parser.Record, 0, len(items)/4)
		var hasFont bool
		var curFont fontState
		for _, it := range items {
			switch it.Kind {
			case ItemRect:
				recs = append(recs, parser.Record{
					Kind:   parser.RecordRect,
					X:      it.X,
					Y:      it.Y,
					Width:  it.Width,
					Height: it.Height,
					Color:  it.Color,
				})
			case ItemText:
				run := &it.Run
				if !hasFont || !curFont.equals(run.Face, run.Size, run.Color, run.Features) {
					hasFont = true
					curFont = fontState{
						face:     run.Face,
						size:     run.Size,
						color:    run.Color,
						features: run.Features,
					}
					recs = append(recs, parser.Record{
						Kind:     parser.RecordFont,
						Face:     run.Face,
						Size:     run.Size,
						Color:    run.Color,
						Features: slices.Clone(run.Features),
					})
				}
				word := parser.WordPos{X: run.X, Text: run.Text}
				if n := len(recs); n > 0 && recs[n-1].Kind == parser.RecordText && recs[n-1].Baseline == run.Baseline {
					recs[n-1].Words = append(recs[n-1].Words, word)
				} else {
					recs = append(recs, parser.Record{
						Kind:     parser.RecordText,
						Baseline: run.Baseline,
						Words:    []parser.WordPos{word},
					})
				}
			case ItemImage:
				recs = append(recs, parser.Record{
					Kind:   parser.RecordImage,
					X:      it.X,
					Y:      it.Y,
					Width:  it.Width,
					Height: it.Height,
					Asset:  r.Images[it.Image].ID,
				})
			case ItemAnchor:
				recs = append(recs, parser.Record{
					Kind: parser.RecordAnchor,
					X:    it.X,
					Y:    it.Y,
					ID:   it.ID,
				})
			case ItemComment:
				recs = append(recs, parser.Record{
					Kind:   parser.RecordComment,
					X:      it.X,
					Y:      it.Y,
					Width:  it.Width,
					Height: it.Height,
					Index:  it.Comment,
				})
			case ItemField:
				fi := it.Field
				if fi == nil {
					continue
				}
				if !hasFont || !curFont.equals(fi.Face, fi.Size, it.Color, fi.Features) {
					hasFont = true
					curFont = fontState{
						face:     fi.Face,
						size:     fi.Size,
						color:    it.Color,
						features: fi.Features,
					}
					recs = append(recs, parser.Record{
						Kind:     parser.RecordFont,
						Face:     fi.Face,
						Size:     fi.Size,
						Color:    it.Color,
						Features: slices.Clone(fi.Features),
					})
				}
				recs = append(recs, parser.Record{
					Kind:     parser.RecordField,
					X:        it.X,
					Y:        it.Y,
					Width:    it.Width,
					Height:   it.Height,
					Name:     fi.Name,
					HasValue: fi.HasValue,
					Value:    fi.Value,
				})
			case ItemHeading:
				recs = append(recs, parser.Record{
					Kind:  parser.RecordHeading,
					X:     it.X,
					Y:     it.Y,
					Index: it.Heading,
				})
			case ItemLink:
				recs = append(recs, parser.Record{
					Kind:   parser.RecordLink,
					X:      it.X,
					Y:      it.Y,
					Width:  it.Width,
					Height: it.Height,
					Target: it.Target,
				})
			case ItemPart:
				switch it.Part.Kind {
				case PartNone:
					recs = append(recs, parser.Record{Kind: parser.RecordBlock, Line: 0})
				case PartText:
					recs = append(recs, parser.Record{Kind: parser.RecordBlock, Line: it.Part.Line})
				case PartCell:
					recs = append(recs, parser.Record{Kind: parser.RecordBlock, Line: it.Part.Line, HasCell: true, Cell: it.Part.Cell})
				case PartMarker:
					recs = append(recs, parser.Record{Kind: parser.RecordMarker, Line: it.Part.Line})
				}
			case ItemLang:
				recs = append(recs, parser.Record{
					Kind:   parser.RecordLang,
					HasTag: it.HasLang,
					Tag:    it.Lang,
				})
			}
		}
		pages[i] = parser.RecordedPage{
			Width:   r.Page.Width,
			Height:  r.Page.Height,
			Label:   r.Labels[i],
			Records: recs,
		}
	}
	return &parser.Recorded{
		Version: LayoutVersion,
		Faces:   faces,
		Pages:   pages,
	}
}

// Record returns the canonical %PMD:layout section text without its marker
// line or a trailing newline.
func (r *Result) Record() string {
	return r.recorded().String()
}

// Confirm checks a raw %PMD:layout section byte-for-byte against r.Record().
func (r *Result) Confirm(raw *parser.Raw) error {
	if raw == nil {
		return parser.NewError(1, "no-layout", "document has no recorded layout")
	}
	record := r.Record()
	if record == raw.Text {
		return nil
	}
	ours := strings.Split(record, "\n")
	theirs := strings.Split(raw.Text, "\n")
	n := max(len(ours), len(theirs))
	line := raw.Line + 1
	var ourLine, theirLine string
	var hasOurs, hasTheirs bool
	for i := range n {
		hasOurs = i < len(ours)
		hasTheirs = i < len(theirs)
		if hasOurs {
			ourLine = ours[i]
		} else {
			ourLine = ""
		}
		if hasTheirs {
			theirLine = theirs[i]
		} else {
			theirLine = ""
		}
		if hasOurs != hasTheirs || ourLine != theirLine {
			line += i
			break
		}
	}
	show := func(has bool, s string) string {
		if !has {
			return "nothing more"
		}
		return fmt.Sprintf("`%s`", s)
	}
	return parser.NewError(
		line,
		"stale-layout",
		fmt.Sprintf("the layout section is not the layout of this document: it has %s where layout gives %s", show(hasTheirs, theirLine), show(hasOurs, ourLine)),
	)
}

// Paint builds a Result directly from doc's %PMD:layout section without
// reading styles or reflowing text. Each recorded word is shaped with HarfBuzz.
func Paint(doc *parser.Document) (*Result, error) {
	if doc.Layout == nil {
		return nil, parser.NewError(0, "no-layout", "the file has no layout section")
	}
	recorded, err := parser.ParseRecorded(doc.Layout)
	if err != nil {
		return nil, err
	}
	loadedFonts, err := loadFontsFromAssets(doc, recorded.Faces, doc.Layout.Line+2)
	if err != nil {
		return nil, err
	}
	sh := newShaper()
	var images imageLoader
	pages := make([][]Item, 0, len(recorded.Pages))
	labels := make([]string, 0, len(recorded.Pages))
	var width, height Units

	for i, pg := range recorded.Pages {
		if i == 0 {
			width, height = pg.Width, pg.Height
		} else if pg.Width != width || pg.Height != height {
			return nil, parser.NewError(pg.Line, "bad-layout", fmt.Sprintf("page %d has size %dx%d, expected %dx%d", i+1, pg.Width, pg.Height, width, height))
		}
		items := make([]Item, 0, len(pg.Records))
		var hasFont bool
		var curFont fontState

		for _, rec := range pg.Records {
			switch rec.Kind {
			case parser.RecordRect:
				items = append(items, rectItem(rec.X, rec.Y, rec.Width, rec.Height, rec.Color))
			case parser.RecordFont:
				hasFont = true
				curFont = fontState{
					face:     rec.Face,
					size:     rec.Size,
					color:    rec.Color,
					features: rec.Features,
				}
			case parser.RecordText:
				if !hasFont {
					continue
				}
				for _, w := range rec.Words {
					run := TextRun{
						X:        w.X,
						Baseline: rec.Baseline,
						Face:     curFont.face,
						Size:     curFont.size,
						Color:    curFont.color,
						Features: curFont.features,
						Text:     w.Text,
					}
					glyphs, err := sh.word(loadedFonts, run)
					if err != nil {
						return nil, withLine(pg.Line, err)
					}
					run.Glyphs = glyphs
					items = append(items, Item{Kind: ItemText, Run: run})
				}
			case parser.RecordImage:
				idx, err := images.index(doc, rec.Asset)
				if err != nil {
					if pe, ok := err.(*parser.Error); ok {
						return nil, withLine(pg.Line, pe)
					}
					return nil, err
				}
				items = append(items, Item{
					Kind:   ItemImage,
					X:      rec.X,
					Y:      rec.Y,
					Width:  rec.Width,
					Height: rec.Height,
					Image:  idx,
				})
			case parser.RecordAnchor:
				items = append(items, Item{
					Kind: ItemAnchor,
					X:    rec.X,
					Y:    rec.Y,
					ID:   rec.ID,
				})
			case parser.RecordComment:
				items = append(items, Item{
					Kind:    ItemComment,
					X:       rec.X,
					Y:       rec.Y,
					Width:   rec.Width,
					Height:  rec.Height,
					Comment: rec.Index,
				})
			case parser.RecordField:
				if !hasFont {
					continue
				}
				items = append(items, Item{
					Kind:   ItemField,
					X:      rec.X,
					Y:      rec.Y,
					Width:  rec.Width,
					Height: rec.Height,
					Color:  curFont.color,
					Field: &FieldItem{
						Name:     rec.Name,
						HasValue: rec.HasValue,
						Value:    rec.Value,
						Face:     curFont.face,
						Size:     curFont.size,
						Features: slices.Clone(curFont.features),
					},
				})
			case parser.RecordHeading:
				items = append(items, Item{
					Kind:    ItemHeading,
					X:       rec.X,
					Y:       rec.Y,
					Heading: rec.Index,
				})
			case parser.RecordLink:
				items = append(items, Item{
					Kind:   ItemLink,
					X:      rec.X,
					Y:      rec.Y,
					Width:  rec.Width,
					Height: rec.Height,
					Target: rec.Target,
				})
			case parser.RecordBlock:
				switch {
				case rec.Line == 0:
					items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartNone}})
				case rec.HasCell:
					items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartCell, Line: rec.Line, Cell: rec.Cell}})
				default:
					items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartText, Line: rec.Line}})
				}
			case parser.RecordMarker:
				items = append(items, Item{Kind: ItemPart, Part: Part{Kind: PartMarker, Line: rec.Line}})
			case parser.RecordLang:
				items = append(items, Item{Kind: ItemLang, HasLang: rec.HasTag, Lang: rec.Tag})
			}
		}
		pages = append(pages, items)
		labels = append(labels, pg.Label)
	}

	return &Result{
		Page:   Page{Width: width, Height: height},
		Pages:  pages,
		Labels: labels,
		fonts:  loadedFonts,
		Images: images.list,
	}, nil
}
