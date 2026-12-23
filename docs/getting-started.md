# Getting started

This page takes you from nothing to a web app that signs a user in against your own Aruma server. It uses a local server and the Auth service. Other services and platforms are in the [guides](README.md#guides). For a server that people depend on, continue with [Before you rely on a server](guides/production.md).

There are three ways to run it. Docker is the quickest; the other two need a PostgreSQL 18 you run yourself. Pick one, then go on to [step 2](#2-create-a-project-and-an-app).

## 1. Run Aruma

### With Docker

You need Docker with Compose and `openssl`. `compose.yaml` runs Aruma and PostgreSQL 18, with the Realtime Database, Storage and the Document Database turned on. The image is built on your machine the first time, which takes a few minutes.

```bash
git clone --branch v0.5.2 https://github.com/arumadev/aruma.git
cd aruma
printf 'ARUMA_MASTER_KEY=%s\nPOSTGRES_PASSWORD=%s\n' "$(openssl rand -base64 32)" "$(openssl rand -hex 24)" > .env
docker compose up -d --wait
docker compose logs aruma | grep code
```

The last command prints one line with the one-time setup `code`.

- **Keep `.env` safe and back it up.** Every key Aruma uses is derived from `ARUMA_MASTER_KEY`, and without it the data in the volumes cannot be used.
- **The server listens on `127.0.0.1:8080` only.** Set `ARUMA_PORT` in `.env` to use another port. To serve other machines, put a TLS proxy in front and set `ARUMA_PUBLIC_URL` in `.env` to its address; see [the reverse proxy](guides/operations.md#the-reverse-proxy).
- **If Docker refuses with `error setting rlimit type 7`,** lower `nofile` in `compose.yaml`; see [operations](guides/operations.md#docker).

### With a release archive

Download the archive for your system from [Releases](https://github.com/arumadev/aruma/releases): Linux and macOS (`.tar.gz`) or Windows (`.zip`), on amd64 or arm64. It holds `aruma` and `arumactl`, with the dashboard inside `aruma`. Check it against `checksums.txt` before you run it; [operations](guides/operations.md#prebuilt-binaries) shows how, and what macOS and Windows say about binaries that are not signed. On Windows, Cloud Storage does not start; use Docker or WSL for it.

Create a user and a database on your PostgreSQL 18, for example as its superuser:

```bash
psql -c "CREATE ROLE aruma LOGIN PASSWORD 'secret'" -c "CREATE DATABASE aruma OWNER aruma"
```

In the folder you extracted, write the three required settings to a file, so that the master key is not lost with the terminal. Then create the tables and start the server:

```bash
cat > aruma.env <<EOF
ARUMA_DATABASE_URL='postgres://aruma:secret@127.0.0.1:5432/aruma?sslmode=disable'
ARUMA_PUBLIC_URL=http://localhost:8080
ARUMA_MASTER_KEY=$(openssl rand -base64 32)
EOF
chmod 600 aruma.env
set -a; . ./aruma.env; set +a
./aruma migrate up                           # the server never changes the schema itself
./aruma serve
```

Keep `aruma.env` safe and back it up: every other key is derived from the master key. The log prints the one-time setup `code`. The Realtime Database, Storage and the Document Database are off until you turn them on in the [configuration](reference/configuration.md).

### From source

You need Go 1.27.5 (an older `go` downloads it by itself unless `GOTOOLCHAIN=local` is set), PostgreSQL 18, Node 24 (to build the dashboard and for your web app), and `openssl`. A local PostgreSQL from [DBngin](https://dbngin.com) or [Postgres.app](https://postgresapp.com) works.

```bash
git clone https://github.com/arumadev/aruma.git
cd aruma
make dashboard     # build the dashboard once; it is embedded in the binary
make dev
```

`make dev` creates a `.env` file with a random master key on the first run, creates the database, runs the migrations and starts the server on <http://localhost:8080>. The log prints the one-time setup `code`.

- `make dev` connects to `127.0.0.1:5432` as `postgres` without a password. If yours differs, set both `ARUMA_TEST_DATABASE_URL` (the `postgres` database, used to create the new one) and `ARUMA_DATABASE_URL` (the `aruma` database) before the first run.
- If the PostgreSQL tools are not on your `PATH`, set `ARUMA_PG_BIN` to their directory first, for example `ARUMA_PG_BIN=/Users/Shared/DBngin/postgresql/18.1/bin make dev`.
- `make build` writes `bin/aruma` and `bin/arumactl` to run elsewhere, as with an archive.

### Settings and the first account

`ARUMA_DATABASE_URL`, `ARUMA_PUBLIC_URL` and `ARUMA_MASTER_KEY` are the only required settings. See [configuration](reference/configuration.md) for the rest and [`aruma.example.yaml`](../aruma.example.yaml) for every key. Check a configuration without starting the server with `aruma config check`.

Open <http://localhost:8080> in a browser. Enter the setup `code` from the log to create your first account. Sign-up is closed after that.

## 2. Create a project and an app

In the dashboard:

1. Choose **New project**, give it a name, and choose **Create project**. The project ID goes into your apps' config files and cannot be changed.
2. Choose **Add app**, pick **Web**, and register it.
3. Copy the `firebaseConfig` snippet it shows. It is the same object the Firebase console gives you, with your server's address in it.

Authentication with email and password is on by default. Turn other sign-in methods on under **Authentication**.

The same steps work from the command line with `arumactl`, which is in the release archive and in `bin/` after `make build`. Create a CLI token in the dashboard (Account, then CLI tokens), then:

```bash
arumactl login --server http://localhost:8080      # paste the CLI token
arumactl projects create chat-app --name "Chat App"
arumactl apps create --project chat-app --platform web     # prints the app's ID
arumactl apps sdkconfig --project chat-app <APP_ID> --out .
```

With Docker, run it inside the container, with the token in a variable instead of a login:

```bash
docker compose exec -e ARUMA_SERVER=http://localhost:8080 -e ARUMA_TOKEN=<CLI token> aruma arumactl projects list
```

## 3. Point a web app at Aruma

Your app keeps the official `firebase` package. Add `@aruma/web` and one line to the Vite config. The package is not published yet, so install it from a clone of this repository. If you have no app yet, start one with the first command; it needs Node 24 or another version Vite supports:

```bash
npm create vite@latest my-app -- --template vanilla --no-interactive && cd my-app
npm install firebase
npm install --save-dev /path/to/aruma/sdk/web/aruma-web
```

```js
// vite.config.js, next to package.json
import { defineConfig } from 'vite';
import aruma from '@aruma/web/vite';

export default defineConfig({
  plugins: [aruma({ url: 'http://localhost:8080' })], // your server's public_url
});
```

Your app code does not change. Use the `firebaseConfig` from the dashboard and call the SDK as usual. In the new app, this is all of `src/main.js`:

```js
import { initializeApp } from 'firebase/app';
import { getAuth, createUserWithEmailAndPassword } from 'firebase/auth';

const firebaseConfig = { /* paste it from the dashboard */ };
const app = initializeApp(firebaseConfig);
const auth = getAuth(app);                 // no connectAuthEmulator

document.querySelector('#app').innerHTML = '<button id="sign-up">Sign up</button> <p id="result"></p>';
document.querySelector('#sign-up').onclick = async () => {
  const result = document.querySelector('#result');
  try {
    const cred = await createUserWithEmailAndPassword(auth, 'ada@example.com', 'a-long-password');
    result.textContent = `Signed up: ${cred.user.uid}`;
  } catch (e) {
    result.textContent = e.message;
  }
};
```

Start it with `npm run dev`, open the address it prints and press **Sign up**.

The plugin accepts `http` only for `localhost` and other loopback addresses. For any other host, use https. Other bundlers, Next.js and Flutter web are covered in [Connecting a web app to Aruma Auth](guides/auth-web.md) and [SDK packages](sdks.md).

## 4. Verify

- In the dashboard, open **Authentication**. The user you signed up is listed there.
- Open the browser's network panel. Auth requests go to your server's address, and none go to `googleapis.com`.
- Check that the server is healthy: `curl http://localhost:8080/readyz`.

## Next

- Android, iOS and Flutter: [SDK packages](sdks.md).
- Verify users on your server: [Verifying users on your server](guides/auth-admin.md).
- The other services: [Realtime Database](guides/realtime-database.md), [Cloud Storage](guides/storage.md) and [Firestore](guides/firestore.md). The Docker setup turns them on; otherwise they are off by default. Each starts closed: publish [security rules](guides/security-rules.md) before an app can use it.
- A complete app on all four services: [Team Board](../examples/web/README.md).
- Before people depend on it: [Before you rely on a server](guides/production.md), then [Operations](guides/operations.md) for the domain, certificates, backups, upgrades and monitoring.
