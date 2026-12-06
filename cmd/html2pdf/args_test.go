package main

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wkhtmltopdf 0.12.6 flags and their arities, taken from
// "wkhtmltopdf --extended-help". Every one must be known to the parser.
var wkhtmltopdfFlags = []struct {
	name  string
	arity int
}{
	{"--allow", 1}, {"--background", 0}, {"--bypass-proxy-for", 1}, {"--cache-dir", 1}, {"--checkbox-checked-svg", 1}, {"--checkbox-svg", 1}, {"--collate", 0}, {"--cookie", 2}, {"--cookie-jar", 1}, {"--copies", 1}, {"--custom-header", 2}, {"--custom-header-propagation", 0}, {"--debug-javascript", 0}, {"--default-header", 0}, {"--disable-dotted-lines", 0}, {"--disable-external-links", 0}, {"--disable-forms", 0}, {"--disable-internal-links", 0}, {"--disable-javascript", 0}, {"--disable-local-file-access", 0}, {"--disable-plugins", 0}, {"--disable-smart-shrinking", 0}, {"--disable-toc-back-links", 0}, {"--disable-toc-links", 0}, {"--dpi", 1}, {"--dump-default-toc-xsl", 0}, {"--dump-outline", 1}, {"--enable-external-links", 0}, {"--enable-forms", 0}, {"--enable-internal-links", 0}, {"--enable-javascript", 0}, {"--enable-local-file-access", 0}, {"--enable-plugins", 0}, {"--enable-smart-shrinking", 0}, {"--enable-toc-back-links", 0}, {"--encoding", 1}, {"--exclude-from-outline", 0}, {"--extended-help", 0}, {"--footer-center", 1}, {"--footer-font-name", 1}, {"--footer-font-size", 1}, {"--footer-html", 1}, {"--footer-left", 1}, {"--footer-line", 0}, {"--footer-right", 1}, {"--footer-spacing", 1}, {"--grayscale", 0}, {"--header-center", 1}, {"--header-font-name", 1}, {"--header-font-size", 1}, {"--header-html", 1}, {"--header-left", 1}, {"--header-line", 0}, {"--header-right", 1}, {"--header-spacing", 1}, {"--help", 0}, {"--htmldoc", 0}, {"--image-dpi", 1}, {"--image-quality", 1}, {"--images", 0}, {"--include-in-outline", 0}, {"--javascript-delay", 1}, {"--keep-relative-links", 0}, {"--license", 0}, {"--load-error-handling", 1}, {"--load-media-error-handling", 1}, {"--log-level", 1}, {"--lowquality", 0}, {"--manpage", 0}, {"--margin-bottom", 1}, {"--margin-left", 1}, {"--margin-right", 1}, {"--margin-top", 1}, {"--minimum-font-size", 1}, {"--no-background", 0}, {"--no-collate", 0}, {"--no-custom-header-propagation", 0}, {"--no-debug-javascript", 0}, {"--no-footer-line", 0}, {"--no-header-line", 0}, {"--no-images", 0}, {"--no-outline", 0}, {"--no-pdf-compression", 0}, {"--no-print-media-type", 0}, {"--no-stop-slow-scripts", 0}, {"--orientation", 1}, {"--outline", 0}, {"--outline-depth", 1}, {"--page-height", 1}, {"--page-offset", 1}, {"--page-size", 1}, {"--page-width", 1}, {"--password", 1}, {"--post", 2}, {"--post-file", 2}, {"--print-media-type", 0}, {"--proxy", 1}, {"--proxy-hostname-lookup", 0}, {"--quiet", 0}, {"--radiobutton-checked-svg", 1}, {"--radiobutton-svg", 1}, {"--read-args-from-stdin", 0}, {"--readme", 0}, {"--replace", 2}, {"--resolve-relative-links", 0}, {"--run-script", 1}, {"--ssl-crt-path", 1}, {"--ssl-key-password", 1}, {"--ssl-key-path", 1}, {"--stop-slow-scripts", 0}, {"--title", 1}, {"--toc-header-text", 1}, {"--toc-level-indentation", 1}, {"--toc-text-size-shrink", 1}, {"--use-xserver", 0}, {"--user-style-sheet", 1}, {"--username", 1}, {"--version", 0}, {"--viewport-size", 1}, {"--window-status", 1}, {"--xsl-style-sheet", 1}, {"--zoom", 1},
}

