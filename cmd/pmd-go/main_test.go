package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type cliResult struct {
	code   int
	stdout string
	stderr string
}

func (r cliResult) combined() string {
	return r.stdout + r.stderr
}

func buildBinary(t *testing.T) string {
	t.Helper()
	name := "pmd-go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func runCLI(t *testing.T, bin string, args ...string) cliResult {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			t.Fatalf("failed to run %s %v: %v", bin, args, err)
		}
		code = exitErr.ExitCode()
	}
	return cliResult{
		code:   code,
		stdout: stdout.String(),
		stderr: stderr.String(),
	}
}

func samplePath(name string) string {
	return filepath.Join("..", "..", "testdata", "spec", "samples", name)
}

func readSample(t *testing.T, name string) string {
	t.Helper()
	path := samplePath(name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sample %s: %v", path, err)
	}
	return string(data)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestRecalcWritesFormulaValues(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	changed := filepath.Join(dir, "changed.pmd")
	out := filepath.Join(dir, "out.pmd")

	text := readSample(t, "invoice.pmd")
	if !strings.Contains(text, "|   20 |      61.90 |") {
		t.Fatal("invoice.pmd missing expected quantity row")
	}
	writeTestFile(t, changed, strings.Replace(text, "|   20 |      61.90 |", "|   21 |      61.90 |", 1))

	check := runCLI(t, bin, "check", changed)
	if check.code != 1 {
		t.Fatalf("check code = %d, want 1\n%s", check.code, check.combined())
	}
	if !strings.Contains(check.combined(), "wrong-value") {
		t.Fatalf("check output missing wrong-value:\n%s", check.combined())
	}

	recalc := runCLI(t, bin, "recalc", changed, out)
	if recalc.code != 0 {
		t.Fatalf("recalc code = %d, want 0\n%s", recalc.code, recalc.combined())
	}
	if !strings.Contains(recalc.combined(), "4 lines worked out again") {
		t.Fatalf("recalc output unexpected:\n%s", recalc.combined())
	}
	if res := runCLI(t, bin, "check", out); res.code != 0 {
		t.Fatalf("check out failed (%d):\n%s", res.code, res.combined())
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read %s: %v", out, err)
	}
	var totalLine string
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "| Total due") {
			totalLine = line
			break
		}
	}
	if !strings.Contains(totalLine, "8203.16") {
		t.Fatalf("total line = %q, want 8203.16", totalLine)
	}

	again := runCLI(t, bin, "recalc", out, out)
	if again.code != 0 {
		t.Fatalf("recalc again code = %d, want 0\n%s", again.code, again.combined())
	}
	if !strings.Contains(again.combined(), "nothing to change") {
		t.Fatalf("recalc again output unexpected:\n%s", again.combined())
	}
}

func TestFillWritesValuesToFormSection(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.pmd")
	form := samplePath("form.pmd")

	fill := runCLI(t, bin, "fill", form, out, "organisation=Analytical Engines", "day-2=yes", "email=")
	if fill.code != 0 {
		t.Fatalf("fill code = %d, want 0\n%s", fill.code, fill.combined())
	}
	if !strings.Contains(fill.combined(), "3 fields filled in") {
		t.Fatalf("fill output unexpected:\n%s", fill.combined())
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read %s: %v", out, err)
	}
	text := string(data)
	idx := strings.Index(text, "%PMD:form")
	if idx < 0 {
		t.Fatalf("output missing %%PMD:form section:\n%s", text)
	}
	section := text[idx:]
	if !strings.Contains(section, "\norganisation: Analytical Engines\n") {
		t.Fatalf("form section missing organisation:\n%s", section)
	}
	if !strings.Contains(section, "\nday-2: yes\n") {
		t.Fatalf("form section missing day-2:\n%s", section)
	}
	if strings.Contains(section, "email") {
		t.Fatalf("form section should omit emptied email:\n%s", section)
	}
	if check := runCLI(t, bin, "check", out); check.code != 0 {
		t.Fatalf("check out failed (%d):\n%s", check.code, check.combined())
	}
}

