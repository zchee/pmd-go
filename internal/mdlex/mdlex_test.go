package mdlex

import (
	"strings"
	"testing"
)

func TestNormalizeLabelUnicode16(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  foo\t\n  bar ", "FOO BAR"},
		{"ß", "SS"},
		{"ẞ", "SS"},
		{"ı", "ı"},
		{"İ", "I\u0307"},
		{"ᾳ", "ΑΙ"},
		{"αι", "ΑΙ"},
		{"ﬓ", "ՄՆ"},
	}
	for _, tc := range cases {
		if got := NormalizeLabel(tc.in); got != tc.want {
			t.Errorf("NormalizeLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLabelAtCountsInvalidContinuationBytes(t *testing.T) {
	src := "[" + strings.Repeat("\x80", MaxLabelChars+1) + "]"
	if _, ok := LabelAt(src, 0); ok {
		t.Fatalf("LabelAt accepted %d continuation bytes exceeding MaxLabelChars", MaxLabelChars+1)
	}
}

func TestHTMLAndDefinitionLexers(t *testing.T) {
	kind, ok := HTMLBlockStart("<div>")
	if !ok || kind != HTMLBlockBlankInterrupt {
		t.Fatalf("HTMLBlockStart(<div>) = (%v, %v)", kind, ok)
	}
	var miss HTMLMissing
	if n, ok := HTMLInline(`<span class="x">`, 0, &miss); !ok || n != 16 {
		t.Fatalf("HTMLInline = (%d, %v), want (16, true)", n, ok)
	}
	label, target, title, next, ok := ParseDefinition("[foo]: https://example.com \"hi\"\nrest", 0)
	if !ok || label != "foo" || target != "https://example.com" || title != "hi" || next != 32 {
		t.Fatalf("ParseDefinition = (%q, %q, %q, %d, %v)", label, target, title, next, ok)
	}
}
