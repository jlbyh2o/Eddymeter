# Installation

Eddymeter runs with Docker Compose on a single Linux server (the Eddymeter
service, PostgreSQL for settings and accounts, and ClickHouse for flow
records). One `compose.yaml` file holds everything—there are no config files
to edit.

## Requirements

- **Server:** x86_64 Linux with [Docker Engine](https://docs.docker.com/engine/install/)
  and the Docker Compose plugin
- **Memory:** 4 GB RAM minimum (8 GB recommended)
- **Disk:** Sized to your traffic volume and retention; once flows arrive,
  Settings estimates disk usage and warns before space runs low (see
  [Storage](settings.md#storage))
- **Network:** Routers/switches can reach the server over UDP, and your
  browser can reach it over HTTPS

## Install

1. Create a directory, download `compose.yaml` for the release you want from
   the [releases page](https://github.com/jlbyh2o/Eddymeter/releases), and pin
   its version in `.env`:

   ```sh
   VERSION=0.1.1  # check Releases for the latest version
   mkdir eddymeter && cd eddymeter
   curl -fsSLO "https://raw.githubusercontent.com/jlbyh2o/Eddymeter/v$VERSION/deploy/compose.yaml"
   echo "EDDYMETER_VERSION=$VERSION" > .env
   ```

   Pinning `EDDYMETER_VERSION` keeps your `compose.yaml` and container image
   on the same release. (Without `.env`, Compose pulls `latest`.)

2. Start Eddymeter:

   ```sh
   docker compose up -d
   ```

   First startup generates random database passwords and a self-signed TLS
   certificate, then initializes the databases. This takes a minute or two.

3. Open **`https://<server>:8443/`** in your browser and accept the
   self-signed certificate warning (you can upload a trusted certificate later
   in [Settings](settings.md#tls-certificate)). Plain `http://<server>:8080/`
   redirects to HTTPS.

4. Follow the [setup wizard](setup-wizard.md) to create your admin account and
   connect your first router or switch.

## Ports

Allow these ports from your network if the server runs a firewall:

| Port | Protocol | Purpose |
|---|---|---|
| `8443` | TCP | Web interface (HTTPS) |
| `8080` | TCP | HTTP → HTTPS redirect |
| `2055`, `4739` | UDP | NetFlow and IPFIX from routers |
| `6343` | UDP | sFlow from switches |

Change flow ports anytime in [Settings](settings.md#flow-collection). To
change the web ports, add them to `.env` next to `compose.yaml` and run
`docker compose up -d`:

```sh
EDDYMETER_HTTPS_PORT=9443
EDDYMETER_HTTP_PORT=9080
```

<details>
<summary>Host networking and local database ports</summary>

Eddymeter uses `network_mode: host` so it sees each exporter's real source IP
address (which is how it identifies devices). PostgreSQL and ClickHouse bind
only to `127.0.0.1` on ports `15432` and `19000`. If another service on the
host uses either port, override them in `.env`:

```sh
EDDYMETER_POSTGRES_PORT=25432
EDDYMETER_CLICKHOUSE_PORT=29000
```

</details>

## Where data is kept

Docker Compose stores all persistent state in four named volumes:

| Volume | Contents |
|---|---|
| `eddymeter_postgres-data` | Settings, accounts, devices, interfaces, and labels |
| `eddymeter_clickhouse-data` | Flow records and hourly totals |
| `eddymeter_eddymeter-data` | Downloaded AS/country databases and `secret.key` (encrypts secrets stored in PostgreSQL) |
| `eddymeter_secrets` | Auto-generated database passwords |

`docker compose down` stops Eddymeter while keeping all volumes. Running
`docker compose down --volumes` permanently deletes all data.