func TestFillRefusesInvalidValues(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.pmd")
	form := samplePath("form.pmd")

	cases := []struct {
		value   string
		problem string
	}{
		{"colour=blue", "the body has no field named `colour`"},
		{"day-1=maybe", "`day-1` is a check"},
		{"lunch=fish", "no choice named `lunch` has the value `fish`"},
	}
	for _, tc := range cases {
		res := runCLI(t, bin, "fill", form, out, tc.value)
		if res.code != 1 {
			t.Fatalf("fill %q code = %d, want 1\n%s", tc.value, res.code, res.combined())
		}
		if !strings.Contains(res.combined(), tc.problem) {
			t.Fatalf("fill %q missing %q:\n%s", tc.value, tc.problem, res.combined())
		}
		if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fill %q wrote output file %s", tc.value, out)
		}
	}

	bare := runCLI(t, bin, "fill", form, out, "organisation")
	if bare.code != 2 {
		t.Fatalf("bare fill code = %d, want 2\n%s", bare.code, bare.combined())
	}

	// All positional arguments must be checked for '=' before semantic validation.
	mixed := runCLI(t, bin, "fill", form, out, "colour=blue", "missingeq")
	if mixed.code != 2 {
		t.Fatalf("mixed invalid fill code = %d, want 2\n%s", mixed.code, mixed.combined())
	}
	if !strings.Contains(mixed.stderr, "usage: pmd ") {
		t.Fatalf("mixed invalid fill missing usage:\n%s", mixed.stderr)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mixed invalid fill wrote output file %s", out)
	}
}

func TestRecordedLayoutIsRecordedAgain(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	recorded := filepath.Join(dir, "recorded.pmd")
	out := filepath.Join(dir, "out.pmd")
	form := samplePath("form.pmd")

	if res := runCLI(t, bin, "record", form, recorded); res.code != 0 {
		t.Fatalf("record failed (%d):\n%s", res.code, res.combined())
	}
	fill := runCLI(t, bin, "fill", recorded, out, "organisation=Analytical Engines")
	if fill.code != 0 {
		t.Fatalf("fill code = %d, want 0\n%s", fill.code, fill.combined())
	}
	if !strings.Contains(fill.combined(), "pages recorded again") {
		t.Fatalf("fill output unexpected:\n%s", fill.combined())
	}
	check := runCLI(t, bin, "check", out)
	if check.code != 0 {
		t.Fatalf("check code = %d, want 0\n%s", check.code, check.combined())
	}
	if !strings.Contains(check.combined(), "its layout section is the layout") {
		t.Fatalf("check output unexpected:\n%s", check.combined())
	}
	before, err := os.ReadFile(recorded)
	if err != nil {
		t.Fatalf("read %s: %v", recorded, err)
	}
	after, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read %s: %v", out, err)
	}
	if bytes.Equal(before, after) {
		t.Fatal("expected recorded and filled documents to differ")
	}
}

