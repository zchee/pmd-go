package parser

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/zchee/pmd-go/internal/mdlex"
	"github.com/zchee/pmd-go/internal/num128"
)

const (
	// maxFormulaLength is the maximum byte length of a table formula.
	maxFormulaLength = 255
	// maxFormulaDepth is the maximum nesting depth of brackets and unary minus signs.
	maxFormulaDepth = 32
)

type formulaAggregate uint8

const (
	aggSum formulaAggregate = iota
	aggCount
	aggMin
	aggMax
)

type formulaStepKind uint8

const (
	stepNumber formulaStepKind = iota
	stepColumn
	stepRow
	stepCell
	stepAbove
	stepNegate
	stepAbs
	stepRound
	stepAdd
	stepSubtract
	stepMultiply
	stepDivide
)

type formulaStep struct {
	kind     formulaStepKind
	number   num128.Rat128
	column   int
	row      int
	agg      formulaAggregate
	decimals uint32
}

type formulaColInfo struct {
	index   int
	numeric bool
}

type formulaNames struct {
	columns map[string]formulaColInfo
	rows    map[string]int
	ofRow   bool
}

type formulaInputKind uint8

const (
	inputEmpty formulaInputKind = iota
	inputNumber
	inputUnreadable
)

type formulaInput struct {
	kind   formulaInputKind
	number num128.Rat128
}

type formulaSource interface {
	column(col int) formulaInput
	row(row int) formulaInput
	cell(col, row int) formulaInput
	aboveRange() (int, int)
	aboveAt(row int) formulaInput
}

type formulaStop uint8

const (
	stopNone formulaStop = iota
	stopTooLarge
	stopUnreadable
)

type formula struct {
	steps []formulaStep
}

type formulaParser struct {
	text  string
	at    int
	depth int
	names *formulaNames
	steps []formulaStep
}

func (p *formulaParser) peek() byte {
	for p.at < len(p.text) && p.text[p.at] == ' ' {
		p.at++
	}
	if p.at >= len(p.text) {
		return 0
	}
	return p.text[p.at]
}

func (p *formulaParser) unexpected() string {
	p.peek()
	if p.at >= len(p.text) {
		return "the formula ends too soon"
	}
	r, _ := utf8.DecodeRuneInString(p.text[p.at:])
	return fmt.Sprintf("unexpected `%c` in the formula", r)
}

func (p *formulaParser) expect(b byte) error {
	if p.peek() != b {
		return errMsg(p.unexpected())
	}
	p.at++
	return nil
}

type errMsg string

func (e errMsg) Error() string { return string(e) }

func (p *formulaParser) take(keep func(byte) bool) string {
	start := p.at
	for p.at < len(p.text) && keep(p.text[p.at]) {
		p.at++
	}
	return p.text[start:p.at]
}

func (p *formulaParser) name() (string, error) {
	if !mdlex.IsASCIILower(p.peek()) {
		return "", errMsg(p.unexpected())
	}
	return p.take(func(b byte) bool {
		return mdlex.IsASCIILower(b) || mdlex.IsASCIIDigit(b) || b == '_'
	}), nil
}

func (p *formulaParser) sum() error {
	if err := p.product(); err != nil {
		return err
	}
	for {
		var kind formulaStepKind
		switch p.peek() {
		case '+':
			kind = stepAdd
		case '-':
			kind = stepSubtract
		default:
			return nil
		}
		p.at++
		if err := p.product(); err != nil {
			return err
		}
		p.steps = append(p.steps, formulaStep{kind: kind})
	}
}

func (p *formulaParser) product() error {
	if err := p.factor(); err != nil {
		return err
	}
	for {
		var kind formulaStepKind
		switch p.peek() {
		case '*':
			kind = stepMultiply
		case '/':
			kind = stepDivide
		default:
			return nil
		}
		p.at++
		if err := p.factor(); err != nil {
			return err
		}
		p.steps = append(p.steps, formulaStep{kind: kind})
	}
}

func (p *formulaParser) deeper() error {
	p.at++
	p.depth++
	if p.depth > maxFormulaDepth {
		return errMsg(fmt.Sprintf("the formula nests more than %d levels deep", maxFormulaDepth))
	}
	return nil
}

