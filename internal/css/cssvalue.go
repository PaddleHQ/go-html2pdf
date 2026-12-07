package css

import "strings"

// Value is a declared value. Its accessors read it with the shared
// tokenizer, so that consumers do not each re-parse CSS text by hand.
type Value struct {
	s string // normalized CSS text, trimmed
}

// ValueOf returns s, CSS text that did not come through the cascade (such
// as a presentation attribute), as a Value.
func ValueOf(s string) Value { return Value{strings.TrimSpace(s)} }

// String returns v as CSS text, as var() substitution needs it.
func (v Value) String() string { return v.s }

// Idents returns the identifiers that make up v, separated by white space,
// with their case kept. ok is false if v is empty or holds anything else.
func (v Value) Idents() (idents []string, ok bool) {
	for i := 0; ; {
		t, j := nextToken(v.s, i)
		switch t.kind {
		case tkEOF:
			return idents, len(idents) > 0
		case tkWhitespace:
		case tkIdent:
			idents = append(idents, t.value)
		default:
			return nil, false
		}
		i = j
	}
}

// List splits v at sep (such as ',' or '/') outside blocks and strings,
// trimming each item. Empty items are kept.
func (v Value) List(sep byte) []Value {
	parts := splitTop(v.s, sep)
	out := make([]Value, len(parts))
	for i, p := range parts {
		out[i] = Value{p}
	}
	return out
}

// Length returns v when it is a single number, percentage or dimension:
// its number and its unit, "%" for a percentage and "" for a plain number.
func (v Value) Length() (n float64, unit string, ok bool) {
	t, whole := firstToken(v.s)
	if !whole {
		return 0, "", false
	}
	switch t.kind {
	case tkNumber:
		return t.num, "", true
	case tkPercentage:
		return t.num, "%", true
	case tkDimension:
		return t.num, t.unit, true
	default:
		return 0, "", false
	}
}

// URL returns the unescaped reference of v when it is a single url().
func (v Value) URL() (string, bool) {
	ref, rest, ok := CutURL(v.s)
	if !ok || rest != "" {
		return "", false
	}
	return ref, true
}

// FirstURL returns the unescaped reference of the first url() in v, also
// one nested in a function such as image-set().
func (v Value) FirstURL() (string, bool) {
	for i := 0; ; {
		t, j := nextToken(v.s, i)
		switch {
		case t.kind == tkEOF:
			return "", false
		case t.kind == tkURL:
			return t.value, true
		case t.kind == tkFunction && strings.EqualFold(t.value, "url"):
			if ref, _, ok := CutURL(v.s[i:]); ok {
				return ref, true
			}
		}
		i = j
	}
}

// Str returns the unescaped content of v when it is a single string.
func (v Value) Str() (string, bool) {
	t, whole := firstToken(v.s)
	if !whole || t.kind != tkString {
		return "", false
	}
	return t.value, true
}
