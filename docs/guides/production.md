# Before you rely on a server

A checklist for the day your app's users start to depend on an Aruma server. Each item says what to do and how to check it. The details are in [Operations](operations.md) and [Security](../security.md).

The commands assume the [Docker](operations.md#docker) installation and the address `https://aruma.example.com`.

## Is Aruma the right choice today?

Aruma is pre-1.0. It suits small and medium projects on one server, run by someone who can restore a backup. Choose something else, or wait, if you need any of these:

- **No downtime.** One process owns the data. While it restarts, is upgraded or fails, every service is down. There is no failover, and several servers on one database are not supported.
- **No data loss when a disk dies.** What was written after the last backup is lost. Aruma does not replicate.
- **Cloud Functions, Cloud Messaging, App Check, Remote Config,** phone or email-link sign-in, multi-factor sign-in, or importing users with their passwords. They are not built.
- **A ready tool that moves a live Firebase project.** There is none; the [migration guide](firestore-migration.md#5-data) describes copying Firestore data with a script.
- **A long record.** The longest load test ran [90 minutes](../benchmarks.md#soak), load was measured with open security rules, and mobile apps were tested on emulators and simulators, not on phones. [What is not verified yet](../testing.md#what-is-not-verified-yet) has the rest.

## 1. Size the server

There is no sizing table: performance was measured on a laptop and on one cloud VM with 4 vCPUs and 15 GiB of memory, and nothing smaller. The [benchmarks](../benchmarks.md) have the numbers. What decides the size:

- **CPU:** password sign-ins and sign-ups. Each cost about 25 ms of CPU on the laptop measured, on purpose.
- **Memory:** open connections. A Realtime Database connection takes 40 to 45 KiB, plus about 5 KiB for each listener. PostgreSQL needs its own share.
- **Disk:** commits and uploads wait for it. Use a local SSD, never NFS, for the Storage directory.
- **Shape of the data:** listeners with `limitToLast` on nodes of more than a few thousand children, and queries without an index, slow down a whole database.

Check: run your app's busiest minute against a test server, with your own rules, and watch `/metrics`.

## 2. TLS and the proxy

1. Put a [reverse proxy](operations.md#the-reverse-proxy) with a certificate from a public authority in front. iOS accepts no other certificate for Firestore.
2. Set `ARUMA_PUBLIC_URL` to the `https://` address before you create apps: it is part of the config files, the token issuer and the bucket names.
3. List the proxy in `ARUMA_TRUSTED_PROXIES`.
4. For the Realtime Database, set `ARUMA_RTDB_DOMAIN` and its [wildcard DNS record](operations.md#2-the-wildcard-dns-record).

```bash
curl -s https://aruma.example.com/readyz                                # {"status":"ok"}
docker compose logs aruma | grep '"level":"WARN"'                       # no line about plain http, rtdb.domain or X-Forwarded-For
docker compose logs aruma | grep '"msg":"request"' | tail -1            # client_ip is your own address
curl -s --max-time 5 http://203.0.113.10:8080/ || echo closed           # your server's address: must print closed
curl -s --max-time 5 http://203.0.113.10:9464/metrics || echo closed    # the same for the metrics
```

## 3. The master key

`ARUMA_MASTER_KEY` encrypts or signs everything secret in the database. Without it a backup is of little use; with it and the database, anyone can read everything.

- Keep a copy in a password manager or a secrets store, not on the server only, and not beside the backups.
- Do not change it. The server refuses to start with a key that does not open the database. [Operations](operations.md#the-master-key) says what is lost if it is gone.

Check: `ls -l .env` shows mode 600 (`chmod 600 .env`), and the stored copy is the same text as in `.env`.

## 4. Accounts and email

- Use a long password for the console account. The console has no second factor; whoever holds the account controls every project it owns.
- Leave sign-up closed: `curl -s https://aruma.example.com/console/v1/status` shows `"signupOpen":false` and `"setupRequired":false`.
- Delete CLI tokens you no longer use (Account, CLI tokens), and give each token an expiry.
- Remove `localhost` from the authorized domains of a live project (Authentication, Sign-in methods).
- Set an SMTP server for each project (Authentication, Templates) and send a test message. Without one, password-reset and verification emails are not delivered on a server with an `https` address.

## 5. Backups, with a drill

1. [Schedule a backup](operations.md#every-night-off-the-machine) that leaves the machine, and keep several.
2. [Rehearse a restore](operations.md#rehearse-it) now, and again every few months. Write down how long it took: that is your downtime when the server is lost.
3. Raise an alarm when the last good backup is too old.

Check: the other machine has last night's two files, and a restored copy let you sign in and open a file.

## 6. Security rules

Every service starts closed, and rules that are too open are the most likely way to leak your users' data.

- Read the published rules of each service in the dashboard. Look for `if true`, for `".read": true` near the root, and for `request.auth != null` alone where only one user should have access. Anonymous users count as signed in.
- Try the requests that must fail: signed out, and signed in as another user. [Test your rules](security-rules.md#test-your-rules-locally) shows how.
- `dev_open_rules` must be off. The server refuses it unless `public_url` and `listen` are loopback addresses.
- Remember that a Storage [download link](storage.md#4-download-urls-and-tokens) skips the rules.

## 7. Monitoring

- An uptime check on `https://aruma.example.com/readyz` from another machine.
- [Alerts](operations.md#alerts) on `/metrics`, on free disk space and on the age of the last backup.
- The log kept somewhere for a few weeks. [These lines](operations.md#log-lines-that-matter) matter.

Check: stop PostgreSQL on a test server (`docker compose stop db`). `/readyz` answers 503 with `"reason":"database"`, and your alarm goes off.

## 8. Upgrades

- Watch the [releases](https://github.com/arumadev/aruma/releases). Security fixes go to the latest release and to `main`; there are no fixes for older releases ([SECURITY.md](../../SECURITY.md)).
- Pre-1.0 means that a release can change behaviour, settings or the console API. The [changelog](../CHANGELOG.md) says what changed and what an upgrade needs.
- Any release may migrate the database. Migrations only go forward: the way back is the backup you took just before. [Upgrade and roll back](operations.md#upgrade-and-roll-back) has the steps.
- Pin the Firebase SDK versions in your apps, and test the app against Aruma before you raise them.

## 9. Know the limits

| Limit | Where to look |
|---|---|
| Storage: 5 GiB for one object and for a whole project | `project_bytes`, `object_bytes` in [Storage](../reference/configuration.md#storage) |
| Realtime Database: 500 connections per client address, 10,000 per project | [Realtime Database limits](../reference/configuration.md#realtime-database-limits) |
| Sign-ups: 100 at once, then 2 a minute, per client address. A school or an office behind one address can meet it | [Auth rate limits](../reference/configuration.md#auth-rate-limits) |
| Rate limits are in memory: they start empty after a restart | [Security](../security.md#what-you-must-do) |
| Behaviour that differs from Firebase | [Known differences](../reference/known-differences.md) |

## Getting help

- Bugs and requests: [GitHub issues](https://github.com/arumadev/aruma/issues). Give the version (`docker compose exec aruma aruma version`), the log lines around the problem and the `request_id`. Remove addresses and names you do not want to publish.
- Security problems: privately, as [SECURITY.md](../../SECURITY.md) says.
- The project promises no response time.
