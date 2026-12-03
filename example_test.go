package html2pdf_test

import (
	"context"
	"fmt"
	"log"

	html2pdf "github.com/PaddleHQ/go-html2pdf"
)

func ExampleFromHTML() {
	pdf, err := html2pdf.FromHTML(context.Background(), "<h1>Hello</h1><p>Rendered without a browser.</p>")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(pdf[:5]))
	// Output: %PDF-
}

func ExampleDocument() {
	doc := html2pdf.New(
		html2pdf.PageSize("Letter"),
		html2pdf.Orientation("Landscape"),
		// Page options given to New are defaults for every object.
		html2pdf.FooterCenter("Page [page] of [topage]"),
	)

	doc.AddCoverHTML("<h1>Quarterly report</h1>")
	doc.AddTOC(html2pdf.TOCHeaderText("Contents"))
	doc.AddHTML("<h1>Summary</h1><p>…</p><h1>Details</h1><p>…</p>",
		html2pdf.HeaderLeft("[section]"),
		html2pdf.HeaderLine(true),
	)

	pdf, err := doc.Bytes()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(pdf) > 0)
	// Output: true
}
