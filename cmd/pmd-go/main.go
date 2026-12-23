// Command pmd-go checks, inspects, lays out, edits, renders, and compiles
// Portable Markdown (PMD) 0.1 documents.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/zchee/pmd-go/compile"
	"github.com/zchee/pmd-go/layout"
	"github.com/zchee/pmd-go/parser"
)

const usageText = `usage: pmd <command> <file> [<output>] [<name>=<value>...]
       pmd pdf|svg --as-recorded <file> <output>
       pmd compile <markdown> <output> [<style>]

commands:
  check   report whether the file is valid PMD. If it has a layout section,
          also whether that is the layout of the document
  json    print the document's structure as JSON
  layout  print the layout section that the document's layout gives
  record  write the file to <output> with its layout in the layout section
  pdf     write the pages as the PDF file <output>
  svg     write each page as an SVG file into the directory <output>
  recalc  write the file to <output> with every cell that a formula is about
          holding what the formula gives
  fill    write the file to <output> with each form field <name> holding
          <value>. ` + "`<name>=`" + ` empties a field
  compile write the Markdown file as the PMD file <output>, with its images
          embedded. <style> is a style sheet to use in place of the built-in
          one, and the fonts it names with ` + "`url(<path>)`" + ` are embedded

pdf and svg paint from the layout section if the file has one, and write
nothing unless it is the layout of the document. With --as-recorded they
paint the section as it is, and do not check it. recalc and fill record
the layout again if the file has a layout section.`

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func usage() int {
	fmt.Fprintln(os.Stderr, usageText)
	return exitUsage
}

func readUTF8File(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", path, err)
		return "", false
	}
	if !utf8.Valid(data) {
		fmt.Fprintf(os.Stderr, "%s: stream did not contain valid UTF-8\n", path)
		return "", false
	}
	return string(data), true
}

func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", path, err)
		return err
	}
	return nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// differingLines counts how many lines differ between before and after.
func differingLines(before, after string) int {
	a := splitLines(before)
	b := splitLines(after)
	same := 0
	for i := range min(len(a), len(b)) {
		if a[i] == b[i] {
			same++
		}
	}
	return max(len(a), len(b)) - same
}

func saidMessage(command string, lines, fieldCount int) string {
	if lines == 0 {
		return "nothing to change"
	}
	if command == "recalc" {
		if lines == 1 {
			return "1 line worked out again"
		}
		return fmt.Sprintf("%d lines worked out again", lines)
	}
	if fieldCount == 1 {
		return "1 field filled in"
	}
	return fmt.Sprintf("%d fields filled in", fieldCount)
}

func run(args []string) int {
	if len(args) >= 3 && len(args) <= 4 && args[0] == "compile" {
		var style *string
		if len(args) == 4 {
			style = &args[3]
		}
		return runCompile(args[1], args[2], style)
	}

	// The one option there is comes right after its command.
	asRecorded := false
	if len(args) >= 2 && (args[0] == "pdf" || args[0] == "svg") && args[1] == "--as-recorded" {
		asRecorded = true
		args = append([]string{args[0]}, args[2:]...)
	}

	var command, path, output string
	var values []string
	switch {
	case len(args) == 2 && (args[0] == "check" || args[0] == "json" || args[0] == "layout"):
		command, path = args[0], args[1]
	case len(args) == 3 && (args[0] == "record" || args[0] == "pdf" || args[0] == "svg" || args[0] == "recalc"):
		command, path, output = args[0], args[1], args[2]
	case len(args) >= 4 && args[0] == "fill":
		command, path, output, values = args[0], args[1], args[2], args[3:]
	default:
		return usage()
	}

	read, ok := readUTF8File(path)
	if !ok {
		return exitUsage
	}

	// Commands that change the text do so first, so that what they write
	// is checked as any other file is.
	var changed *string
	switch command {
	case "recalc":
		text, editErr := parser.Recalculated(read)
		if editErr != nil {
			fmt.Fprintf(os.Stderr, "%s:%s\n", path, editErr)
			return exitError
		}
		changed = &text
	case "fill":
		type fieldSpec struct {
			name  string
			value string
		}
		specs := make([]fieldSpec, len(values))
		for i, spec := range values {
			name, value, ok := strings.Cut(spec, "=")
			if !ok {
				return usage()
			}
			specs[i] = fieldSpec{name: name, value: value}
		}
		text := read
		for _, spec := range specs {
			next, editErr := parser.WithField(text, spec.name, new(spec.value))
			if editErr != nil {
				fmt.Fprintf(os.Stderr, "%s:%s\n", path, editErr)
				return exitError
			}
			text = next
		}
		changed = &text
	}

	edit := changed != nil
	src := read
	if edit {
		src = *changed
	}

	doc, err := parser.Parse(src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s:%s\n", path, err)
		return exitError
	}
	problems := parser.Check(doc)
	if len(problems) > 0 {
		for _, problem := range problems {
			fmt.Fprintf(os.Stderr, "%s:%s\n", path, problem)
		}
		return exitError
	}
	if command == "json" {
		fmt.Println(parser.ToJSON(doc))
		return exitOK
	}

	// A viewer paints what the layout section says; everything else lays
	// the document out.
	painted := (command == "pdf" || command == "svg") && doc.Layout != nil
	// Pages are for someone else to read, so the section is painted only
	// if it matches the document's layout, or if --as-recorded was passed.
	if painted && !asRecorded {
		res, confirmErr := layout.Compute(doc)
		if confirmErr == nil {
			confirmErr = res.Confirm(doc.Layout)
		}
		if confirmErr != nil {
			fmt.Fprintf(os.Stderr, "%s:%s\n", path, confirmErr)
			fmt.Fprintf(
				os.Stderr,
				"%s: nothing is written. `pmd record` records the layout again, and `pmd %s --as-recorded` paints the section as it is\n",
				path,
				command,
			)
			return exitError
		}
	}
	if painted && asRecorded {
		fmt.Fprintf(os.Stderr, "%s: the layout section is not checked against the document (warning)\n", path)
	}

	if command == "check" && doc.Layout == nil {
		fmt.Printf("%s: ok\n", path)
		return exitOK
	}
	// With no layout section, the changed text is the whole answer.
	if edit && doc.Layout == nil {
		if writeFile(output, []byte(src)) != nil {
			return exitUsage
		}
		fmt.Printf("%s: %s\n", output, saidMessage(command, differingLines(read, src), len(values)))
		return exitOK
	}

	var res *layout.Result
	if painted {
		res, err = layout.Paint(doc)
	} else {
		res, err = layout.Compute(doc)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s:%s\n", path, err)
		return exitError
	}
	for _, warning := range res.Warnings {
		fmt.Fprintf(os.Stderr, "%s:%s (warning)\n", path, warning)
	}

	switch command {
	case "check":
		if confirmErr := res.Confirm(doc.Layout); confirmErr != nil {
			fmt.Fprintf(os.Stderr, "%s:%s\n", path, confirmErr)
			return exitError
		}
		fmt.Printf("%s: ok, and its layout section is the layout of the document\n", path)
	case "layout":
		fmt.Println(res.Record())
	case "record", "recalc", "fill":
		recorded, recErr := parser.WithLayout(src, new(res.Record()))
		if recErr != nil {
			fmt.Fprintf(os.Stderr, "%s:%s\n", path, recErr)
			return exitError
		}
		before, after := len(src), len(recorded)
		if writeFile(output, []byte(recorded)) != nil {
			return exitUsage
		}
		pages := len(res.Pages)
		if edit {
			said := saidMessage(command, differingLines(read, src), len(values))
			fmt.Printf("%s: %s, %d pages recorded again\n", output, said, pages)
		} else {
			fmt.Printf("%s: %d pages recorded, %d bytes from %d\n", output, pages, after, before)
		}
	case "pdf":
		pdf, pdfErr := res.PDF(doc)
		if pdfErr != nil {
			fmt.Fprintf(os.Stderr, "%s:%s\n", path, pdfErr)
			return exitError
		}
		if writeFile(output, pdf) != nil {
			return exitUsage
		}
		fmt.Printf("%s: %d pages, %d bytes\n", output, len(res.Pages), len(pdf))
	case "svg":
		if err := os.MkdirAll(output, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %s\n", output, err)
			return exitUsage
		}
		for i := range len(res.Pages) {
			file := fmt.Sprintf("%s/page-%03d.svg", output, i+1)
			if writeFile(file, []byte(res.PageSVG(i))) != nil {
				return exitUsage
			}
		}
		source := ""
		if painted {
			source = " from the layout section"
		}
		fmt.Printf("%s: %d pages written to %s%s\n", path, len(res.Pages), output, source)
	}
	return exitOK
}

