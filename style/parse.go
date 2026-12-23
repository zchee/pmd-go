package style

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/zchee/pmd-go/parser"
)

type declKind uint8

const (
	declFontFamily declKind = iota
	declFontSize
	declFontWeight
	declItalic
	declFeatures
	declLineHeightNumber
	declLineHeightLength
	declColor
	declDirection
	declTextAlign
	declTextIndent
	declDecoration
	declOrphans
	declWidows
	declListStyle
	declNumberDecimal
	declNumberGroup
	declNumberMinus
	declBackground
	declMargin
	declPadding
	declBorder
	declWidth
	declHeight
	declBreakBefore
	declBreakAfter
	declBreakInsideAvoid
	declPageLabel
	declColumnCount
	declColumnGap
	declColumnBalance
	declColumnSpanAll
)

type decl struct {
	kind        declKind
	side        side
	fontFamily  []string
	length      length
	hasLength   bool
	weight      uint16
	flag        bool
	through     bool
	features    []Feature
	scaled      int64
	color       RGB
	hasColor    bool
	direction   Direction
	textAlign   TextAlign
	count       uint32
	listStyle   ListStyle
	text        string
	borderWidth length
	hasBorder   bool
	brk         Break
	pageLabel   PageLabel
}

// compound is one simple selector such as h1, .cover, #top, or h1.cover.
type compound struct {
	name    string
	hasName bool
	id      string
	hasID   bool
	classes []string
}

type rule struct {
	// selector holds compounds joined by the descendant combinator, outermost first.
	selector    []compound
	specificity [3]uint32 // ids, classes, types
	decls       []decl
}

var allSides = [4]side{sideTop, sideBottom, sideStart, sideEnd}

type rawDecl struct {
	property string
	value    string
	at       int
}

type nestedRule struct {
	name  string
	at    int
	decls []rawDecl
}

type parseFail struct {
	at      int
	code    string
	message string
}

func badStyle(at int, message string) *parseFail {
	return &parseFail{at: at, code: "bad-style", message: message}
}

type cssParser struct {
	src       string
	pos       int
	firstLine int
}

func parseInto(sheet *Stylesheet, src string, firstLine int) error {
	p := &cssParser{
		src:       src,
		firstLine: firstLine,
	}
	if fail := p.parseSheet(sheet); fail != nil {
		offset := min(fail.at, len(src))
		line := firstLine + strings.Count(src[:offset], "\n")
		return parser.NewError(line, fail.code, fail.message)
	}
	return nil
}

func (p *cssParser) lineAt(at int) int {
	return p.firstLine + strings.Count(p.src[:at], "\n")
}

func (p *cssParser) rest() string {
	return p.src[p.pos:]
}

func (p *cssParser) skip() *parseFail {
	for {
		rest := p.rest()
		trimmed := strings.TrimLeftFunc(rest, unicode.IsSpace)
		p.pos += len(rest) - len(trimmed)
		if !strings.HasPrefix(trimmed, "/*") {
			return nil
		}
		end := strings.Index(trimmed, "*/")
		if end < 0 {
			return badStyle(p.pos, "comment is never closed")
		}
		p.pos += end + 2
	}
}

