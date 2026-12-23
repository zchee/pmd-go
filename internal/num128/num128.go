// Package num128 provides zero-allocation 128-bit integer and rational
// arithmetic for deterministic PMD layout units and table formulas.
package num128

import (
	"errors"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

const (
	// limit is 10^18: reduced numerator and denominator of table formula values
	// stay strictly below this bound.
	limit uint64 = 1_000_000_000_000_000_000

	// MaxDigits is the maximum number of digits allowed in a table cell number.
	MaxDigits = 18

	// MaxDecimals is the maximum number of digits after the decimal point.
	MaxDecimals = 9
)

// ErrTooLarge reports that a rational value or its formatted decimal exceeds
// the 18-digit bound specified for PMD table numbers.
var ErrTooLarge = errors.New("number too large")

// uint128 represents an unsigned 128-bit integer (hi << 64 | lo).
type uint128 struct {
	hi, lo uint64
}

func u128From64(v uint64) uint128 { return uint128{lo: v} }

func (a uint128) isZero() bool { return a.hi == 0 && a.lo == 0 }

func (a uint128) fits64() bool { return a.hi == 0 }

func (a uint128) cmp(b uint128) int {
	if a.hi != b.hi {
		if a.hi < b.hi {
			return -1
		}
		return 1
	}
	if a.lo != b.lo {
		if a.lo < b.lo {
			return -1
		}
		return 1
	}
	return 0
}

func (a uint128) add(b uint128) uint128 {
	lo, carry := bits.Add64(a.lo, b.lo, 0)
	hi, _ := bits.Add64(a.hi, b.hi, carry)
	return uint128{hi: hi, lo: lo}
}

func (a uint128) sub(b uint128) uint128 {
	lo, borrow := bits.Sub64(a.lo, b.lo, 0)
	hi, _ := bits.Sub64(a.hi, b.hi, borrow)
	return uint128{hi: hi, lo: lo}
}

func (a uint128) lsh1() uint128 {
	return uint128{
		hi: (a.hi << 1) | (a.lo >> 63),
		lo: a.lo << 1,
	}
}

func mul64(a, b uint64) uint128 {
	hi, lo := bits.Mul64(a, b)
	return uint128{hi: hi, lo: lo}
}

// divMod returns q, r such that a = q*b + r and 0 <= r < b. b must be non-zero.
func (a uint128) divMod(b uint128) (uint128, uint128) {
	if a.hi == 0 && b.hi == 0 {
		q, r := bits.Div64(0, a.lo, b.lo)
		return uint128{lo: q}, uint128{lo: r}
	}
	if b.hi == 0 {
		qhi, rhi := bits.Div64(0, a.hi, b.lo)
		qlo, rlo := bits.Div64(rhi, a.lo, b.lo)
		return uint128{hi: qhi, lo: qlo}, uint128{lo: rlo}
	}
	if a.cmp(b) < 0 {
		return uint128{}, a
	}
	// Binary long division when divisor uses more than 64 bits.
	var q, r uint128
	n := 128 - (bits.LeadingZeros64(a.hi) + func() int {
		if a.hi == 0 {
			return bits.LeadingZeros64(a.lo)
		}
		return 0
	}())
	for i := n - 1; i >= 0; i-- {
		r = r.lsh1()
		var bit uint64
		if i >= 64 {
			bit = (a.hi >> (i - 64)) & 1
		} else {
			bit = (a.lo >> i) & 1
		}
		r.lo |= bit
		if r.cmp(b) >= 0 {
			r = r.sub(b)
			if i >= 64 {
				q.hi |= 1 << (i - 64)
			} else {
				q.lo |= 1 << i
			}
		}
	}
	return q, r
}

func gcd64(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func gcd128(a, b uint128) uint128 {
	for !b.isZero() {
		if a.fits64() && b.fits64() {
			return u128From64(gcd64(a.lo, b.lo))
		}
		_, r := a.divMod(b)
		a, b = b, r
	}
	return a
}

var pow10 = [20]uint64{
	1,
	10,
	100,
	1_000,
	10_000,
	100_000,
	1_000_000,
	10_000_000,
	100_000_000,
	1_000_000_000,
	10_000_000_000,
	100_000_000_000,
	1_000_000_000_000,
	10_000_000_000_000,
	100_000_000_000_000,
	1_000_000_000_000_000,
	10_000_000_000_000_000,
	100_000_000_000_000_000,
	1_000_000_000_000_000_000,
	10_000_000_000_000_000_000,
}

// MulDivRound computes Euclidean half-up division floor((2*num + den) / (2*den))
// for a*b / den without overflow or floating point. den must be strictly positive.
func MulDivRound(a, b, den int64) int64 {
	if den <= 0 {
		panic("num128.MulDivRound: denominator must be positive")
	}
	neg := (a < 0) != (b < 0)
	ua := absUint64(a)
	ub := absUint64(b)
	ud := uint64(den)

	// Compute |num| = ua * ub, then 2*|num| = mag2.
	mag := mul64(ua, ub)
	mag2 := mag.lsh1()
	denU := u128From64(ud)
	den2 := denU.lsh1()

	if !neg {
		q, _ := mag2.add(denU).divMod(den2)
		if q.hi != 0 || q.lo > math.MaxInt64 {
			panic("num128: MulDivRound overflow")
		}
		return int64(q.lo)
	}
	// For num <= 0:
	// floor((-mag2 + ud) / (2*ud)).
	if mag2.cmp(denU) <= 0 {
		return 0
	}
	// -mag2 + ud = -(mag2 - ud) < 0.
	// Euclidean floor(-X / D) = -((X + D - 1) / D) for X > 0, D > 0.
	x := mag2.sub(denU)
	q, r := x.divMod(den2)
	if !r.isZero() {
		q = q.add(u128From64(1))
	}
	if q.hi != 0 || q.lo > 1<<63 {
		panic("num128: MulDivRound overflow")
	}
	if q.lo == 1<<63 {
		return math.MinInt64
	}
	return -int64(q.lo)
}

// MulDivTrunc computes a*b / den using 128-bit intermediate precision,
// truncating toward zero. It panics if den is zero or the quotient overflows int64.
func MulDivTrunc(a, b, den int64) int64 {
	if den == 0 {
		panic("num128: division by zero")
	}
	neg := ((a < 0) != (b < 0)) != (den < 0)
	mag := mul64(absUint64(a), absUint64(b))
	q, _ := mag.divMod(u128From64(absUint64(den)))
	if q.hi != 0 || (!neg && q.lo > math.MaxInt64) || (neg && q.lo > 1<<63) {
		panic("num128: MulDivTrunc overflow")
	}
	if neg {
		if q.lo == 1<<63 {
			return math.MinInt64
		}
		return -int64(q.lo)
	}
	return int64(q.lo)
}

func absUint64(v int64) uint64 {
	if v < 0 {
		return uint64(-(v + 1)) + 1
	}
	return uint64(v)
}

// Rat128 is a reduced exact rational number whose numerator and denominator
// magnitudes are strictly below 10^18, matching PMD table formula arithmetic.
type Rat128 struct {
	neg bool
	num uint64 // 0 <= num < 10^18; if num == 0, neg is always false
	den uint64 // 1 <= den < 10^18
}

// Zero is the rational value 0.
var Zero = Rat128{den: 1}

func newRat(neg bool, num, den uint128) (Rat128, error) {
	if den.isZero() {
		return Rat128{}, ErrTooLarge
	}
	if num.isZero() {
		return Zero, nil
	}
	g := gcd128(num, den)
	nq, _ := num.divMod(g)
	dq, _ := den.divMod(g)
	if !nq.fits64() || !dq.fits64() || nq.lo >= limit || dq.lo >= limit {
		return Rat128{}, ErrTooLarge
	}
	return Rat128{neg: neg, num: nq.lo, den: dq.lo}, nil
}

func (r Rat128) norm() Rat128 {
	if r.den == 0 {
		return Rat128{num: 0, den: 1}
	}
	return r
}

// Whole returns the rational representation of an integer whose magnitude is
// strictly below 10^18.
func Whole(v int64) Rat128 {
	if v == 0 {
		return Zero
	}
	mag := absUint64(v)
	if mag >= limit {
		panic("num128.Whole: value out of range")
	}
	return Rat128{neg: v < 0, num: mag, den: 1}
}

// ParseLiteral parses an unsigned formula number literal (digits optionally
// followed by '.' and digits, at most 18 digits total).
func ParseLiteral(text string) (Rat128, bool) {
	whole, frac, hasDot := strings.Cut(text, ".")
	if !isAllDigits(whole) || (hasDot && !isAllDigits(frac)) {
		return Rat128{}, false
	}
	if len(whole)+len(frac) > MaxDigits {
		return Rat128{}, false
	}
	var digits string
	if hasDot {
		digits = whole + frac
	} else {
		digits = whole
	}
	coeff, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return Rat128{}, false
	}
	r, err := newRat(false, u128From64(coeff), u128From64(pow10[len(frac)]))
	if err != nil {
		return Rat128{}, false
	}
	return r, true
}

// ParseCell parses a PMD table cell number written with exactly decimals
// digits after the decimal point and no leading zeros or negative zero.
func ParseCell(text string, decimals uint32) (Rat128, bool) {
	digits, isNeg := strings.CutPrefix(text, "-")
	var whole, frac string
	if decimals == 0 {
		whole = digits
	} else {
		var ok bool
		whole, frac, ok = strings.Cut(digits, ".")
		if !ok {
			return Rat128{}, false
		}
	}
	if len(whole) == 0 || !isAllDigits(whole) || (len(frac) > 0 && !isAllDigits(frac)) {
		return Rat128{}, false
	}
	if uint32(len(frac)) != decimals || len(whole)+len(frac) > MaxDigits {
		return Rat128{}, false
	}
	if whole != "0" && whole[0] == '0' {
		return Rat128{}, false
	}
	r, ok := ParseLiteral(digits)
	if !ok {
		return Rat128{}, false
	}
	if isNeg {
		if r.IsZero() {
			return Rat128{}, false
		}
		return r.Neg(), true
	}
	return r, true
}

func isAllDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// IsZero reports whether r equals 0.
func (r Rat128) IsZero() bool { return r.norm().num == 0 }

// Neg returns -r.
func (r Rat128) Neg() Rat128 {
	r = r.norm()
	if r.num == 0 {
		return Zero
	}
	return Rat128{neg: !r.neg, num: r.num, den: r.den}
}

// Abs returns |r|.
func (r Rat128) Abs() Rat128 {
	r = r.norm()
	return Rat128{num: r.num, den: r.den}
}

// Add returns r + other.
func (r Rat128) Add(other Rat128) (Rat128, error) {
	r = r.norm()
	other = other.norm()
	a := mul64(r.num, other.den)
	b := mul64(other.num, r.den)
	den := mul64(r.den, other.den)
	if r.neg == other.neg {
		return newRat(r.neg, a.add(b), den)
	}
	cmp := a.cmp(b)
	if cmp == 0 {
		return Zero, nil
	}
	if cmp > 0 {
		return newRat(r.neg, a.sub(b), den)
	}
	return newRat(other.neg, b.sub(a), den)
}

// Sub returns r - other.
func (r Rat128) Sub(other Rat128) (Rat128, error) {
	return r.norm().Add(other.norm().Neg())
}

// Mul returns r * other.
func (r Rat128) Mul(other Rat128) (Rat128, error) {
	r = r.norm()
	other = other.norm()
	return newRat(r.neg != other.neg, mul64(r.num, other.num), mul64(r.den, other.den))
}

// Div returns r / other. It panics if other is zero.
func (r Rat128) Div(other Rat128) (Rat128, error) {
	r = r.norm()
	other = other.norm()
	if other.num == 0 {
		panic("num128: division by zero")
	}
	return newRat(r.neg != other.neg, mul64(r.num, other.den), mul64(r.den, other.num))
}

// LessThan reports whether r < other.
func (r Rat128) LessThan(other Rat128) bool {
	r = r.norm()
	other = other.norm()
	if r.neg != other.neg {
		return r.neg
	}
	a := mul64(r.num, other.den)
	b := mul64(other.num, r.den)
	if r.neg {
		return a.cmp(b) > 0
	}
	return a.cmp(b) < 0
}

// coeff returns the magnitude of r rounded half-away-from-zero to decimals
// places multiplied by 10^decimals, and whether the rounded value is negative.
func (r Rat128) coeff(decimals uint32) (bool, uint128) {
	r = r.norm()
	scale := u128From64(pow10[decimals])
	scaled := mul64(r.num, scale.lo)
	den := u128From64(r.den)
	q, rem := scaled.divMod(den)
	if rem.lsh1().cmp(den) >= 0 {
		q = q.add(u128From64(1))
	}
	if q.isZero() {
		return false, q
	}
	return r.neg, q
}

// Round returns r rounded half-away-from-zero to decimals places.
func (r Rat128) Round(decimals uint32) (Rat128, error) {
	if decimals > MaxDigits {
		return Rat128{}, ErrTooLarge
	}
	r = r.norm()
	neg, c := r.coeff(decimals)
	return newRat(neg, c, u128From64(pow10[decimals]))
}

// Format formats r rounded half-away-from-zero to decimals places in canonical
// PMD cell syntax, returning ErrTooLarge if it exceeds 18 total digits.
func (r Rat128) Format(decimals uint32) (string, error) {
	if decimals >= MaxDigits {
		return "", ErrTooLarge
	}
	r = r.norm()
	neg, c := r.coeff(decimals)
	if !c.fits64() || c.lo >= limit {
		return "", ErrTooLarge
	}
	raw := strconv.FormatUint(c.lo, 10)
	minWidth := int(decimals) + 1
	if len(raw) < minWidth {
		raw = strings.Repeat("0", minWidth-len(raw)) + raw
	}
	if len(raw) > MaxDigits {
		return "", ErrTooLarge
	}
	split := len(raw) - int(decimals)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	b.WriteString(raw[:split])
	if decimals > 0 {
		b.WriteByte('.')
		b.WriteString(raw[split:])
	}
	return b.String(), nil
}