// runCompile compiles markdown into the PMD file output. Nothing is written
// if the resulting document would be invalid or could not be laid out.
func runCompile(markdown, output string, style *string) int {
	source, ok := readUTF8File(markdown)
	if !ok {
		return exitUsage
	}
	var sheet *string
	if style != nil {
		text, ok := readUTF8File(*style)
		if !ok {
			return exitUsage
		}
		sheet = &text
	}

	// Relative paths resolve beside the file that names them; absolute paths
	// are used as-is.
	beside := func(file, path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(filepath.Dir(file), path)
	}
	load := func(origin compile.Origin, path string) ([]byte, error) {
		var file string
		switch origin {
		case compile.OriginMarkdown:
			file = beside(markdown, path)
		case compile.OriginStyle:
			base := ""
			if style != nil {
				base = *style
			}
			file = beside(base, path)
		}
		return os.ReadFile(file)
	}

	compiled, err := compile.Compile(source, compile.Sources{
		Style: sheet,
		Load:  load,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s:%s\n", markdown, err)
		return exitError
	}
	for _, note := range compiled.Notes {
		fmt.Fprintf(os.Stderr, "%s:%d: %s (note)\n", markdown, note.Line, note.Text)
	}

	// The document is structurally valid; layout checks whether its fonts
	// cover every character of its text.
	var res *layout.Result
	doc, err := parser.Parse(compiled.Text)
	if err == nil {
		res, err = layout.Compute(doc)
	}
	if err != nil {
		if pe, ok := errors.AsType[*parser.Error](err); ok {
			// The built-in fonts are cut down to Latin text.
			hint := ""
			if pe.Code == "missing-glyph" && style == nil {
				hint = ". The built-in fonts hold Latin text: give a style sheet with a font that has it"
			}
			if line, mapped := compiled.MarkdownLine(pe.Line); mapped {
				fmt.Fprintf(os.Stderr, "%s:%d: %s [%s]%s\n", markdown, line, pe.Message, pe.Code, hint)
			} else {
				fmt.Fprintf(os.Stderr, "%s: the PMD file cannot be laid out: at its line %s%s\n", markdown, pe, hint)
			}
		} else {
			fmt.Fprintf(os.Stderr, "%s: the PMD file cannot be laid out: %s\n", markdown, err)
		}
		return exitError
	}
	for _, warning := range res.Warnings {
		fmt.Fprintf(os.Stderr, "%s:%s (warning)\n", output, warning)
	}
	if writeFile(output, []byte(compiled.Text)) != nil {
		return exitUsage
	}
	fmt.Printf("%s: %d pages, %d bytes\n", output, len(res.Pages), len(compiled.Text))
	return exitOK
}
