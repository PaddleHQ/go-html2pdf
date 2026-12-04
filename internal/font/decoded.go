package font

import "bytes"

// Decoded is a font file that has been decoded (from WOFF or WOFF2) and
// parsed once, so that it can be added to any number of collections without
// doing that work again. It is immutable and safe for concurrent use: the
// faces added to each collection share its parsed tables, whose caches are
// safe for concurrent use, and a rule renames a face by making a new one
// over the same source.
type Decoded struct {
	faces []*Face
	size  int64
}

// decodedFaceOverhead approximates the memory of a parsed face besides its
// font data and tables: the Face, the ttFont and their first cache pages.
const decodedFaceOverhead = 4 << 10

// Decode decodes and parses a font held in memory, of any format AddData
// accepts. It keeps a copy of data and fails, as AddData would, if no face
// is usable.
func Decode(data []byte) (*Decoded, error) {
	faces, err := memoryFaces(bytes.Clone(data))
	if err != nil {
		return nil, err
	}
	usable, err := usableFaces(faces)
	if err != nil {
		return nil, err
	}
	d := &Decoded{faces: usable, size: int64(len(usable[0].src.data))}
	for _, f := range usable {
		t := f.load()
		d.size += int64(len(t.hmtx)+len(t.cmap)+len(f.psName)+len(f.family)+len(f.legacyFamily)+len(f.subfamily)) + decodedFaceOverhead
	}
	return d, nil
}

// Size estimates the memory held by d, in bytes.
func (d *Decoded) Size() int64 { return d.size }

// AddDecoded adds the faces of d, as AddData adds those of the font d was
// decoded from: a non-empty family overrides the faces' own family name and
// style (weight 1 to 1000), for that collection only.
func (c *Collection) AddDecoded(d *Decoded, family string, weight int, italic bool) error {
	if family != "" {
		c.addRuleFace(FaceRule{Family: family, MinWeight: weight, MaxWeight: weight, Italic: italic}, d.faces[0])
		return nil
	}
	return c.addFaces(append([]*Face(nil), d.faces...))
}
