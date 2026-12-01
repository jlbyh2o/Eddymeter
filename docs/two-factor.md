# Two-factor authentication

Two-factor authentication (2FA) adds a second step to signing in: after the
password, you enter a 6-digit code from an authenticator app on your phone.
Someone who learns your password still can't sign in without the phone.

Eddymeter uses standard time-based one-time passwords (TOTP, RFC 6238), so
any authenticator app works, such as Google Authenticator, Microsoft
Authenticator, 1Password, Bitwarden, or Aegis.

## Turn it on

1. Open the user menu at the bottom of the sidebar (in the navigation menu
   on small screens) and choose **Account and security**.
2. Under **Two-factor authentication**, choose **Turn on two-factor**.
3. Scan the QR code with your authenticator app, or type the key into the
   app by hand.
4. Enter the 6-digit code the app shows and your password, and choose
   **Turn on two-factor**.
5. Save the 10 **recovery codes** somewhere safe, such as a password
   manager. They are shown only once.

Turning two-factor on signs you out of your other browsers and devices.

## Sign in

Enter your username and password as usual, then the current code from your
app. Each code works once, so if you sign in twice within the same 30
seconds, wait for the next code.

If you don't have your phone, choose **Use a recovery code** and enter one of
your recovery codes. Each recovery code works once. The account page shows
how many you have left; to get a fresh set, choose **New recovery codes…**,
which also makes the old ones stop working.

If you enter several wrong codes, further attempts are delayed for a while,
up to 15 minutes. This applies to recovery codes too.

## Turn it off

On the account page, choose **Turn off…** and enter your password. You can't
turn it off while an admin requires two-factor for everyone.

## For admins

### Reset a user's two-factor

If a user loses their phone and their recovery codes, open **Users**, open
the user's actions menu, and choose **Reset two-factor…**. The user is signed
out everywhere, then signs in with their password only and can set up
two-factor again. If two-factor is required for everyone, they must set it up
at their next sign-in. The **Two-factor** column on the Users page shows who
has it on.

Admins can't reset their own two-factor this way; they turn it off on their
account page, with their password, like everyone else.

### Require two-factor for everyone

On the **Users** page, check **Require two-factor for all users**. Users who
don't have two-factor yet are asked to set it up right after they sign in,
and can't use anything else until they do. Users who are already signed in
are asked at their next action.

You must turn on two-factor for your own account first, so turning on the
requirement can't lock you out.

### If every admin is locked out

If the only admin loses both their phone and their recovery codes, reset
their two-factor from the server. With the Docker Compose installation, run
this in the directory with Eddymeter's `compose.yaml`, replacing `admin`
with the username:

```sh
docker compose exec eddymeter /eddymeter admin reset-two-factor admin
```

The admin is signed out everywhere and can sign in with their password
alone. If two-factor is required for everyone, they are asked to set it up
again right after signing in. The reset is recorded in the
[audit log](audit-log.md). See [Troubleshooting](troubleshooting.md#locked-out)
for this and for a forgotten password.

## How the keys are protected

Each user's TOTP key is encrypted with AES-256-GCM before it is stored in
PostgreSQL. The encryption key is generated on first start and kept in the
file `secret.key` in the data directory (`EDDYMETER_DATA_DIR`, by default
`/var/lib/eddymeter`; a volume in the Docker Compose installation), so a copy
of the database alone does not reveal the keys. Recovery codes are stored
only as SHA-256 hashes.

Back up `secret.key` along with the database. If it is lost or replaced,
nobody's authenticator app works anymore: users must sign in with a recovery
code, or an admin must reset their two-factor.
