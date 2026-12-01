# Two-factor authentication

Two-factor authentication (2FA) requires a 6-digit code from an authenticator
app (standard TOTP, RFC 6238) after your password. Any TOTP app works—such as
Google Authenticator, Microsoft Authenticator, 1Password, Bitwarden, or Aegis.

## Turn it on

1. Open your user menu at the bottom of the sidebar and select **Account and
   security**.
2. Click **Turn on two-factor**.
3. Scan the QR code with your authenticator app (or enter the key manually).
4. Enter the 6-digit code and your password to confirm.
5. Save the **10 recovery codes** somewhere safe (such as a password manager).
   They are shown only once.

Enabling 2FA signs you out of other active browser sessions.

## Signing in and recovery codes

Enter your password, then the current 6-digit code from your app (each code is
single-use). If you don't have your phone, click **Use a recovery code** and
enter one of your saved codes. You can generate a fresh set anytime from
**Account and security** (which invalidates any remaining old codes).

Repeated wrong codes trigger exponential sign-in delays up to 15 minutes.

To turn 2FA off, open **Account and security**, click **Turn off…**, and enter
your password (disabled if an admin requires 2FA for all users).

## Admin controls

- **Require 2FA for everyone:** On the **Users** page, check **Require
  two-factor for all users**. You must enable 2FA on your own account first so
  you cannot lock yourself out. Users without 2FA are prompted to enroll on
  their next sign-in or action.
- **Reset a user's 2FA:** If a user loses both their phone and recovery codes,
  open **Users**, open their actions menu, and click **Reset two-factor…**.
  They are signed out everywhere and can sign in with their password to set up
  2FA again.
- **All admins locked out?** Reset 2FA from the server CLI:

  ```sh
  docker compose exec eddymeter /eddymeter admin reset-two-factor admin
  ```

  See [Troubleshooting](troubleshooting.md#locked-out) for full recovery steps.

> **Key storage:** TOTP secrets are encrypted with AES-256-GCM using
> `secret.key` (in the `eddymeter-data` volume), and recovery codes are stored
> as SHA-256 hashes. Keep `secret.key` backed up—if it is lost, users must
> sign in with a recovery code or have an admin reset their 2FA.
