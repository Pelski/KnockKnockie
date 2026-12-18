# Things that cannot knock, and sites behind a CDN

The gate asks a stranger to knock: a browser, a person, a phone to approve. Some visitors cannot: a phone app that calls your API, a calendar or feed reader, a monitor, `git`, a package manager, a webhook sender. The
console's setup guide, step 6 *Things that cannot knock* (optional, at `/guide/cannot` in the console, [console.md](console.md#the-setup-guide)), lists the usual cases; each one is **one click that adds an "always let in" rule**. The rule appears in the guide under
*Added here* and, with everything else, under *Rules* ([rules.md](rules.md)), named after the case. Nothing is added until you press the button, and a rule is only as wide as the pattern you type: a host, or `host/path`.

Under steps 1, 4, 5 and 6 the guide also shows **What the gate does now**: the rule tester ([rules.md](rules.md#trying-a-change)) for an example URL, as a stranger and as you, so each step proves itself.

## Phone apps or webhooks

A host, or one path, that only apps and services call: `api.example.com`, `api.example.com/hooks`. Add it as an always-let-in entry:

```json
{ "id": "apps", "name": "Phone apps or webhooks", "match": ["api.example.com/hooks"], "action": "allow" }
```

(a rule like this, which the guide's button makes for you; or in the console *Rules*, the *Always let in* lane; or `knockknockie settings put`, [operations.md](operations.md)). Prefer a path to a whole host when only one path is meant, and remember that the gate sees the path as the proxy hands it over ([rules.md](rules.md#paths-and-the-proxy)).
Webhooks that **you** send out of KnockKnockie are a different thing ([webhooks.md](webhooks.md)); this is for webhooks other services send **to** a site you protect.

## Public files

Downloads and static files anyone may fetch: `files.example.com/public`. The same: an *Always let in* entry for the host or path.

## Health checks

A monitor that asks for one path: `app.example.com/healthz`. Let in exactly that path; a monitor that asks for more than that is better served by a pass device (below).

## Calendars and feeds

Calendar and feed readers cannot press a button. Share the path they fetch: `cal.example.com/feed`. Such URLs are often capability links (a secret in the path): anyone who has the link can read the feed, and a session that
touches such a path stores it ([security.md](security.md), the item on `lastPath`), so prefer a secret in the query string, which is never stored.

## git over https, package registries, API clients

- **Your own tools:** pair a **pass device** (*Devices*, or `knockknockie pair --no-approve --pass-host git.example.com --name "backup job"`) and make the tool send its pass header. The tool never knocks, the pass is
  signed and limited to the hosts you named, and you can revoke it ([own-clients.md](own-clients.md)). Samples for curl, Go, Swift and Kotlin are there.
- **Tools you do not control** (a package manager, a CI service): let in the **exact path** they call, for example `registry.example.com/v2`. The guide's button for this case is *Allow this path*.

## An installed web app (PWA)

It works. The first visit shows the waiting page; once you approve, the app loads. The installed app's service worker re-fetches the document with `Accept: text/html`, and is shown the same page as a browser
(which `GET`s get the landing page is spelled out in [proxies/other.md](proxies/other.md)). Only the paths it calls **before anyone has approved**, such as the manifest or push endpoints, need an entry: add them as
for phone apps above.

## Behind a CDN (Cloudflare and similar)

A CDN in front of your proxy changes three things. The guide's *Behind a CDN* disclosure inside step 1 shows them with your values (`GET /api/v1/setup/snippets`, the `cdn` object).

1. **The visitor's address and country come from the CDN's headers.** Set, for Cloudflare:

   ```sh
   KNOCKKNOCKIE_CLIENT_IP_HEADER=CF-Connecting-IP
   KNOCKKNOCKIE_CLIENT_IP_HOPS=1
   KNOCKKNOCKIE_COUNTRY_HEADER=CF-IPCountry
   ```

   **This is only safe if your proxy accepts traffic from the CDN alone** (a firewall that admits the CDN's addresses, or the CDN's authenticated origin pulls). Otherwise a visitor can reach the proxy directly and send
   `CF-Connecting-IP` with any address, and every address-based rule (`from`, the limits, "my network") is theirs to choose ([security.md](security.md)).
2. **The proxy must pass those headers to the gate.** Traefik's `kk-gate` is an allow-list: add `CF-Connecting-IP` and `CF-IPCountry` to its `authRequestHeaders`
   ([proxies/traefik.md](proxies/traefik.md)). Caddy and nginx pass the visitor's headers on as they are.
3. **The CDN must not keep a page the gate let through,** or it may serve an approved visitor's page to a stranger. Protected sites must send `Cache-Control: private, no-store` (or the CDN needs a rule that bypasses its
   cache for those host names):

   ```caddyfile
   header ?Cache-Control "private, no-store"          # in every protected site block of Caddy
   ```

   ```yaml
   kk-nocache:                                         # Traefik: a headers middleware on the protected routers
     headers:
       customResponseHeaders:
         Cache-Control: "private, no-store"
   ```

   ```nginx
   add_header Cache-Control "private, no-store" always;    # in every protected server block of nginx
   ```

   The gate's own refusals and pages already carry `Cache-Control: no-store`; do not add a "cache everything" rule for gated hosts ([security.md](security.md#cdns-and-caches)).

Check it the way the guide does: open a protected site in a private window and look at the address and country the phone shows for the knock. If it shows the CDN's address, the header is not reaching the gate.
