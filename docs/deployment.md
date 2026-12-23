# Install Chunkd on Linux

The official releases contain a single executable with the frontend embedded.
No Go compiler, Node.js, database server or containers are needed on the target
host. Use a Linux amd64 (x86-64) or arm64 (AArch64) host running systemd with
Bash, curl, a working CA certificate store, GNU coreutils, awk, util-linux
(flock), and the usual system-account management tools (useradd/getent).

## Install

After the first packaged release is published, download and inspect the
installer, then run it as root with the exact HTTPS browser origin:

```sh
curl -fsSL --proto '=https' --proto-redir '=https' \
  https://github.com/NLstn/chunkd/releases/latest/download/install.sh -o install.sh
less install.sh
sudo bash install.sh --origin https://chunkd.example.org
```

For convenience (this executes downloaded code as root):

```sh
curl -fsSL https://github.com/NLstn/chunkd/releases/latest/download/install.sh | sudo bash
```

Without an explicit origin the installer configures `https://localhost`.
A stable release is resolved once, then the platform-specific executable and its
checksum manifest are downloaded from the same pinned tag. The checksum guards
against a corrupt/mismatched asset, not a compromise of GitHub or the release
publisher. Only use the official repository. To choose a published stable
version, pass `--version vX.Y.Z` to the downloaded script (replace with the
actual tag).

The installer creates:

- `/usr/local/bin/chunkd` (root-owned binary)
- `/etc/systemd/system/chunkd.service` (service unit)
- `/etc/chunkd/chunkd.env` (root-owned configuration)
- `/var/lib/chunkd` (private mode 0700 application data; owned by the dedicated
  unprivileged `chunkd` system account)

It starts and enables the service on boot. The HTTP listener is
`127.0.0.1:8080`; nothing configures a firewall, opens a management port publicly
or accepts the Minecraft EULA. Existing unmanaged binaries or service units must
be migrated manually. Do not copy an old data directory over a running daemon.

## HTTPS and first-time setup

The packaged service serves both the UI and the OData API on its loopback
listener; use an HTTPS reverse proxy on the same host to expose them on a single
origin. For example, with a separately installed/configured Caddy:

```caddyfile
chunkd.example.org {
    reverse_proxy 127.0.0.1:8080
}
```

This example needs a domain pointing to the proxy, appropriate DNS/TLS and
network access. A VPN or private network is preferable to a publicly exposed
admin panel. Never expose the loopback HTTP backend directly to the internet.
The proxy must preserve the request Origin, paths and query strings and allow the
API's documented request limits. The admin panel is distinct from the Minecraft
game ports you choose; configure game network access separately.

If necessary, edit the existing configuration using
`sudoedit /etc/chunkd/chunkd.env`: set `CHUNKD_ORIGIN` to the exact HTTPS origin
(no trailing slash), keep `CHUNKD_DEV=false`, and keep the installer-managed
listener and data directory at the defaults. Then run
`sudo systemctl restart chunkd.service`. The update installer deliberately
preserves the configuration, including changes you made. It checks service
readiness via the fixed loopback listener.

When the HTTPS panel is reachable, retrieve the one-time setup token using
`sudo cat /var/lib/chunkd/setup-token` and paste it into the setup form with your
administrator credentials. Do not share the token. If setup is already completed
the file should be absent; unused tokens rotate at restart. Check
[security](security.md) and [the first-server workflow](first-server.md).

## Java

Install a trusted host Java runtime separately using your distribution or JDK
vendor's instructions. Minecraft 1.20.5–1.21.11 requires Java 21 or compatible
supported runtime; 26.1 onward requires Java 25. Chunkd detects Java on the
service PATH and can detect additional absolute Java executable paths configured
as a colon-separated `CHUNKD_JAVA_PATHS` in the environment file. Restart the
daemon after changing that file. Keep JDKs in a system-managed path such as
`/usr/lib/jvm` or `/opt`; service hardening restricts access to home directories.
The administrator must review and explicitly accept the EULA for each server.
Java and Minecraft are not downloaded by the host installer.

## Upgrade and recovery

1. Stop the service and confirm the hosted servers have shut down gracefully:
   `sudo systemctl stop chunkd.service`. This is a maintenance window.
2. While stopped, make a complete offline backup of `/var/lib/chunkd` (SQLite,
   worlds, backups and private data) and `/etc/chunkd` to a separate private
   location. Preserve ownership/modes and verify that the backup is complete.