func (p *cssParser) parseSheet(sheet *Stylesheet) *parseFail {
	for {
		if fail := p.skip(); fail != nil {
			return fail
		}
		if len(p.rest()) == 0 {
			return nil
		}
		start := p.pos
		open := strings.IndexByte(p.rest(), '{')
		if open < 0 {
			return badStyle(start, "expected a rule: `selector { ... }`")
		}
		prelude := strings.TrimSpace(p.rest()[:open])
		if strings.ContainsAny(prelude, "};") {
			return badStyle(start, "expected a rule: `selector { ... }`")
		}
		p.pos += open + 1

		var atRule []string
		isAt := false
		if after, ok := strings.CutPrefix(prelude, "@"); ok {
			isAt = true
			atRule = splitASCIIWhitespace(after)
		}
		isPage := isAt && len(atRule) > 0 && (atRule[0] == "page" || (len(atRule) == 1 && atRule[0] == "page:first"))
		decls, boxes, fail := p.parseBlock(isPage)
		if fail != nil {
			return fail
		}

		if isAt {
			var target *[6]*MarginBox
			switch {
			case len(atRule) == 1 && atRule[0] == "font-face":
				face, fail := parseFontFace(decls, p.lineAt(start), start)
				if fail != nil {
					return fail
				}
				sheet.Fonts = append(sheet.Fonts, face)
				continue
			case len(atRule) == 1 && atRule[0] == "page":
				if fail := parsePage(&sheet.Page, decls); fail != nil {
					return fail
				}
				target = &sheet.marginBoxes
			case (len(atRule) == 2 && atRule[0] == "page" && atRule[1] == ":first") ||
				(len(atRule) == 1 && atRule[0] == "page:first"):
				if len(decls) > 0 {
					return badStyle(decls[0].at, fmt.Sprintf("`@page :first` holds margin boxes only, not `%s`", decls[0].property))
				}
				target = &sheet.firstPageBoxes
			default:
				return badStyle(start, fmt.Sprintf("unknown rule `%s`", prelude))
			}
			for _, box := range boxes {
				pos, parsed, fail := parseMarginBox(box.name, box.at, box.decls, p.lineAt(box.at))
				if fail != nil {
					return fail
				}
				target[pos] = parsed
			}
			continue
		}

		var parsed []decl
		for _, d := range decls {
			expanded, err := parseDeclaration(d.property, d.value)
			if err != nil {
				return badStyle(d.at, err.Error())
			}
			parsed = append(parsed, expanded...)
		}
		for selText := range strings.SplitSeq(prelude, ",") {
			sel, err := parseSelector(strings.TrimSpace(selText))
			if err != nil {
				return badStyle(start, err.Error())
			}
			var spec [3]uint32
			for _, c := range sel {
				if c.hasID {
					spec[0]++
				}
				spec[1] += uint32(len(c.classes))
				if c.hasName {
					spec[2]++
				}
			}
			sheet.rules = append(sheet.rules, rule{
				selector:    sel,
				specificity: spec,
				decls:       parsed,
			})
		}
	}
}

