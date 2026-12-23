package svgdraw

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrorKind classifies why an SVG document was rejected.
type ErrorKind int

const (
	// ErrBad reports malformed XML or invalid SVG attribute syntax.
	ErrBad ErrorKind = iota
	// ErrUnsupported reports an SVG feature outside the supported vector subset.
	ErrUnsupported
)

// RefusalError describes why an SVG image could not be read or drawn.
type RefusalError struct {
	Kind   ErrorKind
	Reason string
}

func (e *RefusalError) Error() string {
	return e.Reason
}

func badRefusal(what string) error {
	return &RefusalError{Kind: ErrBad, Reason: what}
}

func unsupportedRefusal(what string) error {
	return &RefusalError{Kind: ErrUnsupported, Reason: what}
}

// FormatNumber formats value for a PDF content stream with at most places
// fractional digits, stripping trailing zeros, a trailing decimal point, and
// negative zero.
func FormatNumber(value float64, places int) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "0"
	}
	text := strconv.FormatFloat(value, 'f', places, 64)
	if strings.ContainsRune(text, '.') {
		text = strings.TrimRight(text, "0")
		text = strings.TrimRight(text, ".")
	}
	if text == "-0" {
		return "0"
	}
	return text
}

type xmlAttr struct {
	key   string
	value string
}

type xmlElement struct {
	name     string
	attrs    []xmlAttr
	children []*xmlElement
}

func (e *xmlElement) attr(name string) (string, bool) {
	for _, a := range e.attrs {
		if a.key == name {
			return strings.TrimSpace(a.value), true
		}
	}
	return "", false
}

// parseTree parses the element hierarchy of an XML document, skipping text,
// comments, CDATA sections, processing instructions, and plain declarations.
func parseTree(text string) (*xmlElement, bool) {
	var open []*xmlElement
	var root *xmlElement
	rest := text
	skipPairs := [3][2]string{
		{"<!--", "-->"},
		{"<![CDATA[", "]]>"},
		{"<?", "?>"},
	}

	for {
		start := strings.IndexByte(rest, '<')
		if start < 0 {
			break
		}
		rest = rest[start:]

		skipped := false
		for _, pair := range skipPairs {
			if inside, ok := strings.CutPrefix(rest, pair[0]); ok {
				end := strings.Index(inside, pair[1])
				if end < 0 {
					return nil, false
				}
				rest = inside[end+len(pair[1]):]
				skipped = true
				break
			}
		}
		if skipped {
			continue
		}

		if decl, ok := strings.CutPrefix(rest, "<!"); ok {
			// A declaration with definitions of its own is not read.
			end := strings.IndexByte(decl, '>')
			if end < 0 || strings.IndexByte(decl[:end], '[') >= 0 {
				return nil, false
			}
			rest = decl[end+1:]
			continue
		}

		var done *xmlElement
		if closing, ok := strings.CutPrefix(rest, "</"); ok {
			end := strings.IndexByte(closing, '>')
			if end < 0 || len(open) == 0 {
				return nil, false
			}
			elem := open[len(open)-1]
			open = open[:len(open)-1]
			if elem.name != strings.TrimRightFunc(closing[:end], unicode.IsSpace) {
				return nil, false
			}
			done = elem
			rest = closing[end+1:]
		} else {
			tag := rest[1:]
			end := strings.IndexFunc(tag, func(r rune) bool {
				return unicode.IsSpace(r) || r == '/' || r == '>'
			})
			if end < 0 {
				return nil, false
			}
			name, at := tag[:end], tag[end:]
			var attrs []xmlAttr
			empty := false
			for {
				at = strings.TrimLeftFunc(at, unicode.IsSpace)
				if after, ok := strings.CutPrefix(at, "/>"); ok {
					at = after
					empty = true
					break
				}
				if after, ok := strings.CutPrefix(at, ">"); ok {
					at = after
					break
				}
				key, value, ok := strings.Cut(at, "=")
				if !ok {
					return nil, false
				}
				key = strings.TrimRightFunc(key, unicode.IsSpace)
				value = strings.TrimLeftFunc(value, unicode.IsSpace)
				if value == "" || (value[0] != '"' && value[0] != '\'') {
					return nil, false
				}
				quote := value[0]
				qend := strings.IndexByte(value[1:], quote)
				if qend < 0 {
					return nil, false
				}
				if key == "" || strings.ContainsFunc(key, func(r rune) bool {
					return unicode.IsSpace(r) || strings.ContainsRune("<>/\"'", r)
				}) {
					return nil, false
				}
				attrs = append(attrs, xmlAttr{key: key, value: value[1 : 1+qend]})
				at = value[qend+2:]
			}
			if name == "" || len(open) >= 64 || (len(open) == 0 && root != nil) {
				return nil, false
			}
			elem := &xmlElement{name: name, attrs: attrs}
			if empty {
				done = elem
			} else {
				open = append(open, elem)
			}
			rest = at
		}

		if done != nil {
			if len(open) > 0 {
				parent := open[len(open)-1]
				parent.children = append(parent.children, done)
			} else {
				root = done
			}
		}
	}

	if len(open) != 0 || root == nil {
		return nil, false
	}
	return root, true
}

