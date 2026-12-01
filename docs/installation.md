# Installation

Flowalyzer runs with Docker Compose on one Linux server: the Flowalyzer
service, PostgreSQL for settings and accounts, and ClickHouse for flow
records. One `compose.yaml` file holds everything; there are no other
configuration files to write.

> **Note:** Flowalyzer has no published release yet. These steps work once
> the first release is out; until then, follow the project on
> [GitHub](https://github.com/jlbyh2o/Flowalyzer).

## Requirements

- An x86_64 Linux server with [Docker Engine](https://docs.docker.com/engine/install/)
  and the Docker Compose plugin.
- 4 GB of RAM at least; 8 GB is recommended.
- Disk space for your traffic volume and how long you keep it. Once flows
  are arriving, Settings estimates the space your retention needs; see
  [Storage](settings.md#storage).
- Your routers and switches must be able to reach the server over UDP, and
  your browser over HTTPS.

## Install

1. Make a directory for Flowalyzer, download `compose.yaml` from the
   release you want to run, and pin that version in a `.env` file. Find the
   latest version on the
   [releases page](https://github.com/jlbyh2o/Flowalyzer/releases).

   ```sh
   VERSION=1.2.3  # the release to install
   mkdir flowalyzer && cd flowalyzer
   curl -fsSLO "https://raw.githubusercontent.com/jlbyh2o/Flowalyzer/v$VERSION/deploy/compose.yaml"
   echo "FLOWALYZER_VERSION=$VERSION" > .env
   ```

   The compose file and the image then come from the same release.

2. Start it:

   ```sh
   docker compose up -d
   ```

   The first start generates random database passwords and a self-signed
   certificate, and creates the databases. It takes a minute or two.

3. Open `https://<server>:8443/` in a browser. The certificate is
   self-signed, so the browser asks you to accept it once (an admin can
   upload a trusted certificate later under
   [Settings](settings.md#tls-certificate)). Plain
   `http://<server>:8080/` redirects to HTTPS.

4. The [setup wizard](setup-wizard.md) creates the admin account and walks
   you through the rest, including pointing your first router at Flowalyzer.

## Ports

| Port | Protocol | Used for |
|---|---|---|
| 8443 | TCP | Web interface (HTTPS) |
| 8080 | TCP | Redirects to HTTPS |
| 2055, 4739 | UDP | NetFlow and IPFIX from routers |
| 6343 | UDP | sFlow from switches |

If the server runs a firewall, allow these from your network. The flow
ports can be changed in [Settings](settings.md#flow-collection). The web
ports are set in a `.env` file next to `compose.yaml`:

```sh
FLOWALYZER_HTTPS_PORT=9443
FLOWALYZER_HTTP_PORT=9080
```

Flowalyzer uses the host's network directly (`network_mode: host`), so it
sees the real address of each router and switch that sends it flows; that
address is how it tells devices apart. For the same reason, PostgreSQL and
ClickHouse listen on the host, but only on `127.0.0.1`, on ports 15432 and
19000. If another program already uses one of them, choose others in
`.env`:

```sh
FLOWALYZER_POSTGRES_PORT=25432
FLOWALYZER_CLICKHOUSE_PORT=29000
```

## Choosing a version

`FLOWALYZER_VERSION` in `.env` sets the release Compose runs. Without it,
Compose runs the `latest` release, which can be newer than your
`compose.yaml`; pinning the version keeps the two in step. See
[Upgrading](upgrading.md) for moving to a new release.

## Where data is kept

Compose keeps everything in named volumes:

| Volume | Holds |
|---|---|
| `flowalyzer_postgres-data` | Settings, accounts, devices, and names |
| `flowalyzer_clickhouse-data` | Flow records and hourly totals |
| `flowalyzer_flowalyzer-data` | Downloaded AS and country data, and `secret.key`, which encrypts secrets stored in PostgreSQL |
| `flowalyzer_secrets` | The generated database passwords |

`docker compose down` stops Flowalyzer and keeps these volumes;
`docker compose down --volumes` deletes them and all data with them.
