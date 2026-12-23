package parser

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/zchee/pmd-go/internal/mdlex"
	"github.com/zchee/pmd-go/internal/num128"
)

// Number returns the cell's raw text if this column holds numbers and cell
// holds a valid canonical number for this column's decimal precision.
func (c *Column) Number(cell Cell) (string, bool) {
	if c.Kind != ColumnNumber {
		return "", false
	}
	text, ok := cell.Text()
	if !ok {
		return "", false
	}
	if _, ok := num128.ParseCell(text, c.Decimals); !ok {
		return "", false
	}
	return text, true
}

func isTableName(name string) bool {
	if len(name) == 0 || !mdlex.IsASCIILower(name[0]) {
		return false
	}
	for i := range len(name) {
		b := name[i]
		if !mdlex.IsASCIILower(b) && !mdlex.IsASCIIDigit(b) && b != '_' {
			return false
		}
	}
	return true
}

func parseTableCount(value string, maxVal int) (int, bool) {
	if len(value) == 0 || len(value) > 9 {
		return 0, false
	}
	for i := range len(value) {
		if !mdlex.IsASCIIDigit(value[i]) {
			return 0, false
		}
	}
	if value != "0" && value[0] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	if err != nil || n > maxVal {
		return 0, false
	}
	return n, true
}

func parseColumn(line int, attrs Attrs) (Column, error) {
	bad := func(msg string) error {
		return NewError(line, "bad-column", msg)
	}
	if attrs.HasID {
		return Column{}, bad("a column has no id")
	}
	var col Column
	col.Line = line
	col.Classes = attrs.Classes
	kind := ColumnText
	hasDecimals := false
	var decimals uint32
	for _, p := range attrs.Pairs {
		switch p.Key {
		case "name":
			if !isTableName(p.Value) {
				return Column{}, bad(fmt.Sprintf("`%s` is not a name such as `net` or `unit_price`", p.Value))
			}
			col.HasName = true
			col.Name = p.Value
		case "type":
			switch p.Value {
			case "text":
				kind = ColumnText
			case "number":
				kind = ColumnNumber
			case "date":
				kind = ColumnDate
			default:
				return Column{}, bad(fmt.Sprintf("`%s` is not a type: `text`, `number` or `date`", p.Value))
			}
		case "decimals":
			n, ok := parseTableCount(p.Value, num128.MaxDecimals)
			if !ok {
				return Column{}, bad(fmt.Sprintf("`decimals` is a number from 0 to %d", num128.MaxDecimals))
			}
			hasDecimals = true
			decimals = uint32(n)
		case "unit":
			if len(p.Value) == 0 {
				return Column{}, bad("`unit` is not empty")
			}
			col.HasUnit = true
			col.Unit = p.Value
		case "is":
			col.HasForm = true
			col.Formula = p.Value
		default:
			return Column{}, bad(fmt.Sprintf("a column has no `%s`", p.Key))
		}
	}
	if kind == ColumnNumber {
		col.Kind = ColumnNumber
		if hasDecimals {
			col.Decimals = decimals
		}
	} else {
		if hasDecimals || col.HasUnit {
			return Column{}, bad("`decimals` and `unit` need `type=number`")
		}
		col.Kind = kind
	}
	if col.HasForm && col.Kind != ColumnNumber {
		return Column{}, NewError(line, "bad-formula", "a formula gives numbers, so its column needs `type=number`")
	}
	return col, nil
}

func notANumberMsg(text string, decimals uint32) string {
	switch decimals {
	case 0:
		return fmt.Sprintf("`%s` is not a whole number such as `-1250`", text)
	case 1:
		return fmt.Sprintf("`%s` is not a number with 1 decimal such as `-1250.5`", text)
	default:
		return fmt.Sprintf("`%s` is not a number with %d decimals such as `-1250.%s`",
			text, decimals, strings.Repeat("5", int(decimals)))
	}
}

