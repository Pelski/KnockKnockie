# Wire contract, round 2 (server ⇄ apps ⇄ integrations)

This file is the single reference for what changed on the wire. Everything not listed here is as in the first round.
`testdata/vectors.json` has one case per signed message (`kind`: `api`, `pair`, `decision`, `end`, `end_grant`,
`end_all`, `pass`); the shape of the file is unchanged. All times are RFC 3339 UTC without fractions.

## 1. Signed messages

Lines are joined with `\n`, no trailing newline; signatures are raw `r||s`, base64url without padding (as before).

| Purpose | Message |
|---|---|
| Decision (**changed**) | `kk-decision-v1\n<requestId>\n<challenge>\n<approve\|deny>\n<ttlSeconds>\n<app\|all>\n<appId>\n<host>\n<ip>\n<code>` |
| End one grant (**new**) | `kk-end-grant-v1\n<sessionId>\n<challenge>\n<appId\|*>` |
| Take back a refusal (**new**) | `kk-undo-v1\n<requestId>\n<challenge>` |
| Decision that binds the session (**new**) | `kk-decision-v2\n<requestId>\n<challenge>\napprove\n<ttlSeconds>\n<app\|all>\n<appId>\n<host>\n<ip>\n<code>\n<network\|address>` |

Unchanged: API request, pairing proof, end one session (`kk-end-v1`), end all, pass.

- `<app|all>` is the **scope** the signer chose; `<appId>` is **always the request's own app id** (`request.app.id`),
  also when the scope is `all`, and also for a deny. For a deny send scope `app`, the request's app id and ttl `0`.
- `<host>`, `<ip>`, `<code>` come from the request as before; the server rebuilds the message from its own record, so a
  signature over anything else is `403 bad_signature`.
- `<appId>` of an implicit app is the host (`stats.example.com`); a configured app has the id the owner gave it.
- `kk-end-grant-v1`: `<sessionId>` and `<challenge>` are the session's; `<appId|*>` is the grant's `app` as listed in
  the session (`*` for an "everything" grant). **The session's `challenge` changes whenever a grant is added to the
  session or one is ended**, so a signature made earlier cannot end a grant that was given again later: always sign
  over the challenge of the session as last read (`Session.challenge` in `/v1/state`, refreshed after every change).
- A configured app's id has no dot (a host's own name is the id of its implicit app); the implicit app id is the host.
- `kk-decision-v2` is an approval that **binds its session** to where the browser knocked from: `address` (the IPv4 address, the
  IPv6 /64) or `network` (IPv4 /24, IPv6 /64). It is the v1 message with the binding as an extra last line, used only when the
  decision body carries `bind`; without `bind` the message is v1, unchanged. A deny never binds. Vectors:
  `approve_bind_address`, `approve_bind_network_ipv6` (cases of kind `decision` whose parts have `bind`).

## 2. Device API (`X-KK-Auth`) changes

### Views

```
Request  { id, challenge, code, state, host, path, ip, country, userAgent, client, createdAt, expiresAt,
           decidedAt, decidedBy,
           app: { id, name, shared? },           // always present, never null; shared: true only when the app is shared
           scope: "app" | "all" | null,          // the scope of the decision once decided, else null
           bind?: "network" | "address" }        // what an approval bound its session to by itself
Session  { id, challenge, requestId, host, ip, country, client, createdAt, expiresAt, lastSeenAt, lastIp,
           grants: [ Grant ],                    // 1..50 live grants; expiresAt = the latest grant expiry
           bind?: "network" | "address",         // in force: the stricter of the settings and the session's approvals
           bindIp?: string }                     // with bind: the address, or the network in CIDR form
State    { …, sessionBind: "off" | "network" | "address" }   // what the settings bind every session to; absent = off
Grant    { app: "<appId>" | "*", appName: string | null, expiresAt, requestId, approvedBy }
Entry    { id, kind, host, path, ip, country, client, count, at,
           app: { id, name, shared? } }          // always present
```

- `Session.host` and `Session.requestId` are those of the knock that created the session; later grants have their own
  `requestId`.
