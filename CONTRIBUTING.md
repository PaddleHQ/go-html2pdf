# Contributing

Pull requests need exactly one release label (`norelease`, `release:patch`, `release:minor` or `release:major`); on
merge to `main` it decides the next version.

## Workflows

The files under `.github/workflows/` are synced from
[go-public-library-template](https://github.com/PaddleHQ/go-public-library-template), so make workflow changes there.
Edits made here are overwritten by the next sync.
