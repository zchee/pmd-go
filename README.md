# pmd-go

A Go 1.27 reference-compatible implementation of [Portable Markdown](https://github.com/portable-markdown/spec) (PMD) covering `SPEC.md` 0.1 and `LAYOUT.md` v1: a parser and validator, stylesheet cascade, page layout engine, PDF and SVG export, and a Markdown-to-PMD compiler.

## Packages

| Package | Description |
|:--|:--|
| `github.com/zchee/pmd-go` | Top-level facade package (`doc.go`, `pmd.go`). |
| `github.com/zchee/pmd-go/parser` | Parses and validates PMD files, evaluates table formulas, edits form fields, reads and writes layout sections, and emits JSON. Zero third-party dependencies. |
| `github.com/zchee/pmd-go/style` | Parses the closed CSS subset in PMD style sections and resolves element styles via the cascade. Zero third-party dependencies. |
| `github.com/zchee/pmd-go/layout` | Lays documents out on pages, records and confirms layout sections, and exports PDF and SVG. Uses [`github.com/go-text/typesetting`](https://github.com/go-text/typesetting) (pure Go, CGo-free). |
| `github.com/zchee/pmd-go/compile` | Compiles Markdown (CommonMark 0.31.2 with pipe tables, strikethrough, task lists, alerts, autolinks, and footnotes) to canonical PMD files. Zero third-party dependencies. |
| `github.com/zchee/pmd-go/cmd/pmd-go` | The `pmd-go` command-line tool. |

## CLI Usage

```sh
go run ./cmd/pmd-go <command> <file> [<output>] [<name>=<value>...]
go run ./cmd/pmd-go pdf|svg --as-recorded <file> <output>
go run ./cmd/pmd-go compile <markdown> <output> [<style>]
```

| Command | Description |
|:--|:--|
| `check` | Reports whether the file is valid PMD. If it has a layout section, also checks that it matches the document's layout. |
| `json` | Prints the document structure as JSON. |
| `layout` | Prints the layout section produced by laying out the document. |
| `record` | Writes the file to `<output>` with its layout stored in the layout section. |
| `pdf` | Writes the pages as a PDF file to `<output>`. |
| `svg` | Writes each page as an SVG file into the directory `<output>`. |
| `recalc` | Writes the file to `<output>` with formula cells updated to their computed values. |
| `fill` | Writes the file to `<output>` with each form field `<name>` set to `<value>` (`pmd-go fill form.pmd filled.pmd email=ada@example.org day-1=yes`). `<name>=` clears a field. |
| `compile` | Compiles a Markdown file to the PMD file `<output>` (`pmd-go compile notes.md notes.pmd`). An optional third argument specifies a stylesheet replacing the built-in one. |

When a file includes a layout section, `pdf` and `svg` render directly from it and refuse to write output if it no longer matches the document. Passing `--as-recorded` right after `pdf` or `svg` renders the recorded section without verifying it.

`recalc` and `fill` re-record the layout section when present and write nothing if the resulting file is not valid PMD.

### Compiling from Markdown

`pmd-go compile notes.md notes.pmd` converts CommonMark with pipe tables, strikethrough, task lists, alerts, autolinks, and footnotes into canonical PMD syntax:

- **Meta:** YAML-subset front matter between leading `---` lines provides metadata entries; when `title` is absent, the first level-1 heading is used.
- **Images:** local image paths are embedded as assets; external URLs are kept as links.
- **Links:** links to GitHub-style heading anchors (such as `#getting-started`) assign the corresponding `id` to that heading; links to other files are flattened to text; bare URLs and email addresses are converted to links.
- **Fonts:** the built-in stylesheet embeds only the needed faces of the Noto Serif and Noto Sans Mono subsets. A custom stylesheet replaces the built-in one and embeds font files referenced with `url(<path>)`.
- **Raw HTML and math:** HTML is rejected by PMD, so comments are dropped, `<br>` becomes a line break, and other HTML tags are escaped as literal text. Math is kept as text.

## Build and Test

All specification samples, recorded reference layouts, PNG fixtures, and CommonMark test examples are vendored directly under `testdata/` (no git submodules required).

```sh
go test -race ./...
go vet ./...
go build ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
```

## License and Attribution

Licensed under the MIT License. See [`LICENSE`](LICENSE).

Third-party assets and data included in this repository remain under their respective licenses:

- **Embedded fonts (SIL Open Font License 1.1):** [`compile/fonts/`](compile/fonts/) and the sample documents under [`testdata/spec/samples/`](testdata/spec/samples/) embed subsets of Noto Serif and Noto Sans Mono, Copyright 2022 The Noto Project Authors, licensed under the SIL Open Font License, Version 1.1 ([`compile/fonts/OFL.txt`](compile/fonts/OFL.txt), [`testdata/spec/samples/OFL.txt`](testdata/spec/samples/OFL.txt)).
- **CommonMark 0.31.2 examples (CC-BY-SA 4.0):** [`testdata/commonmark/examples.txt`](testdata/commonmark/examples.txt) contains examples from the [CommonMark specification](https://spec.commonmark.org/) by John MacFarlane, licensed under the [Creative Commons Attribution-ShareAlike 4.0 International License](https://creativecommons.org/licenses/by-sa/4.0/).
- **Unicode 16.0.0 UCD tables (Unicode License v3):** [`internal/ucd16/categories.go`](internal/ucd16/categories.go), [`internal/ucd16/lb_tables.go`](internal/ucd16/lb_tables.go), and [`internal/ucd16/scripts.go`](internal/ucd16/scripts.go) are generated from the Unicode Character Database (Unicode 16.0.0), Copyright © 1991-2024 Unicode, Inc., under the [Unicode License v3](https://www.unicode.org/license.txt).
- **WHATWG HTML named character references (CC-BY 4.0):** [`internal/ucd16/entities.txt`](internal/ucd16/entities.txt) is from the [HTML Standard](https://html.spec.whatwg.org/multipage/named-characters.html), © WHATWG (Apple, Google, Mozilla, Microsoft), under the [Creative Commons Attribution 4.0 International License](https://creativecommons.org/licenses/by/4.0/).
