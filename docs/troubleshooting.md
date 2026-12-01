# Troubleshooting

## Locked out

If you can't sign in, first ask another admin: on the **Users** page they
can reset your password or your two-factor. If nobody can sign in, for
example because the only admin forgot their password or lost both their
authenticator and their recovery codes, use the `flowalyzer admin` commands
on the server.

With the Docker Compose installation, run them in the directory with
Flowalyzer's `compose.yaml`, while Flowalyzer is running. Replace `admin`
with the username.

**Lost two-factor device and recovery codes:**

```sh
docker compose exec flowalyzer /flowalyzer admin reset-two-factor admin
```

This turns off two-factor for the account and deletes its recovery codes.
Sign in with your password alone, then set up two-factor again on the
**Account and security** page. If two-factor is required for everyone, you
are asked to set it up right after signing in.

**Forgotten password:**

```sh
docker compose exec flowalyzer /flowalyzer admin reset-password admin
```

This sets a new random password and prints it once. Sign in with it, then
choose a new password on the **Account and security** page. If the account
also has two-factor and the codes are lost too, run `reset-two-factor` as
well.

Both commands sign the user out everywhere and are recorded in the
[audit log](audit-log.md) with **command line** as the user. They read the
same database settings as the service (`FLOWALYZER_POSTGRES_URL` and
`FLOWALYZER_POSTGRES_PASSWORD_FILE`) and never change the database schema;
if the schema is missing or out of date, start Flowalyzer once so it can
update it, then try again. Run `flowalyzer admin --help` for a summary.

The commands exit with status 0 on success, 1 on an error such as an
unknown username or a database that can't be reached, and 2 for a mistake
in the command line.

If sign-in still says to wait, that's sign-in throttling: after repeated
failures, further attempts for that username are delayed, doubling up to 15
minutes. Wait out the delay shown, or restart Flowalyzer
(`docker compose restart flowalyzer`) to clear it.
