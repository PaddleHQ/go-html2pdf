package html2pdf

// number assigns each object its first page in the document and counts the
// pages.
func (r *run) number() {
	n := 0
	for _, st := range r.objs {
		st.first = n
		n += st.pages
	}
	r.total = n
}
