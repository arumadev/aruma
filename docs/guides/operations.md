# Operations

Operator guide for installing and running Aruma: the Docker setup, the prebuilt binaries, and the Realtime Database behind your own domain, certificates and proxy.

## Docker

`compose.yaml` at the root of the repository runs two containers: `db` (the official `postgres:18` image) and `aruma` (built from the `Dockerfile`). [Getting started](../getting-started.md#with-docker) shows the first start.

| What | Where |
|---|---|
| Database files | the `pgdata` volume |
| Storage objects | the `storage` volume, mounted at `/var/lib/aruma/storage` |
| Secrets | `.env` next to `compose.yaml`: `ARUMA_MASTER_KEY` and `POSTGRES_PASSWORD` |
| Optional settings in `.env` | `ARUMA_PORT` (default 8080), `ARUMA_PUBLIC_URL`, `ARUMA_VERSION` (the version the image reports) |

The image runs as user `aruma` (uid 10001), applies pending migrations before `serve`, and reports its health from `/console/v1/status`. It holds the PostgreSQL 18 client tools, so backups use a `pg_dump` that is not older than the server. Any `ARUMA_*` setting from [configuration](../reference/configuration.md) can be added under `environment:` in `compose.yaml`.

The port is bound to `127.0.0.1`. To serve other machines, run a TLS proxy (Caddy, nginx) in front, set `ARUMA_PUBLIC_URL` to its `https://` address, and list the proxy in `ARUMA_TRUSTED_PROXIES`. Firestore clients on iOS and Android need the proxy to speak HTTP/2 to Aruma (h2c), as the [Firestore migration guide](firestore-migration.md) describes. The Realtime Database's production-style URLs need the setup in [Realtime Database](#realtime-database) below.

With the containers, a proxy on the same machine does not reach Aruma from `127.0.0.1`: the server sees the Docker network's gateway, the `client_ip` of the `request` lines in `docker compose logs aruma` (often `172.18.0.1`). That is the address to list. `compose.yaml` passes only the variables it names, so `ARUMA_TRUSTED_PROXIES` goes under `environment:` there; in `.env` alone it does nothing.

The `compose.yaml` asks for 65536 open files (`ulimits`). A Docker whose own limit is lower (rootless Docker, some containers and virtual servers) refuses to start the container with `error setting rlimit type 7: operation not permitted`; lower `nofile` under `ulimits:` to that limit.

**Back up** while the server runs. One command writes both halves, which belong together: the dump of the database, and an archive of the Storage files that dump names. Copy both out of the container, then delete them there:

```bash
docker compose exec aruma aruma backup --out /tmp/aruma.dump --storage-out /tmp/aruma-storage.tar.gz
docker compose cp aruma:/tmp/aruma.dump ./aruma-$(date +%F).dump
docker compose cp aruma:/tmp/aruma-storage.tar.gz ./aruma-storage-$(date +%F).tar.gz
docker compose exec aruma rm /tmp/aruma.dump /tmp/aruma-storage.tar.gz
```

- Keep `.env` too, but apart from the backup: the backup is useless without `ARUMA_MASTER_KEY`, and the two together give access to everything.
- The archive is as large as the stored objects, and is written inside the container first. For a large Storage, add a volume for backups to the `aruma` service and write there.
- Do not copy the `storage` volume yourself (`tar`, a disk snapshot) while the server runs: Aruma deletes the file of an overwritten or deleted object one minute later (`ARUMA_STORAGE_GC_GRACE`), so a copy that ends after the dump can miss files the dump still names, and the restored objects answer 503. `--storage-out` holds those deletions while it runs and copies exactly the files of the dump's snapshot.

**Restore** with the same `ARUMA_MASTER_KEY` in `.env`, into this installation or a new one (`docker compose up -d` once, so the database and the volumes exist). The server must be stopped: `aruma restore` refuses while a server is connected to the database. The backup files are readable by their owner only, so the restore runs as root:

```bash
docker compose stop aruma
docker compose run --rm --no-deps --user root -v "$PWD":/backup aruma restore --in /backup/aruma-2026-11-23.dump --yes
docker run --rm -v aruma_storage:/data -v "$PWD":/backup alpine \
  sh -c 'find /data -mindepth 1 -delete && tar -xzf /backup/aruma-storage-2026-11-23.tar.gz -C /data'
docker compose start aruma
```

What the restore brings back is the backup's moment, for everything:

- Users sign in with the passwords they had then. Sessions begun after the backup are gone: their refresh tokens are refused and those users sign in again. Anything revoked, disabled or changed after the backup (a password, a disabled user, a revoked session, a deleted service account key) is as it was before, so repeat it.
- ID tokens and service account keys issued before the backup keep working; the signing keys are in the database.
- Document Database listeners resume: a client whose cache holds documents the backup does not is told so (an existence filter mismatch) and reads the query again.
- With another `ARUMA_MASTER_KEY` the server does not start: it tries the signing keys in the database, and its log says that `ARUMA_MASTER_KEY` opens none of them. Nothing was changed; put the right key back and start it. A database in which no project has issued a token yet holds nothing to try, so it starts with any key.
- Releases up to v0.5.1 did start with a wrong key. A project that issued its first token, or saved a provider or SMTP secret, at that time keeps it encrypted with that key. The server starts with the right key, and may log `some signing keys were encrypted with another master key`: rotate the project's signing keys twice with emergency rotation (Authentication, Settings), which replaces the active key and its successor, and enter the secrets again.
- If the key is lost for good, what it encrypted is lost too: Google, Apple and SMTP secrets, and every file that has a download link, which includes the files apps upload. Users with their passwords, the Realtime Database and the Document Database can still be served under a new key. Stop the server, back up the database, delete the signing keys (`docker compose exec db psql -U aruma aruma -c 'DELETE FROM auth.signing_keys'`) and start. Every project makes new ones; users and console accounts sign in again, and CLI tokens are created again.
- A database restored next to an empty or foreign `storage` volume does not start, and its log says which directory it expects.

**Upgrade:** back up, then check out the new tag and rebuild. Migrations run when the server starts. `docker compose up -d --build` stops the old container before it starts the new one, which is what an upgrade from 0.4 needs (see [Realtime Database instance](../reference/configuration.md#realtime-database-instance)).

```bash
git fetch --tags && git checkout v0.5.1      # the version you are moving to
docker compose up -d --build
```

**Retention.** The server deletes, every hour, the rows nothing reads any more: expired console sessions and CLI tokens, app users' sessions 30 days after a sign-out by revocation or account deletion, a deleted project's data when its 30 days end, and the sign-in audit, administrative audit log and change log after 90, 90 and 30 days. The `retention` settings change the three periods, and `0` keeps a table forever; [configuration](../reference/configuration.md#retention) lists every table. Each pass logs a `housekeeping` line and counts the rows in `aruma_housekeeping_purged_rows_total`. A large backlog, the first pass after an upgrade for example, is deleted 50,000 rows per table per hour. Export the audit tables first if you must keep them longer.

## Prebuilt binaries

Each [release](https://github.com/arumadev/aruma/releases) has one archive per system, `aruma_<version>_<os>_<arch>`, for Linux and macOS (`.tar.gz`) and Windows (`.zip`) on amd64 and arm64. The binaries are static: they need no other library, only a PostgreSQL 18 to connect to, and the PostgreSQL 18 client tools on `PATH` (or in `ARUMA_PG_BIN`) for `aruma backup` and `aruma restore`.

**Check what you downloaded.** `checksums.txt` lists the SHA-256 of every archive, and each archive has a build attestation that proves it was built by this repository's release workflow:

```bash
grep aruma_0.5.1_linux_amd64 checksums.txt | sha256sum --check     # macOS: shasum -a 256 --check
gh attestation verify aruma_0.5.1_linux_amd64.tar.gz --repo arumadev/aruma
```

**Not signed by Apple or Microsoft.** macOS blocks a binary downloaded with a browser until you allow it: `xattr -d com.apple.quarantine aruma arumactl`, or System Settings, Privacy & Security, Open Anyway. Windows SmartScreen may show "Windows protected your PC"; choose More info, then Run anyway. Files fetched with `curl` are not marked on macOS. Docker avoids both.

**Back up, restore and upgrade** as with Docker, with the `aruma` binary on the server and the PostgreSQL 18 client tools (`pg_dump` and `pg_restore` 18) on `PATH` or in `ARUMA_PG_BIN`. The commands read `database_url` and `storage.data_dir` from the configuration file (`--config`) or the environment:

```bash
aruma backup --out aruma.dump --storage-out aruma-storage.tar.gz   # the server may run
# Restore: stop the server, restore the database, put the files in an empty data_dir, start.
aruma restore --in aruma.dump --yes
tar -xzf aruma-storage.tar.gz -C /var/lib/aruma/storage            # storage.data_dir, empty
# Upgrade: back up, stop the old binary, then with the new one:
aruma migrate up && aruma serve
```

Extract the archive as the user the server runs as, or give that user the files afterwards (`chown -R`). A database URL with `pool_max_conns` (section 6 below) works for both commands.

**Windows.** The server, Auth, the Realtime Database and the Document Database run. Cloud Storage does not start on Windows, because it needs the file locks and disk calls Aruma implements for Linux and macOS. Use Docker or WSL for Storage.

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
trusted_proxies: [127.0.0.1/32] # the proxy's address (section 4 below)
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

```caddyfile
{
	on_demand_tls {
		ask http://127.0.0.1:9464/rtdb/tls-ask
	}
}

aruma.example.com {
	reverse_proxy 127.0.0.1:8080
}

*.rtdb.example.com {
	tls {
		on_demand
	}
	reverse_proxy 127.0.0.1:8080
}
```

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

**List the proxy in `trusted_proxies` in any case.** Without it, every connection seems to come from
the proxy's address, so the per-address limits (`rtdb.limits.connections_per_ip`, 500 by default,
and the per-address rate limits of the token, console and Auth endpoints) apply to all your users
together. For Caddy on the same machine that
is `127.0.0.1/32`.

### 5. Timeouts: at least 60 seconds idle

Clients hold WebSockets open for hours and long polls for up to 20 seconds per request. The SDKs
send a keep-alive after 45 seconds of silence and Aruma closes a connection after 120 silent
seconds, so every hop between them must allow **at least 60 seconds** of idle time on a connection,
and must pass WebSocket upgrades (`Upgrade` and `Connection` headers).

- **Caddy:** nothing to set. `reverse_proxy` streams WebSockets with no idle limit, and waits for
  a long poll's answer with no limit either. Caddy closes every proxied WebSocket when its config is
  reloaded, unless you set `stream_close_delay` (for example `stream_close_delay 5m` inside
  `reverse_proxy`). That way a reload does not make every client reconnect at the same moment.
- **nginx:**
  ```nginx
  location / {
      proxy_pass http://127.0.0.1:8080;
      proxy_http_version 1.1;
      proxy_set_header Host $host;
      proxy_set_header Upgrade $http_upgrade;
      proxy_set_header Connection $connection_upgrade;  # map $http_upgrade $connection_upgrade
      proxy_read_timeout 120s;
      proxy_send_timeout 120s;
  }
  ```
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


