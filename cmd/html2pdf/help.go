package main

import (
	"strings"
)

const synopsis = `Usage:
  html2pdf [GLOBAL OPTION]... [OBJECT]... <output file>

html2pdf converts HTML pages into one PDF document and accepts the command
line of wkhtmltopdf 0.12.6.

Document objects:
  (page)? <input url/file name> [PAGE OPTION]...
  cover <input url/file name> [PAGE OPTION]...
  toc [TOC OPTION]...

  Page options given before the first object apply to every object. The last
  argument is always the output file. Use - as an input to read HTML from
  stdin and - as the output file to write the PDF to stdout.

Examples:
  html2pdf page.html out.pdf
  html2pdf -s Letter -T 20mm cover cover.html toc a.html b.html out.pdf
  echo '<h1>Hi</h1>' | html2pdf - - > out.pdf

Exit status: 0 on success, 1 if the conversion fails, 2 for a command line
error.
`

// helpText lists every flag of the table, section by section.
func helpText() string {
	var b strings.Builder
	b.WriteString(synopsis)
	for _, s := range sections {
		b.WriteString("\n" + s.title + ":\n")
		for _, f := range s.flags {
			left := "    "
			if f.short != "" {
				left = f.short + ", "
			}
			left += f.long
			if f.arg != "" {
				left += " " + f.arg
			}
			b.WriteString("  " + left)
			if pad := 44 - len(left); pad > 0 {
				b.WriteString(strings.Repeat(" ", pad))
			} else {
				b.WriteString("\n  " + strings.Repeat(" ", 44))
			}
			b.WriteString(" " + f.help + "\n")
		}
	}
	return b.String()
}
