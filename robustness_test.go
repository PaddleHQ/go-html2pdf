package html2pdf_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf"

	"github.com/stretchr/testify/require"
)

var pageObjRE = regexp.MustCompile(`/Type\s*/Page[^s]`)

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
