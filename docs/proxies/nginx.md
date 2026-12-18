# nginx

nginx's `auth_request` module asks the gate about every request, but it has two limits that shape the setup:

1. It understands only three answers from the auth endpoint: 2xx (let through), 401 and 403 (refuse). Anything else,
   including the gate's `303` redirects, becomes a `500` for the visitor.
2. It cannot hand the auth response to the visitor. The page, cookies and redirects must come from somewhere else.

So the gate offers two entry points for nginx:

- `GET /verify/status` (a path of its own, not a query parameter: a visitor cannot switch the mode of `/verify`): only ever answers `200` (let through) or `403` (refuse), **whatever `refusal_status` is** (even its early refusals: a bad host, a host outside the domain, conflicting headers). So `error_page 403 = @kk_page` is the right line for any `refusal_status`; the page that follows from `/page` carries the configured status. In this mode it has no side effects: it
  creates, consumes and counts nothing.
- `/page` (any method): renders the landing and waiting pages, handles the press, sets cookies and sends the redirects.
  nginx routes refusals (`error_page 403`) and the reserved path prefix (default `/_w/`) to it.

Tested with nginx 1.31 (the end-to-end walk runs against a real nginx; the template renders and passes `nginx -t`).
Your nginx needs the `auth_request` module (`nginx -V 2>&1 | grep -o http_auth_request_module`); the official packages and
images have it. `http2 on;` in the example needs nginx 1.25.1 or newer; on older versions write `listen 443 ssl http2;`.
The compose project in `deploy/nginx/` is the complete example.

## The server block of a protected site

From `deploy/nginx/templates/gate.conf.template` (the compose project fills in `${KK_PROXY_SECRET}` and
`${KK_COOKIE_DOMAIN}`; written out without the template it is the same):

```nginx
# The shared secret, as a variable the snippet can use.
map "" $kk_secret {
	default "your-secret-of-at-least-32-characters";
}

server {
	listen 443 ssl;
	http2 on;
	server_name app.example.com;
	ssl_certificate     /etc/nginx/certs/fullchain.pem;
	ssl_certificate_key /etc/nginx/certs/privkey.pem;

	# 1. Every request is first checked by the gate. /verify/status makes the gate answer only 200 or 403.
	location = /_kk_verify {
		internal;
		proxy_pass http://knockknockie:8080/verify/status;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		include /etc/nginx/snippets/gate-headers.conf;
	}

	# 2. A refusal is shown by the gate's /page handler: the page, the redirects and the cookies come from it.
	location @kk_page {
		rewrite ^ /page break;
		proxy_pass http://knockknockie:8080;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		include /etc/nginx/snippets/gate-headers.conf;
	}

	# 3. The reserved prefix (the press of the landing page) goes to the same handler.
	#    Keep it equal to the gate's reserved_prefix (default /_w/).
	location /_w/ {
		rewrite ^ /page break;
		proxy_pass http://knockknockie:8080;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		include /etc/nginx/snippets/gate-headers.conf;
	}

	# 4. The protected application.
	location / {
		auth_request /_kk_verify;
		error_page 403 = @kk_page;
		proxy_pass http://whoami:80;
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-KK-Pass ""; # the signed pass is for the gate, not for the application
	}
}
```

and `snippets/gate-headers.conf`, the headers that describe the request to the gate:

```nginx
proxy_set_header X-KK-Proxy-Secret $kk_secret;
proxy_set_header X-Original-Method $request_method;
# $host, not $http_host: nginx routes on the host of the request line (a request may say one host there and another in
# the Host header), and the gate must be told the one nginx routed on. Add :$server_port for a non-standard port.
proxy_set_header X-Original-URL "$scheme://$host$request_uri";
proxy_set_header X-Forwarded-For $remote_addr;
proxy_set_header X-Forwarded-Proto $scheme;

# Headers of the other proxy families and the explicit ones: cleared, a visitor must not be able to set them.
proxy_set_header X-KK-Method "";
proxy_set_header X-KK-Host "";
proxy_set_header X-KK-Uri "";
proxy_set_header X-KK-Ip "";
proxy_set_header X-KK-Country "";
proxy_set_header X-Forwarded-Method "";
proxy_set_header X-Forwarded-Host "";
proxy_set_header X-Forwarded-Uri "";
```

Why:

