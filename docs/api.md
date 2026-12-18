# The integration API

`/api/v1` is for other software: a home-automation system, a script, a different approval app, a dashboard. It uses **API keys**, not the
device signatures of the Knockie apps. (The phone protocol, `/v1/...` with `X-KK-Auth`, is a different thing; its contract is in
`server/WIRE.md`.) Everything the console shows is built on this API, so anything you can do there you can do with `curl`.

The examples assume

```sh
export KK=https://knock.example.com          # the API host (public_url): read, relay and approve keys. The examples were run against http://127.0.0.1:8081
export KK_ADMIN=https://console.example.com  # the console host: admin calls. Run against http://127.0.0.1:8082 (see "Where it is served")
export KK_KEY=kk_c52232170898_Otk1gqkLkAnJ_R5Y88bk6AtxAQZTMa6HDamTPhaO2dU   # a key; this one is an example
```

`$KK_KEY` stands for whichever key the call needs (an `admin` key for the admin calls, a `read` key for the state, and so on).

## Where it is served

The same handlers answer on three places, but **the `admin` scope is not honoured on the public API host by default**:

| Place | Who | Authentication | `admin` calls |
|---|---|---|---|
| the API listener (`api_listen`), published as `public_url` (`$KK`) | clients anywhere | `Authorization: Bearer <key>` | **refused** with `403 admin_listener_only`, unless `api_admin` is `true` |
| the admin listener (`admin_listen`), the console host (`$KK_ADMIN`) | the web UI, and scripts | the console's session cookie, or a Bearer key | yes |
| the admin socket | the `knockknockie` command | the socket's permissions | yes |

`read`, `relay` and `approve` keys work on the API listener as before (that is where phones and integrations live). The `admin` scope (and the `read` it implies) works only on the
admin listener, which you publish **behind the gate** (see [console.md](console.md)): so a leaked admin key is not enough, the holder must also get past the gate. A script that
needs the admin API from elsewhere reaches `$KK_ADMIN` the way any client reaches a gated host: with a signed **pass** ([own-clients.md](own-clients.md)) for the console host. Setting
`api_admin: true` makes the API host honour admin keys too; do that only if you accept an admin key being usable by anyone who has it, from anywhere, and prefer the proxy refusing `/api/`
for admin paths. See [security.md](security.md).

In the examples below, calls to `$KK_ADMIN` are admin calls; everything else uses `$KK`.

## Keys and scopes

A key looks like `kk_<12 hex>_<43 characters>`: an id and a 256-bit secret. The server stores only a hash and shows the key **once**, when it
is created. Send it as `Authorization: Bearer kk_...`. A bad, unknown or removed key is always `401 {"error":"unauthorized"}`, with no
detail. There can be at most 50 keys. Authentication comes **first**: a request with no token, or a token that is not even shaped like a key, is a plain `401` and counts for nothing; only a
well-formed token that turns out to be wrong counts against the sender's address (five a window, like pairing), and **a valid key is never refused because of that count**, so a web page
or a stranger cannot lock your integrations out by guessing. The same holds for the console's sign-in.

Create the first one on the server. The command prints the key and a line saying that this is the only time it is shown (the key goes
to standard output, the note to standard error, so the order of the two lines can vary); `--scope` can be repeated or given a comma list:

```sh
$ knockknockie keys create --name console --scope admin
key 25f80469dd28 (console) created with scopes admin. This is the only time the key is shown.
kk_25f80469dd28_E6Iph1tnZtm2HK__c-xXGcqgwO65JMnxeqv7xlShWFw
$ knockknockie keys                 # list (never shows secrets)
$ knockknockie keys remove 25f80469dd28
```

With a key that has `admin`, more keys can be made with the API or the console. A scope is a list in the `scopes` array; give a key only
what it needs.

| Scope | Allows |
|---|---|
| `read` | `GET /api/v1/state`, `GET /api/v1/events` (the live stream) |
| `relay` | `POST /api/v1/decisions` and `/endings` **carrying a paired device's signature**: the integration only forwards what a phone signed |
| `approve` | the same two calls **without** a device signature: the key itself decides who is let in |
| `admin` | on the admin listener and the socket (and on the API host only with `api_admin`): everything else: settings, devices, pairings, keys, webhooks, sessions, `meta`, the policy tester. It includes `read`. It does **not** include `relay` or `approve`. |

