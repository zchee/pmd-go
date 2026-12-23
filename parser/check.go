package parser

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/internal/mdlex"
)

// Check validates all whole-document rules in SPEC.md §4 and returns errors in
// stable file-line order.
func Check(doc *Document) []*Error {
	errs, _ := examine(doc)
	return errs
}

func tableFixes(doc *Document) []tableFix {
	_, fixes := examine(doc)
	return fixes
}

func examine(doc *Document) ([]*Error, []tableFix) {
	var errs []*Error
	bodyIDs := make(map[string]bool)
	collectIDs(doc.Body, bodyIDs, &errs)
	allIDs := maps.Clone(bodyIDs)
	if doc.Comments != nil {
		collectIDs(doc.Comments.Blocks, allIDs, &errs)
	}
	c := checker{
		doc:    doc,
		ids:    bodyIDs,
		fields: make(map[string]checkedField),
		errors: errs,
	}
	c.meta()
	c.blocks(doc.Body)
	c.definitions(doc.Definitions)
	c.form()
	c.comments()
	c.layout()
	for i := range doc.Assets {
		if _, err := doc.Assets[i].Bytes(); err != nil {
			if pe, ok := errors.AsType[*Error](err); ok {
				c.errors = append(c.errors, pe)
			}
		}
	}
	slices.SortStableFunc(c.errors, func(a, b *Error) int {
		return cmp.Compare(a.Line, b.Line)
	})
	return c.errors, c.fixes
}

func collectIDs(blocks []Block, ids map[string]bool, errs *[]*Error) {
	add := func(attrs *Attrs, line int) {
		if !attrs.HasID {
			return
		}
		if ids[attrs.ID] {
			*errs = append(*errs, NewError(line, "duplicate-id",
				fmt.Sprintf("id `%s` is used more than once", attrs.ID)))
			return
		}
		ids[attrs.ID] = true
	}
	var walkInlines func(inlines []Inline, line int)
	walkInlines = func(inlines []Inline, line int) {
		for i := range inlines {
			in := &inlines[i]
			switch in.Kind {
			case InlineDirective:
				add(&in.Attrs, line)
				walkInlines(in.Content, line)
			case InlineEmph, InlineStrong, InlineStrike, InlineLink:
				walkInlines(in.Content, line)
			}
		}
	}
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case BlockHeading:
			add(&b.Attrs, b.Line)
			walkInlines(b.Content, b.Line)
		case BlockParagraph:
			walkInlines(b.Content, b.Line)
		case BlockDirective:
			add(&b.Attrs, b.Line)
			collectIDs(b.Children, ids, errs)
		case BlockQuote:
			collectIDs(b.Children, ids, errs)
		case BlockList:
			for _, item := range b.Items {
				collectIDs(item, ids, errs)
			}
		case BlockTable:
			for _, row := range b.Head {
				add(&row.Attrs, row.Line)
				for _, cell := range row.Cells {
					walkInlines(cell.Content, row.Line)
				}
			}
			for _, row := range b.Rows {
				add(&row.Attrs, row.Line)
				for _, cell := range row.Cells {
					walkInlines(cell.Content, row.Line)
				}
			}
		}
	}
}

type fieldKind uint8

const (
	fieldText fieldKind = iota
	fieldCheck
	fieldChoice
)

type checkedField struct {
	kind   fieldKind
	values []string
}

type checker struct {
	doc        *Document
	ids        map[string]bool
	fields     map[string]checkedField
	inComments bool
	inTable    bool
	errors     []*Error
	fixes      []tableFix
}

func blocksByLine(blocks []Block, found map[int]*Block) {
	for i := range blocks {
		b := &blocks[i]
		found[b.Line] = b
		switch b.Kind {
		case BlockQuote, BlockDirective:
			blocksByLine(b.Children, found)
		case BlockList:
			for _, item := range b.Items {
				blocksByLine(item, found)
			}
		}
	}
}

func (c *checker) meta() {
	seen := make(map[string]bool, len(c.doc.Meta))
	for i, e := range c.doc.Meta {
		line := 3 + i
		single := e.Key == "title" || e.Key == "date" || e.Key == "lang" || e.Key == "subject"
		var msg string
		switch {
		case single && seen[e.Key]:
			msg = fmt.Sprintf("`%s` may appear only once", e.Key)
		case e.Key == "date" && !IsDate(e.Value):
			msg = fmt.Sprintf("`%s` is not a date such as `2026-10-05`", e.Value)
		case e.Key == "lang" && !IsLanguageTag(e.Value):
			msg = fmt.Sprintf("`%s` is not a language tag such as `en` or `pt-BR`", e.Value)
		}
		if len(msg) > 0 {
			c.errors = append(c.errors, NewError(line, "bad-meta", msg))
		}
		seen[e.Key] = true
	}
}

