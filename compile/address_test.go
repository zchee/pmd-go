package compile

import (
	"strings"
	"testing"
	"time"
)

func markAddresses(text string) string {
	var out strings.Builder
	at := 0
	for _, a := range Addresses(text, true) {
		addr := text[a.Start:a.End]
		out.WriteString(text[at:a.Start])
		out.WriteByte('<')
		out.WriteString(addr)
		out.WriteByte('>')
		if a.Target != addr {
			out.WriteByte('(')
			out.WriteString(a.Target)
			out.WriteByte(')')
		}
		at = a.End
	}
	out.WriteString(text[at:])
	return out.String()
}

func TestAddressesGFMExamples(t *testing.T) {
	cases := [][2]string{
		{"www.commonmark.org", "<www.commonmark.org>(http://www.commonmark.org)"},
		{"Visit www.commonmark.org/help for more information.", "Visit <www.commonmark.org/help>(http://www.commonmark.org/help) for more information."},
		{"Visit www.commonmark.org.", "Visit <www.commonmark.org>(http://www.commonmark.org)."},
		{"Visit www.commonmark.org/a.b.", "Visit <www.commonmark.org/a.b>(http://www.commonmark.org/a.b)."},
		{"www.google.com/search?q=Markup+(business)", "<www.google.com/search?q=Markup+(business)>(http://www.google.com/search?q=Markup+(business))"},
		{"www.google.com/search?q=Markup+(business)))", "<www.google.com/search?q=Markup+(business)>(http://www.google.com/search?q=Markup+(business))))"},
		{"(www.google.com/search?q=Markup+(business))", "(<www.google.com/search?q=Markup+(business)>(http://www.google.com/search?q=Markup+(business)))"},
		{"www.google.com/search?q=(business))+ok", "<www.google.com/search?q=(business))+ok>(http://www.google.com/search?q=(business))+ok)"},
		{"www.google.com/search?q=commonmark&hl=en", "<www.google.com/search?q=commonmark&hl=en>(http://www.google.com/search?q=commonmark&hl=en)"},
		{"www.google.com/search?q=commonmark&hl;", "<www.google.com/search?q=commonmark>(http://www.google.com/search?q=commonmark)&hl;"},
		{"www.commonmark.org/he<lp", "<www.commonmark.org/he>(http://www.commonmark.org/he)<lp"},
		{"http://commonmark.org", "<http://commonmark.org>"},
		{"(Visit https://encrypted.google.com/search?q=Markup+(business))", "(Visit <https://encrypted.google.com/search?q=Markup+(business)>)"},
		{"foo@bar.baz", "<foo@bar.baz>(mailto:foo@bar.baz)"},
		{"hello@mail+xyz.example isn't valid, but hello+xyz@mail.example is.", "hello@mail+xyz.example isn't valid, but <hello+xyz@mail.example>(mailto:hello+xyz@mail.example) is."},
		{"a.b-c_d@a.b", "<a.b-c_d@a.b>(mailto:a.b-c_d@a.b)"},
		{"a.b-c_d@a.b.", "<a.b-c_d@a.b>(mailto:a.b-c_d@a.b)."},
		{"a.b-c_d@a.b-", "a.b-c_d@a.b-"},
		{"a.b-c_d@a.b_", "a.b-c_d@a.b_"},
	}
	for _, tc := range cases {
		if got := markAddresses(tc[0]); got != tc[1] {
			t.Errorf("Addresses(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestAddressesBoundaries(t *testing.T) {
	cases := [][2]string{
		{"*https://a.example* (www.a.example)", "*<https://a.example>* (<www.a.example>(http://www.a.example))"},
		{"~https://a.example~ (me@a.example)", "~<https://a.example>~ (<me@a.example>(mailto:me@a.example))"},
		{"a\u00a0https://a.example\nwww.a.example", "a\u00a0<https://a.example>\n<www.a.example>(http://www.a.example)"},
		{`xhttps://a.example "https://a.example"`, `xhttps://a.example "https://a.example"`},
		{"mailto:me@a.example, x/me@a.example", "mailto:me@a.example, x/me@a.example"},
		{"ftp://a.example and file://a.example", "ftp://a.example and file://a.example"},
	}
	for _, tc := range cases {
		if got := markAddresses(tc[0]); got != tc[1] {
			t.Errorf("Addresses(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
	if got := Addresses("https://a.example", false); len(got) != 0 {
		t.Errorf("expected empty when starts=false, got %v", got)
	}
	if got := Addresses("x https://a.example", false); len(got) != 1 {
		t.Errorf("expected 1 match after space when starts=false, got %v", got)
	}
}

func TestAddressesHostRules(t *testing.T) {
	cases := [][2]string{
		{"http://localhost:3000 www. https:// www.x", "http://localhost:3000 www. https:// <www.x>(http://www.x)"},
		{"www.a.b.c_d www.a.b_c.d", "www.a.b.c_d www.a.b_c.d"},
		{"www.a_b.c.d", "<www.a_b.c.d>(http://www.a_b.c.d)"},
		{"https://é.example/é?x=1#y", "<https://é.example/é?x=1#y>"},
		{"https://a.example... https://a.example/?!", "<https://a.example>... <https://a.example/>?!"},
		{"https://a.example/x_y_ and https://a.example/a;", "<https://a.example/x_y>_ and <https://a.example/a>;"},
		{"me@localhost me@a.example-b.c @a.example me@", "me@localhost <me@a.example-b.c>(mailto:me@a.example-b.c) @a.example me@"},
		{"a@b.c@d.e www.a.example_", "a@b.c@d.e www.a.example_"},
	}
	for _, tc := range cases {
		if got := markAddresses(tc[0]); got != tc[1] {
			t.Errorf("Addresses(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestAddressesLinearTime(t *testing.T) {
	start := time.Now()
	for _, piece := range []string{"www._", "_a", "a@", "@a.", "(www.a", "https://a.b_", "a.a@a.a"} {
		text := strings.Repeat(piece, 200_000/len(piece))
		_ = Addresses(text, true)
	}
	if elapsed := time.Since(start); elapsed >= 5*time.Second {
		t.Fatalf("Addresses took too long: %v", elapsed)
	}
}
