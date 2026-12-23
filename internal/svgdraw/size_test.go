package svgdraw

import "testing"

func TestSVGSize(t *testing.T) {
	wrap := func(root string) (int64, int64, bool) {
		return SVGSize("<?xml version=\"1.0\"?>\n<!-- c -->\n" + root)
	}

	tests := []struct {
		name   string
		src    string
		wantW  int64
		wantH  int64
		wantOK bool
	}{
		{
			name:   "unitless and px",
			src:    `<?xml version="1.0"?><svg width="100" height='50px'>`,
			wantW:  75_000,
			wantH:  37_500,
			wantOK: true,
		},
		{
			name:   "in and mm",
			src:    `<svg width="1in" height="25.4mm"/>`,
			wantW:  72_000,
			wantH:  72_000,
			wantOK: true,
		},
		{
			name:   "pt and cm",
			src:    `<svg width="12pt" height="2.54cm"/>`,
			wantW:  12_000,
			wantH:  72_000,
			wantOK: true,
		},
		{
			name:   "plus sign and fractional decimals",
			src:    `<svg width="+10.5px" height=".25in"/>`,
			wantW:  7_875,
			wantH:  18_000,
			wantOK: true,
		},
		{
			name:   "more than six decimals truncates to six",
			src:    `<svg width="1.0000009pt" height="2.1234567pt"/>`,
			wantW:  1_000,
			wantH:  2_123,
			wantOK: true,
		},
		{
			name:   "exact mm rounding",
			src:    `<svg width="1mm" height="10mm"/>`,
			wantW:  2_835,
			wantH:  28_346,
			wantOK: true,
		},
		{
			name:   "viewBox fallback",
			src:    `<svg viewBox="0 0 130 60" role="img">`,
			wantW:  97_500,
			wantH:  45_000,
			wantOK: true,
		},
		{
			name:   "viewBox comma separated with decimals",
			src:    `<svg viewBox="0,0,10.5,4">`,
			wantW:  7_875,
			wantH:  3_000,
			wantOK: true,
		},
		{
			name:   "percentage falls back to viewBox",
			src:    `<svg width="100%" height="50" viewBox="0 0 8 4">`,
			wantW:  6_000,
			wantH:  3_000,
			wantOK: true,
		},
		{
			name:   "bom and doctype internal subset",
			src:    "\ufeff<!DOCTYPE svg [ <!ENTITY a \"b>\"> ]>\n<svg width=\"2\" height=\"2\">",
			wantW:  1_500,
			wantH:  1_500,
			wantOK: true,
		},
		{
			name:   "doctype without internal subset",
			src:    `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg width="4pt" height="8pt">`,
			wantW:  4_000,
			wantH:  8_000,
			wantOK: true,
		},
		{
			name:   "percentage without viewBox",
			src:    `<svg width="100%">`,
			wantOK: false,
		},
		{
			name:   "viewBox with units rejected",
			src:    `<svg viewBox="0 0 10px 20px">`,
			wantOK: false,
		},
		{
			name:   "malformed duplicate viewBox clears previous value",
			src:    `<svg viewBox="0 0 10 20" viewBox="0 0 -1 -1">`,
			wantOK: false,
		},
		{
			name:   "unparseable duplicate viewBox clears previous value",
			src:    `<svg viewBox="0 0 10 20" viewBox="0 0 1234567890123 1">`,
			wantOK: false,
		},
		{
			name:   "empty svg tag",
			src:    `<svg>`,
			wantOK: false,
		},
		{
			name:   "wrong element name prefix",
			src:    `<svgx width="1" height="1">`,
			wantOK: false,
		},
		{
			name:   "unclosed comment",
			src:    `<!-- oops <svg width="1" height="1">`,
			wantOK: false,
		},
		{
			name:   "unclosed xml declaration",
			src:    `<?xml version="1.0"`,
			wantOK: false,
		},
		{
			name:   "unclosed doctype",
			src:    `<!DOCTYPE svg`,
			wantOK: false,
		},
		{
			name:   "too many whole digits",
			src:    `<svg width="1234567890123" height="1">`,
			wantOK: false,
		},
		{
			name:   "negative length rejected",
			src:    `<svg width="-10" height="10">`,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, h, ok := SVGSize(tc.src)
			if ok != tc.wantOK || w != tc.wantW || h != tc.wantH {
				t.Fatalf("SVGSize(%q) = (%d, %d, %v), want (%d, %d, %v)",
					tc.src, w, h, ok, tc.wantW, tc.wantH, tc.wantOK)
			}
		})
	}

	if w, h, ok := wrap(`<svg width="100" height='50px'>`); !ok || w != 75_000 || h != 37_500 {
		t.Fatalf("wrapped SVGSize = (%d, %d, %v), want (75000, 37500, true)", w, h, ok)
	}
}
