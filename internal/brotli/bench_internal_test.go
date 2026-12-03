package brotli

import "testing"

// BenchmarkDecodeVectors decodes every test vector, which together cover
// simple and complex prefix codes, copies and dictionary references.
func BenchmarkDecodeVectors(b *testing.B) {
	inputs := make([][]byte, 0, len(vectors))
	for _, v := range vectors {
		inputs = append(inputs, unhex(b, v.hex))
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, in := range inputs {
			if _, err := Decode(in, 1<<20); err != nil {
				b.Fatal(err)
			}
		}
	}
}
