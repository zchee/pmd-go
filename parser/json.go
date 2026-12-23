package parser

import (
	"fmt"
	"strings"
)

// ToJSON serializes doc as compact JSON matching the reference key order and
// escaping. Asset contents are omitted.
func ToJSON(doc *Document) string {
	var s strings.Builder
	fmt.Fprintf(&s, `{"pmd":"%d.%d","meta":[`, doc.Version.Major, doc.Version.Minor)
	for i, e := range doc.Meta {
		if i > 0 {
			s.WriteByte(',')
		}
		s.WriteByte('[')
		writeJSONString(&s, e.Key)
		s.WriteByte(',')
		writeJSONString(&s, e.Value)
		s.WriteByte(']')
	}
	s.WriteString(`],"body":`)
	writeJSONBlocks(&s, doc.Body)
	s.WriteString(`,"assets":[`)
	for i := range doc.Assets {
		if i > 0 {
			s.WriteByte(',')
		}
		a := &doc.Assets[i]
		s.WriteString(`{"id":`)
		writeJSONString(&s, a.ID)
		s.WriteString(`,"mediaType":`)
		writeJSONString(&s, a.MediaType)
		enc := "utf8"
		if a.Encoding == EncodingBase64 {
			enc = "base64"
		}
		fmt.Fprintf(&s, `,"encoding":"%s","line":%d}`, enc, a.Line)
	}
	s.WriteByte(']')
	if doc.Form != nil {
		s.WriteString(`,"form":[`)
		for i, e := range doc.Form.Entries {
			if i > 0 {
				s.WriteByte(',')
			}
			s.WriteByte('[')
			writeJSONString(&s, e.Key)
			s.WriteByte(',')
			writeJSONString(&s, e.Value)
			s.WriteByte(']')
		}
		s.WriteByte(']')
	}
	if doc.Comments != nil {
		s.WriteString(`,"comments":`)
		writeJSONBlocks(&s, doc.Comments.Blocks)
	}
	fmt.Fprintf(&s, `,"hasStyle":%t,"hasLayout":%t,"hasSignature":%t}`,
		doc.Style != nil, doc.Layout != nil, doc.Signature != nil)
	return s.String()
}

func writeJSONString(s *strings.Builder, value string) {
	s.WriteByte('"')
	for _, r := range value {
		switch {
		case r == '"':
			s.WriteString(`\"`)
		case r == '\\':
			s.WriteString(`\\`)
		case r == '\n':
			s.WriteString(`\n`)
		case r == '\t':
			s.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(s, `\u%04x`, uint32(r))
		default:
			s.WriteRune(r)
		}
	}
	s.WriteByte('"')
}

func writeJSONAttrs(s *strings.Builder, attrs *Attrs) {
	if attrs.HasID {
		s.WriteString(`,"id":`)
		writeJSONString(s, attrs.ID)
	}
	if len(attrs.Classes) > 0 {
		s.WriteString(`,"classes":[`)
		for i, cls := range attrs.Classes {
			if i > 0 {
				s.WriteByte(',')
			}
			writeJSONString(s, cls)
		}
		s.WriteByte(']')
	}
	if len(attrs.Pairs) > 0 {
		s.WriteString(`,"attrs":{`)
		for i, p := range attrs.Pairs {
			if i > 0 {
				s.WriteByte(',')
			}
			writeJSONString(s, p.Key)
			s.WriteByte(':')
			writeJSONString(s, p.Value)
		}
		s.WriteByte('}')
	}
}

func writeJSONBlocks(s *strings.Builder, blocks []Block) {
	s.WriteByte('[')
	for i := range blocks {
		if i > 0 {
			s.WriteByte(',')
		}
		writeJSONBlock(s, &blocks[i])
	}
	s.WriteByte(']')
}

