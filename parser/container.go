package parser

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/mdlex"
)

const (
	pmdMagic        = "%PMD-"
	pmdMarker       = "%PMD:"
	pmdSectionOrder = "meta, body, style, asset…, layout, form, comments, signature, end"
)

var supportedVersion = Version{Major: 0, Minor: 1}

type section struct {
	line    int
	name    string
	args    string
	content string
}

type sectionScanner struct {
	src  string
	pos  int
	line int
}

func (s *sectionScanner) next() (section, error) {
	src := s.src
	rest := src[s.pos:]
	line := s.line
	missingEnd := func() error {
		return NewError(max(strings.Count(src, "\n"), 1), "missing-end", "file ends without `%PMD:end`")
	}
	if len(rest) == 0 {
		return section{}, missingEnd()
	}
	if !strings.HasPrefix(rest, pmdMarker) {
		return section{}, NewError(line, "section-order", "expected `%PMD:meta` after the header line")
	}
	var head string
	var after int
	hasNL := false
	if idx := strings.IndexByte(rest, '\n'); idx >= 0 {
		head = rest[:idx]
		after = s.pos + idx + 1
		hasNL = true
	} else {
		head = rest
	}
	spec := head[len(pmdMarker):]
	name, rawArgs, hasSpace := strings.Cut(spec, " ")
	args := ""
	if hasSpace {
		args = strings.TrimSpace(rawArgs)
	}
	switch name {
	case "meta", "body", "style", "layout", "form", "comments", "end":
		if len(args) > 0 {
			return section{}, NewError(line, "bad-marker", fmt.Sprintf("`%%PMD:%s` takes no arguments", name))
		}
	}
	if name == "end" {
		if !hasNL {
			return section{}, NewError(line, "bad-end", "`%PMD:end` must be followed by a final newline")
		}
		if after != len(src) {
			return section{}, NewError(line+1, "trailing-data", "nothing may follow `%PMD:end`")
		}
		s.pos = after
		return section{line: line, name: name, args: args}, nil
	}
	if !hasNL {
		return section{}, missingEnd()
	}
	body := src[after:]
	var content string
	var nextPos int
	var lineCount int
	if strings.HasPrefix(body, pmdMarker) {
		content = ""
		nextPos = after
		lineCount = 0
	} else {
		idx := strings.Index(body, "\n%PMD:")
		if idx < 0 {
			return section{}, missingEnd()
		}
		content = body[:idx]
		nextPos = after + idx + 1
		lineCount = strings.Count(content, "\n") + 1
	}
	s.pos = nextPos
	s.line = line + 1 + lineCount
	return section{line: line, name: name, args: args, content: content}, nil
}

func (s *sectionScanner) expect(name string) (section, error) {
	sec, err := s.next()
	if err != nil {
		return section{}, err
	}
	if sec.name != name {
		return section{}, NewError(sec.line, "section-order",
			fmt.Sprintf("expected `%%PMD:%s` here; the order is %s", name, pmdSectionOrder))
	}
	return sec, nil
}

