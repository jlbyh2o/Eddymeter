# Upgrading

Eddymeter never updates itself. Admins see a notice in the web UI when a
new release is out, with a link to its release notes (turn the check off
under [Settings → General → Updates](settings.md#updates)). Read the release notes
first for anything that needs your attention.

To upgrade, run this in the directory with Eddymeter's `compose.yaml`:

```sh
docker compose pull && docker compose up -d
```

If your `.env` file pins a version with `EDDYMETER_VERSION`, set it to the
new version first; without it, Compose uses the `latest` release. When the
release notes say `compose.yaml` changed, download it again from the new
release, the same way as in [Installation](installation.md#install), before
you pull.

Database schema changes are applied automatically when the new version
starts. Flows that arrive while the service restarts are lost, so upgrade
when a gap of a minute or so in the reports doesn't matter.
