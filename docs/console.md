# The web console

The console is the server's own web interface: who is knocking, who is let in, the rules and apps, devices, API keys, webhooks, the look of the
pages, the limits. It is an ordinary web page served by the server (no framework, no external resources, no CDN), and it is built on the same
[API](api.md) as everything else, so nothing in it is magic: whatever it does you can do with `curl` or the command line.

It is optional and it is a **sensitive** surface: whoever signs in with an `admin` key controls the gate. Read [Exposing it safely](#exposing-it-safely)
before you publish it.

## Turning it on

The console has its own listener, `admin_listen` (default `127.0.0.1:8082`; empty turns it off). Like the gate listener it is on the loopback
address unless you say otherwise, and a non-loopback `admin_listen` needs `proxy_secret` (or `allow_open_gate`, for a network where
nobody untrusted can connect), and must differ from `listen` and `api_listen`. The container image listens on `:8082` for the proxy.

You sign in with an API key. You get the first one in one of two ways:

- **In the browser, from the one-time setup link.** On a **truly first start** (none of `keys.json`, `devices.json`, `sessions.json` and `settings.json` exists in the state directory) the server prints once a link as a plain line on **standard error**
  (the structured log only says `setup_link_issued`, never the token): `<console_url>/setup#<token>`. Set `console_url` (the public https address of the console, for example `https://console.example.com`, inside `cookie_domain` and a different host from `public_url`; the compose files and the systemd
  example already do) so that the link carries your address; without it the link is the path alone, and on a loopback console the server also prints a `http://127.0.0.1:<port>/setup#…`
  form for this machine. The token is 256 random bits, kept only as a hash, valid for **30 minutes** and **one use**, and refused as soon as any admin key exists. The setup page takes it
  from the address (the fragment never reaches a proxy or a log), makes the first admin key, **shows it once**, and signs you in; then the [setup guide](#the-setup-guide) starts. If the link
  has expired, there is no second link (a later start prints only the command-line hint): use the command line below. Option `setup_link: false` turns the link, and the gate window, off.
- **On the command line:**

  ```sh
  knockknockie keys create --name console --scope admin
  ```

  (In docker compose: `docker compose exec knockknockie /knockknockie keys create --name console --scope admin`.)

The key is shown once. A key with
`admin` can use every screen; a key with only `read` can sign in and sees Overview and About. To decide requests from the console the key
also needs `approve` (`--scope admin --scope approve`); see [the warning](api.md#keys-and-scopes) before giving one out.

**Try it on the machine itself.** Open `http://127.0.0.1:8082/` (or `http://localhost:8082/`, or `http://[::1]:8082/`) on the server, or through an SSH tunnel
(`ssh -L 8082:127.0.0.1:8082 server`, then the same address on your own machine). A connection counts as "this machine's own browser", and then needs **no proxy secret** even when
`proxy_secret` is set and may sign in over plain http, only when **all** of these hold: the peer is loopback and `admin_listen` is bound to loopback; there is no
`X-Forwarded-For`, `X-Forwarded-Host` or `Forwarded` header; the `Host` header is `localhost`, `127.0.0.1` or `[::1]` **with the listener's port**; an `Origin`, if there is one, is
`http://` plus that same host; and `Sec-Fetch-Site` is not cross-site. Anything else still needs the secret (a `404` otherwise), and the sign-in still needs a key.

**A proxy on the same machine is not "this machine's browser".** It connects from loopback too, so it must send `X-KK-Proxy-Secret` (or at least a forwarded header, which the
Caddy, Traefik and nginx examples all add); a forwarder that sends neither, and passes a visitor-chosen `Host`, gets `404` (or `https_required` for the sign-in), not the loopback
exception. This is what stops a web page, or a forwarder that lets a visitor choose the `Host`, from being mistaken for you at the keyboard.

**The `admin` scope lives here.** The admin API (settings, keys, webhooks, devices, pairings, sessions, the tester) is served by this listener. The public API host refuses an `admin`
key (`403 admin_listener_only`) unless `api_admin` is on ([api.md](api.md#where-it-is-served)), so reaching the admin API from a script means reaching the console host (behind the
gate, with a pass), or running on the server.

## Exposing it safely

The recommended place is **behind the gate itself**: published like any protected site, so a stranger never sees its sign-in page and
you let yourself in from your phone, and it still asks for an API key. This is what the examples in `deploy/` do, as `console.<your domain>`.
That gives two independent locks: an approval, and a key.

What the proxy must do, whichever you use:

- send `X-KK-Proxy-Secret` to the console as well: it checks the secret like the gate does (a `404` otherwise);
- send `X-Forwarded-Proto: https` and the visitor's address in `X-Forwarded-For` (the console rate-limits sign-ins per address, using
  `client_ip_header`): it refuses to sign in over plain http unless the connection comes straight from loopback;
- set `X-Forwarded-Host` to the console's own host, **replacing** anything the visitor sent (the console compares a write's `Origin` with it; Caddy and Traefik write it
  themselves, nginx needs `proxy_set_header X-Forwarded-Host $host;`);
- not buffer responses (the Overview follows the event stream) and allow request bodies of up to 1 MiB (a settings document that holds a logo);
- remove the signed pass header (`X-KK-Pass`) before the request reaches the console.

**Caddy** (`deploy/caddy/Caddyfile`; `gate` is the snippet from [proxies/caddy.md](proxies/caddy.md)):

```caddyfile
console.{$KK_COOKIE_DOMAIN} {
	import gate
	reverse_proxy knockknockie:8082 {
		header_up X-KK-Proxy-Secret {$KK_PROXY_SECRET}
		header_up -X-KK-Pass # the signed pass is for the gate
		flush_interval -1    # server-sent events must not be buffered
	}
}
```

**Traefik** (`deploy/traefik/dynamic/knockknockie.yml`): a router with the gate middlewares and a console-specific strip, because the console needs the secret that
the normal `kk-strip` removes:

```yaml
    kk-console:
      rule: 'Host(`console.{{ env "KK_COOKIE_DOMAIN" }}`)'
      entryPoints: [websecure]
      tls:
        certResolver: le
      middlewares: [kk-secret, kk-gate, kk-console-strip]
      service: kk-console
  # services: kk-console -> http://knockknockie:8082, responseForwarding.flushInterval 1ms
  # middlewares: kk-console-strip removes only X-KK-Pass:
    kk-console-strip:
      headers:
        customRequestHeaders:
          X-KK-Pass: ""
```

**nginx** (`deploy/nginx/templates/gate.conf.template`): a server block for `console.<domain>` with the same four locations as a protected site (the verify
location, `@kk_page`, `/_w/`), and in `location /` the proxy to the console:

```nginx
	location / {
		auth_request /_kk_verify;
		error_page 403 = @kk_page;
		proxy_pass http://knockknockie:8082;
		proxy_http_version 1.1;
		proxy_set_header Connection "";
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-Host $host;       # replaces what the visitor sent: the console compares Origin with it
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header X-KK-Proxy-Secret $kk_secret;
		proxy_set_header X-KK-Pass ""; # the signed pass is for the gate
		proxy_buffering off;           # server-sent events
		proxy_read_timeout 1h;
		client_max_body_size 1m;       # a settings document can hold a logo
	}
```

**Chicken and egg, and the setup window.** If the console is behind the gate and you have no phone paired yet, you cannot approve yourself. For exactly this, **while a setup link is open**
(a live token, no admin key yet) **and `console_url` is set**, the gate lets through, without any approval, only `GET`/`HEAD /setup`, `/ui/app.js`, `/ui/app.css`, `/ui/mark.svg`, `/ui/favicon-light.svg`, `/ui/favicon-dark.svg`, `/ui/session`
and `POST /ui/setup` on the console host: the page that creates the first key. Everything else on the console host, and every other host, is gated as usual, and a `block` rule still wins. The
window closes with the token. Setup then gives **your browser** a **one-hour gate session** for the console host's application and nothing else (it is recorded as approved by the new key, so
removing the key takes it back), so you are not locked out of the console host before a phone exists. After that: pair a phone (the guide's second step), or add a rule that lets your own network
in ([rules.md](rules.md)); `knockknockie rules`, `settings` and `keys` work without the console, and the loopback address above works without a phone.

**Do not** publish `admin_listen` straight to the internet, and do not reuse the API host for it: the console's session cookie and its
`Content-Security-Policy` are meant for a host of its own.

## Signing in

The sign-in screen asks for an API key. The server checks it, then keeps a **session** for it: the browser holds only an opaque cookie (`HttpOnly`,
`SameSite=Strict`, `__Host-` and `Secure` over https; a plain `kk_ui` cookie only for a direct loopback connection) and the key itself is forgotten
by the page. A session ends after **15 minutes without use**, or 8 hours at the most, or when its key is removed; there are at most 50. The console's own background polling (the state, the
event stream, a waiting pairing) does **not** count as use, so an open tab left alone still signs out after 15 minutes; only what you do counts. Every change
(`POST`, `PUT`, `DELETE`) must carry the session's CSRF token and come from the console's own origin. Failed sign-ins are limited per address
(`pair_attempts` per `pair_window`, like pairing), but **a valid key is never refused because of that count** (a stranger cannot lock you out), and a request with no key or a malformed one
counts for nothing; the answer for a wrong key never says why. A key with the scope `read` or `admin` can sign in; a
key with only `relay` or `approve` cannot.

The pages carry a strict Content-Security-Policy with no inline script or style and no external resource; the gate's own pages stay script-free.
The console is in English.

## Addresses

The console has real addresses (the History API; there are no `#/` routes): `/` (Overview), `/rules`, `/apps`, `/devices`, `/keys`, `/webhooks`, `/appearance`, `/limits`, `/about`, and the setup guide at `/guide`. The first-run
page stays `/setup#<token>`, which is why the guide is not at `/setup`. Some states live in the path: `/guide/<proxy|phone|notify|access|signin|cannot|done>` opens that step, and `/rules/advanced`, `/devices/advanced`,
`/devices/pair`, `/keys/new`, `/webhooks/new` and `/apps/new` open that panel. Reload and deep links work, Back and Forward stay in the console and restore the scroll position, the page title follows the screen, focus moves to the
screen's heading, and after signing in you land where you asked (only a bare `/` right after signing in goes to `/guide` while setup is unfinished). Old `#/rules`-style bookmarks are converted. An unknown path shows a
*Not found* view inside the console; the server answers `404` with that page for a browser navigation only, and a plain JSON `404` for assets, the API and images.

These addresses are served by the **console listener only** (`admin_listen`); the gate listener and the app API do not serve them. The first-run gate window is unchanged and exact (`/setup`, `/ui/app.js`, `/ui/app.css`,
`/ui/mark.svg`, the two favicons, `/ui/session` and `POST /ui/setup`): `/guide`, `/rules` and the rest are **not** in it, so they need an approval like any other page of the console host.

## The setup guide

After the first sign-in the console opens a **Setup** guide at `/guide` of seven steps, two of them optional (the menu item disappears when setup is done; the guide stays reachable by its address and from **About**). Each step has one sentence of explanation and **checks itself live**, and steps 1, 4, 5 and 6 also show **What the gate does now**: the rule tester for an example URL, as a stranger and as you, so each step proves itself:

1. **Connect your reverse proxy.** The gate must be asked. The step is done when a request has arrived **with the right proxy secret** (the gate records when it last happened). It shows a ready-made
   configuration for Caddy, Traefik and nginx for one protected site, with this server's real gate address, the reserved prefix and the cookie domain, and a copy button. **The snippets never contain the
   proxy secret**: they read it from the environment variable `KK_PROXY_SECRET` and show the option name (`proxy_secret`), so that an admin key cannot be used to read a gate bypass out of the console.
   Put the secret into the proxy yourself. A *Behind a CDN* disclosure inside this step shows the settings and headers that change when a CDN sits in front ([recipes.md](recipes.md#behind-a-cdn-cloudflare-and-similar)).
2. **Pair your phone.** A pairing QR code in the browser, with the link and typed code; the step turns done with a live "paired" and the **fingerprint** to compare with the phone.
3. **Get notified when someone knocks.** Push credentials, set **here** instead of in the environment: for the iPhone the APNs `.p8` key (upload or paste) with key id, team id, bundle id and
   environment; for Android the Firebase service-account JSON. They are validated before they are kept (a service account's `token_uri` must be exactly `https://oauth2.googleapis.com/token`) and stored in the state directory (`push.json`, mode 0600). **No API ever returns them**: the console
   shows only "configured" and the key id or project id; you can replace or remove them. Credentials set in the configuration file or environment win and show as fixed. **Send a test notification**
   sends one to each paired phone and shows the provider's real answer; it carries no knock data, so there is nothing to approve. Without this step the apps still work while open. Details of the provider
   side are in [apps.md](apps.md).
4. **Choose who gets in without asking.** **Add my network** prefills the address the console sees (a `/32`, or the `/64` around an IPv6 address; editable) as an "always let in" entry for your own network. When that address is **shared** (loopback, private, CGNAT, link-local, or the connection's own peer, such as the proxy's or a container network's address, the same for every visitor) there is **no prefill**, and the console asks for confirmation before a rule from such a range or an unrestricted "allow everything", and a
   plain list of hosts for public pages. These are the same entries as the Rules screen ([rules.md](rules.md)).
5. **Sign-in page** (optional). If your sites send people to a single sign-on host, pick the provider (Authentik, Authelia, Keycloak, Zitadel, Pocket ID, Other or None), type the sign-in address and press **Add the sign-in page**: it adds a shared
   app so that an approved browser is not asked again at the login host. It also shows the proxy configuration with the gate first, and, off by default, a button to let the provider's token endpoints in. See [sign-in.md](sign-in.md).
6. **Things that cannot knock** (optional). Phone apps and webhooks, public files, health checks, calendars and feeds, git and package registries, an installed web app: each case is one click that adds an "always let in" rule,
   listed under *Added here* and under Rules. See [recipes.md](recipes.md).
7. **Try it.** A link to open a protected site in a private window.

## The screens

What you see depends on the key's scopes: `read` shows **Overview** and **About**; `admin` shows everything; deciding on the Overview needs `approve`. The menu is a sidebar in groups
(*Activity*, *Access*, *Integrations*, *Settings*); on a medium-width window it shrinks to icons, and on a phone it is a drawer. It follows the system's light or dark setting.

**Motion.** Changes to a list or a view animate: rows enter, leave and move when a knock arrives, is decided or expires, counters tick, and menus, the drawer, toasts, disclosures and the setup steps have an enter and an exit, with skeletons while something loads. Only `transform` and `opacity` move, for 120 to 260 ms, and with `prefers-reduced-motion` things fade and nothing moves.

**Overview** is a live dashboard (it updates when something happens, with a slow poll as a fallback): tiles with the counts, the **knocks waiting for an answer**, the browsers that are let in, the devices, and the activity of the last 24 hours with a timeline.
A waiting knock shows its code as dots and as digits, the host and path, the app, the address and country, the browser, and a ring with the time left. With an `approve` key there are buttons: *Approve 1 h*, *8 h* and *Deny*, and a
choice between *This app only* and *Every app*; without it the page says that this key can watch but not decide (your phone decides without any key). Open sessions show one entry per grant (the app, or "every app", and the time left;
who approved) and *End session* (admin). *End everything* ends every session and cancels the waiting requests (approve). **Refused, still blocked** lists the refusals whose address is still blocked (`deny_block`), each with **Let them ask again** (see *Taking back a refusal* below). The activity list shows recent attempts by outcome, host, path, address and client, with a count when the same thing repeated.

**Taking back a refusal.** A refusal blocks the address for `deny_block` (30 minutes by default). While that block is in force, **Let them ask again** (on the Overview, and on the same history row, which then carries a *refusal taken back* tag) lifts it: the refused browser sees the landing page again on its next load and can knock at once. It approves nothing, and the per-address knock limits still apply. It needs an `approve` or `admin` key. Blocks are kept in memory, so a restart ends them anyway.

**Rules.** Three coloured lanes of chips: **Never let in** (always refused, whatever else says yes), **Ask** (you approve each visitor on your phone; this is what happens to everything not listed) and **Always let in** (no question
asked: public pages, your own network). Each chip is a host or `host/path` pattern. Add one with the field in a lane (paste several entries at once to add them all), move it to another lane by **dragging** or from the chip's menu, and
limit it with *only from these networks*. A chip *everything else* shows the default action. **The stricter lane wins: Never, then Ask, then Always** ([rules.md](rules.md#simple-lists-and-ordered-rules)). The **Try a URL** bar takes a URL (and optionally a
client address) and highlights the chip that decides it, with the app and whether the path is ambiguous or uncertain (the gate's own code). Under **Advanced** (a disclosure) is the full ordered table (id, name, action, match patterns one per line, `from` networks,
up/down, remove, add) with the *default action* and the *status of a blocked request*. Both views edit the same document, and a document the lanes cannot express opens in Advanced with a note saying why. **Save** validates everything and answers
with each problem next to its field. When the rules are fixed by the configuration file they are shown read-only.

**Apps.** Cards. Add an app by typing a host or `host/path` and a name; the id is generated (the ids and patterns are under **Advanced: ids**). The toggle **Comes with every approval** makes an app *shared* (hint: sign-in pages); such an app carries the tag *every approval* ([rules.md](rules.md#shared-apps)).

**Devices.** Cards for the paired phones: name, platform, fingerprint, whether it may approve, pass hosts, push, last seen, remove. *Pair a phone* makes a pairing
code **shown in the browser as a QR code** with the link and typed code beneath it, waits for the phone and says who enrolled (compare the
fingerprint). Each phone has **Send a test notification** (disabled, with the reason, when the phone has not registered for notifications): it sends one through the phone's provider and shows the provider's real answer. *Add a device by its public key* is for clients that cannot scan: paste the JSON the client gives you (the form fills in) or enter the
name, platform and key by hand ([integrations.md](integrations.md)).

**API keys.** A table of the keys (name, scopes, created, last used) and a form to make one: a name and the scopes, each with a one-line explanation. The new key is
shown **once**, with a Copy button. Removing a key takes back what it approved.

**Webhooks.** A table with a dot for the last delivery; each webhook: URL, the events it gets, a new secret (leave empty to keep the current one), *Save*, *Send a test*, *Delivery log* (the last 20 results),
*Remove*; and a form for a new one (the generated secret is shown once). See [webhooks.md](webhooks.md).

**Appearance.** The logo (PNG or SVG up to 256 KiB, or the built-in mark, an SVG in blue without a background), the colours, the font stack, the title and language, the landing line, the waiting lines, the **Refused line** and
how long each waiting line shows. **Live previews** (the landing, waiting and refused pages, as a phone and as a desktop) are the gate's own pages rendered with the values you have typed; nothing applies
until you press *Save appearance*. See [customization.md](customization.md).

**Limits.** Grouped: *Requests* (how long a request waits, how long an approval can be collected, the ticket lifetime, the per-address and global limits, the cool-down after a refusal,
the shortest and longest session), *What is kept* (history and request retention and caps, the most sessions) and *Notification text* (the title and body templates with their
placeholders). Changes apply to the next request.

**About.** The version, the listeners, the public URL, the cookie domain and, with an `admin` key, **what is fixed by the configuration** and a **Setup guide** section: every step with its state (done, to do, set up, not set up), each linking to `/guide/<step>`, and *Open it again*.

### Fixed settings

A setting that is present in the configuration file or the environment is **fixed**: the console shows it read-only with a note, and the API refuses to change it
(`422 fixed`). `rules` and `apps` are fixed whenever they are set there. Everything else in the screens above is a *setting* (see
[configuration.md](configuration.md#bootstrap-and-settings)). To make a fixed setting editable again, remove it from the file and the environment and restart.

## Notes

- Console sessions live in memory: restarting the server signs everyone out. A proxy that adds its own `Authorization` header (HTTP basic auth in front of the console) makes
  every console call take the bearer path with that header, which fails: do not put basic auth in front of it (the gate is the first lock).
- The console cannot change **bootstrap** options (listeners, state directory, cookie domain, cookie names, proxy secret and header trust, push credentials,
  `public_url`): they need a restart and live in the configuration file and the environment.
- Everything it writes goes through the same validation as a configuration file. A mistake is an error message, not a broken gate.
- The console and the CLI talk to the same state: a key made with `knockknockie keys create` signs in at once.
- The UI script is syntax-checked and every endpoint it calls is covered by tests, and it was looked at in a real WebKit (not in Chromium or on a phone): try it
  once (sign in, change a setting, send a webhook test) before you depend on it.
