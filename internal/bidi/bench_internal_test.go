package bidi

import (
	"strings"
	"testing"
)

func mixedText(n int) []rune {
	unit := []rune("Hello, world (שלום עולם 123) مرحبا بالعالم ١٢٣ — price: $4.50, [ok?] " + rli + "אבג" + pdi + " ")
	text := make([]rune, 0, n+len(unit))
	for len(text) < n {
		text = append(text, unit...)
	}
	return text[:n]
}

func BenchmarkLevels100k(b *testing.B) {
	text := mixedText(100_000)
	b.ReportAllocs()
	for b.Loop() {
		Levels(text, auto)
	}
}

func BenchmarkLevelsASCII100k(b *testing.B) {
	text := []rune(strings.Repeat("The quick brown fox (jumps) over 13 lazy dogs. ", 2200))[:100_000]
	b.ReportAllocs()
	for b.Loop() {
		Levels(text, auto)
	}
}

func BenchmarkHasRTL(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps over the lazy dog — ünïcödé 日本語. ", 100)
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		HasRTL(s)
	}
}

func BenchmarkShape(b *testing.B) {
	text := []rune(strings.Repeat("السلام عليكم ورحمة الله وبركاته، لا إله إلا الله ", 200))
	b.ReportAllocs()
	for b.Loop() {
		Shape(text, nil)
	}
}