func (c *checker) attrs(attrs *Attrs, line int) {
	for _, p := range attrs.Pairs {
		if p.Key == "lang" && !IsLanguageTag(p.Value) {
			c.errors = append(c.errors, NewError(line, "bad-attribute",
				fmt.Sprintf("`%s` is not a language tag such as `en` or `pt-BR`", p.Value)))
		}
	}
}

func (c *checker) blocks(blocks []Block) {
	for i := range blocks {
		b := &blocks[i]
		if b.Kind == BlockHeading || b.Kind == BlockDirective {
			c.attrs(&b.Attrs, b.Line)
		}
		if b.Kind == BlockDirective && b.Name == "table" {
			tbl, err := ReadTable(b.Line, b.Attrs, b.Children)
			if err != nil {
				if pe, ok := errors.AsType[*Error](err); ok {
					c.errors = append(c.errors, pe)
				}
			} else {
				tbl.checkWithFixes(&c.errors, &c.fixes)
			}
		} else if b.Kind == BlockTable && !c.inTable {
			checkBareFormula := func(rows []TableRow) {
				for _, row := range rows {
					if _, hasIs := row.Attrs.Get("is"); hasIs {
						c.errors = append(c.errors, NewError(row.Line, "bad-formula",
							"a formula needs a `table` directive with `column` lines"))
					}
				}
			}
			checkBareFormula(b.Head)
			checkBareFormula(b.Rows)
		}

		switch b.Kind {
		case BlockHeading, BlockParagraph:
			c.inlines(b.Content, b.Line)
		case BlockDirective:
			if b.Name == "table" {
				c.inTable = true
				c.blocks(b.Children)
				c.inTable = false
			} else {
				c.blocks(b.Children)
			}
		case BlockQuote:
			c.blocks(b.Children)
		case BlockList:
			for _, item := range b.Items {
				c.blocks(item)
			}
		case BlockTable:
			if b.Bare && len(b.Head) > 0 {
				last := b.Head[len(b.Head)-1]
				c.errors = append(c.errors, NewError(last.Line+1, "bad-table",
					"the delimiter row of a table starts with `|` and ends with `|`"))
			}
			checkRow := func(row *TableRow) {
				if row.Bare {
					c.errors = append(c.errors, NewError(row.Line, "bad-table",
						"a table row starts with `|`, and ends with `|` or with an attribute block after it: a blank line ends a table"))
				}
				if row.Written != nil {
					written := *row.Written
					cols := len(b.Align)
					plural := func(n int) string {
						if n == 1 {
							return ""
						}
						return "s"
					}
					msg := fmt.Sprintf("row has %d cell%s but the table has %d column%s",
						written, plural(written), cols, plural(cols))
					if written > cols {
						msg += ": a pipe that is text is written `\\|`"
					}
					c.errors = append(c.errors, NewError(row.Line, "bad-table", msg))
				}
				c.attrs(&row.Attrs, row.Line)
				for _, cell := range row.Cells {
					c.inlines(cell.Content, row.Line)
				}
			}
			for r := range b.Head {
				checkRow(&b.Head[r])
			}
			for r := range b.Rows {
				checkRow(&b.Rows[r])
			}
		case BlockHTML:
			c.html(b.Line)
		case BlockCode:
			if b.Open {
				c.errors = append(c.errors, NewError(b.Line, "unclosed-fence", "code block is never closed"))
			}
		}
	}
}

func (c *checker) inlines(inlines []Inline, line int) {
	for i := range inlines {
		in := &inlines[i]
		switch in.Kind {
		case InlineEmph, InlineStrong, InlineStrike:
			c.inlines(in.Content, line)
		case InlineDirective:
			c.attrs(&in.Attrs, line)
			switch in.Name {
			case "page", "field", "check", "choice":
				if c.inComments {
					c.errors = append(c.errors, NewError(line, "bad-comment",
						fmt.Sprintf("a comment cannot hold a `%s`", in.Name)))
				} else if in.Name == "page" {
					c.pageReference(&in.Attrs, in.Content, line)
				} else {
					c.field(in.Name, &in.Attrs, in.Content, line)
				}
			}
			c.inlines(in.Content, line)
		case InlineLink:
			c.target(in.Target, false, line)
			c.inlines(in.Content, line)
		case InlineImage:
			c.target(in.Target, true, line)
		case InlineHTML:
			c.html(line)
		}
	}
}

