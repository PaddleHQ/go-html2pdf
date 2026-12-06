# Font test fixtures

Every font here is synthetic: a test in this package builds it, checks that the
committed file matches, and rewrites it when run with the flag below. None
contains third-party data.

| File | Built by | Regenerate with |
|---|---|---|
| `synth-cff.otf`, `synth-cid.otf` | `TestCFFFixtures` (name-keyed and CID-keyed CFF) | `go test ./internal/font -run TestCFFFixtures -update-cff` |
| `rich.woff`, `rich.woff2` | `TestWOFFFixtures` (`richFont(0)` wrapped in WOFF, and in WOFF2 with the glyf transform; the WOFF2 tables are compressed by the `brotli` command, quality 11) | `go test ./internal/font -run TestWOFFFixtures -update-woff` |
| `synth-kern.otf` | `TestKernFixture` (a CFF font with GPOS pair kerning, formats 1 and 2) | `go test ./internal/font -run TestKernFixture -update-cff` |
| `synth-latin.woff2`, `synth-latinext.woff2` | `TestSubsetFixtures` (`latinSubset` and `latinExtSubset`, @font-face subsets split by unicode-range, in WOFF2 with stored Brotli blocks) | `go test ./internal/font -run TestSubsetFixtures -update-subsets` |
