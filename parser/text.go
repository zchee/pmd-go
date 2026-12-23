package parser

import "strings"

// objectReplacement stands for an image, form field, or page reference.
const objectReplacement = '\uFFFC'

// TextOf returns the plain text of a block's inline content as matched by a
// comment's quote attribute (SPEC.md §2.4).
func TextOf(inlines []Inline) string {
	var out strings.Builder
	collectQuoteText(inlines, &out)
	return strings.TrimRight(out.String(), " ")
}

func pushQuoteRune(out *strings.Builder, r rune) {
	if r == ' ' || r == '\t' || r == '\n' {
		s := out.String()
		if len(s) > 0 && s[len(s)-1] != ' ' && s[len(s)-1] != '\n' {
			out.WriteByte(' ')
		}
		return
	}
	out.WriteRune(r)
}

func collectQuoteText(inlines []Inline, out *strings.Builder) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case InlineText, InlineCode, InlineHTML:
			for _, r := range in.Text {
				pushQuoteRune(out, r)
			}
		case InlineEmph, InlineStrong, InlineStrike, InlineLink:
			collectQuoteText(in.Content, out)
		case InlineImage:
			out.WriteRune(objectReplacement)
		case InlineDirective:
			switch in.Name {
			case "page", "field", "check", "choice":
				out.WriteRune(objectReplacement)
			default:
				collectQuoteText(in.Content, out)
			}
		case InlineSoftBreak:
			pushQuoteRune(out, ' ')
		case InlineHardBreak:
			s := out.String()
			if len(s) > 0 && s[len(s)-1] == ' ' {
				out.Reset()
				out.WriteString(s[:len(s)-1])
			}
			out.WriteByte('\n')
		}
	}
}
