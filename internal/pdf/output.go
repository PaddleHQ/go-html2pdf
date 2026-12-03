package pdf

import "fmt"

// output is the serialization chosen for one WriteTo. It is resolved and
// validated once, before anything is written, and the writer reads it
// instead of re-deriving the mode from the document's settings.
type output struct {
	version string     // header version: the highest any feature needs
	compact bool       // non-stream objects in object streams, with an xref stream
	enc     *encryptor // nil when the document is not encrypted
}

// resolveOutput checks the document's settings against each other and
// returns the output they select.
func (d *Document) resolveOutput() (output, error) {
	if err := d.PDFAProblem(); err != nil {
		return output{}, fmt.Errorf("pdf: PDF/A: %w", err)
	}
	o := output{version: d.version(), compact: d.objStreams && d.compress}
	if o.compact {
		o.raise("1.5")
	}
	if e := d.encryption; e != nil {
		if err := CheckEncryption(e); err != nil {
			return output{}, fmt.Errorf("pdf: %w", err)
		}
		enc, err := newEncryptor(e)
		if err != nil {
			return output{}, err
		}
		o.enc = enc
		if e.AES128 {
			o.raise("1.6")
		} else {
			o.raise("1.7")
		}
	}
	return o, nil
}

func (o *output) raise(version string) {
	if o.version < version {
		o.version = version
	}
}

// apply configures the writer for o.
func (w *pdfWriter) apply(o output) {
	w.enc = o.enc
	if o.compact {
		w.objStm = &objStream{}
	}
}

// packs reports whether non-stream object id goes into an object stream. In
// an encrypted file the catalog stays a top-level object, because readers
// such as CoreGraphics read it before they set up decryption.
func (w *pdfWriter) packs(id int) bool {
	return w.objStm != nil && (w.enc == nil || id != catalogObj)
}