// BareTable returns a Table view of a standalone BlockTable node.
func BareTable(block *Block) (*Table, bool) {
	if block == nil || block.Kind != BlockTable {
		return nil, false
	}
	return &Table{
		Line:  block.Line,
		Align: block.Align,
		Head:  block.Head,
		Rows:  block.Rows,
	}, true
}

// ReadTable parses a table directive starting on line from its attrs and children.
func ReadTable(line int, attrs Attrs, children []Block) (*Table, error) {
	bad := func(ln int, msg string) error {
		return NewError(ln, "bad-table", msg)
	}
	var columns []Column
	var tbl *Table
	var caption *Caption
	for i := range children {
		child := &children[i]
		switch {
		case child.Kind == BlockDirective && child.Name == "column":
			if tbl != nil || caption != nil {
				return nil, NewError(child.Line, "bad-column", "the `column` lines come first in a `table` directive")
			}
			col, err := parseColumn(child.Line, child.Attrs)
			if err != nil {
				return nil, err
			}
			if col.HasName {
				for _, prev := range columns {
					if prev.HasName && prev.Name == col.Name {
						return nil, NewError(child.Line, "bad-column", fmt.Sprintf("two columns are named `%s`", col.Name))
					}
				}
			}
			columns = append(columns, col)
		case child.Kind == BlockTable && tbl == nil:
			tbl, _ = BareTable(child)
		case child.Kind == BlockTable:
			return nil, bad(child.Line, "a `table` directive holds one table")
		case child.Kind == BlockParagraph && caption == nil:
			caption = &Caption{
				Line:    child.Line,
				Content: child.Content,
				Above:   tbl == nil,
			}
		case child.Kind == BlockParagraph:
			return nil, bad(child.Line, "a `table` directive holds one paragraph, its caption")
		default:
			return nil, bad(child.Line, "a `table` directive holds `column` lines, a table and its caption")
		}
	}
	if tbl == nil {
		return nil, bad(line, "a `table` directive holds a table")
	}
	width := len(tbl.Align)
	if len(columns) > 0 && len(columns) != width {
		return nil, NewError(columns[0].Line, "bad-column",
			fmt.Sprintf("the table has %d columns, and %d `column` lines", width, len(columns)))
	}
	headerCols := 0
	if raw, ok := attrs.Get("header-columns"); ok {
		n, ok := parseTableCount(raw, width)
		if !ok {
			return nil, bad(line, "`header-columns` is a number of the table's columns")
		}
		headerCols = n
	}
	tbl.Caption = caption
	tbl.Columns = columns
	tbl.HeaderColumns = headerCols
	return tbl, nil
}

// Check validates cell spans, column value types, and table formulas.
func (t *Table) Check(errors *[]*Error) {
	t.checkWithFixes(errors, nil)
}

func (t *Table) checkWithFixes(errs *[]*Error, fixes *[]tableFix) {
	if _, err := t.Spans(); err != nil {
		if pe, ok := errors.AsType[*Error](err); ok {
			*errs = append(*errs, pe)
		}
	}
	t.checkTypes(errs)
	t.checkFormulas(errs, fixes)
}

func (t *Table) checkTypes(errors *[]*Error) {
	for _, row := range t.Rows {
		limit := min(len(t.Columns), len(row.Cells))
		for c := range limit {
			col := &t.Columns[c]
			if col.Kind == ColumnText {
				continue
			}
			text, ok := row.Cells[c].Text()
			if ok && text == "" {
				continue
			}
			var msg string
			switch col.Kind {
			case ColumnNumber:
				if !ok {
					msg = "a cell of a number column holds a number and nothing else"
				} else if _, valid := num128.ParseCell(text, col.Decimals); !valid {
					msg = notANumberMsg(text, col.Decimals)
				}
			case ColumnDate:
				if !ok {
					msg = "a cell of a date column holds a date and nothing else"
				} else if !IsDate(text) {
					msg = fmt.Sprintf("`%s` is not a date such as `2026-10-05`", text)
				}
			}
			if len(msg) > 0 {
				*errors = append(*errors, NewError(row.Line, "bad-cell", msg))
			}
		}
	}
}

