package brotli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Test vectors produced with the reference encoder (brotli 1.2.1 command
// line tool, `brotli -c -q <quality> -w 16`), with the features each
// exercises as counted by the decoder.
var vectors = []struct {
	name, hex, want string
	min             stats // lower bounds on the features used
}{
	{"empty", "06", "", stats{}},
	{"one byte, uncompressed", "0000106103", "a", stats{uncompressed: 1}},
	{
		"uncompressed meta-block", // -q 1
		"03108048656c6c6f2c2048656c6c6f2c2048656c6c6f2c2048656c6c6f2c20776f726c6403",
		"Hello, Hello, Hello, Hello, world",
		stats{uncompressed: 1},
	},
	{
		"simple prefix codes and a copy", // -q 11
		"620200bf549858881100a8", "abababababababababab",
		stats{simpleCodes: 3, copies: 1},
	},
	{
		"dictionary references", // -q 11
		"a20b0094c5016f1abcb27509b13bf12555195a9299b135c8199ede0a7b6b1097b9bc1e70f121447a6a883fe038bc9e4c118b838311b953410338f7b338a9f124ced21f07",
		"The quick brown fox jumps over the lazy dog. The information is available from the government.",
		stats{simpleCodes: 1, complexCodes: 1, dictRefs: 8},
	},
	{
		"complex prefix codes, distance codes and dictionary", // -q 11
		"a217009891daa8de59921d44de52bd500842940421693ff3db6ff80de2464f1672b6c3d814a528d5e468a337cc73efb15a0a8abcf9f89b865d041d66e01a3c6d7d465edb8baa408c6e22cb764d4c25cc8d4a7ad77669c551beea924df781504f0697a5d8018e045604",
		"Brotli is a generic-purpose lossless compression algorithm that compresses data using a combination of a modern variant of the LZ77 algorithm, Huffman coding and 2nd order context modeling. ",
		stats{complexCodes: 3, copies: 3, explicitDist: 2, dictRefs: 15},
	},
}

func unhex(t testing.TB, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		var st stats
		got, err := decode(unhex(t, v.hex), 1<<20, &st)
		if err != nil {
			t.Errorf("%s: %v", v.name, err)
			continue
		}
		if string(got) != v.want {
			t.Errorf("%s: got %q, want %q", v.name, got, v.want)
		}
		if st.uncompressed < v.min.uncompressed || st.simpleCodes < v.min.simpleCodes ||
			st.complexCodes < v.min.complexCodes || st.copies < v.min.copies ||
			st.explicitDist < v.min.explicitDist || st.dictRefs < v.min.dictRefs {
			t.Errorf("%s: features %+v, want at least %+v", v.name, st, v.min)
		}
	}
}

func TestErrors(t *testing.T) {
	para := unhex(t, vectors[len(vectors)-1].hex)
	for _, c := range []struct {
		name string
		in   []byte
		max  int
		want error
	}{
		{"no input", nil, 100, ErrFormat},
		{"large window", []byte{0x11, 0, 0, 0}, 100, ErrFormat},
		{"non-zero padding", []byte{0x86}, 100, ErrFormat},
		{"truncated", para[:len(para)-10], 1000, ErrFormat},
		{"over limit", para, 50, ErrTooLarge},
	} {
		if _, err := Decode(c.in, c.max); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	// Every truncation of a valid stream fails cleanly.
	for n := range para {
		if _, err := Decode(para[:n], 1000); err == nil {
			t.Errorf("truncated to %d bytes: no error", n)
		}
	}
}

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

// TestReferenceEncoder round-trips a variety of inputs through the brotli
// command line tool when it is installed, at all quality levels.
func TestReferenceEncoder(t *testing.T) {
	if _, err := exec.LookPath("brotli"); err != nil {
		t.Skip("brotli command not installed")
	}
	var inputs [][]byte
	files, _ := filepath.Glob("../../*.go")
	files = append(files, "../../README.md")
	var all []byte
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, b)
		all = append(all, b...)
	}
	rnd := make([]byte, 20000)
	x := uint32(1)
	for i := range rnd {
		x = x*1664525 + 1013904223
		rnd[i] = byte(x >> 24)
	}
	inputs = append(inputs, all, rnd, bytes.Repeat([]byte("abcabcabd"), 3000), []byte("x"))
	if testing.Short() {
		inputs = inputs[len(inputs)-4:]
	}
	for i, in := range inputs {
		for _, q := range []string{"0", "1", "2", "5", "9", "11"} {
			for _, w := range []string{"10", "16", "24"} {
				cmd := exec.CommandContext(t.Context(), "brotli", "-c", "-q", q, "-w", w)
				cmd.Stdin = bytes.NewReader(in)
				c, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				got, err := Decode(c, len(in))
				if err != nil || !bytes.Equal(got, in) {
					t.Errorf("input %d, -q %s -w %s: error %v, output matches %v", i, q, w, err, bytes.Equal(got, in))
				}
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, v := range vectors {
		f.Add(unhex(f, v.hex))
	}
	const limit = 1 << 20
	f.Fuzz(func(t *testing.T, in []byte) {
		out, err := Decode(in, limit)
		if err == nil && len(out) > limit {
			t.Fatalf("output of %d bytes exceeds the limit", len(out))
		}
	})
}
