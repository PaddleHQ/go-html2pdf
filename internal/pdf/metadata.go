package pdf

import (
	"strings"
	"time"
)

// metaText makes s safe to store in both the Info dictionary and XMP: valid
// UTF-8 without the control characters XML 1.0 cannot represent, so the two
// stay equal.
func metaText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
}

// modified is the modification date: Info.Modified, or Info.Created.
func (d *Document) modified() time.Time {
	if !d.Info.Modified.IsZero() {
		return d.Info.Modified
	}
	return d.Info.Created
}
