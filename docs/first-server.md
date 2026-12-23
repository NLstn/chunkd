# First Minecraft server

## Prepare the host

Use a Linux host with sufficient free RAM/disk and an installed Java runtime.
Chunkd supports release versions from 1.20.5 onward in this batch. It reads the
release's Java requirement from Mojang metadata; the baseline is Java 21 for
1.20.5–1.21.11 and Java 25 for 26.1 onward. Paper builds must be stable.

Put `java` on PATH, set JAVA_HOME, or set CHUNKD_JAVA_PATHS to additional absolute
Java executable paths (colon separated on Linux, semicolon on Windows). The UI
shows successfully detected paths/versions. Chunkd never installs Java for you.

The daemon needs outbound HTTPS to Mojang/Paper metadata and artifact hosts. The
current [Paper download-service contract](https://docs.papermc.io/misc/downloads-service/)
uses Fill v3; Chunkd sends an identifying User-Agent and checks published hashes.
See [Paper's Java requirements](https://docs.papermc.io/paper/getting-started/)
and the [official Minecraft server page](https://www.minecraft.net/en-us/download/server).

## Create and run

1. Start Chunkd and sign in as the local administrator.
2. Choose **Create server**, enter a name, choose Vanilla or Paper, a release
   version and detected Java runtime, maximum memory and an unprivileged port.
   Changing software refreshes its verified release list, including stable Paper
   builds only. The compatible Java runtime is preselected using official release
   metadata; select another compatible runtime if desired.
   The form suggests the first unassigned port in the displayed list starting
   at 25565; Chunkd rejects ports assigned to another
   server record. Check external processes/firewall configuration separately.
3. Read the linked Minecraft EULA. Check acceptance only if you agree, then
   choose **Install server**. This queues an asynchronous job; it does not start
   Java or automatically accept terms on your behalf.
4. Follow the server’s status and Recent operations (including stage and outcome), and open its details page. Installation validates metadata, downloads/verifies a JAR
   into a private staging directory, writes eula.txt and server.properties, and
   promotes the directory to `data/servers/<ID>/`. A completed install is Stopped.
5. Choose **Start**. The Start job reports process launch; the server changes
   from Starting to Running when Minecraft emits its readiness message. Large
   first-world generation can take time. Failures appear in server/job messages.
6. Join from a matching Minecraft Java client using the host's IP/hostname and
   the configured port. Use `localhost:<port>` only when the game client runs on
   the same host. Chunkd does not open firewall ports or configure your router.
7. **Stop** sends `stop` to stdin and waits up to 30 seconds before terminating
   an unresponsive owned process. **Restart** waits for the old process to exit
   before launching a replacement.

Failed installations have a Retry installation control. The selected release
and runtime remain unchanged. Never overwrite an existing server directory to
repair an interrupted promotion: preserve its contents for operator inspection.

## Lifecycle and recovery limits

States are Installing, Stopped, Starting, Running, Stopping, Crashed, Failed and
Unknown. Jobs are Queued, Running, Succeeded or Failed. Conflicting operations
are refused for the same server. Independent servers can run concurrently.
Open a server’s details for
CPU/memory/uptime, console logs and commands, and common server.properties settings.
Stop the server before changing settings; changes apply on the next start.
Logs retain the latest 64 KiB through process exit, until the next start or daemon
restart. CPU and resident memory are available on Linux for owned processes only;
the first CPU sample and unavailable values display as unavailable.

**Players online** uses Minecraft's Server List Ping on `127.0.0.1` and the
server's game port. A count of 0 means the server reported no players.
If status is disabled, the port is unreachable over loopback, or the server
omits the count, the panel shows **Unavailable**. Query and RCON can stay off.

## After a daemon crash

Normal shutdown attempts to stop every owned server. After a crash, restart
Chunkd. Interrupted jobs are marked Failed. If the original Linux directory
lock is free, the server returns to **Stopped**. Start it manually when ready.

For **Unknown**, open the server details and read the recovery message:

1. If the directory is locked, check the Java process on the host. Verify its
   working directory, executable and command line. Never identify or signal
   a process solely by the displayed PID; it may have been reused.
2. If the previous server is still running, arrange a safe shutdown on the
   host. Chunkd cannot reconnect its console after losing the original pipes.
3. Choose **Recheck server lock**. This only rechecks the directory. Once
   the original lock is free, the server returns to Stopped.

If permissions changed, restore access before rechecking. A replaced directory
or a launch from before the recovery migration may require offline recovery.
Stop Chunkd, back up the data directory, and verify that no process is using
the original or current server directory. Only then reset that server's
`state` to `Stopped`, `pid` to `0`, and `launch_directory` and `last_error` to
empty strings in SQLite. Do not reset records when ownership remains uncertain.

## Verification

Automated tests exercise checksum-verified fixture downloads, native-process
parallel-start protection, crash/forced-stop handling, job persistence and the
authenticated OData workflow. CI also compiles a small local Java fixture into
a JAR and verifies real JVM launch/readiness/graceful stop under the race detector.
Two concurrent fixture JVMs exercise distinct game ports, settings, status replies,
logs and commands while one server restarts and stops.
It does not download/start Minecraft or consent to its EULA.

Before deploying for players, perform this manual check on a disposable Linux host:

1. Install Vanilla and Paper on distinct ports. Set different server messages
   while stopped, then start both. Verify each message in the client's server list.
2. Join each with a matching client. Check that the selected server's player
   count rises and falls after joining and leaving, independently of the other.
3. Stay connected to Paper. Send `say Vanilla test` to Vanilla and verify
   that only its console receives it. Restart Vanilla, then stop it. Confirm
   Paper keeps the same PID and the client stays connected.

## Editing or removing a server

From Overview, stopped, crashed or failed servers can be renamed, assigned a
different detected compatible Java executable, memory limit and unused port.
Chunkd stores the assigned port in SQLite and writes it into server.properties
before launching the next process (installation retry uses the updated values).
Comments, line endings and unrelated properties are preserved; properties with
escaped keys or line continuations require review on the host before launch.

Remove server requires typing its current name. This unregisters the server
and releases its port; an existing world directory is moved to
`data/servers/.removed-<ID>/`. This intentionally preserves data and disk space
is not reclaimed automatically. Backups and job history are kept. To inspect or
recover a removed world, stop Chunkd, copy the retained directory to a separate
safe location, and use the contents as a host-managed recovery copy; do not
overwrite a live managed directory. After confirming no process uses the
archive and verifying an independent backup, an operator may permanently
remove that archive from the host. A restart restores a staged removal if the
database row still exists, preventing an interrupted removal from stranding a
registered world. Linux directory locks must be available to edit or unregister
a server with an existing directory.

## Files and manual world backups

With the server **Stopped**, the Files tab can browse directories, create folders,
upload/download files (64 MiB per file, 256 KiB chunks), rename regular files, explicitly confirm permanent file removal, and edit UTF-8 text up to
1 MiB. The managed server.jar, eula.txt and server.properties may be downloaded but
not modified through the raw file manager. New uploads never implicitly replace
existing files; rename does not replace existing targets, and the editor refuses to overwrite a file modified since opening. Create a backup before permanent removal.

The Backups tab creates a ZIP of world/plugin files while stopped, using a tracked
job. Archives are limited to 256 MiB compressed, 2 GiB unpacked and 100,000 entries.
Download works in bounded chunks. Backup artifacts live under
`data/servers/.backups/<ID>/`, outside the server's own directory. Managed
installation and host settings are intentionally not rolled back; the verified
server JAR, EULA and current server.properties are preserved. Filesystem operations
require Linux. Links and special files are not included; a backup encountering
them fails rather than silently skipping world data.

Restore requires confirmation and stages a complete validated world tree before
atomically swapping it on Linux. The displaced tree remains under
`data/servers/.restore-<ID>-*` for offline operator recovery; inspect and remove it
manually only once you have independently validated the restored world. Keep
sufficient free disk for staging and retained worlds. Backups are local; download
a copy to independent storage for actual host-loss protection. Backup files are retained outside the server directory even when a server record is removed; download wanted archives before removing that server, since the deleted record is no longer accessible from its admin page.