- `Grant.app == "*"` is "everything" and has `appName: null`: the apps show their own localized word for it.
- `approvedBy`: the key id (16 hex) of the device that decided, or `key:<apiKeyId>` when an integration key decided.
- A `Session` is listed while at least one grant is live. Ending a session ends all its grants.
- **Shared apps.** An app can be marked `shared: true` (settings `apps[].shared`, default `false`, omitted when false; shown as
  `app.shared` where an app is named: requests, webhooks, `policy/test`). It comes with every approval: a session that holds
  at least one live grant, for any app, is also let into every shared app, for as long as it holds such a grant. Nothing is
  listed for it (no grant is created, `Session.grants` is unchanged) and it never widens another app. A browser with no
  grant knocks at a shared app as usual, and that approval is a grant for that app alone. Block rules, the ambiguity rules
  and `uncertain` paths work unchanged; an `uncertain` path is covered by an "everything" grant only. `policy/test` adds
  the note `shared app: covered by any approval`; it cannot know about sessions.

### Decisions

`POST /v1/decisions` body: `{ requestId, decision, ttlSeconds, scope, bind?, signature }`; `scope` is `"app"` or `"all"` and is
required (for a deny use `"app"`). `bind` (`"network"` or `"address"`, approvals only) binds the session the approval
makes, or the one it adds a grant to, to where this knock came from; the signature is then over `kk-decision-v2`.
Answer and errors as before: `{ request }`; 404 `unknown_request`, 409 `already_decided`, 410 `expired`, 403
`not_approver` / `bad_signature`, 400 `bad_request` (also an unknown scope, an unknown binding, or a deny with `bind`).

### Session binding

What every session is bound to is a setting (`sessions` in the settings document: `bind` off/network/address,
`bindCountry`, `bindBrowser`, `onMismatch` end/refuse, `idle`). A bound session used from elsewhere (another address or
network, country, or User-Agent) is refused, and with `onMismatch: "end"` (the default) ended at once for everyone, with
the session.ended reason `address changed`, `country changed` or `browser changed`. A bound approval is collected only from
where the knock came from; with `end` a collection from elsewhere withdraws it. With `idle` a session nobody has used for
that long ends (reason `idle`). The apps see the session disappear; nothing else changes for them.

The server holds the asked `ttlSeconds` of an approval to `min_session`..`max_session` (the signature still covers the
asked value). An approval's answer therefore also carries `ttlSeconds`: the duration actually given, in seconds. It is
absent for a deny and from servers that predate it; a client that sees a value different from the one it asked for may
tell the person. The integration API's `POST /api/v1/decisions` answers the same.

### Taking back a refusal

A refused request blocks its address from asking again (`deny_block`, 30 minutes by default) and the refused browser sees
the refused page. A mistaken refusal can be **taken back** while that block is in force: the block on the address is
lifted, the browser that was refused is shown the landing page on its next load (the refused page reloads itself every
12 seconds) and can knock again at once. **Taking back approves nothing**, and the per-address knock limits still apply.

`POST /v1/undo` body `{ requestId, signature }`, signature over `kk-undo-v1\n<requestId>\n<challenge>` where `<challenge>`
is the refused request's own challenge (the same key and the same approver rules as a decision; no presence check is
needed, nothing is let in). Answer `{ request }` (a `Request` with `state: "denied"` and `undone: true`).

- `404 unknown_request`; `403 not_approver` / `bad_signature`; `400 bad_request`.
- `409 nothing_to_undo`: the request is not refused, or its block has run out (or the server restarted: blocks are kept in
  memory), or a newer refusal of the same address replaced it (undo that one).
- **Idempotent**: repeating a successful undo answers `200` again with the same request, changes nothing and sends no
  second event.
- The integration API has `POST /api/v1/undo` with the same body plus optional `keyId`: with `keyId` it relays what a paired
  device signed (scope `relay`, the signature required); without it a key with scope `approve` or `admin` takes the
  refusal back by itself (no signature; the console does this).

What the views carry (all optional; absent when false or unknown). In **Entry** of a refused request (`kind` `denied`):