- **Use `$host`, never `$http_host`, in `X-Original-URL`.** nginx chooses the server block (and so the application) from the host
  in the request line when it is an absolute URI, and from the `Host` header otherwise; `$host` is the one it routed on, while
  `$http_host` is whatever the `Host` header says. If the gate were told `$http_host`, a request could present a host that is not
  gated in the `Host` header and a gated one in the request line (or the other way round) and be let through to the application.
  The project's end-to-end walk (`TestHostConfusion`) sends such a request behind nginx, Caddy and Traefik. If your server uses a
  non-standard port, write `$scheme://$host:$server_port$request_uri`.
- The gate reads the original request from `X-Original-Method` and `X-Original-URL`, the address from the one header named
  by `client_ip_header` (default `X-Forwarded-For`, which nginx sets to `$remote_addr`: a single address, so the default of
  one hop from the right is right), and the cookies, `User-Agent`, `Accept`, `Sec-Fetch-*` and the pass header from the
  request itself (nginx passes those on to proxied requests by default).
- **Every header the gate understands is set or cleared** in the snippet. nginx forwards unknown client headers, so a
  visitor could otherwise send `X-KK-Host` or `X-KK-Country` to the gate. The gate refuses a request whose header families
  disagree, but clearing them is the clean answer.
- The secret reaches the gate through a `map` variable only because `proxy_set_header` in an included snippet needs a variable
  to avoid repeating the literal in every location. In the compose project the template engine substitutes it; set
  `NGINX_ENVSUBST_FILTER=^KK_` so that nginx's own `$variables` in the template are left alone.
- `location /_w/` must be the gate's `reserved_prefix`; if you change one, change the other.
- `rewrite ^ /page break;` plus `proxy_pass http://knockknockie:8080;` (no URI part) sends the request to `/page` and the
  gate takes the original URI from `X-Original-URL`.

## The console host

The web console ([../console.md](../console.md)) is published like a protected site: a server block for `console.<domain>` with the same verify location, `@kk_page` and
`/_w/` locations, and a `location /` that asks the gate and then proxies to the console listener, **with the proxy secret**, because the console checks it like the gate:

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
		proxy_set_header X-Forwarded-Proto $scheme;   # the console refuses to sign in over plain http without it
		proxy_set_header X-KK-Proxy-Secret $kk_secret;
		proxy_set_header X-KK-Pass "";                 # the signed pass is for the gate
		proxy_buffering off;                           # server-sent events
		proxy_read_timeout 1h;
		client_max_body_size 1m;                       # a settings document can hold a logo
	}
```

(`deploy/nginx/templates/gate.conf.template` has the complete block.) If you serve the integration API through the API host below and want to change settings
with a logo there, raise its `client_max_body_size` too; 64k is enough for everything else.

## The API host

```nginx
server {
	listen 443 ssl;
	http2 on;
	server_name knock.example.com;
	ssl_certificate     /etc/nginx/certs/fullchain.pem;
	ssl_certificate_key /etc/nginx/certs/privkey.pem;

	location / {
		proxy_pass http://knockknockie:8081;
		proxy_http_version 1.1;
		proxy_set_header Connection "";
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $remote_addr; # replaces what the client sent
		proxy_buffering off;                           # server-sent events
		proxy_read_timeout 1h;
		client_max_body_size 64k;
	}
}
```

No gate in front of it. `proxy_buffering off` and the long read timeout keep the event stream open; the server also writes a
comment line every 25 seconds, so an idle stream does not hit the timeout.

## TLS and the chain in front of nginx

- If TLS ends in front of nginx (a load balancer), `$scheme` is `http`, and the gate would build `http://` redirects. Set
  `public_scheme` to `https` in the gate's configuration.
- If nginx is behind a proxy, make `$remote_addr` the visitor's address with `set_real_ip_from <proxy range>;` and
  `real_ip_header X-Forwarded-For;` (`real_ip_recursive on;` when there are several hops). The snippet then sends that
  address on. This chain was not tested.
- Redirect port 80 to 443 as the template does.

## Checks

```sh
nginx -t                                                   # syntax; run after rendering the template
curl -si https://app.example.com/                          # 403, header X-W: 1
curl -si -H 'Accept: text/html' https://app.example.com/   # 403 and the landing page, cookie __Host-wt
```
