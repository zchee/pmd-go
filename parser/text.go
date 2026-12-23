package parser

import (
	"bytes"
	"unicode/utf8"
)

// objectReplacement stands for an image, form field, or page reference.
const objectReplacement = '\uFFFC'

// TextOf returns the plain text of a block's inline content as matched by a
// comment's quote attribute (SPEC.md §2.4).
func TextOf(inlines []Inline) string {
	var out []byte
	collectQuoteText(inlines, &out)
	return string(bytes.TrimRight(out, " "))
}

func pushQuoteRune(out *[]byte, r rune) {
	b := *out
	if r == ' ' || r == '\t' || r == '\n' {
		if len(b) > 0 && b[len(b)-1] != ' ' && b[len(b)-1] != '\n' {
			*out = append(b, ' ')
		}
		return
	}
	*out = utf8.AppendRune(b, r)
}

func collectQuoteText(inlines []Inline, out *[]byte) {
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
			*out = utf8.AppendRune(*out, objectReplacement)
		case InlineDirective:
			switch in.Name {
			case "page", "field", "check", "choice":
				*out = utf8.AppendRune(*out, objectReplacement)
			default:
				collectQuoteText(in.Content, out)
			}
		case InlineSoftBreak:
			pushQuoteRune(out, ' ')
		case InlineHardBreak:
			b := *out
			if len(b) > 0 && b[len(b)-1] == ' ' {
				b = b[:len(b)-1]
			}
			*out = append(b, '\n')
		}
	}
}
