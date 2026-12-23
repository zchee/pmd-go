package svgdraw

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func testSVG(inside string) (*Drawing, error) {
	return Read(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50">` + inside + `</svg>`)
}

func drawn(t *testing.T, inside string) string {
	t.Helper()
	d, err := testSVG(inside)
	if err != nil {
		t.Fatalf("testSVG(%q) unexpected error: %v", inside, err)
	}
	content, ok := strings.CutPrefix(d.Content, "1 0 0 -1 0 50 cm\nq\n")
	if !ok {
		t.Fatalf("unexpected content prefix: %q", d.Content)
	}
	content, ok = strings.CutSuffix(content, "Q\n")
	if !ok {
		t.Fatalf("unexpected content suffix: %q", d.Content)
	}
	return content
}

func TestViewBoxAndDimensions(t *testing.T) {
	d, err := Read("<?xml version=\"1.0\"?>\n<!-- a chart -->\n<svg viewBox='10 20 130 60' width=\"2in\"/>")
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if d.Width != 130 || d.Height != 60 || d.Stretch {
		t.Fatalf("got (%v, %v, %v), want (130, 60, false)", d.Width, d.Height, d.Stretch)
	}
	if d.Content != "1 0 0 -1 -10 80 cm\nq\nQ\n" {
		t.Fatalf("content = %q", d.Content)
	}

	d, err = Read(`<svg width="1in" height="48" preserveAspectRatio="none"></svg>`)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if d.Width != 96 || d.Height != 48 || !d.Stretch {
		t.Fatalf("got (%v, %v, %v), want (96, 48, true)", d.Width, d.Height, d.Stretch)
	}

	for _, bad := range []string{
		`<svg width="10"/>`,
		`<svg viewBox="0 0 10"/>`,
		`<svg viewBox="0 0 0 10"/>`,
		`<svg viewBox="0 0 1e-320 1e-320"/>`,
		`<svg width="1e-9" height="1e-9"/>`,
		`<html/>`,
		`<svg viewBox="0 0 1 1">`,
		`<svg viewBox="0 0 1 1"><g></svg>`,
		`<svg viewBox="0 0 1 1"/><svg/>`,
		`<svg viewBox=0/>`,
		``,
	} {
		_, err := Read(bad)
		var r *RefusalError
		if !errors.As(err, &r) || r.Kind != ErrBad {
			t.Errorf("Read(%q) err = %v, want ErrBad", bad, err)
		}
	}

	_, err = Read(`<svg viewBox="0 0 1 1" preserveAspectRatio="xMinYMin slice"/>`)
	var r *RefusalError
	if !errors.As(err, &r) || r.Kind != ErrUnsupported {
		t.Fatalf("preserveAspectRatio slice err = %v, want ErrUnsupported", err)
	}
}

func TestShapesFillAndStroke(t *testing.T) {
	if got, want := drawn(t, `<rect x="10" y="12" width="30" height="48"/>`), "q\n0 0 0 rg\n10 12 30 48 re\nf\nQ\n"; got != want {
		t.Errorf("default rect = %q, want %q", got, want)
	}
	if got, want := drawn(t, `<rect width="50%" height="100%" fill="#2e6e5a" stroke="red" stroke-width="2"/>`), "q\n0.1804 0.4314 0.3529 rg\n1 0 0 RG\n2 w\n4 M\n0 0 50 50 re\nB\nQ\n"; got != want {
		t.Errorf("styled rect = %q, want %q", got, want)
	}
	if got, want := drawn(t, `<line x1="1" y1="2" x2="3" y2="4" stroke="rgb(0, 128, 255)" stroke-linecap="round" stroke-linejoin="bevel" stroke-dasharray="3" stroke-dashoffset="1"/>`), "q\n0 0.502 1 RG\n1 w\n1 J\n2 j\n[3 3] 1 d\n1 2 m\n3 4 l\nS\nQ\n"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	if got, want := drawn(t, `<polygon points="0,0 10,0 5,8" fill="none" stroke="#000"/><polyline points="0 0 1 1" fill-rule="evenodd"/>`), "q\n0 0 0 RG\n1 w\n4 M\n0 0 m\n10 0 l\n5 8 l\nh\nS\nQ\nq\n0 0 0 rg\n0 0 m\n1 1 l\nf*\nQ\n"; got != want {
		t.Errorf("poly = %q, want %q", got, want)
	}

	circle := drawn(t, `<circle cx="10" cy="10" r="10"/>`)
	if !strings.HasPrefix(circle, "q\n0 0 0 rg\n20 10 m\n20 15.5228 15.5228 20 10 20 c\n") {
		t.Errorf("circle prefix mismatch: %q", circle)
	}
	if strings.Count(circle, " c\n") != 4 {
		t.Errorf("circle curve count = %d, want 4", strings.Count(circle, " c\n"))
	}

	ellipse := drawn(t, `<ellipse cx="5" cy="6" rx="4" ry="2"/>`)
	if !strings.HasPrefix(ellipse, "q\n0 0 0 rg\n9 6 m\n") || strings.Count(ellipse, " c\n") != 4 {
		t.Errorf("ellipse mismatch: %q", ellipse)
	}

	round := drawn(t, `<rect width="20" height="10" rx="50"/>`)
	if !strings.Contains(round, "10 0 m\n10 0 l\n15.5228 0 20 2.2386 20 5 c\n") {
		t.Errorf("rounded rect mismatch: %q", round)
	}

	if got := drawn(t, `<rect width="0" height="5"/><circle r="3" fill="none"/><path d="M0 0h5" visibility="hidden"/><rect width="1" height="1" display="none"/>`); got != "" {
		t.Errorf("invisible shapes emitted %q, want empty", got)
	}

	// Fill+stroke with evenodd emits B*.
	if got := drawn(t, `<rect width="5" height="5" stroke="black" fill-rule="evenodd"/>`); !strings.HasSuffix(got, "B*\nQ\n") {
		t.Errorf("evenodd fill+stroke = %q, want suffix B*\\nQ\\n", got)
	}
}

func TestGroupInheritanceAndTransforms(t *testing.T) {
	group := drawn(t, `<g fill="blue" transform="translate(10 5) scale(2)"><title>Bars</title><rect width="1" height="1"/><rect width="2" height="2" style="fill: lime; unknown: 1"/></g>`)
	want := "q\n1 0 0 1 10 5 cm\n2 0 0 2 0 0 cm\nq\n0 0 1 rg\n0 0 1 1 re\nf\nQ\nq\n0 1 0 rg\n0 0 2 2 re\nf\nQ\nQ\n"
	if group != want {
		t.Errorf("group = %q, want %q", group, want)
	}

	turned := drawn(t, `<rect width="1" height="1" transform="rotate(90)"/>`)
	if !strings.HasPrefix(turned, "q\n0 1 -1 0 0 0 cm\n") {
		t.Errorf("rotate(90) = %q", turned)
	}
	turned = drawn(t, `<rect width="1" height="1" transform="rotate(90, 10, 10) matrix(1 2 3 4 5 6),skewX(45)"/>`)
	if !strings.HasPrefix(turned, "q\n0 1 -1 0 20 0 cm\n1 2 3 4 5 6 cm\n1 0 1 1 0 0 cm\n") {
		t.Errorf("chained transform = %q", turned)
	}
	color := drawn(t, `<g color="#f00"><rect width="1" height="1" fill="currentColor"/></g>`)
	if !strings.Contains(color, "1 0 0 rg") {
		t.Errorf("currentColor = %q", color)
	}
}

func TestOpacitiesAndExtGStates(t *testing.T) {
	d, err := testSVG(`<rect width="1" height="1" fill-opacity="0.5"/><rect width="1" height="1" opacity="50%"/><rect width="1" height="1" stroke="red" stroke-opacity=".25"/>`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantOps := [][2]string{{"0.5", "1"}, {"1", "0.25"}}
	if len(d.Opacities) != len(wantOps) || d.Opacities[0] != wantOps[0] || d.Opacities[1] != wantOps[1] {
		t.Fatalf("Opacities = %v, want %v", d.Opacities, wantOps)
	}
	if strings.Count(d.Content, "/G0 gs") != 2 || strings.Count(d.Content, "/G1 gs") != 1 {
		t.Fatalf("unexpected gs references in %q", d.Content)
	}
}

func TestPathCommands(t *testing.T) {
	pathOps := func(data string) string {
		t.Helper()
		got := drawn(t, `<path d="`+data+`"/>`)
		got = strings.TrimPrefix(got, "q\n0 0 0 rg\n")
		got = strings.TrimSuffix(got, "f\nQ\n")
		return strings.TrimSpace(strings.ReplaceAll(got, "\n", " "))
	}

	tests := []struct {
		d    string
		want string
	}{
		{"M10 20 30 40L5,6l1-1H0V0h2v3z", "10 20 m 30 40 l 5 6 l 6 5 l 0 5 l 0 0 l 2 0 l 2 3 l h"},
		{"m1 1 2 0zl0 2", "1 1 m 3 1 l h 1 1 m 1 3 l"},
		{"M0 0C1 2 3 4 5 6S9 8 10 10s1 1 2 2", "0 0 m 1 2 3 4 5 6 c 7 8 9 8 10 10 c 11 12 11 11 12 12 c"},
		{"M0 0Q3 3 6 0T12 0", "0 0 m 2 2 4 2 6 0 c 8 -2 10 -2 12 0 c"},
		{"M1.5.5-1-2e1", "1.5 0.5 m -1 -20 l"},
		{"M0 0A5 5 0 0110 0", "0 0 m 0 -2.7614 2.2386 -5 5 -5 c 7.7614 -5 10 -2.7614 10 0 c"},
		{"M0 0a5 5 0 0 0 10 0", "0 0 m 0 2.7614 2.2386 5 5 5 c 7.7614 5 10 2.7614 10 0 c"},
		{"M0 0A0 5 0 0 1 10 0", "0 0 m 10 0 l"},
		{"M0 0A1e-12 1e-12 0 0 1 10 0", "0 0 m 10 0 l"},
	}
	for _, tc := range tests {
		if got := pathOps(tc.d); got != tc.want {
			t.Errorf("path(%q) = %q, want %q", tc.d, got, tc.want)
		}
	}
	if got, want := pathOps("M0 0A1 1 0 0 1 10 0"), pathOps("M0 0A5 5 0 0 1 10 0"); got != want {
		t.Errorf("scaled arc = %q, want %q", got, want)
	}

	for _, bad := range []string{"L1 1", "M1", "M0 0L1", "M0 0X1 1", "M0 0A1 1 0 2 1 5 5", "M0 0 1 1 !"} {
		_, err := testSVG(`<path d="` + bad + `"/>`)
		var r *RefusalError
		if !errors.As(err, &r) || r.Kind != ErrBad {
			t.Errorf("path(%q) err = %v, want ErrBad", bad, err)
		}
	}
}

func TestRefusals(t *testing.T) {
	for _, inside := range []string{
		`<text x="1" y="1">Label</text>`,
		`<image href="a.png"/>`,
		`<use href="#a"/>`,
		`<style>rect { fill: red }</style>`,
		`<rect width="1" height="1" fill="url(#gradient)"/>`,
		`<rect width="1" height="1" fill="rebeccapurple"/>`,
		`<rect width="1" height="1" clip-path="url(#clip)"/>`,
		`<rect width="1" height="1" style="filter: blur(2px)"/>`,
		`<g opacity="0.5"><rect width="1" height="1"/></g>`,
		`<rect width="1" height="1" stroke="red" opacity="0.5"/>`,
		`<rect width="1em" height="1"/>`,
		`<svg viewBox="0 0 1 1"/>`,
	} {
		_, err := testSVG(inside)
		var r *RefusalError
		if !errors.As(err, &r) || r.Kind != ErrUnsupported {
			t.Errorf("testSVG(%q) err = %v, want ErrUnsupported", inside, err)
		}
	}
	if got := drawn(t, `<defs><linearGradient id="a"/></defs><desc>None</desc>`); got != "" {
		t.Errorf("defs/desc emitted %q, want empty", got)
	}
	for _, bad := range []string{`<rect width="x"/>`, `<rect transform="spin(1)"/>`, `<polygon points="0 0 1"/>`} {
		_, err := testSVG(bad)
		var r *RefusalError
		if !errors.As(err, &r) || r.Kind != ErrBad {
			t.Errorf("testSVG(%q) err = %v, want ErrBad", bad, err)
		}
	}
}

func TestArcToExtremeRadii(t *testing.T) {
	cases := []struct {
		name  string
		radii [2]float64
		turn  float64
		want  string
	}{
		{"nan rx", [2]float64{math.NaN(), 5}, 0, "0 0 m\n10 0 l\n"},
		{"inf ry", [2]float64{5, math.Inf(1)}, 0, "0 0 m\n10 0 l\n"},
		{"sub-epsilon", [2]float64{1e-12, 5}, 0, "0 0 m\n10 0 l\n"},
		{"overflowing root", [2]float64{1e150, 1e150}, 0, "0 0 m\n10 0 l\n"},
		{"huge radii nan rad", [2]float64{1e308, 1e308}, 0, "0 0 m\n10 0 l\n"},
		{"nan turn", [2]float64{5, 5}, math.NaN(), "0 0 m\n10 0 l\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var o outline
			o.moveTo(0, 0)
			o.arcTo(tc.radii, tc.turn, false, true, [2]float64{10, 0})
			got := o.ops.String()
			if strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
				t.Fatalf("arcTo emitted non-finite output: %q", got)
			}
			if got != tc.want {
				t.Errorf("arcTo(%v, %v) = %q, want %q", tc.radii, tc.turn, got, tc.want)
			}
		})
	}
}
