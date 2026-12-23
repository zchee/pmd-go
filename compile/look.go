package compile

import (
	"embed"
	"fmt"
	"strings"

	"github.com/zchee/pmd-go/parser"
)

//go:embed fonts/*.ttf
var embeddedFonts embed.FS

type face struct {
	id     string
	family string
	weight int
	style  string
	path   string
}

var (
	faceRegular    = face{id: "serif-regular", family: "Noto Serif", weight: 400, style: "normal", path: "fonts/serif-regular.ttf"}
	faceItalic     = face{id: "serif-italic", family: "Noto Serif", weight: 400, style: "italic", path: "fonts/serif-italic.ttf"}
	faceBold       = face{id: "serif-bold", family: "Noto Serif", weight: 700, style: "normal", path: "fonts/serif-bold.ttf"}
	faceBoldItalic = face{id: "serif-bold-italic", family: "Noto Serif", weight: 700, style: "italic", path: "fonts/serif-bold-italic.ttf"}
	faceMono       = face{id: "mono-regular", family: "Noto Sans Mono", weight: 400, style: "normal", path: "fonts/mono-regular.ttf"}
)

const fontCredit = `/* Fonts: Noto Serif and Noto Sans Mono, subsets for Latin text.
   Copyright 2022 The Noto Project Authors (https://github.com/notofonts/latin-greek-cyrillic).
   Licensed under the SIL Open Font License, Version 1.1: https://openfontlicense.org */`

const baseRules = `
@page { @bottom-center { content: counter(page) " / " counter(pages); font-size: 9pt; color: #666; } }

body { font-family: "Noto Serif"; font-size: 10.5pt; line-height: 1.45; }
h2 { border-bottom: 0.5pt solid #999; padding-bottom: 2pt; }
blockquote { color: #444; border-inline-start: 2pt solid #bbb; padding-inline-start: 10pt; margin-inline-start: 0; }
note { border-inline-start: 2pt solid #2e6e5a; padding: 6pt 10pt; background-color: #eef5f2; }
note.warning, note.caution { border-inline-start: 2pt solid #a4372d; background-color: #f8eeec; }
footnote { font-size: 0.9em; }
a { color: #1a4f8b; }
th { border-bottom: 0.75pt solid #333; }
td { border-bottom: 0.5pt solid #ccc; }`

const codeRules = `
pre, code { font-family: "Noto Sans Mono"; font-size: 0.9em; font-weight: 400; font-style: normal; }
pre { background-color: #f3f3f0; padding: 6pt 8pt; line-height: 1.3; }`

type fontNeeds struct {
	italic     bool
	bold       bool
	boldItalic bool
	mono       bool
}

func (n *fontNeeds) blocks(blocks []parser.Block) {
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case parser.BlockHeading:
			n.inlines(b.Content, true, false)
		case parser.BlockParagraph:
			n.inlines(b.Content, false, false)
		case parser.BlockCode:
			n.mono = true
		case parser.BlockQuote, parser.BlockDirective:
			n.blocks(b.Children)
		case parser.BlockList:
			for _, item := range b.Items {
				n.blocks(item)
			}
		case parser.BlockTable:
			for _, row := range b.Head {
				for _, cell := range row.Cells {
					n.inlines(cell.Content, true, false)
				}
			}
			for _, row := range b.Rows {
				for _, cell := range row.Cells {
					n.inlines(cell.Content, false, false)
				}
			}
		}
	}
}

func (n *fontNeeds) inlines(inlines []parser.Inline, bold, italic bool) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case parser.InlineText, parser.InlineHTML:
			n.italic = n.italic || (italic && !bold)
			n.bold = n.bold || (bold && !italic)
			n.boldItalic = n.boldItalic || (bold && italic)
		case parser.InlineCode:
			n.mono = true
		case parser.InlineEmph:
			n.inlines(in.Content, bold, true)
		case parser.InlineStrong:
			n.inlines(in.Content, true, italic)
		case parser.InlineStrike, parser.InlineLink, parser.InlineDirective:
			n.inlines(in.Content, bold, italic)
		}
	}
}

// builtInStyle constructs the built-in stylesheet for blocks, embedding only
// the font faces used by the document into assets.
func builtInStyle(blocks []parser.Block, assets *assetStore) string {
	var needs fontNeeds
	needs.blocks(blocks)

	candidates := []struct {
		needed bool
		face   face
	}{
		{true, faceRegular},
		{needs.italic, faceItalic},
		{needs.bold, faceBold},
		{needs.boldItalic, faceBoldItalic},
		{needs.mono, faceMono},
	}

	var b strings.Builder
	b.WriteString(fontCredit)
	for _, c := range candidates {
		if !c.needed {
			continue
		}
		data, err := embeddedFonts.ReadFile(c.face.path)
		if err != nil {
			panic("compile: missing embedded font " + c.face.path + ": " + err.Error())
		}
		id := assets.uniqueID(c.face.id)
		fmt.Fprintf(&b, "\n@font-face { font-family: %q; src: url(asset:%s); font-weight: %d; font-style: %s; }",
			c.face.family, id, c.face.weight, c.face.style)
		assets.list = append(assets.list, embeddedAsset{
			id:        id,
			mediaType: "font/ttf",
			bytes:     data,
		})
	}
	b.WriteByte('\n')
	b.WriteString(baseRules)
	if needs.mono {
		b.WriteString(codeRules)
	}
	return b.String()
}

// givenStyle rewrites url(<path>) references in a caller-provided stylesheet
// to embedded asset:<id> URLs, leaving comments and existing asset: URLs intact.
func givenStyle(style string, sources Sources, assets *assetStore) (string, error) {
	style = normalizeNewlines(style)
	var out strings.Builder
	out.Grow(len(style))
	rest := style

	for {
		urlIdx := strings.Index(rest, "url(")
		commentIdx := strings.Index(rest, "/*")
		if commentIdx >= 0 && (urlIdx < 0 || commentIdx < urlIdx) {
			closeIdx := strings.Index(rest[commentIdx:], "*/")
			end := len(rest)
			if closeIdx >= 0 {
				end = commentIdx + closeIdx + 2
			}
			out.WriteString(rest[:end])
			rest = rest[end:]
			continue
		}
		if urlIdx < 0 {
			break
		}
		after := rest[urlIdx+4:]
		closeIdx := strings.IndexByte(after, ')')
		if closeIdx < 0 {
			break
		}
		path := strings.TrimSpace(after[:closeIdx])
		path = strings.Trim(path, `"'`)
		out.WriteString(rest[:urlIdx])
		if strings.HasPrefix(path, "asset:") {
			out.WriteString(rest[urlIdx : urlIdx+4+closeIdx+1])
		} else {
			id, err := assets.embed(sources, OriginStyle, path, assetKindFont)
			if err != nil {
				return "", err
			}
			out.WriteString("url(asset:")
			out.WriteString(id)
			out.WriteByte(')')
		}
		rest = after[closeIdx+1:]
	}
	out.WriteString(rest)

	trimmed := strings.Trim(out.String(), "\n")
	if trimmed == "" {
		return "", nil
	}
	lines := strings.Split(trimmed, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "%PMD:") {
			lines[i] = " " + line
		}
	}
	return strings.Join(lines, "\n"), nil
}
