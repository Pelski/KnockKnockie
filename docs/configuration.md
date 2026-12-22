# Configuration

KnockKnockie is configured by one JSON file, by environment variables, or by both, **plus** a set of settings that you can change while the
server runs (rules, apps, limits, texts, the look of the pages). The authoritative list of options, with the defaults of the binary you are
running, is:

```sh
knockknockie config options     # key, environment variable, default, meaning
knockknockie config check       # reports every problem in the current configuration, not just the first
```

## Bootstrap and settings

There are two layers, because some things cannot change under a running server and others should not need a restart.

- **Bootstrap** options are read at start and need a restart to change: the listeners (`listen`, `api_listen`, `admin_listen`), `state_dir` and
  `socket`, `public_url` and `server_name`, `cookie_domain`, the cookie names and other gate wiring (`proxy_secret`, `client_ip_header` and hops,
  `outside_domain`, `public_scheme`, `refusal_status`, `marker_*`, `reserved_prefix`, `pass_header`), the API's own limits (`api_rate_*`,
  `pair_*`, `sse_*`, `max_devices`) and any push credentials supplied at startup. When a provider is not configured at
  startup, its credentials can be set in the console and are stored in `push.json` in the [state directory](operations.md#the-state-directory).
- **Settings** are changed at runtime, in the [console](console.md), with `knockknockie settings get|put` (and `rules`), or through
  [the API](api.md#settings): the rules and apps ([rules.md](rules.md)), `default_action` and `block_status`, the limits and lifetimes, the
  retention bounds, the push texts, and everything about the pages. They are stored in the state directory (`settings.json`). A change applies to
  the next request. Webhooks, API keys and devices are managed at runtime too; they are not options at all.

A setting that **also** appears in the configuration file or the environment is **seeded** from it on the first start and is **fixed** afterwards:
while it is set there, the file wins, and the console and the API show it read-only (`422 fixed` on an attempt to change it). `rules` and `apps` are
fixed whenever they are set. So the choice is yours per setting: put it in the file for a configuration you keep in version control and never
want changed at runtime, or leave it out and manage it in the console. `knockknockie settings get` prints the live document; the console's About
screen and `GET /api/v1/meta` list what is fixed. A stored `settings.json` that is damaged or no longer valid, or **missing while the other state files exist** (`devices.json`, `sessions.json`, `requests.json`), makes the server **refuse to start**, with a message saying
what to do: the rules and apps you changed at runtime live in it, and silently replacing them with the configuration's seed could open or close hosts you did not mean to. Restore the file from a
backup or fix it; or start once with `reset_settings` (below), which keeps the damaged file as `settings.json.corrupt-<time>` and uses the configuration's settings for that start.

In the tables below, **(setting)** marks an option that seeds a setting.

## Where values come from

- **File**: a JSON object. The path is given with `--config FILE` or the environment variable `KNOCKKNOCKIE_CONFIG`. Unknown
  keys are an error (so a typo is not silently ignored). `deploy/config.example.json` is a starting point.
- **Environment**: every option `x` can be set with `KNOCKKNOCKIE_X` (upper case). An empty variable counts as not set. A
  `KNOCKKNOCKIE_*` variable that matches no option is a warning.
- **Secrets** (`proxy_secret`, `apns_key`, `fcm_service_account`) can also come from a file, so that they need
  not sit in the environment: `KNOCKKNOCKIE_PROXY_SECRET_FILE=/run/secrets/kk` in the environment, or `"proxy_secret_file":
  "/run/secrets/kk"` in the JSON. One trailing newline is removed.
- **Precedence**, highest first: the environment variable, the environment `_FILE` variable, the JSON value, the JSON
  `_file` key, the default.
- **Lists** are JSON arrays in the file and comma-separated in the environment
  (none of the current list options needs it). Two options take JSON in the environment too: `rules` and `apps`
  (`KNOCKKNOCKIE_RULES='[{"id":"home","match":["*"],"from":["198.51.100.7/32"],"action":"allow"}]'`). `page_lines_waiting` is separated by
  `|` in the environment, because the lines are sentences.
- **Durations** are Go durations (`90s`, `10m`, `2h`) or whole days with a `d` suffix (`14d`). Mixed forms such as `1d12h` are
  not supported; write `36h`.
- **Integers** are plain numbers; all counts and limits must be at least 1. `allow_open_gate` is `true` or `false`.

A minimal file:

```json
{
  "cookie_domain": "example.com",
  "public_url": "https://knock.example.com",
  "proxy_secret_file": "/run/secrets/kk_proxy_secret"
}
```

The same as environment variables:

```sh
KNOCKKNOCKIE_COOKIE_DOMAIN=example.com
KNOCKKNOCKIE_PUBLIC_URL=https://knock.example.com
KNOCKKNOCKIE_PROXY_SECRET_FILE=/run/secrets/kk_proxy_secret
```

The container image sets `KNOCKKNOCKIE_STATE_DIR=/data`, `KNOCKKNOCKIE_LISTEN=:8080`, `KNOCKKNOCKIE_API_LISTEN=:8081` and
`KNOCKKNOCKIE_ADMIN_LISTEN=:8082`.

## General

| Option | Default | Meaning |
|---|---|---|
| `listen` | `127.0.0.1:8080` | Address of the gate listener (for the proxy only): `/verify`, `/verify/status`, `/page`, `/healthz`. The default is the loopback address: a proxy on the same machine reaches it, nothing else does. A non-loopback address (including `:8080`) without `proxy_secret` is an error, see `allow_open_gate`. The container image sets `KNOCKKNOCKIE_LISTEN=:8080` in its environment, and **the environment wins over a config file**: a `listen` in your file is overridden. To bind elsewhere, set `KNOCKKNOCKIE_LISTEN` yourself. |
| `api_listen` | `127.0.0.1:8081` | Address of the app API listener. Empty turns the API off (and pairing with it). Must differ from `listen`. The container image sets `KNOCKKNOCKIE_API_LISTEN=:8081` in its environment, and the environment wins over a config file (set `KNOCKKNOCKIE_API_LISTEN` to bind elsewhere). |
| `reset_settings` | `false` | When `settings.json` is damaged, invalid or missing beside existing state, start with the settings from the configuration instead of refusing to start; a damaged file is kept as `settings.json.corrupt-<time>`. Set it for **one** start only (`KNOCKKNOCKIE_RESET_SETTINGS=true`), then remove it: while it is on it silently drops the rules and apps changed at runtime at **every** start, so it logs a `config_warning` each time and `config check` warns. A first start with no state at all just seeds the settings and needs nothing. |
| `admin_listen` | `127.0.0.1:8082` | Address of the web console and the admin API. Empty turns it off. On a loopback bind, a browser on this machine (`Host` `localhost`, `127.0.0.1` or `[::1]` with this port, no forwarded headers) needs no secret; a proxy on the same machine must send the secret or a forwarded header ([console.md](console.md)). Like `listen` it needs `proxy_secret` beyond loopback (or `allow_open_gate`), and must differ from `listen` and `api_listen`. Publish it deliberately, ideally behind the gate: [console.md](console.md). The container image sets `KNOCKKNOCKIE_ADMIN_LISTEN=:8082`. |
| `console_url` | empty | Public https URL of the web console, for example `https://console.example.com` (an http(s) URL with a host and no path). The host must be **inside `cookie_domain`** and **differ from the host of `public_url`** (a configuration error otherwise). It is used to build the one-time **setup link** printed at the very first start ([install.md](install.md)) and, **while that link is open**, it lets the gate pass the setup page and nothing else on that host ([security.md](security.md)). The same address is the **relying party of the console's passkeys** (the host is the passkey's relying party id, the full origin must match exactly), and the host the `knockknockie passkeys reset` link points to and the gate lets through while that link is open ([console.md](console.md#signing-in)). Without it the links are the path alone, the gate passes nothing, and the passkey host is whatever the proxy reports in `X-Forwarded-Host`: set it. A passkey made at one host does not work at another, so decide it before you add passkeys. The compose files and the systemd example set it. |
| `setup_link` | `true` | On a truly first start (none of `keys.json`, `devices.json`, `sessions.json`, `settings.json` exists in the state directory) print a one-time link on standard error that makes the first admin key in the console, and let the gate pass the setup page for 30 minutes. Off: only the command-line hint is printed and the gate never opens. On any later start the link is never offered, whatever this says. |
| `public_url` | empty | Public https URL of the API, for example `https://knock.example.com`. Printed in pairing links and sent in push data. Without it `pair` needs `--url`. A plain `http` URL is accepted with a warning. |
| `server_name` | `KnockKnockie` | The name the app shows for this server (1 to 60 characters). |
| `state_dir` | `/var/lib/knockknockie` (the image: `/data`) | Directory for devices, sessions, requests, history and the admin socket. One server per directory (a lock enforces it). At start the server refuses a directory that is not owned by its user (it never changes such a directory), and refuses one that is open to group or others *and* already holds state files (it may have been tampered with: inspect it, `chmod 700`, start again). Otherwise it makes the directory mode 0700 and logs `state_dir_tightened` (with the old and new mode); leftover temporary files are removed. |
| `socket` | `<state_dir>/admin.sock` | Path of the admin socket. A Unix socket path is limited to about 100 bytes; `config check` flags a longer one. |

## The gate (bootstrap)

| Option | Default | Meaning |
|---|---|---|
| `cookie_domain` | required | The registrable domain the session cookie covers, for example `example.com`. Protected hosts must be this domain or a subdomain. A leading dot is ignored; it must contain a dot. |
| `proxy_secret` | empty | Shared secret the proxy sends in `X-KK-Proxy-Secret` on `/verify` and `/page`. At least 32 characters (`openssl rand -hex 32`). Not setting it is a warning on a loopback listener (any local process can use the gate), and an error on any other `listen` unless `allow_open_gate` is true. |
| `api_admin` | `false` | Honour the `admin` scope of an API key on the public app API listener (the knock host). Off: an `admin` key works only on the admin listener (the console host, behind the gate) and for the CLI, so a leaked admin key is not enough without passing the gate; calls answer `403 admin_listener_only`. `read`, `relay` and `approve` keys are unaffected. See [api.md](api.md#where-it-is-served). |
| `allow_open_gate` | `false` | Let the gate listener and the admin (console) listener run **without** `proxy_secret` on an address beyond loopback. Only for a network where nothing untrusted can connect at all; it warns loudly at start. |
| `client_ip_header` | `X-Forwarded-For` | The one header that carries the visitor's address. No other header is trusted for it. |
| `client_ip_hops` | `1` | For a comma-separated header: which entry from the right is the visitor (1 to 10). `1` is the entry your nearest proxy appended. Count the proxies of yours that append. |
| `country_header` | empty | Header with the visitor's country code, if your proxy or CDN sets it (for example `CF-IPCountry`). Empty: no country is recorded. Never name a header a visitor can send. Only shown to you; never used for a decision. |
| `api_client_ip_header` | empty | Header with the app's address on the API listener. Empty means the TCP peer, which behind a proxy is the proxy: set it (to `X-Forwarded-For` in the examples), or every phone shares one rate-limit bucket. Set it only when `api_listen` can be reached by the proxy alone; `config check` warns if `api_listen` is not a loopback address. |
| `api_client_ip_hops` | `1` | Like `client_ip_hops`, for `api_client_ip_header` on the API listener (1 to 10). |
| `outside_domain` | `refuse` | What to do with a host outside `cookie_domain`: `refuse` or `allow` (let through ungated; warns). Rules do not apply to such hosts. |
| `public_scheme` | `auto` | Scheme of the absolute redirects: `auto` (from `X-Forwarded-Proto`, or the scheme in nginx's `X-Original-URL`), `https`, `http`, or `relative` (never absolute). Use `https` when TLS ends before your proxy. |
| `refusal_status` | `403` | Status of a refusal. Any 4xx except `401` and `407`; `401` and `407` are refused because they make clients delete stored passwords or fall into authentication prompts. `/verify/status` (nginx) always answers `403` whatever this is, and the pages and refusals from `/verify` and `/page` carry it. See [security.md](security.md). |
| `marker_header` | `X-W` | Name of the marker header added to every refusal. |
| `marker_value` | `1` | Value of the marker header. |
| `session_cookie` | `__Secure-w` | Name of the session cookie (`Domain=cookie_domain`, `Secure`, `HttpOnly`, `SameSite=Lax`). A `__Host-` name is an error: browsers refuse `__Host-` cookies that carry a `Domain`. |
| `ticket_cookie` | `__Host-wt` | Name of the ticket cookie (host-only, `Secure`, `HttpOnly`, `SameSite=Strict`). It must start with `__Host-`, otherwise it is an error. |
| `reserved_prefix` | `/_w/` | Path prefix reserved for the press endpoint of the landing page. Leading and trailing slash. Paths under it on protected hosts do not reach your application. nginx routes it to the gate explicitly; keep both equal. |
| `pass_header` | `X-KK-Pass` | Header carrying a client's signed pass; see [own-clients.md](own-clients.md). |

## Policy: rules and apps (settings)

What happens to a request is decided by an ordered list of rules and the app a request belongs to; the full explanation, patterns, examples and the
tester are in [rules.md](rules.md).

| Option | Default | Meaning |
|---|---|---|
| `rules` (setting) | `[]` | Ordered rules, first match wins, as JSON: `[{"id":"home","match":["*"],"from":["198.51.100.7/32"],"action":"allow"}]`. Patterns are `host[/path]`; `action` is `allow`, `challenge` or `block`. Fixed while set here. |
| `apps` (setting) | `[]` | Ordered apps, first match wins, as JSON: `[{"id":"grafana","name":"Grafana","match":["stats.example.com/grafana"]}]`. An app may carry `"shared": true` (default false): it comes with every approval, see [rules.md](rules.md#shared-apps). A request that matches no app belongs to the implicit app of its host. Fixed while set here. |
| `default_action` (setting) | `challenge` | What happens to a request no rule matches: `allow`, `challenge` or `block`. (Anything other than `challenge` makes hosts you forget **ungated** or unreachable; `challenge` fails safe.) |
| `block_status` (setting) | `403` | Status of a request refused by a block rule when it is no page view (a short text refusal). A browser that opens a blocked page sees the usual landing page instead, and Space shows the refused page: it is not told that it is blocked, and nobody is asked. Never `401`. |

In a configuration file the rules are written as JSON, not as strings, and a rule without an `id` gets `rule-N` from its position.

## Removed options

These options of the first version no longer exist. A configuration that still sets one (in the file or as `KNOCKKNOCKIE_*`) is an
error that names the replacement.

| Removed | Use instead |
|---|---|
| `include` | rules: set `default_action` to `allow` and add `challenge` rules for the hosts to gate (or leave it at `challenge` and `allow` the exceptions) |
| `exclude` | a rule `{"id":"…","match":["host"],"action":"allow"}` before the rules that challenge those hosts |
| `trusted_networks` | a first rule `{"id":"home","match":["*"],"from":["198.51.100.0/24"],"action":"allow"}` |
| `webhook_url`, `webhook_secret` | webhooks are created at runtime: the console, `knockknockie webhooks add --url … [--secret-file FILE|-]`, `POST /api/v1/webhooks`; see [webhooks.md](webhooks.md). Their signature changed (`v1=` over timestamp and body). |

## Limits and lifetimes (settings)

| Option | Default | Meaning |
|---|---|---|
| `pending_ttl` (setting) | `120s` | How long a request waits for a decision before it expires. (Over an hour is a warning.) |
| `collect_ttl` (setting) | `10m` | After an approval, how long the browser has to collect its session. |
| `ticket_ttl` (setting) | `15m` | Lifetime of the ticket cookie: how long a landing page stays valid for pressing, and the time within which a waiting browser is recognised. |
| `ip_limit` (setting) | `3` | New requests per address (per /64 for IPv6) within `ip_window`. |
| `ip_window` (setting) | `10m` | The window of `ip_limit`. |
| `minute_limit` (setting) | `6` | New requests in total per minute, from anyone. |
| `hour_limit` (setting) | `40` | New requests in total per hour. |
| `deny_block` (setting) | `30m` | How long an address that was refused cannot ask again. |
| `min_session` (setting) | `5m` | The shortest session an approval can give. |
| `max_session` (setting) | `30d` | The longest session. The app offers 15 minutes, 1 hour, 3 hours, 8 hours, 24 hours, 3, 7, 14 and 30 days; a longer value is cut to `max_session`, a shorter raised to `min_session`. |

When a limit is hit the visitor sees the landing page again and nothing is sent to your phone. Only one request per address
can be waiting at a time.

## Session binding (settings)

A session cookie works from anywhere unless you bind it. A bound session works only where the browser knocked from; a
cookie that turns up anywhere else is a copied one, or the browser moved (another network, mobile data), and either way
the browser can simply knock again from where it is. All of these are off by default, apply at once (to open sessions
too) and are on the console's *Limits* page.

| Option | Default | Meaning |
|---|---|---|
| `session_bind` (setting) | `off` | What every session is bound to: `off`, `network` (the IPv4 /24 or IPv6 /64 of the knock) or `address` (the IPv4 address; for IPv6 the /64, because IPv6 privacy addresses change inside it every few hours). Whatever this says, an approval can bind its own session to the address (*Only from this address* in the apps and the console). |
| `session_bind_country` (setting) | `false` | Also bind to the country of the knock. Needs `country_header`; a session whose knock had no country is not bound to one. |
| `session_bind_browser` (setting) | `false` | Also bind to the browser's exact User-Agent. Updating the browser changes it, and the session ends. |
| `session_mismatch` (setting) | `end` | What a bound session used from elsewhere does: `end` (the session ends at once, also where it was let in, and `session.ended` says why) or `refuse` (only that request is refused; the session keeps working where it was let in). |
| `session_idle` (setting) | `off` | End a session nobody has used for this long (at least `15m`), whatever its approval said: an approval for 30 days with `session_idle: 12h` ends after a quiet half day. |

A bound approval is also **collected** only from where the knock came from: a ticket cookie carried elsewhere before the
browser collected gets nothing (with `end` the approval is withdrawn).

Things to know before you bind:

- The address is the one the gate sees, from `client_ip_header`. If that is wrong (every visitor is your proxy, or
  `unknown`), binding does not protect anything, and an `unknown` address never matches: every bound session ends at once.
  Check the `ip` of a `request_created` log line first.
- A browser with both IPv4 and IPv6 may change family between requests. If yours do, bind to `network`, or give the
  protected hosts one family.
- Phones change addresses when they move between Wi-Fi and mobile data, and mobile carriers share and rotate IPv4
  addresses (CGNAT). With `address` a phone on the move knocks more often; `network` is the gentler choice.

## Storage bounds (`max_devices` is bootstrap, the rest are settings)

| Option | Default | Meaning |
|---|---|---|
| `entries_retention` (setting) | `14d` | How long refused attempts (history entries) are kept. |
| `max_entries` (setting) | `2000` | Most history entries kept (at most 100000). |
| `requests_retention` (setting) | `30d` | How long decided requests are kept; they feed the history in the app. |
| `max_requests` (setting) | `1000` | Most requests kept (at most 100000). |
| `max_sessions` (setting) | `2000` | Most open sessions; the oldest is replaced (at most 100000). |
| `max_devices` | `20` | Most paired devices. `max_devices` x `api_rate_key` x 3 must not exceed 20000 (the nonces the API remembers), otherwise it is a configuration error. |

The state files are rewritten as a whole, which is why the bounds exist.

## The app API (bootstrap)

| Option | Default | Meaning |
|---|---|---|
| `api_rate_ip` | `120` | API calls per address per minute, before authentication. |
| `api_rate_key` | `120` | API calls per paired key per minute. Raising it needs a lower `max_devices` (see there). |
| `pair_attempts` | `5` | Failed pairing attempts per address per `pair_window`. |
| `pair_window` | `1h` | The window of `pair_attempts`. |
| `pair_ttl` | `10m` | Lifetime of a pairing token. |
| `sse_per_device` | `3` | Open event streams per device. |
| `sse_total` | `200` | Open event streams in total. |

## Push (credentials are bootstrap; the texts are settings)

All optional. Without any provider the app still works, but only learns of knocks while it is open. Setup of each provider is in
[apps.md](apps.md). Other software can be told through [webhooks](webhooks.md), which are not an option.

| Option | Default | Meaning |
|---|---|---|
| `apns_key` | empty | Contents of the APNs `.p8` key (token authentication). Multi-line PEM: prefer `apns_key_file`. |
| `apns_key_id` | empty | APNs key id. |
| `apns_team_id` | empty | Apple developer team id. |
| `apns_bundle_id` | empty | Bundle id of the app: the APNs topic. |
| `apns_environment` | `production` | Environment for tokens the app registered without one: `production` or `sandbox`. The app normally says which. |
| `fcm_service_account` | empty | Contents of the Firebase service account JSON (FCM HTTP v1), or use `fcm_service_account_file`. |
| `push_title` (setting) | `Someone is knocking: {host}` | Notification title. |
| `push_body` (setting) | `Code {code} · {client} · {where}` | Notification body; empty segments between ` · ` are dropped. |

Placeholders of `push_title` and `push_body`: `{host}`, `{app}` (the app's name; the host for an implicit app), `{code}`, `{client}` (for example "Safari, iPhone"), `{ip}`,
`{country}` and `{where}` (the address with the country: `198.51.100.7 (PL)`). Setting only part of the APNs options, or an
invalid key, is a configuration error.

**Push credentials can also be set in the console** (the setup guide's *Get notified* step; [console.md](console.md#the-setup-guide)) instead of here. They are stored in the state directory in
`push.json` (mode 0600, validated before they are kept, **never returned by any API**; the console and API show only whether they are configured and the key id or project id). They can be replaced
or removed there. **The options above win**: a provider set by the configuration file or environment is shown as *fixed by configuration* and the console cannot change it (`422 fixed`). Use the options for
a deployment you keep as code and the console for one you set up by hand; mixing them per provider is fine (APNs from the file, FCM from the console). A damaged `push.json` makes the server refuse to start, as
the other state files do ([operations.md](operations.md#the-state-directory)).

## Pages (settings)

See [customization.md](customization.md) for examples.

| Option | Default | Meaning |
|---|---|---|
| `page_title` (setting) | `{host}` | Title of the pages. `{host}` is the requested host. |
| `page_lang` (setting) | `en` | `lang` attribute of the pages: a language tag such as `en` or `pl`. |
| `page_logo_file` (setting) | built-in mark | PNG or SVG file shown on the pages (at most 256 KiB). In the settings document the logo is the image itself (`page.logo`, base64). |
| `page_color_accent` (setting) | `#e4e4e7` | Colour of lit dots and the focus line (`#rgb` or `#rrggbb`). |
| `page_color_background` (setting) | `#0a0a0b` | Page background. |
| `page_color_text` (setting) | `#74747a` | Text colour. |
| `page_font` (setting) | a monospace stack (`ui-monospace`, `SFMono-Regular`, `Menlo`, `Consolas`, `Liberation Mono`, `monospace`) | CSS font stack; only letters, digits, spaces and `, - _ . ' "` are allowed. The pages are set in small, quiet, upper-case letters, which suits a monospace face. |
| `page_line_landing` (setting) | `Press space to wait` | The landing line; it is the button (1 to 200 characters). |
| `page_line_refused` (setting) | `Not this time.` | The line of the page a browser sees after its knock was refused on the phone, under the scattering dots. |
| `page_lines_waiting` (setting) | five quiet lines | 1 to 12 lines of the waiting page, shown in turn (environment: separated by `\|`). |
| `page_line_seconds` (setting) | `6` | Seconds each waiting line is shown (1 to 3600). |

## Checking

`knockknockie config check` loads the configuration the way `serve` does and prints every error (the server will not start) and
warning. It exits with status 1 when there are errors. Typical errors: a missing `cookie_domain`, a `proxy_secret` shorter than 32
characters, `max_devices` x `api_rate_key` x 3 above 20000, a non-loopback `listen` without `proxy_secret` (and without `allow_open_gate`), a `__Host-` session cookie name or a
ticket cookie name without `__Host-`, `listen` equal to `api_listen`, an invalid colour, font, rule, app, host pattern or CIDR, a removed option, an unreadable logo, a `refusal_status`
of 401, an unknown key in the file. Typical warnings: no `proxy_secret` (on a loopback listener), `allow_open_gate`, no `public_url`, no push provider, `outside_domain:
allow`, a plain-http `public_url`, a session cookie without a `__Secure-` prefix, `api_client_ip_header` with a non-loopback
`api_listen`, and environment variables that start with `KNOCKKNOCKIE_` but are not options (a typo would otherwise be ignored).
