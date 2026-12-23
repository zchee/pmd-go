package parser

import "github.com/zchee/pmd-go/internal/mdlex"

type htmlEnds = mdlex.HTMLBlockEnd

const (
	htmlEndsBlankInterrupt    = mdlex.HTMLBlockBlankInterrupt
	htmlEndsBlankNonInterrupt = mdlex.HTMLBlockBlankNonInterrupt
)

type htmlMissing = mdlex.HTMLMissing

func htmlBlockStart(t string) (htmlEnds, bool) {
	return mdlex.HTMLBlockStart(t)
}

func htmlBlockEnds(ends htmlEnds, line string) bool {
	return mdlex.HTMLBlockEnds(ends, line)
}

func htmlInline(src string, pos int, missing *htmlMissing) (int, bool) {
	return mdlex.HTMLInline(src, pos, missing)
}
