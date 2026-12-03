package layout

// addAbs registers an absolutely positioned box with its containing block:
// the nearest positioned ancestor, or the root for position: fixed.
func (c *ctx) addAbs(k *Box, x, y float64) {
	if len(c.abs) == 0 {
		return
	}
	frame := c.abs[len(c.abs)-1]
	if k.St.Fixed {
		frame = c.abs[0]
	}
	*frame = append(*frame, absEntry{k, x, y})
}
