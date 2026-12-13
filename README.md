# helheim-go

The Helheim realm's Go flavor: prompts, devcontainer stack layer, templates and checks for backends, and the needs of their APIs.

Part of [Yggdrasil](https://github.com/ouroboric-dev/yggdrasil), the agentic factory by
[Ouroboric](https://github.com/ouroboric-dev/ouroboric). Work on it from the Yggdrasil umbrella,
which holds every component as a submodule and builds them together through `go.work`.

## Build and test

```bash
go test ./...
go vet ./...
```

The required check `test` runs `gofmt`, `go vet`, `go test -race` as a non-root user, and `govulncheck`.

## What it holds

The recipe of a Go API leaf for the factory: a template, a stack image with the check ladder's tools, the
ladder's scripts, an implementer prompt and the needs of an API (a database and a store, which the runtime realm
provides). A run loads it by name from the realm
store and builds its leaves in it. See [the architecture](docs/architecture.md).

## The product's image and settings

The template ships a `Containerfile` and a `.dockerignore`: build from the leaf's folder, and it runs `release.sh`
in the dev container's Go image and puts the binary on a distroless nonroot image, both pinned by digest.
`pack.yaml` lists the leaf's runtime `settings` (a fixed value, a value wired from a service the realm needs, or a
generated secret) and `leaf.make`, the commands `make lint` and `make test` run, which equal the `ci.yml` steps that
run in the plain dev image.

## Docs

- Architecture: [docs/architecture.md](docs/architecture.md)
- Engineering spec: <https://github.com/ouroboric-dev/yggdrasil/blob/main/docs/2-engineering/specs/2026-10-11-yggdrasil-v0-spec.md>

## Contributing

Run `uvx pre-commit install` once after cloning, so `gitleaks` checks each commit for secrets.

## Licence

Code is AGPL-3.0-only. `docs/`, this README and `AGENTS.md` are CC-BY-4.0. See `REUSE.toml`.
