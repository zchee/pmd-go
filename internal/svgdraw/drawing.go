package svgdraw

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// quarter is the cubic Bézier handle ratio for a quarter-circle arc.
const quarter = 0.5522847498307936

// Drawing holds a converted SVG image ready to be emitted as a PDF Form XObject
// or placed directly in a PDF content stream.
type Drawing struct {
	// Width and Height are the viewBox (or root width/height) dimensions in SVG user units.
	Width  float64
	Height float64
	// Stretch reports whether preserveAspectRatio="none" was specified.
	Stretch bool
	// Content holds PDF content stream operators in a box whose bottom-left corner is the origin.
	Content string
	// Opacities lists unique (fill, stroke) opacity pairs referenced as /G0, /G1, ... in Content.
	Opacities [][2]string
}

type outline struct {
	ops   strings.Builder
	start [2]float64
	at    [2]float64
	open  bool
}

func (o *outline) put(numbers []float64, op string) {
	for _, value := range numbers {
		o.ops.WriteString(FormatNumber(value, 4))
		o.ops.WriteByte(' ')
	}
	o.ops.WriteString(op)
	o.ops.WriteByte('\n')
}

func (o *outline) moveTo(x, y float64) {
	o.put([]float64{x, y}, "m")
	o.start = [2]float64{x, y}
	o.at = [2]float64{x, y}
	o.open = true
}

// begin restarts a subpath at the previous start point after a closepath.
func (o *outline) begin() {
	if !o.open {
		o.moveTo(o.start[0], o.start[1])
	}
}

func (o *outline) lineTo(x, y float64) {
	o.begin()
	o.put([]float64{x, y}, "l")
	o.at = [2]float64{x, y}
}

func (o *outline) curveTo(a, b, to [2]float64) {
	o.begin()
	o.put([]float64{a[0], a[1], b[0], b[1], to[0], to[1]}, "c")
	o.at = to
}

func (o *outline) close() {
	if o.open {
		o.ops.WriteString("h\n")
	}
	o.at = o.start
	o.open = false
}

// arcTo converts an SVG elliptical arc command into cubic Bézier curves,
// each spanning at most a quarter turn.
func (o *outline) arcTo(radii [2]float64, turn float64, large, sweep bool, to [2]float64) {
	from := o.at
	rx, ry := math.Abs(radii[0]), math.Abs(radii[1])
	if from == to {
		return
	}
	if rx == 0.0 || ry == 0.0 {
		o.lineTo(to[0], to[1])
		return
	}
	sin, cos := math.Sincos(turn * math.Pi / 180.0)
	dx, dy := (from[0]-to[0])/2.0, (from[1]-to[1])/2.0
	x1, y1 := cos*dx+sin*dy, -sin*dx+cos*dy

	// Scale up radii that cannot reach between endpoints.
	reach := (x1/rx)*(x1/rx) + (y1/ry)*(y1/ry)
	if reach > 1.0 {
		scale := math.Sqrt(reach)
		rx, ry = rx*scale, ry*scale
	}
	below := (rx*y1)*(rx*y1) + (ry*x1)*(ry*x1)
	root := math.Sqrt(max(((rx*ry)*(rx*ry)-below)/below, 0.0))
	if large == sweep {
		root = -root
	}
	cx1, cy1 := root*rx*y1/ry, -root*ry*x1/rx
	centre := [2]float64{
		cos*cx1 - sin*cy1 + (from[0]+to[0])/2.0,
		sin*cx1 + cos*cy1 + (from[1]+to[1])/2.0,
	}
	angle := func(u, v [2]float64) float64 {
		return math.Atan2(u[0]*v[1]-u[1]*v[0], u[0]*v[0]+u[1]*v[1])
	}
	first := [2]float64{(x1 - cx1) / rx, (y1 - cy1) / ry}
	last := [2]float64{(-x1 - cx1) / rx, (-y1 - cy1) / ry}
	start := angle([2]float64{1.0, 0.0}, first)
	around := angle(first, last)
	if !sweep && around > 0.0 {
		around -= 2.0 * math.Pi
	} else if sweep && around < 0.0 {
		around += 2.0 * math.Pi
	}

	parts := int(max(math.Ceil(math.Abs(around)/(math.Pi/2.0)-1e-9), 1.0))
	step := around / float64(parts)
	handle := (4.0 / 3.0) * math.Tan(step/4.0)
	point := func(theta float64) (place, going [2]float64) {
		s, c := math.Sincos(theta)
		place = [2]float64{
			centre[0] + rx*cos*c - ry*sin*s,
			centre[1] + rx*sin*c + ry*cos*s,
		}
		going = [2]float64{
			-rx*cos*s - ry*sin*c,
			-rx*sin*s + ry*cos*c,
		}
		return place, going
	}
	for part := range parts {
		fromAngle := start + step*float64(part)
		toAngle := start + step*float64(part+1)
		p1, d1 := point(fromAngle)
		p2, d2 := point(toAngle)
		end := p2
		if part+1 == parts {
			end = to
		}
		o.curveTo(
			[2]float64{p1[0] + handle*d1[0], p1[1] + handle*d1[1]},
			[2]float64{p2[0] - handle*d2[0], p2[1] - handle*d2[1]},
			end,
		)
	}
}

