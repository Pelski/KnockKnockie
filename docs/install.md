# Installing the server

KnockKnockie is one binary that opens four things:

| What | Default | Who talks to it |
|---|---|---|
| The **gate** listener (`listen`) | `127.0.0.1:8080` (the container image: `:8080`) | Your reverse proxy only: `/verify`, `/verify/status`, `/page`, `/healthz`. Never publish it. |
| The **app API** listener (`api_listen`) | `127.0.0.1:8081` (the container image: `:8081`) | Knockie, through your proxy on a host of its own, for example `https://knock.example.com`. |
| The **admin (console)** listener (`admin_listen`) | `127.0.0.1:8082` (the container image: `:8082`) | You, in a browser, through your proxy and behind the gate: the web console ([console.md](console.md)). |
| The **admin socket** | `<state_dir>/admin.sock` (mode 0600) | The `knockknockie` command line on the same machine. |

All three listeners default to the loopback address, so a proxy on the same machine can reach them and nothing else can. If you bind
`listen` to anything reachable from outside this machine (the container image does, so that the proxy container can connect),
the server **refuses to start without `proxy_secret`**, unless you set `allow_open_gate` to `true` to say that the network
itself is trusted. So a working install is: the server, a reverse proxy that asks the gate about every request to the protected hosts, and a
second proxy route that publishes the API. This page covers the server; the proxy side is in
[proxies/caddy.md](proxies/caddy.md), [proxies/traefik.md](proxies/traefik.md), [proxies/nginx.md](proxies/nginx.md) and
[proxies/other.md](proxies/other.md).

## Names, ports and DNS

Plan three things before you start:

- **The cookie domain**, for example `example.com`. Every protected host must be this domain or a subdomain of it, because
  one session cookie, scoped to the domain, covers all of them. Hosts outside it are refused (or let through ungated, see
  `outside_domain` in [configuration.md](configuration.md)).
- **The API host**, for example `knock.example.com`. It is published by the proxy, must be reachable from your phone over
  https, and is the `public_url` of the server. It is not behind the gate: it has its own signatures.
- **The protected hosts**, for example `app.example.com`. Which hosts and paths are gated, and how, is set by **rules** ([rules.md](rules.md)): by default every host
  in the cookie domain is gated and everything is `challenge`d.
- **The console host**, for example `console.example.com` (optional): the web interface, published behind the gate like a protected site.

Point DNS for the API host and every protected host at the proxy. Certificates are the proxy's business.

## Option 1: docker compose

`deploy/` has a complete example for each proxy. Each directory is a self-contained compose project:

