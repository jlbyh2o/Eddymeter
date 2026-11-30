# Contributing to Flowalyzer

Thanks for your interest in contributing. Flowalyzer is in early development,
so this guide will grow as the codebase does.

Everyone participating in the project is expected to follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## License

Flowalyzer is licensed under the [Apache License 2.0](LICENSE). By
contributing, you agree that your contributions are licensed under the same
terms.

## Developer Certificate of Origin (DCO)

Every commit must be signed off to certify that you wrote the change, or
otherwise have the right to submit it, under the project's license. The full
text is at <https://developercertificate.org/>.

Sign off by adding `-s` when you commit:

```sh
git commit -s -m "Describe your change"
```

This adds a line like the following to the commit message:

```
Signed-off-by: Your Name <you@example.com>
```

Pull requests with unsigned commits can't be merged. To sign off commits you
already made, run `git rebase --signoff master` and force-push your branch.

## Original work only

Flowalyzer must remain freely licensable under Apache-2.0. Please:

- **Write your own code.** Don't copy code, configuration formats,
  documentation, or other assets from projects under licenses that are
  incompatible with Apache-2.0, such as the GPL or AGPL.
- **Don't base contributions on such projects' source code.** In particular,
  don't base them on the source of other flow analyzers. Ideas, public
  protocol specifications (for example RFC 7011 for IPFIX), and vendor
  documentation are fine.
- **Check new dependencies.** They must use a license compatible with
  Apache-2.0, such as MIT, BSD, ISC, or Apache-2.0. CI checks this.

## Dependencies

We use the latest stable release of every language, framework, and library.
When you add a dependency, use its current stable version. Don't add
libraries that are unmaintained or deprecated.

## Development setup

Flowalyzer uses [mise](https://mise.jdx.dev/) to pin its toolchain (Go,
Node.js, pnpm, and golangci-lint) and to run project tasks. The development
databases (PostgreSQL and ClickHouse) run in Docker.

1. Install [mise](https://mise.jdx.dev/getting-started.html) and
   [Docker](https://docs.docker.com/engine/install/) with the Compose plugin,
   then run `mise install` in the repository to install the pinned tools.
2. Start the Go service: `mise run dev`. This starts the development
   databases first, applies database migrations, and listens on `:8080`.
3. In a second terminal, start the web UI: `mise run web:dev`. Open
   <http://localhost:5173>. The Vite dev server forwards `/api` requests to
   the Go service.

Other tasks (run `mise tasks` for the full list):

| Task | What it does |
|---|---|
| `mise run test` | Run the Go and web tests (starts the development databases) |
| `mise run lint` | Run golangci-lint, Biome, and the TypeScript type check |
| `mise run fmt` | Format Go and web code |
| `mise run build` | Build `bin/flowalyzer` with the web UI embedded |
| `mise run licenses` | Check that dependency licenses are compatible with Apache-2.0 |
| `mise run db:up` / `db:down` | Start or stop the development databases |
| `mise run db:reset` | Delete the development databases' data and start fresh |

The development databases use fixed credentials (`flowalyzer` /
`flowalyzer`) and listen only on `127.0.0.1`.

To use different ports, create a git-ignored `mise.local.toml`:

```toml
[env]
PORT = "5173"                                 # Vite dev server
FLOWALYZER_HTTP_ADDR = "127.0.0.1:8080"       # Go service
FLOWALYZER_API_URL = "http://127.0.0.1:8080"  # where Vite forwards /api
DEV_POSTGRES_PORT = "5432"
DEV_CLICKHOUSE_NATIVE_PORT = "9000"
DEV_CLICKHOUSE_HTTP_PORT = "8123"
# If you change the database ports, update these URLs to match:
FLOWALYZER_POSTGRES_URL = "postgres://flowalyzer:flowalyzer@127.0.0.1:5432/flowalyzer?sslmode=disable"
FLOWALYZER_CLICKHOUSE_URL = "clickhouse://flowalyzer:flowalyzer@127.0.0.1:9000/flowalyzer"
```

### Database migrations

Schema changes are versioned SQL files in
`internal/store/postgres/migrations/` and
`internal/store/clickhouse/migrations/`, applied automatically when
Flowalyzer starts. Add a new file with the next number (for example
`00002_devices.sql`) using [goose](https://github.com/pressly/goose)
annotations. Never edit a migration that has been released.

### Building the container image

```sh
docker build -t ghcr.io/jlbyh2o/flowalyzer:dev .
FLOWALYZER_VERSION=dev docker compose -f deploy/compose.yaml up -d
```

Please run `mise run lint` and `mise run test` before opening a pull request.
Frontend code is formatted and linted with [Biome](https://biomejs.dev/), and
Go code with golangci-lint.

## Releases

Maintainers publish a release by pushing a version tag to `master`:

```sh
git tag -a v0.1.0 -m "Flowalyzer v0.1.0"
git push origin v0.1.0
```

The [release workflow](.github/workflows/release.yml) then builds and pushes
`ghcr.io/jlbyh2o/flowalyzer` with a signed build provenance attestation and an
SBOM, and creates the GitHub release with generated notes. Stable versions
also update the `X.Y` and `latest` image tags; prereleases such as
`v0.1.0-rc.1` don't.