func (c *checker) definitions(defs []Definition) {
	for _, def := range defs {
		joined := strings.Join(strings.Fields(def.Name), " ")
		runes := []rune(joined)
		name := joined
		if len(runes) > 40 {
			name = string(runes[:40]) + "…"
		}
		switch {
		case def.First > 0:
			c.errors = append(c.errors, NewError(def.Line, "duplicate-definition",
				fmt.Sprintf("`[%s]` is defined on line %d already, and that is the one that counts", name, def.First)))
		case !def.Used:
			c.errors = append(c.errors, NewError(def.Line, "unused-definition",
				fmt.Sprintf("no link and no image names the definition of `[%s]`", name)))
		}
	}
}

func (c *checker) html(line int) {
	for i := len(c.errors) - 1; i >= 0 && c.errors[i].Line == line; i-- {
		if c.errors[i].Code == "raw-html" {
			return
		}
	}
	c.errors = append(c.errors, NewError(line, "raw-html",
		"HTML is not part of a document: a backslash before `<` shows it as text"))
}

func (c *checker) field(kind string, attrs *Attrs, content []Inline, line int) {
	bad := func(msg string) {
		c.errors = append(c.errors, NewError(line, "bad-field", msg))
	}
	if len(content) > 0 {
		bad(fmt.Sprintf("a `%s` has no content", kind))
		return
	}
	name, ok := attrs.Get("name")
	if !ok || !isFieldName(name) {
		bad(fmt.Sprintf("a `%s` needs a `name` of lowercase letters, digits and hyphens", kind))
		return
	}
	if kind != "choice" {
		fk := fieldText
		if kind == "check" {
			fk = fieldCheck
		}
		_, exists := c.fields[name]
		c.fields[name] = checkedField{kind: fk}
		if exists {
			bad(fmt.Sprintf("the name `%s` is used by more than one field", name))
		}
		return
	}
	val, ok := attrs.Get("value")
	if !ok || len(val) == 0 {
		bad("a `choice` needs a `value`")
		return
	}
	existing, exists := c.fields[name]
	if !exists {
		c.fields[name] = checkedField{kind: fieldChoice, values: []string{val}}
		return
	}
	if existing.kind != fieldChoice {
		bad(fmt.Sprintf("the name `%s` is used by more than one field", name))
		return
	}
	if slices.Contains(existing.values, val) {
		bad(fmt.Sprintf("two choices named `%s` have the value `%s`", name, val))
		return
	}
	existing.values = append(existing.values, val)
	c.fields[name] = existing
}

func (c *checker) layout() {
	if c.doc.Layout == nil {
		return
	}
	rec, err := ParseRecorded(c.doc.Layout)
	if err != nil {
		if pe, ok := errors.AsType[*Error](err); ok {
			c.errors = append(c.errors, pe)
		}
		return
	}
	mediaOf := func(id string) (string, bool) {
		a, ok := c.doc.AssetByID(id)
		if !ok {
			return "", false
		}
		return a.MediaType, true
	}
	for i, face := range rec.Faces {
		mt, ok := mediaOf(face)
		if !ok || (mt != "font/ttf" && mt != "font/otf") {
			c.errors = append(c.errors, NewError(c.doc.Layout.Line+2+i, "bad-layout",
				fmt.Sprintf("face %d: no font asset has the id `%s`", i, face)))
		}
	}
	for _, page := range rec.Pages {
		for _, r := range page.Records {
			if r.Kind != RecordImage {
				continue
			}
			mt, ok := mediaOf(r.Asset)
			if !ok || !strings.HasPrefix(mt, "image/") {
				c.errors = append(c.errors, NewError(page.Line, "bad-layout",
					fmt.Sprintf("no image asset has the id `%s`", r.Asset)))
			}
		}
	}
}

func (c *checker) form() {
	if c.doc.Form == nil {
		return
	}
	seen := make(map[string]struct{}, len(c.doc.Form.Entries))
	for i, e := range c.doc.Form.Entries {
		var msg string
		if _, dup := seen[e.Key]; dup {
			msg = fmt.Sprintf("`%s` has more than one value", e.Key)
		} else {
			seen[e.Key] = struct{}{}
			f, exists := c.fields[e.Key]
			if !exists {
				msg = fmt.Sprintf("the body has no field named `%s`", e.Key)
			} else {
				switch f.kind {
				case fieldCheck:
					if e.Value != "yes" && e.Value != "no" {
						msg = fmt.Sprintf("`%s` is a check, so its value is `yes` or `no`", e.Key)
					}
				case fieldChoice:
					if !slices.Contains(f.values, e.Value) {
						msg = fmt.Sprintf("no choice named `%s` has the value `%s`", e.Key, e.Value)
					}
				}
			}
		}
		if len(msg) > 0 {
			c.errors = append(c.errors, NewError(c.doc.Form.Line+1+i, "bad-form", msg))
		}
	}
}

