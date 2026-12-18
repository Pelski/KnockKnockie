#!/usr/bin/env bash
# Runs the e2e walk behind a real proxy started from a local binary.
#   e2e/proxies/run.sh caddy|traefik|nginx
# Binaries: CADDY, TRAEFIK, NGINX_BIN (default: found in PATH). The proxy listens on 127.0.0.1:18080 and is stopped at
# the end. The test starts the gate (18081/18082) and the upstream app (18083) itself.
set -euo pipefail
cd "$(dirname "$0")/../.."
which=${1:?usage: run.sh caddy|traefik|nginx}
tmp=$(mktemp -d /tmp/kkproxy.XXXXXX)
here=$PWD/e2e/proxies
pid=""
cleanup() { [ -n "$pid" ] && kill "$pid" 2>/dev/null && wait "$pid" 2>/dev/null || true; rm -rf "$tmp"; }
trap cleanup EXIT

case "$which" in
caddy)
	"${CADDY:-caddy}" run --config "$here/caddy/Caddyfile" --adapter caddyfile >"$tmp/proxy.log" 2>&1 &
	pid=$!
	;;
traefik)
	sed "s#TRAEFIK_DYNAMIC#$here/traefik/dynamic.yml#" "$here/traefik/static.yml" >"$tmp/static.yml"
	"${TRAEFIK:-traefik}" --configFile="$tmp/static.yml" >"$tmp/proxy.log" 2>&1 &
	pid=$!
	;;
nginx)
	mkdir -p "$tmp/tmp"
	sed -e "s#NGINX_PREFIX#$tmp#g" -e "s#NGINX_CONF#$here/nginx#g" "$here/nginx/nginx.conf" >"$tmp/nginx.conf"
	"${NGINX_BIN:-nginx}" -p "$tmp" -c "$tmp/nginx.conf" >"$tmp/proxy.log" 2>&1 &
	pid=$!
	;;
*) echo "unknown proxy $which" >&2; exit 2 ;;
esac

for _ in $(seq 1 100); do
	if (exec 3<>/dev/tcp/127.0.0.1/18080) 2>/dev/null; then break; fi
	if ! kill -0 "$pid" 2>/dev/null; then cat "$tmp/proxy.log" >&2; echo "$which did not start" >&2; exit 1; fi
	sleep 0.1
done

export E2E_PROXY_URL=http://127.0.0.1:18080 E2E_API_PROXY_URL=http://127.0.0.1:18080
if ! (cd e2e && go test ${E2E_GOFLAGS:-} -tags e2e -count=1 -v ${E2E_RUN:+-run $E2E_RUN} .); then
	echo "---- $which log ----" >&2
	tail -n 40 "$tmp/proxy.log" >&2
	exit 1
fi