3. Download and inspect the installer for the desired release. Run it again
   with the selected version (or latest stable). Existing configuration and
   data are preserved, and installing an identical binary does not restart an
   already active service. The installer will start and enable the daemon.
4. Verify `systemctl status chunkd.service`, `journalctl -u chunkd.service`,
   sign-in and your servers in the HTTPS panel. Restart game servers as needed.

A replaced binary is retained at `/usr/local/bin/chunkd.previous`. If the
installer detects startup failure it stops/disables the service and restores
the previous binary if available, without attempting to run it against a
potentially migrated database. Investigate logs first. Rollback across schema
changes requires the matching offline data backup and old binary; do not start a
downgrade against an unverified schema. Restore the backup only deliberately
while stopped, preserving any newer data separately. Updates are manual and
there is no automatic data rollback.

To remove the daemon while preserving all data and configuration:

```sh
sudo systemctl disable --now chunkd.service
sudo rm /etc/systemd/system/chunkd.service /usr/local/bin/chunkd
sudo rm -f /usr/local/bin/chunkd.previous
sudo systemctl daemon-reload
```

The account, private configuration, worlds, archived worlds, backups and
database remain on disk. Keep them if you plan to reinstall; independently
back up and deliberately remove them only if you intend permanent deletion.
Remove any independently configured reverse proxy or game port mappings
separately. Do not remove the service account while retaining these data files.

## Troubleshooting

```sh
sudo systemctl status chunkd.service
sudo journalctl -u chunkd.service -n 100 --no-pager
```

Check for an occupied port 8080, a mismatched HTTPS origin, Java not available
to the service account, or an inaccessible data directory. Configuration must
remain root-owned and private. Use a direct Java executable as described in
[security](security.md).

## World backup storage

By default Chunkd stores archives under `CHUNKD_DATA_DIR/servers/.backups/<server-id>`.
To use a separate disk, mount it first, create a dedicated private directory owned by
the Chunkd service account, and create its empty marker file `.chunkd-backup-root`.
Set `CHUNKD_BACKUP_DIR` to that existing absolute directory in the environment file.
For a systemd deployment add a service drop-in containing
`[Service]` and `ReadWritePaths=/your/dedicated/backup-directory` on separate lines;
do not weaken the rest of the sandbox. Configure the mount to be available before
the service starts (e.g. `RequiresMountsFor=/your/dedicated/backup-directory` in
the unit's `[Unit]` section). The marker must exist on the mounted filesystem,
not the underlying mount point. An unavailable marked directory produces an error
rather than falling back to another disk.

Changing paths is an offline migration: stop Chunkd, copy the existing per-server
directories into the new marked root preserving names and permissions, verify
archives, change the environment and systemd configuration, then restart and
verify the backup list before removing any old copy. The path is displayed in
the server's Backups panel. Don't point multiple services at the same backup root.

The default archive limit is 64 GiB and the expanded archive limit is 256 GiB
(`CHUNKD_BACKUP_ARCHIVE_BYTES`, `CHUNKD_BACKUP_EXPANDED_BYTES`, positive byte counts).
Chunkd checks available disk space and retains a small reserve. Leave enough
space for a new independent archive before old backups can be deleted, and for
a full staged restore alongside the existing world. Archive validation checks
entry counts, file paths and combined expanded size. A stopped server is required.

Set a per-server quota in the Backups panel (0 means unlimited). Once a new
archive has been written, synced and verified, oldest completed archives for
that server are pruned. Each active browser transfer has its own lease. Incomplete downloads are protected for ten minutes after their latest chunk; a completed transfer releases its lease; a new archive that would exceed quota despite safe
pruning is rejected before publication. Changing quota does not immediately
delete any backup. A failed operation does not replace the current world or erase
its previous recovery points. A retained displaced world is not part of this
archive quota; inspect and remove it manually only when verified no longer needed.

Backup and restore jobs are serialized across all servers to avoid disk-capacity overcommit by Chunkd. They have a 24-hour upper time bound and can be cancelled from
the active operation panel. Cancellation is cooperative; once a complete restore
has been atomically exchanged, the completed restore is retained. An abrupt daemon
exit may leave an unpublished temporary archive, cleaned on the next backup, or a
staging/recovery directory. Never automatically delete restore directories on
restart because they may be the only retained pre-restore world. Large optional
browser downloads use direct file saving on supporting browsers; otherwise
downloads above 256 MiB are not offered (the actual backup stays on disk).
