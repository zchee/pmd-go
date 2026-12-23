package ucd16

import (
	"bufio"
	"compress/gzip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCategories(t *testing.T) {
	if len(punctuationRanges) == 0 || punctuationRanges[0].lo <= 0x7F {
		t.Fatalf("unexpected first range: %+v", punctuationRanges[0])
	}
	for i := 1; i < len(punctuationRanges); i++ {
		if punctuationRanges[i-1].hi+1 >= punctuationRanges[i].lo {
			t.Fatalf("ranges not strictly sorted/disjoint at %d", i)
		}
	}
	for _, r := range "!£«»—×˜©。€😀\U0001FBCA" {
		if !IsPunctuation(r) {
			t.Errorf("IsPunctuation(%q) = false, want true", r)
		}
	}
	for _, r := range "aé中7٣\u0301 \u00A0\u0378\U0010FFFF" {
		if IsPunctuation(r) {
			t.Errorf("IsPunctuation(%q) = true, want false", r)
		}
	}
	asciiCount := 0
	for r := rune(0); r < 0x80; r++ {
		if IsPunctuation(r) {
			asciiCount++
		}
	}
	if asciiCount != 32 {
		t.Errorf("ascii punctuation count = %d, want 32", asciiCount)
	}
	for _, r := range "\t\n\f\r \u00A0\u1680\u2000\u200A\u202F\u205F\u3000" {
		if !IsWhitespace(r) {
			t.Errorf("IsWhitespace(%q) = false, want true", r)
		}
	}
	for _, r := range "\v\u0085\u200B\u2028a" {
		if IsWhitespace(r) {
			t.Errorf("IsWhitespace(%q) = true, want false", r)
		}
	}
}