type tableCoord struct {
	row int
	col int
}

func computeSpans(rows []TableRow, width int) ([][]Span, error) {
	bad := func(row *TableRow, msg string) error {
		return NewError(row.Line, "bad-table", msg)
	}
	for at := range rows {
		if len(rows[at].Cells) != width {
			return nil, bad(&rows[at], fmt.Sprintf("row has %d cells but the table has %d columns", len(rows[at].Cells), width))
		}
	}
	if width == 0 {
		return make([][]Span, len(rows)), nil
	}
	owners := make([]tableCoord, 0, len(rows)*width)
	spans := make([][]Span, len(rows))
	for i := range rows {
		spans[i] = make([]Span, width)
	}
	places := make([]uint64, len(rows)*width)
	for at := range rows {
		row := &rows[at]
		for col, cell := range row.Cells {
			var owner tableCoord
			switch cell.Join {
			case JoinNone:
				owner = tableCoord{row: at, col: col}
			case JoinBefore:
				if col == 0 {
					return nil, bad(row, "`<` joins the cell before it, and this row starts with it")
				}
				owner = owners[at*width+col-1]
			case JoinAbove:
				if at == 0 {
					return nil, bad(row, "`^` joins the cell above it, and there is no row above this one that it can reach")
				}
				owner = owners[(at-1)*width+col]
			}
			owners = append(owners, owner)
			sp := &spans[owner.row][owner.col]
			if cSpan := col - owner.col + 1; cSpan > sp.Cols {
				sp.Cols = cSpan
			}
			if rSpan := at - owner.row + 1; rSpan > sp.Rows {
				sp.Rows = rSpan
			}
			places[owner.row*width+owner.col]++
		}
	}
	for at := range rows {
		row := &rows[at]
		for col, sp := range spans[at] {
			if uint64(sp.Cols)*uint64(sp.Rows) != places[at*width+col] {
				return nil, bad(row, fmt.Sprintf("the cells joined to the cell in column %d do not make a rectangle", col+1))
			}
		}
	}
	return spans, nil
}

// Spans resolves merged cell rectangles for header and body rows.
// It returns (nil, nil) if no cell uses a join placeholder.
func (t *Table) Spans() (*Spans, error) {
	hasJoin := func(rows []TableRow) bool {
		for _, r := range rows {
			for _, c := range r.Cells {
				if c.Join != JoinNone {
					return true
				}
			}
		}
		return false
	}
	if !hasJoin(t.Head) && !hasJoin(t.Rows) {
		return nil, nil
	}
	width := len(t.Align)
	headSpans, err := computeSpans(t.Head, width)
	if err != nil {
		return nil, err
	}
	rowSpans, err := computeSpans(t.Rows, width)
	if err != nil {
		return nil, err
	}
	return &Spans{Head: headSpans, Rows: rowSpans}, nil
}

type tableFix struct {
	line   int
	column int
	value  string
}

type cellSource struct {
	inputs     []formulaInput
	width      int
	rowIdx     int
	colIdx     int
	aboveStart int
	aboveEnd   int
}

func (s *cellSource) column(col int) formulaInput {
	return s.inputs[s.rowIdx*s.width+col]
}

func (s *cellSource) row(row int) formulaInput {
	return s.inputs[row*s.width+s.colIdx]
}

func (s *cellSource) cell(col, row int) formulaInput {
	return s.inputs[row*s.width+col]
}

func (s *cellSource) aboveRange() (int, int) {
	return s.aboveStart, s.aboveEnd
}

func (s *cellSource) aboveAt(row int) formulaInput {
	return s.inputs[row*s.width+s.colIdx]
}

type rowFormula struct {
	formula formula
	targets []int
}

type optRowFormula struct {
	present bool
	valid   bool
	rf      rowFormula
}