> **Warning: a key with `approve` is as strong as a paired phone that can approve.** Whoever holds it can let any waiting request in, for
> any time up to `max_session`, for any app (or everything), with no biometric, no code check and no notification. It decides alone.
> Use it only for software you trust as much as your phone, keep it out of version control and logs, and prefer `relay`, which can do
> nothing without a signature that only the phone can make. An `admin` key cannot approve, but it can create an `approve` key, add a
> device whose key it holds, and open the rules: treat `admin` as full control too.

Removing a key takes back what it did: its sessions, its grants and the approvals it made that no browser has collected yet. Console
sessions of that key end as well.

## Requests and errors

Bodies are JSON with `Content-Type: application/json`, at most 64 KiB on the API host. A settings document, which can carry a logo, may be up to 1 MiB, **on the console
listener and the socket only** (so your proxy must allow that much on the console host); unknown fields are an error. Times are RFC 3339 UTC without
fractions. Errors look like

```json
{"error": "<code>", "details": ["…"]}
```

(`details` only for validation). The codes:

| Status | `error` | Meaning |
|---|---|---|
| 400 | `bad_request`, `stale`, `invalid` | malformed body; a signed time too far off; a settings or webhook document that failed validation (see `details`) |
| 401 | `unauthorized` | the key is missing, wrong or removed |
| 403 | `scope` | the key lacks the scope for this call |
| 403 | `admin_listener_only` | the key is valid and has `admin`, but this is the public API listener and `api_admin` is off: use the console host |
| 403 | `signature_required`, `bad_signature`, `not_approver` | `relay` decisions: no signature, a wrong one, or a device that may not approve |
| 404 | `unknown_request`, `unknown_session`, `unknown_device`, `unknown_key`, `unknown_webhook`, `unknown_pairing`, `not_found` | no such thing |
| 409 | `already_decided` | the request was decided already |
| 410 | `expired` | the request expired |
| 412 | `etag_mismatch` | the settings changed since the `etag` you sent |
| 413 / 415 | `payload_too_large`, `unsupported_media_type` | |
| 422 | `fixed` | the change touches a setting that the configuration file or environment fixes |
| 429 | `rate_limited`, `too_many_streams` | too many calls (per key, per address; `api_rate_key`, `api_rate_ip`; header `Retry-After`) or too many event streams (3 per key) |
| 500 | `storage_error` | the server could not write its state; nothing was changed durably. Try again after fixing the disk. |

```sh
$ curl -s -w ' %{http_code}\n' $KK/api/v1/state
{"error":"unauthorized"} 401
$ curl -s -w ' %{http_code}\n' -H "Authorization: Bearer $RELAY_KEY" $KK/api/v1/keys
{"error":"scope"} 403
```

## read

