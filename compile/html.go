package compile

import "strings"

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
