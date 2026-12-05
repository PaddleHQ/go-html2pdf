package font

import (
	"errors"
	"math"
)

// subrBias is the number added to subroutine operands (Type 2 charstrings).
func subrBias(n int) int {
	switch {
	case n < 1240:
		return 107
	case n < 33900:
		return 1131
	}
	return 32768
}

// csScanner walks Type 2 charstrings to find the subroutines they call,
// tracking the operand stack and the stem hint count (for hintmask lengths).
type csScanner struct {
	gsubrs, lsubrs [][]byte
	gused, lused   []bool
	stack          []float64
	nStems         int
	budget         int
	ended          bool
}

var errCSScan = errors.New("font: charstring not understood")

const (
	csGlyphBudget = 1 << 18 // operators scanned per glyph
	csTotalBudget = 1 << 23 // operators scanned per subset, over all glyphs
)

// glyph scans one glyph's charstring.
func (s *csScanner) glyph(cs []byte, lsubrs [][]byte, lused []bool) error {
	s.lsubrs, s.lused = lsubrs, lused
	s.stack, s.nStems, s.ended = s.stack[:0], 0, false
	s.budget = csGlyphBudget
	return s.run(cs, 0)
}

func (s *csScanner) run(cs []byte, depth int) error {
	if depth > 10 {
		return errCSScan
	}
	for i := 0; i < len(cs) && !s.ended; {
		s.budget--
		if s.budget < 0 {
			return errCSScan
		}
		n, err := s.operand(cs, i)
		if err != nil {
			return err
		}
		if n > 0 {
			i += n
			continue
		}
		if len(s.stack) > 513 {
			return errCSScan
		}
		var done bool
		if i, done, err = s.operator(cs, i+1, cs[i], depth); err != nil || done {
			return err
		}
	}
	return nil
}

// operand pushes the number at cs[i], returning its size, or returns 0 if
// cs[i] is an operator.
func (s *csScanner) operand(cs []byte, i int) (int, error) {
	c := cs[i]
	switch {
	case c >= 32 && c <= 246:
		s.push(float64(int(c) - 139))
		return 1, nil
	case c >= 247 && c <= 254:
		if i+2 > len(cs) {
			return 0, errCSScan
		}
		s.push(cffTwoByteInt(c, cs[i+1]))
		return 2, nil
	case c == 28:
		if i+3 > len(cs) {
			return 0, errCSScan
		}
		s.push(float64(int16(u16(cs, i+1))))
		return 3, nil
	case c == 255:
		if i+5 > len(cs) {
			return 0, errCSScan
		}
		s.push(float64(int32(u32(cs, i+1))) / 65536)
		return 5, nil
	}
	return 0, nil
}

// operator handles operator c, whose operands (if any) follow at cs[i],
// returning the offset of what follows and whether the charstring (or the
// subroutine) ends.
func (s *csScanner) operator(cs []byte, i int, c byte, depth int) (next int, done bool, err error) {
	switch c {
	case 10, 29: // callsubr, callgsubr
		if err := s.call(c == 29, depth); err != nil {
			return 0, false, err
		}
		return i, false, nil // the subroutine's operands stay on the stack
	case 11, 14: // return, endchar
		s.ended = c == 14
		return i, true, nil
	case 12:
		if i, err = escape(cs, i); err != nil {
			return 0, false, err
		}
	default:
		if i, err = s.stackClearing(cs, i, c); err != nil {
			return 0, false, err
		}
	}
	s.stack = s.stack[:0]
	return i, false, nil
}

// escape checks the second byte, at cs[i], of a two-byte operator,
// returning the offset of what follows. Only dotsection and the flex
// operators are accepted: they clear the stack, while arithmetic and
// storage operators would need evaluating.
func escape(cs []byte, i int) (int, error) {
	if i >= len(cs) {
		return 0, errCSScan
	}
	esc := cs[i]
	if esc != 0 && (esc < 34 || esc > 37) {
		return 0, errCSScan
	}
	return i + 1, nil
}

// stackClearing handles a hint or path operator c, which clears the stack,
// returning the offset of what follows (past a hint mask).
func (s *csScanner) stackClearing(cs []byte, i int, c byte) (int, error) {
	switch c {
	case 1, 3, 18, 23: // hstem, vstem, hstemhm, vstemhm
		s.nStems += len(s.stack) / 2
	case 19, 20: // hintmask, cntrmask: an implied vstemhm may precede
		s.nStems += len(s.stack) / 2
		i += (s.nStems + 7) / 8
		if i > len(cs) {
			return 0, errCSScan
		}
	case 4, 5, 6, 7, 8, 21, 22, 24, 25, 26, 27, 30, 31: // path operators
	default: // reserved
		return 0, errCSScan
	}
	return i, nil
}

// call pops a subroutine number, marks the local (or global) subroutine
// used and scans it.
func (s *csScanner) call(global bool, depth int) error {
	if len(s.stack) == 0 {
		return errCSScan
	}
	v := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	subrs, used := s.lsubrs, s.lused
	if global {
		subrs, used = s.gsubrs, s.gused
	}
	idx := int(v) + subrBias(len(subrs))
	if v != math.Trunc(v) || idx < 0 || idx >= len(subrs) {
		return errCSScan
	}
	used[idx] = true
	return s.run(subrs[idx], depth+1)
}

func (s *csScanner) push(v float64) { s.stack = append(s.stack, v) }
