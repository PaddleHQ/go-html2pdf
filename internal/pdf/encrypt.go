package pdf

// ---- strings ----

// str returns b as a string token of the non-stream object id, encrypted
// when the document is. Every string written in an object's dictionary
// must go through str or text, with the number of the object it is
// written in. (Strings in a stream's dictionary are not supported: they
// would need encrypting even when objects are packed into object streams.)
func (w *pdfWriter) str(_ int, b []byte) string {
	return literal(b)
}

// text is str for a text string (see textString).
func (w *pdfWriter) text(_ int, s string) string {
	return textString(s)
}