func (c *checker) comments() {
	sec := c.doc.Comments
	if sec == nil {
		return
	}
	byLine := make(map[int]*Block)
	blocksByLine(c.doc.Body, byLine)
	list := c.doc.CommentList()
	ids := make(map[string]struct{}, len(list))
	for _, cm := range list {
		if cm.ID != nil {
			ids[*cm.ID] = struct{}{}
		}
	}
	c.definitions(sec.Definitions)

	for i := range sec.Blocks {
		b := &sec.Blocks[i]
		if b.Kind != BlockDirective || b.Name != "comment" {
			c.errors = append(c.errors, NewError(b.Line, "bad-comment",
				"the comments section holds `comment` directives and nothing else"))
		}
	}
	for _, cm := range list {
		if cm.By == nil || len(*cm.By) == 0 {
			c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
				"a comment needs `by`, the name of who wrote it"))
		}
		if cm.Date != nil && !IsDate(*cm.Date) {
			c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
				fmt.Sprintf("`%s` is not a date such as `2026-10-05`", *cm.Date)))
		}
		var target *Block
		if cm.At != nil {
			atLine, ok := cm.AtLine()
			if !ok {
				c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
					fmt.Sprintf("`%s` is not a line of the body", *cm.At)))
			} else {
				var exists bool
				target, exists = byLine[c.doc.BodyLine(atLine)]
				if !exists {
					c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
						fmt.Sprintf("no block starts on line %d of the body", atLine)))
				}
			}
		}
		if cm.Quote != nil {
			quote := *cm.Quote
			switch {
			case target == nil && cm.At == nil:
				c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
					"a `quote` needs `at`, the line of its block"))
			case target != nil:
				supported := false
				found := false
				switch target.Kind {
				case BlockParagraph, BlockHeading:
					supported = true
					found = strings.Contains(TextOf(target.Content), quote)
				case BlockTable:
					supported = true
					for _, r := range target.Head {
						for _, cell := range r.Cells {
							if strings.Contains(TextOf(cell.Content), quote) {
								found = true
								break
							}
						}
					}
					if !found {
						for _, r := range target.Rows {
							for _, cell := range r.Cells {
								if strings.Contains(TextOf(cell.Content), quote) {
									found = true
									break
								}
							}
						}
					}
				}
				switch {
				case len(quote) == 0 || strings.ContainsRune(quote, objectReplacement):
					c.errors = append(c.errors, NewError(cm.Line, "bad-comment", "a `quote` is text, and not empty"))
				case !supported:
					c.errors = append(c.errors, NewError(cm.Line, "bad-comment", "a `quote` needs a paragraph, a heading or a table"))
				case !found:
					c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
						fmt.Sprintf("the block does not have the text `%s`", quote)))
				}
			}
		}
		if cm.Re != nil {
			re := *cm.Re
			if cm.At != nil || cm.Quote != nil {
				c.errors = append(c.errors, NewError(cm.Line, "bad-comment", "a reply has no `at` and no `quote`"))
			}
			_, exists := ids[re]
			if !exists || (cm.ID != nil && *cm.ID == re) {
				c.errors = append(c.errors, NewError(cm.Line, "bad-comment",
					fmt.Sprintf("no other comment has the id `%s`", re)))
			}
		}
	}
	c.inComments = true
	c.blocks(sec.Blocks)
	c.inComments = false
}

func (c *checker) pageReference(attrs *Attrs, content []Inline, line int) {
	id, ok := attrs.Get("of")
	if !ok || len(content) > 0 {
		c.errors = append(c.errors, NewError(line, "bad-directive",
			"a page reference is written `:page{of=<id>}`, with no content"))
		return
	}
	if !c.ids[id] {
		c.errors = append(c.errors, NewError(line, "unknown-id",
			fmt.Sprintf("nothing in the document has the id `%s`", id)))
	}
}

func (c *checker) target(target string, isImage bool, line int) {
	switch {
	case strings.HasPrefix(target, "asset:"):
		id := target[len("asset:"):]
		if _, ok := c.doc.AssetByID(id); !ok {
			c.errors = append(c.errors, NewError(line, "unknown-asset",
				fmt.Sprintf("no asset has the id `%s`", id)))
		}
	case isImage:
		c.errors = append(c.errors, NewError(line, "external-image",
			fmt.Sprintf("images must be embedded: `%s` is not an `asset:<id>` target", target)))
	case strings.HasPrefix(target, "#"):
		id := target[1:]
		if !c.ids[id] {
			c.errors = append(c.errors, NewError(line, "unknown-id",
				fmt.Sprintf("nothing in the document has the id `%s`", id)))
		}
	default:
		if !hasURIScheme(target) {
			c.errors = append(c.errors, NewError(line, "relative-link",
				fmt.Sprintf("`%s` is a relative link; a PMD file has nothing to resolve it against", target)))
		}
	}
}

