package compile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/parser"
)

// singleMetaKeys are the PMD metadata keys allowed at most once per file.
var singleMetaKeys = []string{"title", "date", "lang", "subject"}

type underText struct {
	key   string
	line  int
	kept  bool
	lines []string
	gap   bool
	lost  bool
}

// frontMatterMeta parses YAML-subset front matter lines into PMD meta entries,
// appending diagnostics to notes for omitted or folded values. line is the
// 1-based line number of the opening "---".
func frontMatterMeta(text string, line int, notes *[]Note) []parser.Entry {
	var entries []parser.Entry
	var listKey string
	var hasList bool
	var under *underText

	lines := splitLines(text)
	for index, raw := range lines {
		curLine := line + 1 + index
		entry := strings.TrimSpace(raw)
		if under != nil {
			if entry == "" {
				under.gap = len(under.lines) > 0
				continue
			}
			if raw[0] == ' ' || raw[0] == '\t' {
				under.lost = under.lost || under.gap || (under.kept && len(under.lines) > 0)
				under.gap = false
				under.lines = append(under.lines, entry)
				continue
			}
			closeUnder(&entries, under, notes)
			under = nil
		}
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		item, isItem := strings.CutPrefix(entry, "- ")
		if isItem {
			item = strings.TrimSpace(item)
		}
		var pairKey, pairVal string
		isPair := false
		if raw[0] != ' ' && raw[0] != '\t' && raw[0] != '-' {
			if k, v, ok := strings.Cut(entry, ":"); ok {
				pairKey = strings.TrimSpace(k)
				pairVal = strings.TrimSpace(v)
				isPair = true
			}
		}

		switch {
		case isPair:
			hasList = false
			if pairVal == "" {
				listKey = pairKey
				hasList = true
			} else if kept, ok := textMark(pairVal); ok {
				under = &underText{
					key:  pairKey,
					line: curLine,
					kept: kept,
				}
			} else if inner, ok := stripBracketList(pairVal); ok {
				for part := range strings.SplitSeq(inner, ",") {
					p := strings.TrimSpace(part)
					if p != "" {
						addMetaEntry(&entries, pairKey, unquoted(p), curLine, notes)
					}
				}
			} else {
				addMetaEntry(&entries, pairKey, unquoted(pairVal), curLine, notes)
			}
		case isItem && hasList:
			addMetaEntry(&entries, listKey, unquoted(item), curLine, notes)
		default:
			hasList = false
			*notes = append(*notes, Note{
				Line: curLine,
				Text: "this line of the front matter is not `key: value`: it is left out",
			})
		}
	}
	if under != nil {
		closeUnder(&entries, under, notes)
	}
	return entries
}

func stripBracketList(value string) (string, bool) {
	if inner, ok := strings.CutPrefix(value, "["); ok {
		if inner, ok := strings.CutSuffix(inner, "]"); ok {
			return inner, true
		}
	}
	return "", false
}

func addMetaEntry(entries *[]parser.Entry, key, value string, line int, notes *[]Note) {
	k := strings.ReplaceAll(strings.ToLower(key), "_", "-")
	switch k {
	case "authors":
		k = "author"
	case "keywords":
		k = "keyword"
	}
	for _, e := range *entries {
		if e.Key == k && e.Value == value {
			return
		}
	}
	held := slices.Contains(singleMetaKeys, k) && slices.ContainsFunc(*entries, func(e parser.Entry) bool {
		return e.Key == k
	})
	if held {
		*notes = append(*notes, Note{
			Line: line,
			Text: fmt.Sprintf("a file has one `%s`: this one is left out", k),
		})
		return
	}
	if !metaHolds(k, value) {
		*notes = append(*notes, Note{
			Line: line,
			Text: fmt.Sprintf("`%s: %s` is not a meta entry that PMD holds: it is left out", k, value),
		})
		return
	}
	*entries = append(*entries, parser.Entry{Key: k, Value: value})
}

func closeUnder(entries *[]parser.Entry, under *underText, notes *[]Note) {
	before := len(*entries)
	addMetaEntry(entries, under.key, strings.Join(under.lines, " "), under.line, notes)
	if under.lost && len(*entries) > before {
		*notes = append(*notes, Note{
			Line: under.line,
			Text: fmt.Sprintf("the lines of `%s` are one line in its entry, with a space between them", under.key),
		})
	}
}

