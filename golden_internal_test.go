package html2pdf

import (
	"net/url"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

func goldenDoc(opts ...Option) *Document {
	d := New(opts...)
	d.newFonts = font.NewEmptyCollection
	d.now = func() time.Time { return time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC) }
	return d
}

func dataHTML(s string) string { return "data:text/html," + url.PathEscape(s) }
