package font

import (
	"bytes"
)

// --- Test fonts ----------------------------------------------------------

// cffSFNT wraps a CFF table in the tables of testFont.
func cffSFNT(cff []byte, family string) []byte {
	tables := map[string][]byte{}
	base := testFont(4, family, false, false)
	r := bytes.NewReader(base)
	dir, _ := readDir(r, 0)
	for tag := range dir {
		if tag != "glyf" && tag != "loca" {
			tables[tag] = dir.read(r, tag)
		}
	}
	tables["CFF "] = cff
	out := buildSFNT(tables)
	copy(out, "OTTO")
	return out
}
