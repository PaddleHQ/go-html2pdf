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
	return &pdf.Encryption{UserPassword: s.user, OwnerPassword: s.owner, Permissions: uint32(perms), AES128: s.cipher == AES128}
}

var errUnknownCipher = errors.New("html2pdf: unknown encryption cipher")

// checkSecurityOptions rejects invalid encryption settings before any
// document is loaded.
func (r *run) checkSecurityOptions() error {
	s := &r.g.security
	if s.cipher != AES256 && s.cipher != AES128 {
		return fmt.Errorf("%w %d", errUnknownCipher, s.cipher)
	}
	e := s.encryption()
	if e == nil {
		return nil
	}
	if part, _ := pdfaPart(r.g.meta.PDFA); part > 0 {
		return fmt.Errorf("%w: PDF/A forbids encryption (UserPassword, OwnerPassword, Permissions)", ErrPDFA)
	}
	// SetEncryption checks the passwords; try them on a scratch document so
	// that a bad one fails before anything is loaded.
	if err := pdf.New().SetEncryption(e); err != nil {
		return fmt.Errorf("html2pdf: %w", err)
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
