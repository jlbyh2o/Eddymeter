# Troubleshooting

## Locked out

If you can't sign in, ask another admin to reset your password or two-factor
authentication on the **Users** page.

If **no admin can sign in**, use the `eddymeter admin` CLI on the server. Run
these commands from the directory containing `compose.yaml` while Eddymeter is
running (replace `admin` with the target username):

### Reset two-factor authentication

```sh
docker compose exec eddymeter /eddymeter admin reset-two-factor admin
```

Turns off 2FA and deletes recovery codes for the account, signing the user out
everywhere. Sign in with your password and set up 2FA again on **Account and
security**.

### Reset a forgotten password

```sh
docker compose exec eddymeter /eddymeter admin reset-password admin
```

Generates and prints a new random password once, signing the user out
everywhere. Sign in with it and choose a new password on **Account and
security**. (If 2FA is also lost, run `reset-two-factor` as well.)

Both commands are recorded in the [audit log](audit-log.md) under **command
line**.

### Sign-in throttling

After repeated failed sign-in attempts, Eddymeter delays further attempts for
that username (doubling up to 15 minutes). Wait out the timer shown, or clear
the in-memory throttle by restarting Eddymeter:

```sh
docker compose restart eddymeter
```