func (o *outline) ellipse(cx, cy, rx, ry float64) {
	kx, ky := rx*quarter, ry*quarter
	o.moveTo(cx+rx, cy)
	o.curveTo([2]float64{cx + rx, cy + ky}, [2]float64{cx + kx, cy + ry}, [2]float64{cx, cy + ry})
	o.curveTo([2]float64{cx - kx, cy + ry}, [2]float64{cx - rx, cy + ky}, [2]float64{cx - rx, cy})
	o.curveTo([2]float64{cx - rx, cy - ky}, [2]float64{cx - kx, cy - ry}, [2]float64{cx, cy - ry})
	o.curveTo([2]float64{cx + kx, cy - ry}, [2]float64{cx + rx, cy - ky}, [2]float64{cx + rx, cy})
	o.close()
}

func (o *outline) rect(x, y, width, height, rx, ry float64) {
	if rx <= 0.0 || ry <= 0.0 {
		o.put([]float64{x, y, width, height}, "re")
		return
	}
	right, bottom := x+width, y+height
	kx, ky := rx*(1.0-quarter), ry*(1.0-quarter)
	o.moveTo(x+rx, y)
	o.lineTo(right-rx, y)
	o.curveTo([2]float64{right - kx, y}, [2]float64{right, y + ky}, [2]float64{right, y + ry})
	o.lineTo(right, bottom-ry)
	o.curveTo([2]float64{right, bottom - ky}, [2]float64{right - kx, bottom}, [2]float64{right - rx, bottom})
	o.lineTo(x+rx, bottom)
	o.curveTo([2]float64{x + kx, bottom}, [2]float64{x, bottom - ky}, [2]float64{x, bottom - ry})
	o.lineTo(x, y+ry)
	o.curveTo([2]float64{x, y + ky}, [2]float64{x + kx, y}, [2]float64{x + rx, y})
	o.close()
}

