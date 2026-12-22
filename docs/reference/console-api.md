# Console API (`/console/v1/`)

The private JSON API behind the dashboard. It is not a public contract: it changes with the dashboard. The Management API (`/v1beta1/`) is the stable, Firebase-compatible surface.

## Conventions

- **JSON:** request and response bodies are JSON, camelCase. Unknown request fields are rejected (`INVALID_ARGUMENT`). Bodies are capped at 1 MiB (413).
- **Errors:** every error is a `google.rpc.Status`:
  ```json
  {"error": {"code": 404, "message": "Requested entity was not found.", "status": "NOT_FOUND",
             "details": [{"@type": "type.googleapis.com/google.rpc.BadRequest",
                          "fieldViolations": [{"field": "projectId", "description": "..."}]}]}}
  ```
  Validation errors carry `BadRequest` field violations. Anything the caller does not own is `NOT_FOUND`.
- **Authentication:**
  - **Session.** The cookie `__Host-aruma_session` (`aruma_session` on plain-http non-loopback hosts) is set by setup, login and signup. Every request that changes state must send `X-Aruma-CSRF: <csrfToken>`. The token comes from the login, setup and signup responses and from `GET /me`. Cross-origin browser writes are refused.
  - **Bearer.** `Authorization: Bearer aruma_pat_…` uses a personal CLI token. It needs no CSRF header. Routes marked *session only* refuse it.
- **Pagination:** `pageSize` (default 100, max 1000) and `pageToken`. Responses carry `nextPageToken`, which is empty on the last page. `showDeleted=true` includes soft-deleted items.
- **Concurrency:** resources carry an `etag`. Send it back on `PATCH` to reject stale writes with `ABORTED` (409). Omitted, the write is unconditional. The three rules editors work the same way: `PUT …/storage/rules` and `PUT …/documents/rules` take the `rulesetName` their `GET` answered with (`""` while nothing is published), and `PUT …/database/rules` its `etag`. When other rules have been published since, nothing is saved or published. The CLI, `firebase deploy` and the REST and Management APIs name none, so they always publish.
- **Times:** RFC 3339 UTC. Project numbers are strings.

## Bootstrap and authentication

| Method | Path | Auth | Body → Response |
|---|---|---|---|
| GET | `/status` | public | → `{setupRequired, signupOpen, version, limits: {servers, maxServiceAccountKeys, deletedRetentionDays}}` |
| POST | `/setup` | public | `{setupCode, email, password, displayName?, locale?}` → `Login`. Only while no account exists; the code is printed in the server log |
| POST | `/auth:login` | public | `{email, password}` → `Login`. One message for every failure; 429 with `Retry-After` when throttled |
| POST | `/auth:signup` | public | `{email, password, displayName?, locale?}` → `Login`. `PERMISSION_DENIED` unless the operator opened sign-up |
| POST | `/auth:logout` | session only | → 204, clears the cookie |

`Login` = `{account: Account, csrfToken, expireTime}`, plus the session cookie.

`Account` = `{id, email, displayName, locale: "ar"|"en", createTime}`.

## The signed-in account

| Method | Path | Auth | Body → Response |
|---|---|---|---|
| GET | `/me` | any | → `{account, csrfToken?}`. `csrfToken` is present for sessions |
| PATCH | `/me` | session only | `{displayName?, locale?}` → `{account}` |
| POST | `/me:changePassword` | session only | `{currentPassword, newPassword}` → 204. Signs out every other session and revokes every CLI token. Wrong current passwords are throttled (429) |
| GET | `/me/sessions` | session only | → `{sessions: [{id, current, ip, userAgent, createTime, lastSeenTime, expireTime}]}` |
| DELETE | `/me/sessions/{id}` | session only | → 204 |
| GET | `/me/tokens` | session only | → `{tokens: [Token]}` |
| POST | `/me/tokens` | session only | `{name, currentPassword, expireDays?}` (0 = no expiry, max 366) → `Token`. Needs the current password, since a token outlives the session; throttled like change-password. Only here does `token` hold the plaintext |
| DELETE | `/me/tokens/{id}` | session only | → 204. The token stops working at once |

`Token` = `{id, name, prefix, createTime, lastUsedTime?, expireTime?, token?}`.

## Projects

