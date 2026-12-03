package pdf

import (
	"encoding/binary"
	"math"
	"sync"
)

// srgbICC returns a minimal ICC version 2.1 display ('mntr') profile for
// sRGB (IEC 61966-2.1), used as the PDF/A output intent. It is generated
// here from the published sRGB parameters rather than copied from an
// existing profile: the D50-adapted (Bradford) colorants, the D65 media
// white point and the sRGB transfer curve sampled at 1024 points, shared by
// the three channels.
var srgbICC = sync.OnceValue(func() []byte {
	s15 := func(v float64) uint32 { return uint32(int32(math.Round(v * 65536))) }
	xyz := func(x, y, z float64) []byte {
		b := []byte("XYZ \x00\x00\x00\x00")
		return binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(b, s15(x)), s15(y)), s15(z))
	}
	// textDescriptionType: ASCII description, no Unicode or ScriptCode
	// description (empty, with the fixed 67-byte ScriptCode field).
	desc := func(s string) []byte {
		b := []byte("desc\x00\x00\x00\x00")
		b = binary.BigEndian.AppendUint32(b, uint32(len(s)+1))
		b = append(append(b, s...), 0)
		b = binary.BigEndian.AppendUint32(b, 0) // Unicode language code
		b = binary.BigEndian.AppendUint32(b, 0) // Unicode count
		b = append(b, 0, 0, 0)                  // ScriptCode code and count
		return append(b, make([]byte, 67)...)
	}
	text := func(s string) []byte { return append(append([]byte("text\x00\x00\x00\x00"), s...), 0) }
	const n = 1024
	curve := binary.BigEndian.AppendUint32([]byte("curv\x00\x00\x00\x00"), n)
	for i := range n {
		v := float64(i) / (n - 1)
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		curve = binary.BigEndian.AppendUint16(curve, uint16(math.Round(v*65535)))
	}

	type tag struct {
		sig  string
		data []byte
	}
	tags := []tag{
		{"desc", desc("sRGB IEC61966-2.1")},
		{"cprt", text("No copyright, use freely")},
		{"wtpt", xyz(0.9505, 1, 1.0890)},
		{"rXYZ", xyz(0.4360747, 0.2225045, 0.0139322)},
		{"gXYZ", xyz(0.3850649, 0.7168786, 0.0971045)},
		{"bXYZ", xyz(0.1430804, 0.0606169, 0.7141733)},
		{"rTRC", curve},
		{"gTRC", nil}, // nil: shares the data of the previous tag
		{"bTRC", nil},
	}

	header := make([]byte, 128)
	be := binary.BigEndian
	be.PutUint32(header[8:], 0x02100000) // version 2.1
	copy(header[12:], "mntr")
	copy(header[16:], "RGB ")
	copy(header[20:], "XYZ ")
	for i, v := range []uint16{2024, 1, 1, 0, 0, 0} { // fixed creation date: output stays reproducible
		be.PutUint16(header[24+2*i:], v)
	}
	copy(header[36:], "acsp")
	be.PutUint32(header[68:], s15(0.9642)) // PCS illuminant, D50
	be.PutUint32(header[72:], s15(1))
	be.PutUint32(header[76:], s15(0.8249))

	table := be.AppendUint32(nil, uint32(len(tags)))
	var data []byte
	off := len(header) + 4 + 12*len(tags)
	var lastOff, lastLen int
	for _, t := range tags {
		if t.data != nil {
			lastOff, lastLen = off+len(data), len(t.data)
			data = append(data, t.data...)
			for len(data)%4 != 0 { // tag data starts on 4-byte boundaries
				data = append(data, 0)
			}
		}
		table = append(table, t.sig...)
		table = be.AppendUint32(be.AppendUint32(table, uint32(lastOff)), uint32(lastLen))
	}
	profile := make([]byte, 0, len(header)+len(table)+len(data))
	profile = append(append(append(profile, header...), table...), data...)
	be.PutUint32(profile[0:], uint32(len(profile)))
	return profile
})
