# Font test fixtures

Every font here but one is synthetic: a test in this package builds it, checks
that the committed file matches, and rewrites it when run with the flag below.
The exception is `noto-colrv1-subset.ttf`, listed last.

| File | Built by | Regenerate with |
|---|---|---|
| `synth-cff.otf`, `synth-cid.otf` | `TestCFFFixtures` (name-keyed and CID-keyed CFF) | `go test ./internal/font -run TestCFFFixtures -update-cff` |
| `rich.woff`, `rich.woff2` | `TestWOFFFixtures` (`richFont(0)` wrapped in WOFF, and in WOFF2 with the glyf transform; the WOFF2 tables are compressed by the `brotli` command, quality 11) | `go test ./internal/font -run TestWOFFFixtures -update-woff` |
| `synth-kern.otf` | `TestKernFixture` (a CFF font with GPOS pair kerning, formats 1 and 2) | `go test ./internal/font -run TestKernFixture -update-cff` |
| `synth-latin.woff2`, `synth-latinext.woff2` | `TestSubsetFixtures` (`latinSubset` and `latinExtSubset`, @font-face subsets split by unicode-range, in WOFF2 with stored Brotli blocks) | `go test ./internal/font -run TestSubsetFixtures -update-subsets` |

`noto-colrv1-subset.ttf` is a subset of `Noto-COLRv1.ttf` from
[googlefonts/noto-emoji](https://github.com/googlefonts/noto-emoji), licensed
under the SIL Open Font License 1.1 (`noto-colrv1-subset.OFL.txt`): a real
COLRv1 paint graph, with its gradients and composites, is impractical to build
by hand. It was made with fontTools:

```sh
pyftsubset Noto-COLRv1.ttf --layout-features='*' --output-file=noto-colrv1-subset.ttf \
  --unicodes=U+1F451,U+1F600,U+1F525,U+1F44D,U+1F3FB-1F3FF,U+1F1EC,U+1F1E7,U+1F9D1,U+1F384,U+200D,U+FE0F,U+0031,U+20E3,U+2764,U+1F468,U+1F469,U+1F467
```