### `GET /api/v1/state`

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK/api/v1/state
```

```json
{
  "serverName": "Home",
  "devices": [ { "keyId": "b9e191690651edd6", "name": "test phone", "approve": true } ],
  "pending": [ { "id": "f5568cb9-…", "challenge": "ORFClqxuGx_N5jW6yqPc8g", "code": "19", "state": "pending",
                 "host": "stats.example.com", "path": "/grafana/d/1", "ip": "203.0.113.9", "country": null,
                 "userAgent": "curl/8.7.1", "client": { "browser": "curl", "system": null, "device": null },
                 "createdAt": "2026-12-15T10:57:13Z", "expiresAt": "2026-12-15T10:59:13Z", "decidedAt": null, "decidedBy": null,
                 "app": { "id": "grafana", "name": "Grafana" }, "scope": null } ],
  "sessions": [ { "id": "…", "challenge": "…", "requestId": "…", "host": "…", "ip": "…", "country": null, "client": { … },
                  "createdAt": "…", "expiresAt": "…", "lastSeenAt": "…", "lastIp": "…",
                  "grants": [ { "app": "grafana", "appName": "Grafana", "expiresAt": "…", "requestId": "…", "approvedBy": "key:d03bc208174c" } ] } ],
  "entries": [ { "id": "…", "kind": "page", "host": "…", "path": "…", "ip": "…", "country": null, "client": { … }, "count": 1,
                 "at": "…", "app": { "id": "grafana", "name": "Grafana" } } ]
}
```

`pending` are the requests waiting for a decision. `devices` lists every paired device (key id, name,
and whether it may approve: this is whom a notifier should push for). A `grant` with `"app": "*"` is an "everything" grant, with `appName`
`null`. `approvedBy` is the 16-hex key id of the device, or `key:<id>` for an API key. `entries` is the history, newest first, at most 200.

**More data, all optional.** A client must cope with any of these being absent (an older server); nothing that existed changed its name or meaning ([WIRE.md](../server/WIRE.md) has the exact list):

| On | Field | Meaning |
|---|---|---|
| a pending request | `attemptsFromAddress` | knocks from this address in the last 24 hours, this one included |
| a pending request | `letInBefore` | an approval for an earlier request from this **address** still stands or ran out by itself (ended, revoked and withdrawn ones do not count); an address can be shared by a network or a VPN, so it is not "this person" |
| a session | `lastHost`, `lastPath` | what the session last let through: the path as it is, never a query and never anything under the reserved prefix. **A site whose URLs carry capability tokens in the path leaks them here** (to `read` keys and approving phones, and in `sessions.json`) |
| a session | `requests` | how many gated requests it has let through |
| a session | `approvedBy` | the **name** of the device or key that approved the latest grant (a grant's own `approvedBy` stays the key id, with `approvedByName` beside it) |
| any `app` object (requests, history, webhooks, the tester) | `shared` | `true` when the app is **shared** (comes with every approval, [rules.md](rules.md#shared-apps)); absent otherwise |
| a history entry | `outcome` | `let_in`, `denied`, `expired`, `withdrawn`, `refused` or `blocked`: the same information as `kind`, in plain words |
| a history entry | `decidedBy`, `decidedAt`, `ttlSeconds`, `scope`, `requestId` | who decided (a name), when, for how long, for which scope; the knock behind the entry |

### `GET /api/v1/events`

Server-sent events for any key with `read`: a comment `: connected`, then `event: change` with `data: {}` whenever something changed (read
the state again), and `: keepalive` every 25 seconds. At most three streams per key.

```sh
curl -sN -H "Authorization: Bearer $KK_KEY" $KK/api/v1/events
# : connected
```

## relay and approve

### `POST /api/v1/decisions`

Body: `{ "requestId", "decision": "approve"|"deny", "ttlSeconds", "scope": "app"|"all", "bind"?, "keyId"?, "signature"? }`. The answer is `{ "request": … }`.

**With an `approve` key**, send neither `keyId` nor `signature`:

```sh
curl -s -H "Authorization: Bearer $APPROVE_KEY" -H 'Content-Type: application/json' \
  -d '{"requestId":"f5568cb9-ffcb-46f2-a288-be1d500e5f6b","decision":"approve","ttlSeconds":3600,"scope":"app"}' \
  $KK/api/v1/decisions