```
undoable: true        // only while the block is in force; then also:
blockedUntil: <time>  // until when the address cannot ask again
challenge: string     // the refused request's challenge: sign kk-undo-v1 over it
undone: true, undoneAt: <time>, undoneBy: string | null    // once taken back ("refusal taken back by <name>")
```

and `Request` (as returned by decisions and undo) gets `undone: true` once taken back. `GET /v1/state` (and the integration
state) gets an optional list of the addresses that are blocked right now, newest block first, for a "Refused, still
blocked" section:

```
blocked: [ { requestId, challenge, ip, country, host, path, client, app, since, until } ]   // each one is undoable
```

Webhook event `request.undone`: `{ requestId, host, app, ip, undoneBy, undoneAt }` (`undoneBy` is the device's key id or
`key:<id>`, as `decidedBy`). History says what happened: the entry of the refusal shows `undone`.

### Endings

`POST /v1/endings` takes one of:

```
{ sessionId, signature }                    // kk-end-v1: ends the whole session
{ sessionId, appId, signature }             // kk-end-grant-v1: ends one grant; appId is a grant's `app` or "*"
{ all: true, timestamp, signature }         // kk-end-all-v1
```

Answer `{ sessions }` (the open ones). 404 `unknown_session` also covers a grant the session does not have;
the other errors are as before (`bad_signature`, `not_approver`, `stale`, `bad_request`). Ending the last grant ends
the session.

### Push data (APNs custom dict `knock`, FCM data)

New keys, all strings: `appId`, `appName`. Everything else as before (`requestId`, `challenge`, `code`, `host`, `ip`,
`expiresAt`, `deviceId`, `server`, and for FCM `title`, `body`, `country`). A notification action lets in for 1 hour
with scope `app` and the `appId` from the push data.

### More data (additive; every field optional, absent or `null` when the server does not know)

The apps and the console show more of what the server knows. Nothing that exists changes name or meaning; a client that
ignores these fields works as before, and a client must cope with any of them being missing (an older server).

```
Request  (pending ones, in /v1/state and /api/v1/state)
  + attemptsFromAddress: int       // knocks from this address in the last 24 hours, this one included (>= 1)
  + letInBefore: bool              // an approval for an earlier request from this ADDRESS still stands or ran out by itself
                                   // (ended or revoked ones, and withdrawn ones, do not count). The address can be shared
                                   // (a network, a VPN): word it as "this address", never as "this person"

Session
  + lastHost: string | null        // the host of the last request this session let through
  + lastPath: string | null        // its path (never a query; never anything under the reserved prefix). Paths that carry
                                   // capability tokens are stored here as they are: see the docs
  + requests: int                  // how many gated requests the session has let through since it was made
  + approvedBy: string | null      // the NAME of the device or integration key that approved the latest grant
Grant
  + approvedByName: string | null  // the name of the device or key behind Grant.approvedBy (null when it was removed)

Entry    (history, in /v1/state and /api/v1/state)
  + outcome: "let_in" | "denied" | "expired" | "withdrawn" | "refused" | "blocked"
                                   // let_in/denied/expired/withdrawn: a knock that was decided (or timed out, or whose
                                   // approval was taken back); refused: a visitor was turned away (landing page, no
                                   // knock, failed pass); blocked: a block rule turned the request away
  + decidedBy: string | null       // the NAME of the device or key that decided (knocks only)
  + decidedAt: time | null
  + ttlSeconds: int | null         // how long the approval was for (let_in only)
  + scope: "app" | "all" | null    // the scope of the decision (knocks only)
  + requestId: string | null       // the knock, when the entry is one (it is then also `id`)
```

`Entry.kind` keeps its values (`approved`, `denied`, `expired`, `page`, `other`, `pass`, as today); `outcome` is the same
information in plain words. `count` is more than 1 only for aggregated refusals.

## 3. Integration API (`/api/v1`, on the API listener)

