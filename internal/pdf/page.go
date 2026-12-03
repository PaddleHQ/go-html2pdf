package pdf

import (
	"bytes"
	"fmt"
	"strings"
)

// Page is a single page. Drawing methods append to its content stream.
type Page struct {
	Width, Height float64

	doc *Document
	id  int
	buf bytes.Buffer
}

func (p *Page) write(w *pdfWriter) {
	contentID := w.alloc()
	w.stream(contentID, "", p.buf.Bytes(), true)

	body := fmt.Sprintf("<< /Type /Page /Parent %s /MediaBox [0 0 %s] /Resources << %s >> /Contents %s",
		ref(pagesObj), nums(p.Width, p.Height), p.resources(), ref(contentID))
	w.object(p.id, body+" >>")
}

// resources returns the contents of the page's resource dictionary.
func (p *Page) resources() string {
	var res strings.Builder
	res.WriteString("/ProcSet [/PDF /Text /ImageB /ImageC]")
	return res.String()
}
