# Changelog

All notable changes to this project are documented in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions use `year.month.revision`, starting at revision zero each month.

The release workflow takes the notes from the section for the tagged version.
See [docs/releasing.md](docs/releasing.md).

## [Unreleased]

### Added

- **Sessions can be bound to where the browser knocked from.** New settings, all off by default and on the console's
  *Limits* page: `session_bind` (`off`, `network`: the IPv4 /24 or IPv6 /64, `address`: the IPv4 address or IPv6 /64),
  `session_bind_country`, `session_bind_browser` (the exact User-Agent) and `session_mismatch` (`end`, the default: a
  session used from elsewhere ends at once; `refuse`: only that request is refused). A bound approval is collected only
  from where the knock came from. They apply at once, also to open sessions.
- **Only from this address.** In Knockie on iOS and Android and in the console an approval can bind its own session to
  the visitor's address, whatever the settings say. Such a decision is signed as `kk-decision-v2` (the binding is the last
  line; see `server/WIRE.md`); a decision without it is unchanged. When the server binds every session to the address, the
  apps show the switch on and locked. Bound sessions show what they are bound to in the apps and the console.
- `session_idle` ends a session nobody has used for the given time (at least 15 minutes), whatever its approval said.
- `session.ended` has new reasons: `idle`, `address changed`, `country changed`, `browser changed`; `request.decided` carries
  `bind` when the approval bound its session.

### Changed

- **A blocked browser is not told it is blocked.** Opening a page a block rule covers shows the usual landing page
  instead of a bare "Forbidden"; Space goes straight to the refused page, with no request and no push. Anything that is no
  page view (an image, a script, an API call) and the proxy's status check still get the bare `block_status`.

### Fixed

- Knockie on iOS and Android no longer fails an approval with "Only from this address" against a server without session
  binding: the switch is shown only where the server supports it.

## [2026.12.0] - 2026-12-18

**Early access.** KnockKnockie is an extra checkpoint before your services, not a replacement for their authentication
or authorization. It needs further work and testing. Do not rely on it as your only protection.

The first version. KnockKnockie (the server) and Knockie (the iPhone and Android approval apps). The project is **source-available, not open source**:
PolyForm Noncommercial License 1.0.0 ([LICENSE.md](LICENSE.md)), free for noncommercial use, with a paid licence for commercial use
([COMMERCIAL.md](COMMERCIAL.md)). The apps use the bundle and application id `media.togi.knockknockie`.

### Added

- **The web console signs in with passkeys.** The first sign-in still uses an admin key (the one the first-run setup link makes, or one from `knockknockie keys create`); right after it the console asks for a passkey (WebAuthn: user verification required, discoverable credential) and shows nothing else until one is registered, and the server refuses every other console call with `403 passkey_required` meanwhile. From then on the console signs in **by passkey only**: API keys no longer sign in to the console (`403 passkey_only`), but keep working as bearer keys on `/api/v1` and on the command line. A new **Passkeys** page lists, renames, adds (after a fresh passkey check) and removes passkeys; the last one cannot be removed there. Passkeys live in `passkeys.json` in the state directory (public keys only, mode 0600; back it up with the rest). A deployment that has admin keys and no passkey signs in once with a key and is asked to register one. The console now acts as the owner (admin and may decide requests); an API key without `admin` can no longer open the console.
- New `knockknockie passkeys` (list), `passkeys remove <id>` and `passkeys reset [--remove-all]`: reset prints a one-time recovery link (30 minutes, one use, the token in the fragment) that registers a new passkey in a browser without signing in; `--remove-all` also removes the existing ones. On a machine's own loopback address the console must be opened as `http://localhost:<port>`: passkeys cannot be bound to an IP address, and the first-run link now says `localhost`. Set `console_url`: it is the passkey's relying party.

- On the landing page, Space now presses the button from anywhere on the page, even after a click moved the focus.
  The page carries one small script for this, allowed by its hash in the Content-Security-Policy.