// path parses an SVG path d attribute into outline operations.
func (o *outline) path(data string) bool {
	sc := newNumScanner(data)
	// Previous control points for shorthand smooth curves S/s and T/t.
	var cubic, quadratic *[2]float64
	first := true
	for sc.more() {
		letter, ok := sc.letter()
		if !ok {
			return false
		}
		relative := letter >= 'a' && letter <= 'z'
		command := letter
		if relative {
			command = letter - ('a' - 'A')
		}
		if first && command != 'M' {
			return false
		}
		first = false
		if command == 'Z' {
			o.close()
			cubic, quadratic = nil, nil
			continue
		}
		again := false
		for {
			ox, oy := 0.0, 0.0
			if relative {
				ox, oy = o.at[0], o.at[1]
			}
			pair := func() ([2]float64, bool) {
				x, okX := sc.number()
				if !okX {
					return [2]float64{}, false
				}
				y, okY := sc.number()
				if !okY {
					return [2]float64{}, false
				}
				return [2]float64{ox + x, oy + y}, true
			}
			var nextCubic, nextQuadratic *[2]float64
			switch command {
			case 'M':
				to, ok := pair()
				if !ok {
					return false
				}
				if !again {
					o.moveTo(to[0], to[1])
				} else {
					o.lineTo(to[0], to[1])
				}
			case 'L':
				to, ok := pair()
				if !ok {
					return false
				}
				o.lineTo(to[0], to[1])
			case 'H':
				x, ok := sc.number()
				if !ok {
					return false
				}
				o.lineTo(ox+x, o.at[1])
			case 'V':
				y, ok := sc.number()
				if !ok {
					return false
				}
				o.lineTo(o.at[0], oy+y)
			case 'C', 'S':
				var a [2]float64
				if command == 'C' {
					var ok bool
					a, ok = pair()
					if !ok {
						return false
					}
				} else if cubic != nil {
					a = [2]float64{2*o.at[0] - cubic[0], 2*o.at[1] - cubic[1]}
				} else {
					a = o.at
				}
				b, okB := pair()
				if !okB {
					return false
				}
				to, okT := pair()
				if !okT {
					return false
				}
				o.curveTo(a, b, to)
				nextCubic = &b
			case 'Q', 'T':
				var handle [2]float64
				if command == 'Q' {
					var ok bool
					handle, ok = pair()
					if !ok {
						return false
					}
				} else if quadratic != nil {
					handle = [2]float64{2*o.at[0] - quadratic[0], 2*o.at[1] - quadratic[1]}
				} else {
					handle = o.at
				}
				from := o.at
				to, ok := pair()
				if !ok {
					return false
				}
				toward := func(end [2]float64) [2]float64 {
					return [2]float64{
						end[0] + (2.0/3.0)*(handle[0]-end[0]),
						end[1] + (2.0/3.0)*(handle[1]-end[1]),
					}
				}
				o.curveTo(toward(from), toward(to), to)
				nextQuadratic = &handle
			case 'A':
				rx, okRX := sc.number()
				if !okRX {
					return false
				}
				ry, okRY := sc.number()
				if !okRY {
					return false
				}
				turn, okTurn := sc.number()
				if !okTurn {
					return false
				}
				large, okL := sc.flag()
				if !okL {
					return false
				}
				sweep, okS := sc.flag()
				if !okS {
					return false
				}
				to, okTo := pair()
				if !okTo {
					return false
				}
				o.begin()
				o.arcTo([2]float64{rx, ry}, turn, large, sweep, to)
			default:
				return false
			}
			cubic, quadratic = nextCubic, nextQuadratic
			again = true
			if !sc.more() {
				break
			}
			ch := sc.rest[0]
			if !isASCIIDigit(ch) && ch != '+' && ch != '-' && ch != '.' {
				break
			}
		}
	}
	return true
}

type writer struct {
	content   strings.Builder
	opacities [][2]string
	size      [2]float64
}

func formatRGB(color [3]uint8) string {
	return FormatNumber(float64(color[0])/255.0, 4) + " " +
		FormatNumber(float64(color[1])/255.0, 4) + " " +
		FormatNumber(float64(color[2])/255.0, 4)
}

func (w *writer) writePlace(matrices [][6]float64) {
	w.content.WriteString("q\n")
	for _, m := range matrices {
		for _, v := range m {
			w.content.WriteString(FormatNumber(v, 6))
			w.content.WriteByte(' ')
		}
		w.content.WriteString("cm\n")
	}
}