var wkhtmltopdfShort = map[string]string{
	"-B": "--margin-bottom", "-d": "--dpi", "-g": "--grayscale", "-H": "--extended-help",
	"-h": "--help", "-l": "--lowquality", "-L": "--margin-left", "-n": "--disable-javascript",
	"-O": "--orientation", "-p": "--proxy", "-q": "--quiet", "-R": "--margin-right",
	"-s": "--page-size", "-T": "--margin-top", "-V": "--version",
}

// sampleArg is a valid value for any flag argument.
func sampleArgs(name string, n int) []string {
	switch name {
	case "--orientation":
		return []string{"Landscape"}
	case "--load-error-handling", "--load-media-error-handling":
		return []string{"ignore"}
	case "--log-level":
		return []string{"warn"}
	case "--permissions":
		return []string{"print,copy"}
	case "--encryption":
		return []string{"aes-128"}
	case "--pdfa":
		return []string{"2b"}
	case "--max-pages", "--max-boxes", "--max-image-pixels", "--max-total-image-pixels", "--max-total-resource-size",
		"--max-resource-size", "--cache-size", "--timeout", "--copies", "--dpi", "--image-dpi",
		"--image-quality", "--outline-depth", "--page-offset", "--minimum-font-size",
		"--javascript-delay", "--zoom", "--footer-font-size", "--header-font-size",
		"--footer-spacing", "--header-spacing", "--toc-text-size-shrink":
		return []string{"3"}
	}
	out := make([]string, n)
	for i := range out {
		out[i] = "v"
	}
	return out
}

func TestEveryWkhtmltopdfFlagIsKnown(t *testing.T) {
	for _, f := range wkhtmltopdfFlags {
		e, ok := index[f.name]
		if !assert.True(t, ok, "%s is not handled", f.name) {
			continue
		}
		assert.Equal(t, f.arity, e.spec.arity, "%s arguments", f.name)
	}
	for short, long := range wkhtmltopdfShort {
		e, ok := index[short]
		if assert.True(t, ok, "%s should be %s", short, long) {
			assert.Equal(t, long, e.long, "%s should be %s", short, long)
		}
	}
}

func TestEveryFlagParses(t *testing.T) {
	for name, f := range index {
		if f.spec.scope == scopeAny {
			continue
		}
		vals := sampleArgs(f.long, f.spec.arity)
		var prefix []string
		switch f.spec.scope {
		case scopeTOC:
			prefix = []string{"toc"}
		case scopePage:
			prefix = []string{"a.html"}
		}
		withObject := append(append(append([]string(nil), prefix...), name), vals...)
		if f.spec.scope == scopeGlobal {
			withObject = append(withObject, "a.html")
		}
		_, err := parseArgs(append(withObject, "out.pdf"))
		assert.NoError(t, err, "%s", name)
		if f.spec.scope == scopePage || f.spec.scope == scopeGlobal {
			defaults := append(append([]string{name}, vals...), "a.html", "out.pdf")
			_, err = parseArgs(defaults)
			assert.NoError(t, err, "%s before the first object", name)
		}
		if f.spec.arity > 0 {
			// The output file is never taken as an argument.
			short := append([]string{"a.html", name}, vals[:f.spec.arity-1]...)
			if f.spec.scope == scopeGlobal {
				short = append([]string{name}, vals[:f.spec.arity-1]...)
			}
			_, err = parseArgs(append(short, "out.pdf"))
			assert.Error(t, err, "%s: accepted with too few arguments", name)
		}
	}
}

func TestIgnoredFlagsWarn(t *testing.T) {
	ignored := []string{
		"--use-xserver", "--cache-dir", "--checkbox-svg", "--checkbox-checked-svg", "--radiobutton-svg",
		"--radiobutton-checked-svg", "--debug-javascript", "--no-debug-javascript", "-n",
		"--disable-javascript", "--enable-javascript", "--javascript-delay", "--run-script",
		"--stop-slow-scripts", "--no-stop-slow-scripts", "--window-status", "--enable-plugins",
		"--disable-plugins", "--proxy-hostname-lookup", "--cookie", "--cookie-jar",
	}
	for _, name := range ignored {
		f := index[name]
		if !assert.NotNil(t, f, "%s should be accepted and ignored", name) || !assert.True(t, f.spec.ignored, "%s should be accepted and ignored", name) {
			continue
		}
		args := append([]string{name}, sampleArgs(name, f.spec.arity)...)
		j, err := parseArgs(append(args, "a.html", "out.pdf"))
		if !assert.NoError(t, err, "%s", name) {
			continue
		}
		if assert.Len(t, j.warnings, 1, "%s: warnings = %q", name, j.warnings) {
			assert.Contains(t, j.warnings[0], name)
		}
		assert.Empty(t, j.global, "%s: an ignored flag changed an option", name)
		assert.Empty(t, j.defaults, "%s: an ignored flag changed an option", name)
		assert.Empty(t, j.objects[0].page, "%s: an ignored flag changed an option", name)
	}
	// And no flag outside the list is silently ignored.
	for name, f := range index {
		if f.spec.ignored {
			found := false
			for _, n := range ignored {
				found = found || n == name || index[n] == f
			}
			assert.True(t, found, "%s is ignored but not tested", name)
		}
	}
}

