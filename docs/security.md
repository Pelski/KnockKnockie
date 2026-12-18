# Security model

KnockKnockie decides one thing: whether a request to a protected host may reach your application, based on whether
a person you trust approved the browser that sent it. This page says what that does and does not give you, what you have to trust,
which risks remain after the design is done, and what to do to run it safely. To report a vulnerability, see
[../SECURITY.md](../SECURITY.md).

## What it protects, and what it does not

**Protected.** Requests to the hosts the gate covers (`cookie_domain`; what is gated, allowed or blocked is set by the **rules**, [rules.md](rules.md)) do
not reach your application unless:

- a rule says `allow` (a network such as your home, a public path, a host you decided to leave open; or `default_action` is `allow`), or
- they carry a session cookie from an approval you gave, that covers the app and has not expired or been ended, or
- they carry a valid signed pass for that host from a client you paired for that purpose ([own-clients.md](own-clients.md)), or
- (with `outside_domain: allow`) the host is outside the cookie domain.

A `block` rule refuses regardless of passes and sessions. Everything else gets a refusal, and a stranger who navigates with a browser gets the page that lets them ask.

**Not protected.**

- **What happens after approval.** A grant lets a browser reach one app or, if you choose *Everything*, all gated apps
  under the cookie domain. A `block` rule still wins. Host and path rules control passage through the proxy, not what a
  person may do inside an application. Keep authentication and authorization inside each application.
- **Your application's own vulnerabilities.** An approved visitor can attack it; an attacker with a pass can too.
- **Anything that does not go through the proxy.** A direct route to the application (an open port, another hostname, an internal
  network service) bypasses the gate completely.
- **Metadata.** The existence of a gate is visible to anyone who looks: refusals carry a marker header (`X-W: 1` by default,
  configurable), the status is `403`, and the page is a landing page. Nothing on it names the product, but it is not hidden.
- **The API host.** `knock.example.com` (or whatever your `public_url` is) is reachable by everyone and is not behind the gate. It
  answers unauthenticated requests with `401 {"error":"unauthorized"}` or `404`, accepts pairing only with a valid one-use token, and
  every other call needs either a signature from a paired device (the phone protocol, `/v1`) or an API key with the scope for it (`/api/v1`: `read`, `relay`, `approve`; the
  `admin` scope is refused there unless you turn on `api_admin`). It is rate-limited, but it is an internet-facing service.
- **Availability.** A visitor can make your phone ring, within the limits below. The gate fails closed: if it is down, the proxy
  refuses.

## Residual risks, in plain words

These are the things the design does not solve. Each is either something to accept knowingly or something the checklist at the end
helps with.

### Sessions

