package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	html2pdf "github.com/PaddleHQ/go-html2pdf"
	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// The kinds of object of a command line.
const (
	kindPage  = "page"
	kindCover = "cover"
	kindTOC   = "toc"
)

// errUnterminatedQuote is the error of a line of --read-args-from-stdin that
// opens a quote it never closes.
var errUnterminatedQuote = errors.New("unterminated quote")

// object is one page, cover or toc object of the command line.
type object struct {
	kind  string // kindPage, kindCover or kindTOC
	input string // URL, file name or "-" for stdin; empty for toc
	page  []html2pdf.PageOption
	toc   []html2pdf.TOCOption
}

// job is a parsed command line.
type job struct {
	global   []html2pdf.GlobalOption
	defaults []html2pdf.PageOption // page options before the first object
	objects  []*object
	output   string // file name or "-" for stdout
	fonts    []string

	// cacheSize is the maximum size of the resource cache shared by the
	// conversions of a run (--cache-size), 0 for none.
	cacheSize int64

	// action is set by flags that do something other than convert: help,
	// version, license, readme, manpage, htmldoc, dump-toc-xsl, stdin-args.
	action string

	logLevel slog.Level // the least severe message printed (--log-level, --quiet)
	warnings []string
}

func (j *job) warnf(format string, args ...any) {
	j.warnings = append(j.warnings, fmt.Sprintf(format, args...))
}

// usageError is a mistake in the command line.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{fmt.Sprintf(format, args...)}
}

const msgNoInput = "you need to specify at least one input file and exactly one output file (use - for stdin or stdout)"

// parseArgs parses a wkhtmltopdf command line (without the program name):
//
//	[GLOBAL OPTION]... [OBJECT]... <output file>
//
// where an object is "[page] <input> [PAGE OPTION]...", "cover <input>
// [PAGE OPTION]..." or "toc [TOC OPTION]...". Page options given
// before the first object are the defaults of every object; TOC options
// apply only to the toc they follow. The last argument is always the output
// file, so a file named "toc" can be the output, and an input named "toc"
// is written "./toc" or "page toc".
func parseArgs(args []string) (*job, error) {
	p := &parser{j: &job{logLevel: slog.LevelInfo}, args: args, last: len(args) - 1}
	for i := 0; i < len(args); i++ {
		var skip int
		var stop bool
		var err error
		if a := args[i]; len(a) > 1 && a[0] == '-' {
			skip, stop, err = p.option(i)
		} else {
			skip, stop, err = p.operand(i)
		}
		if err != nil {
			return nil, err
		}
		if stop {
			break
		}
		i += skip
	}
	return p.finish()
}

// parser is the state of parseArgs.
type parser struct {
	j        *job
	args     []string
	last     int     // index of the last argument, the output file
	cur      *object // nil in the global section
	trailing string  // an option in the position of the output file
}

// option handles the flag at args[i]. It returns how many arguments of the
// flag to skip, and whether parsing is over. A word of several short flags,
// such as -ql, is read as wkhtmltopdf does: each flag in turn, taking its
// arguments from the words that follow.
func (p *parser) option(i int) (skip int, stop bool, err error) {
	a := p.args[i]
	if _, ok := index[a]; ok || len(a) < 3 || a[1] == '-' {
		return p.flag(a, i, 0)
	}
	for _, c := range a[1:] {
		if _, ok := index["-"+string(c)]; !ok {
			return 0, false, usagef("unknown option -%c in %s", c, a)
		}
		n, stop, err := p.flag("-"+string(c), i, skip)
		if err != nil || stop {
			return 0, stop, err
		}
		skip += n
	}
	return skip, false, nil
}

// flag handles the flag a, written at args[i], whose arguments start after
// the first used words following it.
func (p *parser) flag(a string, i, used int) (skip int, stop bool, err error) {
	f, ok := index[a]
	if !ok {
		return 0, false, usagef("unknown option %s", a)
	}
	s := f.spec
	first := i + 1 + used // the flag's first argument
	if first+s.arity-1 > p.last {
		return 0, false, usagef("not enough arguments for %s (it takes %d: %s)", a, s.arity, f.arg)
	}
	if first+s.arity-1 == p.last && s.scope != scopeAny {
		if s.arity > 0 {
			return 0, false, usagef("not enough arguments for %s before the output file (it takes %d: %s)", a, s.arity, f.arg)
		}
		p.trailing = a
		return 0, true, nil
	}
	if err := s.apply(p.j, p.cur, a, p.args[first:first+s.arity]); err != nil {
		return 0, false, err
	}
	return s.arity, false, nil
}

// operand handles the output file, input or object keyword at args[i]. It
// returns how many arguments of the operand to skip, and whether parsing is
// over.
func (p *parser) operand(i int) (skip int, stop bool, err error) {
	a := p.args[i]
	if i == p.last {
		p.j.output = a
		return 0, true, nil
	}
	switch a {
	case kindTOC:
		p.add(&object{kind: kindTOC})
	case kindPage, kindCover:
		if i+1 >= p.last {
			return 0, false, usagef("%q needs an input file or URL before the output file", a)
		}
		p.add(&object{kind: a, input: p.args[i+1]})
		return 1, false, nil
	default:
		p.add(&object{kind: kindPage, input: a})
	}
	return 0, false, nil
}