`Authorization: Bearer kk_<keyId>_<secret>`: `keyId` is 12 lowercase hex characters, `secret` 43 base64url characters
(256 bits). The secret is shown once, at creation. Any bad, unknown or removed key is `401 {"error":"unauthorized"}`
with no detail. Per-key and per-address rate limits answer `429 {"error":"rate_limited"}` with `Retry-After`. Bodies are
JSON (`Content-Type: application/json`); unknown fields are `400 bad_request`. **Body limit: 64 KiB on the app API
listener, for every call.** The one exception is `PUT /api/v1/settings`, which takes up to 1 MiB (a logo is base64 inside
the document) on the console listener (`admin_listen`) and over the admin socket only; on the app API it answers
`413 payload_too_large` above 64 KiB. A reverse proxy in front of the app API should use the same 64 KiB
(`client_max_body_size 64k`); in front of the console, 1 MiB.

A call without a well-formed bearer token is a plain `401` that is not counted against the address; only a well-formed
token that fails counts (5 an hour per address, then `429` for further failing tokens). A valid key is never refused for
that reason.

Scopes: `read`, `relay`, `approve`, `admin`. `admin` includes `read`; it does not include `relay` or `approve`. A call
without the scope is `403 {"error":"scope"}`.

**The admin scope is honoured on the app API listener only when the server runs with `api_admin=true` (default
`false`).** Without it, a key's `admin` scope (and the `read` it implies) is not honoured on that listener: admin routes
answer `403 {"error":"admin_listener_only"}`, other routes `403 scope`. It is always honoured on the console listener
(Bearer or a signed-in session) and over the admin socket. Keys with an explicit `read`, `relay` or `approve` scope work
on the app API as before.

Errors are `{"error": "<code>"}`, with an optional `"details": ["…"]` for validation. Codes: `unauthorized` 401,
`scope` 403, `signature_required` 403, `bad_signature` 403, `not_approver` 403, `unknown_request` 404,
`unknown_session` 404, `unknown_device` 404, `unknown_key` 404, `unknown_webhook` 404, `unknown_pairing` 404,
`not_found` 404, `already_decided` 409, `expired` 410, `stale` 400, `bad_request` 400, `invalid` 400 (settings or a
webhook failed validation; see `details`), `etag_mismatch` 412, `fixed` 422 (a setting is fixed by the config file or
environment), `payload_too_large` 413, `unsupported_media_type` 415, `rate_limited` 429, `too_many_streams` 429,
`admin_listener_only` 403, `no_push_registration` 409, `storage_error` 500.

### read

- `GET /api/v1/state` →
  ```
  { serverName,
    devices: [ { keyId, name, approve } ],     // every paired device; no secrets. `approve` says whom to push for
    pending: [ Request ], sessions: [ Session ], entries: [ Entry ] }   // same views as for devices
  ```
- `GET /api/v1/events`: server-sent events, exactly as for devices (`: connected`, then `event: change` / `data: {}`,
  `: keepalive` every 25 s; at most 3 streams per key).

### relay and approve

- `POST /api/v1/decisions` body `{ requestId, decision, ttlSeconds, scope, bind?, keyId?, signature? }` → `{ request }`.
  - `relay`: `keyId` is a **paired device's** key id (it must be an approver) and `signature` that device's signature
    over the decision message (§1). Missing either: `403 signature_required`; unknown or non-approving device:
    `403 not_approver`; wrong signature: `403 bad_signature`. The integration only forwards what a device signed.
  - `approve`: the key itself decides: send neither `keyId` nor `signature`. `decidedBy`/`approvedBy` is `key:<id>`. A key
    with both scopes uses the relay path when `keyId` is present.
- `POST /api/v1/endings`: the three bodies of §2 (`sessionId`, `sessionId`+`appId`, `all`+`timestamp`), plus the same
  `keyId` + `signature` for `relay`. For `approve` send no `keyId`/`signature` (and no `timestamp` for `all`).
  Answer `{ sessions }`.

### admin