func TestEntities(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(entitiesData, "\n"), "\n")
	if len(lines) != 2125 {
		t.Fatalf("entity count = %d, want 2125", len(lines))
	}
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"&copy;", "©", true},
		{"&amp;", "&", true},
		{"&nbsp;", "\u00a0", true},
		{"&AElig;", "Æ", true},
		{"&zwnj;", "\u200c", true},
		{"&NotEqualTilde;", "\u2242\u0338", true},
		{"&CounterClockwiseContourIntegral;", "∳", true},
		{"&#169;", "©", true},
		{"&#xA9;", "©", true},
		{"&#Xa9;", "©", true},
		{"&#1234567;", "\ufffd", true},
		{"&#x10FFFF;", "\U0010ffff", true},
		{"&#0;", "\ufffd", true},
		{"&#xD800;", "\ufffd", true},
		{"&Copy;", "", false},
		{"&copy", "", false},
		{"&;", "", false},
		{"&#;", "", false},
		{"&#x;", "", false},
		{"&#12345678;", "", false},
		{"&#x1234567;", "", false},
	}
	for _, tc := range cases {
		got, n, ok := Reference(tc.in)
		if ok != tc.ok {
			t.Errorf("Reference(%q) ok=%v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if ok && (got != tc.want || n != len(tc.in)) {
			t.Errorf("Reference(%q) = (%q, %d), want (%q, %d)", tc.in, got, n, tc.want, len(tc.in))
		}
	}
	if got := Unescape(`a\+b &amp; c\d &x; \`); got != `a+b & c\d &x; \` {
		t.Errorf("Unescape = %q", got)
	}
	if got := Unescape("f&ouml;&ouml;"); got != "föö" {
		t.Errorf("Unescape = %q", got)
	}
}

func TestScripts(t *testing.T) {
	if s := LookupScript('A'); s != ScriptLatin || s.ShortTag() != [4]byte{'L', 'a', 't', 'n'} {
		t.Errorf("Latin: %v %q", s, s.ShortTag())
	}
	if s := LookupScript('Ω'); s != ScriptGreek || s.ShortTag() != [4]byte{'G', 'r', 'e', 'k'} {
		t.Errorf("Greek: %v %q", s, s.ShortTag())
	}
	if s := LookupScript('Ж'); s != ScriptCyrillic {
		t.Errorf("Cyrillic: %v", s)
	}
	if s := LookupScript('漢'); s != ScriptHan {
		t.Errorf("Han: %v", s)
	}
	if s := LookupScript('あ'); s != ScriptHiragana {
		t.Errorf("Hiragana: %v", s)
	}
	if s := LookupScript('ア'); s != ScriptKatakana {
		t.Errorf("Katakana: %v", s)
	}
	if s := LookupScript('한'); s != ScriptHangul {
		t.Errorf("Hangul: %v", s)
	}
	if s := LookupScript('א'); s != ScriptHebrew {
		t.Errorf("Hebrew: %v", s)
	}
	if s := LookupScript('ع'); s != ScriptArabic || s.FullName() != "Arabic" {
		t.Errorf("Arabic: %v %q", s, s.FullName())
	}
	if s := LookupScript(' '); s != ScriptCommon {
		t.Errorf("Common: %v", s)
	}
	if s := LookupScript('\u0301'); s != ScriptInherited {
		t.Errorf("Inherited: %v", s)
	}
}

func TestLineBreaksBasic(t *testing.T) {
	got := LineBreaks("hello world\nfoo")
	// Expected break before "world" (6, allowed), after "\n" (12, mandatory), end (15, mandatory)
	want := []BreakOpportunity{
		{Pos: 6, Kind: BreakAllowed},
		{Pos: 12, Kind: BreakMandatory},
		{Pos: 15, Kind: BreakMandatory},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("idx %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	// Verify Unicode 15.0.0 behavior (no LB20a): break between '-' and '>'.
	arrow := LineBreaks(" -> ")
	wantArrow := []BreakOpportunity{
		{Pos: 1, Kind: BreakAllowed},
		{Pos: 2, Kind: BreakAllowed},
		{Pos: 4, Kind: BreakMandatory},
	}
	if len(arrow) != len(wantArrow) {
		t.Fatalf("arrow got %+v, want %+v", arrow, wantArrow)
	}
	for i := range wantArrow {
		if arrow[i] != wantArrow[i] {
			t.Fatalf("arrow idx %d: got %+v, want %+v", i, arrow[i], wantArrow[i])
		}
	}
}

func TestLineBreaksUnicode15(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "ucd15", "LineBreakTest.txt.gz")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	}()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip %s: %v", path, err)
	}
	defer func() {
		if err := gz.Close(); err != nil {
			t.Errorf("close gzip %s: %v", path, err)
		}
	}()

	sc := bufio.NewScanner(gz)
	total, failed := 0, 0
	for sc.Scan() {
		line := strings.TrimSpace(strings.SplitN(sc.Text(), "#", 2)[0])
		if line == "" {
			continue
		}
		toks := strings.Fields(line)
		var buf strings.Builder
		var wantPos []int
		hasSurrogate := false
		for _, tok := range toks {
			switch tok {
			case "÷":
				if buf.Len() > 0 {
					wantPos = append(wantPos, buf.Len())
				}
			case "×":
				// no break
			default:
				cp, err := strconv.ParseUint(tok, 16, 32)
				if err != nil {
					t.Fatalf("bad token %q in %q", tok, line)
				}
				r := rune(cp)
				if !utf8.ValidRune(r) {
					hasSurrogate = true
					break
				}
				buf.WriteRune(r)
			}
		}
		if hasSurrogate {
			continue
		}
		total++
		opps := LineBreaks(buf.String())
		gotPos := make([]int, len(opps))
		for i, o := range opps {
			gotPos[i] = o.Pos
		}
		match := len(gotPos) == len(wantPos)
		if match {
			for i := range wantPos {
				if gotPos[i] != wantPos[i] {
					match = false
					break
				}
			}
		}
		if !match {
			failed++
			if failed <= 15 {
				t.Logf("MISMATCH: %s | got=%v want=%v", sc.Text(), gotPos, wantPos)
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	if failed > 0 {
		t.Fatalf("%d / %d Unicode 15.0.0 LineBreakTest cases failed", failed, total)
	}
}

func TestCaseFoldAndAlphanumeric(t *testing.T) {
	foldCases := []struct {
		r    rune
		want string
	}{
		{'a', "A"},
		{'Z', "Z"},
		{'ı', "ı"},
		{'İ', "I\u0307"},
		{'ß', "SS"},
		{'ẞ', "SS"},
		{'ﬀ', "FF"},
		{'ᾳ', "ΑΙ"},
		{'ΐ', "Ι\u0308\u0301"},
		{'և', "ԵՒ"},
		{'ﬓ', "ՄՆ"},
	}
	for _, tc := range foldCases {
		var b strings.Builder
		AppendCaseFold(&b, tc.r)
		if got := b.String(); got != tc.want {
			t.Errorf("AppendCaseFold(U+%04X %q) = %q, want %q", tc.r, tc.r, got, tc.want)
		}
	}

	for _, r := range []rune{'a', 'Z', '0', '9', 'é', '中', 'ा', 'Ⓐ', '²', '٣'} {
		if !IsAlphanumeric(r) {
			t.Errorf("IsAlphanumeric(U+%04X %q) = false, want true", r, r)
		}
	}
	for _, r := range []rune{-1, 0, ' ', ':', '-', '!', '。', '😀'} {
		if IsAlphanumeric(r) {
			t.Errorf("IsAlphanumeric(U+%04X %q) = true, want false", r, r)
		}
	}
}
