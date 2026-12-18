# Operations

## Before going live

The project's own tests do not cover everything. Tried once by you, before the gate protects something you care about:

- **The container and your proxy.** `docker build` (or pull the image) and `docker compose up` for the proxy you use, with your domain and
  certificates. Parsing a Compose file is not a deployment test. Check `knockknockie config check`, `knockknockie health`, the plain `403` and the landing page for your hosts,
  and that your protected application is not reachable except through the proxy.
- **The systemd unit**, if you use it (`systemctl status`, `systemd-analyze verify`, `systemd-analyze security`): it was never started.
- **A real push on each phone.** The automated tests use local substitutes for APNs and FCM. Pair a phone, knock, and see the notification arrive;
  an APNs sandbox/production or bundle-id mismatch and an FCM project mismatch only show up here.
- **The notification actions, locked and unlocked.** Press **Refuse** and **Let in** on a locked phone and on an unlocked one, and
  confirm the behaviour you expect: Refuse works locked; Let in needs the unlocked phone (and on Android the biometric prompt, which
  must show the host, code and address).
- **A Release build of each app**, installed on a phone, paired, and used for a knock: the camera scan, the hardware key, the
  biometric prompt and the pairing confirmation dialog need a real device check. The first Android build command makes a debug build; build
  a release for the phone you carry.
- **Your proxy chain.** Send a request with a forged `X-Forwarded-For` and forged `X-KK-*` headers, and a request whose absolute
  request line and `Host` header differ (nginx), and look at the `ip` and `host` in `request_created`. With a CDN, check that it
  does not cache protected hosts.
- **Revocation.** `knockknockie devices remove` a test device and `sessions end --all`, and see the browser refused.
- **The console in a browser.** The console's script has been syntax-checked and its endpoints tested, but never run in a browser by the project's own tests: sign in with the admin key,
  register a passkey, sign out and in with it, add a second passkey, try `knockknockie passkeys reset`, change a rule and a setting, look at both previews, send a webhook test, and publish it only behind the gate.
- **Your rules.** `knockknockie rules test` with a host and path that must be blocked, one that must be allowed, an encoded one (`%2f`), and your home address; and then a real
  request through the proxy for each.

See [security.md](security.md) for why each of these matters.

## The state directory

Everything the server remembers is in `state_dir` (`/data` in the container, `/var/lib/knockknockie` otherwise), a directory with mode
0700. One server per directory: it takes an exclusive lock (`state.lock`) and a second one refuses to start
("another knockknockie already uses ...").

