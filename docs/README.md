# Aruma documentation

New here? [Getting started](getting-started.md) takes you from nothing to a user signed in from a web app. All pages are in English.

## What do you want to do?

| I want to | Read |
|---|---|
| Try Aruma on my machine | [Getting started](getting-started.md) |
| Know whether it fits my project | [Is Aruma the right choice today?](guides/production.md#is-aruma-the-right-choice-today), [compatibility](reference/compatibility.md), [known differences](reference/known-differences.md) |
| Connect a web app | [Auth on the web](guides/auth-web.md), then the guide of each service below |
| Connect an Android, iOS or Flutter app | [Pointing mobile apps at Aruma](guides/mobile-apps.md) |
| Verify users on my own server | [Verifying users on your server](guides/auth-admin.md) |
| Write and publish security rules | [Security rules](guides/security-rules.md) |
| Move Firestore from a Firebase project | [Moving your app's Firestore to Aruma](guides/firestore-migration.md) |
| Run a server people depend on | [Before you rely on a server](guides/production.md), then [Operations](guides/operations.md) |
| Back up, restore, upgrade or roll back | [Backup and restore](guides/operations.md#backup-and-restore), [Upgrade and roll back](guides/operations.md#upgrade-and-roll-back) |
| Find out why a server misbehaves | [Monitoring](guides/operations.md#monitoring), and the troubleshooting table at the end of each service's guide |
| Look up a setting | [Configuration](reference/configuration.md) |
| Report a vulnerability | [SECURITY.md](../SECURITY.md) |

## Start

- [Getting started](getting-started.md): run Aruma, create a project and an app, and sign a user in from a web app.
- [SDK packages](sdks.md): every package under `sdk/`, what it does and how to install it.
- [Team Board, a web example](../examples/web/README.md): a Vite + React app on the official `firebase` package that uses Auth, Firestore, the Realtime Database and Storage on Aruma, and runs unchanged on Firebase.
- [Team Board, a Flutter example](../examples/flutter/README.md): the same app in Flutter on the official FlutterFire plugins, for Android, iOS and the web; its web build is tested end to end against Aruma, and it runs unchanged on Firebase.
- [Changelog](CHANGELOG.md): what each release contains, its known limits and how to upgrade.

## Guides

- [Connecting a web app to Aruma Auth](guides/auth-web.md): the `@aruma/web` package and its modes.
- [Verifying users on your server](guides/auth-admin.md): the Node and Go Admin helpers for tokens and users.
- [Connecting your app to Aruma Realtime Database](guides/realtime-database.md): the database URL and each platform.
- [Connecting your app to Aruma Cloud Storage](guides/storage.md): enabling Storage, each platform, download links and rules.
- [Security rules](guides/security-rules.md): writing, deploying and testing rules for all three services.
- [Using Firestore with Aruma](guides/firestore.md): a new app on the Document Database, its indexes, listeners and limits.
- [Pointing mobile apps at Aruma](guides/mobile-apps.md): the Android, iOS and Flutter redirect packages, config files and TLS.
- [Moving your app's Firestore to Aruma](guides/firestore-migration.md): SDK settings, indexes, rules, TTL and data for the Document Database.
- [Before you rely on a server](guides/production.md): the checklist for a server people depend on, and what Aruma is not suited for yet.
- [Operations](guides/operations.md): Docker and the binaries, the reverse proxy, backups, upgrades, monitoring, and the Realtime Database's hosts and capacity.

## Reference

- [Configuration](reference/configuration.md): every setting, its environment variable and its default.
- [Compatibility](reference/compatibility.md): what works with the official SDKs and tools, per service and platform.
- [Known differences from Firebase](reference/known-differences.md): where Aruma behaves differently and what it means for your app.
- [Console API](reference/console-api.md): the private JSON API behind the dashboard.

## How it works

- [Architecture](architecture.md): what runs, ports and hosts, storage, tenancy, defaults and limits.
- [Security](security.md): what Aruma protects, its assumptions, and the review results.
- [How Aruma is tested](testing.md): the suites, where they run and how to run them.
- [Benchmarks](benchmarks.md): measured numbers, with the machine and the method.
