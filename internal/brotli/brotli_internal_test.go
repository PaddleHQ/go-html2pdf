package brotli

import "testing"

func TestDictionary(t *testing.T) {
	d, err := dictionary()
	if err != nil {
		t.Fatal(err)
	}
	if dictOffset[24]+24<<dictSizeBits[24] != len(d) {
		t.Errorf("word offsets do not span the dictionary")
	}
	// The first words of length 4 and the last of length 24 (RFC 7932
	// Appendix A).
	if string(d[:8]) != "timedown" {
		t.Errorf("dictionary starts %q", d[:8])
	}
}

func TestTransforms(t *testing.T) {
	for _, c := range []struct {
		word string
		id   int
		want string
	}{
		{"time", 0, "time"},
		{"time", 2, " time "},
		{"time", 3, "ime"},      // OmitFirst1
		{"time", 4, "Time "},    // UppercaseFirst
		{"time", 12, "tim"},     // OmitLast1
		{"time", 44, "TIME"},    // UppercaseAll
		{"time", 49, "timing "}, // OmitLast1 + "ing "
		{"time", 54, ""},        // OmitFirst9
		{"über", 9, "Über"},     // UppercaseFirst of a 2-byte UTF-8 rune
		{"ナ", 44, "ハ"},          // UppercaseAll of a 3-byte rune XORs its last byte with 5
		{"time", 73, " the time of the "},
	} {
		if got := string(appendTransformed(nil, []byte(c.word), c.id)); got != c.want {
			t.Errorf("transform %d of %q = %q, want %q", c.id, c.word, got, c.want)
		}
	}
}