func checkUTF8(src string) error {
	if utf8.ValidString(src) {
		return nil
	}
	line := 1
	for i := 0; i < len(src); {
		if src[i] == '\n' {
			line++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		if r == utf8.RuneError && size == 1 {
			return NewError(line, "bad-encoding", "file is not valid UTF-8")
		}
		i += size
	}
	return nil
}

// Parse parses a PMD 0.1 file. Whole-document validation rules live in Check.
func Parse(src string) (*Document, error) {
	if err := checkUTF8(src); err != nil {
		return nil, err
	}
	badHeader := func() error {
		return NewError(1, "bad-header", "file must begin with a `%PMD-<major>.<minor>` line")
	}
	if !strings.HasPrefix(src, pmdMagic) {
		return nil, badHeader()
	}
	headerEnd := strings.IndexByte(src, '\n')
	if headerEnd < 0 {
		return nil, badHeader()
	}
	ver, ok := parseVersion(src[len(pmdMagic):headerEnd])
	if !ok {
		return nil, badHeader()
	}
	if ver != supportedVersion {
		return nil, NewError(1, "unsupported-version",
			fmt.Sprintf("version %d.%d is not supported; this parser reads 0.1", ver.Major, ver.Minor))
	}
	if cr := strings.IndexByte(src, '\r'); cr >= 0 {
		line := strings.Count(src[:cr], "\n") + 1
		return nil, NewError(line, "carriage-return", "lines must end with LF; found a carriage return")
	}

	sc := sectionScanner{src: src, pos: headerEnd + 1, line: 2}
	metaSec, err := sc.expect("meta")
	if err != nil {
		return nil, err
	}
	meta, err := parseEntries(metaSec, "bad-meta")
	if err != nil {
		return nil, err
	}
	bodySec, err := sc.expect("body")
	if err != nil {
		return nil, err
	}
	body, defs, err := parseBody(bodySec.content, bodySec.line+1)
	if err != nil {
		return nil, err
	}
	doc := &Document{
		Version:     ver,
		Meta:        meta,
		Body:        body,
		Definitions: defs,
	}

	last := 1
	for {
		sec, err := sc.next()
		if err != nil {
			return nil, err
		}
		var rank int
		switch sec.name {
		case "meta":
			rank = 0
		case "body":
			rank = 1
		case "style":
			rank = 2
		case "asset":
			rank = 3
		case "layout":
			rank = 4
		case "form":
			rank = 5
		case "comments":
			rank = 6
		case "signature":
			rank = 7
		case "end":
			return doc, nil
		default:
			return nil, NewError(sec.line, "unknown-section", fmt.Sprintf("unknown section `%%PMD:%s`", sec.name))
		}
		if rank < last || (rank == last && rank != 3) {
			return nil, NewError(sec.line, "section-order",
				fmt.Sprintf("`%%PMD:%s` is repeated or out of order; the order is %s", sec.name, pmdSectionOrder))
		}
		last = rank
		switch rank {
		case 2:
			doc.Style = &Raw{Line: sec.line, Text: sec.content}
		case 3:
			asset, err := parseAsset(sec)
			if err != nil {
				return nil, err
			}
			if _, exists := doc.AssetByID(asset.ID); exists {
				return nil, NewError(sec.line, "duplicate-asset", fmt.Sprintf("asset `%s` is defined twice", asset.ID))
			}
			doc.Assets = append(doc.Assets, asset)
		case 4:
			doc.Layout = &Raw{Line: sec.line, Text: sec.content}
		case 5:
			entries, err := parseEntries(sec, "bad-form")
			if err != nil {
				return nil, err
			}
			doc.Form = &Form{Line: sec.line, Entries: entries}
		case 6:
			blocks, cdefs, err := parseBody(sec.content, sec.line+1)
			if err != nil {
				return nil, err
			}
			doc.Comments = &Comments{Line: sec.line, Blocks: blocks, Definitions: cdefs}
		default:
			doc.Signature = &Signature{Line: sec.line, Args: sec.args, Data: sec.content}
		}
	}
}

// WithLayout returns src with recorded as its %PMD:layout section (with no
// trailing newline), inserting it in section order or removing it when nil.
func WithLayout(src string, recorded *string) (string, error) {
	if err := checkUTF8(src); err != nil {
		return "", err
	}
	if recorded != nil {
		if err := checkUTF8(*recorded); err != nil {
			return "", err
		}
	}
	if _, err := Parse(src); err != nil {
		return "", err
	}
	headerEnd := strings.IndexByte(src, '\n')
	if headerEnd < 0 {
		headerEnd = len(src)
	}
	sc := sectionScanner{src: src, pos: headerEnd + 1, line: 2}
	var start, end int
	for {
		at := sc.pos
		sec, err := sc.next()
		if err != nil {
			return "", err
		}
		if sec.name == "layout" {
			start, end = at, sc.pos
			break
		}
		if sec.name == "form" || sec.name == "comments" || sec.name == "signature" || sec.name == "end" {
			start, end = at, at
			break
		}
	}
	var out strings.Builder
	extra := 0
	if recorded != nil {
		extra = len(*recorded) + 16
	}
	out.Grow(len(src) + extra)
	out.WriteString(src[:start])
	if recorded != nil {
		out.WriteString(pmdMarker)
		out.WriteString("layout\n")
		out.WriteString(*recorded)
		out.WriteByte('\n')
	}
	out.WriteString(src[end:])
	return out.String(), nil
}

// WithField returns src with value recorded for form field name in %PMD:form.
// A nil value or whitespace-only value removes the entry.
func WithField(src, name string, value *string) (string, error) {
	if err := checkUTF8(src); err != nil {
		return "", err
	}
	if err := checkUTF8(name); err != nil {
		return "", err
	}
	if value != nil {
		if err := checkUTF8(*value); err != nil {
			return "", err
		}
	}
	if _, err := Parse(src); err != nil {
		return "", err
	}
	var trimmed string
	hasVal := false
	if value != nil {
		trimmed = strings.TrimSpace(*value)
		hasVal = len(trimmed) > 0
	}
	headerEnd := strings.IndexByte(src, '\n')
	if headerEnd < 0 {
		headerEnd = len(src)
	}
	sc := sectionScanner{src: src, pos: headerEnd + 1, line: 2}
	var start, end, line int
	for {
		at := sc.pos
		ln := sc.line
		sec, err := sc.next()
		if err != nil {
			return "", err
		}
		if sec.name == "form" {
			start, end, line = at, sc.pos, ln
			break
		}
		if sec.name == "comments" || sec.name == "signature" || sec.name == "end" {
			start, end, line = at, at, ln
			break
		}
	}
	if hasVal && strings.ContainsAny(trimmed, "\n\r") {
		return "", NewError(line, "bad-form", "a value is on one line")
	}
	var entries []string
	if end > start {
		raw := strings.TrimSuffix(src[start:end], "\n")
		all := strings.Split(raw, "\n")
		if len(all) > 1 {
			entries = all[1:]
		}
	}
	foundIdx := -1
	for i, entry := range entries {
		if key, _, ok := strings.Cut(entry, ":"); ok && key == name {
			foundIdx = i
			break
		}
	}
	switch {
	case foundIdx >= 0 && hasVal:
		entries[foundIdx] = name + ": " + trimmed
	case foundIdx >= 0 && !hasVal:
		entries = append(entries[:foundIdx], entries[foundIdx+1:]...)
	case foundIdx < 0 && hasVal:
		entries = append(entries, name+": "+trimmed)
	default:
		return src, nil
	}
	var out strings.Builder
	out.Grow(len(src) + len(name) + 32)
	out.WriteString(src[:start])
	out.WriteString(pmdMarker)
	out.WriteString("form\n")
	for _, entry := range entries {
		out.WriteString(entry)
		out.WriteByte('\n')
	}
	out.WriteString(src[end:])
	return out.String(), nil
}

func parseVersion(s string) (Version, bool) {
	majStr, minStr, ok := strings.Cut(s, ".")
	if !ok {
		return Version{}, false
	}
	parsePart := func(p string) (uint32, bool) {
		if len(p) == 0 {
			return 0, false
		}
		for i := range len(p) {
			if !mdlex.IsASCIIDigit(p[i]) {
				return 0, false
			}
		}
		v, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return 0, false
		}
		return uint32(v), true
	}
	maj, ok := parsePart(majStr)
	if !ok {
		return Version{}, false
	}
	minV, ok := parsePart(minStr)
	if !ok {
		return Version{}, false
	}
	return Version{Major: maj, Minor: minV}, true
}