| Method | Path | Body → Response |
|---|---|---|
| GET | `/projects` | → `{projects: [Project], nextPageToken}` |
| POST | `/projects` | `{projectId, displayName}` → `Project` |
| GET | `/projects:checkId?projectId=` | → `{projectId, valid, available}` |
| GET | `/projects:suggestId?displayName=` | → `{projectId}`. An available id derived from the name |
| GET | `/projects/{project}` | → `Project`. `{project}` is the id or the number; deleted projects are included |
| PATCH | `/projects/{project}` | `{displayName?, authDomain?, etag?}` → `Project` |
| POST | `/projects/{project}:delete` | `{confirmProjectId}` → `Project` (state `DELETED`, `expireTime` = +30 days) |
| POST | `/projects/{project}:restore` | → `Project`. Within 30 days |
| GET | `/projects/{project}/auditLog` | → `{entries: [{id, time, actorType, actorId, action, target, result, ip, details}], nextPageToken}`, newest first |

`Project` = `{name, projectId, projectNumber, displayName, state: "ACTIVE"|"DELETED", etag, authDomain, storageBucket, createTime, updateTime, deleteTime?, expireTime?}`.

The audit log holds every change to the project made through this API: the project itself, its apps, keys, service accounts and rules, Auth (`auth.*`), the Realtime Database (`rtdb.*`), the Document Database (`documents.*`) and Storage (`storage.*`). The Management API's changes to projects, apps, keys, service accounts and rules are in it too. What apps, the Admin SDKs and the public Auth, database and Storage APIs change (users, data, files, indexes, the rules of `PUT /.settings/rules.json`) is not.

`target` names what changed (a uid, a data path, a setting) and `details` at most the names of the fields or paths, never a password, secret, claim or stored value.

Project ids are 6–30 characters of `a-z0-9-`. They start with a letter, don't end with `-`, never change, and are never reused.

## Apps and config files

Every path below starts with `/projects/{project}`.

| Method | Path | Body → Response |
|---|---|---|
| GET | `/apps?platform=` | → `{apps: [App], nextPageToken}` |
| POST | `/apps` | `{platform: "WEB"\|"IOS"\|"ANDROID", displayName?, packageName? (Android), bundleId? (iOS)}` → `App` |
| GET | `/apps/{app}` | → `App` |
| PATCH | `/apps/{app}` | `{displayName?, etag?}` → `App`. Changing `packageName` or `bundleId` is `INVALID_ARGUMENT` |
| POST | `/apps/{app}:remove` | `{immediate?, etag?}` → `App`. Soft delete unless `immediate` |
| POST | `/apps/{app}:undelete` | → `App` |
| GET | `/apps/{app}/config` | → the file as a download: `firebase-config.json`, `google-services.json` (all Android apps of the project) or `GoogleService-Info.plist` |
| GET | `/apps/{app}/config?format=snippet` | → `const firebaseConfig = {…};` (web apps only) |
| GET | `/apps/{app}/sha` | → `{certificates: [{name, id, shaHash, certType}]}` (Android only) |
| POST | `/apps/{app}/sha` | `{shaHash}` → certificate. Hex with or without colons; the length decides SHA-1 or SHA-256 |
| DELETE | `/apps/{app}/sha/{sha}` | → 204 |
| GET | `/flutterOptions?web=&android=&ios=&macos=` | → `firebase_options.dart` built from the chosen app ids (at least one) |
| GET | `/adminSdkConfig` | → `{projectId, databaseURL, storageBucket}` |

`App` = `{name, appId, platform, displayName, packageName?, bundleId?, apiKeyId, state, etag, createTime, updateTime, deleteTime?, expireTime?}`.

## API keys

Every path below starts with `/projects/{project}`. Keys are not secrets. Each platform gets one key, created with its first app.

| Method | Path | Body → Response |
|---|---|---|
| GET | `/apiKeys` | → `{keys: [Key]}` |
| POST | `/apiKeys` | `{displayName?, restrictions?}` → `Key` |
| GET | `/apiKeys/{key}` | → `Key` |
| PATCH | `/apiKeys/{key}` | `{displayName?, restrictions?, etag?}` → `Key` |
| POST | `/apiKeys/{key}:rotate` | → the new `Key`. It takes over the platform and its apps; the old key works until disabled |
| POST | `/apiKeys/{key}:disable` | → `Key` |
| POST | `/apiKeys/{key}:enable` | → `Key` |

