// Package pmd provides a pure-Go implementation of Portable Markdown (PMD)
// conforming to SPEC.md 0.1 and LAYOUT.md v1.
//
// This root package serves as the top-level facade for the pmd-go module
// (github.com/zchee/pmd-go), exposing the common entry points for reading,
// validating, laying out, rendering, and compiling PMD documents.
//
// # Subpackages
//
// Callers that only need part of the pipeline can import the subpackages
// directly:
//
//   - github.com/zchee/pmd-go/parser parses and validates PMD documents,
//     evaluates table formulas, reads and writes layout sections, edits
//     form fields, and emits JSON. It has zero third-party dependencies.
//   - github.com/zchee/pmd-go/style parses the closed CSS subset used in
//     PMD style sections and resolves element styles through the cascade.
//   - github.com/zchee/pmd-go/layout paginates documents, records and
//     confirms layout sections, and renders pages to PDF and SVG using
//     github.com/go-text/typesetting (pure Go, CGo-free).
//   - github.com/zchee/pmd-go/compile compiles CommonMark and GitHub
//     Flavored Markdown documents into canonical PMD files with embedded
//     assets and subsetted fonts.
//
// # Command-Line Tool
//
// The command-line interface lives in github.com/zchee/pmd-go/cmd/pmd-go
// and provides subcommands for checking, inspecting, recording layout,
// exporting PDF and SVG, recalculating formulas, filling form fields, and
// compiling Markdown to PMD.
package pmd