| Directory | Proxy | Certificates |
|---|---|---|
| `deploy/caddy/` | Caddy 2, `forward_auth` | automatic (Let's Encrypt) |
| `deploy/traefik/` | Traefik 3, `ForwardAuth` middleware | automatic (the `le` resolver in `traefik.yml`; set your e-mail there) |
| `deploy/nginx/` | nginx, `auth_request` | yours: put `fullchain.pem` and `privkey.pem` in `deploy/nginx/certs/` |

All of them read the same settings from a `.env` file next to `compose.yaml`; `deploy/env.example` lists them.

### Caddy, step by step

```sh
git clone https://github.com/Pelski/knockknockie.git
cd knockknockie/deploy/caddy
umask 077
cat > .env <<EOF
KK_COOKIE_DOMAIN=example.com
KK_PUBLIC_URL=https://knock.example.com
KK_PROXY_SECRET=$(openssl rand -hex 32)
EOF
docker compose up -d
docker compose exec knockknockie /knockknockie config check
docker compose logs knockknockie            # look for the one-time setup link (below)
```

**First run, in the browser.** On a **truly first start** (none of `keys.json`, `devices.json`, `sessions.json` and `settings.json` exists in the state directory yet) the server prints once a **one-time setup link** as a plain line on **standard error** (`docker compose logs knockknockie` shows it). The structured log only says `setup_link_issued`, never the token:

```
knockknockie: no admin key yet. To set the server up in your browser, open this link within 30 minutes (it works once):

  https://console.example.com/setup#m-zduciJe67mw_9phM44JKN2bUynjIXQTei1AwQXviI
  or, on this machine:  http://127.0.0.1:18782/setup#m-zduciJe67mw_9phM44JKN2bUynjIXQTei1AwQXviI

Or make the key on the command line: knockknockie keys create --name console --scope admin
```

Open the first link. The compose files set `console_url` to `https://console.<your domain>` (the address the link is built from; it must be inside `cookie_domain` and a host of its own, not the API host, see [configuration.md](configuration.md)), and Caddy has
already published that host. The setup page makes the first **admin key**, **shows it once** (keep it, in a password manager: it signs you in later and works for the [API](api.md)) and
signs you in. A guided **Setup** (the console's `/guide`) then checks, step by step, that your proxy asks the gate, pairs your phone, sets up notifications and lets you add your own network ([console.md](console.md#the-setup-guide)).
The link is valid for 30 minutes, works once, and stops working the moment any admin key exists. **It is offered only on that very first start**: if it expired or you missed it, restart does not make a new one; use the
command line below (a later start prints only the hint `knockknockie keys create …`). `setup_link: false` turns the link off altogether, and the gate then never opens the setup page. It is only a link: whoever sees the
standard error of the first start can use it within that window, so do not paste logs into a public place before you have used it ([security.md](security.md)).

If startup failed after creating `settings.json`, or creating the first key failed during setup, the link may be unavailable
even if you never received a key. Fix the startup or storage error, then use the CLI. Do not delete the state directory.

**First run, on the command line** (the alternative, and what you use when there is no console host yet):

```sh
docker compose exec knockknockie /knockknockie keys create --name console --scope admin   # the key, shown once
docker compose exec knockknockie /knockknockie pair                                       # a pairing link, then waits for the phone
```

`pair` prints the link and then waits until the phone has paired; keep it running (see [Pairing the first phone](#pairing-the-first-phone)). With a key you can start signing in at `https://console.<your domain>`
(the gate asks you to knock first: let yourself in from the phone) and change rules, apps, limits and the look of the pages while the server runs; see [console.md](console.md). If your sites send people on to a sign-in page, read [sign-in.md](sign-in.md); for what cannot knock (apps, feeds, git) and for a CDN, [recipes.md](recipes.md).

What is in `.env`:

| Variable | Meaning |
|---|---|
| `KK_COOKIE_DOMAIN` | the cookie domain; the Caddyfile serves `app.<domain>` (protected) and `knock.<domain>` (API) |
| `KK_PUBLIC_URL` | the public https URL of the API; goes into pairing links |
| `KK_PROXY_SECRET` | shared secret between proxy and gate, at least 32 characters. Whoever has it can ask the gate questions. |
| `KK_IMAGE` | optional: the image to run (default `ghcr.io/pelski/knockknockie:latest`) |
| `KK_APNS_*`, `KK_FCM_SERVICE_ACCOUNT` | optional push credentials, see [apps.md](apps.md) |

The compose file maps these onto `KNOCKKNOCKIE_*` environment variables. Any other option from
[configuration.md](configuration.md) can be added to the `environment:` block of the `knockknockie` service in the same way.

What the example does and why:

- The `knockknockie` service publishes **no ports**. It serves the gate (8080), the app API (8081) and the console (8082) on its own network, `gate`, which only the proxy shares; the protected
  application is on a second network, `apps`, which the proxy also shares. So a compromised application cannot reach the gate
  or the API. The container image listens on all interfaces (`:8080`, `:8081`) so that the proxy can connect, which is why the
  compose files set the shared secret (the server refuses to start without it, see above). The secret is also what keeps the
  gate closed if you later publish a port by mistake.
- The containers run with a read-only root file system (the gate), no capabilities (the proxies keep only what they need, such
  as binding port 443) and `no-new-privileges`. The proxy images and `whoami` are pinned by tag and digest; update them on
  purpose.
- State lives in the named volume `kk-data`, mounted at `/data` (the image sets `state_dir` to `/data`). See
  [operations.md](operations.md) for backups.
- `docker compose exec knockknockie /knockknockie <command>` runs the administration commands inside the container. The
  image contains only the binary (no shell). The commands reach the server through the socket in `/data`.
- Caddy waits until the container's health check (`knockknockie health`) passes.
- `whoami` is a stand-in for your application. Replace the service, and the `reverse_proxy whoami:80` line in the
  `Caddyfile`, with your own, and keep the application off the public network: it must be reachable only through the proxy,
  otherwise the gate can be bypassed.

To protect another site, add a block to the `Caddyfile` that imports the `gate` snippet; see [proxies/caddy.md](proxies/caddy.md). Everything under the cookie domain is gated
by default. To let something through (your home network, a health check, a public path) or to block a path, use **rules**, in the console or `knockknockie settings`
([rules.md](rules.md)); there is no `include` or `exclude` option any more.

### The container image

The compose files use `ghcr.io/pelski/knockknockie:latest`. For deliberate upgrades, pin a published tag such as
`KK_IMAGE=ghcr.io/pelski/knockknockie:2026.12.0` in `.env`. To build locally instead, run from the repository root:

```sh
docker build -t knockknockie --build-arg VERSION=local server
echo 'KK_IMAGE=knockknockie' >> deploy/caddy/.env
```

The build runs `go vet` and `go test` inside the build, so it fails if the tests fail. The result is a static binary on
an empty image plus the CA certificates (push providers need them), running as user `65532`, listening on 8080 (gate), 8081 (API) and 8082 (console)
with `/data` as the state volume. At start the server makes its state directory private (mode 0700, logged as `state_dir_tightened`); it refuses to start if
the directory is not owned by its user, or is open to others and already holds state files (see [operations.md](operations.md)). The
image sets `KNOCKKNOCKIE_LISTEN=:8080`, `KNOCKKNOCKIE_API_LISTEN=:8081` and `KNOCKKNOCKIE_ADMIN_LISTEN=:8082`
in its **environment, which wins over a config file**. To bind elsewhere set those variables. Do not publish these ports directly.

If you mount a host directory instead of the named volume, it must be writable by user `65532`:

```sh
mkdir -p /srv/knockknockie && chown 65532:65532 /srv/knockknockie
```

and use `- /srv/knockknockie:/data` in the compose file.

### Traefik and nginx

Same steps in `deploy/traefik/` or `deploy/nginx/`. Traefik needs your e-mail in `traefik.yml` for Let's Encrypt (its routers
and middlewares are in `dynamic/knockknockie.yml`; the Docker socket is not mounted); nginx needs certificates in
`deploy/nginx/certs/` and `mkdir certs` first. Details and caveats are in
[proxies/traefik.md](proxies/traefik.md) and [proxies/nginx.md](proxies/nginx.md).

## Option 2: a binary and systemd

Build it (Go 1.22 or newer; for macOS targets use Go 1.23 or newer) or take a binary from a release:

```sh
cd server
make build                       # produces server/bin/knockknockie
# or, for another platform:
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=local" -o knockknockie .
```

Release archives contain a statically linked binary for linux and darwin on amd64 and arm64, with `SHA256SUMS`. Windows is
not supported (the server uses `flock` and `umask`).

Install it (the same steps are in the header of `deploy/systemd/knockknockie.service`):

```sh
sudo install -m 0755 server/bin/knockknockie /usr/local/bin/knockknockie
sudo systemd-sysusers deploy/systemd/sysusers.conf            # creates the knockknockie user
sudo install -d /etc/knockknockie
sudo install -m 0644 deploy/systemd/config.json /etc/knockknockie/config.json    # then edit it
openssl rand -hex 32 | sudo tee /etc/knockknockie/proxy_secret >/dev/null     # the proxy needs the same value
sudo chgrp knockknockie /etc/knockknockie/proxy_secret && sudo chmod 0640 /etc/knockknockie/proxy_secret
sudo install -m 0644 deploy/systemd/knockknockie.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now knockknockie
```

`deploy/systemd/config.json` is the example for this setup: edit `cookie_domain`, `public_url` and `server_name`. It reads the
secret from `/etc/knockknockie/proxy_secret` (`proxy_secret_file`), and binds the three listeners (gate, API, console) to `127.0.0.1`, because the proxy is
expected on the same machine. (More secrets, such as push keys, can go into `/etc/knockknockie/env` as `KNOCKKNOCKIE_*=...` lines;
the unit reads that file if it exists.) The unit sets `StateDirectory=knockknockie`, so state is in `/var/lib/knockknockie` (the
default `state_dir`), owned by the service user with mode 0700, and it applies systemd sandboxing: no new privileges, a read-only
file system outside the state directory, no extra capabilities. `deploy/config.example.json` is a longer reference with more
options (its secret path is the container's `/run/secrets/...`).

The proxy talks to `127.0.0.1:8080` (gate), `127.0.0.1:8081` (API) and `127.0.0.1:8082` (console). If the proxy runs on another machine, bind `listen` to a
private address of this one; the server then insists on `proxy_secret` (or `allow_open_gate`, see above), and the proxy on the
other machine must send it. Because the API sits behind a proxy, `api_client_ip_header` is set to `X-Forwarded-For`, which is
only right if that proxy replaces the header with the address it saw.

Run the administration commands as the service user, with the same configuration:

```sh
sudo -u knockknockie env KNOCKKNOCKIE_CONFIG=/etc/knockknockie/config.json knockknockie config check
sudo -u knockknockie env KNOCKKNOCKIE_CONFIG=/etc/knockknockie/config.json knockknockie pair
```

(The commands read the socket path from the configuration; they must see the same `state_dir` as the service. They do not
need the secret.)

## First run

```sh
knockknockie config check     # every problem, not just the first; exit status 1 if the server would not start
knockknockie health           # exit 0 when the running server is healthy
knockknockie version
```

`config check` prints errors that stop the server and warnings. The ones worth acting on:

| Message (shortened) | What to do |
|---|---|
| `cookie_domain is required` | set it |
| `proxy_secret is not set and listen ... is reachable beyond this machine` (an error) | set `proxy_secret` and send it from the proxy; or bind `listen` to `127.0.0.1`; or, on a network you trust completely, set `allow_open_gate` |
| `proxy_secret is not set` (a warning, loopback listener) | set it anyway: any local process can then use the gate |
| `environment variable KNOCKKNOCKIE_... is not an option` (a warning) | a typo; the variable is ignored |
| `public_url is not set` | set it, or give `--url` to `pair` |
| `no push provider is configured` | fine for a first try; see [apps.md](apps.md) |
| `refusal_status ... 401` | never use 401, see [security.md](security.md) |
| `the admin socket path is longer than a Unix socket allows` | set `socket` to a shorter path |

You can talk to the gate by hand to see what the proxy will see. With the gate on `127.0.0.1:8080` (binary install) and the
secret in `$KK_PROXY_SECRET`:

```sh
# 403 with the text "Forbidden" (text/plain): a request that is not a page navigation gets a plain refusal
curl -si http://127.0.0.1:8080/verify -H "X-KK-Proxy-Secret: $KK_PROXY_SECRET" \
  -H 'X-KK-Host: app.example.com' -H 'X-KK-Uri: /' -H 'X-Forwarded-For: 203.0.113.7'

# 403 with the landing page: the same request, as a browser navigation
curl -si http://127.0.0.1:8080/verify -H "X-KK-Proxy-Secret: $KK_PROXY_SECRET" \
  -H 'X-KK-Host: app.example.com' -H 'X-KK-Uri: /' -H 'X-Forwarded-For: 203.0.113.7' -H 'Accept: text/html'

# 404 without the secret
curl -si http://127.0.0.1:8080/verify -H 'X-KK-Host: app.example.com'
```

## The first admin key and the console

Either open the one-time **setup link** the server prints on standard error at its very first start (`journalctl -u knockknockie | grep -A4 "no admin key"`, or the terminal of the foreground process;
set `console_url` first so that the link carries your console address) and follow the guide in the browser, or make the key yourself:

```sh
knockknockie keys create --name console --scope admin       # shown once: keep it
knockknockie rules test --url https://app.example.com/ --ip 203.0.113.9     # what the gate would do: challenge (the default)
```

A key from either path starts the first sign-in to the web console ([console.md](console.md): the console then asks you to register a **passkey**, and signs in with it from then on) and works as a bearer token for the [API](api.md). The console listener (`admin_listen`) is on
`127.0.0.1:8082`; publish it as `console.<domain>` behind the gate as in the proxy examples before using it from a browser. Without any
console the command line does the same jobs (`rules`, `settings`, `keys`, `webhooks`, `devices`, `sessions`).

## Pairing the first phone

```sh
knockknockie pair                                   # a phone that can approve
knockknockie pair --name "My phone"                 # with a name for `knockknockie devices`
knockknockie pair --no-approve                      # a phone that only watches
knockknockie pair --no-wait                         # print the link and return, do not wait
```

The command prints the one-use link (valid for 10 minutes), a QR code when run in a terminal (`--qr` forces it, `--no-qr`
suppresses it) and the typed code. Then it **waits** until a phone has paired and prints who enrolled: the name, the platform and the
key **fingerprint** (`974864f0 ba07c97d`). Compare that fingerprint with the one the app shows on its device screen; if they
differ, someone else used the link: remove the device (`knockknockie devices remove <id>`). `pair` exits with status 1 when the link
expires unused and 130 when you stop it with Ctrl-C (the link stays valid until it expires). Install and build the app first:
[apps.md](apps.md). Pairing and the typed code are explained there as well.

## Where things go next

- Make the proxy ask the gate: [proxies/caddy.md](proxies/caddy.md), [proxies/traefik.md](proxies/traefik.md),
  [proxies/nginx.md](proxies/nginx.md), [proxies/other.md](proxies/other.md).
- Change what the page looks like: [customization.md](customization.md).
- Before you rely on it: [security.md](security.md).
- Back up, upgrade, debug: [operations.md](operations.md).