func (w *writer) element(elem *xmlElement, inherited paint, root bool) error {
	name := elem.name
	switch name {
	case "title", "desc", "metadata", "defs":
		return nil
	}

	p := inherited
	opacity := 1.0
	shown := true
	apply := func(key, value string) error {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "opacity":
			var err error
			opacity, err = parseShare(value)
			return err
		case "display":
			shown = value != "none"
			return nil
		default:
			return p.set(key, value)
		}
	}

	// Inline style declarations follow attributes so style takes precedence.
	for _, a := range elem.attrs {
		if err := apply(a.key, a.value); err != nil {
			return err
		}
	}
	if style, ok := elem.attr("style"); ok {
		for part := range strings.SplitSeq(style, ";") {
			if key, value, found := strings.Cut(part, ":"); found {
				if err := apply(key, value); err != nil {
					return err
				}
			}
		}
	}
	if !shown {
		return nil
	}

	var matrices [][6]float64
	if transform, ok := elem.attr("transform"); ok {
		var err error
		matrices, err = parseTransforms(transform)
		if err != nil {
			return err
		}
	}

	if name == "g" || (name == "svg" && root) {
		if opacity != 1.0 {
			return unsupportedRefusal("the opacity of a group")
		}
		w.writePlace(matrices)
		for _, child := range elem.children {
			if err := w.element(child, p, false); err != nil {
				return err
			}
		}
		w.content.WriteString("Q\n")
		return nil
	}

	width, height := w.size[0], w.size[1]
	getLen := func(key string, whole *float64) (float64, error) {
		if value, ok := elem.attr(key); ok {
			return parseLength(value, whole)
		}
		return 0.0, nil
	}
	hasAttr := func(key string) bool {
		value, ok := elem.attr(key)
		return ok && value != "auto"
	}

	var out outline
	switch name {
	case "rect":
		x, err := getLen("x", &width)
		if err != nil {
			return err
		}
		y, err := getLen("y", &height)
		if err != nil {
			return err
		}
		rw, err := getLen("width", &width)
		if err != nil {
			return err
		}
		rh, err := getLen("height", &height)
		if err != nil {
			return err
		}
		rx, err := getLen("rx", &width)
		if err != nil {
			return err
		}
		ry, err := getLen("ry", &height)
		if err != nil {
			return err
		}
		hasRX, hasRY := hasAttr("rx"), hasAttr("ry")
		switch {
		case hasRX && !hasRY:
			ry = rx
		case !hasRX && hasRY:
			rx = ry
		}
		if rw > 0.0 && rh > 0.0 {
			out.rect(x, y, rw, rh, min(rx, rw/2.0), min(ry, rh/2.0))
		}
	case "circle", "ellipse":
		cx, err := getLen("cx", &width)
		if err != nil {
			return err
		}
		cy, err := getLen("cy", &height)
		if err != nil {
			return err
		}
		var rx, ry float64
		if name == "circle" {
			rx, err = getLen("r", nil)
			if err != nil {
				return err
			}
			ry = rx
		} else {
			rx, err = getLen("rx", &width)
			if err != nil {
				return err
			}
			ry, err = getLen("ry", &height)
			if err != nil {
				return err
			}
		}
		if rx > 0.0 && ry > 0.0 {
			out.ellipse(cx, cy, rx, ry)
		}
	case "line":
		p.fill = nil
		x1, err := getLen("x1", &width)
		if err != nil {
			return err
		}
		y1, err := getLen("y1", &height)
		if err != nil {
			return err
		}
		x2, err := getLen("x2", &width)
		if err != nil {
			return err
		}
		y2, err := getLen("y2", &height)
		if err != nil {
			return err
		}
		out.moveTo(x1, y1)
		out.lineTo(x2, y2)
	case "polyline", "polygon":
		raw, _ := elem.attr("points")
		pts, ok := newNumScanner(raw).all()
		if !ok || len(pts)%2 != 0 {
			return badRefusal("a list of points cannot be read")
		}
		for i := 0; i < len(pts); i += 2 {
			if i == 0 {
				out.moveTo(pts[i], pts[i+1])
			} else {
				out.lineTo(pts[i], pts[i+1])
			}
		}
		if name == "polygon" {
			out.close()
		}
	case "path":
		data, _ := elem.attr("d")
		if !out.path(data) {
			return badRefusal("the outline of a path cannot be read")
		}
	default:
		return unsupportedRefusal(fmt.Sprintf("the element `%s`", name))
	}

	var fill, stroke *[3]uint8
	if p.fill != nil && p.fillOpacity*opacity > 0.0 {
		fill = p.fill
	}
	if p.stroke != nil && p.strokeWidth > 0.0 && p.strokeOpacity*opacity > 0.0 {
		stroke = p.stroke
	}
	if out.ops.Len() == 0 || p.hidden || (fill == nil && stroke == nil) {
		return nil
	}
	if opacity != 1.0 && fill != nil && stroke != nil {
		return unsupportedRefusal("the opacity of a shape with a fill and a stroke")
	}

	w.writePlace(matrices)
	// Unpainted channels keep opacity 1 so identical active opacities share one state.
	shownOpacity := func(painted bool, share float64) string {
		if !painted {
			return "1"
		}
		return FormatNumber(share*opacity, 4)
	}
	pair := [2]string{
		shownOpacity(fill != nil, p.fillOpacity),
		shownOpacity(stroke != nil, p.strokeOpacity),
	}
	if pair[0] != "1" || pair[1] != "1" {
		idx := slices.Index(w.opacities, pair)
		if idx < 0 {
			w.opacities = append(w.opacities, pair)
			idx = len(w.opacities) - 1
		}
		w.content.WriteString("/G")
		w.content.WriteString(strconv.Itoa(idx))
		w.content.WriteString(" gs\n")
	}
	if fill != nil {
		w.content.WriteString(formatRGB(*fill))
		w.content.WriteString(" rg\n")
	}
	if stroke != nil {
		w.content.WriteString(formatRGB(*stroke))
		w.content.WriteString(" RG\n")
		w.content.WriteString(FormatNumber(p.strokeWidth, 4))
		w.content.WriteString(" w\n")
		if p.cap != 0 {
			w.content.WriteString(strconv.Itoa(int(p.cap)))
			w.content.WriteString(" J\n")
		}
		if p.join == 0 {
			// PDF defaults miter limit to 10; SVG defaults to 4.
			w.content.WriteString(FormatNumber(max(p.miter, 1.0), 4))
			w.content.WriteString(" M\n")
		} else {
			w.content.WriteString(strconv.Itoa(int(p.join)))
			w.content.WriteString(" j\n")
		}
		hasPositiveDash := false
		for _, d := range p.dashes {
			if d > 0.0 {
				hasPositiveDash = true
				break
			}
		}
		if hasPositiveDash {
			// Odd-length dash arrays repeat once to form an even cycle.
			count := len(p.dashes)
			if count%2 == 1 {
				count *= 2
			}
			w.content.WriteByte('[')
			for i := range count {
				if i > 0 {
					w.content.WriteByte(' ')
				}
				w.content.WriteString(FormatNumber(p.dashes[i%len(p.dashes)], 4))
			}
			w.content.WriteString("] ")
			w.content.WriteString(FormatNumber(p.dashOffset, 4))
			w.content.WriteString(" d\n")
		}
	}

	w.content.WriteString(out.ops.String())
	switch {
	case fill != nil && stroke == nil && !p.evenOdd:
		w.content.WriteString("f\n")
	case fill != nil && stroke == nil && p.evenOdd:
		w.content.WriteString("f*\n")
	case fill != nil && stroke != nil && !p.evenOdd:
		w.content.WriteString("B\n")
	case fill != nil && stroke != nil && p.evenOdd:
		w.content.WriteString("B*\n")
	default:
		w.content.WriteString("S\n")
	}
	w.content.WriteString("Q\n")
	return nil
}

