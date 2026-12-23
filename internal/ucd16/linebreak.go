package ucd16

import (
	"unicode/utf8"
)

// BreakKind distinguishes mandatory line breaks from allowed break opportunities.
type BreakKind uint8

const (
	// BreakAllowed marks an optional UAX #14 break opportunity.
	BreakAllowed BreakKind = iota
	// BreakMandatory marks a forced line break (BK, CR, LF, NL, or end of text).
	BreakMandatory
)

// BreakOpportunity reports a UAX #14 break opportunity immediately before
// byte offset Pos in the input string.
type BreakOpportunity struct {
	Pos  int
	Kind BreakKind
}

func lookupLB(r rune) lbClass {
	cp := uint32(r)
	lo, hi := 0, len(lbRanges)
	for lo < hi {
		mid := lo + (hi-lo)/2
		rng := lbRanges[mid]
		if cp < rng.lo {
			hi = mid
		} else if cp > rng.hi {
			lo = mid + 1
		} else {
			return rng.cl
		}
	}
	// Default @missing assignments in Unicode 15.0.0 LineBreak.txt.
	switch {
	case cp >= 0x20A0 && cp <= 0x20CF:
		return lbPR
	case cp >= 0x3400 && cp <= 0x4DBF,
		cp >= 0x4E00 && cp <= 0x9FFF,
		cp >= 0xF900 && cp <= 0xFAFF,
		cp >= 0x20000 && cp <= 0x2FFFD,
		cp >= 0x30000 && cp <= 0x3FFFD:
		return lbID
	default:
		return lbXX
	}
}

func isExtPic(r rune) bool { return inRanges(extPicRanges, uint32(r)) }
func isCn(r rune) bool     { return inRanges(gcCnRanges, uint32(r)) }

func isHardBreak(c lbClass) bool {
	return c == lbBK || c == lbCR || c == lbLF || c == lbNL
}

func isOP30(c lbClass, eaw bool) bool {
	return c == lbOP && !eaw
}

func isCP30(c lbClass, eaw bool) bool {
	return c == lbCP && !eaw
}

// isEAWFWH30 reports East_Asian_Width in {F, W, H} using Unicode 15.0.0
// LineBreak rule LB30 ranges (computed from EastAsianWidth.txt).
func isEAWFWH30(r rune) bool {
	cp := uint32(r)
	return (cp >= 0x1100 && cp <= 0x115F) ||
		cp == 0x231A || cp == 0x231B ||
		(cp >= 0x2329 && cp <= 0x232A) ||
		(cp >= 0x2E80 && cp <= 0x303E) ||
		(cp >= 0x3040 && cp <= 0xA4CF) ||
		(cp >= 0xAC00 && cp <= 0xD7A3) ||
		(cp >= 0xF900 && cp <= 0xFAFF) ||
		(cp >= 0xFE10 && cp <= 0xFE19) ||
		(cp >= 0xFE30 && cp <= 0xFE6F) ||
		(cp >= 0xFF00 && cp <= 0xFF60) ||
		(cp >= 0xFF61 && cp <= 0xFFDC) ||
		(cp >= 0xFFE0 && cp <= 0xFFE6) ||
		(cp >= 0xFFE8 && cp <= 0xFFEE) ||
		(cp >= 0x1F300 && cp <= 0x1F64F) ||
		(cp >= 0x1F900 && cp <= 0x1F9FF) ||
		(cp >= 0x20000 && cp <= 0x3FFFD)
}