`Key` = `{name, uid, keyString, displayName, restrictions, state: "ACTIVE"|"DISABLED", platform?, rotatedFrom?, etag, createTime, updateTime}`.

`restrictions` contains at most one of the following, at most 100 entries each:
- `browserKeyRestrictions.allowedReferrers[]`: websites in Google's forms (`example.com`, `example.com/*`, `*.example.com/*`, `https://example.com:8080/path`). A `*` may only start the host (`*.`) or end the path; anything else is `INVALID_ARGUMENT`.
- `serverKeyRestrictions.allowedIps[]`: IPv4 or IPv6 addresses or CIDR ranges.
- `androidKeyRestrictions.allowedApplications[{sha1Fingerprint, packageName}]`
- `iosKeyRestrictions.allowedBundleIds[]`

It may also carry `apiTargets[{service}]`, each naming a service. `methods` is not supported and is rejected.

Auth enforces them on every client call, the token refresh and its pages (ADR-014): a refused caller gets 403 `PERMISSION_DENIED` with a `google.rpc.ErrorInfo` detail whose reason is `API_KEY_HTTP_REFERRER_BLOCKED`, `API_KEY_IP_ADDRESS_BLOCKED`, `API_KEY_ANDROID_APP_BLOCKED`, `API_KEY_IOS_APP_BLOCKED` or `API_KEY_SERVICE_BLOCKED`. Client calls are `identitytoolkit.googleapis.com`; the refresh is `securetoken.googleapis.com`.

## Service accounts

Every path below starts with `/projects/{project}`.

| Method | Path | Body → Response |
|---|---|---|
| GET | `/serviceAccounts` | → `{serviceAccounts: [{name, id, email, uniqueId, displayName, disabled, createTime}]}` |
| POST | `/serviceAccounts` | `{accountId, displayName?}` → service account. Email: `<accountId>@<projectId>.sa.<domain>` |
| DELETE | `/serviceAccounts/{sa}` | → 204. Its keys and tokens stop working |
| GET | `/serviceAccounts/{sa}/keys` | → `{keys: [{keyId, keyAlgorithm, validAfterTime, validBeforeTime?, disabled, createTime}]}` |
| POST | `/serviceAccounts/{sa}/keys` | → the key file as a download. **Shown once; Aruma does not keep the private key.** At most 10 keys |
| DELETE | `/serviceAccounts/{sa}/keys/{keyId}` | → 204 |

## Auth email: templates, SMTP and the dev mailbox

Every path below starts with `/projects/{project}/auth`. Errors from Auth keep the Identity Toolkit code at the start of the message (`INVALID_TEMPLATE : …`, `INVALID_SMTP_CONFIG : …`, `SMTP_ERROR : …`, `SMTP_HOST_PRIVATE : …`, `DEV_MAILBOX_DISABLED : …`) with status `INVALID_ARGUMENT`.

| Method | Path | Body → Response |
|---|---|---|
| GET | `/templates` | → `{templates: [Template]}`: the 4 types × 2 languages, in the order `VERIFY_EMAIL`, `PASSWORD_RESET`, `VERIFY_AND_CHANGE_EMAIL`, `RECOVER_EMAIL`, each `ar` then `en` |
| PUT | `/templates/{type}/{language}` | `{subject, body}` → `Template` with `customized: true`. The body must contain `%LINK%`; subject ≤ 200 characters, body ≤ 64 KiB |
| DELETE | `/templates/{type}/{language}` | → the built-in `Template` (`customized: false`) |
| GET | `/smtp` | → `SMTP` |
| PATCH | `/smtp` | any `SMTP` field, plus write-only `password` → `SMTP`. `password: ""` removes it; `passwordSet` is ignored. `devMailbox` pins the project's choice; `true` needs an instance that allows the dev mailbox |
| POST | `/smtp:test` | `{to}` → `{devMailbox}`. Sends a short bilingual message now, over SMTP or to the dev mailbox. A failure answers `SMTP_ERROR` with a generic message; the server's answer goes to the server log only. A host whose name resolves to a loopback, private or link-local address answers `SMTP_HOST_PRIVATE` unless the instance setting `mail.smtp_allow_private` allows it |
| GET | `/mailbox` | → `{enabled, messages: [Message]}`, newest first, at most 100. `NOT_FOUND` when the instance does not allow the dev mailbox |
| DELETE | `/mailbox` | → 204. Empties the dev mailbox |
| POST | `/users/{uid}:sendPasswordReset` | `{language?: "ar"\|"en"}` → `{link}`. The link is also emailed (or kept in the dev mailbox) |

