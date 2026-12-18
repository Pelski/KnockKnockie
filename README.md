<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo.svg" width="112" height="112" alt="KnockKnockie logo">
  </picture>
  <h1>KnockKnockie</h1>
  <p><strong>A doorbell for everything you self-host: strangers knock, your phone decides who gets in.</strong></p>
  <p>
    <a href="https://github.com/Pelski/KnockKnockie/releases"><img src="https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fapi.github.com%2Frepos%2FPelski%2FKnockKnockie%2Freleases%2Flatest&amp;query=%24.tag_name&amp;label=release&amp;color=blue" alt="Latest release"></a>
    <a href="https://github.com/Pelski/KnockKnockie/pkgs/container/knockknockie"><img src="https://img.shields.io/badge/docker-ghcr.io%2Fpelski%2Fknockknockie-2496ED?logo=docker&amp;logoColor=white" alt="Docker image"></a>
    <a href="https://github.com/Pelski/KnockKnockie/actions/workflows/ci.yml"><img src="https://github.com/Pelski/KnockKnockie/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
    <a href="LICENSE.md"><img src="https://img.shields.io/badge/license-PolyForm%20Noncommercial-orange" alt="PolyForm Noncommercial License 1.0.0"></a>
    <a href="docs/"><img src="https://img.shields.io/badge/docs-guides-555" alt="Documentation"></a>
    <a href="https://github.com/Pelski/KnockKnockie/stargazers"><img src="https://img.shields.io/github/stars/Pelski/KnockKnockie?style=flat" alt="GitHub stars"></a>
  </p>
  <p>
    <a href="https://ko-fi.com/pelski"><img src="https://ko-fi.com/img/githubbutton_sm.svg" alt="Support me on Ko-fi"></a>
  </p>
</div>

> [!WARNING]
> **Early access. KnockKnockie is not an authorization system.** It is a first stop in front of services on your
> infrastructure. An approval lets a browser reach a service. It does not identify the visitor or decide what they
> can do inside that service.
>
> KnockKnockie is **not fully secure** and needs further work and testing. Never rely on it as your only protection.
> Keep authentication and authorization enabled in every application, restrict direct access to your backends,
> and review the [security model](docs/security.md) before deploying.

KnockKnockie sits next to your reverse proxy and gives every site behind it a quiet front door. A stranger who opens one
of your sites sees a dark page with a logo and one line. Nothing on the page says what it is. If they press Space, your
phone rings: you see who is knocking and let their browser in for a time you choose, or you refuse. Everyone else, and
every automated client without a pass, gets a plain `403`.

If the problem is "everything I self-host is one leaked password or one unpatched login page away from the internet",
KnockKnockie is the answer that costs one tap: nothing reaches your apps until you say yes.

## Screenshots

All screenshots use made-up data: `example.com` hosts and documentation address ranges.

| What a stranger sees | Knockie: someone is knocking | Knockie: History |
|---|---|---|
| <img src="docs/assets/screenshots/gate-landing.png" alt="The gate page: a logo and the line Press space to wait" width="420"> | <img src="docs/assets/screenshots/ios-access.png" alt="Knockie on iPhone: a knock with code 47, the browser and address, Refuse and Let In" width="220"> | <img src="docs/assets/screenshots/ios-history.png" alt="Knockie on iPhone: the History tab with filters and search" width="220"> |

<img src="docs/assets/screenshots/console-overview.png" alt="The web console overview: two knocks waiting, a browser let in, recent activity">

