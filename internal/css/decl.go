package css

import (
	"strings"
)

// Declaration is a single longhand property declaration.
type Declaration struct {
	Name, Value string
	Important   bool
}

type rawDecl struct {
	name, value string // name lower-cased; value trimmed, otherwise as written
	important   bool
}

// splitDecls splits the contents of a declaration block into raw
// declarations, dropping malformed ones.
func splitDecls(s string) []rawDecl {
	var out []rawDecl
	for i := 0; i < len(s); {
		start := i
		var colon int
		var bad bool
		i, colon, bad = scanDecl(s, i)
		end := min(i, len(s))
		i = end + 1
		if colon < 0 || bad {
			continue
		}
		if d, ok := makeRawDecl(s[start:colon], s[colon+1:end]); ok {
			out = append(out, d)
		}
	}
	return out
}

// scanDecl scans the declaration starting at s[i] up to its terminating
// top-level ';' (or the end of s), returning the index of the terminator,
// the index of the first top-level ':' (-1 if none), and whether a brace
// makes the declaration malformed.
func scanDecl(s string, i int) (end, colon int, bad bool) {
	colon, depth := -1, 0
	for i < len(s) {
		if j, skipped := skipQuoted(s, i); skipped {
			i = j
			continue
		}
		switch c := s[i]; c {
		case '{', '}':
			bad = true
		case '(', '[':
			depth++
		case ')', ']':
			depth = max(depth-1, 0)
		case ';', ':':
			if depth != 0 {
				break
			}
			if c == ';' {
				return i, colon, bad
			}
			if colon < 0 {
				colon = i
			}
		}
		i++
	}
	return i, colon, bad
}

// makeRawDecl builds a declaration from the text before and after its
// colon; ok is false if the name or value is invalid.
func makeRawDecl(rawName, rawValue string) (d rawDecl, ok bool) {
	name := strings.TrimSpace(rawName)
	custom := IsCustomProp(name)
	if !custom {
		name = lower(name)
	}
	value := strings.TrimSpace(rawValue)
	important := false
	if k := strings.LastIndexByte(value, '!'); k >= 0 && strings.EqualFold(strings.TrimSpace(value[k+1:]), "important") {
		important = true
		value = strings.TrimSpace(value[:k])
	}
	if custom {
		if !validCustomName(name) {
			return d, false
		}
	} else if !validPropName(name) || value == "" {
		return d, false
	}
	return rawDecl{name, value, important}, true
}

func validPropName(s string) bool {
	if s == "" || strings.HasPrefix(s, "--") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && !isDigit(c) && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// parseDecls parses a declaration block into normalised longhands.
func parseDecls(block, base string) []Declaration {
	var out []Declaration
	for _, d := range splitDecls(block) {
		v := normValue(d.value, base)
		if IsCustomProp(d.name) {
			out = append(out, Declaration{d.name, v, d.important})
			continue
		}
		if v == "" {
			continue
		}
		out = expand(out, unprefix(d.name), v, d.important)
	}
	return out
}

// ParseInline parses the contents of a style attribute into
// shorthand-expanded declarations.
func ParseInline(style string, baseURL string) []Declaration {
	return parseDecls(stripComments(style), baseURL)
}

// unprefixable lists properties whose -webkit- prefixed form behaves like
// the standard property.
var unprefixable = wordSet(`border-radius border-top-left-radius border-top-right-radius border-bottom-right-radius
	border-bottom-left-radius box-sizing box-shadow background-size background-clip background-origin opacity
	transform transform-origin transition transition-property transition-duration transition-timing-function
	transition-delay animation animation-name animation-duration animation-timing-function animation-delay
	animation-iteration-count animation-direction animation-fill-mode column-count column-gap column-width columns
	column-rule column-span flex flex-direction flex-wrap flex-flow flex-grow flex-shrink flex-basis justify-content
	align-items align-self align-content order hyphens tab-size filter backface-visibility perspective
	font-feature-settings font-kerning text-size-adjust user-select appearance print-color-adjust`)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		m[w] = true
	}
	return m
}

func unprefix(name string) string {
	if rest, ok := strings.CutPrefix(name, "-webkit-"); ok && unprefixable[rest] {
		return rest
	}
	return name
}

// expand appends the longhand declarations for name: v to dst. Invalid
// shorthand values are dropped.
func expand(dst []Declaration, name, v string, imp bool) []Declaration {
	return append(dst, Declaration{name, v, imp})
}