func (p *formulaParser) factor() error {
	b := p.peek()
	switch {
	case b == '-':
		if err := p.deeper(); err != nil {
			return err
		}
		if err := p.factor(); err != nil {
			return err
		}
		p.depth--
		p.steps = append(p.steps, formulaStep{kind: stepNegate})
	case b == '(':
		if err := p.deeper(); err != nil {
			return err
		}
		if err := p.sum(); err != nil {
			return err
		}
		p.depth--
		if err := p.expect(')'); err != nil {
			return err
		}
	case mdlex.IsASCIIDigit(b):
		digits := p.take(func(c byte) bool {
			return mdlex.IsASCIIDigit(c) || c == '.'
		})
		num, ok := num128.ParseLiteral(digits)
		if !ok {
			return errMsg(fmt.Sprintf("`%s` is not a number of at most 18 digits such as `0.22`", digits))
		}
		p.steps = append(p.steps, formulaStep{kind: stepNumber, number: num})
	case mdlex.IsASCIILower(b):
		name, err := p.name()
		if err != nil {
			return err
		}
		if p.peek() == '(' {
			if err := p.deeper(); err != nil {
				return err
			}
			if err := p.function(name); err != nil {
				return err
			}
			p.depth--
			if err := p.expect(')'); err != nil {
				return err
			}
		} else {
			if err := p.reference(name); err != nil {
				return err
			}
		}
	default:
		return errMsg(p.unexpected())
	}
	return nil
}

func (p *formulaParser) function(name string) error {
	var agg formulaAggregate
	isAgg := true
	switch name {
	case "sum":
		agg = aggSum
	case "count":
		agg = aggCount
	case "min":
		agg = aggMin
	case "max":
		agg = aggMax
	default:
		isAgg = false
	}
	if isAgg {
		arg, err := p.name()
		if err != nil {
			return err
		}
		if arg != "above" {
			return errMsg(fmt.Sprintf("`%s` is written `%s(above)`", name, name))
		}
		if !p.names.ofRow {
			return errMsg(fmt.Sprintf("`%s(above)` is for the formula of a row", name))
		}
		p.steps = append(p.steps, formulaStep{kind: stepAbove, agg: agg})
		return nil
	}
	switch name {
	case "abs":
		if err := p.sum(); err != nil {
			return err
		}
		p.steps = append(p.steps, formulaStep{kind: stepAbs})
		return nil
	case "round":
		if err := p.sum(); err != nil {
			return err
		}
		if err := p.expect(','); err != nil {
			return err
		}
		p.peek()
		digits := p.take(mdlex.IsASCIIDigit)
		if len(digits) != 1 {
			return errMsg(fmt.Sprintf("`round` takes a number of decimals from 0 to %d", num128.MaxDecimals))
		}
		dec, err := strconv.ParseUint(digits, 10, 32)
		if err != nil || dec > num128.MaxDecimals {
			return errMsg(fmt.Sprintf("`round` takes a number of decimals from 0 to %d", num128.MaxDecimals))
		}
		p.steps = append(p.steps, formulaStep{kind: stepRound, decimals: uint32(dec)})
		return nil
	default:
		return errMsg(fmt.Sprintf("`%s` is not a function", name))
	}
}

func (p *formulaParser) reference(name string) error {
	lookupCol := func(n string) (int, error) {
		info, ok := p.names.columns[n]
		if !ok {
			return 0, errMsg(fmt.Sprintf("no column is named `%s`", n))
		}
		if !info.numeric {
			return 0, errMsg(fmt.Sprintf("column `%s` does not hold numbers", n))
		}
		return info.index, nil
	}
	lookupRow := func(n string) (int, error) {
		idx, ok := p.names.rows[n]
		if !ok {
			return 0, errMsg(fmt.Sprintf("no row is named `%s`", n))
		}
		return idx, nil
	}
	switch {
	case p.peek() == '@':
		col, err := lookupCol(name)
		if err != nil {
			return err
		}
		p.at++
		rowName, err := p.name()
		if err != nil {
			return err
		}
		row, err := lookupRow(rowName)
		if err != nil {
			return err
		}
		p.steps = append(p.steps, formulaStep{kind: stepCell, column: col, row: row})
	case p.names.ofRow:
		row, err := lookupRow(name)
		if err != nil {
			return err
		}
		p.steps = append(p.steps, formulaStep{kind: stepRow, row: row})
	default:
		col, err := lookupCol(name)
		if err != nil {
			return err
		}
		p.steps = append(p.steps, formulaStep{kind: stepColumn, column: col})
	}
	return nil
}

