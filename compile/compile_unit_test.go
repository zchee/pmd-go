package compile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

const testChartSVG = "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\">\n  <rect width=\"10\" height=\"10\"/>\n</svg>\n"

func testLoad(origin Origin, path string) ([]byte, error) {
	switch {
	case origin == OriginMarkdown && (path == "chart.svg" || path == "img/my chart.svg"):
		return []byte(testChartSVG), nil
	case origin == OriginMarkdown && path == "marker.svg":
		return []byte(strings.Replace(testChartSVG, "</svg>", "<!--\n%PMD:end\n-->\n</svg>", 1)), nil
	case origin == OriginMarkdown && path == "dot.png":
		return []byte("\x89PNG\r\n\x1a\n"), nil
	case origin == OriginMarkdown && path == "notes.txt":
		return []byte("notes"), nil
	case origin == OriginStyle:
		return os.ReadFile(filepath.Join("fonts", path))
	default:
		return nil, errors.New("no such file")
	}
}

func compileWith(markdown string, style *string) (*Compiled, error) {
	return Compile(markdown, Sources{Style: style, Load: testLoad})
}

func mustCompile(t *testing.T, markdown string) *Compiled {
	t.Helper()
	c, err := compileWith(markdown, nil)
	if err != nil {
		t.Fatalf("Compile(%q) failed: %v", markdown, err)
	}
	return c
}

func pmdSection(t *testing.T, file, name string) string {
	t.Helper()
	marker := "%PMD:" + name + "\n"
	idx := strings.Index(file, marker)
	if idx < 0 {
		t.Fatalf("no %s section in:\n%s", name, file)
	}
	rest := file[idx+len(marker):]
	if strings.HasPrefix(rest, "%PMD:") {
		return ""
	}
	end := strings.Index(rest, "\n%PMD:")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func compiledBody(t *testing.T, markdown string) string {
	t.Helper()
	return pmdSection(t, mustCompile(t, markdown).Text, "body")
}

func compiledNotes(t *testing.T, markdown string) []string {
	t.Helper()
	ns := mustCompile(t, markdown).Notes
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = fmt.Sprintf("%d: %s", n.Line, n.Text)
	}
	return out
}

func TestWriteBodyReturnsUntypedNilError(t *testing.T) {
	body, err := WriteBody([]parser.Block{pBlock(tInline("hello"))})
	if err != nil {
		t.Fatalf("expected exact nil error, got %T (%v)", err, err)
	}
	if body != "hello" {
		t.Fatalf("body = %q, want %q", body, "hello")
	}
}

func TestCompileRejectsInvalidUTF8(t *testing.T) {
	if _, err := compileWith("bad\xffutf8", nil); err == nil {
		t.Fatal("expected error for invalid UTF-8 markdown")
	}
	badStyle := "body { /* \xfe */ }"
	if _, err := compileWith("ok", &badStyle); err == nil {
		t.Fatal("expected error for invalid UTF-8 style")
	}
}

func TestCompileNormalizesNUL(t *testing.T) {
	got := compiledBody(t, "a\x00b")
	if got != "a\uFFFDb" {
		t.Fatalf("got %q, want %q", got, "a\uFFFDb")
	}
}

func TestCompileDeepQuotesDoNotOverflow(t *testing.T) {
	deep := strings.Repeat("> ", 300_000) + "a"
	_, err := compileWith(deep, nil)
	ce, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("expected *Error, got %T: %v", err, err)
	}
	if ce.Line == nil || *ce.Line != 1 || !strings.HasSuffix(ce.Text, "[too-deep]") {
		t.Fatalf("unexpected error: %v", ce)
	}
}

func TestTaskBoxSuppressesLinkDefinition(t *testing.T) {
	md := "- [x] [a]: https://example.com\n\n[a]"
	if got := compiledBody(t, md); got != "- [x] \\[a]: <https://example.com>\n\n[a]" {
		t.Fatalf("got:\n%s", got)
	}
	wantNotes := []string{"1: the address `https://example.com` is written as a link"}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Fatalf("notes = %v, want %v", got, wantNotes)
	}
}

func TestLinkDefBeforeSetextRuleSingleNote(t *testing.T) {
	md := "[a]: https://example.com\n---"
	if got := compiledBody(t, md); got != "---" {
		t.Fatalf("got %q, want %q", got, "---")
	}
	wantNotes := []string{"1: a definition that no link and no image names is left out"}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Fatalf("notes = %v, want %v", got, wantNotes)
	}
}

func TestLinkDefBeforePipeTable(t *testing.T) {
	md := "[a]: https://example.com\n| Col |\n|---|\n| [a] |"
	c := mustCompile(t, md)
	if got := pmdSection(t, c.Text, "body"); got != "| Col |\n|---|\n| [a](https://example.com) |" {
		t.Fatalf("got:\n%s", got)
	}
	if ns := c.Notes; len(ns) != 0 {
		t.Fatalf("unexpected notes: %v", ns)
	}
	lines := strings.Split(c.Text, "\n")
	for i, l := range lines {
		if l == "| Col |" {
			mdLine, ok := c.MarkdownLine(i + 1)
			if !ok || mdLine != 2 {
				t.Fatalf("MarkdownLine(| Col |) = (%d, %v), want (2, true)", mdLine, ok)
			}
			return
		}
	}
	t.Fatal("table header line not found in compiled output")
}

func TestEscapedGFMAlertStaysBlockquote(t *testing.T) {
	md := "> \\[!NOTE]\n> Plain quote."
	if got := compiledBody(t, md); got != "> [!NOTE]\n> Plain quote." {
		t.Fatalf("got:\n%s", got)
	}
}

func TestFrontMatterRejectsKelvinSignKey(t *testing.T) {
	md := "---\ntitle: T\n\u212aey: value\n---\n\nbody"
	c := mustCompile(t, md)
	if got := pmdSection(t, c.Text, "meta"); got != "title: T" {
		t.Fatalf("meta = %q, want %q", got, "title: T")
	}
	wantNotes := []string{"3: `\u212aey: value` is not a meta entry that PMD holds: it is left out"}
	if got := compiledNotes(t, md); !slices.Equal(got, wantNotes) {
		t.Fatalf("notes = %v, want %v", got, wantNotes)
	}
}

func TestFootnoteEscapedBracketLabel(t *testing.T) {
	md := "Ref[^a\\]b].\n\n[^a\\]b]: Note text."
	want := "Ref[\\[a\\\\\\]b\\]](#fn-a--b).\n\n::: footnote {#fn-a--b}\n[a\\\\]b] Note text.\n:::"
	if got := compiledBody(t, md); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
