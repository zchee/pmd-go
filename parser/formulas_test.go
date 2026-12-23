package parser_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zchee/pmd-go/parser"
)

type dice struct {
	state uint64
}

func (d *dice) roll(sides int) int {
	d.state ^= d.state << 13
	d.state ^= d.state >> 7
	d.state ^= d.state << 17
	return int(d.state % uint64(sides))
}

func (d *dice) pick(from []string) string {
	return from[d.roll(len(from))]
}

func (d *dice) number(decimals int) string {
	sign := ""
	if d.roll(5) == 0 {
		sign = "-"
	}
	whole := d.roll(2000)
	var after strings.Builder
	allZero := true
	for range decimals {
		digit := byte('0' + d.roll(10))
		if digit != '0' {
			allZero = false
		}
		after.WriteByte(digit)
	}
	if whole == 0 && allZero {
		sign = ""
	}
	if decimals > 0 {
		return fmt.Sprintf("%s%d.%s", sign, whole, after.String())
	}
	return fmt.Sprintf("%s%d", sign, whole)
}

func (d *dice) stale(decimals int) string {
	if d.roll(3) == 0 {
		return ""
	}
	return d.number(decimals)
}

var colNames = []string{"a", "b", "c", "d"}

func makeRandomTable(d *dice) string {
	decimals := make([]int, 4)
	for i := range 4 {
		decimals[i] = d.roll(4)
	}
	ofC := d.pick([]string{
		"a * b", "a + b", "a - b", "a / b", "round(a * b, 1)",
		"abs(a - b) / 2", "a * 0.22", "-a + b * 3", "(a + b) / 3",
	})
	ofD := d.pick([]string{
		"c * 2", "c - a", "round(c / 3, 2)", "abs(c)", "c / (a - b)", "c@first + b",
	})
	var out strings.Builder
	out.WriteString("%PMD-0.1\n%PMD:meta\ntitle: Made up\n%PMD:body\n::: table\n")
	out.WriteString(":: column {name=item}\n")
	for i, name := range colNames {
		formAttr := ""
		switch i {
		case 2:
			formAttr = fmt.Sprintf(` is="%s"`, ofC)
		case 3:
			formAttr = fmt.Sprintf(` is="%s"`, ofD)
		}
		fmt.Fprintf(&out, ":: column {name=%s type=number decimals=%d%s}\n", name, decimals[i], formAttr)
	}
	out.WriteString("\n| Item | A | B | C | D |\n|:--|--:|--:|--:|--:|\n")

	var named []string
	first := true
	numGroups := 1 + d.roll(3)
	for group := range numGroups {
		numRows := 1 + d.roll(4)
		for range numRows {
			cells := make([]string, 4)
			for i, dec := range decimals {
				switch {
				case (i == 0 || i == 1) && d.roll(8) == 0:
					cells[i] = ""
				case i == 0 || i == 1:
					cells[i] = d.number(dec)
				default:
					cells[i] = d.stale(dec)
				}
			}
			attrs := ""
			if first {
				attrs = " {name=first}"
				first = false
			}
			fmt.Fprintf(&out, "| line | %s |%s\n", strings.Join(cells, " | "), attrs)
		}
		var targets []string
		for _, name := range colNames {
			if d.roll(2) == 0 {
				targets = append(targets, name)
			}
		}
		if len(targets) == 0 {
			targets = append(targets, colNames[d.roll(4)])
		}
		form := d.pick([]string{
			"sum(above)", "max(above)", "min(above)", "count(above)", "sum(above) / count(above)",
		})
		name := fmt.Sprintf("group%d", group)
		cells := make([]string, 4)
		for i := range 4 {
			hit := false
			for _, tgt := range targets {
				if tgt == colNames[i] {
					hit = true
					break
				}
			}
			if hit {
				cells[i] = d.stale(decimals[i])
			}
		}
		fmt.Fprintf(&out, "| sum | %s | {name=%s for=\"%s\" is=\"%s\"}\n",
			strings.Join(cells, " | "), name, strings.Join(targets, " "), form)
		named = append(named, name)
	}
	var lastForm string
	if len(named) == 1 {
		lastForm = fmt.Sprintf("%s * 2", named[0])
	} else {
		lastForm = fmt.Sprintf("%s - %s", named[0], named[1])
	}
	cells := make([]string, 4)
	for i, dec := range decimals {
		cells[i] = d.stale(dec)
	}
	fmt.Fprintf(&out, "| all | %s | {for=\"a b c d\" is=\"%s\"}\n:::\n%%PMD:end\n",
		strings.Join(cells, " | "), lastForm)
	return out.String()
}