func (p *cssParser) parseBlock(allowNested bool) ([]rawDecl, []nestedRule, *parseFail) {
	var decls []rawDecl
	var nested []nestedRule
	for {
		if fail := p.skip(); fail != nil {
			return nil, nil, fail
		}
		rest := p.rest()
		at := p.pos
		if len(rest) == 0 {
			return nil, nil, badStyle(at, "rule is never closed")
		}
		if rest[0] == '}' {
			p.pos++
			return decls, nested, nil
		}
		if rest[0] == '@' {
			if !allowNested {
				return nil, nil, badStyle(at, "only `@page` may hold another rule")
			}
			open := strings.IndexAny(rest, "{;}")
			if open < 0 || rest[open] != '{' {
				return nil, nil, badStyle(at, "expected `@name { ... }`")
			}
			p.pos += open + 1
			inner, _, fail := p.parseBlock(false)
			if fail != nil {
				return nil, nil, fail
			}
			nested = append(nested, nestedRule{
				name:  strings.TrimSpace(rest[1:open]),
				at:    at,
				decls: inner,
			})
			continue
		}
		colon := strings.IndexAny(rest, ":;{}")
		if colon < 0 || rest[colon] != ':' {
			return nil, nil, badStyle(at, "expected `property: value;`")
		}
		property := strings.TrimSpace(rest[:colon])
		// The value runs to the next ';' or '}' outside double quotes.
		afterColon := rest[colon+1:]
		quoted := false
		end := -1
		for i := range len(afterColon) {
			b := afterColon[i]
			if b == '"' {
				quoted = !quoted
			}
			if !quoted && (b == ';' || b == '}') {
				end = i
				break
			}
		}
		if end < 0 {
			return nil, nil, badStyle(at, "rule is never closed")
		}
		value := strings.TrimSpace(afterColon[:end])
		if len(value) == 0 {
			return nil, nil, badStyle(at, fmt.Sprintf("`%s` has no value", property))
		}
		decls = append(decls, rawDecl{
			property: property,
			value:    value,
			at:       at,
		})
		p.pos += colon + 1 + end
		if p.pos < len(p.src) && p.src[p.pos] == ';' {
			p.pos++
		}
	}
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func splitASCIIWhitespace(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		for i < len(s) && isASCIIWhitespace(s[i]) {
			i++
		}
		if i == len(s) {
			break
		}
		j := i
		for j < len(s) && !isASCIIWhitespace(s[j]) {
			j++
		}
		out = append(out, s[i:j])
		i = j
	}
	return out
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlnum(b byte) bool {
	return isASCIIAlpha(b) || isASCIIDigit(b)
}

func isASCIIHexDigit(b byte) bool {
	return isASCIIDigit(b) || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isName(s string, firstLower bool) bool {
	if len(s) == 0 {
		return false
	}
	first := s[0]
	if firstLower {
		if first < 'a' || first > 'z' {
			return false
		}
	} else if !isASCIIAlnum(first) && first != '_' {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !isASCIIAlnum(b) && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

func parseSelector(text string) ([]compound, error) {
	parts := splitASCIIWhitespace(text)
	if len(parts) == 0 {
		return nil, fmt.Errorf("a rule needs a selector")
	}
	out := make([]compound, 0, len(parts))
	for _, part := range parts {
		var c compound
		first := strings.IndexAny(part, ".#")
		if first < 0 {
			first = len(part)
		}
		if first > 0 {
			name := part[:first]
			if !isName(name, true) {
				return nil, fmt.Errorf("`%s` is not a supported selector", part)
			}
			c.name = name
			c.hasName = true
		}
		rest := part[first:]
		for len(rest) > 0 {
			end := strings.IndexAny(rest[1:], ".#")
			if end < 0 {
				end = len(rest)
			} else {
				end++
			}
			piece, tail := rest[:end], rest[end:]
			name := piece[1:]
			if !isName(name, false) {
				return nil, fmt.Errorf("`%s` is not a supported selector", part)
			}
			if piece[0] == '#' {
				if c.hasID {
					return nil, fmt.Errorf("`%s` has two ids", part)
				}
				c.id = name
				c.hasID = true
			} else {
				c.classes = append(c.classes, name)
			}
			rest = tail
		}
		out = append(out, c)
	}
	return out, nil
}

// parseNumber parses a decimal number with at most four decimal places, scaled
// by Scale, returning the scaled value and trailing suffix.
func parseNumber(s string) (int64, string, bool) {
	digits, negative := strings.CutPrefix(s, "-")
	wholeLen := 0
	for wholeLen < len(digits) && isASCIIDigit(digits[wholeLen]) {
		wholeLen++
	}
	rest := digits[wholeLen:]
	frac := ""
	if after, ok := strings.CutPrefix(rest, "."); ok {
		fracLen := 0
		for fracLen < len(after) && isASCIIDigit(after[fracLen]) {
			fracLen++
		}
		if fracLen == 0 {
			return 0, "", false
		}
		frac = after[:fracLen]
		rest = after[fracLen:]
	}
	if wholeLen == 0 || wholeLen > 9 || len(frac) > 4 {
		return 0, "", false
	}
	whole, err := strconv.ParseInt(digits[:wholeLen], 10, 64)
	if err != nil {
		return 0, "", false
	}
	var fracVal int64
	for i := range 4 {
		fracVal *= 10
		if i < len(frac) {
			fracVal += int64(frac[i] - '0')
		}
	}
	value := whole*Scale + fracVal
	if negative {
		value = -value
	}
	return value, rest, true
}

func parseLength(s string, allowPercent bool) (length, error) {
	scaled, suffix, ok := parseNumber(s)
	if !ok {
		return length{}, fmt.Errorf("`%s` is not a length", s)
	}
	var u unit
	switch {
	case suffix == "pt":
		u = unitPt
	case suffix == "in":
		u = unitIn
	case suffix == "px":
		u = unitPx
	case suffix == "mm":
		u = unitMm
	case suffix == "cm":
		u = unitCm
	case suffix == "em":
		u = unitEm
	case suffix == "%" && allowPercent:
		u = unitPercent
	case suffix == "" && scaled == 0:
		u = unitPt
	default:
		return length{}, fmt.Errorf("`%s` is not a length this property accepts", s)
	}
	return length{scaled: scaled, unit: u}, nil
}

func parsePositive(s string, allowPercent bool) (length, error) {
	l, err := parseLength(s, allowPercent)
	if err != nil {
		return length{}, err
	}
	if l.scaled < 0 {
		return length{}, fmt.Errorf("`%s` may not be negative", s)
	}
	return l, nil
}

func parseColor(s string) (RGB, error) {
	bad := func() error {
		return fmt.Errorf("`%s` is not a colour; write `#rgb` or `#rrggbb`", s)
	}
	hex, ok := strings.CutPrefix(s, "#")
	if !ok {
		return RGB{}, bad()
	}
	for i := range len(hex) {
		if !isASCIIHexDigit(hex[i]) {
			return RGB{}, bad()
		}
	}
	switch len(hex) {
	case 3:
		return RGB{
			hexNibble(hex[0]) * 17,
			hexNibble(hex[1]) * 17,
			hexNibble(hex[2]) * 17,
		}, nil
	case 6:
		return RGB{
			(hexNibble(hex[0]) << 4) | hexNibble(hex[1]),
			(hexNibble(hex[2]) << 4) | hexNibble(hex[3]),
			(hexNibble(hex[4]) << 4) | hexNibble(hex[5]),
		}, nil
	default:
		return RGB{}, bad()
	}
}

func hexNibble(b byte) uint8 {
	switch {
	case b >= '0' && b <= '9':
		return b - '0'
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10
	default:
		return b - 'A' + 10
	}
}

func unquote(s string) (string, bool) {
	after, ok := strings.CutPrefix(s, `"`)
	if !ok {
		return "", false
	}
	inner, ok := strings.CutSuffix(after, `"`)
	if !ok || len(inner) == 0 || strings.ContainsAny(inner, `"\`) {
		return "", false
	}
	return inner, true
}

func parseNumberMark(s string) (string, bool) {
	mark, ok := unquote(s)
	if !ok {
		return "", false
	}
	for _, r := range mark {
		if unicode.IsNumber(r) || unicode.IsControl(r) {
			return "", false
		}
	}
	return mark, true
}

type option[T any] struct {
	name  string
	value T
}

func parseKeyword[T any](s, property string, options []option[T]) (T, error) {
	for _, opt := range options {
		if opt.name == s {
			return opt.value, nil
		}
	}
	names := make([]string, len(options))
	for i, opt := range options {
		names[i] = opt.name
	}
	var zero T
	return zero, fmt.Errorf("`%s` must be one of: %s", property, strings.Join(names, ", "))
}

func parseWeight(s string) (uint16, error) {
	switch s {
	case "normal":
		return 400, nil
	case "bold":
		return 700, nil
	}
	if len(s) == 3 && isASCIIDigit(s[0]) && isASCIIDigit(s[1]) && isASCIIDigit(s[2]) {
		w := uint16(s[0]-'0')*100 + uint16(s[1]-'0')*10 + uint16(s[2]-'0')
		if w >= 100 && w <= 900 && w%100 == 0 {
			return w, nil
		}
	}
	return 0, fmt.Errorf("`%s` is not a font weight; use 100 to 900 in hundreds", s)
}

func parseBorder(s string) (width length, color RGB, present bool, err error) {
	if s == "none" {
		return length{}, RGB{}, false, nil
	}
	parts := splitASCIIWhitespace(s)
	if len(parts) != 3 || parts[1] != "solid" {
		return length{}, RGB{}, false, fmt.Errorf("`%s` is not a border; write `none` or `<length> solid <colour>`", s)
	}
	w, err := parsePositive(parts[0], false)
	if err != nil {
		return length{}, RGB{}, false, err
	}
	c, err := parseColor(parts[2])
	if err != nil {
		return length{}, RGB{}, false, err
	}
	return w, c, true, nil
}

func sideOf(suffix string) (side, bool) {
	switch suffix {
	case "top":
		return sideTop, true
	case "bottom":
		return sideBottom, true
	case "inline-start":
		return sideStart, true
	case "inline-end":
		return sideEnd, true
	default:
		return 0, false
	}
}

func parseMarginValue(s string, edge side) (length, bool, error) {
	if s == "auto" {
		if edge == sideStart || edge == sideEnd {
			return length{}, false, nil
		}
		return length{}, false, fmt.Errorf("only start and end margins may be `auto`")
	}
	l, err := parseLength(s, false)
	if err != nil {
		return length{}, false, err
	}
	return l, true, nil
}

func parsePair(s, property string) (string, string, error) {
	parts := splitASCIIWhitespace(s)
	switch len(parts) {
	case 1:
		return parts[0], parts[0], nil
	case 2:
		return parts[0], parts[1], nil
	default:
		return "", "", fmt.Errorf("`%s` takes one or two values: all sides, or top and bottom then start and end", property)
	}
}

func parseFeatures(s string) ([]Feature, error) {
	if s == "normal" {
		return nil, nil
	}
	var out []Feature
	for item := range strings.SplitSeq(s, ",") {
		parts := splitASCIIWhitespace(item)
		if len(parts) == 0 {
			return nil, fmt.Errorf("`%s` is not a feature; write a four-letter tag in quotes", strings.TrimSpace(item))
		}
		tag, ok := unquote(parts[0])
		if !ok || len(tag) != 4 || !isASCII(tag) {
			return nil, fmt.Errorf("`%s` is not a feature; write a four-letter tag in quotes", strings.TrimSpace(item))
		}
		var value uint32
		switch len(parts) {
		case 1:
			value = 1
		case 2:
			switch parts[1] {
			case "on":
				value = 1
			case "off":
				value = 0
			default:
				parsed, err := strconv.ParseUint(parts[1], 10, 32)
				if err != nil {
					return nil, fmt.Errorf("`%s` is not a feature value", parts[1])
				}
				value = uint32(parsed)
			}
		default:
			return nil, fmt.Errorf("`%s` has too many parts", strings.TrimSpace(item))
		}
		var tagBytes [4]byte
		copy(tagBytes[:], tag)
		out = append(out, Feature{Tag: tagBytes, Value: value})
	}
	return slices.Clip(out), nil
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func parseCount(s, property string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("`%s` must be a whole number of at least 1", property)
	}
	return uint32(n), nil
}

var breakOptions = []option[Break]{
	{"auto", BreakAuto},
	{"page", BreakPage},
	{"column", BreakColumn},
	{"avoid", BreakAvoid},
}

var directionOptions = []option[Direction]{
	{"ltr", DirectionLTR},
	{"rtl", DirectionRTL},
}

var alignOptions = []option[TextAlign]{
	{"start", AlignStart},
	{"end", AlignEnd},
	{"center", AlignCenter},
	{"justify", AlignJustify},
}

var listStyleOptions = []option[ListStyle]{
	{"disc", ListDisc},
	{"decimal", ListDecimal},
	{"none", ListNone},
}

var fontStyleOptions = []option[bool]{
	{"normal", false},
	{"italic", true},
}

var columnFillOptions = []option[bool]{
	{"balance", true},
	{"auto", false},
}

var columnSpanOptions = []option[bool]{
	{"none", false},
	{"all", true},
}

var breakInsideOptions = []option[bool]{
	{"auto", false},
	{"avoid", true},
}

var counterStyleOptions = []option[CounterStyle]{
	{"decimal", CounterDecimal},
	{"lower-roman", CounterLowerRoman},
	{"upper-roman", CounterUpperRoman},
}

func parseDeclaration(property, value string) ([]decl, error) {
	switch property {
	case "font-family":
		parts := strings.Split(value, ",")
		names := make([]string, len(parts))
		for i, part := range parts {
			name, ok := unquote(strings.TrimSpace(part))
			if !ok {
				return nil, fmt.Errorf("`font-family` is a list of quoted names")
			}
			names[i] = name
		}
		return []decl{{kind: declFontFamily, fontFamily: slices.Clip(names)}}, nil
	case "font-size":
		l, err := parsePositive(value, true)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declFontSize, length: l}}, nil
	case "font-weight":
		w, err := parseWeight(value)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declFontWeight, weight: w}}, nil
	case "font-style":
		italic, err := parseKeyword(value, property, fontStyleOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declItalic, flag: italic}}, nil
	case "font-feature-settings":
		feats, err := parseFeatures(value)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declFeatures, features: feats}}, nil
	case "line-height":
		if scaled, suffix, ok := parseNumber(value); ok && suffix == "" && scaled >= 0 {
			return []decl{{kind: declLineHeightNumber, scaled: scaled}}, nil
		}
		l, err := parsePositive(value, false)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declLineHeightLength, length: l}}, nil
	case "color":
		c, err := parseColor(value)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declColor, color: c}}, nil
	case "direction":
		dir, err := parseKeyword(value, property, directionOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declDirection, direction: dir}}, nil
	case "text-align":
		al, err := parseKeyword(value, property, alignOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declTextAlign, textAlign: al}}, nil
	case "text-indent":
		l, err := parseLength(value, false)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declTextIndent, length: l}}, nil
	case "text-decoration":
		words := splitASCIIWhitespace(value)
		var under, through bool
		switch {
		case len(words) == 1 && words[0] == "none":
		case len(words) == 1 && words[0] == "underline":
			under = true
		case len(words) == 1 && words[0] == "line-through":
			through = true
		case len(words) == 2 &&
			((words[0] == "underline" && words[1] == "line-through") ||
				(words[0] == "line-through" && words[1] == "underline")):
			under, through = true, true
		default:
			return nil, fmt.Errorf("`text-decoration` must be `none`, or `underline`, `line-through` or the two")
		}
		return []decl{{kind: declDecoration, flag: under, through: through}}, nil
	case "orphans":
		n, err := parseCount(value, property)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declOrphans, count: n}}, nil
	case "widows":
		n, err := parseCount(value, property)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declWidows, count: n}}, nil
	case "list-style-type":
		ls, err := parseKeyword(value, property, listStyleOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declListStyle, listStyle: ls}}, nil
	case "number-decimal", "number-minus", "number-group":
		var mark string
		if value == "none" && property == "number-group" {
			mark = ""
		} else {
			var ok bool
			mark, ok = parseNumberMark(value)
			if !ok {
				return nil, fmt.Errorf("`%s` is a quoted mark with no digit in it", property)
			}
		}
		switch property {
		case "number-decimal":
			return []decl{{kind: declNumberDecimal, text: mark}}, nil
		case "number-minus":
			return []decl{{kind: declNumberMinus, text: mark}}, nil
		default:
			return []decl{{kind: declNumberGroup, text: mark}}, nil
		}
	case "background-color":
		if value == "transparent" {
			return []decl{{kind: declBackground}}, nil
		}
		c, err := parseColor(value)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declBackground, color: c, hasColor: true}}, nil
	case "width":
		if value == "auto" {
			return []decl{{kind: declWidth}}, nil
		}
		l, err := parsePositive(value, true)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declWidth, length: l, hasLength: true}}, nil
	case "height":
		if value == "auto" {
			return []decl{{kind: declHeight}}, nil
		}
		l, err := parsePositive(value, false)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declHeight, length: l, hasLength: true}}, nil
	case "page-label":
		label, err := parsePageLabel(value)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declPageLabel, pageLabel: label}}, nil
	case "column-count":
		n, err := parseCount(value, property)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declColumnCount, count: n}}, nil
	case "column-gap":
		if value == "normal" {
			return []decl{{kind: declColumnGap}}, nil
		}
		l, err := parsePositive(value, false)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declColumnGap, length: l, hasLength: true}}, nil
	case "column-fill":
		bal, err := parseKeyword(value, property, columnFillOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declColumnBalance, flag: bal}}, nil
	case "column-span":
		all, err := parseKeyword(value, property, columnSpanOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declColumnSpanAll, flag: all}}, nil
	case "break-before":
		b, err := parseKeyword(value, property, breakOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declBreakBefore, brk: b}}, nil
	case "break-after":
		b, err := parseKeyword(value, property, breakOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declBreakAfter, brk: b}}, nil
	case "break-inside":
		avoid, err := parseKeyword(value, property, breakInsideOptions)
		if err != nil {
			return nil, err
		}
		return []decl{{kind: declBreakInsideAvoid, flag: avoid}}, nil
	case "margin":
		vertical, horizontal, err := parsePair(value, property)
		if err != nil {
			return nil, err
		}
		out := make([]decl, 4)
		for i, edge := range allSides {
			raw := vertical
			if edge == sideStart || edge == sideEnd {
				raw = horizontal
			}
			l, has, err := parseMarginValue(raw, edge)
			if err != nil {
				return nil, err
			}
			out[i] = decl{kind: declMargin, side: edge, length: l, hasLength: has}
		}
		return out, nil
	case "padding":
		vertical, horizontal, err := parsePair(value, property)
		if err != nil {
			return nil, err
		}
		v, err := parsePositive(vertical, false)
		if err != nil {
			return nil, err
		}
		h, err := parsePositive(horizontal, false)
		if err != nil {
			return nil, err
		}
		return []decl{
			{kind: declPadding, side: sideTop, length: v},
			{kind: declPadding, side: sideBottom, length: v},
			{kind: declPadding, side: sideStart, length: h},
			{kind: declPadding, side: sideEnd, length: h},
		}, nil
	case "border":
		w, c, has, err := parseBorder(value)
		if err != nil {
			return nil, err
		}
		out := make([]decl, 4)
		for i, edge := range allSides {
			out[i] = decl{kind: declBorder, side: edge, borderWidth: w, color: c, hasBorder: has}
		}
		return out, nil
	default:
		group, suffix, ok := strings.Cut(property, "-")
		if !ok {
			return nil, fmt.Errorf("unknown property `%s`", property)
		}
		edge, ok := sideOf(suffix)
		if !ok {
			return nil, fmt.Errorf("unknown property `%s`", property)
		}
		switch group {
		case "margin":
			l, has, err := parseMarginValue(value, edge)
			if err != nil {
				return nil, err
			}
			return []decl{{kind: declMargin, side: edge, length: l, hasLength: has}}, nil
		case "padding":
			l, err := parsePositive(value, false)
			if err != nil {
				return nil, err
			}
			return []decl{{kind: declPadding, side: edge, length: l}}, nil
		case "border":
			w, c, has, err := parseBorder(value)
			if err != nil {
				return nil, err
			}
			return []decl{{kind: declBorder, side: edge, borderWidth: w, color: c, hasBorder: has}}, nil
		default:
			return nil, fmt.Errorf("unknown property `%s`", property)
		}
	}
}

func parsePageLabel(value string) (PageLabel, error) {
	words := splitASCIIWhitespace(value)
	first := ""
	if len(words) > 0 {
		first = words[0]
	}
	style, err := parseKeyword(first, "page-label", counterStyleOptions)
	if err != nil {
		return PageLabel{}, err
	}
	start := uint64(1)
	if len(words) >= 2 {
		word := words[1]
		if !isAllASCIIDigits(word) {
			return PageLabel{}, fmt.Errorf("`%s` is not a page number from 1 to 999999", word)
		}
		n, err := strconv.ParseUint(word, 10, 64)
		if err != nil || n < 1 || n > 999_999 {
			return PageLabel{}, fmt.Errorf("`%s` is not a page number from 1 to 999999", word)
		}
		start = n
	}
	if len(words) > 2 {
		return PageLabel{}, fmt.Errorf("`page-label` takes a style and at most one number")
	}
	return PageLabel{Style: style, Start: start}, nil
}

func isAllASCIIDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	return true
}

func parseContent(value string) ([]ContentPart, error) {
	if value == "none" {
		return nil, nil
	}
	var parts []ContentPart
	rest := value
	for len(rest) > 0 {
		var after string
		switch {
		case strings.HasPrefix(rest, `"`):
			var text string
			var ok bool
			text, after, ok = strings.Cut(rest[1:], `"`)
			if !ok {
				return nil, fmt.Errorf("a string in `content` is never closed")
			}
			if strings.ContainsAny(text, "\\\n") {
				return nil, fmt.Errorf("a string in `content` may not hold a backslash or a line end")
			}
			if strings.ContainsFunc(text, unicode.IsControl) {
				return nil, fmt.Errorf("a string in `content` may not hold a control character")
			}
			parts = append(parts, ContentPart{Kind: ContentText, Text: text})
		case strings.HasPrefix(rest, "counter("):
			var args string
			var ok bool
			args, after, ok = strings.Cut(rest[len("counter("):], ")")
			if !ok {
				return nil, fmt.Errorf("`counter(` is never closed")
			}
			var name string
			var cs CounterStyle
			var hasStyle bool
			if n, st, hasComma := strings.Cut(args, ","); hasComma {
				name = strings.TrimSpace(n)
				parsed, err := parseKeyword(strings.TrimSpace(st), "counter", counterStyleOptions)
				if err != nil {
					return nil, err
				}
				cs = parsed
				hasStyle = true
			} else {
				name = strings.TrimSpace(args)
			}
			switch name {
			case "page":
				parts = append(parts, ContentPart{Kind: ContentPage, Style: cs, HasStyle: hasStyle})
			case "pages":
				parts = append(parts, ContentPart{Kind: ContentPages, Style: cs, HasStyle: hasStyle})
			default:
				return nil, fmt.Errorf("unknown counter `%s`: use `page` or `pages`", name)
			}
		case strings.HasPrefix(rest, "meta("):
			var key string
			var ok bool
			key, after, ok = strings.Cut(rest[len("meta("):], ")")
			if !ok {
				return nil, fmt.Errorf("`meta(` is never closed")
			}
			key = strings.TrimSpace(key)
			if len(key) == 0 || strings.ContainsFunc(key, func(r rune) bool {
				return unicode.IsSpace(r) || r == ':'
			}) {
				return nil, fmt.Errorf("`%s` is not a meta key", key)
			}
			parts = append(parts, ContentPart{Kind: ContentMeta, Key: key})
		default:
			return nil, fmt.Errorf("`content` is `none`, or strings, `counter(...)` and `meta(...)`, not `%s`", rest)
		}
		if len(after) > 0 && !isASCIIWhitespace(after[0]) {
			return nil, fmt.Errorf("the parts of `content` are separated by spaces")
		}
		rest = strings.TrimLeftFunc(after, unicode.IsSpace)
	}
	return parts, nil
}

func parseMarginBox(name string, at int, decls []rawDecl, line int) (MarginPosition, *MarginBox, *parseFail) {
	pos, ok := marginPositionNamed(name)
	if !ok {
		return 0, nil, badStyle(at, fmt.Sprintf("unknown margin box `@%s`", name))
	}
	var parts []ContentPart
	hasContent := false
	var parsed []decl
	for _, d := range decls {
		switch d.property {
		case "content":
			c, err := parseContent(d.value)
			if err != nil {
				return 0, nil, badStyle(d.at, err.Error())
			}
			parts = c
			hasContent = true
		case "font-family", "font-size", "font-weight", "font-style",
			"font-feature-settings", "line-height", "color", "text-decoration":
			expanded, err := parseDeclaration(d.property, d.value)
			if err != nil {
				return 0, nil, badStyle(d.at, err.Error())
			}
			parsed = append(parsed, expanded...)
		default:
			return 0, nil, badStyle(d.at, fmt.Sprintf("`%s` may not be set on a margin box", d.property))
		}
	}
	if !hasContent {
		return 0, nil, badStyle(at, fmt.Sprintf("`@%s` needs `content`", name))
	}
	return pos, &MarginBox{
		Line:    line,
		Content: parts,
		decls:   parsed,
	}, nil
}

func parseFontFace(decls []rawDecl, line, at int) (FontFace, *parseFail) {
	var family, asset string
	hasFamily, hasAsset := false, false
	weight := uint16(400)
	italic := false
	for _, d := range decls {
		switch d.property {
		case "font-family":
			name, ok := unquote(d.value)
			if !ok {
				return FontFace{}, badStyle(d.at, "`font-family` is one quoted name")
			}
			family = name
			hasFamily = true
		case "src":
			id, ok := strings.CutPrefix(d.value, "url(asset:")
			if ok {
				id, ok = strings.CutSuffix(id, ")")
			}
			if !ok || len(id) == 0 {
				return FontFace{}, badStyle(d.at, "`src` must be `url(asset:<id>)`")
			}
			asset = id
			hasAsset = true
		case "font-weight":
			w, err := parseWeight(d.value)
			if err != nil {
				return FontFace{}, badStyle(d.at, err.Error())
			}
			weight = w
		case "font-style":
			it, err := parseKeyword(d.value, d.property, fontStyleOptions)
			if err != nil {
				return FontFace{}, badStyle(d.at, err.Error())
			}
			italic = it
		default:
			return FontFace{}, badStyle(d.at, fmt.Sprintf("unknown property `%s` in `@font-face`", d.property))
		}
	}
	if !hasFamily || !hasAsset {
		return FontFace{}, badStyle(at, "`@font-face` needs `font-family` and `src`")
	}
	return FontFace{
		Line:   line,
		Family: family,
		Asset:  asset,
		Weight: weight,
		Italic: italic,
	}, nil
}

func parsePage(page *Page, decls []rawDecl) *parseFail {
	fixed := func(s string) (Units, error) {
		l, err := parsePositive(s, false)
		if err != nil {
			return 0, err
		}
		if l.unit == unitEm {
			return 0, fmt.Errorf("page lengths may not use `em`")
		}
		return l.resolve(0, 0), nil
	}
	for _, d := range decls {
		parts := splitASCIIWhitespace(d.value)
		switch d.property {
		case "size":
			sizeParts := parts
			landscape := false
			if len(parts) > 1 && parts[len(parts)-1] == "landscape" {
				sizeParts = parts[:len(parts)-1]
				landscape = true
			}
			var w, h Units
			var errW, errH error
			switch len(sizeParts) {
			case 1:
				switch sizeParts[0] {
				case "A4":
					w, errW = fixed("210mm")
					h, errH = fixed("297mm")
				case "A5":
					w, errW = fixed("148mm")
					h, errH = fixed("210mm")
				case "letter":
					w, errW = fixed("8.5in")
					h, errH = fixed("11in")
				case "legal":
					w, errW = fixed("8.5in")
					h, errH = fixed("14in")
				default:
					return badStyle(d.at, "`size` is `A4`, `A5`, `letter`, `legal` or two lengths")
				}
			case 2:
				w, errW = fixed(sizeParts[0])
				h, errH = fixed(sizeParts[1])
			default:
				return badStyle(d.at, "`size` is `A4`, `A5`, `letter`, `legal` or two lengths")
			}
			if errW != nil {
				return badStyle(d.at, errW.Error())
			}
			if errH != nil {
				return badStyle(d.at, errH.Error())
			}
			if landscape {
				w, h = h, w
			}
			page.Width, page.Height = w, h
		case "margin":
			vals := make([]Units, len(parts))
			for i, part := range parts {
				v, err := fixed(part)
				if err != nil {
					return badStyle(d.at, err.Error())
				}
				vals[i] = v
			}
			// CSS order: top, right, bottom, left.
			switch len(vals) {
			case 1:
				page.MarginTop, page.MarginRight, page.MarginBottom, page.MarginLeft = vals[0], vals[0], vals[0], vals[0]
			case 2:
				page.MarginTop, page.MarginRight, page.MarginBottom, page.MarginLeft = vals[0], vals[1], vals[0], vals[1]
			case 3:
				page.MarginTop, page.MarginRight, page.MarginBottom, page.MarginLeft = vals[0], vals[1], vals[2], vals[1]
			case 4:
				page.MarginTop, page.MarginRight, page.MarginBottom, page.MarginLeft = vals[0], vals[1], vals[2], vals[3]
			default:
				return badStyle(d.at, "`margin` takes one to four lengths")
			}
		default:
			return badStyle(d.at, fmt.Sprintf("unknown property `%s` in `@page`", d.property))
		}
	}
	return nil
}
