# Rules and apps

The gate decides what happens to a request from two ordered lists: **rules** (what to do) and **apps** (what the owner sees and what an
approval can be limited to). This page explains both, how paths are matched, and how to try a change before it matters.

Rules and apps are **settings**: you change them while the server runs, in the [console](console.md), with `knockknockie settings`, or
through [the API](api.md). They can also be put in the configuration file or the environment (`rules` and `apps`, as JSON), which seeds
them and then **fixes** them: while they are set there, the console and the API show them read-only. See
[configuration.md](configuration.md#bootstrap-and-settings).

## Patterns

A pattern is `host` or `host/path`.

- **The host part** is a lowercase host name where a label `*` matches one label and a leading `*.` matches any depth of subdomains
  (at least one): `app.example.com`, `*.example.com`, `a.*.example.com`. A lone `*` matches every host. Host matching ignores case and
  the port. (This is the host the proxy reports, which is the host the visitor asked for; see [Paths and the proxy](#paths-and-the-proxy).)
- **The path part** is a prefix on a segment boundary. `stats.example.com/grafana` matches `/grafana`, `/grafana/` and `/grafana/d/1`, and does
  **not** match `/grafana2`. A trailing `/*` means the same thing (`stats.example.com/grafana/*`). No path part means every path. Path
  matching is case-sensitive: `/Grafana` is not `/grafana`, but a path that matches a path pattern of its host **only when case is ignored** (`/PRIVATE` for
  `/private`) is treated as ambiguous (below), because some proxies and applications read paths without case.
- **Paths are matched as received, and only when they are in normal form** (next section). The query string is not part of the match. A pattern's path part must itself be in
  normal form, or it is an error: no `.`, `..` or empty segments, no `;`, `\`, `?` or `#`, no escape of a character that can be written plainly (`%2B` for `+`, `%41` for `A`),
  no encoded `/` or dot; escapes only for the rest, written in upper-case hex (a non-ASCII letter as `%C5%BC`, a space as `%20`). So `a+b` and `caf%C3%A9` are accepted, `a%2Bb`
  and `café` are rejected (they could never match). Host matching ignores the port and one trailing dot.

## Rules

A rule is

```json
{ "id": "no-admin", "name": "Nobody reaches the admin area", "match": ["app.example.com/admin"], "from": ["198.51.100.0/24"], "action": "block" }
```

| Field | Meaning |
|---|---|
| `id` | a short name, unique; the tester and the logs use it. A rule in the configuration file without an id gets `rule-N` from its position. |
| `name` | optional, for people |
| `match` | one or more patterns; the rule applies to a request matching any of them (at most 20) |
| `from` | optional list of client networks (CIDRs or single addresses, at most 20); the rule applies only to clients whose address is in one of them. The address is the one the gate takes from `client_ip_header` ([proxies/other.md](proxies/other.md)). |
| `action` | `allow`, `challenge` or `block` |

**The first rule that matches wins.** If none matches, `default_action` applies (default `challenge`). Rules are limited to 200 in all.

| Action | What happens |
|---|---|
| `allow` | The request goes through **without the gate**: no page, no knock, no cookie. Use it for what must be public, or for networks you trust completely. |
| `challenge` | The gate as it always was: a valid pass or session lets the request through; otherwise a stranger can knock. |
| `block` | No knocking. A browser opening the page sees the usual landing page; Space shows the refused page at once, with no request and no push, so it cannot tell a block from a refusal. Anything that is no page view (an image, a script, an API call) gets a plain refusal with `block_status` (default `403`; a short text). Sessions and passes do not help; neither does an approval for "everything". |

A block is recorded in the history as an `other` entry.

### Simple lists and ordered rules

The console shows the rules two ways, and both edit the same document ([console.md](console.md#the-screens)):

- **Three lists** (the default view): **Never let in** (`block`), **Ask** (`challenge`, also what happens to anything not listed) and **Always let in** (`allow`). An entry is a host or `host/path` pattern, optionally limited to
  some networks (`from`). **The stricter list wins: Never, then Ask, then Always.** This is the ordered rules, kept in the order block, challenge, allow, with `default_action` `challenge`: the first match
  is then always the strictest one that applies.
- **Advanced: ordered rules**, the table above, where the order is yours and the first match wins.

A document the three lists cannot express (a `default_action` other than `challenge`, or a rule that comes after a less strict one, for example an `allow` for a network before a `block` for a path) is shown in Advanced, with a note
saying why; nothing is rewritten until you save, and saving from the lists puts the rules in list order. The configuration file and `knockknockie settings` always use the ordered form. The rules of
[`deploy/config.example.json`](../deploy/config.example.json) are in list order for this reason.

### Order of a decision

For every request the gate asks, in this order:

1. Is the host outside the cookie domain? Then `outside_domain` decides (`refuse`, or `allow`), and the rules are not consulted.
2. The first matching **block** rule: refuse. (A block beats a pass and a session.)
3. An **allow** rule matches: let it through.
4. A valid **pass** for the host ([own-clients.md](own-clients.md)): let it through.
5. A **session** with a live grant that covers the request's app: let it through. If the request's app is **shared**, any live grant of the session covers it ([below](#shared-apps)).
6. Otherwise knock: the landing page and the waiting page, with the app the request belongs to.

"First match wins" is applied to the rules as one list: what decides steps 2 to 3 is the first rule that matches, whatever its action. A
`challenge` rule that matches first stops a later `allow` or `block` rule from applying.

A press on the landing page is judged against the page the visitor asked for (the `r` parameter of the form), not against the reserved
`/_w/` path.

**The reserved prefix is never let through.** Nothing under `reserved_prefix` (default `/_w/`) reaches your application, whatever the rules, passes and
sessions say: a request whose raw path, cleaned path or case-folded path lies in the prefix gets the landing page (or a plain refusal) and skips the allow
rule, the pass and the session; a `block` rule still applies. The only thing that works there is a **press**: `POST <prefix><token>` with the token of the landing page.
A press is never answered with a 2xx: if the page it asked for is allowed it is sent back there with a `303` (a `403` on `/verify/status`), and a target inside the
prefix becomes `/`. Do not serve anything of your own under `/_w/`.

### Ambiguous paths

One rule decides: **a path is unambiguous only when it is already in normal form**, apart from the case of the hex digits in its escapes. The normal form writes a
character plainly when it can be (the unreserved letters, digits and `- . _ ~`, and the sub-delimiters `! $ & ' ( ) + , = : @`), writes every other byte as `%XX` (non-ASCII,
space, `*`, `"`, `<`, `>`, `{`, `}`, `|`, `^`, `` ` ``, ...), has no `.` or `..` segment, no empty segment (`//`), and no encoded `/`, `\` or dot. The gate does **not** clean a path and then judge
the cleaned version, because the application would still receive the original; it judges the path as received, and a path that is not already clean is not trusted.

So these are ambiguous:

- any `.` or `..` segment, however written (`/a/../b`, `/./x`, `%2e%2e`), and an interior or leading `//`;
- an escape of a character that could be written plainly: `%64ocs` (for `docs`), `%2B`, `%3A`, `%40`, `%41`;
- raw characters that must be escaped: non-ASCII (`/café`), a space, `{ } | ^ ` < > "`;
- an encoded slash or backslash (`%2f`, `%5c`), a raw backslash, `;`, `#` or `?` in the path, a control character;
- a double encoding (`%25` followed by two hex digits: `%252e` becomes `.` for a second decoder);
- a bad escape, or decoded bytes that are not valid UTF-8, including overlong forms such as `%C0%AE`;
- a path over 2 KiB;
- a path that matches a path pattern of its host **only when case is ignored** (`/PRIVATE` for `/private`).

**Not** ambiguous (these keep working): `/docs/a.b`, `/a+b`, `/caf%C3%A9`, `/a%20b`, `/%7Bx`, `/x%2A`, a trailing slash, any query string.

For an ambiguous path the gate falls to the **strict side**:

- an `allow` rule with a path part never matches it, and a `default_action` of `allow` becomes `challenge`;
- rules are walked in order and every non-allow rule that **could** apply to the host (and `from`) counts, as if the path could be anything; the strictest wins
  (`block` over `challenge`). So a single block rule for `app.example.com/admin` blocks **every** ambiguous path on `app.example.com`: it might be `/admin` for the
  application. A **host-wide rule** (no path part: `app.example.com`, `*`, with or without `from`) that is reached in order still decides, unless a stricter rule that came
  earlier already holds: so "home is always let in" and "this host is public" work for every path, while a path-scoped allow does not;
- it never belongs to an app narrower than its host: it is the host's implicit app (or a host-wide app), so an approval for "only Grafana" does not cover it.

**An uncertain outcome.** If the host has apps with a path part (`stats.example.com/grafana`) and the path is ambiguous, the gate cannot tell which app the request is for. Then
**only an "Everything" grant covers it, and nobody can knock for it**: the answer is a plain refusal (never the landing page, and a press for such a target is refused too and
creates no knock), recorded in the history as `other`. The tester reports this as `uncertain`.

A visitor with an ambiguous path therefore gets a block, a plain refusal or a knock (or the host-wide rule's decision), never a free pass through a path rule. The guarantee is pinned
by a fuzz test (`make -C server fuzz`) that tries to find an ambiguous path that is allowed or narrowed, and asserts that any path judged unambiguous is byte-identical to its normal form.

### Paths and the proxy

Path rules work only if the proxy and your application agree about the path, and **the gate can only judge the path the proxy tells it**. What the three examples hand to
the gate differs (this is what the end-to-end walk observed with real proxies):

| Proxy | What the gate gets |
|---|---|
| **nginx** | the raw URI, the same string the application gets |
| **Caddy** | the raw path too; it re-encodes a backslash as `%5C` and a fragment `#` as `%23`. Caddy matches its own path matchers without case. |
| **Traefik** | a **cleaned** path: `/public/../private` reaches the gate as `/private`, `//` is merged, `%2F` and `%5C` stay encoded, and a request with `#` is rejected with `400` before the gate sees it |

**A proxy that cleans paths (Traefik) changes what is ambiguous for you, in a safe way.** The gate judges the path it is told, and what the proxy forwards to the application is that
same cleaned path, so a dotted path that reaches the gate already clean (`/public/a/../x` arriving as `/x`) is judged, and served, as `/x`. Behind nginx and Caddy the same request
reaches the gate raw, is ambiguous, and is refused (or knocks). So the same URL can be allowed behind one proxy and refused behind another; neither lets through a path the other would block.

The walk asserts, behind each of them, that when a request reaches the application the path it received is in normal form and byte-equal to what the proxy told the gate, and that
nothing under a blocked path or the reserved prefix gets through (the payloads include dot segments, encoded and double-encoded dots and slashes, overlong UTF-8, `//`, `#`, `;`,
backslashes, case variants, and requests to an upstream that routes by raw prefix and would serve a private handler for anything that is not `/healthz…`).

What remains is yours: that walk models **one** non-resolving upstream (an Express-style mount). Other upstreams are untested: a Windows or IIS server that drops trailing dots and spaces,
a framework that decodes `%2f`, an application that serves one page under several paths, another route for the same page, a trailing-slash redirect, a case-insensitive file system.
If the proxy rewrites paths (strips a prefix, merges slashes differently, decodes escapes), or your application reads a path in a way the proxy does not, a rule written for the gate's
reading may not protect what the application serves. Keep path-based rules to applications behind a proxy that forwards the path unchanged; do not rely on a path rule for
something your application would also serve under another path. When the stakes are high, put the sensitive thing on its own host and use a host rule.

## Apps

An app is a named part of your sites:

```json
{ "id": "grafana", "name": "Grafana", "match": ["stats.example.com/grafana"] }
```

Apps are an ordered list (at most 100), **first match wins**. A request that matches no app belongs to the **implicit app of its host**:
`id` and `name` are the host itself. So with no apps configured every host is its own app. An app's `id` is a short name **without dots** (`grafana`, `wiki-2`): the id of an
implicit app is the host, which has dots, so the two can never be confused. (A grant for an implicit app can still be ended by its host name.)

What apps do:

- The app shows in Knockie and the console: "Grafana on stats.example.com" instead of just a host.
- The owner chooses, when letting someone in, between **Only this app** (scope `app`) and **Everything** (scope `all`).
- A session is a set of **grants**, one per app (or one for everything) behind a single cookie. A visitor let into Grafana who then
  opens Prometheus knocks again for Prometheus, and the new approval is added to the same session.
- Ending a session ends all its grants; one grant can be ended on its own.

Apps do not change what the gate allows by themselves. They only decide what an approval covers.

### Shared apps

An app with `"shared": true` (default `false`; in the configuration file or environment `apps` entries and in the settings) **comes with every approval**:

```json
{ "id": "sso", "name": "Sign-in", "match": ["id.example.com"], "shared": true }
```

A browser whose session holds **at least one live grant, for any app**, is also let into every shared app for as long as it holds such a grant: no knock, and no extra grant is created or listed in the session. A browser with no grant knocks at
a shared app as usual, and that approval is a grant for that app only. Use it for what other apps send people through, such as a sign-in or SSO host or shared assets: approve `stats.example.com`, get redirected to `id.example.com`,
and not be asked again. It never widens anything else: block rules still apply, an ambiguous or uncertain path is still covered only by an "everything" grant, and the shared app does not open the other apps. **Mark an app shared only when
being let in anywhere is reason enough to reach it**: anyone with a grant for any one app can reach every shared app. `rules test` says "shared app: covered by any approval", and the tester shows `app.shared: true`.

## Examples

All of these use `rules` as in the console, the configuration file, or the API.

### Home network always in

```json
{ "id": "home", "name": "Home", "match": ["*"], "from": ["198.51.100.0/24"], "action": "allow" }
```

Put it first. Clients in `198.51.100.0/24` (as the gate sees their address) are never asked. This replaces the `trusted_networks`
option. The address is only as trustworthy as your proxy chain; see [security.md](security.md).

### One public path

```json
{ "id": "health", "match": ["app.example.com/healthz"], "action": "allow" }
```

`/healthz` and everything under it is public. `/healthzz` is not.

### One blocked admin path

```json
{ "id": "no-admin", "match": ["app.example.com/admin"], "action": "block" }
```

Nobody gets to `/admin`, not even someone who has been let in. Reach it through another route (the console of the application on an
internal address, an SSH tunnel). Put a block rule before any allow rule that could also match it.

### Gate only some hosts

The old `include` and `exclude`: set `default_action` to `allow` and add `challenge` rules for the hosts to gate.

```json
{ "defaultAction": "allow",
  "rules": [ { "id": "gated", "match": ["app.example.com", "git.example.com"], "action": "challenge" } ] }
```

The opposite, gate everything except one host: leave the default `challenge` and add `{ "id": "status", "match": ["status.example.com"], "action": "allow" }`.
Note the trap in the first form: a host you forget to list is **not gated**. The second form fails safe. Prefer it.

### A path-based app

Two applications on one host, approved separately:

```json
{ "apps": [
    { "id": "grafana",    "name": "Grafana",    "match": ["stats.example.com/grafana"] },
    { "id": "prometheus", "name": "Prometheus", "match": ["stats.example.com/prometheus"] } ] }
```

A knock for `https://stats.example.com/grafana/d/1` shows "Grafana"; letting it in "only this app" does not open `/prometheus`. Anything on
`stats.example.com` outside both paths belongs to the implicit app `stats.example.com`.

## Trying a change

**The tester.** In the console, the Rules screen has a tester: type a URL and a client address and it shows which rule and app apply, using the same code as the gate. On the
command line and through the API:

```sh
$ knockknockie rules test --url https://app.example.com/admin/users --ip 203.0.113.9
block (rule no-admin)
  host app.example.com, path /admin/users, app app.example.com (app.example.com)

$ knockknockie rules test --url 'https://app.example.com/healthz/..%2fadmin' --ip 203.0.113.9
block (rule no-admin)
  host app.example.com, path /healthz/..%2fadmin, app app.example.com (app.example.com)
  the path is ambiguous: no rule matches it through a path, and it belongs to no narrower app

$ knockknockie rules test --url 'https://app.example.com/healthz%2f' --ip 198.51.100.7
allow (rule home)
  host app.example.com, path /healthz%2f, app app.example.com (app.example.com)
  decided by a rule without a path part: it covers every path
  the path is ambiguous: no rule matches it through a path, and it belongs to no narrower app

$ knockknockie rules test --url https://stats.example.com/grafana/./x --ip 203.0.113.9
challenge (the default action)
  host stats.example.com, path /grafana/./x, app stats.example.com (stats.example.com)
  uncertain: the app is unknown; the gate refuses it outright, only a grant for everything covers it

$ knockknockie rules                      # the rules and apps in order
```

**The tester does not clean or encode anything silently.** The top-level answer is for the path **as you typed it**, which is what nginx hands the gate. If the typed path
contains characters a browser would percent-encode (`/café`, a space), the answer adds the browser's reading too, so you see both:

```
$ knockknockie rules test --url 'https://app.example.com/café' --ip 203.0.113.9
as typed (raw): block (rule no-admin)
  host app.example.com, path /café, app app.example.com (app.example.com)
  the path is ambiguous: no rule matches it through a path, and it belongs to no narrower app
as a browser sends it (/caf%C3%A9): challenge (the default action)
  host app.example.com, path /caf%C3%A9, app app.example.com (app.example.com)
```

Through the API the same fields are in the JSON:

```sh
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' \
  -d '{"url":"https://stats.example.com/grafana/d/1","ip":"203.0.113.9"}' https://console.example.com/api/v1/policy/test
# {"action":"challenge","ambiguous":false,"app":{"id":"grafana","name":"Grafana"},"host":"stats.example.com","hostWide":false,"normalizedPath":"/grafana/d/1","notes":null,"path":"/grafana/d/1","ruleId":null,"uncertain":false}
```

`ruleId` is `null` when the default action decided; `ambiguous` says the path is not in normal form; `uncertain` is the "app unknown, refused outright" outcome above; `hostWide` is true
when a rule without a path part decided an ambiguous path; `notes` are the sentences the command line prints; `normalizedPath` is the path as received (not cleaned); `browser` is
present only when the percent-encoded form differs, and holds the same fields for that reading. Always test a host and path that must still be refused, not only the ones that must work.

## Limits

At most 200 rules, 100 apps, 20 patterns and 20 networks per rule or app. A configuration that exceeds them, a bad pattern, a bad CIDR,
a duplicate id or an action other than `allow`, `challenge` and `block` is rejected with a message naming the problem, in the file
(`knockknockie config check`) as well as in the console and the API.