func tableCellTexts(t *testing.T, src string) [][]string {
	t.Helper()
	doc, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse failed: %v\n%s", err, src)
	}
	if doc.Body[0].Kind != parser.BlockDirective {
		t.Fatalf("expected directive at body[0]")
	}
	for i := range doc.Body[0].Children {
		ch := &doc.Body[0].Children[i]
		if ch.Kind != parser.BlockTable {
			continue
		}
		res := make([][]string, len(ch.Rows))
		for r, row := range ch.Rows {
			vals := make([]string, len(row.Cells))
			for c, cell := range row.Cells {
				if txt, ok := cell.Text(); ok {
					vals[c] = txt
				} else {
					vals[c] = "?"
				}
			}
			res[r] = vals
		}
		return res
	}
	t.Fatal("no table found")
	return nil
}

func TestRandomTablesRecalculateToValid(t *testing.T) {
	d := &dice{state: 0x2545f4914f6cdd1d}
	wrong := 0
	changed := 0
	for round := range 600 {
		src := makeRandomTable(d)
		doc, err := parser.Parse(src)
		if err != nil {
			t.Fatalf("round %d: Parse failed: %v\n%s", round, err, src)
		}
		before := parser.Check(doc)
		for _, e := range before {
			if e.Code != "wrong-value" {
				t.Fatalf("round %d: unexpected error %v\n%s", round, e, src)
			}
		}
		if len(before) > 0 {
			wrong++
		}
		out, err := parser.Recalculated(src)
		if err != nil {
			t.Fatalf("round %d: Recalculated failed: %v\n%s", round, err, src)
		}
		afterDoc, err := parser.Parse(out)
		if err != nil {
			t.Fatalf("round %d: Parse(out) failed: %v\n%s", round, err, out)
		}
		if after := parser.Check(afterDoc); len(after) != 0 {
			t.Fatalf("round %d: Check(out) = %v\n%s\n\n%s", round, after, src, out)
		}
		again, err := parser.Recalculated(out)
		if err != nil || again != out {
			t.Fatalf("round %d: Recalculated not idempotent (err=%v)", round, err)
		}
		if out != src {
			changed++
		}

		oldCells := tableCellTexts(t, src)
		newCells := tableCellTexts(t, out)
		if len(oldCells) != len(newCells) {
			t.Fatalf("round %d: row count changed", round)
		}
		if strings.Count(src, "\n") != strings.Count(out, "\n") {
			t.Fatalf("round %d: line count changed", round)
		}
		var pipeLines []string
		for line := range strings.SplitSeq(src, "\n") {
			if strings.HasPrefix(line, "|") {
				pipeLines = append(pipeLines, line)
			}
		}
		for r, line := range pipeLines[2:] {
			if oldCells[r][0] != newCells[r][0] {
				t.Fatalf("round %d: label changed on row %d", round, r)
			}
			if !strings.Contains(line, " is=") {
				if oldCells[r][1] != newCells[r][1] || oldCells[r][2] != newCells[r][2] {
					t.Fatalf("round %d: input cell changed: %s", round, line)
				}
			}
		}
	}
	if wrong <= 500 || changed <= 500 {
		t.Fatalf("expected >500 wrong and changed tables, got wrong=%d changed=%d", wrong, changed)
	}
}
