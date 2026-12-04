package html2pdf_test

import (
	"bytes"
	"regexp"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const securityHTML = `<html lang="en"><head><title>Secret report</title></head><body>
<h1>Chapter</h1><p>Confidential <a href="https://example.com/x">link</a></p><h2>Section</h2></body></html>`

func securityPDF(t *testing.T, opts ...html2pdf.Option) []byte {
	t.Helper()
	d := html2pdf.New(append([]html2pdf.Option{html2pdf.Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC))}, opts...)...)
	d.AddHTML(securityHTML)
	b, err := d.Bytes()
	require.NoError(t, err)
	return b
}

var permRe = regexp.MustCompile(`/P (-?\d+) `)

func TestEncryptionOptions(t *testing.T) {
	for _, tt := range []struct {
		name    string
		opts    []html2pdf.Option
		header  string
		handler string
		p       string
	}{
		{"user password", []html2pdf.Option{html2pdf.UserPassword("u")}, "%PDF-1.7", "/V 5 /R 6", "-4"},
		{"owner and permissions", []html2pdf.Option{html2pdf.OwnerPassword("o"), html2pdf.Permissions(html2pdf.PermitPrint | html2pdf.PermitCopy)}, "%PDF-1.7", "/V 5 /R 6", "-3884"},
		{"no permissions", []html2pdf.Option{html2pdf.UserPassword("u"), html2pdf.Permissions(0)}, "%PDF-1.7", "/V 5 /R 6", "-3904"},
		{"aes-128", []html2pdf.Option{html2pdf.UserPassword("u"), html2pdf.EncryptionCipher(html2pdf.CipherAES128)}, "%PDF-1.6", "/V 4 /R 4", "-4"},
		{"aes-128 compact", []html2pdf.Option{html2pdf.UserPassword("u"), html2pdf.EncryptionCipher(html2pdf.CipherAES128), html2pdf.CompactPDF(true)}, "%PDF-1.6", "/V 4 /R 4", "-4"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := securityPDF(t, tt.opts...)
			assert.True(t, bytes.HasPrefix(b, []byte(tt.header)), "header %q, want %s", b[:8], tt.header)
			s := string(b)
			assert.Contains(t, s, "/Filter /Standard "+tt.handler, "no %s security handler", tt.handler)
			if m := permRe.FindStringSubmatch(s); assert.Len(t, m, 2, "/P entry") {
				assert.Equal(t, tt.p, m[1], "/P")
			}
			for _, plain := range []string{"Secret report", "example.com", "Chapter", "(en)"} {
				assert.NotContains(t, s, plain, "plaintext in the encrypted file")
			}
			assert.False(t, bytes.Equal(b, securityPDF(t, tt.opts...)), "encrypted output must use fresh keys and IVs each time")
		})
	}
	// The cipher alone does not turn encryption on.
	b := securityPDF(t, html2pdf.EncryptionCipher(html2pdf.CipherAES128))
	assert.NotContains(t, string(b), "/Encrypt", "EncryptionCipher alone encrypted the document")
}

func TestEncryptionErrors(t *testing.T) {
	d := html2pdf.New(html2pdf.PDFA(html2pdf.PDFA2b), html2pdf.UserPassword("u"))
	d.AddHTML(securityHTML)
	_, err := d.Bytes()
	assert.ErrorIs(t, err, html2pdf.ErrPDFA, "PDFA with a password")
	assert.ErrorContains(t, err, "encryption", "PDFA with a password")
	d = html2pdf.New(html2pdf.PDFA(html2pdf.PDFA3b), html2pdf.Permissions(html2pdf.PermitPrint))
	d.AddHTML(securityHTML)
	_, err = d.Bytes()
	assert.ErrorIs(t, err, html2pdf.ErrPDFA, "PDFA with permissions")
	d = html2pdf.New(html2pdf.UserPassword("✓"), html2pdf.EncryptionCipher(html2pdf.CipherAES128))
	d.AddHTML(securityHTML)
	_, err = d.Bytes()
	assert.ErrorIs(t, err, html2pdf.ErrInvalidOption, "unencodable AES-128 password")
	assert.ErrorContains(t, err, "PDFDocEncoding", "unencodable AES-128 password")
	d = html2pdf.New(html2pdf.UserPassword("u"), html2pdf.EncryptionCipher(html2pdf.Cipher(7)))
	require.ErrorIs(t, d.Err(), html2pdf.ErrInvalidOption, "unknown cipher accepted")
	d.AddHTML(securityHTML)
	_, err = d.Bytes()
	assert.ErrorIs(t, err, html2pdf.ErrInvalidOption, "unknown cipher accepted")
}

func TestCompactPDF(t *testing.T) {
	classic := securityPDF(t)
	compact := securityPDF(t, html2pdf.CompactPDF(true))
	assert.True(t, bytes.HasPrefix(compact, []byte("%PDF-1.5")), "CompactPDF should write a 1.5 header")
	assert.Contains(t, string(compact), "/Type /XRef", "CompactPDF should write a cross-reference stream")
	assert.Contains(t, string(compact), "/Type /ObjStm", "CompactPDF should write object streams")
	assert.NotContains(t, string(compact), "\nxref\n", "CompactPDF should write no classic xref table")
	assert.Less(t, len(compact), len(classic), "compact vs classic size")
	// Compact output is reproducible with a fixed clock.
	assert.True(t, bytes.Equal(compact, securityPDF(t, html2pdf.CompactPDF(true))), "compact output is not reproducible with Now")
	// Without compression the classic format is kept.
	plain := securityPDF(t, html2pdf.CompactPDF(true), html2pdf.NoPDFCompression(true))
	assert.True(t, bytes.HasPrefix(plain, []byte("%PDF-1.4")), "CompactPDF should have no effect with NoPDFCompression")
	assert.Contains(t, string(plain), "\nxref\n", "CompactPDF should have no effect with NoPDFCompression")
}
