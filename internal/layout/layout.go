package layout

// Config describes one layout run.
type Config struct {
	Width          float64 // available width (viewport) in px
	ViewportHeight float64 // for vh units
}

type ctx struct {
	cfg     Config
	remSize float64
	styles  map[styleKey]cachedStyle // see (*ctx).style
	envs    map[envKey]*varEnv       // interned custom property environments
}
