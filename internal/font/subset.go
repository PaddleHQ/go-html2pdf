package font

import (
	"sort"
)

func tableChecksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i+4 <= len(b); i += 4 {
		sum += uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
	}
	if rem := len(b) % 4; rem != 0 {
		var last [4]byte
		copy(last[:], b[len(b)-rem:])
		sum += uint32(last[0])<<24 | uint32(last[1])<<16 | uint32(last[2])<<8 | uint32(last[3])
	}
	return sum
}

// buildSFNT serializes tables into a TrueType file with correct checksums.
func buildSFNT(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	n := len(tags)
	entrySelector := 0
	for 1<<(entrySelector+1) <= n {
		entrySelector++
	}
	searchRange := 16 << entrySelector

	size := 12 + 16*n
	for _, t := range tags {
		size += (len(tables[t]) + 3) &^ 3
	}
	out := make([]byte, size)
	put32(out, 0, 0x00010000)
	put16(out, 4, uint16(n))
	put16(out, 6, uint16(searchRange))
	put16(out, 8, uint16(entrySelector))
	put16(out, 10, uint16(16*n-searchRange))
	off := 12 + 16*n
	headOff := 0
	for i, t := range tags {
		rec := 12 + 16*i
		copy(out[rec:], t)
		put32(out, rec+4, tableChecksum(tables[t]))
		put32(out, rec+8, uint32(off))
		put32(out, rec+12, uint32(len(tables[t])))
		copy(out[off:], tables[t])
		if t == tagHead {
			headOff = off
		}
		off += (len(tables[t]) + 3) &^ 3
	}
	if headOff != 0 {
		put32(out, headOff+8, 0xB1B0AFBA-tableChecksum(out))
	}
	return out
}
