package html2pdf_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var pageObjRE = regexp.MustCompile(`/Type\s*/Page[^s]`)

// Odd and degenerate documents must convert without panicking.
func TestRobustness(t *testing.T) {
	inputs := []string{
		"", " ", "<", "<html>", "plain text only", "<table>", "<table><tr><td rowspan=5 colspan=9>x", "<td>stray cell</td>",
		"<ul><li><ol><li><ul><li>deep", "<img>", "<img src='missing.png' alt='alt text'>", "<br><br><br>",
		"<div style='float:left'><div style='float:right'><table><tr><td><div style='float:left'>x",
		"<p style='width:0'>averyveryverylongwordthatcannotfit and more</p>",
		"<div style='width:-5px;height:-9px;margin:-50px;padding:-3px'>neg</div>",
		"<span style='display:table-cell'>cell</span><span style='display:table-row'>row</span>",
		"<div style='position:absolute;left:0;right:0;top:0;bottom:0'>abs</div>",
		"<div style='display:inline-block;width:100%'><div style='display:inline-block;width:200%'>x</div></div>",
		"<p style='font-size:0'>zero</p><p style='font-size:5000px'>huge</p><p style='line-height:0'>lh</p>",
		"<table style='width:1px;border-collapse:collapse'><tr><td style='width:50%'>a<td style='width:90%'>b</table>",
		"<h1></h1><a href=''></a><a name=''></a><input><select></select><textarea></textarea><button></button>",
		"<pre>\ttab\n\n\nlines   spaces </pre>", "<p style='text-align:justify'>" + strings.Repeat("word ", 500) + "</p>",
		"<div style='page-break-before:always;page-break-after:always;page-break-inside:avoid;height:99999px'>tall</div>",
		"<style>*{float:left;position:relative;display:inline-block}</style><div><p>a<b>b</b></p></div>",
		strings.Repeat("<div>", 600) + "deep" + strings.Repeat("</div>", 600),
		"日本語のテキスト 😀 \u200b  mixed العربية",
	}
	for _, in := range inputs {
		for _, forms := range []bool{false, true} {
			d := html2pdf.New()
			d.AddHTML(in, html2pdf.EnableForms(forms))
			d.AddTOC()
			_, err := d.Bytes()
			assert.NoError(t, err, "%.40q", in)
		}
	}
}

func TestLargeDocument(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("<style>tr:nth-child(even){background:#eee}</style><table>")
	for range 3000 {
		sb.WriteString("<tr><td>row</td><td>some longer text in the second column of the table</td><td>3</td></tr>")
	}
	sb.WriteString("</table>")
	for range 2000 {
		sb.WriteString("<p>Paragraph with <b>bold</b> and <i>italic</i> text that is long enough to wrap over a couple of lines on an A4 page when rendered.</p>")
	}
	start := time.Now()
	data, err := html2pdf.FromHTML(t.Context(), sb.String())
	require.NoError(t, err)
	t.Logf("%d pages, %d KB in %v", len(pageObjRE.FindAll(data, -1)), len(data)/1024, time.Since(start))
	if os.Getenv("HTML2PDF_KEEP") != "" {
		require.NoError(t, os.WriteFile(os.Getenv("HTML2PDF_KEEP"), data, 0o644))
	}
}