- `Template` = `{type, language, subject, body, customized}`. `body` is HTML. The variables `%LINK%`, `%APP_NAME%`, `%EMAIL%`, `%NEW_EMAIL%` and `%DISPLAY_NAME%` are replaced when a message is written: HTML-escaped in the body, plain in the subject (line breaks removed). `%DISPLAY_NAME%` is empty in mail to an address the account has not verified (every verification and change-of-address message). The plain-text part of the email is derived from the body.
- `host` may not be a loopback, private or link-local address, nor a `localhost` name (`SMTP_HOST_PRIVATE`), unless the instance setting `mail.smtp_allow_private` (`ARUMA_MAIL_SMTP_ALLOW_PRIVATE`) is on; it defaults to on only when `public_url` is a loopback address. A name is also checked on the address it resolves to when mail is sent.
- `SMTP` = `{host, port, username, passwordSet, tls: "starttls"|"tls"|"none", senderAddress, senderName, replyTo, devMailbox}`. `devMailbox` is the effective mode: the project's choice if pinned, otherwise on exactly when the instance allows the dev mailbox and `host` is empty. An empty `senderAddress` sends from `noreply@<authDomain>`; an empty `senderName` uses the app name. The password is stored envelope-encrypted and never returned.
- `Message` = `{id, to, type, language, subject, text, html, link, createTime}`. `type` is a template type, or `TEST` for `smtp:test`.
- The dev mailbox is allowed by the instance setting `mail.dev_mailbox` (`ARUMA_MAIL_DEV_MAILBOX`), which defaults to on only when `public_url` is a loopback address. When it is not allowed, the mailbox routes answer `NOT_FOUND`. When it is allowed but the project sends over SMTP, `enabled` is `false` and earlier messages stay readable.

## Auth: Google and Apple sign-in

Every path below starts with `/projects/{project}`. Session or CLI token. Secrets are write-only: responses only say whether one is set.

| Method | Path | Body → Response |
|---|---|---|
| GET | `/auth/providers` | → `{redirectUri, providers: [GoogleProvider, AppleProvider]}`, always both, Google first |
| PATCH | `/auth/providers/google.com` | any of `{enabled, clientId, clientSecret}` → `GoogleProvider` |
| PATCH | `/auth/providers/apple.com` | any of `{enabled, servicesId, teamId, keyId, privateKey}` → `AppleProvider` |

