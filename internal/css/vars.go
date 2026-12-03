package css

import "strings"

// Custom properties and var().
//
// Custom properties (--name: value) are ordinary declarations in the
// cascade: Compute reports them under their case-sensitive name with their
// normalised, unsubstituted value. Inheritance and var() substitution need
// the parent's values and so happen per element, at computed-value time, in
// the layout package (see Substitute).
//
// A declaration of a standard property whose value contains var() cannot be
// expanded or validated until then. It is cascaded as a "pending" value on
// each longhand it would set: a marker byte, the property as written
// (possibly a shorthand), a colon and the raw value. ResolvePending
// substitutes the variables, expands the shorthand and picks the longhand.

// pendingMark starts a pending-substitution value. Normalised values never
// contain control characters, so it cannot clash with a real value.
const pendingMark = '\x01'

// MaxVarLength bounds the length of a value after var() substitution, so
// that nested references cannot expand exponentially. Longer results are
// invalid at computed-value time.
const MaxVarLength = 1 << 16

// maxVarDepth bounds the nesting of var() fallbacks within one value.
const maxVarDepth = 32

// IsCustomProp reports whether name is a custom property name (--*).
func IsCustomProp(name string) bool { return len(name) > 2 && name[0] == '-' && name[1] == '-' }

func validCustomName(s string) bool {
	for i := 2; i < len(s); i++ {
		if c := s[i]; !isNameChar(c) {
			return false
		}
	}
	return true
}

// pending appends pending-substitution declarations for name: v.
func pending(dst []Declaration, name, v string, imp bool) []Declaration {
	pv := string(pendingMark) + name + ":" + v
	if longs, ok := shorthands[name]; ok {
		for _, l := range longs {
			dst = append(dst, Declaration{l, pv, imp})
		}
		return dst
	}
	return append(dst, Declaration{name, pv, imp})
}

// IsPending reports whether a cascaded value awaits var() substitution.
func IsPending(v string) bool { return v != "" && v[0] == pendingMark }

// ResolvePending computes the value of longhand prop from its pending
// cascaded value v, looking custom properties up with lookup. ok is false
// when the declaration is invalid at computed-value time: a referenced
// variable is missing without a fallback, or the substituted value is not
// valid for the property.
func ResolvePending(prop, v string, lookup func(name string) (string, bool)) (string, bool) {
	if !IsPending(v) {
		return v, true
	}
	name, raw, ok := strings.Cut(v[1:], ":")
	if !ok {
		return "", false
	}
	sub, ok := Substitute(raw, lookup)
	if !ok || sub == "" {
		return "", false
	}
	var buf [8]Declaration
	for _, d := range expand(buf[:0], name, sub, false) {
		if d.Name == prop {
			return d.Value, true
		}
	}
	return "", false
}

// Substitute replaces every var(--name) and var(--name, fallback) in v.
// lookup reports the computed value of a custom property; a missing
// property uses the fallback, and without one the substitution fails.
func Substitute(v string, lookup func(name string) (string, bool)) (string, bool) {
	if !strings.Contains(v, "var(") {
		return v, true
	}
	var b strings.Builder
	if !substitute(&b, v, lookup, 0) || b.Len() > MaxVarLength {
		return "", false
	}
	return strings.TrimSpace(b.String()), true
}

func substitute(b *strings.Builder, v string, lookup func(string) (string, bool), depth int) bool {
	if depth > maxVarDepth {
		return false
	}
	for i := 0; i < len(v); {
		c := v[i]
		switch {
		case isQuote(c):
			j := skipString(v, i)
			b.WriteString(v[i:j])
			i = j
			continue
		case c == '\\' && i+1 < len(v):
			b.WriteString(v[i : i+2])
			i += 2
			continue
		case c == 'v' && strings.HasPrefix(v[i:], "var(") && wordStart(v, i):
			var ok bool
			if i, ok = substituteVar(b, v, i, lookup, depth); !ok {
				return false
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return true
}

// substituteVar writes the substitution of the var() reference starting
// at v[i] to b, returning the index just past it; ok is false if the
// substitution fails.
func substituteVar(b *strings.Builder, v string, i int, lookup func(string) (string, bool), depth int) (next int, ok bool) {
	end := closeParen(v, i+4)
	args := v[i+4 : end]
	i = min(end+1, len(v))
	name, fallback, hasFallback := strings.Cut(args, ",")
	name = strings.TrimSpace(name)
	if !IsCustomProp(name) {
		return i, false
	}
	val, ok := lookup(name)
	start := b.Len()
	switch {
	case ok:
		writeSep(b, val, start)
		b.WriteString(val)
	case hasFallback:
		fb := strings.TrimSpace(fallback)
		if !substituteFallback(b, fb, lookup, depth) {
			return i, false
		}
	default:
		return i, false
	}
	if b.Len() > MaxVarLength {
		return i, false
	}
	// Keep the substituted tokens from fusing with what follows.
	if b.Len() > start && fusesWithNext(b, v, i) {
		b.WriteByte(' ')
	}
	return i, true
}

// fusesWithNext reports whether the identifier character ending b would
// fuse with an identifier character at v[i].
func fusesWithNext(b *strings.Builder, v string, i int) bool {
	return i < len(v) && isNameChar(v[i]) && isNameChar(lastByte(b))
}

func substituteFallback(b *strings.Builder, fb string, lookup func(string) (string, bool), depth int) bool {
	if fb == "" {
		return true
	}
	start := b.Len()
	writeSep(b, fb, start)
	return substitute(b, fb, lookup, depth+1)
}

// writeSep writes a space if val would otherwise fuse with the preceding
// identifier or number.
func writeSep(b *strings.Builder, val string, start int) {
	if start > 0 && val != "" && isNameChar(val[0]) && isNameChar(lastByte(b)) {
		b.WriteByte(' ')
	}
}

func lastByte(b *strings.Builder) byte {
	s := b.String()
	if s == "" {
		return ' '
	}
	return s[len(s)-1]
}

// closeParen returns the index of the ')' closing a group whose contents
// start at v[i], or len(v) if it is unterminated.
func closeParen(v string, i int) int {
	depth := 0
	for i < len(v) {
		switch c := v[i]; c {
		case '"', '\'':
			i = skipString(v, i)
			continue
		case '\\':
			i += 2
			continue
		case '(', '[':
			depth++
		case ')', ']':
			if depth == 0 {
				return i
			}
			depth--
		}
		i++
	}
	return len(v)
}
