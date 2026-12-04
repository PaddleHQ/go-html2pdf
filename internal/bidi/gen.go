//go:build ignore

// Command gen emits tables.go from the Unicode Character Database. go generate
// runs it:
//
//	go run gen.go [-ucd dir] [-o tables.go]
//
// Without -ucd it downloads DerivedBidiClass.txt, BidiMirroring.txt,
// BidiBrackets.txt, DerivedJoiningType.txt and UnicodeData.txt from ucdURL; with -ucd it reads
// them from dir. Bump the testdata/ conformance file together with the version.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	maxRune = 0x10FFFF
	ucdURL  = "https://www.unicode.org/Public/18.0.0/ucd/"
)

// ucdPaths maps each input file to its path under ucdURL.
var ucdPaths = map[string]string{
	"DerivedBidiClass.txt":   "extracted/DerivedBidiClass.txt",
	"BidiMirroring.txt":      "BidiMirroring.txt",
	"BidiBrackets.txt":       "BidiBrackets.txt",
	"DerivedJoiningType.txt": "extracted/DerivedJoiningType.txt",
	"UnicodeData.txt":        "UnicodeData.txt",
}

var ucdDir = flag.String("ucd", "", "directory holding the UCD files (default: download them)")

var classNames = map[string]string{
	"L": "L", "R": "R", "AL": "AL", "EN": "EN", "ES": "ES", "ET": "ET",
	"AN": "AN", "CS": "CS", "NSM": "NSM", "BN": "BN", "B": "B", "S": "S",
	"WS": "WS", "ON": "ON", "LRE": "LRE", "LRO": "LRO", "RLE": "RLE",
	"RLO": "RLO", "PDF": "PDF", "LRI": "LRI", "RLI": "RLI", "FSI": "FSI",
	"PDI": "PDI",

	"Left_To_Right": "L", "Right_To_Left": "R", "Arabic_Letter": "AL",
	"European_Terminator": "ET", "Boundary_Neutral": "BN",
	"Other_Neutral": "ON",
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func parseRange(s string) (lo, hi int) {
	s = strings.TrimSpace(s)
	a, b, ok := strings.Cut(s, "..")
	l, err := strconv.ParseUint(a, 16, 32)
	if err != nil {
		die("bad code point %q", s)
	}
	h := l
	if ok {
		if h, err = strconv.ParseUint(b, 16, 32); err != nil {
			die("bad code point %q", s)
		}
	}
	if l > h || h > maxRune {
		die("bad range %q", s)
	}
	return int(l), int(h)
}

// lines calls fn with the ';'-separated fields of every data line, and
// missing with the fields of every "# @missing:" line.
func lines(name string, fn, missing func(f []string)) (version string) {
	file := open(name)
	defer file.Close()
	sc := bufio.NewScanner(file)
	first := true
	for sc.Scan() {
		line := sc.Text()
		if first {
			first = false
			// "# DerivedBidiClass-18.0.0.txt"
			if i := strings.LastIndexByte(line, '-'); i >= 0 {
				version = strings.TrimSuffix(line[i+1:], ".txt")
			}
		}
		if rest, ok := strings.CutPrefix(line, "# @missing:"); ok && missing != nil {
			missing(split(rest))
			continue
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		fn(split(line))
	}
	if err := sc.Err(); err != nil {
		die("%v", err)
	}
	return version
}

// open returns the UCD file name, from -ucd or from ucdURL.
func open(name string) io.ReadCloser {
	if *ucdDir != "" {
		f, err := os.Open(filepath.Join(*ucdDir, name))
		if err != nil {
			die("%v", err)
		}
		return f
	}
	url := ucdURL + ucdPaths[name]
	resp, err := http.Get(url)
	if err != nil {
		die("%v", err)
	}
	if resp.StatusCode != http.StatusOK {
		die("GET %s: %s", url, resp.Status)
	}
	return resp.Body
}

// formTags orders the presentation forms as shape.go indexes them.
var formTags = map[string]int{"<isolated>": 0, "<final>": 1, "<initial>": 2, "<medial>": 3}

// presentationForms returns, from the compatibility decompositions in
// UnicodeData.txt, the isolated, final, initial and medial forms of every
// Arabic letter that decomposes to one letter, and the range they span.
func presentationForms() (forms map[int][4]int, first, last int) {
	forms = make(map[int][4]int)
	first, last = maxRune, 0
	lines("UnicodeData.txt", func(f []string) {
		tag, base, ok := strings.Cut(f[5], " ")
		form, isForm := formTags[tag]
		if !ok || !isForm || strings.Contains(base, " ") {
			return
		}
		r, _ := parseRange(f[0])
		letter, _ := parseRange(base)
		if letter < 0x0600 || letter > 0x06FF {
			die("U+%04X: presentation form of non-Arabic U+%04X", r, letter)
		}
		e := forms[letter]
		if e[form] != 0 {
			die("U+%04X: two %s forms", letter, tag)
		}
		e[form] = r
		forms[letter] = e
		first, last = min(first, letter), max(last, letter)
	}, nil)
	return forms, first, last
}

func split(s string) []string {
	f := strings.Split(s, ";")
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	return f
}

type span struct {
	lo, hi int
	v      string
}

func merge(vals []string, skip string, from int) []span {
	var out []span
	for r := from; r <= maxRune; r++ {
		v := vals[r]
		if v == skip {
			continue
		}
		if n := len(out); n > 0 && out[n-1].hi == r-1 && out[n-1].v == v {
			out[n-1].hi = r
			continue
		}
		out = append(out, span{r, r, v})
	}
	return out
}

func main() {
	outPath := flag.String("o", "tables.go", "output file")
	flag.Parse()

	classes := make([]string, maxRune+1)
	set := func(f []string) {
		if len(f) != 2 {
			die("bad bidi class line %q", f)
		}
		c, ok := classNames[f[1]]
		if !ok {
			die("unknown bidi class %q", f[1])
		}
		lo, hi := parseRange(f[0])
		for r := lo; r <= hi; r++ {
			classes[r] = c
		}
	}
	// @missing lines precede the data and later ones take precedence, so a
	// single in-order pass is enough.
	version := lines("DerivedBidiClass.txt", set, set)
	for r, c := range classes {
		if c == "" {
			die("no bidi class for U+%04X", r)
		}
	}

	type pair struct{ a, b int }
	var mirrors []pair
	lines("BidiMirroring.txt", func(f []string) {
		a, _ := parseRange(f[0])
		b, _ := parseRange(f[1])
		mirrors = append(mirrors, pair{a, b})
	}, nil)
	sort.Slice(mirrors, func(i, j int) bool { return mirrors[i].a < mirrors[j].a })

	type bracket struct {
		r, pair int
		open    bool
	}
	var brackets []bracket
	lines("BidiBrackets.txt", func(f []string) {
		a, _ := parseRange(f[0])
		b, _ := parseRange(f[1])
		switch f[2] {
		case "o", "c":
			brackets = append(brackets, bracket{a, b, f[2] == "o"})
		case "n":
		default:
			die("bad bracket type %q", f[2])
		}
	}, nil)
	sort.Slice(brackets, func(i, j int) bool { return brackets[i].r < brackets[j].r })

	joins := make([]string, maxRune+1)
	lines("DerivedJoiningType.txt", func(f []string) {
		lo, hi := parseRange(f[0])
		switch f[1] {
		case "R", "L", "D", "C", "T":
		default:
			die("bad joining type %q", f[1])
		}
		for r := lo; r <= hi; r++ {
			joins[r] = f[1]
		}
	}, nil)

	forms, first, last := presentationForms()

	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by gen.go from the Unicode Character Database %s; DO NOT EDIT.\n", version)
	fmt.Fprintf(&b, "// Sources: DerivedBidiClass.txt, BidiMirroring.txt, BidiBrackets.txt, DerivedJoiningType.txt, UnicodeData.txt.\n\n")
	fmt.Fprintf(&b, "package bidi\n\n")
	fmt.Fprintf(&b, "// unicodeVersion is the version of the Unicode data the tables were built from.\n")
	fmt.Fprintf(&b, "const unicodeVersion = %q\n\n", version)

	fmt.Fprintf(&b, "// latin1Class holds the bidi class of U+0000..U+00FF.\n")
	fmt.Fprintf(&b, "var latin1Class = [256]class{\n")
	for r := 0; r < 256; r++ {
		fmt.Fprintf(&b, "cl%s,", classes[r])
		if r%16 == 15 {
			fmt.Fprintf(&b, "\n")
		}
	}
	fmt.Fprintf(&b, "}\n\n")

	fmt.Fprintf(&b, "// classRanges holds, sorted, every range from U+0100 up whose bidi class is\n// not L (unassigned code points included, with their default class).\n")
	fmt.Fprintf(&b, "var classRanges = [...]classRange{\n")
	for i, s := range merge(classes, "L", 0x100) {
		fmt.Fprintf(&b, "{%#04x, %#04x, cl%s},", s.lo, s.hi, s.v)
		if i%4 == 3 {
			fmt.Fprintf(&b, "\n")
		}
	}
	fmt.Fprintf(&b, "\n}\n\n")

	fmt.Fprintf(&b, "// mirrorPairs maps, sorted by the first element, each character with the\n// Bidi_Mirrored property that has a mirror image to that image.\n")
	fmt.Fprintf(&b, "var mirrorPairs = [...][2]rune{\n")
	for i, m := range mirrors {
		fmt.Fprintf(&b, "{%#04x, %#04x},", m.a, m.b)
		if i%6 == 5 {
			fmt.Fprintf(&b, "\n")
		}
	}
	fmt.Fprintf(&b, "\n}\n\n")

	fmt.Fprintf(&b, "// bracketPairs lists, sorted, the characters with Bidi_Paired_Bracket_Type\n// Open or Close.\n")
	fmt.Fprintf(&b, "var bracketPairs = [...]bracket{\n")
	for i, br := range brackets {
		fmt.Fprintf(&b, "{%#04x, %#04x, %v},", br.r, br.pair, br.open)
		if i%4 == 3 {
			fmt.Fprintf(&b, "\n")
		}
	}
	fmt.Fprintf(&b, "\n}\n\n")

	fmt.Fprintf(&b, "// joinRanges holds, sorted, every range whose joining type is not U.\n")
	fmt.Fprintf(&b, "var joinRanges = [...]joinRange{\n")
	for i, s := range merge(joins, "", 0) {
		fmt.Fprintf(&b, "{%#04x, %#04x, j%s},", s.lo, s.hi, s.v)
		if i%4 == 3 {
			fmt.Fprintf(&b, "\n")
		}
	}
	fmt.Fprintf(&b, "\n}\n\n")

	fmt.Fprintf(&b, "// formsFirst and formsLast bound the letters with presentation forms.\n")
	fmt.Fprintf(&b, "const (\nformsFirst = %#04x\nformsLast = %#04x\n)\n\n", first, last)
	fmt.Fprintf(&b, "// forms maps the letters formsFirst..formsLast to their isolated, final,\n// initial and medial presentation forms; zero where Unicode encodes none.\n")
	fmt.Fprintf(&b, "var forms = [formsLast - formsFirst + 1][4]rune{\n")
	for r := first; r <= last; r++ {
		f, ok := forms[r]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "%#04x - formsFirst: {", r)
		n := len(f)
		for n > 0 && f[n-1] == 0 {
			n--
		}
		for i, v := range f[:n] {
			if i > 0 {
				fmt.Fprintf(&b, ", ")
			}
			fmt.Fprintf(&b, "%#04x", v)
		}
		fmt.Fprintf(&b, "},\n")
	}
	fmt.Fprintf(&b, "}\n")

	src, err := format.Source(b.Bytes())
	if err != nil {
		die("gofmt: %v", err)
	}
	if err := os.WriteFile(*outPath, src, 0o644); err != nil {
		die("%v", err)
	}
}
