# Contributing

Pull requests need exactly one release label (`norelease`, `release:patch`, `release:minor` or `release:major`); on
merge to `main` it decides the next version.

## Workflows

The files under `.github/workflows/` are synced from
[go-public-library-template](https://github.com/PaddleHQ/go-public-library-template), so make workflow changes there.
Edits made here are overwritten by the next sync.

## Tests

- A test that needs unexported identifiers goes in a `*_internal_test.go` file in the package itself (`package foo`).
  A test that uses only the exported API goes in a `*_test.go` file in the external test package (`package foo_test`),
  as do runnable examples (`example_test.go`). Do not mix the two packages in one file name pattern.
- Each package keeps its fuzz targets in `fuzz_internal_test.go` and its benchmarks in `bench_internal_test.go`.
  Benchmarks loop with `b.Loop()`.
