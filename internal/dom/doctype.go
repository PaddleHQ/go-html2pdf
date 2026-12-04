package dom

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// quirksPublicPrefixes are the starts of the public identifiers that put a
// document in quirks mode, after the HTML standard's list; a prefix here
// stands for every listed identifier that starts with it.
var quirksPublicPrefixes = []string{
	"+//silmaril//dtd html pro v0r11 19970101//",
	"-//as//dtd html 3.0 aswedit + extensions//",
	"-//advasoft ltd//dtd html 3.0 aswedit + extensions//",
	"-//ietf//dtd html",
	"-//metrius//dtd metrius presentational//",
	"-//microsoft//dtd internet explorer ",
	"-//netscape comm. corp.//dtd ",
	"-//o'reilly and associates//dtd html ",
	"-//sq//dtd html 2.0 hotmetal + extensions//",
	"-//softquad",
	"-//spyglass//dtd html 2.0 extended//",
	"-//sun microsystems corp.//dtd hotjava ",
	"-//w3c//dtd html 3",
	"-//w3c//dtd html 4.0 frameset//",
	"-//w3c//dtd html 4.0 transitional//",
	"-//w3c//dtd html experimental ",
	"-//w3c//dtd w3 html//",
	"-//w3o//dtd w3 html 3.0//",
	"-//webtechs//dtd mozilla html",
}

// doctypeQuirks reports whether a doctype puts the document in quirks mode.
// d is the doctype after "<!doctype", up to its '>'.
func doctypeQuirks(d string) bool {
	d = trimSpace(ascii.ToLower(d))
	name, rest := d, ""
	if i := strings.IndexFunc(d, ascii.IsSpaceRune); i >= 0 {
		name, rest = d[:i], d[i:]
	}
	if name != "html" {
		return true
	}
	pub, sys, hasSys, ok := doctypeIDs(rest)
	switch {
	case !ok:
		return true
	case pub == "-//w3o//dtd w3 html strict 3.0//en//", pub == "-/w3c/dtd html 4.0 transitional/en", pub == "html",
		sys == "http://www.ibm.com/data/dtd/v11/ibmxhtml1-transitional.dtd":
		return true
	case !hasSys && (strings.HasPrefix(pub, "-//w3c//dtd html 4.01 frameset//") ||
		strings.HasPrefix(pub, "-//w3c//dtd html 4.01 transitional//")):
		return true
	}
	for _, p := range quirksPublicPrefixes {
		if strings.HasPrefix(pub, p) {
			return true
		}
	}
	return false
}

// doctypeIDs returns the public and system identifiers after a doctype's
// name; ok is false where the HTML tokenizer forces quirks mode: junk after
// the name or the public identifier, or an identifier missing or cut off.
func doctypeIDs(s string) (pub, sys string, hasSys, ok bool) {
	s = trimSpace(s)
	switch {
	case s == "":
		return "", "", false, true
	case strings.HasPrefix(s, "public"):
		if pub, s, ok = quotedID(s[len("public"):]); !ok {
			return "", "", false, false
		}
		if s = trimSpace(s); s == "" {
			return pub, "", false, true
		}
		if s[0] != '"' && s[0] != '\'' {
			return "", "", false, false
		}
		sys, _, ok = quotedID(s)
		return pub, sys, true, ok
	case strings.HasPrefix(s, "system"):
		sys, _, ok = quotedID(s[len("system"):])
		return "", sys, true, ok
	}
	return "", "", false, false
}

// quotedID reads the quoted identifier at the start of s, after white
// space, returning it and the rest of s; ok is false if there is none or
// it is not terminated.
func quotedID(s string) (id, rest string, ok bool) {
	s = trimSpace(s)
	if s == "" || s[0] != '"' && s[0] != '\'' {
		return "", s, false
	}
	end := strings.IndexByte(s[1:], s[0])
	if end < 0 {
		return "", "", false
	}
	return s[1 : 1+end], s[2+end:], true
}

// trimSpace removes leading ASCII white space.
func trimSpace(s string) string { return strings.TrimLeftFunc(s, ascii.IsSpaceRune) }
