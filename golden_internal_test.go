package html2pdf

import (
	"net/url"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

func goldenDoc(opts ...Option) *Document {
	d := New(append([]Option{Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC))}, opts...)...)
	d.newFonts = font.NewEmptyCollection
	return d
}

func dataHTML(s string) string { return "data:text/html," + url.PathEscape(s) }
