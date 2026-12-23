package compile

import "strings"

var htmlVerbatimTags = []string{"pre", "script", "style", "textarea"}

var htmlBlockTags = []string{
	"address", "article", "aside", "base", "basefont", "blockquote", "body",
	"caption", "center", "col", "colgroup", "dd", "details", "dialog", "dir",
	"div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form",
	"frame", "frameset", "h1", "h2", "h3", "h4", "h5", "h6", "head", "header",
	"hr", "html", "iframe", "legend", "li", "link", "main", "menu", "menuitem",
	"nav", "noframes", "ol", "optgroup", "option", "p", "param", "search",
	"section", "summary", "table", "tbody", "td", "tfoot", "th", "thead",
	"title", "tr", "track", "ul",
}

type htmlBlockEnd uint8

const (
	htmlEndNone htmlBlockEnd = iota
	htmlEndVerbatim
	htmlEndComment
	htmlEndInstruction
	htmlEndDeclaration
	htmlEndCdata
	htmlEndBlank          // condition 6: can interrupt a paragraph
	htmlEndBlankNoParaInt // condition 7: cannot interrupt a paragraph
)

func htmlBlockStart(t string) htmlBlockEnd {
	if len(t) == 0 || t[0] != '<' {
		return htmlEndNone
	}
	if strings.HasPrefix(t, "<!--") {
		return htmlEndComment
	}
	if strings.HasPrefix(t, "<?") {
		return htmlEndInstruction
	}
	if strings.HasPrefix(t, "<![CDATA[") {
		return htmlEndCdata
	}
	if len(t) >= 3 && t[1] == '!' && isASCIIAlphaByte(t[2]) {
		return htmlEndDeclaration
	}
	closing := len(t) >= 2 && t[1] == '/'
	from := 1
	if closing {
		from = 2
	}
	letters := 0
	for from+letters < len(t) && isASCIIAlnumByte(t[from+letters]) {
		letters++
	}
	name := t[from : from+letters]
	after := t[from+letters:]
	ended := after == "" || after[0] == ' ' || after[0] == '\t' || after[0] == '>'
	if !closing && ended && matchASCIIFold(name, htmlVerbatimTags) {
		return htmlEndVerbatim
	}
	if (ended || strings.HasPrefix(after, "/>")) && matchASCIIFold(name, htmlBlockTags) {
		return htmlEndBlank
	}
	var tagLen int
	var ok bool
	if closing {
		tagLen, ok = matchClosingTag(t)
	} else {
		tagLen, ok = matchOpenTag(t)
	}
	if !ok {
		return htmlEndNone
	}
	for i := tagLen; i < len(t); i++ {
		if t[i] != ' ' && t[i] != '\t' {
			return htmlEndNone
		}
	}
	nlen := htmlTagNameLen(t[from:])
	if !closing && matchASCIIFold(t[from:from+nlen], htmlVerbatimTags) {
		return htmlEndNone
	}
	return htmlEndBlankNoParaInt
}

func htmlBlockEnds(kind htmlBlockEnd, line string) bool {
	switch kind {
	case htmlEndVerbatim:
		for at := 0; at < len(line); {
			idx := strings.Index(line[at:], "</")
			if idx < 0 {
				return false
			}
			pos := at + idx
			for _, name := range htmlVerbatimTags {
				end := pos + 2 + len(name)
				if end < len(line) && line[end] == '>' && strings.EqualFold(line[pos+2:end], name) {
					return true
				}
			}
			at = pos + 2
		}
		return false
	case htmlEndComment:
		return strings.Contains(line, "-->")
	case htmlEndInstruction:
		return strings.Contains(line, "?>")
	case htmlEndDeclaration:
		return strings.ContainsRune(line, '>')
	case htmlEndCdata:
		return strings.Contains(line, "]]>")
	default:
		return false
	}
}

func matchASCIIFold(name string, list []string) bool {
	for _, known := range list {
		if strings.EqualFold(name, known) {
			return true
		}
	}
	return false
}

type htmlMissing struct {
	comment     bool
	instruction bool
	declaration bool
	cdata       bool
}