// textMark parses YAML block scalar indicators ('>' or '|', optionally followed
// by a chomp sign and indentation digit and trailing comment).
func textMark(value string) (kept bool, ok bool) {
	if value == "" {
		return false, false
	}
	switch value[0] {
	case '>':
		kept = false
	case '|':
		kept = true
	default:
		return false, false
	}
	after := value[1:]
	marks := after
	if idx := strings.IndexAny(after, " \t"); idx >= 0 {
		marks = after[:idx]
	}
	signs, digits := 0, 0
	for i := range len(marks) {
		switch marks[i] {
		case '+', '-':
			signs++
		case '1', '2', '3', '4', '5', '6', '7', '8', '9':
			digits++
		default:
			return false, false
		}
	}
	if signs > 1 || digits > 1 {
		return false, false
	}
	rest := strings.TrimLeft(after[len(marks):], " \t")
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return false, false
	}
	return kept, true
}

func unquoted(value string) string {
	for _, q := range []string{`"`, `'`} {
		if rest, ok := strings.CutPrefix(value, q); ok {
			if rest, ok := strings.CutSuffix(rest, q); ok {
				if !strings.Contains(rest, q) {
					return strings.TrimSpace(rest)
				}
			}
		}
	}
	return value
}

func metaHolds(key, value string) bool {
	if !isMetaKey(key) {
		return false
	}
	if value == "" || strings.ContainsAny(value, "\n\r") {
		return false
	}
	switch key {
	case "date":
		return isDate(value)
	case "lang":
		return isLanguageTag(value)
	}
	return true
}

func isMetaKey(key string) bool {
	if key == "" || key[0] < 'a' || key[0] > 'z' {
		return false
	}
	for i := range len(key) {
		b := key[i]
		if !((b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-') {
			return false
		}
	}
	return true
}

// isLanguageTag checks the shape of a BCP 47 tag: 2 or 3 ASCII letters,
// followed by hyphen-separated parts of 1 to 8 ASCII letters or digits.
func isLanguageTag(tag string) bool {
	parts := strings.Split(tag, "-")
	primary := parts[0]
	if len(primary) != 2 && len(primary) != 3 {
		return false
	}
	for i := range len(primary) {
		if !isASCIIAlphaByte(primary[i]) {
			return false
		}
	}
	for _, part := range parts[1:] {
		if len(part) < 1 || len(part) > 8 {
			return false
		}
		for i := range len(part) {
			if !isASCIIAlnumByte(part[i]) {
				return false
			}
		}
	}
	return true
}

// isDate validates YYYY-MM-DD optionally followed by Thh:mm:ss and Z or ±hh:mm.
func isDate(value string) bool {
	num := func(s string, digits int) (uint32, string, bool) {
		if len(s) < digits {
			return 0, "", false
		}
		head := s[:digits]
		for i := range digits {
			if head[i] < '0' || head[i] > '9' {
				return 0, "", false
			}
		}
		n, err := strconv.ParseUint(head, 10, 32)
		if err != nil {
			return 0, "", false
		}
		return uint32(n), s[digits:], true
	}
	year, s, ok := num(value, 4)
	if !ok || !strings.HasPrefix(s, "-") {
		return false
	}
	month, s, ok := num(s[1:], 2)
	if !ok || !strings.HasPrefix(s, "-") {
		return false
	}
	day, s, ok := num(s[1:], 2)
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
	if s == "" {
		return true
	}
	if !strings.HasPrefix(s, "T") {
		return false
	}
	hour, s, ok := num(s[1:], 2)
	if !ok || !strings.HasPrefix(s, ":") {
		return false
	}
	minute, s, ok := num(s[1:], 2)
	if !ok || !strings.HasPrefix(s, ":") {
		return false
	}
	second, s, ok := num(s[1:], 2)
	if !ok || hour > 23 || minute > 59 || second > 59 {
		return false
	}
	if s == "Z" {
		return true
	}
	if s == "" || (s[0] != '+' && s[0] != '-') {
		return false
	}
	oh, s, ok := num(s[1:], 2)
	if !ok || !strings.HasPrefix(s, ":") {
		return false
	}
	om, s, ok := num(s[1:], 2)
	if !ok || oh > 23 || om > 59 || s != "" {
		return false
	}
	return true
}

// splitLines matches Rust's str::lines(): drops a single trailing '\n'.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}