func parseFormula(text string, names *formulaNames) (formula, string) {
	if len(text) > maxFormulaLength {
		return formula{}, fmt.Sprintf("a formula is at most %d bytes long", maxFormulaLength)
	}
	p := formulaParser{text: text, names: names}
	if err := p.sum(); err != nil {
		return formula{}, err.Error()
	}
	if p.peek() != 0 || p.at < len(text) {
		return formula{}, p.unexpected()
	}
	return formula{steps: p.steps}, ""
}

type optRat struct {
	val num128.Rat128
	ok  bool
}

func (f *formula) eval(src formulaSource, stack *[]optRat) (num128.Rat128, bool, formulaStop) {
	readInput := func(in formulaInput) (optRat, formulaStop) {
		switch in.kind {
		case inputEmpty:
			return optRat{}, stopNone
		case inputNumber:
			return optRat{val: in.number, ok: true}, stopNone
		default:
			return optRat{}, stopUnreadable
		}
	}
	pop := func() optRat {
		s := *stack
		if len(s) == 0 {
			return optRat{}
		}
		v := s[len(s)-1]
		*stack = s[:len(s)-1]
		return v
	}
	*stack = (*stack)[:0]
	for _, st := range f.steps {
		var val optRat
		switch st.kind {
		case stepNumber:
			val = optRat{val: st.number, ok: true}
		case stepColumn:
			var stop formulaStop
			val, stop = readInput(src.column(st.column))
			if stop != stopNone {
				return num128.Zero, false, stop
			}
		case stepRow:
			var stop formulaStop
			val, stop = readInput(src.row(st.row))
			if stop != stopNone {
				return num128.Zero, false, stop
			}
		case stepCell:
			var stop formulaStop
			val, stop = readInput(src.cell(st.column, st.row))
			if stop != stopNone {
				return num128.Zero, false, stop
			}
		case stepAbove:
			var stop formulaStop
			val, stop = evalAbove(st.agg, src)
			if stop != stopNone {
				return num128.Zero, false, stop
			}
		case stepNegate:
			v := pop()
			if v.ok {
				val = optRat{val: v.val.Neg(), ok: true}
			}
		case stepAbs:
			v := pop()
			if v.ok {
				val = optRat{val: v.val.Abs(), ok: true}
			}
		case stepRound:
			v := pop()
			if v.ok {
				r, err := v.val.Round(st.decimals)
				if err != nil {
					return num128.Zero, false, stopTooLarge
				}
				val = optRat{val: r, ok: true}
			}
		case stepAdd, stepSubtract, stepMultiply, stepDivide:
			right := pop()
			left := pop()
			if left.ok && right.ok {
				var r num128.Rat128
				var err error
				switch st.kind {
				case stepAdd:
					r, err = left.val.Add(right.val)
				case stepSubtract:
					r, err = left.val.Sub(right.val)
				case stepMultiply:
					r, err = left.val.Mul(right.val)
				case stepDivide:
					if right.val.IsZero() {
						*stack = append(*stack, optRat{})
						continue
					}
					r, err = left.val.Div(right.val)
				}
				if err != nil {
					return num128.Zero, false, stopTooLarge
				}
				val = optRat{val: r, ok: true}
			}
		}
		*stack = append(*stack, val)
	}
	res := pop()
	return res.val, res.ok, stopNone
}

func evalAbove(agg formulaAggregate, src formulaSource) (optRat, formulaStop) {
	start, end := src.aboveRange()
	var count int64
	var found optRat
	for row := start; row < end; row++ {
		in := src.aboveAt(row)
		switch in.kind {
		case inputEmpty:
			continue
		case inputUnreadable:
			return optRat{}, stopUnreadable
		}
		count++
		if !found.ok {
			found = optRat{val: in.number, ok: true}
			continue
		}
		switch agg {
		case aggSum:
			s, err := found.val.Add(in.number)
			if err != nil {
				return optRat{}, stopTooLarge
			}
			found.val = s
		case aggMin:
			if in.number.LessThan(found.val) {
				found.val = in.number
			}
		case aggMax:
			if found.val.LessThan(in.number) {
				found.val = in.number
			}
		}
	}
	switch agg {
	case aggSum:
		if !found.ok {
			return optRat{val: num128.Zero, ok: true}, stopNone
		}
		return found, stopNone
	case aggCount:
		return optRat{val: num128.Whole(count), ok: true}, stopNone
	default:
		return found, stopNone
	}
}
