# Operations

How to install, run, back up, upgrade and watch an Aruma server. If you are about to depend on one, read [Before you rely on a server](production.md) first: it is the checklist, and this page has the details.

- [Docker](#docker) and the [prebuilt binaries](#prebuilt-binaries)
- [The reverse proxy](#the-reverse-proxy): TLS, Caddy and nginx
- [Backup and restore](#backup-and-restore): by hand, every night, and the drill
- [Upgrade and roll back](#upgrade-and-roll-back)
- [Monitoring](#monitoring): health checks, log lines, metrics and alerts
- [Realtime Database](#realtime-database): its own hosts, certificates and capacity

## Docker

`compose.yaml` at the root of the repository runs two containers: `db` (the official `postgres:18` image) and `aruma` (built from the `Dockerfile`). [Getting started](../getting-started.md#with-docker) shows the first start.

| What | Where |
|---|---|
| Database files | the `pgdata` volume |
| Storage objects | the `storage` volume, mounted at `/var/lib/aruma/storage` |
| Secrets | `.env` next to `compose.yaml`: `ARUMA_MASTER_KEY` and `POSTGRES_PASSWORD` |
| Optional settings in `.env` | `ARUMA_PORT` (default 8080), `ARUMA_PUBLIC_URL`, `ARUMA_VERSION` (the version the image reports, `dev` when unset) |
| Every other setting | `environment:` in `compose.override.yaml`, below |

The image runs as user `aruma` (uid 10001), applies pending migrations before `serve`, and reports its health from `/console/v1/status`. It holds the PostgreSQL 18 client tools, so backups use a `pg_dump` that is not older than the server.

**Other settings.** `compose.yaml` passes only the variables it names, so any other `ARUMA_*` setting from [configuration](../reference/configuration.md) does nothing in `.env` alone. Put it in a file of your own, `compose.override.yaml` next to `compose.yaml`. Compose reads it by itself, and an upgrade does not touch it. For a server behind a proxy on the same machine:

```yaml
services:
  aruma:
    environment:
      ARUMA_TRUSTED_PROXIES: 172.18.0.1     # the address the proxy's requests come from, see below
      ARUMA_RTDB_DOMAIN: rtdb.example.com   # the Realtime Database's hosts
      ARUMA_METRICS_LISTEN: 0.0.0.0:9464    # inside the container; published to this machine only
    ports:
      - "127.0.0.1:9464:9464"
```

Run `docker compose up -d` after a change.

**The proxy's address.** The port is bound to `127.0.0.1`, so other machines reach Aruma only through a [reverse proxy](#the-reverse-proxy). A proxy on the same machine does not reach the container from `127.0.0.1`: the server sees the Docker network's gateway, the `client_ip` of the `request` lines in `docker compose logs aruma` (often `172.18.0.1`). That is the address to list in `ARUMA_TRUSTED_PROXIES`.

**Open files.** The `compose.yaml` asks for 65536 open files (`ulimits`). A Docker whose own limit is lower (rootless Docker, some containers and virtual servers) refuses to start the container with `error setting rlimit type 7: operation not permitted`; lower `nofile` under `ulimits:` to that limit (`ulimit -Hn` shows it).

To back up, restore or upgrade this installation, see [Backup and restore](#backup-and-restore) and [Upgrade and roll back](#upgrade-and-roll-back).

## Prebuilt binaries

Each [release](https://github.com/arumadev/aruma/releases) has one archive per system, `aruma_<version>_<os>_<arch>`, for Linux and macOS (`.tar.gz`) and Windows (`.zip`) on amd64 and arm64. The binaries are static: they need no other library, only a PostgreSQL 18 to connect to, and the PostgreSQL 18 client tools (`pg_dump` and `pg_restore`) on `PATH` or in `ARUMA_PG_BIN` for `aruma backup` and `aruma restore`.

**Check what you downloaded.** `checksums.txt` lists the SHA-256 of every archive, and each archive has a build attestation that proves it was built by this repository's release workflow:

```bash
grep aruma_0.5.1_linux_amd64 checksums.txt | sha256sum --check     # macOS: shasum -a 256 --check
gh attestation verify aruma_0.5.1_linux_amd64.tar.gz --repo arumadev/aruma
```

**Not signed by Apple or Microsoft.** macOS blocks a binary downloaded with a browser until you allow it: `xattr -d com.apple.quarantine aruma arumactl`, or System Settings, Privacy & Security, Open Anyway. Windows SmartScreen may show "Windows protected your PC"; choose More info, then Run anyway. Files fetched with `curl` are not marked on macOS. Docker avoids both.

**Run it as a service.** On Linux with systemd, put the configuration in `/etc/aruma/aruma.yaml` (it holds the master key, so give it to the `aruma` user with mode 600), run `aruma --config /etc/aruma/aruma.yaml migrate up` once, and use a unit such as:

```ini
# /etc/systemd/system/aruma.service
[Unit]
Description=Aruma
Wants=network-online.target
After=network-online.target postgresql.service
RequiresMountsFor=/var/lib/aruma/storage
StartLimitIntervalSec=0

[Service]
User=aruma
ExecStart=/usr/local/bin/aruma --config /etc/aruma/aruma.yaml serve
Restart=on-failure
RestartSec=5
TimeoutStopSec=40
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
```

`--config` goes before the command. `RequiresMountsFor` names `storage.data_dir`; leave it out without Storage. `TimeoutStopSec` lets requests in flight finish and the writers drain, up to about 30 seconds.

**Windows.** The server, Auth, the Realtime Database and the Document Database run. Cloud Storage does not start on Windows, because it needs the file locks and disk calls Aruma implements for Linux and macOS. Use Docker or WSL for Storage.

To back up, restore or upgrade, see [Backup and restore](#backup-and-restore) and [Upgrade and roll back](#upgrade-and-roll-back).

## The reverse proxy

Aruma speaks plain HTTP on one port and expects a proxy in front of it for TLS. Whatever proxy you use:

- **Set `public_url`** (`ARUMA_PUBLIC_URL`) to the proxy's `https://` address, without a path.
- **List the proxy in `trusted_proxies`** (`ARUMA_TRUSTED_PROXIES`). Aruma believes `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto` only from those addresses. Without it, every client seems to come from the proxy's address, so the per-address limits (`rtdb.limits.connections_per_ip`, 500 by default, and the rate limits of the token, console and Auth endpoints) apply to all your users together, and the Document Database refuses the Admin SDKs' credentials.
- **Speak HTTP/2 without TLS (h2c) to Aruma for gRPC.** Firestore on Android and iOS and the Admin SDKs use gRPC. Through a proxy that falls back to HTTP/1.1, single reads and writes may work while listeners hang.
- **Keep the `Host` header, pass WebSocket upgrades and allow at least 60 seconds of idle time** for the [Realtime Database](#4-proxies-keep-the-host).
- **Do not cap request bodies** below your largest upload to Cloud Storage.

### Caddy

Caddy gets and renews the certificates by itself. This file serves every Aruma service, with the Realtime Database under `rtdb.domain` (leave out its two blocks when you do not use it):

```caddyfile
{
	on_demand_tls {
		ask http://127.0.0.1:9464/rtdb/tls-ask
	}
}

aruma.example.com {
	reverse_proxy 127.0.0.1:8080 {
		transport http {
			versions h2c 2
		}
	}
}

*.rtdb.example.com {
	tls {
		on_demand
	}
	reverse_proxy 127.0.0.1:8080
}
```

The database hosts must not have the `versions h2c 2` line: Caddy cannot carry a WebSocket over h2c, and the connection fails with 502. For the same reason this file does not serve the Realtime Database's development form (`?ns=` on `public_url`); set `rtdb.domain`.

### nginx

nginx needs a certificate that names `aruma.example.com` and `*.rtdb.example.com`, and version 1.25.1 or newer for `http2 on`:

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl;
    http2 on;
    server_name aruma.example.com *.rtdb.example.com;
    ssl_certificate     /etc/nginx/aruma.crt;
    ssl_certificate_key /etc/nginx/aruma.key;
    client_max_body_size 0;              # Aruma has its own limits; nginx's default is 1 MB

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_request_buffering off;
        proxy_buffering off;             # Firestore's web listeners are long streamed answers
        proxy_read_timeout 120s;
        proxy_send_timeout 120s;
    }

    # Firestore's gRPC calls: /google.firestore.v1.Firestore/Listen, but not .../Listen/channel,
    # which is the web SDK's and goes through the block above.
    location ~ ^/google\.firestore\.[A-Za-z0-9.]+/[A-Za-z]+$ {
        grpc_pass grpc://127.0.0.1:8080;
        grpc_set_header Host $host;
        grpc_set_header X-Forwarded-For $remote_addr;
        grpc_set_header X-Forwarded-Proto $scheme;
        grpc_read_timeout 1h;
        grpc_send_timeout 1h;
    }
}
```

### Check the proxy

```sh
curl -s https://aruma.example.com/readyz                                     # {"status":"ok"}
docker compose logs aruma | grep '"msg":"request"' | tail -1                 # client_ip is your address, not the proxy's
```

Then listen to a document with an Admin SDK or a phone, and open the Realtime Database from a web page. Those two are what a wrong proxy breaks.

## Backup and restore

**What you can lose.** A backup holds the moment it was taken. If the disk dies, everything written after the last backup that left the machine is lost: accounts, documents, files, all of it. Aruma does not schedule backups, copy them anywhere or stream changes to a second machine; you do that, and how often you do it is how much you accept to lose.

One command writes both halves, which belong together: the dump of the database, and an archive of the Storage files that dump names. The server may run.

### Back up with Docker

```bash
docker compose exec aruma aruma backup --out /tmp/aruma.dump --storage-out /tmp/aruma-storage.tar.gz
docker compose cp aruma:/tmp/aruma.dump ./aruma-$(date +%F).dump
docker compose cp aruma:/tmp/aruma-storage.tar.gz ./aruma-storage-$(date +%F).tar.gz
docker compose exec aruma rm /tmp/aruma.dump /tmp/aruma-storage.tar.gz
```

- Keep `.env` too, but apart from the backup: the backup is useless without `ARUMA_MASTER_KEY`, and the two together give access to everything.
- The archive is as large as the stored objects, and is written inside the container first. For a large Storage, add a volume for backups to the `aruma` service and write there.
- Do not copy the `storage` volume yourself (`tar`, a disk snapshot) while the server runs: Aruma deletes the file of an overwritten or deleted object one minute later (`ARUMA_STORAGE_GC_GRACE`), so a copy that ends after the dump can miss files the dump still names, and the restored objects answer 503. `--storage-out` holds those deletions while it runs and copies exactly the files of the dump's snapshot.

### Back up with the binary

The commands read `database_url` and `storage.data_dir` from the configuration file (`--config`, before the command) or the environment. A database URL with `pool_max_conns` works for them too.

```bash
aruma backup --out aruma.dump --storage-out aruma-storage.tar.gz   # without Storage, leave --storage-out out
```

### Every night, off the machine

This script for the Docker installation backs up, copies the files to another machine with `rsync`, and deletes local copies older than 14 days. It deletes nothing on the other machine; set a retention there. Save it as `/usr/local/bin/aruma-backup`, change the four settings, and make it executable:

```sh
#!/bin/sh
# Backs up the Docker installation in $dir, keeps $days days here, and copies the files to $offsite.
set -eu
umask 077
dir=/opt/aruma                              # your checkout, with compose.yaml and .env
dest=/var/backups/aruma
days=14
offsite=backup@backup.example.com:aruma/    # anything rsync can write to

cd "$dir"
mkdir -p "$dest"
stamp=$(date +%Y%m%d-%H%M%S)
inside() { docker compose exec -T aruma "$@"; }
trap 'inside rm -f /tmp/aruma.dump /tmp/aruma-storage.tar.gz; rm -f "$dest"/*.part' EXIT

inside aruma backup --out /tmp/aruma.dump --storage-out /tmp/aruma-storage.tar.gz
docker compose cp aruma:/tmp/aruma.dump "$dest/aruma-$stamp.dump.part"
docker compose cp aruma:/tmp/aruma-storage.tar.gz "$dest/aruma-storage-$stamp.tar.gz.part"
mv "$dest/aruma-storage-$stamp.tar.gz.part" "$dest/aruma-storage-$stamp.tar.gz"
mv "$dest/aruma-$stamp.dump.part" "$dest/aruma-$stamp.dump"

rsync -a "$dest/" "$offsite"
find "$dest" -type f -mtime "+$days" -delete
touch "$dest/last-success"
```

With cron, one line in `/etc/cron.d/aruma-backup` runs it at 03:17:

```
17 3 * * * root /usr/local/bin/aruma-backup >> /var/log/aruma-backup.log 2>&1
```

Or with systemd, two files in `/etc/systemd/system/`, then `systemctl enable --now aruma-backup.timer`:

```ini
# aruma-backup.service
[Unit]
Description=Back up Aruma
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=oneshot
ExecStart=/usr/local/bin/aruma-backup
```

```ini
# aruma-backup.timer
[Unit]
Description=Back up Aruma every night

[Timer]
OnCalendar=*-*-* 03:17:00
Persistent=true

[Install]
WantedBy=timers.target
```

The script stops with an error when a step fails, and then does not touch `last-success`. Watch the age of that file: `find /var/backups/aruma/last-success -mmin -1560 | grep -q .` fails when the last good backup is more than 26 hours old.

**PostgreSQL's own tools.** Continuous archiving of the write-ahead log (WAL) can bring the database back to a later moment than the last dump. Aruma does not set it up, and it is not tested with Aruma. It also covers the database only: the Storage files must come from the same moment, or the database names files that are not there.

### Restore

Restore with the same `ARUMA_MASTER_KEY`, into this installation or a new one (with Docker, `docker compose up -d` once, so the database and the volumes exist). The server must be stopped: `aruma restore` refuses while a server is connected to the database.

With Docker, the backup files are readable by their owner only, so the restore runs as root:

```bash
docker compose stop aruma
docker compose run --rm --no-deps --user root -v "$PWD":/backup aruma restore --in /backup/aruma-2026-11-23.dump --yes
docker run --rm -v aruma_storage:/data -v "$PWD":/backup alpine \
  sh -c 'find /data -mindepth 1 -delete && tar -xzf /backup/aruma-storage-2026-11-23.tar.gz -C /data'
docker compose start aruma
```

With the binary, stop the server, restore the database, put the files in an empty `data_dir`, and start:

```bash
aruma restore --in aruma.dump --yes
tar -xzf aruma-storage.tar.gz -C /var/lib/aruma/storage            # storage.data_dir, empty
```

Extract the archive as the user the server runs as, or give that user the files afterwards (`chown -R`).

What the restore brings back is the backup's moment, for everything:

- Users sign in with the passwords they had then. Sessions begun after the backup are gone: their refresh tokens are refused and those users sign in again. Anything revoked, disabled or changed after the backup (a password, a disabled user, a revoked session, a deleted service account key) is as it was before, so repeat it.
- ID tokens and service account keys issued before the backup keep working; the signing keys are in the database.
- Document Database listeners resume: a client whose cache holds documents the backup does not is told so (an existence filter mismatch) and reads the query again.
- A database restored next to an empty or foreign `storage` volume does not start, and its log says which directory it expects.

### Rehearse it

Restoring a backup shows that it works and how long it takes. This drill does it in a second, temporary installation beside the running one, from the same checkout and `.env`, on port 8081:

```bash
export COMPOSE_PROJECT_NAME=aruma-drill ARUMA_PORT=8081 ARUMA_PUBLIC_URL=http://localhost:8081
docker compose up -d --wait
docker compose stop aruma
docker compose run --rm --no-deps --user root -v "$PWD":/backup aruma restore --in /backup/aruma-2026-11-23.dump --yes
docker run --rm -v aruma-drill_storage:/data -v "$PWD":/backup alpine \
  sh -c 'find /data -mindepth 1 -delete && tar -xzf /backup/aruma-storage-2026-11-23.tar.gz -C /data'
docker compose up -d --wait
curl -s http://localhost:8081/readyz          # {"status":"ok"}
```

- Sign in at <http://localhost:8081> with your usual account. Compare the number of users and a few documents with the live server, and open a file.
- If `compose.override.yaml` publishes a port (9464 above), move the file aside for the drill, or the port is taken twice.
- The bucket of a project is `<project_id>.<project_domain>`, so in the drill it ends in `.localhost`.
- The copy holds your users' data and can send the emails that were still waiting in the backup. Do not leave it running.

Remove it, volumes included. Keep `-p aruma-drill` in the command: without a project name it would delete the live server's data.

```bash
docker compose -p aruma-drill down --volumes
unset COMPOSE_PROJECT_NAME ARUMA_PORT ARUMA_PUBLIC_URL
```

### The master key

- With another `ARUMA_MASTER_KEY` the server does not start: it tries the signing keys in the database, and its log says that `ARUMA_MASTER_KEY` opens none of them. Nothing was changed; put the right key back and start it. A database in which no project has issued a token yet holds nothing to try, so it starts with any key.
- Releases up to v0.5.1 did start with a wrong key. A project that issued its first token, or saved a provider or SMTP secret, at that time keeps it encrypted with that key. The server starts with the right key, and may log `some signing keys were encrypted with another master key`: rotate the project's signing keys twice with emergency rotation (Authentication, Settings), which replaces the active key and its successor, and enter the secrets again.
- If the key is lost for good, what it encrypted is lost too: Google, Apple and SMTP secrets, and every file that has a download link, which includes the files apps upload. Users with their passwords, the Realtime Database and the Document Database can still be served under a new key. Stop the server, back up the database, delete the signing keys (`docker compose exec db psql -U aruma aruma -c 'DELETE FROM auth.signing_keys'`) and start. Every project makes new ones; users and console accounts sign in again, and CLI tokens are created again.

## Upgrade and roll back

The server is down while it is replaced: one process owns the data, so there is no upgrade without a stop.

1. Read the release's section in the [changelog](../CHANGELOG.md), and its upgrade steps if it has them. CI upgrades a filled server from v0.5.0 and from v0.4.0 and compares the data. From an older release, or across several, rehearse the upgrade on a restored copy first.
2. **Back up**, and copy the backup off the machine.
3. Replace the server.

With Docker, check out the new tag and rebuild. The old server runs until the last command. Migrations run when the new one starts. `docker compose up -d` stops the old container before it starts the new one, which is what an upgrade from 0.4 needs (see [Realtime Database instance](../reference/configuration.md#realtime-database-instance)).

```bash
git fetch --tags && git checkout v0.5.1      # the version you are moving to
docker compose build
docker compose up -d --wait
```

With the binary, stop the old one, then with the new one:

```bash
aruma migrate up && aruma serve
```

4. Check `curl -s https://aruma.example.com/readyz`, the first lines of the log, and one sign-in from your app.

### When an upgrade fails

- **The new version does not start.** Its log ends with one line that says why. If it stopped before the migration, go back to the old version and it runs as before.
- **The migration ran and you want the old version back.** Migrations only go forward. The old binary then refuses to start with `database schema is newer than this binary`, and changes nothing. Any release may carry a migration, a patch release included. Restore the backup from step 2 with the old version; what was written after that backup is lost.

```bash
git checkout v0.5.0                          # the version you came from
docker compose build aruma
docker compose stop aruma                    # then restore, as above, and start
```

## Monitoring

### Health checks

| Address | Answers | Use it for |
|---|---|---|
| `/healthz` | 200 while the process runs, whatever the database does | is the process alive |
| `/readyz` | 200 when the server can serve; 503 with a `reason` otherwise: `database` (PostgreSQL does not answer), `rtdb-instance` or `documents-instance` (another process holds the lock), `schema` (migrations are pending) | the check of a load balancer, and an uptime check from another machine |

Check `/readyz` from outside, through the proxy: that covers DNS, the certificate and the proxy too. Neither address proves that a write reaches a listener. For that, run a small client of your own that writes a value and waits for it on `onSnapshot` or `onValue`.

### Log lines that matter

The log is one JSON object per line on standard output, with `level` and `msg`. `ERROR` is always worth reading. The ones to know:

| `msg` | Level | What it means |
|---|---|---|
| `internal error`, `panic` | ERROR | A request answered 500. `request_id` is the `X-Request-Id` header the client got. Please [report it](https://github.com/arumadev/aruma/issues) |
| `readiness: database unreachable` | WARN | PostgreSQL does not answer |
| `rtdb: lost the single-instance lock; …`, `documents: lost the single-instance lock; …` | ERROR | The connection to PostgreSQL ended, in a restart for example. `took the single-instance lock` follows once it is back |
| `rtdb: another Aruma instance serves rtdb on this Postgres database; …` | ERROR | A second process runs on the same database |
| `storage: waiting for the data directory's lock, …` | WARN | A second process, or an old one that has not stopped, holds `data_dir`. This one opens its port once the lock is free |
| `database pool: Postgres's max_connections leaves fewer connections …` | WARN | See [capacity](#6-capacity-descriptors-and-the-database-pool) |
| `storage: sweep: an object's file is missing` | ERROR | A file is gone from `data_dir`: restore it from a backup |
| `storage: Postgres runs with fsync off; …` | WARN | A crash may lose confirmed writes. Set `fsync = on` |
| `rejected a credential sent without TLS` | WARN | An Admin SDK reached the Document Database without TLS, or through a proxy that is not in `trusted_proxies` |
| `… X-Forwarded-For from a peer that is not a trusted proxy …` | WARN | The proxy is missing from `trusted_proxies` |
| `auth mail delivery failed` | WARN | An Auth email did not go out; `abandoned: true` means it will not be tried again |
| `login failed` | INFO | A failed console sign-in, with the address |
| `documents: stream limit reached` | WARN | A client met one of `documents.limits` |

### Metrics

`/metrics` is on `metrics_listen` (`127.0.0.1:9464`), never on the public port, in the Prometheus format. A series with labels appears after its first event.

| Metric | What it says |
|---|---|
| `aruma_http_requests_total{area,method,code}` | Requests by area: `auth`, `console`, `mgmt`, `oauth`, `rtdb`, `storage`, `gcs`, `documents` (REST and the web SDK), `health`, `static`. The code that matters is 503, the database out of reach, and 500, a fault |
| `aruma_http_request_duration_seconds{area}` | Their latency. In `rtdb` and `documents` it includes WebSockets and streams, which last as long as the client stays |
| `documents_rpcs_total{method,code}`, `documents_rpc_duration_seconds{method}` | The Document Database's gRPC calls, with gRPC's codes (`OK`, `UNAVAILABLE`, `ABORTED`) |
| `documents_stream_overflows_total{limit}`, `documents_stream_closes_total{reason}` | Stream limits reached, and streams the server closed |
| `documents_txn_*` | Transactions: waits and timeouts for locks, conflicts, refusals at the caps |
| `documents_query_unplanned_total` | Queries served by reading the whole collection |
| `documents_lock_violation_total`, `documents_query_recheck_mismatch_total` | Internal checks that must stay 0 |
| `aruma_storage_rejections_total{reason}` | Uploads refused: `quota` (the project's), `anonymous_quota`, `disk` (`min_free_bytes`), `start_rate`, `too_many_uploads` |
| `aruma_storage_bytes_total`, `_upload_sessions`, `_staging_bytes`, `_gc_queue`, `_gc_oldest_seconds` | Bytes served and received, uploads in progress, and files waiting to be deleted |
| `aruma_storage_sweep_reported_total{kind}` | `row_without_file` is a lost file; `file_without_row` only takes space |
| `aruma_housekeeping_purged_rows_total{table}` | Rows deleted by [retention](../reference/configuration.md#retention) |
| `process_open_fds`, `process_max_fds`, `process_resident_memory_bytes`, `process_start_time_seconds`, `go_*` | The process |
| `aruma_build_info{version}` | The version that runs |

There is no metric of the Realtime Database's connections or writes apart from its HTTP requests, and none of the database pool. Watch PostgreSQL and the machine's disk with their own tools: Aruma stops accepting uploads while less than `storage.limits.min_free_bytes` is free, and PostgreSQL stops when its disk is full.

### Alerts

A Prometheus rules file to start from, for a scrape job named `aruma`:

```yaml
groups:
  - name: aruma
    rules:
      - alert: ArumaDown                     # no scrape: the process or the machine is gone
        expr: up{job="aruma"} == 0
        for: 2m
      - alert: ArumaUnavailable              # 503: PostgreSQL out of reach, or a lock not held
        expr: >
          sum(rate(aruma_http_requests_total{code="503"}[5m])) > 0.1
          or sum(rate(documents_rpcs_total{code="UNAVAILABLE"}[5m])) > 0.1
        for: 2m
      - alert: ArumaInternalErrors           # 500: look for level ERROR in the log
        expr: sum by (area) (increase(aruma_http_requests_total{code="500"}[10m])) > 0
      - alert: ArumaRestarting
        expr: changes(process_start_time_seconds{job="aruma"}[30m]) > 2
      - alert: ArumaFilesNearLimit           # each connection holds a file descriptor
        expr: process_open_fds{job="aruma"} / process_max_fds{job="aruma"} > 0.8
        for: 5m
      - alert: ArumaStorageFull              # a project's quota, or min_free_bytes on the disk
        expr: sum by (reason) (increase(aruma_storage_rejections_total{reason=~"quota|disk"}[15m])) > 0
      - alert: ArumaStorageFileMissing       # an object's row has no file: restore it from a backup
        expr: aruma_storage_sweep_reported_total{kind="row_without_file"} > 0
      - alert: ArumaMustStayZero             # a wrong result inside the Document Database: report it
        expr: documents_lock_violation_total > 0 or documents_query_recheck_mismatch_total > 0
```

`increase()` does not see the first event of a new series, so a single 500 after a restart raises nothing. Add an alert on `/readyz` from outside, one on free disk space, and one on the age of the last backup.

## Retention

The server deletes, every hour, the rows nothing reads any more: expired console sessions and CLI tokens, app users' sessions 30 days after a sign-out by revocation or account deletion, a deleted project's data when its 30 days end, and the sign-in audit, administrative audit log and change log after 90, 90 and 30 days.

The `retention` settings change the three periods, and `0` keeps a table forever; [configuration](../reference/configuration.md#retention) lists every table. Each pass logs a `housekeeping` line and counts the rows in `aruma_housekeeping_purged_rows_total`. A large backlog, the first pass after an upgrade for example, is deleted 50,000 rows per table per hour. Export the audit tables first if you must keep them longer.

## Realtime Database

Every SDK finds a database by the first label of its host, as Firebase's own
`<ns>.firebaseio.com` does (ADR-018). In production each project's database therefore has a host
of its own, `https://<project_id>-default-rtdb.<rtdb.domain>`, and that host needs a DNS name, a
certificate and a proxy that passes it through unchanged. This section sets them up.

### 1. `rtdb.domain`

```yaml
public_url: https://aruma.example.com
rtdb:
  enabled: true
  domain: rtdb.example.com      # ARUMA_RTDB_DOMAIN
metrics_listen: 127.0.0.1:9464  # private; the TLS ask below is served here
trusted_proxies: [127.0.0.1/32] # the proxy's address (with Docker, the gateway's)
```

- Config files and the dashboard then carry `databaseURL: https://<project_id>-default-rtdb.rtdb.example.com`.
- That URL has no port, so the proxy must serve the database hosts on 443. `rtdb.domain` takes no
  port. Every SDK does accept a port in `databaseURL` (`https://<ns>.rtdb.example.com:8443`): web,
  Admin Node, Android, iOS, Admin Go and Admin Python keep the first label as the namespace, and
  https with a port stays TLS. But you would then have to write that URL into every client
  yourself.
- A dedicated subdomain (`rtdb.example.com`, four-label hosts) is the suggested form. A domain of its
  own (`example-db.com`) works too, and suits a proxy whose free certificate covers one level only.
- `public_url` and `project_domain` must lie outside `rtdb.domain`: every host under it belongs to
  the database.
- Without `rtdb.domain`, databases are reached as `<public_url>/?ns=<project_id>-default-rtdb`. That
  form breaks the iOS, Admin Go and Admin Python SDKs, so it only suits local development on
  `http://127.0.0.1`; the server warns at start when `public_url` is https and `rtdb.domain` is unset.

### 2. The wildcard DNS record

One record covers every project, present and future:

```
*.rtdb.example.com.  300  IN  A     203.0.113.10
*.rtdb.example.com.  300  IN  AAAA  2001:db8::10
```

The address is the proxy in front of Aruma. Nothing else is needed per project.

### 3. Certificates: Caddy with `on_demand_tls`

A wildcard certificate needs a DNS-01 challenge and an API key at your DNS provider. Caddy can
instead obtain one certificate per database host the first time a client connects, if Aruma vouches
for the name. Aruma answers `GET /rtdb/tls-ask?domain=<name>` on `metrics_listen` only: 200 when the
name is `<ns>.<rtdb.domain>` and `ns` the database of an existing, active project, 404 for anything
else, so no one can make Caddy request certificates for names that serve nothing.

The [Caddyfile](#caddy) above has the `on_demand_tls` block and the site for `*.rtdb.example.com`.

- `ask` must point at the private address. If Caddy runs on another machine or in a container,
  bind `metrics_listen` to an interface only Caddy can reach (a private network), never a public
  one: the answer tells which projects exist.
- The first connection to a new project's host waits a few seconds for its certificate; the SDKs
  wait 30 seconds before they give up and retry.
- Caddy keeps each certificate in its storage and renews it on its own: restarting Aruma neither
  asks again nor issues anything new.
- A name the ask refuses gets no certificate, and the client's TLS handshake fails (an "internal
  error" alert). Caddy logs those refusals only at debug level: a `log` block in the global options
  with `level DEBUG` and `include tls` shows "on-demand certificate issuance denied" with Aruma's 404.
- Let's Encrypt allows 50 new certificates per registered domain per week. Beyond that rate of new
  projects, or to avoid the first-connection wait, use a wildcard certificate obtained with DNS-01
  (a Caddy build with your DNS provider's module, lego, certbot or acme.sh). Aruma does not care how
  the certificate was issued.
- Behind Cloudflare's proxy the free certificate covers one level below the zone: either leave the
  `*.rtdb` record DNS only, or use a two-label `rtdb.domain` of its own.

### 4. Proxies: keep the host

The database is named by the host the client connected to, and the server tells clients that host
in the handshake, where they reconnect. A proxy must therefore either:

- **keep the `Host` header** as the client sent it (Caddy's `reverse_proxy` does by default;
  nginx needs `proxy_set_header Host $host;`), or
- **send `X-Forwarded-Host`** with the client's host, from an address listed in `trusted_proxies`
  (`ARUMA_TRUSTED_PROXIES`). Aruma believes `X-Forwarded-Host` and `X-Forwarded-For` only from
  those addresses; from anyone else they are ignored.

A proxy that rewrites the host to `127.0.0.1:8080` without either makes every database request fail
with "Specify the database". If you set the header yourself in Caddy, use `header_up Host
{hostport}`, not `{host}`: the handshake hands that value back to the client, and `{host}` drops a
port other than 443.

**List the proxy in `trusted_proxies` in any case**, for the per-address limits: see [the reverse proxy](#the-reverse-proxy).

### 5. Timeouts: at least 60 seconds idle

Clients hold WebSockets open for hours and long polls for up to 20 seconds per request. The SDKs
send a keep-alive after 45 seconds of silence and Aruma closes a connection after 120 silent
seconds, so every hop between them must allow **at least 60 seconds** of idle time on a connection,
and must pass WebSocket upgrades (`Upgrade` and `Connection` headers).

- **Caddy:** nothing to set. `reverse_proxy` streams WebSockets with no idle limit, and waits for
  a long poll's answer with no limit either. Caddy closes every proxied WebSocket when its config is
  reloaded, unless you set `stream_close_delay` (for example `stream_close_delay 5m` inside
  `reverse_proxy`). That way a reload does not make every client reconnect at the same moment.
- **nginx:** `proxy_read_timeout` and `proxy_send_timeout` of 120 seconds and the two upgrade headers, as in
  [the example](#nginx).
- **Load balancers** (AWS ALB, Google Cloud, HAProxy `timeout tunnel`): raise the idle timeout to
  120 seconds or more.
- Aruma's own request timeouts (`server.read_timeout` and `server.write_timeout`, 60 seconds by
  default) and 1 MB body cap do not apply to database connections.

### 6. Capacity: descriptors and the database pool

Measured on the reference server:

- **Each connection holds one file descriptor** and about 40-45 KiB of memory (two goroutines, their
  stacks, and the session), plus about 5 KiB per listen. The process's descriptor limit therefore
  caps the connections: raise it (`LimitNOFILE=` in a systemd unit, `ulimit -n`, `--ulimit nofile` in
  Docker). On stock macOS `kern.maxfilesperproc` stops one process at about 10,200 connections.
- **Each busy database holds a Postgres connection** while its writer commits a batch. When more
  databases write at once than the pool has connections, they queue for one: ten busy databases on
  pgx's default pool (max(4, CPUs)) wrote about 40% less than with `pool_max_conns=32`. Aruma's
  default is therefore max(16, 4 × CPUs) connections, at most 64; the server logs it at startup
  (`database pool`, `max_conns`). Size the pool above the number of databases that write at the
  same time, in `database_url`: `postgres://…/aruma?pool_max_conns=32`. A value there always wins.
- **Postgres must accept the pool and two more connections** (the single-instance locks of the
  Realtime Database and the Document Database), and twice that while a new instance starts beside
  the old one or `aruma migrate` runs. Postgres's default `max_connections` is 100, less 3 reserved
  for superusers. The server warns at startup when `max_connections` is too low for its pool; raise
  it, or put a smaller `pool_max_conns` in `database_url`.

### 7. Check it

```sh
curl -s -o /dev/null -w '%{http_code}\n' 'http://127.0.0.1:9464/rtdb/tls-ask?domain=chat-app-default-rtdb.rtdb.example.com'  # 200
curl -s -o /dev/null -w '%{http_code}\n' 'https://chat-app-default-rtdb.rtdb.example.com/.settings/rules.json'  # 403 without a credential: the host reaches the database
curl -s 'https://no-such-default-rtdb.rtdb.example.com/'  # fails in the TLS handshake: no certificate for unknown names
```