1. **An approval covers an app, or everything: you choose, and "everything" opens every gated host under the cookie domain.** Each approval carries a
   scope. *Only this app* adds a grant for that one app to the browser's session; the same browser knocking for another app needs another
   approval, except that any live grant also opens [shared apps](sign-in.md#the-fix-the-sign-in-host-is-a-shared-app).
   *Everything* is a grant for every gated app of the cookie domain (a block rule still wins). An app is whatever your `apps` list says
   it is, otherwise the host: **by default every host is its own app and the app is as wide as the host**, so "only this app" is still every path of that
   host, and a path-based app ([rules.md](rules.md#apps)) is only as precise as your patterns. Take "everything" deliberately; if two of your hosts need
   different audiences, a different cookie domain and a separate gate is the strongest separation.
2. **Sessions are bearer cookies unless you bind them.** By default a session is not bound to an address or a browser (the grants inside decide which apps
   they open): whoever holds the cookie value, from anywhere, is let in to what its grants cover until they expire or you end them. **Bind them**
   ([configuration.md](configuration.md#session-binding-settings)): `session_bind` ties every session to the network or address it knocked from,
   optionally also to the country and the exact browser, and an approval can ask for the address by itself (*Only from this address*). A copied
   cookie used elsewhere is then refused and, by default, the session ends for everyone (`session.ended` with reason `address changed`, `country changed`
   or `browser changed`). Binding narrows theft, it does not stop it: someone on the same network (the same NAT, the same IPv6 /64, a shared VPN exit)
   passes, and a User-Agent is easy to copy. `session_idle` ends sessions nobody uses. The cookie is `HttpOnly`, `Secure` and `SameSite=Lax`, and the
   server keeps only its hash.
3. **Every host under the cookie domain receives the cookie**, gated or not: your applications themselves (it is part of every request
   they get), and any ungated sibling subdomain. A compromised or careless application on any of them can read and replay it
   against every host (and app) its grants cover. Choose a cookie domain that contains only things you trust.
4. **Ending is only as good as the disk.** `devices remove` and `sessions end` answer success only after the state is written; if the
   write fails they say so ([operations.md](operations.md#revoking-and-when-it-fails)). Approvals may still work in memory
   during a write failure. Do not rely on the state surviving a restart. A **restored backup brings back sessions you ended and devices you removed**
   since it was taken: end them again.

### What the proxy tells the gate

5. **Host rules trust the proxy's host.** The gate judges the host the proxy reports. A wildcard or default-server route in the
   proxy, combined with an `allow` rule, a `default_action` of `allow` or `outside_domain: allow`, opens that upstream completely. A typo in a
   host pattern leaves a host unmatched, and an unmatched host gets the `default_action`: with `challenge` (the default) that fails safe, with
   `allow` it is a host that is not gated at all. After changing the rules, test a host and a path you expect to be refused
   (`knockknockie rules test`). With nginx the host must be `$host`, not `$http_host` ([proxies/nginx.md](proxies/nginx.md)).
6. **The address is only as good as the proxy chain.** The gate counts `client_ip_hops` entries from the right of one header. With more
   than one hop (a CDN in front of your proxy), the origin must accept connections from the CDN only; otherwise anyone can send their own
   header and a rule with `from` (such as "home is always let in") becomes a bypass. An address the gate cannot parse is recorded as `unknown`, and all of those share one
   rate-limit bucket.
7. **The proxy secret is all that separates the proxy from anyone else who can reach the gate listener.** The listener defaults to the
   loopback address, and the server refuses to start with a reachable listener and no secret unless you set `allow_open_gate`. Keep the
   secret away from the protected applications (the examples strip it) and keep the applications off the gate's network.

### What the code proves, and what it does not

8. **The code proves that the person in front of the page is the one you are looking at, not which browser gets in.** The two-digit
   code ties the request you see to the screen of the person who pressed. A phishing site that relays the real page to a victim defeats
   it: the victim presses, you compare the code with the victim's screen, and the approval is collected by whoever holds the ticket,
   from any address. Treat an unexpected knock as hostile even when the code matches.
9. **Country, browser, system and path are whatever the visitor sent** (or the proxy added). They are shown to you but are not covered by
   the decision signature; the signature covers the request id, the host, the address and the code, which the server rebuilds from
   its own record.
10. **Notification text is the server's.** The title and body come from the server's templates and are not signed. Keep `{host}` and
    `{code}` in `push_title` and `push_body` and compare the code in the app, which shows the signed fields.

### Limits can be used up

11. **Anyone can use up the knock budget.** About three addresses (`ip_limit`) fill the global per-minute and per-hour limits so others cannot
    knock, and the owner can be notified up to `hour_limit` times an hour. Five failed pairing attempts lock an address for an hour, and five wrong API
    keys or console sign-ins count the same way, including everyone behind the same NAT. (Authentication comes first: a request with no token or a malformed one counts for
    nothing, and a **valid key is never refused** because of the count, so a stranger cannot lock your integrations out.) Lower `hour_limit` if the ringing matters more than availability.
12. **Cross-site navigation orphans a waiting request.** The ticket cookie is `SameSite=Strict`, so it is not sent when a browser reaches the
    site by following a link from another site. If that happens while a request is waiting, the visitor gets a fresh landing page and
    the earlier request is orphaned until it expires. It costs the visitor a wait and counts against the limits; it is not a bypass.
13. **The API must sit behind the proxy.** Exposed directly, 1000 idle connections stall it, and with `api_client_ip_header` set a direct
    caller chooses their own address. Bind `api_listen` so that only the proxy can reach it.

### Pairing and the phone

14. **The pairing link is a bearer secret for ten minutes.** It is printed in a terminal and travels to the API URL, so anyone who can see
    the terminal, the console screen that shows its QR code, the clipboard or the chat it was pasted into, or terminates TLS in front of the API, can pair first and become an
    approver. Another app on the phone can register the `knockie://` scheme and read a link opened outside Knockie. So: **scan inside
    Knockie**, never send the link through chats, mail or the clipboard, and compare the key **fingerprint** that `knockknockie pair`
    prints when the phone has paired with the one on the phone's device screen (`knockknockie devices` lists it later). If they differ,
    remove the device.
15. **The app enforces presence, not the key.** Face ID, the fingerprint or the device credential are asked by the app before it signs. A
    rooted or jailbroken phone, or a debug build driven over `adb`, can sign approvals silently. The passcode is an accepted fallback to
    the biometric, and Android 9 and 10 also accept weak biometrics.
16. **Notification approval needs only an unlocked phone.** On the iPhone, **Let in** from a notification asks for nothing beyond an
    unlocked phone that has a passcode: whoever holds it unlocked, or a paired watch, can approve for an hour. On Android the action
    opens the biometric prompt first (and a phone without a screen lock cannot approve), but a person who holds the unlocked phone and
    knows its credential can still approve, and any app with notification or accessibility access can reach the buttons. **Refuse** works
    on a locked phone, so whoever holds the phone can refuse knocks and so start the deny cool-down for that address.
17. **There is no key attestation.** Keys live in the Secure Enclave on an iPhone and in the Android Keystore (StrongBox when present),
    but on a phone without secure hardware an Android key can be software-only, and the server cannot tell. The device screen says where
    the key is.
18. **A paired server learns** the phone's name, its address and its push token, and can show arbitrary requests. Pair only with servers
    you run. The apps trust the system certificate store with no pinning, so a TLS-terminating proxy or CDN in front of the API sees
    the challenges (it cannot forge decisions).
19. **What third parties see.** Apple (APNs), Google (FCM) and the webhook receiver see, for every knock, the host, the visitor's
    address, the country, the code, the client label ("Safari, iPhone") and the server URL. Holders of the APNs key or the FCM service
    account can raise notifications on phones whose token they know. Lock-screen previews show host, code, address and browser to
    whoever looks at a locked phone; turn previews off if that matters.
20. **A lost phone cannot be wiped remotely.** Run `knockknockie devices remove <id>`: it revokes that device's grants
    and withdraws its approvals not yet collected. Other grants in the same session can remain. Run `knockknockie sessions end --all`
    if in doubt. After a storage error, check the device list **and** outstanding access before putting the gate back online.
21. **Debug builds** (the first build command in the Android README) are debuggable and allow cleartext. Carry a release build.

### Passes

22. **A pass can be replayed for about three minutes** on its host (120 seconds into the past, 60 into the future of the server clock), and
    it is not bound to the method or the path. Use https, strip the header before the application (the examples do), give each client its
    own key, and list only the hosts it needs.
23. **Clocks must be right.** The API accepts requests within 60 seconds of the server's clock, "end all" within 120, passes as above. The
    nonce cache that blocks replays does not survive a restart, so a request captured shortly before a restart can be replayed once within
    its minute.

### Operating it

24. **Whoever can mount the state volume or open the admin socket is an administrator.** The socket is mode 0600 and the state directory 0700;
    the server enforces both. Anyone who can read the state files sees devices, public keys, hashed session tokens, addresses and
    history; the logs hold visitor addresses and codes.
25. **A CDN may cache your application's responses** for approved visitors and serve them to others without the request ever reaching the gate.
    The gate controls only its own answers (`no-store`).

### Paths, keys, webhooks and the console

26. **Path rules depend on the proxy and the application agreeing about the path, and only one non-resolving upstream was tested.** The gate matches the path the proxy reports, normalised (dot segments,
    duplicate slashes, percent-escapes of ordinary characters). nginx and Caddy hand it the raw path; Caddy re-encodes `\` and `#` and matches its own path matchers without
    case; **Traefik cleans the path before the gate sees it** (so `/public/../private` arrives as `/private`) and rejects `#`; a **Windows or IIS** upstream drops trailing dots and
    spaces; and applications may serve one page under several paths, read `%2f` or case differently, or redirect. Where the proxy and the application read the path differently, a
    rule written for the gate's reading may not protect what the application serves. Paths whose meaning is ambiguous (encoded and double-encoded slashes and dots, overlong
    UTF-8, `;`, `#`, `//` before `..`, control characters, case variants of a path pattern) never match an `allow` rule that has a path and fall to the strict side; where the host has
    path apps the gate cannot tell which app they are for and refuses them (only an "Everything" grant covers them); host-wide rules still decide them ([rules.md](rules.md)). One rule now decides: a path is unambiguous only when it is already in normal form (no dot segments, no `//`, no escape of a character that can be written plainly, no raw
    non-ASCII or space); anything else gets the strict handling, and a proxy that cleans paths (Traefik) hands the gate, and the application, the cleaned path, which is then judged as such.
    That was tested through three real proxies and against **one modelled upstream** (an Express-style mount that routes by raw prefix); other upstreams that do not resolve paths the
    way a proxy does (Windows or IIS, other frameworks, applications with several routes per page) were **not** tried, so path rules still depend on the proxy and the application agreeing
    about the path. A path rule is a convenience, not a boundary: for something
    that must not be reachable, give it its own host or take it off the network. The reserved prefix (`/_w/`) is never let through to your application, by any rule, pass or session.
27. **API keys are credentials, and `approve` is as strong as a phone that can approve.** A key with `approve` lets any waiting request in with no code check and no
    biometric (even for everything); a key with `admin` can make such a key, add a device whose private key it holds, rewrite the rules (to `allow` everything) and remove
    others. Keys are shown once and stored hashed, but whoever holds one is that key. Give each integration its own key with the least scope, prefer `relay` (it is useless
    without a phone's signature) and keep keys out of repositories, logs and the shell history. Removing a key takes back what it approved.
28. **`admin` is full control, and where it works is your choice.** An `admin` key can rewrite the rules, add an `allow` rule for everything (so it is at least as strong as
    `approve`), create keys and devices, and read everything. By default the **public API host refuses `admin`** (`403 admin_listener_only`; `api_admin` is off), so a leaked
    admin key also needs the holder to get past the gate to the console host. Turn `api_admin` on only if you accept a leaked admin key working from anywhere. `read` keys (and webhook
    receivers) see challenges, addresses and user agents of every knock; give `read` only to software you trust with that. Failed key attempts are rate-limited per address, but a
    key is a bearer secret: a leaked key is a leaked key.
29. **The console is the most powerful page you publish.** It signs in with a passkey (an admin key only starts the very first sign-in, to register one; see 43), and a session can change everything. It has its own listener, a
    strict Content-Security-Policy, no inline script, CSRF tokens, origin checks, a short idle timeout and rate-limited sign-in, and the examples publish it behind
    the gate (two locks: an approval and a passkey). It still relies on the proxy for https and for keeping strangers off `admin_listen`, the browser script has not been
    exercised in a browser by the project's own tests, and a stolen console session is as good as the passkey session it is (up to 15 minutes idle, 8 hours at the most; the console's own background
    polling does not keep a session alive). Console sessions live in memory, so a restart signs everyone out. A direct connection from the server's own loopback address needs
    no proxy secret (but still a passkey, or an admin key before the first one), which is why anyone with a shell on the server is an administrator anyway. A proxy that adds its own `Authorization` header in front of
    the console breaks sign-in; do not. Do not publish
    it without the gate, and do not publish it at all if you do not use it (`admin_listen` empty).
30. **Webhooks send what happens to a URL you chose, and a receiver is trusted with it.** Every event names hosts, addresses and codes; `request.created` is enough to
    notify a person or to build a decision message. Deliveries are signed (`v1=` HMAC over the timestamp and body), https or private-network only, never redirected,
    and cannot reach link-local or metadata addresses (checked when the connection is opened); but **an unverified receiver can be fed forged events**, and a receiver that is compromised sees every knock (it
    cannot approve without a key). Verify the signature and the timestamp, deduplicate by `id`, and treat `userAgent` and `path` as untrusted text
    ([webhooks.md](webhooks.md)).
31. **Settings change the policy while it runs.** Anyone with an `admin` key (or the CLI on the server, or the socket) can change the rules, the default action, the limits
    and the pages; the gate applies them to the next request. A setting in the configuration file or environment is fixed and read-only everywhere else, which is the way
    to keep rules out of reach of a stolen key. A damaged `settings.json` makes the server **refuse to start** (it never silently replaces your runtime rules with the configuration's seed: that could turn a gated host into an
    open one); `reset_settings` is the explicit, one-start way past it.
32. **An "Everything" grant is wide.** It covers apps you add later and the console host itself; and every app under the cookie domain receives the session cookie, so an
    application that is compromised or careless can replay a visitor's session against everything that session's grants cover. Host matching ignores the port and one trailing dot.
33. **Admin keys can probe your network through webhook tests.** `POST /api/v1/webhooks/<id>/test` makes the server connect to a URL you give (https, or http to a private address;
    never link-local or metadata) and reports the status and the error text. Treat the ability to add webhooks as network reach from the server. The webhook queue is in memory (a
    restart drops what is waiting for a retry) and its four workers are shared by all receivers, so one slow receiver can delay the others.
34. **A relay or notifier is trusted with the timing, not the decision.** One that holds only `read` and `relay` cannot sign, but it can choose which real knock to present,
    hold a signed approval until the request expires, drop an ending, and read every challenge. It must hold no `approve` or `admin` key, and the server cannot check that for it.
35. **What the owner reads is partly the sender's.** The signature covers the request id, the challenge, the host, the address, the code and the app id; the title and body of a
    push (on the iPhone) and the app's display name are labels from the server or the relay that sends them, and whoever composes a push decides what the owner reads before tapping
    "Let in". The apps show the signed fields once the request is open; compare them. A client that recognises refusals by the marker header (`X-W: 1`) will mistake them for
    application errors if you change `marker_header`.
36. **Plain HTTP between the gate and a receiver or relay.** A webhook, or an API call, over plain HTTP on a LAN shows request ids, challenges and the bearer key to anyone who
    can sniff that network. Use loopback or TLS. And if one device key is enrolled with more than one server, only the signed message's contents separate them.
37. **The setup window lets one thing through the gate without an approval.** While there is no admin key and a setup link is live, **and `console_url` is set**, the gate passes exactly
    `GET`/`HEAD /setup`, `/ui/app.js`, `/ui/app.css`, `/ui/mark.svg`, `/ui/favicon-light.svg`, `/ui/favicon-dark.svg`, `/ui/session` and `POST /ui/setup` on the console host with no approval, because no phone can be paired before the first admin
    key exists. A `block` rule still wins; every other path and host is gated as usual; the console listener only, never the API listener. What guards it is the token: 256 random bits, kept only as a hash,
    valid 30 minutes, usable once, refused once any admin key exists, rate-limited like sign-in (a valid token is never refused), and carried in the URL fragment, which no proxy or access log sees.
    The link exists only on a **truly first start** (none of `keys.json`, `devices.json`, `sessions.json`, `settings.json` in the state directory) and is printed on **standard error only**; the structured log has just
    `setup_link_issued`. So **whoever can read that output within the window, or catches the link, can make the first admin key**: use it at once and do not paste logs anywhere before then. It is never offered again on a later
    start (deleting `keys.json` does not open a window; the command line is the way back in, which needs the machine anyway), and option `setup_link: false` turns it and the window off. `console_url` must be inside `cookie_domain` and differ from `public_url`'s host (a configuration error otherwise). Without `console_url` nothing passes the gate and the link is only reachable by an address that is already let in (or on loopback). If you prefer no window at all, make the key with
    `knockknockie keys create` before the console host is published.
38. **Setup leaves a one-hour console session behind.** After a successful setup, over https and with `console_url` set, the browser gets a gate session cookie valid for **one hour**, for the console
    host's application only, recorded as approved by the new key; removing that key takes it back (`knockknockie keys remove`, or `sessions end`). It exists so the new owner is not locked out of the
    console host before a phone is paired; it is not an "everything" grant and it does not cover any of your applications.
39. **Push credentials set in the console are stored in clear on the server's disk.** `push.json` (mode 0600, in the state directory) holds the APNs key and the FCM service account, as the options would
    hold them in the environment, so they are as safe as the state directory is (back it up privately, [operations.md](operations.md)). No API ever returns them (only whether they are set and
    the key id or project id), an admin key can replace or remove them, and so **an admin key can redirect your notifications to a provider account of its owner's choosing**; the test notification carries no
    knock data. Credentials from the configuration or environment win and cannot be changed from the console. The proxy-secret is never shown by the console: the setup snippets read it from
    `KK_PROXY_SECRET`, so an admin key cannot read a gate bypass out of the console.
40. **A session remembers the last path it let through, as the site sent it.** `lastPath` (the path only, never a query, never anything under the reserved prefix) is stored in `sessions.json` and shown to `read` keys, the
    console and approving phones. If your site puts **capability tokens in the path** (share links, password-reset or signed-download URLs), those tokens are visible there to everyone who can read sessions. Keep such
    tokens in the query (which is never stored), or treat everyone with a `read` key or an approving phone as able to see them. Likewise, "let in before" (`letInBefore`) means *this address* was let in earlier: addresses
    are shared by networks and VPNs, so it is a hint, not an identity.
41. **A shared app is reachable by anyone who holds any grant.** An app marked `shared` (for a sign-in or SSO host, shared assets) is open to every browser whose session has at least one live grant, for any app, with no knock and
    no grant of its own. It does not open other apps, block rules still apply, and an ambiguous or uncertain path is still covered only by an "everything" grant, but a visitor you let into one small app can reach everything
    shared. Mark an app shared only when being let in anywhere is reason enough for it, and never an app that holds data of its own.
42. **A refusal can be taken back, and that needs no presence check.** An approving device (a signature over `kk-undo-v1`, the request id and its challenge), a `relay` key forwarding such a signature, or a key with `approve` or `admin` lifts
    the block that a refusal put on an address, while it is in force. The signature rules are those of a decision (the same device and approver rules; a relay can only forward what a phone signed), but, because nothing is let in, Face ID or
    a passcode is not asked. What it can do is let a blocked address knock again: it approves nothing, and the knock limits still apply. A stolen `approve` or `admin` key can do it without a signature, as it can already decide.
43. **Console sign-in is by passkey, and the admin key opens the door once.** After the first admin-key sign-in the console shows nothing but *Add a passkey* until one is registered (the server refuses everything else with `403 passkey_required`), and once a passkey exists keys no longer sign in to the console (`403 passkey_only`, without the key being checked). Until then, **whoever holds an admin key (or the first-run link) can register the first passkey and so owns the console**: treat the first sign-in like the setup link. The same holds when `passkeys.json` is lost or damaged (it is set aside and `health` says so): the server falls back to that state rather than to a closed console, so protect the state directory. Passkeys are public keys only (`passkeys.json`, mode 0600): reading the file does not let anyone sign in. User verification is required for every registration and sign-in, a replayed or stale challenge (5 minutes, single use) is refused, a signature counter that goes back is refused, and **adding a passkey needs a passkey check in the last 5 minutes**, so a stolen session cookie alone cannot plant its own passkey (it could still rename or remove other passkeys, except the last, and use the console while the session lives). The attestation statement is not evaluated: any authenticator the owner can use is accepted, including software ones. The relying party is `console_url` (otherwise the host the proxy reports, which a proxy without `proxy_secret` lets a visitor choose: set `console_url`). A passkey made at `localhost` works only there.
44. **The passkey recovery link is a second way in, for whoever can run commands on the machine.** `knockknockie passkeys reset` (admin socket, so shell access to the state directory) prints a link whose token is 256 random bits, kept only as a hash in memory, valid 30 minutes and once, and carried in the URL fragment; with `console_url` set the gate lets exactly that page through without an approval while the link is live, like the setup window (37). **Whoever catches the link within 30 minutes can register their own passkey and own the console**; it is printed to standard output only (the log has `passkey_reset_link_issued`, never the token) and, by default, the existing passkeys stay valid, so use `--remove-all` when a device was lost or stolen. The link is not issued for anyone who cannot open the socket.

## Why the answer is 403, never 401

Clients that keep stored credentials (`git` with a credential helper, browsers with saved passwords, package managers, many HTTP
libraries) treat `401 Unauthorized` as "these credentials are wrong" and delete them, or start an authentication prompt. A
gate in front of such a client would cause the user's stored password for the *application* to be erased the first time the gate
refused a request. `403 Forbidden` says "you may not" without touching credentials. For the same reason the option
`refusal_status` rejects `401` and `407` (proxy authentication). The refusal carries no `WWW-Authenticate` header.

The refusals also carry `Cache-Control: no-store`, `X-Robots-Tag: noindex, nofollow`, `Referrer-Policy: no-referrer`,
`X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`; the pages have a Content-Security-Policy that allows only their own
inline style (by hash) and `data:` images. The landing page also runs one fixed inline script for the Space key, admitted by
its hash. The waiting and refused pages have no script.

## What you trust

### The proxy

The gate believes what the proxy tells it about the request: the method, the host, the URI, the visitor's address. So:

- **A header the proxy does not overwrite is controlled by the visitor.** The gate refuses a request whose header families
  (`X-KK-*`, `X-Forwarded-*`, `X-Original-*`) disagree, and it trusts exactly one header for the address (`client_ip_header`), counted from the
  right. The examples in `deploy/` set or clear every header the gate reads. If you write your own proxy configuration, do the
  same ([proxies/other.md](proxies/other.md)). The country is recorded only if you name a `country_header`, and then only name a
  header a visitor cannot send.
- **The gate listener must not be reachable by visitors.** It listens on the loopback address by default; the container examples put it
  on a network only the proxy shares. Set `proxy_secret`: without the secret header the gate answers `404`, and the server will not start
  with a non-loopback listener and no secret unless you say `allow_open_gate`. The secret is compared in constant time. With the secret
  set, only the proxy can ask the gate questions; without it, anyone who can reach the listener can make your phone ring and probe
  your rules.
- **The proxy sees all your traffic**, as it always did. A compromised proxy compromises the gate's decisions (it can say "allowed"
  itself) and the traffic.
- The proxy secret and the pass header must not reach your applications; the Traefik example has a `kk-strip` middleware for that, the
  Caddy and nginx examples never forward them.

### The server

The server holds, in its state directory (mode 0700, files 0600): the paired devices' **public** keys, the hash of each session
token and of each API key secret, the settings, the history, the **signing secrets of the webhooks in clear** (it must sign with them), and `ticket.key`, which signs
the page tickets. Push credentials uploaded in the console are stored in clear in `push.json` in the same directory.
The proxy secret and any push credentials supplied at startup come from configuration, environment variables or secret files.
The server does not hold the phones' private keys.

A **compromised server** can let anyone in (it is the thing that decides), can read the history and the visitors' addresses, and can
send pushes with your APNs/FCM credentials. It cannot make a *phone* believe an approval it did not make, and it cannot approve in
the name of a device (the decision's signature covers the request id, the host, the address and the code, and the server rebuilds
the signed message from its own record). Rotate the proxy secret, the push credentials and the pass hosts' devices after such an
incident, and pair again.

Recovery depends on the [state file](operations.md#the-state-directory). A damaged `devices.json` drops the sessions
and the phones must be paired again. Damaged `push.json` or, by default, invalid `settings.json` prevents startup.

### The phone

Each paired phone holds a P-256 key per server in secure hardware where the phone has it, not exportable. Letting someone in needs
Face ID, a fingerprint or the device credential in the app, and Refuse needs nothing: it can only deny. Items 14 to 21 above say
what that does and does not give you. A **compromised phone** (malware that drives the app, a coerced owner) can approve. That is the
human in the loop being compromised, which no gate can fix. The app shows the host, the code, the address and the client so that you
can notice that the person in front of the page is not the one who is asking; compare the code in the app with the dots on the
stranger's screen before you press **Let in**.

### Pairing

A pairing token is 128 bits, valid for ten minutes, one use, stored hashed, and attempts to guess are limited per address. Whoever
completes the pairing first gets a device that can approve (unless made with `--no-approve`); item 14 says how to notice that it was not
your phone.

## Cookies

| Cookie | Scope | Flags | Lifetime |
|---|---|---|---|
| session `__Secure-w` | `Domain=cookie_domain`, `Path=/` | `Secure`, `HttpOnly`, `SameSite=Lax` | the length of the approval |
| ticket `__Host-wt` | host only | `Secure`, `HttpOnly`, `SameSite=Strict` | 15 minutes (`ticket_ttl`) |

- Items 1 to 3 above are about the session cookie's reach. It is also part of the requests your applications receive: if an application
  logs cookies, it logs these.
- `__Secure-` and `__Host-` cookies are only accepted by browsers over https (localhost excepted), so a deployment has to be https from the
  browser to the proxy. If TLS ends in front of your proxy, the proxy must trust that hop's `X-Forwarded-Proto`, or the gate
  must be told `public_scheme: https`; otherwise its redirects are `http://` and the cookies are never stored. The server rejects cookie names that
  cannot work (a `__Host-` session cookie, which may not carry a `Domain`; a ticket cookie without `__Host-`).
- The ticket cookie ties a landing page to the press and to the later collection of the approval: one browser collects an approval,
  and a ticket works only for its host.

## CDNs and caches

If a CDN or caching proxy sits in front of your proxy (Cloudflare, Fastly, a cache in the load balancer), two things can go wrong:

1. **A protected response gets cached and served to someone who was never approved** (item 25). The cache answers from its store and the
   request never reaches your proxy and the gate. Do not cache protected hosts at all: bypass the cache for them, or send `Cache-Control:
   private, no-store` from the application and make sure the CDN honours it. This is the main risk of a CDN in front of a gate.
2. **The gate's refusal or page gets cached and served to others**: the same page, or its `Set-Cookie`, delivered to the next
   visitor. The gate sets `Cache-Control: no-store` on every refusal and page, and refuses with a non-cacheable status by default
   (`403`); a CDN rule such as "cache everything" can still override that for the host. Do not configure one for gated hosts.

Also: with a CDN in front, the visitor's address in the request is the CDN's unless you read the CDN's header, and
that header is only trustworthy if your origin accepts connections from the CDN alone (item 6). See the notes in
[proxies/caddy.md](proxies/caddy.md).

## Limits that protect your phone

Per address (per /64 for IPv6): 3 new requests in 10 minutes (`ip_limit`, `ip_window`), one waiting at a time, and an address that was refused cannot
ask again for 30 minutes (`deny_block`). In total: 6 per minute and 40 per hour (`minute_limit`, `hour_limit`). When a limit is reached the visitor sees the landing
page again, and nothing is sent. The tables that count are bounded: when the history is full the oldest eighth is dropped so new
clients are still recorded, and a flood cannot use up the server's memory. Item 11 says what these limits do not prevent.

## Logs and privacy

The server logs one JSON line per event to standard output. It records addresses, hosts, the country and the request code of knocks, and the
names and key ids of devices. It never logs cookies, tickets, session tokens, signatures, pairing tokens, secrets or the URLs of push
providers and webhooks. The history shown in the app (refused attempts, decided requests) is kept for `entries_retention` /
`requests_retention` and bounded by `max_entries` / `max_requests`; it holds addresses and user agents. Visitor-supplied text (user agent,
path) is stripped of control and formatting characters before it is stored or shown. There is no telemetry, and the apps send nothing but
to your servers (and, for push, to Apple or Google through your server's credentials).

Before relying on it, also go through the list of things the project's own tests have not exercised (a container build and `compose up` behind
your proxy, a real push on each phone, the notification actions locked and unlocked, a Release build of each app) in
[operations.md](operations.md#before-going-live).

## Hardening checklist

Each line answers one or more of the risks above (the numbers).

- [ ] The gate listener is not reachable from the internet or from your applications: the default `127.0.0.1`, or a private network only the proxy
      shares (the compose examples use a `gate` and an `apps` network). (7)
- [ ] `proxy_secret` is set (32 or more random characters), sent by the proxy on every question, replaced by the proxy even if a visitor sends
      one, and stripped before the request reaches the application. (7)
- [ ] The proxy overwrites or clears every header the gate reads, and `client_ip_header`/`client_ip_hops` match your chain: send a request with a
      forged `X-Forwarded-For` and look at the `ip` in the `request_created` log line. With a CDN, the origin accepts the CDN only. (6)
- [ ] With nginx, `X-Original-URL` is built from `$host`. The Traefik routers use `kk-secret, kk-gate, kk-strip` in that order. No Docker socket is mounted into
      an internet-facing proxy. (5, 7)
- [ ] After every change to the rules, the default action or `outside_domain`, you tested a host and a path that must still be refused. (5, 26) No wildcard
      or default-server route sends unexpected hosts to an upstream the rules exclude. (5)
- [ ] Every protected application is reachable only through the proxy (no published port, firewall, a separate network from the gate). (7)
- [ ] The cookie domain contains only applications you trust; you choose "only this app" unless you mean "everything", and you know what an app is in your rules
      (by default a whole host); use separate cookie domains for separate audiences. The whole path from the browser is https (consider HSTS on the proxy). (1, 2, 3)
- [ ] Sessions are bound (`session_bind` `network` or `address`, `session_mismatch` `end`) once you checked that the gate sees real visitor addresses, and
      `session_idle` ends the ones nobody uses. (2)
- [ ] No CDN or cache stores protected hosts or the gate's responses. (25)
- [ ] The API host is routed to `api_listen` only through the proxy, `api_listen` is bound so nobody else reaches it, and `api_client_ip_header` is
      set. (13)
- [ ] `knockknockie pair` is run where nobody watches the screen, the QR code is scanned inside Knockie, and you compared the fingerprint it prints with the
      phone's. (14)
- [ ] Phones have a screen lock; you carry a release build of the Android app; `push_title` and `push_body` keep `{host}` and `{code}`; you
      compare the code before you press **Let in**; lock-screen previews are off if you do not want the host shown. (8, 10, 15, 16, 19, 21)
- [ ] Pass clients have their own key, only the hosts they need, https, and a correct clock. (22, 23)
- [ ] You know how to revoke: `knockknockie devices remove`, `knockknockie sessions end --all`, and you treat a failed revocation as not done. After restoring a
      backup you end the sessions and remove the devices that should not exist. (4, 20)
- [ ] The first admin key was made with the one-time setup link (used at once, the log not shared before) or on the command line, and `setup_link: false` is set once you do not want a setup window (a first start of a new state directory).
      (37, 38, 40, 41, 42)
- [ ] State directory backed up and private ([operations.md](operations.md)); the push key and the proxy secret are in a secret store (Docker secrets or
      `*_FILE`), not in the repository. (24)
- [ ] Anything that must never be reachable has its own host or is off the network, not just a `block` path rule, and your proxy forwards paths unchanged. (26)
- [ ] API keys: one per integration, least scope, `relay` instead of `approve` where a phone can sign, none in repositories or logs, the unused ones removed. `api_admin` is
      left off (admin calls go to the console host, behind the gate); a relay or notifier holds `read` and `relay` only. (27, 28, 34)
- [ ] The console is published only behind the gate (or not at all: `admin_listen` empty), on a host of its own, over https; you tried it once in a browser. (29)
- [ ] `console_url` is set (it is the passkeys' relying party), the first admin-key sign-in registered a passkey at once, at least two passkeys on different devices exist, `passkeys.json` is in your encrypted backups, and you know `knockknockie passkeys reset --remove-all` for a lost or stolen device. (43, 44)
- [ ] Webhook receivers are on loopback or behind TLS, and you know that whoever can add a webhook can make the server connect to a URL. (33, 36)
- [ ] You know that "Everything" is wide (apps added later, the console host) and chose it on purpose. (32)
- [ ] Every webhook receiver verifies the signature and the timestamp, deduplicates by `id` and treats the text fields as untrusted. (30)
- [ ] Rules you never want a stolen key to change are in the configuration file (fixed), not only in the console. (31)
- [ ] `knockknockie config check` shows no warnings you do not understand.
