// Package parser reads, validates, edits, and serializes Portable Markdown
// (PMD) 0.1 documents with zero third-party dependencies.
package parser

import "fmt"

// Error represents a parse, validity, or layout failure at a 1-based file line.
type Error struct {
	// Line is the 1-based line number in the file.
	Line int
	// Code is a stable machine-readable failure identifier such as "unclosed-fence".
	Code string
	// Message describes the failure in plain text.
	Message string
}

// NewError constructs a new *Error.
func NewError(line int, code, message string) *Error {
	return &Error{
		Line:    line,
		Code:    code,
		Message: message,
	}
}

// Error formats the error identically to the reference implementation.
func (e *Error) Error() string {
	return fmt.Sprintf("%d: %s [%s]", e.Line, e.Message, e.Code)
}
