# First-run setup wizard

The first time you open Eddymeter in a browser, it starts a setup wizard.
Until the first admin account exists, the wizard is the only page you can
open. It takes a few minutes and walks through everything Eddymeter needs
to show correct reports. Every choice can be changed later in **Settings**
and on the **Devices** page.

Open `https://<server>:8443/`. Eddymeter uses a self-signed certificate
until you install your own, so your browser asks you to accept it first.

## Steps

1. **Welcome.** A system check confirms that PostgreSQL and ClickHouse are
   reachable, with their versions, and shows the server's memory and the free
   disk space where Eddymeter keeps its data. It warns when the server has
   less than the 8 GiB of memory recommended, flags less than the 4 GiB
   minimum, and warns when less than 10 GiB of disk is free. Warnings don't
   stop you; a database that can't be reached does. On a new install, this
   step also offers to **restore a configuration backup** instead of
   setting up from scratch; see [Restoring a backup](#restoring-a-backup).
2. **Admin account.** Create the first admin. This signs you in, and the rest
   of the wizard runs as that admin. Add more admins and read-only viewers
   later on the **Users** page.
3. **Organization.** The organization's name and time zone. The time zone is
   suggested from your browser; reports show times in it for everyone.
4. **Collection.** The UDP ports flows are received on (2055 and 4739 for
   NetFlow and IPFIX, and 6343 for sFlow, by default) and how long flow
   records and hourly totals are kept (30 and 365 days by default). Once
   flows are arriving, for example when you come back to this step later,
   it also estimates the disk space the retention needs; see
   [Storage](settings.md#storage). See [Settings](settings.md).
5. **Reference data.** Eddymeter downloads free AS and country data
   (DB-IP Lite, which needs no account) and keeps it up to date. You can
   choose MaxMind GeoLite, IPinfo Lite, or IP2Location LITE instead, with
   your account's key or token, and test it before saving (except for
   IP2Location, whose token is checked by the first download). The step shows the download's
   progress, and says so if the source rejects the key. Without internet access, it explains what is limited: AS
   numbers, network names, and countries show as unknown, and everything
   else works.
6. **Add your first device.** The step shows this server's addresses and flow
   ports, ready-to-paste commands for MikroTik RouterOS, and general
   guidance for other devices. Then it waits for flows: a router that starts
   sending appears within seconds, and you approve it and give it a name.
   Flows from a device are discarded until it is approved.
7. **Interfaces.** Confirm the roles of the approved device's interfaces:
   **WAN** for the internet side, **LAN** for your own networks. Eddymeter
   suggests roles from interface names and traffic, and **Accept all
   suggestions** confirms them in one click. Roles decide the direction of
   traffic, so totals are only right once every interface has one; see
   [Interfaces and roles](interfaces.md). Interfaces appear about a minute
   after the device's first flows.
8. **Done.** A summary of the setup. **Finish setup** opens Eddymeter.

**Back** and **Next** move between steps. Settings steps save with their own
**Save** button; **Next** waits until unsaved changes are saved.

## Restoring a backup

Moving Eddymeter to a new server? In the **Welcome** step, select
**Restore a backup**, choose a [configuration backup](backup.md) downloaded
from **Settings → Backup & restore**, and enter its passphrase. **Check backup** shows
what the backup holds; **Restore** restores it, marks setup as finished, and
takes you to the sign-in page, where you sign in with an account from the
backup. The other steps are skipped: their settings come from the backup.

Restoring is offered only until the first admin account exists. Once you
create one, the wizard continues as usual and a backup can't be restored on
that install.

## Leaving and coming back

Your progress is saved on the server after each step. If you close the
browser or reload the page, signing in as an admin takes you back to the
step you were on. Until the wizard is finished, admins who sign in are sent
to it; viewers can't exist yet, because only an admin can create them.

## Skipping steps

**Add your first device** and **Interfaces** need a router that sends flows,
which may not be ready yet. Both have a **Skip for now** button, which says
what is missing until the step is done. You can finish the wizard after
skipping them. A banner at the top of every page then reminds admins of the
skipped steps: **Finish setup** opens the wizard at the first one, and
**Dismiss** hides the banner for good. You can also add devices on the
**Devices** page and set interface roles on each device's page at any time.

## For administrators

- The wizard's state is stored in PostgreSQL's `settings` table under the
  key `setup_wizard`: the current step, the skipped steps, and when setup
  was completed.
- Restoring a backup needs no sign-in, like creating the first admin, and
  only works until the first account exists
  (`POST /api/setup/restore/check` and `POST /api/setup/restore`; see
  [Configuration backup](backup.md#api)).
- The system check is available to anyone only until the first admin
  account exists; after that, only admins can run it
  (`GET /api/setup/system-check`).
- Memory is read from `/proc/meminfo`, which in a container shows the
  host's memory. Disk space is that of the file system holding the data
  directory (`EDDYMETER_DATA_DIR`, `/var/lib/eddymeter` by default).
  ClickHouse keeps flow data in its own volume, which may be on another
  disk; [Storage](settings.md#storage) shows the space on that disk.
