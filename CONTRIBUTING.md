# Contributing to Eddymeter

Thanks for your interest in contributing. Eddymeter is in early development,
so this guide will grow as the codebase does.

Everyone participating in the project is expected to follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## License

Eddymeter is licensed under the [Apache License 2.0](LICENSE). By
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

Eddymeter must remain freely licensable under Apache-2.0. Please:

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

Eddymeter uses [mise](https://mise.jdx.dev/) to pin its toolchain (Go,
Node.js, pnpm, and golangci-lint) and to run project tasks. The development
databases (PostgreSQL and ClickHouse) run in Docker.

1. Install [mise](https://mise.jdx.dev/getting-started.html) and
   [Docker](https://docs.docker.com/engine/install/) with the Compose plugin,
   then run `mise install` in the repository to install the pinned tools.
2. Start the Go service: `mise run dev`. This starts the development
   databases first, applies database migrations, and serves HTTPS on `:8443`
   with a self-signed certificate (plain HTTP on `:8080` redirects to it).
3. In a second terminal, start the web UI: `mise run web:dev`. Open
   <http://localhost:5173>. The Vite dev server forwards `/api` requests to
   the Go service over HTTPS, accepting its self-signed certificate.
4. On a fresh database the UI asks you to create the first admin account.

The session cookie is marked `Secure`. Browsers accept it from
`http://localhost`, so use `localhost` (or `127.0.0.1`) for the dev server,
not another host name.

Other tasks (run `mise tasks` for the full list):

| Task | What it does |
|---|---|
| `mise run test` | Run the Go and web tests (starts the development databases) |
| `mise run lint` | Run golangci-lint, Biome, and the TypeScript type check |
| `mise run fmt` | Format Go and web code |
| `mise run build` | Build `bin/eddymeter` with the web UI embedded |
| `mise run licenses` | Check that dependency licenses are compatible with Apache-2.0 |
| `mise run db:up` / `db:down` | Start or stop the development databases |
| `mise run db:reset` | Delete the development databases' data and start fresh |
| `mise run docs:dev` | Preview the documentation site with live reload |
| `mise run docs:build` | Build the documentation site into `site/build`, failing on broken links |

The development databases use fixed credentials (`eddymeter` /
`eddymeter`) and listen only on `127.0.0.1`.

To use different ports, create a git-ignored `mise.local.toml`:

```toml
[env]
PORT = "5173"                                 # Vite dev server
EDDYMETER_HTTPS_ADDR = "127.0.0.1:8443"      # Go service (HTTPS)
EDDYMETER_HTTP_ADDR = "127.0.0.1:8080"       # redirects to HTTPS; "off" disables it
EDDYMETER_API_URL = "https://127.0.0.1:8443" # where Vite forwards /api
EDDYMETER_FLOW_ADDRS = "127.0.0.1:2055"      # UDP flow listeners (NetFlow, IPFIX, sFlow), comma-separated
DEV_POSTGRES_PORT = "5432"
DEV_CLICKHOUSE_NATIVE_PORT = "9000"
DEV_CLICKHOUSE_HTTP_PORT = "8123"
# If you change the database ports, update these URLs to match:
EDDYMETER_POSTGRES_URL = "postgres://eddymeter:eddymeter@127.0.0.1:5432/eddymeter?sslmode=disable"
EDDYMETER_CLICKHOUSE_URL = "clickhouse://eddymeter:eddymeter@127.0.0.1:9000/eddymeter"
```

### Documentation

User documentation is plain Markdown in `docs/`, readable on GitHub and
published at <https://jlbyh2o.github.io/Eddymeter/> by the Docs workflow
on every push to `master`. The site is built with
[Docusaurus](https://docusaurus.io/); its configuration is in `site/`.

- Link between pages with relative paths to the `.md` files, such as
  `[Settings](settings.md#storage)`. They work on GitHub and on the site, and
  a link to a missing page or heading fails the build.
- Each page starts with a `# Heading`, which is its title.
- To add a page to the site's navigation, add its file name to
  `site/sidebars.ts`, and list it in `docs/README.md`.
- Screenshots go in `docs/images/` as WebP, in a light and a dark version
  marked with `#gh-light-mode-only` and `#gh-dark-mode-only`, so GitHub and
  the site show the one that matches the reader's theme. Use only
  documentation addresses (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24,
  2001:db8::/32) and made-up names.

### Device guides

Setup guides for routers, firewalls, and switches are among the most useful
contributions, especially for devices the maintainers can't test. Each one
is a docs page, a registry entry for the web UI, and, for devices with a
command line, a small script generator with golden-file tests. See
[Adding a device guide](docs/adding-a-device-guide.md) for the files, the
rules, and a worked example.

### Database migrations

Schema changes are versioned SQL files in
`internal/store/postgres/migrations/` and
`internal/store/clickhouse/migrations/`, applied automatically when
Eddymeter starts. Add a new file with the next number (for example
`00002_devices.sql`) using [goose](https://github.com/pressly/goose)
annotations. Never edit a migration that has been released.

### Reference data

When it runs, Eddymeter downloads the DB-IP Lite AS and country databases
into `EDDYMETER_DATA_DIR`. In development, mise sets this to the git-ignored
`.data/` directory. Never commit these files; tests build small databases
of their own.

A snapshot of the IANA service-name and protocol-number registries is
embedded in the binary from `internal/refdata/iana/data/`. To refresh it,
run `mise exec -- go generate ./internal/refdata/iana` and commit the result.

### Recording and replaying flows

`flowreplay` records flow export packets from a real router to a pcap file and
replays them to a collector, so you can work on collection and reporting
without a live exporter:

```sh
# Record what an exporter sends to UDP port 2055 (Ctrl+C to stop).
go run ./cmd/flowreplay record -listen :2055 flows.pcap

# Summarize a capture: exporters, formats, and time span.
go run ./cmd/flowreplay info flows.pcap

# Replay it to a local collector at ten times real speed, three times over.
go run ./cmd/flowreplay play -to 127.0.0.1:2055 -speed 10 -loop 3 flows.pcap
```

Captures made with tcpdump work too (`tcpdump -w flows.pcap udp port 2055`);
pcapng files need converting first with `editcap -F pcap`.

By default, `play` shifts the timestamps in NetFlow v5, NetFlow v9, and IPFIX
packets so each one looks like it was exported as it's sent, which makes
replayed traffic show up in "last 15 minutes" views. Use `-retime=false` to
send packets unchanged. Eddymeter identifies exporters by source address, so
replays come from your machine's address; use `-from 127.0.0.2:0` to replay as
a different exporter. Run `go run ./cmd/flowreplay play -h` for all flags.

A replayed exporter starts out as a pending device, so its flows are
discarded until you approve it on the Devices page; replay again after
approving it to see the flows in ClickHouse.

Captures contain your network's real addresses, so `*.pcap` files are
git-ignored. Don't attach them to public issues.

### Building the container image

```sh
docker build -t ghcr.io/jlbyh2o/eddymeter:dev .
EDDYMETER_VERSION=dev docker compose -f deploy/compose.yaml up -d
```

Please run `mise run lint` and `mise run test` before opening a pull request.
Frontend code is formatted and linted with [Biome](https://biomejs.dev/), and
Go code with golangci-lint.

## Releases

Maintainers publish a release by pushing a version tag to `master`:

```sh
git tag -a v0.1.0 -m "Eddymeter v0.1.0"
git push origin v0.1.0
```

The [release workflow](.github/workflows/release.yml) then builds and pushes
`ghcr.io/jlbyh2o/eddymeter` with a signed build provenance attestation and an
SBOM, and creates the GitHub release with generated notes. Stable versions
also update the `X.Y` and `latest` image tags; prereleases such as
`v0.1.0-rc.1` don't.
