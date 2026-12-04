package css

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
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
// the index of the first top-level ':' (-1 if none), and whether a
// top-level brace makes the declaration malformed. Blocks are skipped whole.
func scanDecl(s string, i int) (end, colon int, bad bool) {
	colon = -1
	for {
		t, j := nextToken(s, i)
		switch t.kind {
		case tkEOF:
			return len(s), colon, bad
		case tkSemicolon:
			return j - 1, colon, bad
		case tkColon:
			if colon < 0 {
				colon = j - 1 // i may still be before a comment
			}
		case tkOpenCurly, tkCloseCurly:
			bad = true
		default:
		}
		if c := closerOf(t.kind); c != tkEOF {
			j = skipBlock(s, j, c)
		}
		i = j
	}
}

// IsCustomProp reports whether name is a custom property name (--*).
func IsCustomProp(name string) bool { return len(name) > 2 && name[0] == '-' && name[1] == '-' }

// makeRawDecl builds a declaration from the text before and after its
// colon; ok is false if the name or value is invalid.
func makeRawDecl(rawName, rawValue string) (d rawDecl, ok bool) {
	name, ok := declName(rawName)
	if !ok {
		return d, false
	}
	custom := IsCustomProp(name)
	if !custom {
		name = ascii.ToLower(name)
	}
	value, important := splitImportant(strings.TrimSpace(stripComments(rawValue)))
	if !custom && (value == "" || strings.HasPrefix(name, "--")) {
		return d, false
	}
	return rawDecl{name, value, important}, true
}

// declName returns the property name in the text before a declaration's
// colon, which must be a single identifier.
func declName(s string) (string, bool) {
	name := ""
	for i := 0; ; {
		t, j := nextToken(s, i)
		switch {
		case t.kind == tkEOF:
			return name, name != ""
		case t.kind == tkWhitespace:
		case t.kind == tkIdent && name == "":
			name = t.value
		default:
			return "", false
		}
		i = j
	}
}

// splitImportant removes a trailing top-level "!important" from a
// declaration value.
func splitImportant(v string) (value string, important bool) {
	var prev, last token
	prevAt, lastAt := -1, -1
	for i := 0; ; {
		t, j := nextToken(v, i)
		if t.kind == tkEOF {
			break
		}
		if t.kind != tkWhitespace {
			prev, prevAt, last, lastAt = last, lastAt, t, j-len(t.raw)
			if c := closerOf(t.kind); c != tkEOF {
				j = skipBlock(v, j, c)
			}
		}
		i = j
	}
	if prevAt >= 0 && prev.kind == tkDelim && prev.value == "!" && last.kind == tkIdent && strings.EqualFold(last.value, "important") {
		return strings.TrimSpace(v[:prevAt]), true
	}
	return v, false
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
	return parseDecls(style, baseURL)
}

// unprefixable lists properties whose -webkit- prefixed form behaves like
// the standard property.
var unprefixable = ascii.Words(`border-radius border-top-left-radius border-top-right-radius border-bottom-right-radius
	border-bottom-left-radius box-sizing box-shadow background-size background-clip background-origin opacity
	transform transform-origin transition transition-property transition-duration transition-timing-function
	transition-delay animation animation-name animation-duration animation-timing-function animation-delay
	animation-iteration-count animation-direction animation-fill-mode column-count column-gap column-width columns
	column-rule column-span flex flex-direction flex-wrap flex-flow flex-grow flex-shrink flex-basis justify-content
	align-items align-self align-content order hyphens tab-size filter backface-visibility perspective
	font-feature-settings font-kerning text-size-adjust user-select appearance print-color-adjust`)

func unprefix(name string) string {
	if rest, ok := strings.CutPrefix(name, "-webkit-"); ok && unprefixable.Has(rest) {
		return rest
	}
	return name
}

// expand appends the longhand declarations for name: v to dst. Invalid
// shorthand values are dropped.
func expand(dst []Declaration, name, v string, imp bool) []Declaration {
	return append(dst, Declaration{name, v, imp})
}