More in [docs/console.md](docs/console.md#what-it-looks-like) and [docs/apps.md](docs/apps.md#what-it-looks-like).

## Why it exists

A home lab grows: a dashboard here, a photo library there, a router page, a wiki. Each one has its own login, its own
update cycle and its own history of vulnerabilities, and each one is a public URL the moment you want to use it away
from home. A VPN fixes that, until a friend needs a link or your phone is on someone else's network.

KnockKnockie puts one small, boring door in front of all of them. The apps keep their logins; strangers just never
reach them, and you decide, from your pocket, who does.

## What makes it nice

- **Your sites disappear for strangers.** The page says nothing about what is behind it; scanners and bots get `403`.
- **Approve with one tap.** Native iPhone and Android apps with push notifications. **Let in** uses your usual choice
  (one hour, this app), and the options row picks anything from 15 minutes to 30 days, for one app or everything.
- **Compare the code, then decide.** The visitor's screen and your phone show the same two digits and dot pattern.
- **Every decision is signed** by a key that never leaves the phone; the server only stores the public key.
- **Your home just works.** Rules let your own networks straight through and keep public pages public.
- **A console only you can open.** The web console signs in with passkeys.
- **Small and private.** One static Go binary, standard library only, no database, no account, no telemetry.

## Features

- **A gate in front of anything behind a reverse proxy** (Caddy, Traefik, nginx, or any proxy that can ask a service whether a request may pass).
- **Rules and apps**: allow, challenge or block by host **and path**, optionally only for some client networks; split a host into named apps that are
  approved separately ([docs/rules.md](docs/rules.md)).
- **Approve from a phone** (iPhone and Android apps, hardware-backed keys where available, push through APNs and FCM), **from a web console**
  ([docs/console.md](docs/console.md)), or **from your own software**: an integration API with scoped keys and signed webhooks
  ([docs/api.md](docs/api.md), [docs/webhooks.md](docs/webhooks.md), [docs/integrations.md](docs/integrations.md)).
- **Passes** for your own programs to get through without a browser ([docs/own-clients.md](docs/own-clients.md)).
- **Settings that change while it runs** (rules, limits, texts, the look of the pages), and a plain configuration file and environment for the rest.
- One static Go binary, standard library only; no database; no account, no telemetry.

## How it works

```
                          forward auth: "may this request pass?"
  visitor ──▶ reverse proxy ───────────────────────────────▶ knockknockie  (gate listener :8080, private)
  (browser)   Caddy / Traefik / nginx ◀── 200: pass the request on         │
                   │                      403: the page, or a text refusal │ push (APNs / FCM), webhooks
                   ▼                                                        ▼
              your app                                          Knockie (iPhone, Android), your software
                                                                            │ signed requests, API keys
  phone ──▶ https://knock.example.com ──▶ reverse proxy ──▶ knockknockie (API listener :8081)
  you ────▶ https://console.example.com ─▶ reverse proxy, behind the gate ─▶ knockknockie (console :8082)
```

1. Every request to a protected host is first sent to the gate (`GET /verify`). The rules decide: `allow` lets it through, `block` refuses it,
   `challenge` (the default) lets it through only with a valid signed pass or a session cookie that covers the app; anything else is refused
   with `403`.
2. A browser navigation gets the landing page. Pressing Space (or the line) creates a request with a two-digit code,
   shown to the visitor as dots, and notifies your phone.
3. In Knockie you see the host, the code, the address and the browser, check that the code matches the dots on the
   visitor's screen, then tap **Let in** and authenticate with Face ID, fingerprint or device credential.
   The initial choice is **one hour for this app**. Tap the duration and scope to change them.
4. The waiting page refreshes every two seconds. When approved, the browser collects a session cookie and is sent to
   the page it asked for.

Each paired phone signs its API requests. The server stores the phone's public key, not its private key.
Hardware protection depends on the device and is not verified by the server.

## Quick start (docker compose and Caddy)

You need a Linux machine with Docker and Docker Compose v2, a domain you control, and ports 80 and 443 reachable from the
internet. This example gates `app.example.com` and publishes the app API on `knock.example.com`; use your own domain
throughout. The steps below are the same ones `deploy/caddy/` is built for.

1. **DNS.** Point `app.example.com`, `knock.example.com` and `console.example.com` at the machine. Caddy fetches the certificates itself.

2. **Get the files and write the settings.**

   ```sh
   git clone https://github.com/Pelski/knockknockie.git
   cd knockknockie/deploy/caddy
   umask 077
   cat > .env <<EOF
   KK_COOKIE_DOMAIN=example.com
   KK_PUBLIC_URL=https://knock.example.com
   KK_PROXY_SECRET=$(openssl rand -hex 32)
   EOF
   ```

   `KK_COOKIE_DOMAIN` is the domain every protected host belongs to. `KK_PROXY_SECRET` is shared between Caddy and the
   gate (at least 32 characters). If the registry image is unavailable, [build it locally](docs/install.md#the-container-image).

3. **Point the example at your app.** In `compose.yaml` replace the `whoami` service by your own and in `Caddyfile`
   change the `reverse_proxy whoami:80` line of the `app.{$KK_COOKIE_DOMAIN}` block to it. Keep the line that removes
   `X-KK-Pass`, and keep your application on the `apps` network only (the gate is on the `gate` network, which your application
   cannot reach). To try the gate first, leave `whoami` as it is.

4. **Start it.**

   ```sh
   docker compose up -d
   docker compose exec knockknockie /knockknockie config check
   docker compose logs knockknockie
   ```

   On the very first start the output holds a **one-time setup link** (`https://console.example.com/setup#…`, valid 30 minutes, works once, never offered again). **Keep the logs private: whoever uses the link first becomes the administrator.** Open it: the console makes the first **admin key**, shows it once
   (keep it), asks you to **register a passkey** (the console signs in with it from then on) and starts a guided setup that checks your proxy, pairs the phone, sets up notifications and lets your own network in. (Prefer the command line? `docker compose exec knockknockie /knockknockie keys create --name console --scope admin`.)
   `config check` reports `ok` and a warning that no push provider is configured; that is fine for now. (The gate listens on all
   interfaces inside its private network, so the server insists on the proxy secret you set in step 2.)

5. **Try it from a browser.** Open `https://app.example.com`. You should see the dark page with the logo and the line
   "Press space to wait". Pressing Space shows the waiting page; nobody can approve yet.

6. **Get the app and pair the phone.** Knockie is not in any app store: build it under your own id by following
   [docs/apps.md](docs/apps.md) (Xcode and an Apple developer team for the iPhone; Gradle for Android). Then:

   ```sh
   docker compose exec knockknockie /knockknockie pair
   ```

   `pair` prints a QR code, a `knockie://pair?...` link and a typed code, then waits for the phone. Scan the code **inside the app**
   (or paste the link, or type the server address and the code); do not send the link through a chat. The phone must be able to
   reach `https://knock.example.com`. When the phone has paired, `pair` prints the key fingerprint of the new device: compare it with
   the fingerprint on the phone's device screen. If they differ, somebody else used the link: `knockknockie devices remove <id>`.

7. **Knock.** Press Space on `https://app.example.com` in a private window. Your phone shows the app, the host and the code; let
   the browser in. The page opens the site.

8. **Shape it.** In the console (`https://console.example.com`; first setup grants an hour of passage through the gate, separate from the console login) use *Rules* to let your home network in,
   make a path public or block one ([docs/rules.md](docs/rules.md)), and *Appearance* to make the page yours.

Push notifications are optional and need an Apple key (iPhone) or a Firebase service account (Android), which you can give the server in the console's setup guide, with a test notification; see
[docs/apps.md](docs/apps.md). Without them the app shows knocks while it is open.

## Documentation

| | |
|---|---|
| [docs/install.md](docs/install.md) | Docker compose, a plain binary with systemd, building the image, first run |
| [docs/proxies/caddy.md](docs/proxies/caddy.md), [traefik](docs/proxies/traefik.md), [nginx](docs/proxies/nginx.md) | The proxy side (gate, API host, console host), with tested examples |
| [docs/proxies/other.md](docs/proxies/other.md) | The contract for any other proxy |
| [docs/configuration.md](docs/configuration.md) | Every option, its environment variable and default; bootstrap versus settings |
| [docs/rules.md](docs/rules.md) | Rules and apps: patterns with paths, allow / challenge / block, examples, the tester |
| [docs/console.md](docs/console.md) | The web console: turning it on, publishing it safely, every screen |
| [docs/sign-in.md](docs/sign-in.md), [docs/recipes.md](docs/recipes.md) | A single sign-on page behind the gate; things that cannot knock (apps, feeds, git) and sites behind a CDN |
| [docs/api.md](docs/api.md) | The integration API: keys and scopes, every endpoint |
| [docs/webhooks.md](docs/webhooks.md) | Events, payloads, signature verification, retries |
| [docs/integrations.md](docs/integrations.md) | Building your own approval client or notifier |
| [docs/customization.md](docs/customization.md) | Logo, colours, fonts, texts, language |
| [docs/apps.md](docs/apps.md) | Building and signing Knockie, APNs, FCM, pairing, using the app |
| [docs/own-clients.md](docs/own-clients.md) | The pass header for your own API clients, with code |
| [docs/security.md](docs/security.md) | Threat model, what is and is not protected, hardening checklist, why `403` |
| [docs/operations.md](docs/operations.md) | State, backup, upgrade, logs, troubleshooting |
| [docs/releasing.md](docs/releasing.md) | Calendar versions, release artifacts and container publishing |

Also: [SECURITY.md](SECURITY.md) (reporting a vulnerability), [CONTRIBUTING.md](CONTRIBUTING.md),
[CHANGELOG.md](CHANGELOG.md), and the app READMEs [ios/README.md](ios/README.md) and
[android/README.md](android/README.md).

## What it does not do

An approval normally covers one app. Any live grant also opens [shared apps](docs/sign-in.md#the-fix-the-sign-in-host-is-a-shared-app).
Choosing *Everything* covers all gated apps under the cookie domain. A `block` rule still wins.
The session is a bearer cookie, not tied to an address. Every host under the cookie domain receives it, so only include
hosts you trust. See [session risks](docs/security.md#sessions).

## Repository layout

```
server/    Go module `knockknockie` (standard library only): the gate, the app API, push, the admin CLI
ios/       Knockie for iPhone (SwiftUI, XcodeGen project, no third-party dependencies)
android/   Knockie for Android (Kotlin, Jetpack Compose, Gradle)
deploy/    ready examples: docker compose with Caddy, Traefik or nginx; a systemd unit; an example configuration
docs/      the guides above
```

## Privacy & licence

KnockKnockie talks to nobody on its own. The server contacts Apple (APNs) and Google (FCM) only to deliver push
notifications you configured, and your webhook endpoints if you add any. The apps talk only to your server. No
account, no analytics, no telemetry.


KnockKnockie and Knockie are **source-available, not open source**. They are licensed under the
[PolyForm Noncommercial License 1.0.0](LICENSE.md): free at home, for hobby and personal projects, for study and research, and for
charities, schools and other noncommercial organisations. **Commercial use needs a paid licence**: see [COMMERCIAL.md](COMMERCIAL.md)
(contact: [pelski@togi.media](mailto:pelski@togi.media)). Contributions are accepted under the terms in [CONTRIBUTING.md](CONTRIBUTING.md).

## Development note

AI-assisted coding tools have been used to support development tasks such as code exploration, prototyping, and review.
Project direction, architectural decisions, validation, and responsibility for the final code remain with the maintainer.

<div align="center">
  <img src="docs/assets/ai-generated.svg" width="160" alt="AI-generated content">
</div>
