# AGENTS.md: api

The Go HTTP API of this product. It owns `openapi.yaml`, the contract every consumer builds against.

Follow the Yggdrasil invariants:
<https://github.com/ouroboric-dev/yggdrasil/blob/main/AGENTS.md#invariants>
This file only adds rules for this leaf. Read `docs/` for the design; this file says how to work here.

## Work here

- Build, test, lint: `go build ./...`, `go test -race ./...`, `go vet ./...`, `golangci-lint run`. Run one test alone with `go test -run '^TestName$' ./pkg/` (OU-WI-10); the full `-race` run is what CI and the factory judge.
- `go.mod` says `module api`. Imports are `api/internal/...`.
- Standard library first: `net/http` with the Go 1.22 pattern mux. A new dependency needs a reason in
  the commit message that the standard library cannot give. A dependency is a tagged release: no pseudo-version, no `replace`.
- The server listens on `HOST:PORT` (all interfaces when `HOST` is unset) and uses the database at
  `DATABASE_URL` when that is set.
- **The runtime names.** The API reads only these: `PORT`, `HOST`, `DATABASE_URL`, `DATA_DIR`,
  `S3_ENDPOINT`, `S3_REGION` (`us-east-1`), `S3_BUCKET` (`ygg-store`), `S3_ACCESS_KEY_ID` and
  `S3_SECRET_ACCESS_KEY`. It needs no other variable to start, and reads nothing else from the
  environment that `docs/` does not name. It writes files only under `DATA_DIR`.
- **Public addresses.** The web leaf forwards `/api/...` to the API, with the path unchanged, with
  `X-Forwarded-Host` and `X-Forwarded-Proto`. The API builds every public address (a presigned URL, a client link) from them,
  as `<X-Forwarded-Proto>://<X-Forwarded-Host>`, never from `S3_ENDPOINT`'s host. Storage URLs are
  path-style, `/<S3_BUCKET>/<key>`, signed for that address.
- Use two S3 clients. The server-side client (CreateBucket, versioning, HeadObject, DeleteObject) uses
  `S3_ENDPOINT`. The presign client is built per request with its endpoint set to
  `<X-Forwarded-Proto>://<X-Forwarded-Host>`, never `S3_ENDPOINT`, with path-style on (AWS SDK v2
  `UsePathStyle: true`; minio-go `BucketLookupPath`) and region `S3_REGION`, so the URL is
  `<public base>/<S3_BUCKET>/<key>`. Presigning makes no network call (minio-go: set `Options.Region`, or it asks the store for the bucket's location). Never use virtual-host style.
- When `X-Forwarded-Host` is absent (a direct call in the sandbox), build the address from the request's
  `Host`, with `https` only when `r.TLS` is set.
- **The bucket.** At start the API makes the bucket `S3_BUCKET` when it is missing, with versioning on
  when the store supports it.
- **The photo rule.** Photo bytes and zips of photos never pass through the API: it hands the browser
  presigned URLs and never streams a photo or a zip. A reviewer reports it as a violation.
- `/app/start.sh` is the product's start and belongs to the factory. No task changes it or the project
  root.

## Rules for every change

- **Test first.** A new test fails on the parent commit, for the reason the task gives. The factory
  checks this: a change to code without a new or changed test is refused.
- **The contract and the code change together.** A route is added in `internal/httpapi` and described in
  `openapi.yaml` in the same commit. A change that breaks consumers (a removed route or field, a new
  required field) is a contract change: say so in the commit message.
- **A route is served at its contract path.** Every path of `openapi.yaml` starts with `/api/`, and
  `internal/httpapi` registers each route at that very path (`GET /api/healthz`). The web leaf forwards
  `/api/...` to the API with the path unchanged, so a route outside `/api` is one no browser reaches.
- **Data goes through sqlc.** A query is SQL in `db/queries`, a schema change is a new file in
  `internal/store/migrations` (never an edit of one that exists), and `sqlc generate` writes
  `internal/store`. The factory refuses a change whose generated code is out of date (`sqlc diff`).
- **The server builds every storage key** from the logged-in user and the resource. It ignores keys a
  client sends. Authorisation is checked in the handler, not only in middleware.
- **Every route with a path variable has a cross-tenant test.** Every path variable is a resource id,
  whatever its name (`{id}`, `{album}`, `{uuid}`). A route with one needs a test `TestCrossTenant<OperationId>` that calls `authztest.Check`: user A gets
  the resource, user B gets 403 or 404. The factory refuses a change without one. A route that anyone may
  read on purpose is named, with the reason, in `authz.json` (`{"schema":"ygg.authz/v1","public":{"<operationId>":"<why>"}}`).
- Errors answer JSON `{"error": "..."}` with the right status. A handler never leaks a stack trace, a
  query or a file path.
- No secret in the repository, in a test or in a log line.
- **Do not change the files that configure the checks.** They are `.github/`, `.devcontainer/`,
  `.pre-commit-config.yaml`, `.golangci.yml`, `.golangci.yaml`, `.golangci.toml`, `.golangci.json`, `.markdownlint*`, `.yamllint`,
  `.yamllint.yaml`, `.yamllint.yml`, `.shellcheckrc`, `shellcheckrc`, `.gitleaks.toml`, `.gitleaksignore`,
  `REUSE.toml`, `.reuse/`, `LICENSES/`, `LICENSE` and `*.license`. The factory refuses a task that adds,
  changes, deletes or links one. If a check is wrong, say so in your report; do not edit the file.

## Layout

- `cmd/api`: the program. It wires things and starts the server; it holds no logic.
- `internal/httpapi`: routes, request and response encoding, errors.
- `internal/store`: the database: migrations, and the code sqlc generates. Do not edit `*.sql.go`.
- `db/queries`: the SQL that sqlc turns into Go.
- Tests that need a database carry `//go:build integration` and read `YGG_DATABASE_URL`.
- `openapi.yaml`: the contract.
- `run.sh`: starts the leaf on `PORT` (and `HOST`): builds `cmd/api` into a temporary folder and runs it. It fetches no
  packages. Keep it working: a test starts it.
- `release.sh`: builds a static binary and an `OUT/run.sh` that starts it with no Go. Keep `release.sh` working; change it
  only when the leaf's build changes. A test starts the release.