- `GoogleProvider` = `{providerId: "google.com", enabled, clientId, clientSecretSet}`.
- `AppleProvider` = `{providerId: "apple.com", enabled, servicesId, teamId, keyId, privateKeySet}`.
- `redirectUri` is the URL to register as the OAuth redirect URI at Google and as the Return URL at Apple: `https://<authDomain>/__/auth/handler` when the project has its own `authDomain`, otherwise `<public_url>/__/auth/handler`. Show it with a copy button.
- Validation errors are `INVALID_ARGUMENT` with the Identity Toolkit code in the message (`INVALID_CONFIG : …`):
  - Google can be enabled only with a `clientId` and a `clientSecret`; Apple only with all four fields.
  - `teamId` and `keyId` are 10 characters, `A-Z0-9`. `privateKey` is the `.p8` file Apple issues (PEM, PKCS#8, P-256).
  - Fields of the other provider are refused (`clientId` on Apple, `servicesId` on Google, `clientSecret` on Apple).
  - An empty `clientSecret` or `privateKey` clears it (and the provider must then be disabled).
- An unknown provider id is `NOT_FOUND`.

## Auth: users, sign-in settings and signing keys

Every path below starts with `/projects/{project}/auth`. They act on Aruma Auth for a project the caller owns. Auth errors keep the Identity Toolkit code at the start of the message (`WEAK_PASSWORD : Password should be at least 6 characters`, `CLAIMS_TOO_LARGE`, `FORBIDDEN_CLAIM : sub`), inside the usual `google.rpc.Status`: `USER_NOT_FOUND` is `NOT_FOUND`, `EMAIL_EXISTS` and `DUPLICATE_LOCAL_ID` are `ALREADY_EXISTS`, and the rest are `INVALID_ARGUMENT`.

| Method | Path | Body → Response |
|---|---|---|
| GET | `/users?pageSize=&pageToken=&query=` | → `{users: [User], nextPageToken, totalSize}`. Ordered by uid. `query` matches an email prefix (case-insensitive) or an exact uid; `totalSize` counts the matches |
| POST | `/users` | `{uid?, email?, password?, displayName?, emailVerified?, disabled?}` → `User`. A uid is generated when omitted; the password follows the project's policy |
| GET | `/users/{uid}` | → `User` |
| PATCH | `/users/{uid}` | `{email?, password?, displayName?, photoUrl?, emailVerified?, disabled?, customClaims?}` → `User`. `customClaims` is a JSON object as a string, at most 1000 characters, without reserved names; `""` clears them. A new email or password revokes the user's sessions. `email: ""` removes the address and the `password` provider with it, so the address is free again; the password hash stays and signs in again once the user has a new email |
| DELETE | `/users/{uid}` | → 204 |
| POST | `/users/{uid}:revokeSessions` | → `User`. Refresh tokens and the ID tokens issued so far stop working (`tokensValidAfterTime` moves to now) |
| GET | `/config` | → `AuthConfig` |
| PATCH | `/config` | the `AuthConfig` fields to change (not `limits` or `updateTime`) → `AuthConfig`. `passwordMinLength` is 6 to 30, `passwordEnforcement` `OFF` or `ENFORCE`; `authorizedDomains` are bare host names or IP addresses (no scheme, port, path or wildcard, at most 100), stored in lower case without duplicates |
| GET | `/signingKeys` | → `{keys: [{kid, purpose: "id_token"\|"session_cookie", state: "next"\|"active"\|"retired", createTime, activateTime?, retireTime?}]}`. Public data only; empty until the project issues its first token |
| POST | `/signingKeys:rotate` | `{purpose, emergency?}` → `{keys}`. Normal: next becomes active and active retired, so issued tokens verify until they expire. Emergency: the active key is destroyed; Aruma refuses every token it signed at once, and verifiers that cache the JWKS (`max-age=60`) within a minute |

`User` = `{uid, email?, emailVerified, displayName?, photoUrl?, disabled, providers: [{providerId, email?}], customClaims?, hasPassword, createTime, lastSignInTime?, lastRefreshTime?, tokensValidAfterTime}`. The password hash is never returned. An anonymous user has no providers and no email.

`AuthConfig` = `{passwordEnabled, anonymousEnabled, clientSignupEnabled, enumerationProtection, authorizedDomains, passwordMinLength, passwordRequireLowercase, passwordRequireUppercase, passwordRequireNumeric, passwordRequireSymbol, passwordEnforcement, appName, updateTime, limits}`. `limits` is read-only: the values no setting changes, `{idTokenLifetimeSeconds, sessionCookieMaxSeconds, signingKeyRotationDays, requestsPerMinute, requestBurst, signUpsPerMinute, signUpBurst, passwordFailures, passwordFailureWindowSeconds, passwordBackoffMaxSeconds, emailCodeLifetimeSeconds: {VERIFY_EMAIL, PASSWORD_RESET, VERIFY_AND_CHANGE_EMAIL, RECOVER_EMAIL}}` (client calls and sign-ups are counted per address, password failures per project and email).

## Realtime Database: data and rules

Every path below starts with `/projects/{project}/database`. Session or CLI token. They act on the project's default database, `<project_id>-default-rtdb`, as an admin: rules do not apply. Writes go through the database's writer like an SDK's, so clients listening see them at once. While the server runs without `rtdb.enabled`, `GET /database` answers `enabled: false` and every other route `FAILED_PRECONDITION`. Errors keep Firebase's message (`Invalid data; Key value can't be empty or contain $ # [ ] / or .`): invalid paths and data are `INVALID_ARGUMENT`, a project at its connection or write-rate limit `RESOURCE_EXHAUSTED`.

| Method | Path | Body → Response |
|---|---|---|
| GET | (the prefix itself) | → `{name, databaseURL, enabled, devOpenRules, writeCount, size: {rows, bytes, capped}, limits: {keyBytes, pathBytes, depth, stringBytes, writeBytes, exportBytes}}`. `databaseURL` is what config files carry (ADR-018). `size` counts stored values up to 100 000 (`capped` past it) |
| GET | `/data?path=&pageSize=&pageToken=` | → `{path, exists, value?, children: [Child], nextPageToken}`. One level, as REST's `shallow=true`: `value` when the node is a leaf, else a page of its children (`pageSize` default 100, max 1000). Pages follow the keys' byte order; a page holding every child is in Firebase's key order. Read from the stored rows, so a large node is never loaded whole |
| GET | `/data:export?path=` | → the subtree as a JSON file (`Content-Disposition: attachment`), without priorities. Over 200 000 values or 16 MiB of values it is `FAILED_PRECONDITION`: use the REST API or an Admin SDK |
| PUT | `/data?path=` | `{value}` → 204. `set()`: replaces the node; `value` is in the SDKs' export format (`.priority`, `.value`, `{".sv": "timestamp"}`); `null` deletes |
| PATCH | `/data?path=` | `{value: {"<relative/path>": value, …}}` → 204. `update()`: the children are written at once |
| DELETE | `/data?path=` | → 204. Removes the node and everything below it |
| GET | `/rules` | → `{rules, etag}`: the document as stored, comments included |
| PUT | `/rules` | `{rules, etag?}` → `{rules, etag}`. Saved as written once it loads, the way `PUT /.settings/rules.json` saves it. Otherwise `INVALID_ARGUMENT` with a `BadRequest` violation on `rules` and a detail `{"@type": "type.aruma.dev/rtdb.RulesErrors", errors: [{line, column, path?, message}]}` listing every error at its 1-based line and column (characters), and `path` naming the rule (`rules/users/$uid/.write`) |

- `path` is `/`-separated from the root (`/`, `/users/amal`); keys may not be empty or hold `. # $ [ ] /` or control characters, at most 768 bytes in all and 32 deep.
- `Child` = `{key, value}` for a leaf (`truncated: true` when a string over 1000 bytes is cut; read the child's own path for all of it), or `{key, hasChildren: true}`.
- Bodies are capped at 1 MiB, like every console route; larger imports belong to the REST API.

## Cloud Storage: files, rules and settings

Every path below starts with `/projects/{project}/storage`. Session or CLI token. They act on the project's bucket as an admin: rules do not apply. While the server runs without `storage.enabled`, `GET /storage` answers `enabled: false` and every other route `FAILED_PRECONDITION`. Every change is in the audit log.

| Method | Path | Body → Response |
|---|---|---|
| GET | (the prefix itself) | → `{bucket, enabled, limits?: {objectBytes, projectBytes, metadataBytes, headerFieldBytes, listMaxResults, uploadSessionSeconds, requestBytes}}` |
| GET | `/objects?prefix=&pageSize=&pageToken=` | → `{prefixes: [string], items: [Object], nextPageToken?}`: one folder's subfolders and files. `prefix` is empty for the root, else ends in `/`; `pageSize` is at most `listMaxResults` |
| GET | `/object?name=` | → `Object` |
| PATCH | `/object?name=` | any of `{contentType, contentEncoding, contentDisposition, contentLanguage, cacheControl, metadata}` → `Object`. A `null` field is deleted; `metadata: null` clears the custom metadata, and a `null` key in it deletes that key |
| DELETE | `/object?name=` | → `{}` |
| GET | `/object:download?name=` | → the bytes, always as an attachment |
| POST | `/object:createToken?name=` | → `Object` with a new download link |
| POST | `/object:deleteToken?name=` | `{token}` → `Object`. Revoking the last token makes another at once |
| POST | `/uploads` | `{name, size, contentType?, contentEncoding?, contentDisposition?, contentLanguage?, cacheControl?, metadata?}` → `{uploadUrl, bucket, name, size, startBy, expireTime}`. The bytes go to `uploadUrl` with the resumable protocol; the first must arrive before `startBy`, the last before `expireTime`. The URL is a credential |
| GET | `/rules` | → `{published, source, rulesetName, updateTime?}`. `published: false` while the locked default runs |
| PUT | `/rules` | `{source, rulesetName?}` → `{published, source, rulesetName, updateTime, issues}`. A source that does not compile is `INVALID_ARGUMENT` with its issues, and nothing is saved |
| POST | `/rules:validate` | `{source}` → `{valid, issues}`. Saves nothing |
| GET | `/usage` | → `{usedBytes, reservedBytes, objects, quotaBytes}`. `quotaBytes: 0` is unlimited |
| GET | `/cors` | → `{cors: [{origin, method, responseHeader, maxAgeSeconds}]}` |
| PUT | `/cors` | `{cors}` → the same. An empty list removes the rules |

- `Object` = `{name, bucket, size, contentType?, contentEncoding?, contentDisposition?, contentLanguage?, cacheControl?, metadata, downloadTokens, downloadUrls, generation, metageneration, md5Hash, crc32c, timeCreated, updated}`.
- An issue of `/rules` and `/rules:validate` is `{sourcePosition?: {fileName, line, column, currentOffset, endOffset}, description, severity}`.

## Document Database: data, rules, indexes and usage

Every path below starts with `/projects/{project}/documents`. Session or CLI token. They act on the `(default)` database as an admin: rules do not apply. While the server runs without `documents.enabled`, `GET /documents` answers `enabled: false` and every other route `FAILED_PRECONDITION`. Errors keep Firestore's codes and messages. Every change is in the audit log.

| Method | Path | Body → Response |
|---|---|---|
| GET | (the prefix itself) | → `{enabled, databaseId, name, limits?: {pageSize, collectionsPageSize, maxPageSize, documentBytes, fieldDepth, requestBytes, recursiveDeleteDocs}}` |
| GET | `/collections?path=&pageSize=&pageToken=` | → `{collectionIds, nextPageToken?}`. `path` is a document, or empty for the root |
| GET | `/documents?path=&pageSize=&pageToken=&fields=` | → `{documents: [Document], nextPageToken?}` in id order. `path` is a collection; `fields=false` leaves the fields out |
| POST | `/documents?path=` | `{documentId?, fields}` → `Document`. `path` is a collection; the server makes an id when none is given |
| POST | `/documents:recursiveDelete` | `{path}` → `{deleted, done}`. A document or a collection and everything below it, at most 5,000 documents a call; repeat until `done` |
| GET | `/document?path=` | → `Document` |
| PATCH | `/document?path=` | `{fields, updateMask?, exists?, updateTime?}` → `Document`. Without `updateMask` the edit replaces every field; a path in the mask and not in `fields` is deleted. `exists` and `updateTime` are preconditions |
| DELETE | `/document?path=` | → `{}`. Subcollections stay |
| GET | `/rules` | → `{published, source, rulesetName, updateTime?}` |
| PUT | `/rules` | `{source, rulesetName?}` → as for Storage |
| POST | `/rules:validate` | `{source}` → `{valid, issues}` |
| POST | `/rules:simulate` | `{method: "get"\|"create"\|"update"\|"delete", path, auth?: {uid, provider?, email?, emailVerified?, name?, phoneNumber?}, data?, source?}` → `{allowed, statements: [{line, column, methods, outcome, message?}], issues}`. The Rules Playground: it judges by `source`, or by the published rules, and writes nothing |
| GET | `/rulesets?pageSize=&pageToken=` | → `{rulesets: [{name, createTime, current}], nextPageToken?}`, newest first |
| GET | `/rulesets/{ruleset}` | → `{name, createTime, source}` |
| GET, POST | `/indexes` | GET → `{indexes}`. POST `{collectionGroup, index}` → the build's operation |
| DELETE | `/indexes/{group}/{id}` | → `{}` |
| GET | `/fields` | → `{fields}`: the single-field exemptions |
| PUT, DELETE | `/fields?group=&field=` | PUT `{indexConfig: {indexes}}` → operation; no indexes exempts the field. DELETE returns the field to the default |
| GET | `/ttl` | → `{fields}`: the TTL policies |
| PUT, DELETE | `/ttl?group=&field=` | Sets or removes a TTL policy → operation |
| GET | `/operations` | → `{operations}`: index and field changes, oldest first |
| GET | `/usage?period=` | `60m`, `24h` (the default), `7d` or `30d` → `{period, start, end, granularity, totals, hours}`, each row `{hour, reads, writes, deletes, listenersPeak, connectionsPeak, rulesAllows, rulesDenies, rulesErrors}` |

- `Document` = `{name, path, id, missing, fields?, createTime?, updateTime?}`. `fields` holds values in Firestore's REST form (`{"stringValue": "…"}`). `missing: true` marks a document that does not exist and has subcollections.
- `index`, `indexConfig`, the fields and the operations have the shapes of Firestore's Admin API.