func parseEntries(sec section, code string) ([]Entry, error) {
	if len(sec.content) == 0 {
		return nil, nil
	}
	lines := strings.Split(sec.content, "\n")
	out := make([]Entry, 0, len(lines))
	for i, line := range lines {
		key, rawVal, ok := strings.Cut(line, ":")
		val := strings.TrimSpace(rawVal)
		valid := ok && len(val) > 0 && isFieldName(key)
		if !valid {
			return nil, NewError(sec.line+1+i, code,
				"expected `key: value`, with a key of lowercase letters, digits and hyphens")
		}
		out = append(out, Entry{Key: key, Value: val})
	}
	return out, nil
}

func parseAsset(sec section) (Asset, error) {
	bad := func(msg string) error {
		return NewError(sec.line, "bad-asset", msg)
	}
	var args []string
	for part := range strings.SplitSeq(sec.args, " ") {
		if len(part) > 0 {
			args = append(args, part)
		}
	}
	if len(args) != 3 {
		return Asset{}, bad("expected `%PMD:asset <id> <media-type> <encoding>`")
	}
	id, mediaType, encName := args[0], args[1], args[2]
	if len(id) == 0 || (!mdlex.IsASCIILower(id[0]) && !mdlex.IsASCIIDigit(id[0])) {
		return Asset{}, bad("asset ids use lowercase letters, digits, `-`, `_` and `.`")
	}
	for i := range len(id) {
		c := id[i]
		if !mdlex.IsASCIILower(c) && !mdlex.IsASCIIDigit(c) && c != '-' && c != '_' && c != '.' {
			return Asset{}, bad("asset ids use lowercase letters, digits, `-`, `_` and `.`")
		}
	}
	kind, sub, ok := strings.Cut(mediaType, "/")
	if !ok || len(kind) == 0 || len(sub) == 0 {
		return Asset{}, bad("the media type must look like `image/png`")
	}
	var enc Encoding
	switch encName {
	case "utf8":
		enc = EncodingUTF8
	case "base64":
		enc = EncodingBase64
	default:
		return Asset{}, bad("the encoding must be `utf8` or `base64`")
	}
	return Asset{
		Line:      sec.line,
		ID:        id,
		MediaType: mediaType,
		Encoding:  enc,
		Data:      sec.content,
	}, nil
}