func (t *Table) formulaTargets(row *TableRow, text string, columns map[string]formulaColInfo) ([]int, string) {
	var targets []int
	for name := range strings.SplitSeq(text, " ") {
		if len(name) == 0 {
			return nil, "`for` holds the names of columns, with one space between two"
		}
		info, ok := columns[name]
		if !ok {
			return nil, fmt.Sprintf("`for` names `%s`, and no column has that name", name)
		}
		if !info.numeric {
			return nil, fmt.Sprintf("`for` names `%s`, which is not a number column", name)
		}
		if slices.Contains(targets, info.index) {
			return nil, fmt.Sprintf("`for` names `%s` twice", name)
		}
		if info.index >= len(row.Cells) || row.Cells[info.index].Join != JoinNone {
			return nil, fmt.Sprintf("`for` names `%s`, where the row has no cell of its own", name)
		}
		targets = append(targets, info.index)
	}
	return targets, ""
}

func (t *Table) checkFormulas(errors *[]*Error, fixes *[]tableFix) {
	width := len(t.Align)
	for _, row := range t.Head {
		_, hasName := row.Attrs.Get("name")
		_, hasIs := row.Attrs.Get("is")
		_, hasFor := row.Attrs.Get("for")
		if hasName || hasIs || hasFor {
			*errors = append(*errors, NewError(row.Line, "bad-table", "a header row has no `name`, no `is` and no `for`"))
		}
	}
	columns := make(map[string]formulaColInfo)
	for idx, col := range t.Columns {
		if col.HasName {
			columns[col.Name] = formulaColInfo{index: idx, numeric: col.Kind == ColumnNumber}
		}
	}
	rows := make(map[string]int)
	for idx := range t.Rows {
		row := &t.Rows[idx]
		name, ok := row.Attrs.Get("name")
		if !ok {
			continue
		}
		_, inCols := columns[name]
		_, inRows := rows[name]
		var msg string
		switch {
		case !isTableName(name):
			msg = fmt.Sprintf("`%s` is not a name such as `total` or `net_total`", name)
		case inCols:
			msg = fmt.Sprintf("a row and a column are both named `%s`", name)
		case inRows:
			rows[name] = idx
			msg = fmt.Sprintf("two rows are named `%s`", name)
		default:
			rows[name] = idx
		}
		if len(msg) > 0 {
			*errors = append(*errors, NewError(row.Line, "bad-table", msg))
		}
	}

	ofColumns := false
	for _, col := range t.Columns {
		if col.HasForm {
			ofColumns = true
			break
		}
	}
	ofRows := false
	for _, row := range t.Rows {
		_, hasIs := row.Attrs.Get("is")
		_, hasFor := row.Attrs.Get("for")
		if hasIs || hasFor {
			ofRows = true
			break
		}
	}
	if !ofColumns && !ofRows {
		return
	}

	parseAt := func(text string, ofRow bool, line int) (formula, *Error) {
		names := formulaNames{columns: columns, rows: rows, ofRow: ofRow}
		f, msg := parseFormula(text, &names)
		if len(msg) > 0 {
			return formula{}, NewError(line, "bad-formula", msg)
		}
		return f, nil
	}

	byColumn := make([]*formula, len(t.Columns))
	for i := range t.Columns {
		col := &t.Columns[i]
		if !col.HasForm {
			continue
		}
		f, err := parseAt(col.Formula, false, col.Line)
		if err != nil {
			*errors = append(*errors, err)
		} else {
			byColumn[i] = &f
		}
	}

	byRow := make([]optRowFormula, len(t.Rows))
	for i := range t.Rows {
		row := &t.Rows[i]
		isText, hasIs := row.Attrs.Get("is")
		forText, hasFor := row.Attrs.Get("for")
		if !hasIs && !hasFor {
			continue
		}
		byRow[i].present = true
		bad := func(msg string) {
			*errors = append(*errors, NewError(row.Line, "bad-formula", msg))
		}
		switch {
		case len(t.Columns) == 0:
			bad("a formula needs the `column` lines of its table")
		case hasIs && !hasFor:
			bad("a row's formula needs a `for` that names the columns it is about")
		case !hasIs:
			bad("a row with a `for` needs a formula in `is`")
		default:
			f, err := parseAt(isText, true, row.Line)
			if err != nil {
				*errors = append(*errors, err)
				continue
			}
			targets, msg := t.formulaTargets(row, forText, columns)
			if len(msg) > 0 {
				bad(msg)
				continue
			}
			byRow[i].valid = true
			byRow[i].rf = rowFormula{formula: f, targets: targets}
		}
	}

	hasDec := make([]bool, width)
	decVals := make([]uint32, width)
	for i := range width {
		if i < len(t.Columns) && t.Columns[i].Kind == ColumnNumber {
			hasDec[i] = true
			decVals[i] = t.Columns[i].Decimals
		}
	}

	inputs := make([]formulaInput, 0, len(t.Rows)*width)
	for _, row := range t.Rows {
		for c := range width {
			if c >= len(row.Cells) || !hasDec[c] {
				inputs = append(inputs, formulaInput{kind: inputUnreadable})
				continue
			}
			text, ok := row.Cells[c].Text()
			if !ok {
				inputs = append(inputs, formulaInput{kind: inputUnreadable})
			} else if text == "" {
				inputs = append(inputs, formulaInput{kind: inputEmpty})
			} else if num, valid := num128.ParseCell(text, decVals[c]); valid {
				inputs = append(inputs, formulaInput{kind: inputNumber, number: num})
			} else {
				inputs = append(inputs, formulaInput{kind: inputUnreadable})
			}
		}
	}

	var stack []optRat
	aboveStart := 0
	showVal := func(text string) string {
		if len(text) == 0 {
			return "nothing"
		}
		return "`" + text + "`"
	}
	for rowIdx := range t.Rows {
		row := &t.Rows[rowIdx]
		compare := func(f *formula, colIdx int, decimals uint32) {
			if colIdx >= len(row.Cells) {
				return
			}
			src := cellSource{
				inputs:     inputs,
				width:      width,
				rowIdx:     rowIdx,
				colIdx:     colIdx,
				aboveStart: aboveStart,
				aboveEnd:   rowIdx,
			}
			held, _ := row.Cells[colIdx].Text()
			res, hasRes, stop := f.eval(&src, &stack)
			place := fmt.Sprintf("column %d", colIdx+1)
			if t.Columns[colIdx].HasName {
				place = fmt.Sprintf("column `%s`", t.Columns[colIdx].Name)
			}
			if stop == stopUnreadable {
				return
			}
			var given string
			if stop == stopTooLarge {
				*errors = append(*errors, NewError(row.Line, "bad-formula",
					fmt.Sprintf("%s: a number in the formula has more than 18 digits", place)))
				return
			}
			if hasRes {
				var err error
				given, err = res.Format(decimals)
				if err != nil {
					*errors = append(*errors, NewError(row.Line, "bad-formula",
						fmt.Sprintf("%s: a number in the formula has more than 18 digits", place)))
					return
				}
			}
			if given == held {
				return
			}
			*errors = append(*errors, NewError(row.Line, "wrong-value",
				fmt.Sprintf("%s: the formula gives %s, and the cell holds %s", place, showVal(given), showVal(held))))
			if fixes != nil && !row.Bare {
				*fixes = append(*fixes, tableFix{line: row.Line, column: colIdx, value: given})
			}
		}

		if byRow[rowIdx].present {
			if byRow[rowIdx].valid {
				rf := &byRow[rowIdx].rf
				for _, colIdx := range rf.targets {
					if hasDec[colIdx] && inputs[rowIdx*width+colIdx].kind != inputUnreadable {
						compare(&rf.formula, colIdx, decVals[colIdx])
					}
				}
			}
			aboveStart = rowIdx + 1
		} else {
			for colIdx, f := range byColumn {
				if f == nil || !hasDec[colIdx] {
					continue
				}
				if colIdx >= len(row.Cells) || inputs[rowIdx*width+colIdx].kind == inputUnreadable || row.Cells[colIdx].Join != JoinNone {
					continue
				}
				compare(f, colIdx, decVals[colIdx])
			}
		}
	}
}