type objSummary struct {
	Kind, Input string
	Page, TOC   int
}

func summarize(j *job) []objSummary {
	out := make([]objSummary, 0, len(j.objects))
	for _, o := range j.objects {
		out = append(out, objSummary{o.kind, o.input, len(o.page), len(o.toc)})
	}
	return out
}

func TestParseArgsObjects(t *testing.T) {
	tests := []struct {
		name         string
		args         string
		objects      []objSummary
		output       string
		global, defs int
	}{
		{"single", "a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 0, 0},
		{"explicit page", "page a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 0, 0},
		{"two pages", "a.html b.html out.pdf", []objSummary{{"page", "a.html", 0, 0}, {"page", "b.html", 0, 0}}, "out.pdf", 0, 0},
		{
			"cover toc page", "cover c.html toc a.html out.pdf",
			[]objSummary{{"cover", "c.html", 0, 0}, {"toc", "", 0, 0}, {"page", "a.html", 0, 0}},
			"out.pdf", 0, 0,
		},
		{"toc only", "toc out.pdf", []objSummary{{"toc", "", 0, 0}}, "out.pdf", 0, 0},
		{"stdin and stdout", "- -", []objSummary{{"page", "-", 0, 0}}, "-", 0, 0},
		{"cover from stdin", "cover - a.html out.pdf", []objSummary{{"cover", "-", 0, 0}, {"page", "a.html", 0, 0}}, "out.pdf", 0, 0},
		{"global options", "-s A5 -O Landscape -q a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 2, 0},
		{"short margins", "-T 1 -B 2 -L 3 -R 4 -g -l -d 5 a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 7, 0},
		{"page defaults", "--zoom 2 --no-background a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 0, 2},
		{
			"per-object options", "--zoom 2 a.html --zoom 3 --print-media-type b.html out.pdf",
			[]objSummary{{"page", "a.html", 2, 0}, {"page", "b.html", 0, 0}},
			"out.pdf", 0, 1,
		},
		{
			"after cover", "cover c.html --no-header-line a.html out.pdf",
			[]objSummary{{"cover", "c.html", 1, 0}, {"page", "a.html", 0, 0}},
			"out.pdf", 0, 0,
		},
		{
			"toc options", "toc --toc-header-text X --disable-dotted-lines --header-left L a.html out.pdf",
			[]objSummary{{"toc", "", 1, 2}, {"page", "a.html", 0, 0}},
			"out.pdf", 0, 0,
		},
		{
			"repeatable", "--custom-header h v --post p q --post-file f g --replace r s --allow x --allow y --bypass-proxy-for h1 --bypass-proxy-for h2 a.html out.pdf",
			[]objSummary{{"page", "a.html", 0, 0}},
			"out.pdf", 0, 8,
		},
		{"input named toc via page", "page toc out.pdf", []objSummary{{"page", "toc", 0, 0}}, "out.pdf", 0, 0},
		{"input named toc via path", "./toc out.pdf", []objSummary{{"page", "./toc", 0, 0}}, "out.pdf", 0, 0},
		{"output named toc", "a.html toc", []objSummary{{"page", "a.html", 0, 0}}, "toc", 0, 0},
		{"output named page", "a.html page", []objSummary{{"page", "a.html", 0, 0}}, "page", 0, 0},
		{"output named cover", "a.html cover", []objSummary{{"page", "a.html", 0, 0}}, "cover", 0, 0},
		{"toc then output named toc", "toc toc", []objSummary{{"toc", "", 0, 0}}, "toc", 0, 0},
		{"value that looks like a keyword", "--header-left toc a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 0, 1},
		{"value that looks like a flag", "--header-left --zoom a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 0, 1},
		{"lone dash is an input", "- out.pdf", []objSummary{{"page", "-", 0, 0}}, "out.pdf", 0, 0},
		{
			"extensions", "--timeout 5s --block-private-networks --max-resource-size 1000 --base-url . --font f.ttf a.html out.pdf",
			[]objSummary{{"page", "a.html", 0, 0}},
			"out.pdf", 2, 2,
		},
		{"log level", "--log-level warn --title T a.html out.pdf", []objSummary{{"page", "a.html", 0, 0}}, "out.pdf", 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j, err := parseArgs(strings.Fields(tt.args))
			require.NoError(t, err)
			assert.Equal(t, tt.objects, summarize(j), "objects")
			assert.Equal(t, tt.output, j.output, "output")
			assert.Len(t, j.global, tt.global, "global options")
			assert.Len(t, j.defaults, tt.defs, "default page options")
		})
	}
}

func TestParseArgsErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // substring of the error
	}{
		{"no arguments", nil, "at least one input"},
		{"only output", []string{"out.pdf"}, "at least one input"},
		{"unknown long flag", []string{"--bogus", "a.html", "out.pdf"}, "unknown option --bogus"},
		{"unknown short flag", []string{"-Z", "a.html", "out.pdf"}, "unknown option -Z"},
		{"attached value", []string{"--margin-top=5mm", "a.html", "out.pdf"}, "unknown option --margin-top=5mm"},
		{"attached short value", []string{"-T5", "a.html", "out.pdf"}, "unknown option -5 in -T5"},
		{"bundled unknown flag", []string{"-qZ", "a.html", "out.pdf"}, "unknown option -Z in -qZ"},
		{"bundled flag missing its argument", []string{"-qT", "a.html"}, "not enough arguments for -T"},
		{"missing second argument before output", []string{"a.html", "--custom-header", "X-A", "out.pdf"}, "not enough arguments for --custom-header before the output file (it takes 2"},
		{"missing argument", []string{"a.html", "--zoom"}, "not enough arguments for --zoom"},
		{"missing second argument", []string{"a.html", "--cookie", "x"}, "not enough arguments for --cookie"},
		{"missing argument alone", []string{"-T"}, "not enough arguments for -T"},
		{"flag after output", []string{"a.html", "out.pdf", "-q"}, "-q ends the command line"},
		{"flag with value after output", []string{"a.html", "out.pdf", "--zoom", "2"}, "not enough arguments for --zoom before the output file"},
		{"cover without input", []string{"cover"}, "at least one input"},
		{"cover without input before output", []string{"cover", "out.pdf"}, `"cover" needs an input`},
		{"page without input", []string{"a.html", "page", "out.pdf"}, `"page" needs an input`},
		{"only a flag", []string{"-q"}, "-q ends the command line"},
		{"global option after object", []string{"a.html", "-T", "5", "out.pdf"}, "-T is a global option"},
		{"toc option before objects", []string{"--toc-header-text", "x", "a.html", "out.pdf"}, "--toc-header-text is a table-of-contents option"},
		{"toc option on page", []string{"a.html", "--disable-toc-links", "out.pdf"}, "--disable-toc-links is a table-of-contents option"},
		{"bad int", []string{"--dpi", "abc", "a.html", "out.pdf"}, "invalid argument for --dpi"},
		{"bad float", []string{"a.html", "--zoom", "x", "out.pdf"}, "invalid argument for --zoom"},
		{"bad orientation", []string{"-O", "Diagonal", "a.html", "out.pdf"}, "invalid argument for -O"},
		{"bad log level", []string{"--log-level", "loud", "a.html", "out.pdf"}, "invalid argument for --log-level"},
		{"bad handler", []string{"a.html", "--load-error-handling", "explode", "out.pdf"}, "invalid argument for --load-error-handling"},
		{"bad timeout", []string{"a.html", "--timeout", "soon", "out.pdf"}, "invalid argument for --timeout"},
		{"NaN timeout", []string{"a.html", "--timeout", "NaN", "out.pdf"}, "invalid argument for --timeout"},
		{"infinite timeout", []string{"a.html", "--timeout", "Inf", "out.pdf"}, "invalid argument for --timeout"},
		{"huge timeout", []string{"a.html", "--timeout", "1e30", "out.pdf"}, "invalid argument for --timeout"},
		{"huge negative timeout", []string{"a.html", "--timeout", "-1e30", "out.pdf"}, "invalid argument for --timeout"},
		{"bad pdfa", []string{"--pdfa", "1b", "a.html", "out.pdf"}, "invalid argument for --pdfa"},
		{"bad limit", []string{"--max-pages", "many", "a.html", "out.pdf"}, "invalid argument for --max-pages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseArgs(tt.args)
			require.Error(t, err)
			var ue *usageError
			assert.ErrorAs(t, err, &ue, "error %T is not a usage error", err)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestParseArgsActions(t *testing.T) {
	for args, action := range map[string]string{
		"--help":                 "help",
		"-h":                     "help",
		"-H":                     "help",
		"--extended-help":        "help",
		"--version":              "version",
		"-V":                     "version",
		"--license":              "license",
		"--readme":               "readme",
		"--manpage":              "manpage",
		"--htmldoc":              "htmldoc",
		"--dump-default-toc-xsl": "dump-toc-xsl",
		"--read-args-from-stdin": "stdin-args",
		"-q --version":           "version",
		"a.html --help":          "help",
	} {
		j, err := parseArgs(strings.Fields(args))
		if !assert.NoError(t, err, "%s", args) {
			continue
		}
		assert.Equal(t, action, j.action, "%s: action", args)
	}
}

func TestQuietAndLogLevel(t *testing.T) {
	for args, quiet := range map[string]bool{
		"--use-xserver a.html o":                   false,
		"-q --use-xserver a.html o":                true,
		"--use-xserver --log-level none a.html o":  true,
		"--use-xserver --log-level error a.html o": true,
		"--use-xserver --log-level warn a.html o":  false,
		"--use-xserver --log-level info a.html o":  false,
		"--log-level none --use-xserver a.html o":  true,
		"--use-xserver --log-level NONE a.html o":  true,
		"--use-xserver --quiet a.html o":           true,
	} {
		j, err := parseArgs(strings.Fields(args))
		require.NoError(t, err)
		assert.Equal(t, quiet, j.logLevel > slog.LevelWarn, "%s: warnings hidden", args)
	}
}

func TestSplitLine(t *testing.T) {
	for in, want := range map[string][]string{
		"":                nil,
		"   ":             nil,
		"a b  c":          {"a", "b", "c"},
		`"a b" c`:         {"a b", "c"},
		`'a "b"' c`:       {`a "b"`, "c"},
		`"a \"b\" \\ \n"`: {`a "b" \ n`},
		`a\ b`:            {"a b"},
		`--header-left "[page] / [toPage]" o.pdf`: {"--header-left", "[page] / [toPage]", "o.pdf"},
		`""`:                 {""},
		`a"b c"d`:            {"ab cd"},
		`"C:\dir\file.html"`: {"C:dirfile.html"},
		"a\tb\r":             {"a", "b"},
		"a\nb":               {"a"},
		`--title 'it\'s'`:    {"--title", "it's"},
		`--title "a\tb\$c"`:  {"--title", "atb$c"},
		`"open`:              {"open"},
		`'open`:              {"open"},
		`a\`:                 {"a"},
	} {
		assert.Equal(t, want, splitLine(in), "%q", in)
	}
}

func TestHelpListsEveryFlag(t *testing.T) {
	h := helpText()
	for name, f := range index {
		assert.Contains(t, h, name, "help does not mention %s", name)
		_ = f
	}
	for _, side := range []string{"bottom", "left", "right", "top"} {
		assert.Contains(t, h, "Set the page "+side+" margin (default 10mm)", "help for --margin-%s", side)
	}
	for _, want := range []string{"html2pdf Extensions", "--timeout", "--block-private-networks", "--max-resource-size", "TOC Options", "Headers And Footer Options"} {
		assert.Contains(t, h, want, "help does not contain %q", want)
	}
}

func TestRequestTimeout(t *testing.T) {
	for in, want := range map[time.Duration]time.Duration{0: -1, time.Second: time.Second, -time.Second: -time.Second} {
		assert.Equal(t, want, requestTimeout(in), "--timeout %v", in)
	}
}

// A word of several short flags is read as wkhtmltopdf reads it: each flag
// in turn, taking its arguments from the following words.
func TestBundledShortFlags(t *testing.T) {
	j, err := parseArgs([]string{"-qgT", "5mm", "a.html", "out.pdf"})
	require.NoError(t, err)
	assert.Equal(t, logOff, j.logLevel, "-q")
	assert.Len(t, j.global, 2, "-g and -T")
	j, err = parseArgs([]string{"-TB", "5mm", "6mm", "a.html", "out.pdf"})
	require.NoError(t, err)
	assert.Len(t, j.global, 2, "-T 5mm and -B 6mm")
	assert.Equal(t, "out.pdf", j.output)
	assert.Len(t, j.objects, 1)
}
