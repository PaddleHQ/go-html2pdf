package pdf

import (
	"bytes"
	"fmt"
	"strconv"
)

// Compact output (PDF 1.5): non-stream objects are packed into compressed
// object streams (/Type /ObjStm) and the cross-reference table is replaced
// by a compressed cross-reference stream (/Type /XRef).

// maxObjStmObjects is the number of objects per object stream. Larger streams
// compress slightly better but make a viewer inflate more to reach one
// object; 100 is what qpdf and most writers use.
const maxObjStmObjects = 100

// SetObjectStreams turns compact output on or off. It is off by default,
// and has no effect when compression is off (SetCompression(false)).
func (d *Document) SetObjectStreams(on bool) { d.objStreams = on }

// xrefEntry locates an object: at byte offset off in the file, or, when
// stm is not 0, as the idx-th object of object stream stm.
type xrefEntry struct {
	off      int64
	stm, idx int
}

// objStream collects the objects of the object stream being filled.
type objStream struct {
	ids  []int
	offs []int
	body bytes.Buffer
}

// addToObjStm appends a non-stream object to the current object stream.
func (w *pdfWriter) addToObjStm(id int, body string) {
	s := w.objStm
	s.ids = append(s.ids, id)
	s.offs = append(s.offs, s.body.Len())
	s.body.WriteString(body)
	s.body.WriteByte('\n')
	if len(s.ids) >= maxObjStmObjects {
		w.flushObjStm()
	}
}

// flushObjStm writes the current object stream, if it holds any object.
func (w *pdfWriter) flushObjStm() {
	s := w.objStm
	if len(s.ids) == 0 {
		return
	}
	head := make([]byte, 0, 12*len(s.ids))
	for i, id := range s.ids {
		if i > 0 {
			head = append(head, ' ')
		}
		head = strconv.AppendInt(head, int64(id), 10)
		head = append(head, ' ')
		head = strconv.AppendInt(head, int64(s.offs[i]), 10)
	}
	head = append(head, '\n')
	first := len(head)
	stm := w.alloc()
	w.stream(stm, fmt.Sprintf("/Type /ObjStm /N %d /First %d", len(s.ids), first), append(head, s.body.Bytes()...), true)
	for i, id := range s.ids {
		w.xref[id] = xrefEntry{stm: stm, idx: i}
	}
	s.ids, s.offs = s.ids[:0], s.offs[:0]
	s.body.Reset()
}

// catalogExtensions returns the catalog entries the writer's features need,
// each preceded by a space: AES-256 is Adobe extension level 8 to PDF 1.7.
func (w *pdfWriter) catalogExtensions() string {
	if w.enc != nil && w.enc.rev == 6 {
		return " /Extensions << /ADBE << /BaseVersion /1.7 /ExtensionLevel 8 >> >>"
	}
	return ""
}

// finish writes the encryption dictionary, the last object stream, the
// cross-reference table or stream and the trailer.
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
	if w.objStm != nil {
		w.flushObjStm()
	}
	// Unencrypted output stays reproducible with a digest /ID; an encrypted
	// file uses the random ID its revision 4 key derivation is based on.
	id := w.sum.Sum(nil)
	if w.enc != nil {
		id = w.enc.id
	}
	idHex := fmt.Sprintf("%x", id)
	trailer += fmt.Sprintf(" /ID [<%s> <%s>]", idHex, idHex)

	if w.objStm != nil {
		w.writeXRefStream(trailer)
		return
	}
	xref := w.n
	w.printf("xref\n0 %d\n0000000000 65535 f \n", len(w.xref))
	for _, e := range w.xref[1:] {
		w.printf("%010d 00000 n \n", e.off)
	}
	w.printf("trailer\n<< /Size %d %s >>\nstartxref\n%d\n%%%%EOF\n", len(w.xref), trailer, xref)
}

// writeXRefStream writes a compressed cross-reference stream (never
// encrypted) holding the trailer entries. Rows are /W [1 n 2]: type,
// offset or object stream number, and generation or index, PNG-Up
// predicted so the mostly increasing offsets compress well.
func (w *pdfWriter) writeXRefStream(trailer string) {
	id := w.alloc()
	start := w.n
	w.xref[id] = xrefEntry{off: start}
	size := len(w.xref)

	maxField := int64(0)
	for _, e := range w.xref {
		maxField = max(maxField, e.off, int64(e.stm))
	}
	width := 1
	for maxField >= 1<<(8*width) {
		width++
	}
	cols := 1 + width + 2
	rows := make([]byte, 0, size*(cols+1))
	row, prev := make([]byte, cols), make([]byte, cols)
	for i, e := range w.xref {
		typ, f2, f3 := byte(1), e.off, e.idx
		switch {
		case i == 0:
			typ, f2, f3 = 0, 0, 0xFFFF
		case e.stm != 0:
			typ, f2 = 2, int64(e.stm)
		}
		row[0] = typ
		for b := range width {
			row[1+b] = byte(f2 >> (8 * (width - 1 - b)))
		}
		row[cols-2], row[cols-1] = byte(f3>>8), byte(f3)
		rows = append(rows, 2) // PNG Up
		for c := range cols {
			rows = append(rows, row[c]-prev[c])
		}
		row, prev = prev, row
	}

	buf, err := deflate(rows)
	w.fail(err)
	w.printf("%d 0 obj\n<< /Type /XRef /Size %d /Index [0 %d] /W [1 %d 2] %s"+
		" /Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns %d >> /Length %d >>\nstream\n",
		id, size, size, width, trailer, cols, buf.Len())
	w.write(buf.Bytes())
	w.printf("\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", start)
	putBuf(buf)
}
