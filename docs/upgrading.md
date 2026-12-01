# Upgrading

Eddymeter never updates itself automatically. Admins see a notice in the web
UI when a new release is available (you can disable update checks in
[Settings → General → Updates](settings.md#updates)).

## How to upgrade

1. Read the release notes on the
   [releases page](https://github.com/jlbyh2o/Eddymeter/releases) for any
   changes that need your attention.
2. In your Eddymeter directory, update `EDDYMETER_VERSION` in `.env` if you
   pinned a version (and re-download `compose.yaml` as in
   [Installation](installation.md#install) if the release notes mention
   Compose changes).
3. Pull and restart:

   ```sh
   docker compose pull && docker compose up -d
   ```

Database migrations run automatically on startup. Flows sent during the brief
restart window (about a minute) are not recorded, so upgrade when a short gap
in charts is acceptable.
