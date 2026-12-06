package css

import "strings"

// Custom properties and var().
//
// Custom properties (--name: value) are ordinary declarations in the
// cascade: Compute reports them under their case-sensitive name with their
// normalized, unsubstituted value. Inheritance and var() substitution need
// the parent's values and so happen per element, at computed-value time, in
// the layout package (see Substitute).
//
// A declaration of a standard property whose value contains var() cannot be
// expanded or validated until then. It is cascaded as a pending declaration
// on each longhand it would set, holding the property as written (possibly a
// shorthand) and the raw value. Computed.Resolve substitutes the variables,
// expands the shorthand and picks the longhand.

// maxVarLength bounds the length of a value after var() substitution, so
// that nested references cannot expand exponentially. Longer results are
// invalid at computed-value time.
const maxVarLength = 1 << 16

// maxVarDepth bounds the nesting of var() fallbacks within one value.
const maxVarDepth = 32

// pending appends pending declarations for name: v.
func pending(dst []Declaration, name, v string, imp bool) []Declaration {
	if longs, ok := shorthands[name]; ok {
		for _, l := range longs {
			dst = append(dst, Declaration{Name: l, Value: v, Important: imp, Pending: name})
		}
		return dst
	}
	return append(dst, Declaration{Name: name, Value: v, Important: imp, Pending: name})
}

// Resolve returns the cascaded value of longhand prop, with var()
// substituted through lookup if the declaration is pending. ok is false
// when prop is not declared, or when it is invalid at computed-value time:
// a referenced variable is missing without a fallback, or the substituted
// value is not valid for the property.
func (c *Computed) Resolve(prop string, lookup func(name string) (string, bool)) (string, bool) {
	v, ok := c.Decls[prop]
	if !ok {
		return "", false
	}
	declared, ok := c.Pending[prop]
	if !ok {
		return v, true
	}
	return resolvePending(prop, declared, v, lookup)
}

// resolvePending computes the value of longhand prop from a pending
// declaration of the property declared with the raw value v.
func resolvePending(prop, declared, v string, lookup func(name string) (string, bool)) (string, bool) {
	sub, ok := Substitute(v, lookup)
	if !ok || sub == "" {
		return "", false
	}
	var buf [8]Declaration
	for _, d := range expand(buf[:0], declared, sub, false) {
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
	if !substitute(&b, v, lookup, 0) || b.Len() > maxVarLength {
		return "", false
	}
	return strings.TrimSpace(b.String()), true
}

func substitute(b *strings.Builder, v string, lookup func(string) (string, bool), depth int) bool {
	if depth > maxVarDepth {
		return false
	}
	for i := 0; i < len(v); {
		t, j := nextToken(v, i)
		if t.kind == tkEOF {
			break
		}
		if t.kind == tkFunction && strings.EqualFold(t.value, "var") {
			var ok bool
			if i, ok = substituteVar(b, v, j, lookup, depth); !ok {
				return false
			}
			continue
		}
		b.WriteString(v[i:j])
		i = j
	}
	return true
}

// substituteVar writes the substitution of the var() reference whose
// arguments start at v[i] to b, returning the index just past it; ok is
// false if the substitution fails.
func substituteVar(b *strings.Builder, v string, i int, lookup func(string) (string, bool), depth int) (next int, ok bool) {
	end, closed := blockEnd(v, i, tkCloseParen)
	argsEnd := end
	if closed {
		argsEnd--
	}
	name, fallback, hasFallback := varArgs(v[i:argsEnd])
	if name == "" {
		return end, false
	}
	val, ok := lookup(name)
	start := b.Len()
	switch {
	case ok:
		writeSep(b, val, start)
		b.WriteString(val)
	case hasFallback:
		if !substituteFallback(b, strings.TrimSpace(fallback), lookup, depth) {
			return end, false
		}
	default:
		return end, false
	}
	if b.Len() > maxVarLength {
		return end, false
	}
	// Keep the substituted tokens from fusing with what follows.
	if b.Len() > start && fusesWithNext(b, v, end) {
		b.WriteByte(' ')
	}
	return end, true
}

// varArgs parses the arguments of var(): a custom property name, then
// optionally a comma and a fallback. name is "" if they are invalid.
func varArgs(args string) (name, fallback string, hasFallback bool) {
	t, j := nextNonSpace(args, 0)
	if t.kind != tkIdent || !IsCustomProp(t.value) {
		return "", "", false
	}
	name = t.value
	switch t, j = nextNonSpace(args, j); t.kind {
	case tkEOF:
		return name, "", false
	case tkComma:
		return name, args[j:], true
	default:
		return "", "", false
	}
}

// nextNonSpace returns the first token at or after s[i] that is not white
// space, and the index just past it.
func nextNonSpace(s string, i int) (t token, next int) {
	t, next = nextToken(s, i)
	if t.kind == tkWhitespace {
		t, next = nextToken(s, next)
	}
	return t, next
}

// fusesWithNext reports whether the name byte ending b would fuse with a
// name byte at v[i].
func fusesWithNext(b *strings.Builder, v string, i int) bool {
	return i < len(v) && isNameByte(v[i]) && isNameByte(lastByte(b))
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
	if start > 0 && val != "" && isNameByte(val[0]) && isNameByte(lastByte(b)) {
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