// LineBreaks computes UAX #14 line break opportunities for s using Unicode
// 15.0.0 rules with SA resolved to AL, matching the reference implementation
// (pmd-rs pins unicode-linebreak 0.1.5, which targets Unicode 15.0.0) while
// category and script tables stay pinned to Unicode 16.0.0.
func LineBreaks(s string) []BreakOpportunity {
	if len(s) == 0 {
		return nil
	}

	type item struct {
		pos    int
		r      rune
		raw    lbClass // original class before LB1 / LB9
		cls    lbClass // resolved class (after LB1)
		eaw    bool
		extPic bool
		cn     bool
	}

	items := make([]item, 0, len(s))
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		raw := lookupLB(r)
		cls := raw
		// LB1: Resolve AI, CJ, SA, SG, XX.
		// Match unicode-linebreak 0.1.5 by tailoring SA to AL.
		switch cls {
		case lbAI, lbSG, lbXX, lbSA:
			cls = lbAL
		case lbCJ:
			cls = lbNS
		}
		items = append(items, item{
			pos:    i,
			r:      r,
			raw:    raw,
			cls:    cls,
			eaw:    isEAWFWH30(r),
			extPic: isExtPic(r),
			cn:     isCn(r),
		})
		i += w
	}

	n := len(items)
	eff := make([]lbClass, n)
	effEAW := make([]bool, n)
	effExtPic := make([]bool, n)
	effCn := make([]bool, n)
	attached := make([]bool, n)
	for i := range n {
		c := items[i].cls
		if i == 0 {
			if c == lbCM || c == lbZWJ {
				// LB10: Treat remaining combining mark or ZWJ as AL.
				c = lbAL
			}
			eff[i] = c
			effEAW[i] = items[i].eaw
			effExtPic[i] = items[i].extPic
			effCn[i] = items[i].cn
			continue
		}
		if (c == lbCM || c == lbZWJ) &&
			!isHardBreak(items[i-1].raw) && items[i-1].raw != lbSP && items[i-1].raw != lbZW {
			attached[i] = true
			eff[i] = eff[i-1]
			effEAW[i] = effEAW[i-1]
			effExtPic[i] = effExtPic[i-1]
			effCn[i] = effCn[i-1]
			continue
		}
		if c == lbCM || c == lbZWJ {
			// LB10
			c = lbAL
		}
		eff[i] = c
		effEAW[i] = items[i].eaw
		effExtPic[i] = items[i].extPic
		effCn[i] = items[i].cn
	}

	prevNonAttached := func(idx int) int {
		for idx > 0 && attached[idx] {
			idx--
		}
		return idx
	}
	prevNonSP := func(idx int) int {
		for idx >= 0 && (attached[idx] || eff[idx] == lbSP) {
			idx--
		}
		return idx
	}
	nextNonAttached := func(idx int) int {
		for idx < n && attached[idx] {
			idx++
		}
		return idx
	}
	countPrevRI := func(idx int) int {
		count := 0
		for j := idx; j >= 0; j-- {
			if attached[j] {
				continue
			}
			if eff[j] == lbRI {
				count++
			} else {
				break
			}
		}
		return count
	}

	var out []BreakOpportunity
	for i := 1; i < n; i++ {
		rawPrev := items[i-1].raw
		rawCurr := items[i].raw

		// LB4: BK !
		if rawPrev == lbBK {
			out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakMandatory})
			continue
		}
		// LB5: CR × LF; CR !; LF !; NL !
		if rawPrev == lbCR && rawCurr == lbLF {
			continue
		}
		if rawPrev == lbCR || rawPrev == lbLF || rawPrev == lbNL {
			out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakMandatory})
			continue
		}
		// LB6: × ( BK | CR | LF | NL )
		if isHardBreak(rawCurr) {
			continue
		}
		// LB7: × SP; × ZW
		if rawCurr == lbSP || rawCurr == lbZW {
			continue
		}
		// LB8: ZW SP* ÷
		if j := prevNonSP(i - 1); j >= 0 && eff[j] == lbZW {
			out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
			continue
		}
		// LB8a: ZWJ ×
		if rawPrev == lbZWJ {
			continue
		}
		// LB9: Do not break a combining character sequence.
		if attached[i] {
			continue
		}

		p := prevNonAttached(i - 1)
		cp := eff[p]
		cc := eff[i]

		// LB11: × WJ; WJ ×
		if cc == lbWJ || cp == lbWJ {
			continue
		}
		// LB12: GL ×
		if cp == lbGL {
			continue
		}
		// LB12a: [^SP BA HY] × GL
		if cc == lbGL && cp != lbSP && cp != lbBA && cp != lbHY {
			continue
		}
		// LB13: × CL; × CP; × EX; × IS; × SY
		if cc == lbCL || cc == lbCP || cc == lbEX || cc == lbIS || cc == lbSY {
			continue
		}
		// LB14: OP SP* ×
		if j := prevNonSP(p); j >= 0 && eff[j] == lbOP {
			continue
		}
		// LB15: QU SP* × OP
		if cc == lbOP {
			if j := prevNonSP(p); j >= 0 && eff[j] == lbQU {
				continue
			}
		}
		// LB16: (CL | CP) SP* × NS
		if cc == lbNS {
			if j := prevNonSP(p); j >= 0 && (eff[j] == lbCL || eff[j] == lbCP) {
				continue
			}
		}
		// LB17: B2 SP* × B2
		if cc == lbB2 {
			if j := prevNonSP(p); j >= 0 && eff[j] == lbB2 {
				continue
			}
		}
		// LB18: SP ÷
		if cp == lbSP {
			out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
			continue
		}
		// LB19: × QU; QU ×
		if cc == lbQU || cp == lbQU {
			continue
		}
		// LB20: ÷ CB; CB ÷
		if cc == lbCB || cp == lbCB {
			out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
			continue
		}
		// LB21: × BA; × HY; × NS; BB ×
		if cc == lbBA || cc == lbHY || cc == lbNS || cp == lbBB {
			continue
		}
		// LB21a: HL (HY | BA) ×
		if cp == lbHY || cp == lbBA {
			if k := prevNonAttached(p - 1); k >= 0 && eff[k] == lbHL {
				continue
			}
		}
		// LB21b: SY × HL
		if cp == lbSY && cc == lbHL {
			continue
		}
		// LB22: × IN
		if cc == lbIN {
			continue
		}
		// LB23: (AL | HL) × NU; NU × (AL | HL)
		if ((cp == lbAL || cp == lbHL) && cc == lbNU) || (cp == lbNU && (cc == lbAL || cc == lbHL)) {
			continue
		}
		// LB23a: PR × (ID | EB | EM); (ID | EB | EM) × PO
		if (cp == lbPR && (cc == lbID || cc == lbEB || cc == lbEM)) ||
			((cp == lbID || cp == lbEB || cp == lbEM) && cc == lbPO) {
			continue
		}
		// LB24: (PR | PO) × (AL | HL); (AL | HL) × (PR | PO)
		if ((cp == lbPR || cp == lbPO) && (cc == lbAL || cc == lbHL)) ||
			((cp == lbAL || cp == lbHL) && (cc == lbPR || cc == lbPO)) {
			continue
		}
		// LB25: Numeric expressions (Unicode 15.0.0)
		if matchLB25(p, i, prevNonAttached, nextNonAttached, eff) {
			continue
		}
		// LB26: Korean syllable blocks
		if (cp == lbJL && (cc == lbJL || cc == lbJV || cc == lbH2 || cc == lbH3)) ||
			((cp == lbJV || cp == lbH2) && (cc == lbJV || cc == lbJT)) ||
			((cp == lbJT || cp == lbH3) && cc == lbJT) {
			continue
		}
		// LB27: (JL|JV|JT|H2|H3) × (IN | PO); PR × (JL|JV|JT|H2|H3)
		if (isKorean(cp) && (cc == lbIN || cc == lbPO)) || (cp == lbPR && isKorean(cc)) {
			continue
		}
		// LB28: (AL | HL) × (AL | HL)
		if (cp == lbAL || cp == lbHL) && (cc == lbAL || cc == lbHL) {
			continue
		}
		// LB29: IS × (AL | HL)
		if cp == lbIS && (cc == lbAL || cc == lbHL) {
			continue
		}
		// LB30: (AL | HL | NU) × [OP-$EastAsian]; [CP-$EastAsian] × (AL | HL | NU)
		if ((cp == lbAL || cp == lbHL || cp == lbNU) && isOP30(cc, effEAW[i])) ||
			(isCP30(cp, effEAW[p]) && (cc == lbAL || cc == lbHL || cc == lbNU)) {
			continue
		}
		// LB30a: sot (RI RI)* RI × RI; [^RI] (RI RI)* RI × RI
		if cc == lbRI && countPrevRI(p)%2 == 1 {
			continue
		}
		// LB30b: EB × EM; [\p{Extended_Pictographic}&\p{Cn}] × EM
		if cc == lbEM && (cp == lbEB || (effExtPic[p] && effCn[p])) {
			continue
		}
		// LB31: ALL ÷ ALL
		out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
	}

	// LB3: Always break at the end of text.
	out = append(out, BreakOpportunity{Pos: len(s), Kind: BreakMandatory})
	return out
}

