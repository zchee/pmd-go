package svgdraw

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestFormatNumber(t *testing.T) {
	tests := []struct {
		value  float64
		places int
		want   string
	}{
		{1.0, 4, "1"},
		{-0.00001, 4, "0"},
		{0.5, 4, "0.5"},
		{100.0, 4, "100"},
		{-12.34567, 4, "-12.3457"},
		{1.0 / 3.0, 6, "0.333333"},
		{0.0, 4, "0"},
		{math.Copysign(0, -1), 4, "0"},
		{math.NaN(), 4, "0"},
		{math.Inf(1), 4, "0"},
		{math.Inf(-1), 4, "0"},
	}
	for _, tc := range tests {
		if got := FormatNumber(tc.value, tc.places); got != tc.want {
			t.Errorf("FormatNumber(%v, %d) = %q, want %q", tc.value, tc.places, got, tc.want)
		}
	}
}

func TestParseTree(t *testing.T) {
	src := `<?xml version="1.0"?><!-- c --><![CDATA[ignored]]><!DOCTYPE svg><svg viewBox="0 0 10 10"><g id="a"><rect width='2' height="3"/></g></svg>`
	root, ok := parseTree(src)
	if !ok || root.name != "svg" || len(root.children) != 1 || root.children[0].name != "g" {
		t.Fatalf("parseTree valid SVG failed: ok=%v root=%+v", ok, root)
	}
	if v, found := root.children[0].attr("id"); !found || v != "a" {
		t.Fatalf("attr(id) = (%q, %v), want (\"a\", true)", v, found)
	}

	nested := "<svg>" + strings.Repeat("<g>", 64) + strings.Repeat("</g>", 64) + "</svg>"
	if _, ok := parseTree(nested); ok {
		t.Fatalf("expected depth >= 64 to fail")
	}

	for _, bad := range []string{
		"",
		"<svg>",
		"<svg><g></svg>",
		"<svg/><svg/>",
		"<svg viewBox=0/>",
		"<!DOCTYPE svg [ <!ENTITY x 'y'> ]><svg/>",
		"<!-- unclosed",
		"<svg a b=\"1\"/>",
	} {
		if _, ok := parseTree(bad); ok {
			t.Errorf("parseTree(%q) succeeded, want failure", bad)
		}
	}
}

func TestParseColorAndLength(t *testing.T) {
	colors := []struct {
		in   string
		want [3]uint8
	}{
		{"#f0a", [3]uint8{255, 0, 170}},
		{"#2e6e5a", [3]uint8{46, 110, 90}},
		{"rgb(0, 128, 255)", [3]uint8{0, 128, 255}},
		{"rgb(0%, 50%, 100%)", [3]uint8{0, 127, 255}}, // 50 * 2.55 = 127.49999999999999 in IEEE 754
		{"Orange", [3]uint8{255, 165, 0}},
		{"grey", [3]uint8{128, 128, 128}},
	}
	for _, tc := range colors {
		got, err := parseColor(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("parseColor(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"#12", "#12345z", "rgb(1,2)", "rgb(1,2,3,4)", "rebeccapurple"} {
		_, err := parseColor(bad)
		var r *RefusalError
		if !errors.As(err, &r) || r.Kind != ErrUnsupported {
			t.Errorf("parseColor(%q) err = %v, want ErrUnsupported", bad, err)
		}
	}

	whole := 200.0
	lengths := []struct {
		in    string
		whole *float64
		want  float64
	}{
		{"10", nil, 10},
		{"10px", nil, 10},
		{"12pt", nil, 16},
		{"1in", nil, 96},
		{"25.4mm", nil, 96},
		{"2.54cm", nil, 96},
		{"50%", &whole, 100},
	}
	for _, tc := range lengths {
		got, err := parseLength(tc.in, tc.whole)
		if err != nil || math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("parseLength(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
	}
	if _, err := parseLength("1em", nil); err == nil {
		t.Error("parseLength(1em) succeeded, want error")
	}
	if _, err := parseLength("50%", nil); err == nil {
		t.Error("parseLength(50%% without whole) succeeded, want error")
	}
}

func TestParseTransforms(t *testing.T) {
	ms, err := parseTransforms("translate(10) scale(2, 3) skewY(45)")
	if err != nil || len(ms) != 3 {
		t.Fatalf("parseTransforms = (%v, %v), want 3 matrices", ms, err)
	}
	if ms[0] != [6]float64{1, 0, 0, 1, 10, 0} {
		t.Errorf("translate(10) = %v", ms[0])
	}
	if ms[1] != [6]float64{2, 0, 0, 3, 0, 0} {
		t.Errorf("scale(2,3) = %v", ms[1])
	}
	if math.Abs(ms[2][1]-1.0) > 1e-9 {
		t.Errorf("skewY(45) = %v", ms[2])
	}
	for _, bad := range []string{"spin(1)", "skewX(90)", "skewY(90)", "skewX(-90)", "skewX(270)"} {
		if _, err := parseTransforms(bad); err == nil {
			t.Errorf("parseTransforms(%q) succeeded, want error", bad)
		}
	}
}
