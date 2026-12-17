---
title: helheim-go architecture
status: draft
date: 2026-10-17
related: [https://github.com/ouroboric-dev/yggdrasil/blob/main/docs/2-engineering/specs/2026-10-11-yggdrasil-v0-spec.md]
style: reference
---

# helheim-go architecture

The Helheim realm's Go flavor: prompts, devcontainer stack layer, templates and checks
for backends.

Helheim is the realm of backends, and this is its Go flavor (realm leaf naming, Yggdrasil change
proposal `2026-10-17-realm-leaf-naming`).

## Responsibilities

- Holds the recipe of a Go backend leaf (spec §9, as changed by realm leaf naming): the `implementer`
  prompt, the Go devcontainer stack layer, and the needs of an API (a Postgres database and an S3
  store, which the runtime realm provides), the api leaf template and its checks, under the role names every build realm shares.
- Holds no graph in v0. A run takes its graph from the graph pack it names (Voluspa's `software`
  for the client gallery); a backend-only product would get its own graph in Voluspa, not here.
- Its templates are copied into products, so they are MIT-licensed (`templates/`).

## What is here

- `pack.yaml`: the recipe (template, implementer prompt, the check ladder by name), the needs
  (`postgres` and `s3`, named and not run here) and the sandbox: a stack built from `devcontainer/`, and
  the hosts
  the checks reach (the Go proxy and checksum database, the vulnerability databases).
- `devcontainer/Containerfile`: the stack layer: Go 1.26.12, `golangci-lint`, `sqlc`, `oasdiff`, `vacuum`,
  `osv-scanner` and `govulncheck`, every download checked against a recorded SHA-256, and the ladder's
  scripts in `/opt/ygg/checks`, read-only for the agent. `ygg sandbox build --realm helheim-go` builds it.
  Go 1.26.12 fixes GO-2026-7052 (`net/http/httputil`), which the API template's authorisation harness reaches
  (`internal/authztest`): on 1.26.11 govulncheck exits 3, and on 2026-12-11 the content smoke gave up its API task
  on both graphs. The founder approved that image, pushed 2026-12-08, on 2026-12-11 as a security exception to
  RR-13's rule that images are at least two weeks old. Before it, Go 1.26.11 fixed GO-2026-6859 (`net/http`), which
  an API that serves or calls HTTP reaches: on 1.26.10 govulncheck exits 3, and on 2026-12-08 a run gave up its
  first API task and blocked the eleven that depend on it. That image was pushed 2026-11-24 and pinned 2026-12-08,
  the day RR-13's two weeks end. Before it, Go 1.26.10
  fixed GO-2026-6809 (`crypto/x509`): the founder approved that image, pushed 2026-10-21, on 2026-10-23 as a
  security exception to RR-13's rule that images are at least two weeks old. Every golang image in the repo
  carries the same digest.
- `templates/api/release.sh`: builds a static binary and `OUT/run.sh`, which starts it with no Go. It is used at
  export.
- `devcontainer/checks/protected-common`: the files that configure the checks of every product, one git
  pathspec a line: the CI and dev container, `.pre-commit-config.yaml`, the markdown, YAML, shell and
  secret-scan configs, and the licensing files. Rung 1 adds the Go lint configs (`.golangci.*`) and refuses
  a task's change to any of them: added, changed, deleted, moved, swapped for a symlink, untracked or
  ignored by `.gitignore`, against `main` (the branch: a tag or another ref called `main` does not count).
  The `**/` entries skip `node_modules/`, where installed packages keep config files of their own, in the
  listing of untracked files only: a tracked file there is a change. The root-anchored entries (`.github/`,
  `.devcontainer/`, `.reuse/`, `LICENSES/`) skip nothing, and go to `git` without their trailing slash, so a
  folder swapped for a symlink is caught too. With no `main`, a missing or empty list, or a failing `git`, the
  rung fails. The file is shared: the web realm keeps a byte-for-byte copy, and `check-repos.sh --check shared` fails when
  they differ. The Containerfile bakes it with the folder into `/opt/ygg/checks`.
- `devcontainer/checks/`: the ladder: `go-static.sh` (gofmt, vet, lint, docs) and `go-unit.sh`,
  `go-tdd.sh` (new tests fail on the commit the task started from), `go-contract.sh` (OpenAPI lint,
  generated code, breaking changes), `go-deps.sh` (the dependency policy: tagged releases only, the
  minimum patched versions of `config/deps-policy.json`, then the audits the policy names), `go-security.sh`
  (`govulncheck`, OSV), `go-authz.sh` (the two-tenant harness: every route with a path variable (each is a resource id) has a passing
  `TestCrossTenant<OperationId>`, read by `ygg-authz`, which the image builds from `devcontainer/checks/lib/authz`) and `go-integration.sh`
  (tests that need Postgres and the store: it asks both before the tests and again after a failed run, and a
  service that does not answer is the result's one failure, of the kind `service`, which Odin never gives to
  the implementer). Rung 6 is the graph's reviewers; rung 7 is the grader's.
- `devcontainer/checks/accept-api.sh`: the acceptance check, which is no rung of the ladder (change
  2026-12-17-go-only-accept). A pointer move runs it on the acceptance stack (the same image, under the acceptance name),
  in the snapshot of the project: it builds each listed leaf that holds an `openapi.yaml`, starts it with the names of
  the runtime on `YGG_API_PORT` and has `ygg-probe` (built from `devcontainer/checks/lib/probe`) call every operation of
  the contract on that port. An operation that gets an answer the contract does not declare, or the answer of a path
  with no route, is one failure; `YGG_OPERATIONS` limits the calls to the built operations. It asks Postgres and the
  store first (a service that does not answer is the one failure, of the kind `service`) and fails closed: no leaf, no
  operation or an API that does not answer is a failure. It is the acceptance check a project with no web leaf has;
  with one, `midgard-react`'s runs after it and calls the same operations through the web server.
- A binding contract (change 2026-12-12-binding-contract-and-scenarios): in a run whose graph writes the API's whole
  contract before any code, Odin gives every check `YGG_CONTRACT_SHA256`, the contract's SHA-256 as 64 lowercase hex
  digits, and `YGG_OPERATIONS`, the operations built so far (the done tasks' and the current task's) by
  `operationId`, separated by commas or spaces. With the hash, `go-static.sh` fails an `openapi.yaml` of other
  bytes, a missing one or one that is not a regular file with a `policy` failure, before `gofmt`. With the list,
  `go-authz.sh` asks for a cross-tenant test only for the built operations, lists the others as `later`, and fails
  an id the contract lacks. Without either variable (or with an empty one), both rungs are as they were.
- `templates/api/`: the leaf a new API starts from: a server with a health route, its contract, a
  store with migrations and `sqlc`, the rules of the leaf in its `AGENTS.md`, and `run.sh`, the leaf run
  contract (spec §9.4): in the leaf, with `PORT` set, it builds the server into a temporary folder with no
  package fetching (`GOPROXY=off`, so the modules must be in the module cache), runs it in the foreground on
  `PORT`, and exits non-zero with a message when `PORT` is unset or the build fails. It is not a protected
  file: a task may change it, and `TestRunScriptStarts` guards it.
- The template's server listens on `HOST:PORT` (all interfaces when `HOST` is unset). Its `AGENTS.md` and
  `prompts/implementer.md` name the runtime of spec §9.4 (`PORT`, `HOST`, `DATABASE_URL`, `DATA_DIR`, the `S3_*`
  names, the bucket `ygg-store`), the public address from `X-Forwarded-Host` and `X-Forwarded-Proto`, and the rule
  that photo bytes and zips of photos never pass through the API; `TestPromptNamesTheRuntime` guards both.
- `prompts/implementer.md`: what the implementer of a task in this leaf is told. It gives the command that runs
  the tests behind the `integration` tag, with the addresses that `go-integration.sh` sets, because the session
  reaches the sandbox's services and does not have the addresses in its environment (the probe RL-T09), and
  the command that compiles them for when a service does not answer. Its paragraph on a binding contract is the
  web realm's word for word: never change the contract, and answer `blocked` with what is wrong;
  `TestTheImplementerPromptSaysHowToProveTheDataTests` keeps the command in step with the check.

## Routing

This realm has no graph, so it adds no gate and ships no index. The graph does both
(Voluspa's `software` graph: the `contract-gate` and the `move` with `generated: [REPOS.md, .ygg/impact.json]`). Odin builds
the wiring block of `REPOS.md` and `.ygg/impact.json` from the project, with no model (spec §8). What a Go leaf
gives it, all read from files, so every edge is `extracted`:

- `go.mod`: direct requirements (a `require` of another leaf's module is an edge to that leaf), and the pins
  that `go.sum` confirms.
- Go imports of another leaf's module.
- Every file whose name ends in `openapi.yaml`: the leaf holds that contract. The template's contract is
  `openapi.yaml`. Name any other contract the same way, or routing does not see it.
- The services themselves: this pack declares the needs `postgres` and `s3`. Routing draws an edge to each of
  `postgres` and `s3`, the runtime realm's providers of those needs, as odin's `services.For` names them.

The `pointer-contract` gate judges a move that changes a contract by these edges or by `oasdiff`. `go-contract.sh`
already runs `oasdiff breaking` in the leaf, and the image holds `oasdiff`. A contract change that only a guess
reaches goes to a person.

## Tests

`go test ./...` runs the scripts on small leaves made in a temp dir, with the real `go` and `git` and
stand-ins for the image's tools; it builds and tests the template, which needs the Go module proxy the
first time (set `YGG_REQUIRE_TEMPLATES` to fail instead of skipping when it cannot be reached). It also
starts the template's `run.sh` from a copy with a free `PORT` and waits for the port
(`TestRunScriptStarts`, RR-23), and builds the template's `release.sh` and starts `OUT/run.sh` with no Go
on the `PATH` (`TestReleaseScriptStarts`, gallery-runtime T15). The
image itself and the tools in it are checked on a real engine (Phase 5b, v0-H14).

## CI

`.github/workflows/ci.yml` has one job, `test`, the required check on `main`. It runs in the Go image of
the devcontainer, without `go.work`, and runs `gofmt`, `go vet`, `go test -race` as a non-root user, and
`govulncheck`. It sets `YGG_REQUIRE_TEMPLATES`, so the template tests fail instead of skipping when the
module proxy cannot be reached. The pr-bot cannot change the workflow; the founder pushes changes to it.

The API template carries its own CI, `templates/api/.github/workflows/ci.yml`, so a product has a check from
its first commit. It has one job, `test`, in the same Go image, with Niflheim's Postgres 18 image beside it; both come from the AWS public registry
(`public.ecr.aws/docker/library`, OU-WI-05) at the Docker Hub digests. It runs
`gofmt`, `go vet`, `golangci-lint` v2.14.0 with the template's `.golangci.yml`, `go test -race`, the
integration tests (`-tags integration`), and `govulncheck`. `TestTemplateCI` keeps it in step with the
stack: the Go image, the golangci-lint release and its hash are read from `devcontainer/Containerfile`, and
the Postgres image must be a Postgres 18 one by digest (a later check compares it with Niflheim's). Rung 1 (`go-static.sh`) protects `.github/` as it
does `.devcontainer/`, so only the product's
people change the workflow, never an agent in a factory run. The store is not started: today's template has
no S3 test.

## Depends on

- Gungnir's schemas.

## Source

The v0 engineering spec, §2.1, §9, and the change proposal realm leaf naming. When this page and the
spec differ, the spec wins.
