package layout

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// CSS math functions: calc(), min(), max() and clamp().
//
// An expression is parsed into a tree whose leaves are already resolved to
// a linear combination of pixels and a percentage of the (not yet known)
// percentage base; relative units such as em and vw are fixed when the style
// is computed, exactly as for plain lengths. Constant folding reduces most
// expressions to a single leaf, which a Length carries as UPx, UPct or
// UCalc (pixels plus percentage). What cannot be folded without the base —
// min(100%, 600px), say — is interned and referenced by a UExpr Length.

// mathNode is a node of a math expression.
type mathNode struct {
	op   byte // 0 leaf, '+', '*' (by k), 'm' min, 'M' max, 'c' clamp
	num  bool // a <number> rather than a length-percentage
	px   float64
	pct  float64 // leaf: percentage part; '*': unused
	k    float64 // '*': factor
	args []*mathNode
}

func (n *mathNode) leaf() bool { return n.op == 0 }

// eval computes the node's value in pixels for percentage base.
func (n *mathNode) eval(base float64) float64 {
	switch n.op {
	case 0:
		return n.px + n.pct*base/100
	case '+':
		v := 0.0
		for _, a := range n.args {
			v += a.eval(base)
		}
		return v
	case '*':
		return n.args[0].eval(base) * n.k
	case 'm', 'M':
		v := n.args[0].eval(base)
		for _, a := range n.args[1:] {
			if w := a.eval(base); (n.op == 'm') == (w < v) {
				v = w
			}
		}
		return v
	case 'c':
		lo, v, hi := n.args[0].eval(base), n.args[1].eval(base), n.args[2].eval(base)
		return math.Max(lo, math.Min(v, hi))
	}
	return 0
}

// key serializes the node for interning.
func (n *mathNode) key(b *strings.Builder) {
	b.WriteByte('(')
	if n.op == 0 {
		b.WriteString(strconv.FormatFloat(n.px, 'g', -1, 64))
		b.WriteByte(',')
		b.WriteString(strconv.FormatFloat(n.pct, 'g', -1, 64))
	} else {
		b.WriteByte(n.op)
		if n.op == '*' {
			b.WriteString(strconv.FormatFloat(n.k, 'g', -1, 64))
		}
		for _, a := range n.args {
			a.key(b)
		}
	}
	b.WriteByte(')')
}

// maxMathDepth bounds the nesting of math expressions.
const maxMathDepth = 32

// mathParser is a recursive-descent parser over a normalised (lower-case)
// value.
type mathParser struct {
	s     string
	i     int
	lc    lenCtx
	depth int
}

// isMathFunc reports whether s starts with a math function.
func isMathFunc(s string) bool {
	return strings.HasPrefix(s, "calc(") || strings.HasPrefix(s, "min(") ||
		strings.HasPrefix(s, "max(") || strings.HasPrefix(s, "clamp(") ||
		strings.HasPrefix(s, "-webkit-calc(")
}

// parseMath parses a whole value consisting of a single math function.
func parseMath(s string, lc lenCtx) (*mathNode, bool) {
	s = strings.TrimSpace(s)
	if !isMathFunc(s) {
		return nil, false
	}
	p := &mathParser{s: s, lc: lc}
	n, ok := p.term()
	p.space()
	if !ok || p.i != len(p.s) {
		return nil, false
	}
	return n, true
}

func (p *mathParser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n') {
		p.i++
	}
}

func (p *mathParser) eat(c byte) bool {
	p.space()
	if p.i < len(p.s) && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}

// sum parses a sequence of products joined by + and -.
func (p *mathParser) sum() (*mathNode, bool) {
	n, ok := p.product()
	if !ok {
		return nil, false
	}
	for {
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '+' && p.s[p.i] != '-' {
			return n, true
		}
		neg := p.s[p.i] == '-'
		p.i++
		m, ok := p.product()
		if !ok || m.num != n.num {
			return nil, false
		}
		if neg {
			m = scale(m, -1)
		}
		n = add(n, m)
	}
}

// product parses a sequence of terms joined by * and /.
func (p *mathParser) product() (*mathNode, bool) {
	n, ok := p.term()
	if !ok {
		return nil, false
	}
	for {
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '*' && p.s[p.i] != '/' {
			return n, true
		}
		div := p.s[p.i] == '/'
		p.i++
		m, ok := p.term()
		if !ok {
			return nil, false
		}
		if n, ok = mul(n, m, div); !ok {
			return nil, false
		}
	}
}