- `GET /api/v1/settings` → `{ etag, settings, fixed: [ "<path>", … ] }`; `PUT /api/v1/settings` body
  `{ etag, settings }` (the whole document) → the same shape. `412 etag_mismatch` when the stored document changed
  since `etag`; `400 invalid` with `details` when validation fails (the same checks as the config file); `422 fixed`
  when a field listed in `fixed` differs from its fixed value. `settings`:
  ```
  { rules: [ { id, name?, match: ["host[/path]", …], from?: ["CIDR", …], action: "allow"|"challenge"|"block" } ],
    apps:  [ { id, name, match: ["host[/path]", …], shared?: bool } ],
    defaultAction: "challenge", blockStatus: 403,
    limits:    { pendingTtl, collectTtl, ticketTtl, ipLimit, ipWindow, minuteLimit, hourLimit, denyBlock, minSession, maxSession },
    retention: { entriesRetention, maxEntries, requestsRetention, maxRequests, maxSessions },
    push:      { title, body },
    page:      { title, lang, accent, background, text, font, landing, refused, waiting: [ … ], lineSeconds, logo } }
  ```
  `page.refused` is the line under the scattering dots of the refused page (1-200 characters; an empty value in a `PUT` keeps the current one). Durations are strings (`"120s"`, `"10m"`, `"14d"`). `page.logo` is base64 of a PNG or SVG (≤ 256 KiB) or `""` for the
  built-in mark. Limits on size: at most 200 rules, 100 apps, 20 patterns and 20 networks per rule or app.
- `GET /api/v1/meta` → `{ version, fixed: [..], cookieDomain, publicUrl, consoleUrl, listeners: { gate, api, admin }, features: { push: ["apns","fcm"] } }`.
- `POST /api/v1/policy/test` body `{ url, ip }` → the reading of the path **as typed** (what a proxy that forwards the raw
  path hands the gate), with `browser` beside it when the percent-encoded form a browser sends differs:
  ```
  { host, path, normalizedPath, ambiguous, uncertain, hostWide, action, ruleId, app: {id,name,shared?}, notes: ["…"],
    browser?: { path, normalizedPath, ambiguous, uncertain, hostWide, action, ruleId, app, notes } }
  ```
  Nothing is encoded silently. `path` is the path as given (a `#` stays in it). `ambiguous`: the path is not already in
  its normal form (see rules docs), so no rule matches it through a path and it belongs to no app narrower than its host.
  `uncertain`: ambiguous on a host that has apps narrower than itself; the gate refuses it outright (nobody can knock for
  it) and only an "everything" grant covers it; `action` still reads `challenge`. `hostWide`: a rule without a path part
  decided an ambiguous path. `normalizedPath` is the normal form, or the path as received when it is ambiguous. For a
  host outside `cookie_domain` the answer has `note` and `action` `allow` or `refuse`, decided by `outside_domain`.
- `GET /api/v1/devices` → `{ devices: [ { id, name, platform, keyId, fingerprint, approve, passHosts, createdAt, lastSeenAt, push } ] }`;
  `POST /api/v1/devices` body `{ name, platform?, publicKey, approve, passHosts }` (`platform` `ios`|`android`|`other`,
  default `other`; `publicKey` is X9.63, base64url) → `201` the device; `DELETE /api/v1/devices/<id>` → `{}`.
- `POST /api/v1/pairings` body `{ name?, approve?, passHosts? }` → `201 { id, link, code, url, expiresAt }`;
  `GET /api/v1/pairings/<id>` → `{ state: "pending"|"paired"|"expired", device? }`.
- `GET /api/v1/keys` → `{ keys: [ { id, name, scopes, createdAt, lastUsedAt } ] }` (never the secret);
  `POST /api/v1/keys` body `{ name, scopes: [..] }` → `201 { id, name, scopes, key: "kk_…" }` (the only time the key is
  shown); `DELETE /api/v1/keys/<id>` → `{}` (also takes back the approvals and sessions that key made).
- `GET /api/v1/webhooks` → `{ webhooks: [ { id, url, events, hasSecret, createdAt } ] }`; `POST /api/v1/webhooks` body
  `{ url, secret?, events }` → `201 { id, url, events, secret }` (`secret` is generated when omitted and returned only
  here); `PUT /api/v1/webhooks/<id>` body `{ url?, secret?, events? }`; `DELETE /api/v1/webhooks/<id>`;
  `POST /api/v1/webhooks/<id>/test` (sends a `webhook.test` event; answers the delivery result);
  `GET /api/v1/webhooks/<id>/deliveries` → the last 20 results `{ id, event, at, status, ok, attempt, error? }`.
  Events: `request.created`, `request.decided`, `request.expired`, `session.created`, `session.ended`,
  `device.paired`, `device.removed`. `url` is `https`, or `http` to a loopback/private address; link-local and
  metadata addresses are refused.