# {"request":{ … "state":"approved","decidedBy":"key:d03bc208174c","app":{"id":"grafana","name":"Grafana"},"scope":"app"}}
```

`bind` (`"address"` or `"network"`, approvals only) makes the session work only from where this knock came from: the IPv4 address
(`network`: its /24) or the IPv6 /64. The settings can bind every session anyway ([configuration.md](configuration.md#session-binding-settings)).
`scope` `app` lets the browser into the request's app only, `all` into every gated app (a block rule still wins). For a deny send scope
`app` and `ttlSeconds` `0`. `ttlSeconds` is clamped to `min_session` and `max_session`, and an approval answers with the
duration it gave: `{"request":{ … },"ttlSeconds":300}`. A second decision is `409 already_decided`; an
`admin`-only key gets `403 scope`.

**With a `relay` key**, the body also carries the paired device's `keyId` and its `signature` over the decision message, so the
integration can only forward what a phone decided. The message is, with lines joined by `\n` and no trailing newline,

```
kk-decision-v1
<requestId>
<challenge>
<approve|deny>
<ttlSeconds>
<app|all>
<appId>
<host>
<ip>
<code>
```

and an approval with `bind` signs `kk-decision-v2` instead: the same lines and the binding as the last one,

```
kk-decision-v2
<requestId>
<challenge>
approve
<ttlSeconds>
<app|all>
<appId>
<host>
<ip>
<code>
<network|address>
```

where `<appId>` is always the request's own `app.id` (also for scope `all` and for a deny), and the signature is ECDSA P-256 over SHA-256 of
the message, raw `r || s`, base64url without padding. The server rebuilds the message from its own record: a signature over anything else is
`403 bad_signature`. Without a signature the answer is `403 signature_required`; with a device that may not approve, `403 not_approver`.
[integrations.md](integrations.md) has a working example. A key that has both scopes uses the relay path when `keyId` is present.

### `POST /api/v1/undo`

Takes back a refusal. A refused request blocks its address for `deny_block`; while that block is in force this lifts it, the refused browser is shown the landing page on its next load and can knock again at once. **It approves
nothing**, and the per-address knock limits still apply. Body `{ "requestId", "keyId"?, "signature"? }`, answer `{ "request": … }` (a request with `state` `denied` and `undone: true`):

```sh
curl -s -H "Authorization: Bearer $APPROVE_KEY" -H 'Content-Type: application/json' -d '{"requestId":"c97c448e-…"}' $KK/api/v1/undo
# {"request":{ … "state":"denied", "undone":true }}
```

A key with the scope `approve` or `admin` sends neither `keyId` nor `signature` (the console does this). A **`relay`** key sends the paired device's `keyId` and its `signature` over `kk-undo-v1\n<requestId>\n<challenge>` (the
refused request's own challenge), the same rules as a decision, so an integration can only forward what a phone signed; the phone protocol itself has `POST /v1/undo` ([WIRE.md](../server/WIRE.md)). No presence check is needed, since nothing
is let in. Errors: `404 unknown_request`, `403 not_approver` or `bad_signature`, `400 bad_request`, and `409 nothing_to_undo` when the request is not refused, its block has run out, the server restarted (blocks are kept in memory), or a newer
refusal of the same address replaced it (undo that one). **Repeating a successful undo answers `200` again** and sends no second event.

The views carry it, all optional: an entry of a refused request has `undoable`, `blockedUntil` and `challenge` while the block is in force, then `undone`, `undoneAt` and `undoneBy`; a request has `undone`; and the state has `blocked`: a
list (newest first) of `{ requestId, challenge, ip, country, host, path, client, app, since, until }` for the addresses blocked right now. The webhook event is `request.undone` ([webhooks.md](webhooks.md)).

### `POST /api/v1/endings`

Ends sessions. Three forms:

```sh
# one session (all its grants)                      relay: also keyId + signature over  kk-end-v1\n<sessionId>\n<challenge>
curl -s -H "Authorization: Bearer $APPROVE_KEY" -H 'Content-Type: application/json' -d '{"sessionId":"e1c03666-…"}' $KK/api/v1/endings
# one grant of a session (appId is the grant's app, or "*")   relay: kk-end-grant-v1\n<sessionId>\n<challenge>\n<appId|*>
curl -s … -d '{"sessionId":"e1c03666-…","appId":"grafana"}' $KK/api/v1/endings
# every session                                      relay: kk-end-all-v1\n<unixSeconds>, with "timestamp"
curl -s … -d '{"all":true}' $KK/api/v1/endings
```

The answer is `{ "sessions": [ … ] }`, the sessions still open. For `relay`, add `keyId` and `signature` to the body, and `timestamp` (unix seconds, within
120 s of the server's clock, greater than the last one used by that device) for `all`. Ending the last grant ends the session.

## admin

### Settings

`GET /api/v1/settings` returns the current document, its `etag`, and the list of paths fixed by the configuration file or environment
(`fixed`). `PUT /api/v1/settings` replaces the **whole document**, and must carry the `etag` it was based on.

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/settings
# {"etag":"c901174a061d305fba3644d6","fixed":["apps","rules"],"settings":{ … }}
```

```json
{
  "rules": [ { "id": "home", "name": "Home network", "match": ["*"], "from": ["198.51.100.7/32"], "action": "allow" } ],
  "apps":  [ { "id": "grafana", "name": "Grafana", "match": ["stats.example.com/grafana"], "shared": false } ],
  "defaultAction": "challenge",
  "blockStatus": 403,
  "limits":    { "pendingTtl": "2m", "collectTtl": "10m", "ticketTtl": "15m", "ipLimit": 3, "ipWindow": "10m", "minuteLimit": 6,
                 "hourLimit": 40, "denyBlock": "30m", "minSession": "5m", "maxSession": "30d" },
  "retention": { "entriesRetention": "14d", "maxEntries": 2000, "requestsRetention": "30d", "maxRequests": 1000, "maxSessions": 2000 },
  "push":      { "title": "Someone is knocking: {host}", "body": "Code {code} · {client} · {where}" },
  "page":      { "title": "{host}", "lang": "en", "accent": "#e4e4e7", "background": "#0a0a0b", "text": "#74747a", "font": "…",
                 "landing": "Press space to wait", "waiting": ["…"], "refused": "Not this time.", "lineSeconds": 6, "logo": "" }
}
```

