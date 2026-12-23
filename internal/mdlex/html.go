package mdlex

import (
	"slices"
	"strings"
)

// htmlVerbatim lists tags whose HTML blocks end at their closing tag (CommonMark type 1).
var htmlVerbatim = []string{"pre", "script", "style", "textarea"}

// htmlBlocks lists tags whose HTML blocks end at a blank line (CommonMark type 6),
// kept sorted for binary search.
var htmlBlocks = []string{
	"address", "article", "aside", "base", "basefont", "blockquote", "body",
	"caption", "center", "col", "colgroup", "dd", "details", "dialog", "dir",
	"div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form",
	"frame", "frameset", "h1", "h2", "h3", "h4", "h5", "h6", "head", "header",
	"hr", "html", "iframe", "legend", "li", "link", "main", "menu", "menuitem",
	"nav", "noframes", "ol", "optgroup", "option", "p", "param", "search",
	"section", "summary", "table", "tbody", "td", "tfoot", "th", "thead",
	"title", "tr", "track", "ul",
}

// HTMLBlockEnd describes how an HTML block terminates (CommonMark 0.31.2 §4.6).
type HTMLBlockEnd uint8

const (
	// HTMLBlockNone indicates no HTML block matched.
	HTMLBlockNone HTMLBlockEnd = iota
	// HTMLBlockVerbatim ends at a closing pre/script/style/textarea tag (type 1).
	HTMLBlockVerbatim
	// HTMLBlockComment ends at "-->" (type 2).
	HTMLBlockComment
	// HTMLBlockInstruction ends at "?>" (type 3).
	HTMLBlockInstruction
	// HTMLBlockDeclaration ends at ">" (type 4).
	HTMLBlockDeclaration
	// HTMLBlockCDATA ends at "]]>" (type 5).
	HTMLBlockCDATA
	// HTMLBlockBlankInterrupt ends at a blank line and can interrupt a paragraph (type 6).
	HTMLBlockBlankInterrupt
	// HTMLBlockBlankNonInterrupt ends at a blank line and cannot interrupt a paragraph (type 7).
	HTMLBlockBlankNonInterrupt
)

func isHTMLNameASCII(name string, list []string) bool {
	if len(name) == 0 {
		return false
	}
	lower := strings.ToLower(name)
	_, ok := slices.BinarySearch(list, lower)
	return ok
}

func isHTMLVerbatim(name string) bool {
	for _, known := range htmlVerbatim {
		if strings.EqualFold(name, known) {
			return true
		}
	}
	return false
}

// HTMLBlockStart reports what kind of HTML block starts with t (a line without
// its leading indentation), if any.
func HTMLBlockStart(t string) (HTMLBlockEnd, bool) {
	if len(t) == 0 || t[0] != '<' {
		return HTMLBlockNone, false
	}
	if strings.HasPrefix(t, "<!--") {
		return HTMLBlockComment, true
	}
	if strings.HasPrefix(t, "<?") {
		return HTMLBlockInstruction, true
	}
	if strings.HasPrefix(t, "<![CDATA[") {
		return HTMLBlockCDATA, true
	}
	if len(t) >= 3 && t[1] == '!' && IsASCIIAlpha(t[2]) {
		return HTMLBlockDeclaration, true
	}
	closing := len(t) >= 2 && t[1] == '/'
	from := 1
	if closing {
		from = 2
	}
	letters := 0
	for from+letters < len(t) && IsASCIIAlnum(t[from+letters]) {
		letters++
	}
	name := t[from : from+letters]
	after := t[from+letters:]
	ended := len(after) == 0 || after[0] == ' ' || after[0] == '\t' || after[0] == '>'
	if !closing && ended && isHTMLVerbatim(name) {
		return HTMLBlockVerbatim, true
	}
	if (ended || strings.HasPrefix(after, "/>")) && isHTMLNameASCII(name, htmlBlocks) {
		return HTMLBlockBlankInterrupt, true
	}
	var tagLen int
	var ok bool
	if closing {
		tagLen, ok = htmlClosingTag(t)
	} else {
		tagLen, ok = htmlOpenTag(t)
	}
	if !ok {
		return HTMLBlockNone, false
	}
	for i := tagLen; i < len(t); i++ {
		if t[i] != ' ' && t[i] != '\t' {
			return HTMLBlockNone, false
		}
	}
	if !closing {
		fullLen := htmlNameLen(t[from:])
		if isHTMLVerbatim(t[from : from+fullLen]) {
			return HTMLBlockNone, false
		}
	}
	return HTMLBlockBlankNonInterrupt, true
}

