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
	// Default @missing assignments in Unicode 16.0.0 LineBreak.txt.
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

func isEAWFWH(r rune) bool { return inRanges(eawFWHRanges, uint32(r)) }
func isExtPic(r rune) bool { return inRanges(extPicRanges, uint32(r)) }
func isPi(r rune) bool     { return inRanges(gcPiRanges, uint32(r)) }
func isPf(r rune) bool     { return inRanges(gcPfRanges, uint32(r)) }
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

// LineBreaks computes all Unicode 16.0.0 UAX #14 line break opportunities for s,
// including the mandatory break at len(s) when s is non-empty.
func LineBreaks(s string) []BreakOpportunity {
	if len(s) == 0 {
		return nil
	}

	type item struct {
		pos    int
		r      rune
		raw    lbClass // original class before LB1 / LB9
		cls    lbClass // resolved class (after LB1, LB9, LB10)
		eaw    bool
		pi     bool
		pf     bool
		extPic bool
		cn     bool
	}

	items := make([]item, 0, len(s))
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		raw := lookupLB(r)
		cls := raw
		// LB1: Assign a line breaking class to each code point of the input.
		switch cls {
		case lbAI, lbSG, lbXX:
			cls = lbAL
		case lbSA:
			// Complex context (e.g. Thai); dictionary breaking is out of scope
			// in layout version 1. Treat combining marks as CM else AL.
			cls = lbAL
		case lbCJ:
			cls = lbNS
		}
		items = append(items, item{
			pos:    i,
			r:      r,
			raw:    raw,
			cls:    cls,
			eaw:    isEAWFWH(r),
			pi:     isPi(r),
			pf:     isPf(r),
			extPic: isExtPic(r),
			cn:     isCn(r),
		})
		i += w
	}

	n := len(items)
	// breaks[k] holds whether there is a break before items[k] (for k in 1..n-1).
	// Also keep effective class after LB9/LB10 and preserve original before LB9.
	// Using a parallel effective slice plus skip map for LB9 CM/ZWJ sequences.
	eff := make([]lbClass, n)
	effEAW := make([]bool, n)
	effPi := make([]bool, n)
	effPf := make([]bool, n)
	effExtPic := make([]bool, n)
	effCn := make([]bool, n)
	effRune := make([]rune, n)
	// For each position, attached[i] is true if items[i] is absorbed by LB9
	// into the preceding base character.
	attached := make([]bool, n)
	for i := range n {
		c := items[i].cls
		if i == 0 {
			if c == lbCM || c == lbZWJ {
				// LB10: Treat any remaining combining mark or ZWJ as AL.
				c = lbAL
			}
			eff[i] = c
			effEAW[i] = items[i].eaw
			effPi[i] = items[i].pi
			effPf[i] = items[i].pf
			effExtPic[i] = items[i].extPic
			effCn[i] = items[i].cn
			effRune[i] = items[i].r
			continue
		}
		if (c == lbCM || c == lbZWJ) &&
			!isHardBreak(items[i-1].raw) && items[i-1].raw != lbSP && items[i-1].raw != lbZW {
			attached[i] = true
			eff[i] = eff[i-1]
			effEAW[i] = effEAW[i-1]
			effPi[i] = effPi[i-1]
			effPf[i] = effPf[i-1]
			effExtPic[i] = effExtPic[i-1]
			effCn[i] = effCn[i-1]
			effRune[i] = effRune[i-1]
			continue
		}
		if c == lbCM || c == lbZWJ {
			// LB10
			c = lbAL
		}
		eff[i] = c
		effEAW[i] = items[i].eaw
		effPi[i] = items[i].pi
		effPf[i] = items[i].pf
		effExtPic[i] = items[i].extPic
		effCn[i] = items[i].cn
		effRune[i] = items[i].r
	}

	// Track RI (regional indicator) runs for LB30a, respecting LB9.
	// Evaluate break decision between position i-1 and i (for i in 1..n-1).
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
	nextNonSP := func(idx int) int {
		for idx < n && (attached[idx] || eff[idx] == lbSP) {
			idx++
		}
		return idx
	}

	// Count contiguous preceding RI (ignoring attached CM/ZWJ).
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

	// Precompute LB28a dotted circle / AK / AS / VI / VF matching helper.
	isAKOrDCOrAS := func(idx int) bool {
		if idx < 0 || idx >= n {
			return false
		}
		return eff[idx] == lbAK || eff[idx] == lbAS || effRune[idx] == 0x25CC
	}

	// Compute break decision before each byte index i (1..n-1).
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

		// From here, i is not attached, so eff[i] is the class of items[i].
		// p is the last non-attached position before i.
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
		// LB13: × CL; × CP; × EX; × SY
		if cc == lbCL || cc == lbCP || cc == lbEX || cc == lbSY {
			continue
		}
		// LB14: OP SP* ×
		if j := prevNonSP(p); j >= 0 && eff[j] == lbOP {
			continue
		}
		// LB15a: (sot | BK | CR | LF | NL | OP | QU | GL | SP | ZW) [\p{Pi}&QU] SP* ×
		if j := prevNonSP(p); j >= 0 && effPi[j] && eff[j] == lbQU {
			k := prevNonAttached(j - 1)
			if j == 0 || k < 0 || isHardBreak(items[k].raw) || eff[k] == lbOP || eff[k] == lbQU || eff[k] == lbGL || eff[k] == lbSP || eff[k] == lbZW {
				continue
			}
		}
		// LB15b: × [\p{Pf}&QU] (SP | GL | WJ | CL | QU | CP | EX | IS | SY | BK | CR | LF | NL | ZW | eot)
		if effPf[i] && cc == lbQU {
			k := nextNonAttached(i + 1)
			if k >= n || eff[k] == lbSP || eff[k] == lbGL || eff[k] == lbWJ || eff[k] == lbCL ||
				eff[k] == lbQU || eff[k] == lbCP || eff[k] == lbEX || eff[k] == lbIS ||
				eff[k] == lbSY || isHardBreak(items[k].raw) || eff[k] == lbZW {
				continue
			}
		}
		// LB15c: SP ÷ IS NU
		if cp == lbSP && cc == lbIS {
			if k := nextNonAttached(i + 1); k < n && eff[k] == lbNU {
				out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
				continue
			}
		}
		// LB15d: × IS
		if cc == lbIS {
			continue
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
		// LB19: × [\p{QU}-\p{Pi}] ; [\p{QU}-\p{Pf}] ×
		if (cc == lbQU && !effPi[i]) || (cp == lbQU && !effPf[p]) {
			continue
		}
		// LB19a: [^$EastAsian] × QU; × QU ( [^$EastAsian] | eot ); QU × [^$EastAsian]; ( sot | [^$EastAsian] ) QU ×
		if cc == lbQU {
			if !effEAW[p] {
				continue
			}
			k := nextNonAttached(i + 1)
			if k >= n || !effEAW[k] {
				continue
			}
		}
		if cp == lbQU {
			if !effEAW[i] {
				continue
			}
			k := prevNonAttached(p - 1)
			if p == 0 || k < 0 || !effEAW[k] {
				continue
			}
		}
		// LB20: ÷ CB; CB ÷
		if cc == lbCB || cp == lbCB {
			out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
			continue
		}
		// LB20a: ( sot | BK | CR | LF | NL | SP | ZW | CB | GL ) ( HY | U+2010 ) × AL
		if (cp == lbHY || effRune[p] == 0x2010) && cc == lbAL {
			k := prevNonAttached(p - 1)
			if p == 0 || k < 0 || isHardBreak(items[k].raw) || eff[k] == lbSP || eff[k] == lbZW || eff[k] == lbCB || eff[k] == lbGL {
				continue
			}
		}
		// LB21: × BA; × HY; × NS; BB ×
		if cc == lbBA || cc == lbHY || cc == lbNS || cp == lbBB {
			continue
		}
		// LB21a: HL HY × [^HL]
		if cp == lbHY && cc != lbHL {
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
		// LB25: Numeric expressions (NU (SY|IS)* (CL|CP)? (PO|PR)?) and (PR|PO)? (OP|HY)? NU ...
		if matchLB25(p, i, prevNonAttached, nextNonAttached, eff) {
			continue
		}
		// LB26: Korean syllable blocks
		if (cp == lbJL && (cc == lbJL || cc == lbJV || cc == lbH2 || cc == lbH3)) ||
			((cp == lbJV || cp == lbH2) && (cc == lbJV || cc == lbJT)) ||
			((cp == lbJT || cp == lbH3) && cc == lbJT) {
			continue
		}
		// LB27: (JL|JV|JT|H2|H3) × PO; PR × (JL|JV|JT|H2|H3)
		if (isKorean(cp) && cc == lbPO) || (cp == lbPR && isKorean(cc)) {
			continue
		}
		// LB28: (AL | HL) × (AL | HL)
		if (cp == lbAL || cp == lbHL) && (cc == lbAL || cc == lbHL) {
			continue
		}
		// LB28a: Brahmic orthographic syllables
		if isAP := (cp == lbAP); isAP && isAKOrDCOrAS(i) {
			continue
		}
		if isAKOrDCOrAS(p) && (cc == lbVF || cc == lbVI) {
			continue
		}
		if cp == lbVI && isAKOrDCOrAS(i) {
			if k := prevNonAttached(p - 1); k >= 0 && isAKOrDCOrAS(k) {
				continue
			}
		}
		if isAKOrDCOrAS(p) && isAKOrDCOrAS(i) {
			if k := nextNonAttached(i + 1); k < n && eff[k] == lbVF {
				continue
			}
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
		_ = nextNonSP
		out = append(out, BreakOpportunity{Pos: items[i].pos, Kind: BreakAllowed})
	}

	// LB3: Always break at the end of text.
	out = append(out, BreakOpportunity{Pos: len(s), Kind: BreakMandatory})
	return out
}

func isKorean(c lbClass) bool {
	return c == lbJL || c == lbJV || c == lbJT || c == lbH2 || c == lbH3
}

// matchLB25 checks the Unicode 16.0.0 UAX #14 LB25 tailored regex rule:
//   NU (SY | IS)* CL × PO
//   NU (SY | IS)* CP × PO
//   NU (SY | IS)* CL × PR
//   NU (SY | IS)* CP × PR
//   NU (SY | IS)* × PO
//   NU (SY | IS)* × PR
//   PO × OP NU
//   PO × OP IS NU
//   PO × NU
//   PR × OP NU
//   PR × OP IS NU
//   PR × NU
//   HY × NU
//   IS × NU
//   NU (SY | IS)* × NU
//   (PR | PO) × (OP | HY) NU  (Wait: Unicode 16.0.0 LB25 includes OP/HY/IS)
func matchLB25(p, i int, prevNon, nextNon func(int) int, eff []lbClass) bool {
	cp := eff[p]
	cc := eff[i]

	// (PR | PO) × (OP | HY)? NU, plus PO/PR × OP IS NU.
	if cp == lbPR || cp == lbPO {
		if cc == lbNU {
			return true
		}
		if cc == lbOP || cc == lbHY {
			k := nextNon(i + 1)
			if k < len(eff) && eff[k] == lbNU {
				return true
			}
			if cc == lbOP && k < len(eff) && eff[k] == lbIS {
				if k2 := nextNon(k + 1); k2 < len(eff) && eff[k2] == lbNU {
					return true
				}
			}
		}
	}
	// (OP | HY | IS) × NU
	if (cp == lbOP || cp == lbHY || cp == lbIS) && cc == lbNU {
		return true
	}
	// NU (SY | IS)* (CL | CP)? × (PO | PR)
	// NU (SY | IS)* × NU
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