// add starts a new object.
func (p *parser) add(o *object) {
	p.cur = o
	p.j.objects = append(p.j.objects, o)
}

// finish checks what the command line must contain once it is parsed.
func (p *parser) finish() (*job, error) {
	j := p.j
	if j.action != "" {
		return j, nil
	}
	if p.trailing != "" {
		return nil, usagef("%s ends the command line, where the output file must be: options must come before it", p.trailing)
	}
	if j.output == "" || len(j.objects) == 0 {
		return nil, usagef("%s", msgNoInput)
	}
	return j, nil
}

// apply runs a flag, with cur the object being described, or nil.
func (s flagSpec) apply(j *job, cur *object, name string, v []string) error {
	if s.scope == scopeGlobal && cur != nil {
		return usagef("%s is a global option and must come before the first input file", name)
	}
	if err := s.applyG(j, name, v); err != nil {
		return err
	}
	if err := s.applyP(j, cur, name, v); err != nil {
		return err
	}
	if err := s.applyT(cur, name, v); err != nil {
		return err
	}
	if s.fn != nil {
		if err := s.fn(j, name, v); err != nil {
			return invalidArgument(name, err)
		}
	}
	return nil
}

// invalidArgument is the usage error of a flag whose argument was refused.
func invalidArgument(name string, err error) error {
	return usagef("invalid argument for %s: %v", name, err)
}

// applyG adds the global option of the flag, if it is one.
func (s flagSpec) applyG(j *job, name string, v []string) error {
	if s.g == nil {
		return nil
	}
	o, err := s.g(v)
	if err != nil {
		return invalidArgument(name, err)
	}
	j.global = append(j.global, o)
	return nil
}

// applyP adds the page option of the flag, if it is one, to cur or to the
// defaults.
func (s flagSpec) applyP(j *job, cur *object, name string, v []string) error {
	if s.p == nil {
		return nil
	}
	o, err := s.p(v)
	if err != nil {
		return invalidArgument(name, err)
	}
	if cur == nil {
		j.defaults = append(j.defaults, o)
	} else {
		cur.page = append(cur.page, o)
	}
	return nil
}

// applyT adds the TOC option of the flag, if it is one, to cur.
func (s flagSpec) applyT(cur *object, name string, v []string) error {
	if s.t == nil {
		return nil
	}
	o, err := s.t(v)
	if err != nil {
		return invalidArgument(name, err)
	}
	if cur == nil || cur.kind != kindTOC {
		return usagef("%s is a table-of-contents option and must come after toc", name)
	}
	cur.toc = append(cur.toc, o)
	return nil
}

// splitLine splits a line into arguments the way a shell does: words are
// separated by white space, single quotes keep everything literally, double
// quotes allow backslash escapes of \ and ", and a backslash outside quotes
// escapes the next character.
func splitLine(line string) ([]string, error) {
	var sp lineSplitter
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		switch sp.quote {
		case '\'':
			sp.single(rs[i])
		case '"':
			i = sp.double(rs, i)
		default:
			i = sp.unquoted(rs, i)
		}
	}
	if sp.quote != 0 {
		return nil, errUnterminatedQuote
	}
	if sp.inWord {
		sp.args = append(sp.args, sp.cur.String())
	}
	return sp.args, nil
}

// lineSplitter is the state of splitLine.
type lineSplitter struct {
	args   []string
	cur    strings.Builder
	inWord bool
	quote  rune // the open quote, or 0
}

// single handles a rune inside single quotes.
func (sp *lineSplitter) single(r rune) {
	if r == '\'' {
		sp.quote = 0
	} else {
		sp.cur.WriteRune(r)
	}
}

// double handles the rune rs[i] inside double quotes and returns the index
// of the last rune it used.
func (sp *lineSplitter) double(rs []rune, i int) int {
	r := rs[i]
	switch {
	case r == '"':
		sp.quote = 0
	case r == '\\' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\'):
		i++
		sp.cur.WriteRune(rs[i])
	default:
		sp.cur.WriteRune(r)
	}
	return i
}

// unquoted handles the rune rs[i] outside quotes and returns the index of
// the last rune it used.
func (sp *lineSplitter) unquoted(rs []rune, i int) int {
	r := rs[i]
	switch {
	case r == '\'' || r == '"':
		sp.quote, sp.inWord = r, true
	case r == '\\' && i+1 < len(rs):
		i++
		sp.cur.WriteRune(rs[i])
		sp.inWord = true
	case ascii.IsSpaceRune(r):
		if sp.inWord {
			sp.args = append(sp.args, sp.cur.String())
			sp.cur.Reset()
			sp.inWord = false
		}
	default:
		sp.cur.WriteRune(r)
		sp.inWord = true
	}
	return i
}
