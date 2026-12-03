package pdf

import (
	"fmt"
)

// xrefEntry locates an object: at byte offset off in the file.
type xrefEntry struct {
	off int64
}

// setup prepares the writer for the document's security settings.
func (w *pdfWriter) setup(d *Document) error {
	if d.encryption != nil {
		enc, err := newEncryptor(d.encryption)
		if err != nil {
			return err
		}
		w.enc = enc
	}
	return nil
}

// headerVersion is the PDF version of the header, raised to 1.6 for AES-128
// and 1.7 for AES-256.
func (d *Document) headerVersion() string {
	v := d.version()
	raise := func(to string) {
		if v < to {
			v = to
		}
	}
	if e := d.encryption; e != nil {
		if e.AES128 {
			raise("1.6")
		} else {
			raise("1.7")
		}
	}
	return v
}

// catalogExtensions returns the catalog entries the writer's features need,
// each preceded by a space: AES-256 is Adobe extension level 8 to PDF 1.7.
func (w *pdfWriter) catalogExtensions() string {
	if w.enc != nil && w.enc.rev == 6 {
		return " /Extensions << /ADBE << /BaseVersion /1.7 /ExtensionLevel 8 >> >>"
	}
	return ""
}

// finish writes the encryption dictionary, the cross-reference table and
// the trailer.
func (w *pdfWriter) finish(rootID, infoID int) {
	trailer := fmt.Sprintf("/Root %s /Info %s", ref(rootID), ref(infoID))
	if w.enc != nil {
		// The encryption dictionary is never in an object stream and its
		// strings are not encrypted.
		encID := w.alloc()
		w.xref[encID] = xrefEntry{off: w.n}
		w.printf("%d 0 obj\n%s\nendobj\n", encID, w.enc.dict)
		trailer += " /Encrypt " + ref(encID)
	}
	// Unencrypted output stays reproducible with a digest /ID; an encrypted
	// file uses the random ID its revision 4 key derivation is based on.
	id := w.sum.Sum(nil)
	if w.enc != nil {
		id = w.enc.id
	}
	idHex := fmt.Sprintf("%x", id)
	trailer += fmt.Sprintf(" /ID [<%s> <%s>]", idHex, idHex)

	xref := w.n
	w.printf("xref\n0 %d\n0000000000 65535 f \n", len(w.xref))
	for _, e := range w.xref[1:] {
		w.printf("%010d 00000 n \n", e.off)
	}
	w.printf("trailer\n<< /Size %d %s >>\nstartxref\n%d\n%%%%EOF\n", len(w.xref), trailer, xref)
}