// mul returns n * m, or n / m when div is set; one side must be a number.
func mul(n, m *mathNode, div bool) (*mathNode, bool) {
	switch {
	case div:
		// Only division by a number is defined.
		if !m.num || !m.leaf() || m.px == 0 {
			return nil, false
		}
		return scale(n, 1/m.px), true
	case m.num && m.leaf():
		return scale(n, m.px), true
	case n.num && n.leaf():
		return scale(m, n.px), true
	default:
		return nil, false
	}
}

// term parses a number, dimension, percentage, parenthesised sum or math
// function.
func (p *mathParser) term() (*mathNode, bool) {
	p.space()
	if p.i >= len(p.s) {
		return nil, false
	}
	p.depth++
	if p.depth > maxMathDepth {
		return nil, false
	}
	defer func() { p.depth-- }()
	if p.s[p.i] == '(' {
		p.i++
		n, ok := p.sum()
		return n, ok && p.eat(')')
	}
	if name, ok := p.functionName(); ok {
		return p.function(name)
	}
	return p.dimension()
}

// functionName consumes a function name and its opening parenthesis, if
// one is next.
func (p *mathParser) functionName() (string, bool) {
	j := p.i
	for j < len(p.s) && (isLower(p.s[j]) || p.s[j] == '-' && j+1 < len(p.s) && isLower(p.s[j+1])) {
		j++
	}
	if j > p.i && j < len(p.s) && p.s[j] == '(' {
		name := p.s[p.i:j]
		p.i = j + 1
		return name, true
	}
	return "", false
}

// numberEnd returns the end of the number, with an optional sign and
// exponent, that starts at s[i], or -1 if no number starts there.
func numberEnd(s string, i int) int {
	j := i
	if j < len(s) && (s[j] == '+' || s[j] == '-') {
		j++
	}
	digits := false
	for j < len(s) && (isDigit(s[j]) || s[j] == '.') {
		digits = digits || s[j] != '.'
		j++
	}
	if !digits {
		return -1
	}
	return exponentEnd(s, j)
}

// exponentEnd returns the end of the exponent starting at s[j], or j if
// there is none.
func exponentEnd(s string, j int) int {
	if !hasExponent(s, j) {
		return j
	}
	j += 2
	for j < len(s) && isDigit(s[j]) {
		j++
	}
	return j
}

// dimension parses a number with an optional unit.
func (p *mathParser) dimension() (*mathNode, bool) {
	j := numberEnd(p.s, p.i)
	if j < 0 {
		return nil, false
	}
	f, err := strconv.ParseFloat(p.s[p.i:j], 64)
	if err != nil {
		return nil, false
	}
	u := j
	for u < len(p.s) && (isLower(p.s[u]) || p.s[u] == '%') {
		u++
	}
	unit := p.s[j:u]
	p.i = u
	if unit == "" {
		return &mathNode{num: true, px: f}, true
	}
	l, ok := unitLength(f, unit, p.lc)
	if !ok {
		return nil, false
	}
	if l.U == UPct {
		return &mathNode{pct: l.V}, true
	}
	return &mathNode{px: l.V}, true
}

// hasExponent reports whether an exponent ("e3", "e-3", "e+3") starts at
// s[j].
func hasExponent(s string, j int) bool {
	if j+1 >= len(s) || s[j] != 'e' {
		return false
	}
	if isDigit(s[j+1]) {
		return true
	}
	return (s[j+1] == '-' || s[j+1] == '+') && j+2 < len(s) && isDigit(s[j+2])
}

func isLower(b byte) bool { return b >= 'a' && b <= 'z' }

func (p *mathParser) function(name string) (*mathNode, bool) {
	args, ok := p.args()
	if !ok {
		return nil, false
	}
	switch name {
	case "calc", "-webkit-calc":
		if len(args) != 1 {
			return nil, false
		}
		return args[0], true
	case "min", "max":
		op := byte('m')
		if name == "max" {
			op = 'M'
		}
		return fold(&mathNode{op: op, num: args[0].num, args: args}), true
	case "clamp":
		if len(args) != 3 {
			return nil, false
		}
		return fold(&mathNode{op: 'c', num: args[0].num, args: args}), true
	}
	return nil, false
}