func isFieldName(name string) bool {
	if len(name) == 0 || !mdlex.IsASCIILower(name[0]) {
		return false
	}
	for i := range len(name) {
		b := name[i]
		if !mdlex.IsASCIILower(b) && !mdlex.IsASCIIDigit(b) && b != '-' {
			return false
		}
	}
	return true
}

// IsLanguageTag validates the shape of a BCP 47-style language tag:
// 2 or 3 ASCII letters followed by hyphen-separated parts of 1 to 8 ASCII
// letters or digits.
func IsLanguageTag(tag string) bool {
	parts := strings.Split(tag, "-")
	primary := parts[0]
	if len(primary) != 2 && len(primary) != 3 {
		return false
	}
	for i := range len(primary) {
		if !mdlex.IsASCIIAlpha(primary[i]) {
			return false
		}
	}
	for _, part := range parts[1:] {
		if len(part) < 1 || len(part) > 8 {
			return false
		}
		for i := range len(part) {
			if !mdlex.IsASCIIAlnum(part[i]) {
				return false
			}
		}
	}
	return true
}

// IsDate reports whether s is a valid calendar date YYYY-MM-DD, optionally
// followed by Thh:mm:ss and Z or +/-hh:mm.
func IsDate(s string) bool {
	parseNum := func(in string, digits int) (uint32, string, bool) {
		if len(in) < digits {
			return 0, "", false
		}
		head := in[:digits]
		for i := range digits {
			if !mdlex.IsASCIIDigit(head[i]) {
				return 0, "", false
			}
		}
		v, err := strconv.ParseUint(head, 10, 32)
		if err != nil {
			return 0, "", false
		}
		return uint32(v), in[digits:], true
	}
	year, rest, ok := parseNum(s, 4)
	if !ok {
		return false
	}
	rest, ok = strings.CutPrefix(rest, "-")
	if !ok {
		return false
	}
	month, rest, ok := parseNum(rest, 2)
	if !ok {
		return false
	}
	rest, ok = strings.CutPrefix(rest, "-")
	if !ok {
		return false
	}
	day, rest, ok := parseNum(rest, 2)
	if !ok {
		return false
	}
	leap := year%4 == 0 && (year%100 != 0 || year%400 == 0)
	var days uint32
	switch month {
	case 1, 3, 5, 7, 8, 10, 12:
		days = 31
	case 4, 6, 9, 11:
		days = 30
	case 2:
		days = 28
		if leap {
			days = 29
		}
	default:
		return false
	}
	if day < 1 || day > days {
		return false
	}
	if len(rest) == 0 {
		return true
	}
	rest, ok = strings.CutPrefix(rest, "T")
	if !ok {
		return false
	}
	hour, rest, ok := parseNum(rest, 2)
	if !ok {
		return false
	}
	rest, ok = strings.CutPrefix(rest, ":")
	if !ok {
		return false
	}
	minute, rest, ok := parseNum(rest, 2)
	if !ok {
		return false
	}
	rest, ok = strings.CutPrefix(rest, ":")
	if !ok {
		return false
	}
	second, rest, ok := parseNum(rest, 2)
	if !ok || hour > 23 || minute > 59 || second > 59 {
		return false
	}
	if rest == "Z" {
		return true
	}
	if len(rest) == 0 || (rest[0] != '+' && rest[0] != '-') {
		return false
	}
	tzHour, rest, ok := parseNum(rest[1:], 2)
	if !ok {
		return false
	}
	rest, ok = strings.CutPrefix(rest, ":")
	if !ok {
		return false
	}
	tzMin, rest, ok := parseNum(rest, 2)
	return ok && tzHour <= 23 && tzMin <= 59 && len(rest) == 0
}

func hasURIScheme(target string) bool {
	scheme, _, ok := strings.Cut(target, ":")
	if !ok || len(scheme) == 0 || !mdlex.IsASCIIAlpha(scheme[0]) {
		return false
	}
	for i := range len(scheme) {
		b := scheme[i]
		if !mdlex.IsASCIIAlnum(b) && b != '+' && b != '.' && b != '-' {
			return false
		}
	}
	return true
}