// HTMLBlockEnds reports whether line ends an HTML block that does not terminate
// on a blank line.
func HTMLBlockEnds(ends HTMLBlockEnd, line string) bool {
	switch ends {
	case HTMLBlockVerbatim:
		at := 0
		for {
			idx := strings.Index(line[at:], "</")
			if idx < 0 {
				return false
			}
			pos := at + idx
			for _, name := range htmlVerbatim {
				end := pos + 2 + len(name)
				if end < len(line) && line[end] == '>' && strings.EqualFold(line[pos+2:end], name) {
					return true
				}
			}
			at = pos + 2
		}
	case HTMLBlockComment:
		return strings.Contains(line, "-->")
	case HTMLBlockInstruction:
		return strings.Contains(line, "?>")
	case HTMLBlockDeclaration:
		return strings.ContainsRune(line, '>')
	case HTMLBlockCDATA:
		return strings.Contains(line, "]]>")
	default:
		return false
	}
}

// HTMLMissing caches negative searches for closing HTML delimiters so scanning
// stays linear on inputs with many unclosed openers.
type HTMLMissing struct {
	comment     bool
	instruction bool
	declaration bool
	cdata       bool
}

// HTMLInline returns the byte length of raw inline HTML starting at src[pos],
// where src[pos] == '<'.
func HTMLInline(src string, pos int, missing *HTMLMissing) (int, bool) {
	s := src[pos:]
	until := func(skip int, end string, miss *bool) (int, bool) {
		if *miss || skip > len(s) {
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
		letter := len(s) >= 3 && IsASCIIAlpha(s[2])
		n, ok := until(2, ">", &missing.declaration)
		if !ok || !letter {
			return 0, false
		}
		return n, true
	}
	if strings.HasPrefix(s, "</") {
		return htmlClosingTag(s)
	}
	return htmlOpenTag(s)
}

func htmlNameLen(s string) int {
	if len(s) == 0 || !IsASCIIAlpha(s[0]) {
		return 0
	}
	i := 0
	for i < len(s) && (IsASCIIAlnum(s[i]) || s[i] == '-') {
		i++
	}
	return i
}

// htmlGap skips spaces, tabs, and at most one line feed followed by spaces/tabs.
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

func htmlClosingTag(s string) (int, bool) {
	if len(s) < 3 {
		return 0, false
	}
	name := htmlNameLen(s[2:])
	if name == 0 {
		return 0, false
	}
	end := htmlGap(s, 2+name)
	if end >= len(s) || s[end] != '>' {
		return 0, false
	}
	return end + 1, true
}

func htmlOpenTag(s string) (int, bool) {
	if len(s) < 2 {
		return 0, false
	}
	name := htmlNameLen(s[1:])
	if name == 0 {
		return 0, false
	}
	at := 1 + name
	for {
		start := htmlGap(s, at)
		if start == at || start >= len(s) || (!IsASCIIAlpha(s[start]) && s[start] != '_' && s[start] != ':') {
			at = start
			break
		}
		at = start
		for at < len(s) && (IsASCIIAlnum(s[at]) || s[at] == '_' || s[at] == '.' || s[at] == ':' || s[at] == '-') {
			at++
		}
		equals := htmlGap(s, at)
		if equals >= len(s) || s[equals] != '=' {
			continue
		}
		value := htmlGap(s, equals+1)
		if value >= len(s) {
			return 0, false
		}
		switch s[value] {
		case '"', '\'':
			quote := s[value]
			rel := strings.IndexByte(s[value+1:], quote)
			if rel < 0 {
				return 0, false
			}
			at = value + rel + 2
		default:
			i := value
			for i < len(s) {
				c := s[i]
				if c == ' ' || c == '\t' || c == '\n' || c == '"' || c == '\'' ||
					c == '=' || c == '<' || c == '>' || c == '`' {
					break
				}
				i++
			}
			if i == value {
				return 0, false
			}
			at = i
		}
	}
	if at < len(s) && s[at] == '/' {
		at++
	}
	if at >= len(s) || s[at] != '>' {
		return 0, false
	}
	return at + 1, true
}
