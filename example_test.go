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