- In Knockie on iOS and Android, **Let in** uses your saved choice for that server after device authentication.
  It starts at one hour for this app. The separate options button lets you choose a different scope and duration.
  **Access** and **History** are now separate tabs. Open an active browser session to give it a name on this phone.

- Knockie on iOS and Android now tells you when the server let a browser in for another time than you chose, because of
  `min_session` or `max_session`. Approval answers carry the duration given as `ttlSeconds`.

- Removing a device or key and ending a session now answer `storage_error` until every file the change touched is on
  disk, not only the first one written. Retrying the same removal or ending (by id or id prefix) after a partial write
  no longer answers "unknown device" or "unknown session"; it succeeds once the disk works.

- Clarified the early-access status, the limits of browser approval and how to protect backups and recover after storage errors.
- Restricted image publication to `main` and validated version tags. Pull requests build without package write access.

- **The gate.** `/verify` answers a reverse proxy's forward-auth question for any method; `/page` (any method) renders the pages for
  proxies that cannot return the auth response (nginx `auth_request`), and `GET /verify/status` gives such proxies a side-effect
  free allow-or-refuse answer. The request is described by `X-KK-*`, `X-Forwarded-*` or `X-Original-*` headers (conflicting families
  are refused); the visitor's address comes from one configured header, counted from the right. The listener can require a shared
  secret (`X-KK-Proxy-Secret`).
- **Refusals are `403`** (never `401`, which makes clients with stored passwords delete them) with a configurable marker header and
  `Cache-Control: no-store`. A browser navigation gets the landing page: a logo and one line that is the button. After a press,
  the waiting page shows the code as dots and reloads every two seconds; an approved browser collects a session cookie. Pages
  have a strict Content-Security-Policy.
- **Rules and apps** ([docs/rules.md](docs/rules.md)): an ordered list of rules, first match wins, with `host[/path]` patterns (a path matches whole segments, after
  normalisation), an optional `from` list of client networks, and the actions `allow`, `challenge` (the gate) and `block` (a bare refusal that sessions and passes do not
  override); a `default_action`; `outside_domain` for other hosts. Ambiguous paths (encoded slashes and dots, `;`, control characters) are never allowed and never narrowed to an
  app, and a fuzz test pins that. Apps (a named set of patterns, else the host) are what the owner sees and what an approval can be limited to. `rules test` and a tester in the console
  show what the gate would do. This replaces `include`, `exclude` and `trusted_networks`, which are errors that name the replacement.
- **Approvals per app:** every decision has a scope, `app` (only the app the request was for) or `all`; a session holds grants, one per app or one for everything, behind one cookie; a
  browser that knocks for another app gets a new grant on the same session; sessions list their grants and one grant can be ended. The decision message changed
  (it covers the scope and the app id); see `server/WIRE.md`.
- **Limits:** per-address (IPv6 /64), per-minute and per-hour limits, a deny cool-down, bounded state, configurable lifetimes.
- **Signed passes** (`X-KK-Pass`) so a client's own programs can pass the gate for named hosts without a session.
- **The app API** on its own listener: pairing, state, an event stream, signed decisions and endings, push registration.
  Requests are signed with a device key (P-256, ECDSA over SHA-256); per-address and per-key rate limits; strict JSON; no CORS.
- **Push** through APNs (token authentication) and FCM HTTP v1; notification texts are configurable (`{app}` is a placeholder).
- **An integration API** (`/api/v1`) with API keys and scopes (`read`, `relay`, `approve`, `admin`): state and a live event stream, decisions (forwarded with a phone's signature, or
  made by the key), endings, settings, devices by public key, pairing links, keys, webhooks, sessions and the rule tester ([docs/api.md](docs/api.md),
  [docs/integrations.md](docs/integrations.md)). A key with `approve` is as strong as a phone that can approve; the documentation says so.