- `GET /api/v1/sessions` → `{ sessions: [ Session ] }`; `DELETE /api/v1/sessions/<id>` → `{}`.
- `GET /api/v1/status` → what the console's setup guide shows:
  `{ gate: { seenAt, host, calls, secretSet }, devices: { total, approvers, push }, push: <as GET /push>, setupOpen, now }`.
  `gate.seenAt` (time or `null`) is the last request that came **with the right proxy secret**: proof that the proxy asks
  the gate; `host` is the host it asked about; `calls` counts them since the server started.
- `GET /api/v1/setup/snippets` → `{ gate, site, secretOption, secretVar, caddy, traefik, nginx }`: ready-made proxy
  configuration for one protected site with this server's values (gate address, reserved prefix, cookie domain). The
  proxy secret is never in them: they read it from the environment variable named by `secretVar`.
  `cdn` is `{ env, caddy, traefik, nginx }`: what changes behind a CDN (the address and country headers for the gate's
  settings, and a no-cache response header for protected sites).
- `GET /api/v1/setup/signin[?host=<sign-in host>]` (admin) → `{ providers: [ { id, name, hint, facts: [string],
  extra?: { key, label, default }, paths: [ { path, label } ], snippets: { caddy, traefik, nginx } } ] }` for the
  setup guide's "Sign-in page" step: `authentik`, `authelia`, `keycloak`, `zitadel`, `pocketid`, `other`. `snippets` put
  the gate before the provider's forward auth (Caddy `route`, Traefik middleware order, and for nginx two hops, because
  nginx runs one `auth_request` per location); `paths` are the provider's token and discovery endpoints (`{realm}` and
  `{slug}` stand for `extra`), which the guide can add as `allow` rules by exact path. `host` only goes into the
  snippets' text; anything that is not a host is replaced by `auth.<cookie_domain>`.
- Push credentials, set at run time and stored in `<state_dir>/push.json` (mode 0600). **No call ever returns the
  credentials**, only what identifies them. Values set by the configuration or the environment win and are `fixed`.
  - `GET /api/v1/push` → `{ apns: P, fcm: P }`, `P = { configured, source: "config"|"console"|null, fixed, keyId?, teamId?,
    bundleId?, environment?, projectId?, clientEmail? }`.
  - `PUT /api/v1/push/apns` body `{ key, keyId, teamId, bundleId, environment? }` (`key` is the contents of the `.p8`;
    `environment` `production` (default) or `sandbox`); `PUT /api/v1/push/fcm` body `{ serviceAccount }` (the service
    account JSON as a string). Validated before they are kept: `400 invalid` with `details` such as `keyId: …`. Answer: the
    new `GET /push`. `DELETE /api/v1/push/apns` and `/fcm` remove them. A fixed provider answers `422 fixed`.
  - `POST /api/v1/push/test` body `{ deviceId }` → `{ ok, provider, answer }`: sends a test notification (no knock data:
    nothing to approve) to that device through its provider and returns the provider's own answer (`answer`).
    `409 no_push_registration` when the device has none.


### First run (console listener only)

On a **truly first start** (none of `keys.json`, `devices.json`, `sessions.json`, `settings.json` exists in the state
directory) and with option `setup_link` on (default), the server prints once, as a plain line on stderr only,
`<console_url>/setup#<token>` (the path alone when `console_url` is not set; also `http://127.0.0.1:<port>/setup#…` when
the console listens on loopback). The structured log has only the event `setup_link_issued` (`validMinutes`, `until`): never the token. On any later start, or with
`setup_link` off, no link is made, the gate window never opens, and only the command-line hint is printed. The token is 256 random bits kept only as a hash, valid for 30 minutes and one use, and
refused as soon as any admin key exists. `GET /setup` serves the console; the page takes the token from the fragment and
posts it:

- `POST /ui/setup` body `{ token }` → `{ csrf, keyId, name: "Console", scopes: ["admin"], serverName, version, address,
  network, key: "kk_…" }`, a console session cookie, and (over https, with `console_url` set) a **gate session cookie**
  (`session_cookie`, `Domain=cookie_domain`, one hour) that lets this browser through the gate to the console host's
  application and nothing else, recorded as approved by the new key (removing the key takes it back): the window closes
  with the token and no phone can be paired before the console is used. `key` is the first admin key, shown this once. `403
  setup_unavailable` for a wrong, used or expired token (or when an admin key exists), `429 rate_limited` after repeated
  wrong tokens (like sign-in; a valid token is never refused), `403 https_required` over plain http (except on this
  machine).
- The route exists on the console listener only. While the window is open (a live token, no admin key) **and**
  `console_url` is set, the gate answers `200` (no approval) for exactly `GET|HEAD /setup`, `/ui/app.js`, `/ui/app.css`,
  `/ui/mark.svg`, `/ui/favicon-light.svg`, `/ui/favicon-dark.svg`, `/ui/session` and `POST /ui/setup` on the console host: no phone can be paired before the first admin
  key exists, so the page that creates it cannot sit behind an approval. A `block` rule still wins.
- `/ui/login` and `/ui/session` also return `address` (the client address the console sees) and `network` (that address
  as a `/32`, or the `/64` around an IPv6 address): "add my network" in the console. `addressShared` is `true` when that
  address is loopback, private, CGNAT, link-local, or the TCP peer itself (the proxy's or a container network's address,
  the same for every visitor): the console then offers no prefill and asks for confirmation before a rule from such a
  range or an unrestricted `allow *`.
- `console_url` must be inside `cookie_domain` and must not be the host of `public_url` (configuration error otherwise).
- Push: a service account uploaded in the console must have `token_uri` exactly `https://oauth2.googleapis.com/token`.
- The console marks calls its timers make with `X-KK-Poll: 1`; the server ignores such a call for the idle timeout only
  for `GET` on `/status`, `/devices`, `/settings`, `/push`, `/sessions` (and `/state`, `/events`, `/pairings/<id>` always).

## 4. Webhook deliveries

`POST <url>`, `Content-Type: application/json`, body `{ "id": "<delivery uuid>", "event": "<name>", "at": "<time>", "data": { … } }`.
Headers: `X-KK-Timestamp: <unix seconds>`, `X-KK-Event: <name>`,
`X-KK-Signature: v1=<hex HMAC-SHA256(secret, timestamp + "." + body)>`, over the exact body bytes. Receivers should
reject timestamps more than 5 minutes off. A `2xx` is success; anything else (or a timeout of 5 s) is retried with
backoff (5 s, 15 s, 45 s, 2 min, 5 min) for at most 10 minutes. Redirects are not followed.

```
request.created  { requestId, challenge, code, host, path, ip, country, userAgent, client:{browser,system,device},
                   app:{id,name,shared?}, createdAt, expiresAt }
request.decided  { requestId, host, app:{id,name,shared?}, state: "approved"|"denied", scope: "app"|"all"|null, bind?, decidedBy, decidedAt }
request.expired  { requestId, host, app:{id,name,shared?}, expiresAt }
session.created  { sessionId, requestId, host, ip, country, client, createdAt, expiresAt, grants:[Grant] }   // also when a grant is added to a session
                 // (requestId is the request that was just approved)
session.ended    { sessionId, reason, app? }                                         // reason: expired|ended|ended by admin|replaced|approver removed|grant ended|
                 // idle|address changed|country changed|browser changed;
                 // `app` (a grant's app id or "*") is present when only one grant ended and the session lives on
device.paired    { deviceId, name, platform, keyId, approve }
device.removed   { deviceId, keyId }
webhook.test     { webhookId }
```

`request.created` carries everything needed to notify a person and to build the decision message
(`requestId`, `challenge`, `code`, `host`, `ip`, `app.id`; the signer adds scope and ttl).