// Read parses an SVG document into PDF vector drawing commands and opacity states.
func Read(text string) (*Drawing, error) {
	root, ok := parseTree(text)
	if !ok {
		return nil, badRefusal("it is not well-formed XML")
	}
	if root.name != "svg" {
		return nil, badRefusal("its root is not `svg`")
	}

	var left, top, width, height float64
	if view, ok := root.attr("viewBox"); ok {
		vals, ok := newNumScanner(view).all()
		if !ok || len(vals) != 4 || vals[2] <= 0.0 || vals[3] <= 0.0 {
			return nil, badRefusal("its `viewBox` cannot be read")
		}
		left, top, width, height = vals[0], vals[1], vals[2], vals[3]
	} else {
		side := func(key string) (float64, error) {
			value, ok := root.attr(key)
			if !ok {
				return 0, badRefusal("it has no size")
			}
			v, err := parseLength(value, nil)
			if err != nil {
				return 0, err
			}
			return max(v, 0.0), nil
		}
		var err error
		width, err = side("width")
		if err != nil {
			return nil, err
		}
		height, err = side("height")
		if err != nil {
			return nil, err
		}
	}
	if width <= 0.0 || height <= 0.0 {
		return nil, badRefusal("it has no size")
	}

	stretch := false
	if par, ok := root.attr("preserveAspectRatio"); ok {
		switch par {
		case "xMidYMid", "xMidYMid meet":
		case "none":
			stretch = true
		default:
			return nil, unsupportedRefusal(fmt.Sprintf("`preserveAspectRatio=\"%s\"`", par))
		}
	}

	w := writer{size: [2]float64{width, height}}
	// Flip Y axis because PDF coordinates grow upward.
	w.content.WriteString("1 0 0 -1 ")
	w.content.WriteString(FormatNumber(-left, 4))
	w.content.WriteByte(' ')
	w.content.WriteString(FormatNumber(top+height, 4))
	w.content.WriteString(" cm\n")
	if err := w.element(root, newPaint(), true); err != nil {
		return nil, err
	}
	return &Drawing{
		Width:     width,
		Height:    height,
		Stretch:   stretch,
		Content:   w.content.String(),
		Opacities: w.opacities,
	}, nil
}