// args parses the comma-separated arguments of a math function up to and
// including the closing parenthesis; all must agree on being numbers.
func (p *mathParser) args() ([]*mathNode, bool) {
	var args []*mathNode
	for {
		n, ok := p.sum()
		if !ok || len(args) > 0 && n.num != args[0].num {
			return nil, false
		}
		args = append(args, n)
		if p.eat(')') {
			return args, true
		}
		if !p.eat(',') {
			return nil, false
		}
	}
}

// add returns a + b, folding leaves.
func add(a, b *mathNode) *mathNode {
	if a.leaf() && b.leaf() {
		return &mathNode{num: a.num, px: a.px + b.px, pct: a.pct + b.pct}
	}
	return &mathNode{op: '+', num: a.num, args: []*mathNode{a, b}}
}

// scale returns n * k, folding leaves.
func scale(n *mathNode, k float64) *mathNode {
	if n.leaf() {
		return &mathNode{num: n.num, px: n.px * k, pct: n.pct * k}
	}
	return &mathNode{op: '*', num: n.num, k: k, args: []*mathNode{n}}
}

// fold evaluates min, max and clamp when the result does not depend on the
// percentage base: all arguments are leaves that are either all pure pixels
// or all pure percentages (percentage bases are never negative, so the
// order of percentages is the order of the lengths they resolve to).
func fold(n *mathNode) *mathNode {
	px, pct := true, true
	for _, a := range n.args {
		if !a.leaf() {
			return n
		}
		px = px && a.pct == 0
		pct = pct && a.px == 0
	}
	switch {
	case px:
		return &mathNode{num: n.num, px: n.eval(0)}
	case pct:
		return &mathNode{num: n.num, pct: n.eval(100)}
	}
	return n
}

// mathLength parses a math function as a length-percentage.
func mathLength(s string, lc lenCtx) (Length, bool) {
	n, ok := parseMath(s, lc)
	if !ok || n.num {
		return Length{}, false
	}
	return nodeLength(n)
}

// nodeLength converts a parsed expression to a Length.
func nodeLength(n *mathNode) (Length, bool) {
	if !n.leaf() {
		idx, ok := internExpr(n)
		if !ok {
			return Length{}, false
		}
		return Length{V: float64(idx), U: UExpr}, true
	}
	if math.IsNaN(n.px) || math.IsInf(n.px, 0) || math.IsNaN(n.pct) || math.IsInf(n.pct, 0) {
		return Length{}, false
	}
	switch {
	case n.pct == 0:
		return Length{V: n.px}, true
	case n.px == 0:
		return Length{V: n.pct, U: UPct}, true
	}
	return Length{V: n.px, P: float32(n.pct), U: UCalc}, true
}

// mathNumber parses a math function as a plain number.
func mathNumber(s string) (float64, bool) {
	n, ok := parseMath(s, lenCtx{})
	if !ok || !n.num || !n.leaf() || math.IsNaN(n.px) || math.IsInf(n.px, 0) {
		return 0, false
	}
	return n.px, true
}

// parseNumber parses a <number>, accepting math functions.
func parseNumber(s string) (float64, bool) {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, true
	}
	return mathNumber(s)
}

// maxExprs bounds the number of distinct unfoldable expressions kept for the
// life of the process. Beyond it such declarations are ignored.
const maxExprs = 1 << 12

// exprs interns unfoldable expressions. Lengths are plain values copied
// freely between styles, so they refer to expressions by index; readers load
// the slice without locking.
var exprs struct {
	mu    sync.Mutex
	byKey map[string]int
	list  atomic.Pointer[[]*mathNode]
}

func internExpr(n *mathNode) (int, bool) {
	var b strings.Builder
	n.key(&b)
	k := b.String()
	exprs.mu.Lock()
	defer exprs.mu.Unlock()
	if i, ok := exprs.byKey[k]; ok {
		return i, true
	}
	var cur []*mathNode
	if p := exprs.list.Load(); p != nil {
		cur = *p
	}
	if len(cur) >= maxExprs {
		return 0, false
	}
	next := append(slices.Clip(cur), n)
	exprs.list.Store(&next)
	if exprs.byKey == nil {
		exprs.byKey = map[string]int{}
	}
	exprs.byKey[k] = len(cur)
	return len(cur), true
}

func exprAt(i int) *mathNode {
	if p := exprs.list.Load(); p != nil && i >= 0 && i < len(*p) {
		return (*p)[i]
	}
	return nil
}