Durations are strings (`"120s"`, `"10m"`, `"14d"`); `page.logo` is the base64 of a PNG or SVG file up to 256 KiB, or `""` for the built-in
mark. The document is validated exactly like the configuration file. To change one thing, read, edit and write back:

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/settings \
  | jq '{etag, settings: (.settings | .limits.hourLimit = 30 | .page.landing = "Knock")}' \
  | curl -s -X PUT -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' -d @- $KK_ADMIN/api/v1/settings
```

Errors: `412 etag_mismatch` if someone else changed it in between (read again); `400 invalid` with `details`
(`{"details":["defaultAction must be allow, challenge or block, got \"maybe\""],"error":"invalid"}`); `422 fixed` if you changed a
fixed path (`{"details":["rules is fixed by the configuration file or the environment"],"error":"fixed"}`: send the fixed value
unchanged). The command line does the same with `knockknockie settings get` and `knockknockie settings put <file>` (which reads the
current etag itself, so it replaces whatever is there).

### `GET /api/v1/meta`

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/meta
# {"consoleUrl":"https://console.example.com","cookieDomain":"example.com","features":{"push":[]},"fixed":[],"listeners":{"admin":"127.0.0.1:8082","api":"127.0.0.1:8081","gate":"127.0.0.1:8080"},"publicUrl":"https://knock.example.com","version":"dev"}
```

### Setup, status and push credentials (what the console's setup guide uses)

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/status
# {"devices":{"approvers":0,"push":0,"total":0},"gate":{"calls":3,"host":"console.example.com","secretSet":true,"seenAt":"2026-12-15T13:26:38Z"},"now":"2026-12-15T13:26:38Z","push":{"apns":{"configured":false,"source":null,"fixed":false},"fcm":{...}},"setupOpen":false}
```

`gate.seenAt` is the last request that arrived **with the right proxy secret**: proof that the proxy asks the gate (`null` if none yet; `calls` counts them since the start). `setupOpen` says whether a
setup link is live. `GET /api/v1/setup/snippets` answers ready-made Caddy, Traefik and nginx configuration for one protected site (`caddy`, `traefik`, `nginx`) with this server's gate address, reserved prefix and cookie
domain, plus `secretOption` (`proxy_secret`) and `secretVar` (`KK_PROXY_SECRET`): **the snippets never contain the proxy secret**, they read it from that variable.

Push credentials set at run time (stored in `<state_dir>/push.json`, mode 0600; the configuration's options win and are `fixed`). **No call ever returns the credentials**, only what identifies them:

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/push
# {"apns":{"configured":true,"source":"console","fixed":false,"keyId":"ABC123DEFG","teamId":"TEAM123456","bundleId":"media.togi.knockknockie","environment":"sandbox"},"fcm":{"configured":false,"source":null,"fixed":false}}
curl -s -X PUT -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' -d @apns.json $KK_ADMIN/api/v1/push/apns     # answers the new GET /push
# apns.json: {"key":"<the contents of the .p8>","keyId":"ABC123DEFG","teamId":"TEAM123456","bundleId":"…","environment":"sandbox"}     (environment: production, the default, or sandbox)
curl -s -X PUT -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' -d '{"serviceAccount":"{…the service account JSON, as a string…}"}' $KK_ADMIN/api/v1/push/fcm
curl -s -X DELETE -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/push/apns        # or /fcm
curl -s -X PUT … -d '{"serviceAccount":"{}"}' $KK_ADMIN/api/v1/push/fcm
# 400 {"details":["serviceAccount: not a Firebase service account file: needs project_id, client_email and private_key"],"error":"invalid"}
```

A provider fixed by the configuration answers `422 fixed` to a change. `POST /api/v1/push/test` with `{"deviceId":"<id>"}` sends a **test notification** to that phone (no knock data: nothing to approve) and answers
`{ ok, provider, answer }` with the provider's own answer; `409 no_push_registration` when the phone has none.

`GET /api/v1/setup/signin[?host=<sign-in host>]` (admin) answers the guide's sign-in step: `{ providers: [ { id, name, hint, facts, extra?, paths, snippets: { caddy, traefik, nginx } } ] }` for `authentik`, `authelia`, `keycloak`, `zitadel`, `pocketid` and `other`
([sign-in.md](sign-in.md)); `host` only goes into the snippets' text. `GET /api/v1/setup/snippets` also has `cdn: { env, caddy, traefik, nginx }` ([recipes.md](recipes.md#behind-a-cdn-cloudflare-and-similar)).

### First-run setup (console listener only)