// numScanner reads numbers, arc flags, and command letters from an SVG attribute.
type numScanner struct {
	rest string
}

func newNumScanner(text string) numScanner {
	return numScanner{rest: text}
}

func (s *numScanner) more() bool {
	s.rest = strings.TrimLeftFunc(s.rest, func(r rune) bool {
		return r == ',' || (r < utf8.RuneSelf && isASCIIWhitespace(byte(r)))
	})
	return s.rest != ""
}

func (s *numScanner) number() (float64, bool) {
	s.more()
	bytes := s.rest
	digits := func(at int) int {
		for at < len(bytes) && isASCIIDigit(bytes[at]) {
			at++
		}
		return at
	}
	start := 0
	if len(bytes) > 0 && (bytes[0] == '+' || bytes[0] == '-') {
		start = 1
	}
	end := digits(start)
	whole := end - start
	if end < len(bytes) && bytes[end] == '.' {
		end = digits(end + 1)
		if whole == 0 && end == start+1 {
			return 0, false
		}
	} else if whole == 0 {
		return 0, false
	}
	if end < len(bytes) && (bytes[end] == 'e' || bytes[end] == 'E') {
		sign := 0
		if end+1 < len(bytes) && (bytes[end+1] == '+' || bytes[end+1] == '-') {
			sign = 1
		}
		exp := digits(end + 1 + sign)
		// Leave trailing unit suffixes like "em" untouched.
		if exp > end+1+sign {
			end = exp
		}
	}
	value, err := strconv.ParseFloat(s.rest[:end], 64)
	if err != nil || math.IsNaN(value) || math.Abs(value) > 1e9 {
		return 0, false
	}
	s.rest = s.rest[end:]
	return value, true
}

// flag reads one of the two SVG arc flags, which may appear without whitespace.
func (s *numScanner) flag() (bool, bool) {
	s.more()
	if s.rest == "" || (s.rest[0] != '0' && s.rest[0] != '1') {
		return false, false
	}
	set := s.rest[0] == '1'
	s.rest = s.rest[1:]
	return set, true
}

func (s *numScanner) letter() (byte, bool) {
	if s.rest == "" {
		return 0, false
	}
	ch := s.rest[0]
	if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') {
		return 0, false
	}
	s.rest = s.rest[1:]
	return ch, true
}

func (s numScanner) all() ([]float64, bool) {
	var numbers []float64
	for s.more() {
		v, ok := s.number()
		if !ok {
			return nil, false
		}
		numbers = append(numbers, v)
	}
	return numbers, true
}

// parseLength parses an SVG length in user units. whole supplies the basis for percentages.
func parseLength(text string, whole *float64) (float64, error) {
	sc := newNumScanner(text)
	value, ok := sc.number()
	if !ok {
		return 0, badRefusal(fmt.Sprintf("`%s` is not a length", text))
	}
	var scale float64
	switch sc.rest {
	case "", "px":
		scale = 1.0
	case "pt":
		scale = 4.0 / 3.0
	case "in":
		scale = 96.0
	case "mm":
		scale = 96.0 / 25.4
	case "cm":
		scale = 96.0 / 2.54
	case "%":
		if whole == nil {
			return 0, unsupportedRefusal(fmt.Sprintf("the length `%s`", text))
		}
		scale = *whole / 100.0
	default:
		return 0, unsupportedRefusal(fmt.Sprintf("the length `%s`", text))
	}
	return value * scale, nil
}

type namedColor struct {
	name  string
	color [3]uint8
}

var namedColors = [20]namedColor{
	{"black", [3]uint8{0, 0, 0}},
	{"white", [3]uint8{255, 255, 255}},
	{"red", [3]uint8{255, 0, 0}},
	{"green", [3]uint8{0, 128, 0}},
	{"blue", [3]uint8{0, 0, 255}},
	{"yellow", [3]uint8{255, 255, 0}},
	{"cyan", [3]uint8{0, 255, 255}},
	{"aqua", [3]uint8{0, 255, 255}},
	{"magenta", [3]uint8{255, 0, 255}},
	{"fuchsia", [3]uint8{255, 0, 255}},
	{"gray", [3]uint8{128, 128, 128}},
	{"grey", [3]uint8{128, 128, 128}},
	{"silver", [3]uint8{192, 192, 192}},
	{"maroon", [3]uint8{128, 0, 0}},
	{"olive", [3]uint8{128, 128, 0}},
	{"lime", [3]uint8{0, 255, 0}},
	{"navy", [3]uint8{0, 0, 128}},
	{"purple", [3]uint8{128, 0, 128}},
	{"teal", [3]uint8{0, 128, 128}},
	{"orange", [3]uint8{255, 165, 0}},
}