- **Webhooks**, created at runtime: any number, per-webhook secret and events (`request.created`, `request.decided`, `request.expired`, `session.created`, `session.ended`,
  `device.paired`, `device.removed`), signed `v1=` HMAC over timestamp and body, 5 s timeout, no redirects, retries for up to ten minutes, a delivery log
  ([docs/webhooks.md](docs/webhooks.md)). They replace the single `webhook_url` and `webhook_secret` options.
- **Settings and the web console:** what can change at runtime (rules, apps, limits, retention, push texts, the look of the pages) is stored in `settings.json` and edited in the
  console, with `knockknockie settings`, or through the API; options also set in the configuration file or environment seed the first start and are then fixed. The console
  is a third listener (`admin_listen`), signs in with an API key, and is published behind the gate; screens for Overview, Rules with a tester, Apps, Devices (pair with a
  QR code in the browser, add by public key), API keys, Webhooks, Appearance with live previews, Limits and About ([docs/console.md](docs/console.md)).
- **Administration:** `knockknockie serve | pair | devices | sessions | keys | webhooks | rules | settings | config check | config options | health | version`, over a
  Unix socket in the state directory. `pair` prints a link, a QR code and a typed code.
- **Configuration** by one JSON file and `KNOCKKNOCKIE_*` environment variables, secrets also from files (`*_FILE`); every option
  is listed with its default by `config options`. State is files in one directory, written atomically, with tokens stored hashed.
- **Page customisation:** logo (PNG or SVG), colours, font stack, the landing line, the waiting lines, language and title.
- **Knockie for iPhone** (SwiftUI, iOS 18, no third-party dependencies) and **Knockie for Android** (Jetpack Compose, Android 9
  and later; push is a build-time switch): pairing by QR code, link or typed code; several servers; one waiting request as the whole
  screen, with duration choices from 15 minutes to 30 days; ending sessions; recent attempts; biometric or device-credential
  confirmation; notification actions; live updates; English and Polish. Each paired server gets its own hardware-backed key.
- **Deployment:** a container image (static binary on an empty image, non-root, health check), compose examples for Caddy, Traefik
  and nginx (each with the gate, the API host and the console host), a hardened systemd unit and example configurations.
- **Documentation** in `docs/`, and GitHub Actions workflows for CI (including a short fuzz run), the image and releases.

- **First run in the browser.** On a truly first start (no state files yet) the server prints a one-time setup link on standard error (`<console_url>/setup#<token>`, never in the structured log; option `setup_link`, default on, turns it and the gate window off; `console_url` must be inside `cookie_domain` and differ from the host of `public_url`; 256 bits, stored hashed, valid 30 minutes, single use, refused once an admin
  key exists, rate-limited like sign-in, console listener only). The setup page makes the first admin key, shows it once and signs in; the command line stays as the alternative. New option `console_url`.