func isKorean(c lbClass) bool {
	return c == lbJL || c == lbJV || c == lbJT || c == lbH2 || c == lbH3
}

// matchLB25 checks Unicode 15.0.0 UAX #14 LB25 tailored regex rule:
//   NU (SY | IS)* (CL | CP)? × (PO | PR)
//   (PR | PO) × (OP | HY)? NU
//   (OP | HY) × NU
//   NU (SY | IS)* × NU
func matchLB25(p, i int, prevNon, nextNon func(int) int, eff []lbClass) bool {
	cp := eff[p]
	cc := eff[i]

	if (cp == lbPR || cp == lbPO) && (cc == lbNU || ((cc == lbOP || cc == lbHY) && nextNon(i+1) < len(eff) && eff[nextNon(i+1)] == lbNU)) {
		return true
	}
	if (cp == lbOP || cp == lbHY) && cc == lbNU {
		return true
	}
	if cc == lbPO || cc == lbPR || cc == lbNU {
		j := p
		if (cc == lbPO || cc == lbPR) && (eff[j] == lbCL || eff[j] == lbCP) {
			j = prevNon(j - 1)
		}
		for j >= 0 && (eff[j] == lbSY || eff[j] == lbIS) {
			j = prevNon(j - 1)
		}
		if j >= 0 && eff[j] == lbNU {
			return true
		}
	}
	return false
}