func writeJSONBlock(s *strings.Builder, b *Block) {
	fmt.Fprintf(s, `{"line":%d,"type":`, b.Line)
	switch b.Kind {
	case BlockHeading:
		fmt.Fprintf(s, `"heading","level":%d`, b.Level)
		writeJSONAttrs(s, &b.Attrs)
		s.WriteString(`,"content":`)
		writeJSONInlines(s, b.Content)
	case BlockParagraph:
		s.WriteString(`"paragraph","content":`)
		writeJSONInlines(s, b.Content)
	case BlockCode:
		s.WriteString(`"code","info":`)
		writeJSONString(s, b.Info)
		s.WriteString(`,"text":`)
		writeJSONString(s, b.Text)
	case BlockQuote:
		s.WriteString(`"quote","children":`)
		writeJSONBlocks(s, b.Children)
	case BlockList:
		fmt.Fprintf(s, `"list","ordered":%t`, b.HasStart)
		if b.HasStart {
			fmt.Fprintf(s, `,"start":%d`, b.Start)
		}
		s.WriteString(`,"items":[`)
		for i, item := range b.Items {
			if i > 0 {
				s.WriteByte(',')
			}
			writeJSONBlocks(s, item)
		}
		s.WriteByte(']')
		hasBox := false
		for _, t := range b.Ticked {
			if t != nil {
				hasBox = true
				break
			}
		}
		if hasBox {
			s.WriteString(`,"ticked":[`)
			for i := range b.Items {
				if i > 0 {
					s.WriteByte(',')
				}
				checked, ok := TickedAt(b.Ticked, i)
				switch {
				case !ok:
					s.WriteString("null")
				case checked:
					s.WriteString("true")
				default:
					s.WriteString("false")
				}
			}
			s.WriteByte(']')
		}
	case BlockTable:
		s.WriteString(`"table","align":[`)
		for i, a := range b.Align {
			if i > 0 {
				s.WriteByte(',')
			}
			switch a {
			case AlignLeft:
				s.WriteString(`"left"`)
			case AlignCenter:
				s.WriteString(`"center"`)
			case AlignRight:
				s.WriteString(`"right"`)
			default:
				s.WriteString(`"none"`)
			}
		}
		s.WriteString(`],"head":[`)
		for i := range b.Head {
			if i > 0 {
				s.WriteByte(',')
			}
			writeJSONTableRow(s, &b.Head[i])
		}
		s.WriteString(`],"rows":[`)
		for i := range b.Rows {
			if i > 0 {
				s.WriteByte(',')
			}
			writeJSONTableRow(s, &b.Rows[i])
		}
		s.WriteByte(']')
	case BlockRule:
		s.WriteString(`"rule"`)
	case BlockHTML:
		s.WriteString(`"html","text":`)
		writeJSONString(s, b.Text)
	case BlockDirective:
		s.WriteString(`"directive","name":`)
		writeJSONString(s, b.Name)
		writeJSONAttrs(s, &b.Attrs)
		s.WriteString(`,"children":`)
		writeJSONBlocks(s, b.Children)
	}
	s.WriteByte('}')
}

func writeJSONTableRow(s *strings.Builder, row *TableRow) {
	fmt.Fprintf(s, `{"line":%d`, row.Line)
	writeJSONAttrs(s, &row.Attrs)
	s.WriteString(`,"cells":[`)
	for i := range row.Cells {
		if i > 0 {
			s.WriteByte(',')
		}
		cell := &row.Cells[i]
		switch cell.Join {
		case JoinBefore:
			s.WriteString(`{"join":"before"}`)
		case JoinAbove:
			s.WriteString(`{"join":"above"}`)
		default:
			writeJSONInlines(s, cell.Content)
		}
	}
	s.WriteString(`]}`)
}

func writeJSONInlines(s *strings.Builder, inlines []Inline) {
	s.WriteByte('[')
	for i := range inlines {
		if i > 0 {
			s.WriteByte(',')
		}
		writeJSONInline(s, &inlines[i])
	}
	s.WriteByte(']')
}

func writeJSONInline(s *strings.Builder, in *Inline) {
	s.WriteString(`{"type":`)
	switch in.Kind {
	case InlineText:
		s.WriteString(`"text","text":`)
		writeJSONString(s, in.Text)
	case InlineEmph:
		s.WriteString(`"emph","content":`)
		writeJSONInlines(s, in.Content)
	case InlineStrong:
		s.WriteString(`"strong","content":`)
		writeJSONInlines(s, in.Content)
	case InlineStrike:
		s.WriteString(`"strike","content":`)
		writeJSONInlines(s, in.Content)
	case InlineCode:
		s.WriteString(`"code","text":`)
		writeJSONString(s, in.Text)
	case InlineLink:
		s.WriteString(`"link","target":`)
		writeJSONString(s, in.Target)
		if len(in.Title) > 0 {
			s.WriteString(`,"title":`)
			writeJSONString(s, in.Title)
		}
		s.WriteString(`,"content":`)
		writeJSONInlines(s, in.Content)
	case InlineImage:
		s.WriteString(`"image","target":`)
		writeJSONString(s, in.Target)
		if len(in.Title) > 0 {
			s.WriteString(`,"title":`)
			writeJSONString(s, in.Title)
		}
		s.WriteString(`,"alt":`)
		writeJSONString(s, in.Alt)
	case InlineDirective:
		s.WriteString(`"directive","name":`)
		writeJSONString(s, in.Name)
		writeJSONAttrs(s, &in.Attrs)
		s.WriteString(`,"content":`)
		writeJSONInlines(s, in.Content)
	case InlineHTML:
		s.WriteString(`"html","text":`)
		writeJSONString(s, in.Text)
	case InlineSoftBreak:
		s.WriteString(`"softbreak"`)
	case InlineHardBreak:
		s.WriteString(`"hardbreak"`)
	}
	s.WriteByte('}')
}
