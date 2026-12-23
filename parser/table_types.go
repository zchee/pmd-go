package parser

// Table describes a bare table or a table directive with columns and caption.
type Table struct {
	Line          int
	Align         []Align
	Head          []TableRow
	Rows          []TableRow
	Caption       *Caption
	Columns       []Column
	HeaderColumns int
}

// Caption is the caption paragraph of a table directive.
type Caption struct {
	Line    int
	Content []Inline
	Above   bool
}

// ColumnKind identifies the declared value type of a table column.
type ColumnKind uint8

const (
	ColumnText ColumnKind = iota
	ColumnNumber
	ColumnDate
)

// Column describes a column leaf directive inside a table directive.
type Column struct {
	Line     int
	HasName  bool
	Name     string
	Kind     ColumnKind
	Decimals uint32 // for ColumnNumber
	HasUnit  bool
	Unit     string
	HasForm  bool
	Formula  string
	Classes  []string
}

// Span gives the column/row extent of an origin cell in a table.
type Span struct {
	Cols int
	Rows int
}

// Spans stores resolved spans for header and body cells.
type Spans struct {
	Head [][]Span
	Rows [][]Span
}