| File | What it holds | If it is lost |
|---|---|---|
| `devices.json` | paired devices: name, platform, public key, may approve, pass hosts, push registration | every phone must be paired again |
| `sessions.json` | open sessions (only a hash of each session token) | everyone is let out and must be approved again |
| `requests.json` | waiting and decided requests (feeds the app's history and recent decisions) | the history is empty; a request waiting at that moment is gone |
| `entries.json` | the refused-attempt history | the history is empty |
| `settings.json` | the settings: rules, apps, default action, limits, retention, push texts and the page look (including the logo) | missing on a **first start** (no other state): seeded from your configuration. **Missing beside existing state, damaged or invalid: the server refuses to start** (see below; `reset_settings` uses the configuration's settings, default action `challenge`, and `health` reports it degraded). **Back this one up** if you manage rules in the console. |
| `keys.json` | integration API keys (only a hash of each secret) | every key stops working; make new ones with `knockknockie keys create`. A **damaged** file is set aside as `keys.json.corrupt-<time>`, the server starts, `health` reports it as degraded, and **whatever the lost keys approved is taken back** (grants and approvals from a key that no longer exists are removed at load, so nothing stays that nobody can revoke) |
| `passkeys.json` | the console's passkeys: credential id, **public key**, name, signature counter, dates (nothing in it can sign in) | the console signs in with an admin key once and asks for a new passkey, so **back it up** with the rest. A **damaged** file is set aside as `passkeys.json.corrupt-<time>`, the server starts, and `health` reports it as degraded. A restore also brings back removed passkeys: check `knockknockie passkeys` |
| `webhooks.json` | webhooks, **including their signing secrets in clear** (the server must sign with them) | the webhooks are gone; add them again. A **damaged** file is set aside as `webhooks.json.corrupt-<time>`, the server starts, and `health` reports no webhook is delivered until they are added again |
| `push.json` | push credentials set in the console (APNs key and ids, FCM service account), **in clear, mode 0600**; the options of the configuration win over it | the console-set credentials are gone: upload them again (or set the options). A **damaged** file makes the server refuse to start: restore it or remove it |
| `ticket.key` | the key that signs the landing-page tickets | a new one is made; open landing pages and waiting pages stop working and the browser has to press again |
| `admin.sock` | the admin socket (mode 0600) | recreated at start |
| `state.lock` | the lock | recreated |
| `*.corrupt-<unix time>` | a file that could not be read, set aside for you to look at | not used |

At start the server checks the directory. It refuses one that is not owned by its user (and never changes such a directory: "state
directory ... is owned by uid X, not by the user the server runs as"), and refuses one that is open to group or others and already
holds state files ("it may have been tampered with while it was open": inspect it, `chmod 700` it, start again). Otherwise it makes it
mode 0700 and logs `{"event":"state_dir_tightened","dir":...,"was":"750","now":"700"}`; leftover `.tmp-*` files from an interrupted
write are removed. Files are written atomically (a temporary file, a sync, a rename) with mode 0600. Pairing tokens are kept in memory only: restarting
the server invalidates a pairing link you have not used yet.

If `devices.json` or `sessions.json` cannot be read, the server sets it aside, starts empty, and also drops the sessions (nobody could end
them): it starts closed, not open. A state file with a version the server does not know (for example after a downgrade) is treated
the same way. Keep a backup before upgrading, and do not run an older server on the state of a newer one.

## Backup and restore

**Treat every backup as a secret.** It can contain webhook signing secrets, APNs and FCM credentials uploaded in the
console, `ticket.key`, device registrations, the console's passkeys (`passkeys.json`: public keys, so a copy cannot sign in, but it shows who can) and visitor history. Encrypt backups at rest, restrict access and store them
outside the repository. Back up the proxy secret, startup configuration and any external secret files separately.

Stop the server and copy the **whole** state directory, including `settings.json` (rules and apps). Individual files are
replaced atomically, but copying a live directory can mix different versions of devices, approvals and sessions.
Run the following from a private backup directory. Check that the archive was created successfully.

```sh
# binary install
umask 077
sudo systemctl stop knockknockie
sudo tar czf - -C /var/lib knockknockie > "knockknockie-state-$(date +%F-%H%M%S).tgz"
sudo systemctl start knockknockie

# Docker Compose: set COMPOSE_FILE to the absolute path of your compose.yaml.
# Verify the volume name with `docker volume ls` first.
umask 077
docker compose stop knockknockie
docker run --rm --network none -v caddy_kk-data:/data:ro \
  alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc \
  tar czf - -C /data . > "knockknockie-state-$(date +%F-%H%M%S).tgz"
docker compose start knockknockie
```

(The docker commands were not run on the machine this documentation was written on; the volume name is `<project>_kk-data`, the
project being the directory name unless you set `-p`.)

**Restoring also rolls back revocations and policy changes.** Keep traffic and outbound notifications isolated during recovery,
including after a VM or volume rollback. Stop the server, restore the files with their original owner (`knockknockie` for the
unit, `65532` in the container), mode 0600 for files and 0700 for the directory, then start the server in isolation.

Before reconnecting it, run `knockknockie sessions end --all`, review `knockknockie devices`, `knockknockie keys` and `knockknockie passkeys`,
and remove any previously revoked entries with `devices remove <id>`, `keys remove <id>` and `passkeys remove <id>`. Review rules, apps,
webhook destinations and push credentials against the intended configuration. Check `knockknockie health` and test
the rules before letting visitors back in.

## Upgrading

1. Read [CHANGELOG.md](../CHANGELOG.md) for the version you are going to.
2. Back up the state directory.
3. Replace the server:
   - **docker compose**: `docker compose pull && docker compose up -d` in the deploy directory (for a pinned tag, change the tag
     first; for an image you built, build it again and `docker compose up -d`).
   - **binary**: install the new binary over the old one, `systemctl restart knockknockie`.
4. Run `knockknockie config check` and `knockknockie health`. Sessions and pairings survive a restart.
5. Update the proxy examples if the changelog says so, and then the apps. The server comes first.

An upgrade drops nothing a visitor can see except the few seconds of restart, during which the proxy refuses (the gate is down). A
waiting visitor's page reloads every two seconds and recovers by itself.

## Logs

One JSON object per line on standard output: `docker compose logs -f knockknockie`, `journalctl -u knockknockie -o cat -f`.
Filter with `jq`:

```sh
docker compose logs --no-log-prefix knockknockie | jq -Rc 'fromjson? | select(.event == "request_created")'
```

A line looks like

```json
{"code":"58","country":"PL","event":"request_created","host":"app.example.com","id":"…","ip":"198.51.100.7","svc":"knockknockie","ts":"2026-01-01T12:00:00Z"}
```

| `event` | Meaning |
|---|---|
| `start`, `stop`, `state_loaded`, `state_closed` | lifecycle; `start` shows the listeners, whether a proxy secret is set and which push providers are configured |
| `config_warning` | something `config check` also warns about |
| `request_created` | a browser pressed and a request now waits (host, address, country, code) |
| `request_decided` | a phone decided (`state`, and the key id `by`) |
| `request_consumed` | the browser collected its approval; a session started |
| `request_expired` | nobody decided in time |
| `session_ended` | a session was ended (`reason`) |
| `pairing_issued`, `device_paired`, `device_removed` | the pairing lifecycle |
| `pair_failed` | a failed pairing attempt (`ip`, `reason`) |
| `api_unauthorized` | an API call without a valid signature (`ip`, `reason`) |
| `gate_bad_request` | the gate refused a request whose headers conflict or whose host is missing: a proxy configuration problem or a hostile request |
| `push_sent`, `push_failed`, `push_dropped`, `push_token_forgotten` | the push path (`provider`, `device`, `error`); `push_dropped` means the queue was full |
| `state_error`, `state_skipped`, `state_corrupt` | storage problems; `state_corrupt` names the file set aside |
| `setup_link_issued` | a one-time setup link was printed on standard error at the first start (`validMinutes`, `until`; never the token) |
| `ui_setup_done`, `ui_setup_refused`, `ui_setup_error` | the first admin key was made in the browser (`key` id), or a setup attempt was refused (wrong, used or expired token) or failed |
| `push_credentials_set`, `push_credentials_removed`, `push_credentials_error` | push credentials were set or removed in the console (`provider`, `keyId`; never the key), or storing them failed |
| `key_created`, `key_removed` | an API key was made or removed (`id`, `scopes`; never the key) |
| `ui_signin`, `ui_signin_failed` | a console sign-in with an admin key (`key` id; only until the first passkey exists) or a failed one |
| `ui_passkey_signin`, `ui_passkey_refused`, `ui_passkey_first`, `ui_passkey_register_refused` | a console sign-in with a passkey (`passkey` id), one that did not verify (`why`), the first passkey registered after a key sign-in, a registration that did not verify |
| `passkey_added`, `passkey_removed`, `passkeys_removed`, `passkey_reset_link_issued`, `ui_recover_done`, `ui_recover_refused` | passkey management (ids and counts only), a recovery link was printed (`validMinutes`, `removedAll`; never the token), a browser recovered with it, a recovery attempt was refused |
| `settings_changed`, `settings_invalid`, `settings_corrupt`, `settings_error` | the settings were written; a stored document failed validation or was unreadable (the server refuses to start, or with `reset_settings` sets it aside and continues); a write failed |
| `device_added`, `grant_ended` | a device added by public key; one grant of a session ended |
| `webhook_saved`, `webhook_removed`, `webhook_failed`, `webhook_dropped`, `webhook_error` | webhook management (never the URL or secret); a delivery given up after its retries; dropped because the queue was full; an event that could not be encoded |
| `state_dir_tightened` | the state directory had looser permissions and was made 0700 (`was`, `now`) |

Structured logs include addresses and codes. **Standard error can also contain the first-run admin setup link.**
Container logs and the system journal can combine both streams. Restrict access and redact logs before sharing them.

## Health

- `knockknockie health` exits 0 when the server answers on its admin socket and its gate listener's `/healthz` says `ok`. The container's
  health check runs it. It also prints a **`degraded:`** line for each thing the server started without: a damaged `keys.json` or `webhooks.json` that was set aside, or `settings.json`
  reset to the configuration (damaged or missing). **In that case it exits 1**; `knockknockie health --allow-degraded` tolerates it and exits 0 (the container's health check uses the flag,
  so that a damaged optional file does not make `depends_on: service_healthy` take your proxy offline). Monitoring that should notice a degraded server runs `health` without the flag. The same list is in the admin `GET /health` answer. A degraded line means something you set up is missing: read it.
- `GET /healthz` on the gate listener answers `200 ok`, or `503` when the state files cannot be written. It needs no secret and
  reveals nothing else.

## Revoking, and when it fails

`knockknockie devices remove <id>` removes the device, revokes its grants and withdraws its uncollected approvals.
A session with grants from other approvers can remain open. `knockknockie sessions end <id>` ends a whole session.

**A failed revocation is not done.** A removal or ending is acknowledged only when every file it touched is on disk
(for a device: `devices.json`, `sessions.json` and `requests.json`). If one of them cannot be written, the command
keeps answering `storage_error` when you repeat it, even when the others were written, and succeeds on the first
retry after storage works. After a storage error, memory and disk can disagree and a later "unknown device"
does not prove all related grants were saved as revoked, unless an earlier retry succeeded. Isolate the service, fix storage, retry the removal and run
`knockknockie sessions end --all` if you cannot account for every grant. Check the logs for `state_error` and verify
devices, keys and sessions after a controlled restart before restoring traffic.

Approvals and pairings can still succeed in memory during a write failure. Treat any `state_error` as urgent.

## Everyday commands

On a host with multiple instances, run `knockknockie config check --config FILE` first and verify the configured
`state_dir` and `socket`. Pass the same configuration to each command. A `--config` (or `KNOCKKNOCKIE_CONFIG`) file that is missing,
unreadable or invalid makes the command fail without contacting any server; the defaults apply only when no file is named.

```sh
knockknockie devices                      # who is paired
knockknockie devices remove <id>          # unpair (a unique prefix of the id is enough)
knockknockie sessions                     # who is let in now
knockknockie sessions end <id>            # let one out
knockknockie sessions end --all           # let everyone out (and expire waiting requests)
knockknockie rules                        # the rules and apps in order
knockknockie rules test --url URL [--ip IP]   # what the gate would do with a request
knockknockie settings get                 # the settings as JSON (what the console edits); `settings put FILE` replaces them
knockknockie keys                         # API keys; `keys create --name N --scope S`, `keys remove ID`
knockknockie passkeys                     # the console's passkeys; `passkeys remove ID`, `passkeys reset [--remove-all]` prints a one-time recovery link
knockknockie webhooks                     # webhooks; `webhooks add --url U [--secret-file F|-]`, `webhooks test ID`, `webhooks remove ID`
knockknockie pair [--name N] [--no-approve] [--pass-host H] [--no-wait]
```

`pair` prints the link and then waits for the phone to pair, for as long as the link lives (ten minutes), and tells you who enrolled with
the key fingerprint (compare it with the phone). `devices` has a FINGERPRINT column for the same check later.

In docker compose prefix them with `docker compose exec knockknockie /knockknockie`.

## Troubleshooting

Start with `knockknockie config check`, the log, and a request by hand ([install.md](install.md) shows how).

| Symptom | Likely cause and fix |
|---|---|
| The browser shows a plain `Forbidden` text, not the landing page | The request was not recognised as a navigation: the proxy does not forward `Accept` and `Sec-Fetch-*` to the gate (Traefik: they must be in `authRequestHeaders`). Or the host is outside `cookie_domain`: the gate refuses those without a page. Check with `curl -H 'Accept: text/html'`. |
| Every request gets `404` from the gate, or the proxy shows an error | The secret does not match: the proxy sends a different `X-KK-Proxy-Secret` (or none), or the Traefik middleware is not in the chain. Compare the environment of the proxy and the gate. |
| nginx answers `500` after pressing, or on a page | `auth_request` got a status it does not understand: the verify location must use the path `/verify/status`, and refusals must go to `/page` through `error_page 403 = @kk_page`; `/_w/` must be routed to the gate ([proxies/nginx.md](proxies/nginx.md)). |
| Pressing shows the landing page again and nothing rings (or a waiting page never appears after you came from another site) | A limit: you pressed more than `ip_limit` times in `ip_window`, or the address was refused within `deny_block`, or a request from this address is already waiting. Or the ticket cookie did not come back (see the next rows). If you opened the site from a link on *another* site while a request was waiting, the browser did not send the `SameSite=Strict` ticket, got a fresh landing page and the waiting request is orphaned (only one request per address can wait, so a new press has to wait until it expires, `pending_ttl`; it is not worth refusing: that would also start the deny cool-down). |
| After approval the browser loops back to the landing page | The session cookie is not stored or not sent: the site is on http (the cookie names need https), TLS ends before the proxy and the gate builds `http://` redirects (set `public_scheme: https`), or the host is not under `cookie_domain`. Look at the response headers in the browser's developer tools. |
| The page redirects to a private address or the gate's name | A relative `Location` was resolved by the proxy. The gate sends absolute redirects when the proxy tells it the host and scheme; check `public_scheme` and that `X-Forwarded-Proto` (or `X-Original-URL`) arrives. |
| The phone does not ring | `knockknockie config check` warns "no push provider" (nothing is configured). `knockknockie devices` shows `-` in the PUSH column: the app registered no token (notification permission denied, or an Android build without `google-services.json`). `push_failed` in the log: look at `error`. For APNs the usual cause is a bundle id or team id that differs from the app's, or sandbox versus production ([apps.md](apps.md)); for FCM a service account from a different project than the app's. |
| The phone shows the request only when opened | Same as above: push is not working; the event stream and the refresh on open still do. |
| Pairing fails | The token is used or older than ten minutes: make a new one. The server's `public_url` is not what the phone can reach. Five failures from one address in an hour block it (`pair_failed` in the log). Behind a proxy without `api_client_ip_header`, all phones count as one address. |
| The app says the server does not recognise this phone | The device was removed (`knockknockie devices`), the server's state was reset, or the phone's clock is wrong by more than a minute. |
| The address shown is `unknown`, or is the proxy's (or every phone shares one rate limit) | `client_ip_header` does not exist in what the gate receives, or `client_ip_hops` is wrong for the chain in front of the gate (for the API listener the options are `api_client_ip_header` and `api_client_ip_hops`). Do a request and read `ip` in `request_created`. |
| `knockknockie pair` says it cannot reach the running server | The server is not running, `state_dir` differs between the server and the command, the socket path is over about 100 bytes (`socket`), or the command runs as another user than the server (the socket is mode 0600). In the container use `docker compose exec`. |
| The server does not start | `knockknockie config check` lists why. "proxy_secret is not set and listen ... is reachable beyond this machine": set the secret, bind `listen` to `127.0.0.1`, or (trusted network only) set `allow_open_gate`. "another knockknockie already uses ..." means a second process has the same state directory. "permission denied" on the state directory: the directory must belong to the server's user (`65532` in the container). |
| `rules test` or the console says one thing and the gate does another | The gate sees the host and path **the proxy reports**: compare with `X-Forwarded-Host` / `X-Forwarded-Uri` (or `X-Original-URL`) as your proxy sends them, and look at `host` and `path` in `request_created`. A proxy that rewrites paths, or a different client address (`client_ip_header`, `client_ip_hops`) than you tested with, explains most of it ([rules.md](rules.md)). |
| A path rule has no effect on a path with `%2f`, `%2e`, `;`, `//`, `/./`, `/../`, a `%64`-style escape of a plain letter, raw non-ASCII, or a different case | Such paths are ambiguous (not already in normal form, [rules.md](rules.md#ambiguous-paths)): an `allow` rule never matches them, and every non-allow rule of the host counts (a block rule for any path of the host blocks them). That is intended. |
| The console shows a setting as read-only, or `PUT /api/v1/settings` answers `422 fixed` | That setting is also set in the configuration file or environment, which fixes it. Remove it there and restart, or change it there. `knockknockie settings get` and the About screen list what is fixed. |
| The console answers `404` | The request had no `X-KK-Proxy-Secret` (or the wrong one): the console checks it like the gate. Or `admin_listen` is empty. |
| Console sign-in says to sign in over https, or loops | The proxy does not send `X-Forwarded-Proto: https`, or the connection is plain http. Only a direct connection from the loopback address may sign in over http. |
| The console shows *Sign in with a passkey* and I have none (new device, or lost) | Run `knockknockie passkeys reset` on the server and open the link in the browser that should get the passkey; add `--remove-all` if a device was lost or stolen. A passkey belongs to one console address (`console_url`, or `localhost` on the machine): open the console at the same address you registered it on. |
| Adding a passkey says "already registered here", or the prompt closes at once | That authenticator already holds a passkey for this console (a second one needs another device or security key); or the page was not focused, or the browser has no passkey support for this address (an IP address, or plain http outside localhost). |
| Console sign-in says "that key was not accepted" | The key is wrong, removed, or does not have the `admin` scope (only an admin key starts the first sign-in), or a passkey already exists: then keys do not sign in at all (`passkey_only`). Failed sign-ins are rate-limited per address (`pair_attempts` per `pair_window`). A key is shown only once at creation: make a new one. |
| A webhook receiver sees nothing, or the log shows `status 401` | Check the delivery log (console, or `GET /api/v1/webhooks/<id>/deliveries`) and `knockknockie webhooks test <id>`. 401 usually means the receiver's secret differs; a connection error means the URL is not reachable from the server; a URL that is not https or private is refused when saved ([webhooks.md](webhooks.md)). |
| I lost the admin key (the console key) | The key is shown once and only a hash is kept. The console itself signs in with a passkey once one exists, so the key matters only for scripts, the command line and a first sign-in (lost passkeys: `knockknockie passkeys reset`). On the machine: `knockknockie keys create --name console --scope admin` makes a new one while the server runs (and `keys remove <id>` the old one). A **setup link is not printed again** on a later start (only the hint); if no admin key is left at all (for example `keys.json` was deleted), make one with `knockknockie keys create` on the machine (it talks to the **running** server through the admin socket, so start the server first). The state directory is the secret. |
| The server will not start: "`push.json` is damaged" | The console-set push credentials cannot be read. Restore the file from a trusted backup, or remove it and upload the credentials again in the console's setup guide. |
| The server will not start: "`settings.json` is damaged or no longer valid" | The stored settings cannot be read, fail validation, or **the file is missing while `devices.json` and friends exist** (someone deleted it, or a restore forgot it) (a damaged disk, a hand edit, a version change). The server refuses rather than silently replace the rules and apps you changed at runtime. Restore the file from a backup or fix it; or start **once** with `KNOCKKNOCKIE_RESET_SETTINGS=true`: the damaged file is kept as `settings.json.corrupt-<time>` and the configuration's settings are used (default action `challenge`). Then **remove the variable** (while it is on it replaces missing or damaged settings at every start, and says so in the log and in `config check`) and reapply your rules with `knockknockie settings put`. |
| `403 admin_listener_only` on `/api/v1/...` | An `admin` key used on the public API host: admin calls belong on the console host (behind the gate), or turn on `api_admin` knowing what it means ([api.md](api.md#where-it-is-served)). |
| Live updates stop; the app shows stale data | A proxy buffers or times out the event stream. Turn off buffering for the API host and allow long reads ([proxies/other.md](proxies/other.md)). |
| `gate_bad_request` in the log | Two header families disagree, or no host was given: a visitor sending `X-KK-*` or `X-Forwarded-*` through a proxy that does not clear them, or a proxy setup that mixes families. |
| `healthz` answers 503, or `health` says state files cannot be written | The state directory is full, read-only or owned by another user. |
| A client with a pass is refused | See [own-clients.md](own-clients.md#when-it-does-not-work). |

## Removing KnockKnockie

Remove the `forward_auth`/`ForwardAuth`/`auth_request` lines from the proxy first (otherwise it refuses everything when the gate
is gone), then stop the server and delete the state directory. Unpair the phones from the app's device screen.
