# Font test fixtures

Every font here is synthetic: a test in this package builds it, checks that the
committed file matches, and rewrites it when run with the flag below. None
contains third-party data.

| File | Built by | Regenerate with |
|---|---|---|
| `synth-cff.otf`, `synth-cid.otf` | `TestCFFFixtures` (name-keyed and CID-keyed CFF) | `go test ./internal/font -run TestCFFFixtures -update-cff` |
