package pdf

import (
	"fmt"
)

// xrefEntry locates an object: at byte offset off in the file.
type xrefEntry struct {
	off int64
}

// finish writes the cross-reference table and the trailer.
func (w *pdfWriter) finish(rootID, infoID int) {
	trailer := fmt.Sprintf("/Root %s /Info %s", ref(rootID), ref(infoID))
	// The /ID is a digest of the file so far, so output stays reproducible.
	id := w.sum.Sum(nil)
	idHex := fmt.Sprintf("%x", id)
	trailer += fmt.Sprintf(" /ID [<%s> <%s>]", idHex, idHex)

	xref := w.n
	w.printf("xref\n0 %d\n0000000000 65535 f \n", len(w.xref))
	for _, e := range w.xref[1:] {
		w.printf("%010d 00000 n \n", e.off)
	}
	w.printf("trailer\n<< /Size %d %s >>\nstartxref\n%d\n%%%%EOF\n", len(w.xref), trailer, xref)
}