func TestStaleLayoutIsNotPainted(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	recorded := filepath.Join(dir, "recorded.pmd")
	filled := filepath.Join(dir, "filled.pmd")
	stale := filepath.Join(dir, "stale.pmd")
	pdf := filepath.Join(dir, "out.pdf")
	svg := filepath.Join(dir, "pages")
	form := samplePath("form.pmd")

	if res := runCLI(t, bin, "record", form, recorded); res.code != 0 {
		t.Fatalf("record failed (%d):\n%s", res.code, res.combined())
	}
	if res := runCLI(t, bin, "fill", recorded, filled, "full-name=Cedarstone"); res.code != 0 {
		t.Fatalf("fill failed (%d):\n%s", res.code, res.combined())
	}

	// Pages of a layout matching the document are written cleanly.
	for _, tc := range []struct{ cmd, out string }{
		{"pdf", pdf},
		{"svg", svg},
	} {
		painted := runCLI(t, bin, tc.cmd, filled, tc.out)
		if painted.code != 0 {
			t.Fatalf("%s filled code = %d, want 0\n%s", tc.cmd, painted.code, painted.combined())
		}
		if strings.Contains(painted.combined(), "warning") {
			t.Fatalf("%s filled emitted unexpected warning:\n%s", tc.cmd, painted.combined())
		}
	}
	if err := os.Remove(pdf); err != nil {
		t.Fatalf("remove %s: %v", pdf, err)
	}
	if err := os.RemoveAll(svg); err != nil {
		t.Fatalf("remove %s: %v", svg, err)
	}

	// Remove the answer by hand while leaving the recorded layout untouched.
	data, err := os.ReadFile(filled)
	if err != nil {
		t.Fatalf("read %s: %v", filled, err)
	}
	text := string(data)
	if !strings.Contains(text, "\nfull-name: Cedarstone\n") {
		t.Fatalf("filled document missing full-name:\n%s", text)
	}
	writeTestFile(t, stale, strings.Replace(text, "\nfull-name: Cedarstone\n", "\n", 1))

	for _, tc := range []struct{ cmd, out string }{
		{"pdf", pdf},
		{"svg", svg},
	} {
		refused := runCLI(t, bin, tc.cmd, stale, tc.out)
		if refused.code != 1 {
			t.Fatalf("%s stale code = %d, want 1\n%s", tc.cmd, refused.code, refused.combined())
		}
		if !strings.Contains(refused.combined(), "[stale-layout]") {
			t.Fatalf("%s stale missing [stale-layout]:\n%s", tc.cmd, refused.combined())
		}
		if !strings.Contains(refused.combined(), "--as-recorded") {
			t.Fatalf("%s stale missing --as-recorded hint:\n%s", tc.cmd, refused.combined())
		}
		if _, err := os.Stat(tc.out); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s stale wrote output %s", tc.cmd, tc.out)
		}
	}

	// With --as-recorded, the section is painted with a warning.
	for _, tc := range []struct{ cmd, out string }{
		{"pdf", pdf},
		{"svg", svg},
	} {
		painted := runCLI(t, bin, tc.cmd, "--as-recorded", stale, tc.out)
		if painted.code != 0 {
			t.Fatalf("%s --as-recorded code = %d, want 0\n%s", tc.cmd, painted.code, painted.combined())
		}
		if !strings.Contains(painted.stderr, "is not checked against the document (warning)") {
			t.Fatalf("%s --as-recorded missing warning:\n%s", tc.cmd, painted.combined())
		}
	}
	pdfData, err := os.ReadFile(pdf)
	if err != nil {
		t.Fatalf("read %s: %v", pdf, err)
	}
	if !bytes.HasPrefix(pdfData, []byte("%PDF-")) {
		t.Fatal("output PDF does not start with %PDF-")
	}
	if _, err := os.Stat(filepath.Join(svg, "page-001.svg")); err != nil {
		t.Fatalf("missing page-001.svg: %v", err)
	}

	// The option belongs only to pdf and svg.
	if res := runCLI(t, bin, "check", "--as-recorded", stale); res.code != 2 {
		t.Fatalf("check --as-recorded code = %d, want 2\n%s", res.code, res.combined())
	}
}