// RenderToPDF converts svg to PDF content stream operators positioned inside
// the rectangle (x, y, width, height) specified in 1/1000pt units. Each entry
// of extGStates is a PDF ExtGState dictionary entry of the form
// "/G<n> << /ca <fill> /CA <stroke> >>".
func RenderToPDF(svg string, x, y, width, height int64) (content string, extGStates []string, err error) {
	d, err := Read(svg)
	if err != nil {
		return "", nil, err
	}
	w := float64(width) / 1000.0
	h := float64(height) / 1000.0
	across, up := w/d.Width, h/d.Height
	if !d.Stretch {
		scale := min(across, up)
		across, up = scale, scale
	}
	tx := float64(x)/1000.0 + (w-across*d.Width)/2.0
	ty := float64(y)/1000.0 + (h-up*d.Height)/2.0

	var b strings.Builder
	b.WriteString("q ")
	b.WriteString(FormatNumber(across, 6))
	b.WriteString(" 0 0 ")
	b.WriteString(FormatNumber(up, 6))
	b.WriteByte(' ')
	b.WriteString(FormatNumber(tx, 4))
	b.WriteByte(' ')
	b.WriteString(FormatNumber(ty, 4))
	b.WriteString(" cm\n")
	b.WriteString(d.Content)
	b.WriteString("Q\n")

	if len(d.Opacities) > 0 {
		extGStates = make([]string, len(d.Opacities))
		for i, op := range d.Opacities {
			extGStates[i] = fmt.Sprintf("/G%d << /ca %s /CA %s >>", i, op[0], op[1])
		}
	}
	return b.String(), extGStates, nil
}