func matchInlineHTML(src string, pos int, missing *htmlMissing) (int, bool) {
	s := src[pos:]
	until := func(skip int, end string, miss *bool) (int, bool) {
		if *miss || len(s) < skip {
			return 0, false
		}
		idx := strings.Index(s[skip:], end)
		if idx < 0 {
			*miss = true
			return 0, false
		}
		return skip + idx + len(end), true
	}
	if rest, ok := strings.CutPrefix(s, "<!--"); ok {
		if strings.HasPrefix(rest, ">") {
			return 5, true
		}
		if strings.HasPrefix(rest, "->") {
			return 6, true
		}
		return until(4, "-->", &missing.comment)
	}
	if strings.HasPrefix(s, "<?") {
		return until(2, "?>", &missing.instruction)
	}
	if strings.HasPrefix(s, "<![CDATA[") {
		return until(9, "]]>", &missing.cdata)
	}
	if strings.HasPrefix(s, "<!") {
		if len(s) < 3 || !isASCIIAlphaByte(s[2]) {
			return 0, false
		}
		return until(2, ">", &missing.declaration)
	}
	if strings.HasPrefix(s, "</") {
		return matchClosingTag(s)
	}
	return matchOpenTag(s)
}

func htmlTagNameLen(s string) int {
	if len(s) == 0 || !isASCIIAlphaByte(s[0]) {
		return 0
	}
	n := 1
	for n < len(s) && (isASCIIAlnumByte(s[n]) || s[n] == '-') {
		n++
	}
	return n
}

func htmlGap(s string, at int) int {
	for at < len(s) && (s[at] == ' ' || s[at] == '\t') {
		at++
	}
	if at < len(s) && s[at] == '\n' {
		at++
		for at < len(s) && (s[at] == ' ' || s[at] == '\t') {
			at++
		}
	}
	return at
}

func matchClosingTag(s string) (int, bool) {
	if len(s) < 4 || s[0] != '<' || s[1] != '/' {
		return 0, false
	}
	name := htmlTagNameLen(s[2:])
	if name == 0 {
		return 0, false
	}
	end := htmlGap(s, 2+name)
	if end < len(s) && s[end] == '>' {
		return end + 1, true
	}
	return 0, false
}

func matchOpenTag(s string) (int, bool) {
	if len(s) < 3 || s[0] != '<' {
		return 0, false
	}
	name := htmlTagNameLen(s[1:])
	if name == 0 {
		return 0, false
	}
	i := 1 + name
	for {
		after := htmlGap(s, i)
		if after == i {
			break
		}
		if after >= len(s) {
			return 0, false
		}
		if s[after] == '>' || strings.HasPrefix(s[after:], "/>") {
			i = after
			break
		}
		attrStart := after
		if !isASCIIAlphaByte(s[after]) && s[after] != '_' && s[after] != ':' {
			return 0, false
		}
		after++
		for after < len(s) && (isASCIIAlnumByte(s[after]) || s[after] == '_' || s[after] == '.' || s[after] == ':' || s[after] == '-') {
			after++
		}
		if after == attrStart {
			return 0, false
		}
		valPos := htmlGap(s, after)
		if valPos < len(s) && s[valPos] == '=' {
			v := htmlGap(s, valPos+1)
			if v >= len(s) {
				return 0, false
			}
			switch s[v] {
			case '\'', '"':
				q := s[v]
				v++
				idx := strings.IndexByte(s[v:], q)
				if idx < 0 {
					return 0, false
				}
				i = v + idx + 1
			default:
				start := v
				for v < len(s) && s[v] != ' ' && s[v] != '\t' && s[v] != '\n' &&
					s[v] != '"' && s[v] != '\'' && s[v] != '=' && s[v] != '<' && s[v] != '>' && s[v] != '`' {
					v++
				}
				if v == start {
					return 0, false
				}
				i = v
			}
		} else {
			i = after
		}
	}
	if i < len(s) && s[i] == '>' {
		return i + 1, true
	}
	if strings.HasPrefix(s[i:], "/>") {
		return i + 2, true
	}
	return 0, false
}

// withoutComments strips HTML comments (<!-- ... -->) from html.
func withoutComments(html string) string {
	if !strings.Contains(html, "<!--") {
		return html
	}
	var out strings.Builder
	rest := html
	for {
		open := strings.Index(rest, "<!--")
		if open < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:open])
		closeIdx := strings.Index(rest[open:], "-->")
		if closeIdx < 0 {
			break
		}
		rest = rest[open+closeIdx+3:]
	}
	return out.String()
}

func isBRTag(html string) bool {
	var b strings.Builder
	for i := range len(html) {
		ch := html[i]
		if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\f' {
			b.WriteByte(ch)
		}
	}
	s := strings.ToLower(b.String())
	return s == "<br>" || s == "<br/>"
}
