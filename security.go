package html2pdf

import (
	"errors"
	"fmt"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// securityOptions are the encryption and compact output options (see
// options.go).
type securityOptions struct {
	encrypt     bool // set by UserPassword, OwnerPassword or Permissions
	user, owner string
	perms       Permission
	permsSet    bool
	cipher      Cipher
	compact     bool
}

// encryption returns the encryption settings, or nil when the document is
// not encrypted.
func (s *securityOptions) encryption() *pdf.Encryption {
	if !s.encrypt {
		return nil
	}
	perms := PermitAll
	if s.permsSet {
		perms = s.perms
	}
	return &pdf.Encryption{UserPassword: s.user, OwnerPassword: s.owner, Permissions: uint32(perms), AES128: s.cipher == CipherAES128}
}

var errUnknownCipher = errors.New("unknown encryption cipher")

// checkSecurityOptions rejects invalid encryption settings, for Err.
func (d *Document) checkSecurityOptions() error {
	e := d.opts.security.encryption()
	if e == nil {
		return nil
	}
	if d.opts.meta.PDFA != PDFANone {
		return &pdfaOptionError{"PDF/A forbids encryption (UserPassword, OwnerPassword, Permissions)"}
	}
	// SetEncryption checks the passwords; try them on a scratch document. Its
	// error says which.
	if err := pdf.New().SetEncryption(e); err != nil {
		return optionError("UserPassword or OwnerPassword", pdfError(err))
	}
	return nil
}

// setSecurity applies the encryption and compact output options to the PDF.
func (r *run) setSecurity() error {
	if err := r.pdf.SetEncryption(r.g.security.encryption()); err != nil {
		return fmt.Errorf("html2pdf: %w", err)
	}
	r.pdf.SetObjectStreams(r.g.security.compact)
	return nil
}