- **A guided setup in the console** with live checks: the proxy (the last request that arrived with the right secret, and snippets for Caddy, Traefik and nginx with this server's values, never with the secret),
  the phone (QR code, live "paired" with the fingerprint), notifications, who gets in without asking ("Add my network"), and a final try-it step.
- **Push credentials can be set in the console** (APNs `.p8` and ids, FCM service account whose `token_uri` is Google's), stored in `push.json` (mode 0600), never returned by any API, replaceable and removable, with a **test notification**
  per phone that shows the provider's real answer. Options of the configuration or environment win and show as fixed.
- **Rules as three lists** (Never let in, Ask, Always let in; the stricter list wins) with the ordered rules behind *Advanced*; apps are added by typing a host and a name. A more compact console that follows
  the system's light or dark setting.
- **More data for the apps and the console** (all optional fields): `attemptsFromAddress` and `letInBefore` on knocks; `lastHost`, `lastPath`, `requests` and `approvedBy` on sessions; `outcome`, `decidedBy`,
  `decidedAt`, `ttlSeconds`, `scope` and `requestId` on history entries; new `GET /api/v1/status`, `GET /api/v1/setup/snippets`, `GET|PUT|DELETE /api/v1/push…` and `POST /api/v1/push/test`.
- **Shared apps** (`"shared": true`): an app that comes with every approval, for sign-in or SSO hosts and shared assets; a browser with any live grant is let in without a knock and without a new grant. The tester says so, and `app.shared` is
  in the request, webhook and state views. **A refused page:** a browser whose knock was refused on the phone sees a quiet page of scattering dots with the line `page_line_refused` (default "Not this time.") instead of the waiting page.
  **Refusals** are a short text (`Forbidden`, `text/plain`, `nosniff`, never a `Content-Disposition`), and which `GET` gets the landing page follows `Sec-Fetch-Dest` first ([docs/proxies/other.md](docs/proxies/other.md)).
- **Setup guide steps for sign-in pages, things that cannot knock, and a CDN** ([docs/sign-in.md](docs/sign-in.md), [docs/recipes.md](docs/recipes.md)); `GET /api/v1/setup/signin`; `cdn` in the setup snippets. Motion in the console and on the gate pages (cross-document view transitions, reduced motion honoured).
- **Taking back a refusal:** while an address is blocked after a refusal, it can be let ask again (`POST /api/v1/undo`, `POST /v1/undo` for a phone; a device signature, a `relay` key forwarding one, or a key with `approve` or `admin`).
  It approves nothing. `request.undone` webhook, `blocked` in the state, and the refused page now reloads every 12 s. **The console has real addresses** (`/rules`, `/guide/<step>`, `/devices/pair`, ...; no `#/` routes), and About
  has a Setup guide section.
- **Knockie** onboarding, empty states, a native look with system colours (blue accent, light and dark), detail screens with all the data, and the history as a bottom sheet that lists only the browsers that were let in by
  default (*Refused* and *All* one tap away).

### Security

- **Second audit:** nothing under the reserved prefix (`/_w/`) is ever let through, and a press is never answered `2xx`; the ambiguous-path rules cover `#`, `//` before `..`, double
  encoding, overlong UTF-8 and case variants of a path pattern; on a host with path apps an ambiguous path is refused outright (only an "Everything" grant covers it); host-wide rules
  still decide ambiguous paths; app ids may not contain dots; patterns that could never match are errors. The proxy walks check what each of Caddy, Traefik and nginx hands the gate.
- `api_admin` (default off): the `admin` scope is honoured only on the console listener and the socket, so a leaked admin key also needs the gate; the public API host answers
  `403 admin_listener_only`. Authentication happens before lockout, so a valid key is never refused because of failed attempts by others. The console works from a direct loopback
  connection without the proxy secret, and its background polling no longer keeps a session alive.
- A damaged `settings.json` makes the server refuse to start (`reset_settings` is the explicit way past); a damaged `keys.json` or `webhooks.json` is set aside, reported as
  `degraded` by `health`, and what the lost keys approved is taken back. `webhooks add --secret` is replaced by `--secret-file`. The session challenge changes with every grant change, so
  an old end-grant signature cannot be replayed. `page_line_seconds` is capped at 3600. The nginx console block sets `X-Forwarded-Host`.
- **One rule for paths:** a path is unambiguous only when it is already in normal form (no `.`/`..` segment, no interior `//`, no escape of a character that can be written
  plainly such as `%64` or `%2B`, no raw non-ASCII or space); everything else gets the strict handling, and the tester says `uncertain` and `hostWide` and shows the path as typed
  (with a `browser` reading when the percent-encoded form differs). Patterns must be in normal form too. A press for an uncertain target is refused and creates no knock. The end-to-end
  walk adds an upstream that routes by raw prefix.
- A `settings.json` that is **missing** beside existing state is treated like a damaged one (the server refuses to start without `reset_settings`, which now warns on every start and in
  `config check`). `knockknockie health` exits 1 when the server is degraded, and `--allow-degraded` tolerates it (the container health check uses it). The loopback console exception
  needs a loopback `Host` with the listener's port and a matching `Origin`; a same-machine proxy must send the secret.
- A focused landing button is lighter, not underlined.
- **Taking back a refusal needs no presence check** and approves nothing ([docs/security.md](docs/security.md)).
- **A shared app is reachable with any grant** ([docs/security.md](docs/security.md)).
- **The setup window is the one place the gate lets something through without an approval**: while a setup link is open and `console_url` is set, exactly the setup page's few paths on the console host
  (a `block` rule still wins). Setup also gives the browser a one-hour gate session for the console host's application only, recorded as approved by the new admin key. Push credentials set in the console are
  stored in clear (mode 0600). The setup snippets never show the proxy secret. A session's `lastPath` is stored as the site sent it (never a query), so tokens in paths show there; `letInBefore` is about the address, which may be shared. See [docs/security.md](docs/security.md).
- The pages have a new default look: small upper-case monospace text, the line of text before the dots on the waiting page.

- All three listeners default to `127.0.0.1`. The server refuses to start with a gate listener reachable beyond the machine and no
  `proxy_secret`, unless `allow_open_gate` says the network is trusted. `country_header` is empty by default. nginx's status mode is
  the path `/verify/status`, and the examples build `X-Original-URL` from `$host`. `/page` answers any method.
- `knockknockie pair` waits for the phone and prints the key fingerprint of what enrolled; `devices` lists fingerprints. Removing a
  device revokes its grants and withdraws its uncollected approvals; revocations report storage errors instead of success.
- The deploy examples use two networks (the gate is reachable only from the proxy), read-only containers without capabilities, proxy
  images pinned by digest, and Traefik without the Docker socket and with a `kk-strip` middleware. A systemd configuration is included.
- The apps ask for presence before signing from a notification on Android, answer a notification only for the server it names, refuse
  a key id the server did not enrol, show a confirmation for every scanned or pasted pairing link, and cap what they read. The Gradle
  wrapper and dependencies are pinned by checksum.
- The state directory must belong to the server's user, and one that is open to others and already holds state files is refused rather than
  trusted; otherwise it is tightened to 0700 and logged. A configuration whose `max_devices` x `api_rate_key` x 3 exceeds the 20000
  remembered nonces is an error. `pair` waits for the whole life of the link. `/verify/status` uses 403 for refusals.
  The Caddy example removes every other header family the gate understands.
  A new line of refused attempts wakes the apps at most every five seconds; the apps read at most once per second (Android) or two (iPhone).
- The Android approval prompt names the host, code and address; the apps show `storage_error` as its own message and never treat it as done.
- The new surface (path rules that depend on the proxy and the application agreeing, API keys and `approve` keys, the public API host, webhooks, the console) is described with its
  residual risks in [docs/security.md](docs/security.md).
- [docs/security.md](docs/security.md) lists the residual risks in plain words, and [docs/operations.md](docs/operations.md) lists what to try once
  before going live (a container build behind your proxy, real push, the notification actions, a Release build of each app).

### Known limitations

- Windows is not supported (the server uses `flock` and `umask`).
- The iPhone app has been used with APNs behind Caddy and a CDN. Camera, Face ID and notification actions were checked manually.
  Android screens were checked on an emulator. FCM, biometrics and camera scanning still need testing on an Android phone.
- The web console's script has not been run in a browser by the project's own tests (it is syntax-checked and every endpoint it calls is tested), and the console behind the
  three proxies was tested over plain http with the proxy declaring `X-Forwarded-Proto: https`, not with real TLS.
- The typed pairing code is the full 128-bit token (26 characters), not a short PIN.
- The compose examples, the Dockerfile and the systemd unit were validated by parsing and by running the same configuration against
  real proxies, not by running the container itself.

[Unreleased]: https://github.com/Pelski/KnockKnockie/compare/2026.12.0...main
[2026.12.0]: https://github.com/Pelski/KnockKnockie/releases/tag/2026.12.0