`POST /ui/setup` with `{"token":"<the token from the setup link>"}` is not part of the API (no key): it creates the first admin key, shown once (`key`), and signs the browser in. It is answered
`403 setup_unavailable` for a wrong, used or expired token or when an admin key exists, `429` after repeated wrong tokens, and `403 https_required` over plain http except on this machine; it does not exist on the API
listener. See [console.md](console.md) and [security.md](security.md).

### `POST /api/v1/policy/test`

The rule tester, the same evaluation the gate makes ([rules.md](rules.md#trying-a-change)); besides the decision it reports `uncertain`, `hostWide`, `notes`, and a `browser` object when the percent-encoded form of the typed path differs:

```sh
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' \
  -d '{"url":"https://app.example.com/admin/x","ip":"203.0.113.9"}' $KK_ADMIN/api/v1/policy/test
# {"action":"block","ambiguous":false,"app":{"id":"app.example.com","name":"app.example.com"},"host":"app.example.com","hostWide":false,"normalizedPath":"/admin/x","notes":null,"path":"/admin/x","ruleId":"no-admin","uncertain":false}
```

### Devices

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/devices
# {"devices":[{"id":"eb9e495c-…","name":"test phone","platform":"other","keyId":"b9e191690651edd6","fingerprint":"b9e19169 0651edd6","approve":true,"passHosts":[],"createdAt":"…","lastSeenAt":"…","push":""}]}
```

`POST /api/v1/devices` adds a device **by its public key**, for clients that cannot pair with a link. `publicKey` is the 65-byte X9.63
uncompressed P-256 point, base64url without padding; `platform` is `ios`, `android` or `other` (default `other`). `201` and the device:

```sh
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' \
  -d '{"name":"test phone","platform":"other","publicKey":"BAx…","approve":true,"passHosts":[]}' $KK_ADMIN/api/v1/devices
```

`DELETE /api/v1/devices/<id>` removes it (and ends what it approved), answer `{}`. A device added this way can approve, so only an `admin`
key whose holder you trust should do it.

### Pairings

`POST /api/v1/pairings` makes a pairing link, like `knockknockie pair`, with a body `{ "name"?, "approve"?, "passHosts"? }`:

```sh
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' -d '{"name":"Anna phone","approve":true}' $KK_ADMIN/api/v1/pairings
# {"code":"0F15-4QQA-XX9W-ES6X-Q9AV-F4RC-ZR","expiresAt":"2026-12-15T11:08:25Z","id":"cad4b413fb117285","link":"knockie://pair?u=https%3A%2F%2Fknock.example.com&t=0F154QQAXX9WES6XQ9AVF4RCZR","url":"https://knock.example.com"}
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/pairings/cad4b413fb117285
# {"state":"pending"}      later: {"state":"paired","device":{ … }}  or "expired"
```

The link is a secret for ten minutes (see [apps.md](apps.md#pairing)); the `device` in the answer has the fingerprint to compare with the phone.

### Keys

```sh
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' \
  -d '{"name":"home assistant","scopes":["read","approve"]}' $KK_ADMIN/api/v1/keys
# {"id":"d03bc208174c","key":"kk_d03bc208174c_go8VVFaKTjDfjvgt8jg1JzhNvQKPr3Lcz1ERmZbtt7A","name":"home assistant","scopes":["read","approve"]}   201: the only time the key is shown
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/keys
# {"keys":[{"id":"25f80469dd28","name":"console","scopes":["admin"],"createdAt":"…","lastUsedAt":"…"}]}
curl -s -X DELETE -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/keys/d03bc208174c       # {}
```

### Webhooks

Covered in [webhooks.md](webhooks.md): `GET|POST /api/v1/webhooks`, `PUT|DELETE /api/v1/webhooks/<id>`,
`POST /api/v1/webhooks/<id>/test`, `GET /api/v1/webhooks/<id>/deliveries`.

### Sessions

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/sessions     # {"sessions":[ … ]}  the same session objects as in the state
curl -s -X DELETE -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/sessions/e1c03666-45ec-4bdb-bfc8-080bf70fdd98     # {}
```

An `admin` key can end any session without a signature. (`relay` and `approve` keys end sessions with `POST /endings` above.)

## Limits

Per key and per address rate limits apply before and after authentication (`api_rate_ip`, `api_rate_key`, both 120 calls a minute by
default); failed sign-ins count against the address. A body over 64 KiB (1 MiB for settings on the console host) is `413`. At most 50 keys, 20 webhooks, 200 rules, 100 apps.