func hexNibble(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func parseColor(text string) ([3]uint8, error) {
	refuse := func() error {
		return unsupportedRefusal(fmt.Sprintf("the colour `%s`", text))
	}
	if hex, ok := strings.CutPrefix(text, "#"); ok {
		switch len(hex) {
		case 3:
			r, okR := hexNibble(hex[0])
			g, okG := hexNibble(hex[1])
			b, okB := hexNibble(hex[2])
			if okR && okG && okB {
				return [3]uint8{r * 17, g * 17, b * 17}, nil
			}
		case 6:
			r0, okR0 := hexNibble(hex[0])
			r1, okR1 := hexNibble(hex[1])
			g0, okG0 := hexNibble(hex[2])
			g1, okG1 := hexNibble(hex[3])
			b0, okB0 := hexNibble(hex[4])
			b1, okB1 := hexNibble(hex[5])
			if okR0 && okR1 && okG0 && okG1 && okB0 && okB1 {
				return [3]uint8{r0*16 + r1, g0*16 + g1, b0*16 + b1}, nil
			}
		}
		return [3]uint8{}, refuse()
	}
	if inner, ok := strings.CutPrefix(text, "rgb("); ok {
		if partsText, ok := strings.CutSuffix(inner, ")"); ok {
			var out [3]uint8
			parts := newNumScanner(partsText)
			for i := range 3 {
				v, ok := parts.number()
				if !ok {
					return [3]uint8{}, refuse()
				}
				if after, pct := strings.CutPrefix(parts.rest, "%"); pct {
					parts.rest = after
					v *= 2.55
				}
				out[i] = uint8(min(max(math.Round(v), 0.0), 255.0))
			}
			if parts.more() {
				return [3]uint8{}, refuse()
			}
			return out, nil
		}
	}
	lower := strings.ToLower(text)
	for _, entry := range namedColors {
		if entry.name == lower {
			return entry.color, nil
		}
	}
	return [3]uint8{}, refuse()
}

// parseShare parses an opacity value between 0 and 1, optionally written as a percentage.
func parseShare(text string) (float64, error) {
	sc := newNumScanner(text)
	value, ok := sc.number()
	if !ok {
		return 0, badRefusal(fmt.Sprintf("`%s` is not an opacity", text))
	}
	switch sc.rest {
	case "":
	case "%":
		value /= 100.0
	default:
		return 0, badRefusal(fmt.Sprintf("`%s` is not an opacity", text))
	}
	return min(max(value, 0.0), 1.0), nil
}

// paint holds inherited painting state for SVG elements.
type paint struct {
	fill          *[3]uint8
	stroke        *[3]uint8
	color         [3]uint8
	strokeWidth   float64
	fillOpacity   float64
	strokeOpacity float64
	evenOdd       bool
	cap           uint8
	join          uint8
	miter         float64
	dashes        []float64
	dashOffset    float64
	hidden        bool
}

var refusedProps = []string{
	"clip-path",
	"mask",
	"filter",
	"marker",
	"marker-start",
	"marker-mid",
	"marker-end",
	"paint-order",
	"vector-effect",
	"mix-blend-mode",
	"isolation",
	"transform-origin",
	"transform-box",
}

func newPaint() paint {
	return paint{
		fill:          new([3]uint8{0, 0, 0}),
		strokeWidth:   1.0,
		fillOpacity:   1.0,
		strokeOpacity: 1.0,
		miter:         4.0,
	}
}

func (p *paint) paintValue(value string) (*[3]uint8, error) {
	switch value {
	case "none", "transparent":
		return nil, nil
	case "currentColor", "currentcolor":
		c := p.color
		return &c, nil
	}
	if strings.HasPrefix(value, "url(") {
		return nil, unsupportedRefusal("a gradient or a pattern")
	}
	c, err := parseColor(value)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func keywordIndex(name, value string, options ...string) (int, error) {
	if idx := slices.Index(options, value); idx >= 0 {
		return idx, nil
	}
	return 0, unsupportedRefusal(fmt.Sprintf("`%s: %s`", name, value))
}

func (p *paint) set(name, value string) error {
	if value == "inherit" {
		return nil
	}
	var err error
	switch name {
	case "fill":
		p.fill, err = p.paintValue(value)
	case "stroke":
		p.stroke, err = p.paintValue(value)
	case "color":
		p.color, err = parseColor(value)
	case "stroke-width":
		p.strokeWidth, err = parseLength(value, nil)
	case "fill-opacity":
		p.fillOpacity, err = parseShare(value)
	case "stroke-opacity":
		p.strokeOpacity, err = parseShare(value)
	case "fill-rule":
		var idx int
		idx, err = keywordIndex(name, value, "nonzero", "evenodd")
		if err == nil {
			p.evenOdd = idx == 1
		}
	case "stroke-linecap":
		var idx int
		idx, err = keywordIndex(name, value, "butt", "round", "square")
		if err == nil {
			p.cap = uint8(idx)
		}
	case "stroke-linejoin":
		var idx int
		idx, err = keywordIndex(name, value, "miter", "round", "bevel")
		if err == nil {
			p.join = uint8(idx)
		}
	case "stroke-miterlimit":
		p.miter, err = parseLength(value, nil)
	case "stroke-dashoffset":
		p.dashOffset, err = parseLength(value, nil)
	case "stroke-dasharray":
		var dashes []float64
		ok := true
		if value != "none" {
			dashes, ok = newNumScanner(value).all()
		}
		if ok {
			for _, d := range dashes {
				if d < 0 {
					ok = false
					break
				}
			}
		}
		if !ok {
			return badRefusal(fmt.Sprintf("`%s` is not a list of dashes", value))
		}
		p.dashes = dashes
	case "visibility":
		var idx int
		idx, err = keywordIndex(name, value, "visible", "hidden", "collapse")
		if err == nil {
			p.hidden = idx != 0
		}
	default:
		if slices.Contains(refusedProps, name) && value != "none" && value != "normal" {
			return unsupportedRefusal(fmt.Sprintf("`%s`", name))
		}
	}
	return err
}

// parseTransforms parses an SVG transform attribute into PDF affine matrices
// in source order.
func parseTransforms(text string) ([][6]float64, error) {
	wrong := func() error {
		return badRefusal(fmt.Sprintf("`%s` is not a transform", text))
	}
	const sep = " ,\t\n\r"
	var matrices [][6]float64
	rest := strings.TrimLeft(text, sep)
	for rest != "" {
		name, after, ok := strings.Cut(rest, "(")
		if !ok {
			return nil, wrong()
		}
		inside, after, ok := strings.Cut(after, ")")
		if !ok {
			return nil, wrong()
		}
		n, ok := newNumScanner(inside).all()
		if !ok {
			return nil, wrong()
		}
		var m [6]float64
		switch strings.TrimSpace(name) {
		case "matrix":
			if len(n) != 6 {
				return nil, wrong()
			}
			m = [6]float64{n[0], n[1], n[2], n[3], n[4], n[5]}
		case "translate":
			switch len(n) {
			case 1:
				m = [6]float64{1, 0, 0, 1, n[0], 0}
			case 2:
				m = [6]float64{1, 0, 0, 1, n[0], n[1]}
			default:
				return nil, wrong()
			}
		case "scale":
			switch len(n) {
			case 1:
				m = [6]float64{n[0], 0, 0, n[0], 0, 0}
			case 2:
				m = [6]float64{n[0], 0, 0, n[1], 0, 0}
			default:
				return nil, wrong()
			}
		case "rotate":
			switch len(n) {
			case 1:
				sin, cos := math.Sincos(n[0] * math.Pi / 180.0)
				m = [6]float64{cos, sin, -sin, cos, 0, 0}
			case 3:
				sin, cos := math.Sincos(n[0] * math.Pi / 180.0)
				x, y := n[1], n[2]
				m = [6]float64{cos, sin, -sin, cos, x - cos*x + sin*y, y - sin*x - cos*y}
			default:
				return nil, wrong()
			}
		case "skewX":
			if len(n) != 1 {
				return nil, wrong()
			}
			t := math.Tan(n[0] * math.Pi / 180.0)
			if math.IsNaN(t) || math.IsInf(t, 0) || math.Abs(t) > 1e6 {
				return nil, wrong()
			}
			m = [6]float64{1, 0, t, 1, 0, 0}
		case "skewY":
			if len(n) != 1 {
				return nil, wrong()
			}
			t := math.Tan(n[0] * math.Pi / 180.0)
			if math.IsNaN(t) || math.IsInf(t, 0) || math.Abs(t) > 1e6 {
				return nil, wrong()
			}
			m = [6]float64{1, t, 0, 1, 0, 0}
		default:
			return nil, wrong()
		}
		matrices = append(matrices, m)
		rest = strings.TrimLeft(after, sep)
	}
	return matrices, nil
}