func TestCompileWritesMarkdownAsPMD(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }

	chart := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>` + "\n"
	writeTestFile(t, at("img/chart.svg"), chart)
	markdown := "---\ndate: 2026-12-12\n---\nNotes\n=====\n\nSome _text_ and a [link](other.md).\n\n![A chart](img/chart.svg)\n"
	writeTestFile(t, at("notes.md"), markdown)

	compileRes := runCLI(t, bin, "compile", at("notes.md"), at("notes.pmd"))
	if compileRes.code != 0 {
		t.Fatalf("compile code = %d, want 0\n%s", compileRes.code, compileRes.combined())
	}
	if !strings.Contains(compileRes.stdout, "notes.pmd: 1 pages, ") {
		t.Fatalf("compile stdout unexpected:\n%s", compileRes.stdout)
	}
	note := "notes.md:7: the link to `other.md` is left as its text"
	if !strings.Contains(compileRes.stderr, note) {
		t.Fatalf("compile stderr missing note %q:\n%s", note, compileRes.stderr)
	}
	writtenBytes, err := os.ReadFile(at("notes.pmd"))
	if err != nil {
		t.Fatalf("read notes.pmd: %v", err)
	}
	written := string(writtenBytes)
	start := "%PMD-0.1\n%PMD:meta\ntitle: Notes\ndate: 2026-12-12\n%PMD:body\n# Notes\n\nSome *text* and a link.\n\n![A chart](asset:chart)\n%PMD:style\n"
	if !strings.HasPrefix(written, start) {
		t.Fatalf("compiled PMD unexpected prefix:\n%s", written)
	}
	if check := runCLI(t, bin, "check", at("notes.pmd")); check.code != 0 {
		t.Fatalf("check notes.pmd failed (%d):\n%s", check.code, check.combined())
	}

	// Custom style sheet with embedded font resolved relative to the stylesheet.
	fontSrc := filepath.Join("..", "..", "compile", "fonts", "serif-regular.ttf")
	fontData, err := os.ReadFile(fontSrc)
	if err != nil {
		t.Fatalf("read font %s: %v", fontSrc, err)
	}
	if err := os.MkdirAll(at("look"), 0o755); err != nil {
		t.Fatalf("mkdir look: %v", err)
	}
	if err := os.WriteFile(at("look/body.ttf"), fontData, 0o644); err != nil {
		t.Fatalf("write look/body.ttf: %v", err)
	}
	style := "@font-face { font-family: \"Body\"; src: url(body.ttf); font-weight: 400; font-style: normal; }\nbody, h1, em { font-family: \"Body\"; font-weight: 400; font-style: normal; }\n"
	writeTestFile(t, at("look/plain.css"), style)

	styled := runCLI(t, bin, "compile", at("notes.md"), at("styled.pmd"), at("look/plain.css"))
	if styled.code != 0 {
		t.Fatalf("styled compile code = %d, want 0\n%s", styled.code, styled.combined())
	}
	styledBytes, err := os.ReadFile(at("styled.pmd"))
	if err != nil {
		t.Fatalf("read styled.pmd: %v", err)
	}
	styledText := string(styledBytes)
	if !strings.Contains(styledText, "src: url(asset:body);") {
		t.Fatalf("styled PMD missing rewritten font url:\n%s", styledText)
	}
	if !strings.Contains(styledText, "\n%PMD:asset body font/ttf base64\n") {
		t.Fatalf("styled PMD missing embedded font asset:\n%s", styledText)
	}

	// Missing glyph error maps back to the Markdown line and writes nothing.
	writeTestFile(t, at("arrow.md"), "Text.\n\nFrom a → b.\n")
	arrow := runCLI(t, bin, "compile", at("arrow.md"), at("arrow.pmd"))
	if arrow.code != 1 {
		t.Fatalf("arrow compile code = %d, want 1\n%s", arrow.code, arrow.combined())
	}
	wantArrow := "arrow.md:3: no embedded font has a glyph for `→` (U+2192) [missing-glyph]. The built-in fonts hold Latin text: give a style sheet with a font that has it"
	if !strings.Contains(arrow.stderr, wantArrow) {
		t.Fatalf("arrow stderr unexpected:\n%s\nwant substring:\n%s", arrow.stderr, wantArrow)
	}
	if _, err := os.Stat(at("arrow.pmd")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("arrow.pmd should not have been written")
	}

	// Missing image error maps back to the Markdown line and writes nothing.
	writeTestFile(t, at("gone.md"), "![x](gone.png)\n")
	gone := runCLI(t, bin, "compile", at("gone.md"), at("gone.pmd"))
	if gone.code != 1 {
		t.Fatalf("gone compile code = %d, want 1\n%s", gone.code, gone.combined())
	}
	if !strings.Contains(gone.stderr, "gone.md:1: image `gone.png`: ") {
		t.Fatalf("gone stderr unexpected:\n%s", gone.stderr)
	}
	if _, err := os.Stat(at("gone.pmd")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("gone.pmd should not have been written")
	}
}

func TestSmokeCommands(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	minimal := samplePath("minimal.pmd")

	check := runCLI(t, bin, "check", minimal)
	if check.code != 0 || !strings.Contains(check.stdout, "minimal.pmd: ok") {
		t.Fatalf("check minimal failed (%d):\n%s", check.code, check.combined())
	}

	jsonRes := runCLI(t, bin, "json", minimal)
	if jsonRes.code != 0 {
		t.Fatalf("json minimal failed (%d):\n%s", jsonRes.code, jsonRes.combined())
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(jsonRes.stdout), &parsed); err != nil {
		t.Fatalf("json output invalid: %v\n%s", err, jsonRes.stdout)
	}
	if parsed["pmd"] != "0.1" {
		t.Fatalf("json pmd = %v, want 0.1", parsed["pmd"])
	}

	form := samplePath("form.pmd")

	layoutRes := runCLI(t, bin, "layout", form)
	if layoutRes.code != 0 || strings.TrimSpace(layoutRes.stdout) == "" {
		t.Fatalf("layout form failed (%d):\n%s", layoutRes.code, layoutRes.combined())
	}

	recorded := filepath.Join(dir, "recorded.pmd")
	recRes := runCLI(t, bin, "record", form, recorded)
	if recRes.code != 0 || !strings.Contains(recRes.stdout, "pages recorded,") {
		t.Fatalf("record form failed (%d):\n%s", recRes.code, recRes.combined())
	}
	checkRec := runCLI(t, bin, "check", recorded)
	if checkRec.code != 0 || !strings.Contains(checkRec.stdout, "its layout section is the layout of the document") {
		t.Fatalf("check recorded failed (%d):\n%s", checkRec.code, checkRec.combined())
	}

	pdf := filepath.Join(dir, "out.pdf")
	pdfRes := runCLI(t, bin, "pdf", form, pdf)
	if pdfRes.code != 0 || !strings.Contains(pdfRes.stdout, "pages,") {
		t.Fatalf("pdf form failed (%d):\n%s", pdfRes.code, pdfRes.combined())
	}
	pdfBytes, err := os.ReadFile(pdf)
	if err != nil {
		t.Fatalf("read pdf: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatal("pdf output does not start with %PDF-")
	}

	svgDir := filepath.Join(dir, "svg-pages")
	svgRes := runCLI(t, bin, "svg", form, svgDir)
	if svgRes.code != 0 || !strings.Contains(svgRes.stdout, "pages written to "+svgDir) {
		t.Fatalf("svg form failed (%d):\n%s", svgRes.code, svgRes.combined())
	}
	page1, err := os.ReadFile(filepath.Join(svgDir, "page-001.svg"))
	if err != nil {
		t.Fatalf("read page-001.svg: %v", err)
	}
	if !strings.Contains(string(page1), "<svg") {
		t.Fatalf("page-001.svg missing <svg tag:\n%s", page1)
	}
}

func TestInvalidArgsAndIOErrorsExit2(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	minimal := samplePath("minimal.pmd")
	missing := filepath.Join(dir, "missing.pmd")
	badOut := filepath.Join(dir, "no-such-dir", "out.pmd")
	notes := filepath.Join(dir, "notes.md")
	writeTestFile(t, notes, "# Title\n\nBody.\n")

	usageCases := [][]string{
		{},
		{"unknown", minimal},
		{"check"},
		{"check", minimal, "extra"},
		{"json"},
		{"layout"},
		{"record", minimal},
		{"pdf", minimal},
		{"svg", minimal},
		{"recalc", minimal},
		{"fill", minimal, filepath.Join(dir, "out.pmd")},
		{"compile", notes},
		{"compile", notes, "a", "b", "c"},
		{"pdf", "--as-recorded", minimal},
		{"svg", "--as-recorded", minimal},
		{"check", "--as-recorded", minimal},
		{"record", "--as-recorded", minimal, filepath.Join(dir, "out.pmd")},
	}
	for _, args := range usageCases {
		res := runCLI(t, bin, args...)
		if res.code != 2 {
			t.Errorf("args %v: code = %d, want 2\n%s", args, res.code, res.combined())
		}
		if !strings.Contains(res.stderr, "usage: pmd ") {
			t.Errorf("args %v: stderr missing usage:\n%s", args, res.stderr)
		}
	}

	form := samplePath("form.pmd")
	ioCases := [][]string{
		{"check", missing},
		{"compile", missing, filepath.Join(dir, "out.pmd")},
		{"compile", notes, filepath.Join(dir, "out.pmd"), filepath.Join(dir, "missing.css")},
		{"record", form, badOut},
		{"pdf", form, badOut},
		{"compile", notes, badOut},
	}
	for _, args := range ioCases {
		res := runCLI(t, bin, args...)
		if res.code != 2 {
			t.Errorf("io args %v: code = %d, want 2\n%s", args, res.code, res.combined())
		}
	}
}

func TestInvalidUTF8Exits2(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	badPMD := filepath.Join(dir, "bad.pmd")
	badMD := filepath.Join(dir, "bad.md")
	badCSS := filepath.Join(dir, "bad.css")
	goodMD := filepath.Join(dir, "good.md")
	out := filepath.Join(dir, "out")

	invalid := []byte{'#', ' ', 0xff, 0xfe, '\n'}
	for _, p := range []string{badPMD, badMD, badCSS} {
		if err := os.WriteFile(p, invalid, 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	writeTestFile(t, goodMD, "# Title\n\nBody.\n")

	cases := []struct {
		args []string
		file string
	}{
		{[]string{"check", badPMD}, badPMD},
		{[]string{"json", badPMD}, badPMD},
		{[]string{"layout", badPMD}, badPMD},
		{[]string{"record", badPMD, out}, badPMD},
		{[]string{"pdf", badPMD, out}, badPMD},
		{[]string{"svg", badPMD, out}, badPMD},
		{[]string{"recalc", badPMD, out}, badPMD},
		{[]string{"fill", badPMD, out, "a=b"}, badPMD},
		{[]string{"compile", badMD, out}, badMD},
		{[]string{"compile", goodMD, out, badCSS}, badCSS},
	}
	for _, tc := range cases {
		res := runCLI(t, bin, tc.args...)
		if res.code != 2 {
			t.Errorf("args %v: code = %d, want 2\n%s", tc.args, res.code, res.combined())
		}
		want := tc.file + ": stream did not contain valid UTF-8"
		if !strings.Contains(res.stderr, want) {
			t.Errorf("args %v: stderr = %q, want substring %q", tc.args, res.stderr, want)
		}
		if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("args %v: unexpectedly wrote output %s", tc.args, out)
		}
	}
}

func TestCompileAbsoluteAssetPaths(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	assetDir := filepath.Join(dir, "assets")
	workDir := filepath.Join(dir, "work")
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", assetDir, err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", workDir, err)
	}

	absImg := filepath.Join(assetDir, "abs-chart.svg")
	chart := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>` + "\n"
	writeTestFile(t, absImg, chart)

	fontSrc := filepath.Join("..", "..", "compile", "fonts", "serif-regular.ttf")
	fontData, err := os.ReadFile(fontSrc)
	if err != nil {
		t.Fatalf("read font %s: %v", fontSrc, err)
	}
	absFont := filepath.Join(assetDir, "abs-body.ttf")
	if err := os.WriteFile(absFont, fontData, 0o644); err != nil {
		t.Fatalf("write %s: %v", absFont, err)
	}

	mdPath := filepath.Join(workDir, "doc.md")
	cssPath := filepath.Join(workDir, "custom.css")
	outPath := filepath.Join(workDir, "doc.pmd")

	md := "# Absolute Paths\n\n![Abs chart](" + absImg + ")\n"
	css := "@font-face { font-family: \"AbsBody\"; src: url(" + absFont + "); font-weight: 400; font-style: normal; }\nbody, h1 { font-family: \"AbsBody\"; font-weight: 400; font-style: normal; }\n"
	writeTestFile(t, mdPath, md)
	writeTestFile(t, cssPath, css)

	res := runCLI(t, bin, "compile", mdPath, outPath, cssPath)
	if res.code != 0 {
		t.Fatalf("compile abs paths code = %d, want 0\n%s", res.code, res.combined())
	}
	outBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read %s: %v", outPath, err)
	}
	outText := string(outBytes)
	if !strings.Contains(outText, "![Abs chart](asset:abs-chart)") {
		t.Fatalf("compiled PMD missing embedded absolute image:\n%s", outText)
	}
	if !strings.Contains(outText, "src: url(asset:abs-body);") {
		t.Fatalf("compiled PMD missing embedded absolute font url:\n%s", outText)
	}
	if check := runCLI(t, bin, "check", outPath); check.code != 0 {
		t.Fatalf("check %s failed (%d):\n%s", outPath, check.code, check.combined())
	}
}
