# Building on the API: your own approval client or notifier

KnockKnockie does not care who tells the owner or who answers. The Knockie apps are one client; anything that can speak the
[integration API](api.md) and the [webhooks](webhooks.md) can be another: a home-automation system that pushes to your phone, a chat bot, a
wall display with two buttons, a different mobile app. This page shows the two ways a client can decide and a small worked example of each.

## Three jobs

| Job | Uses | Needs |
|---|---|---|
| **Notice** a knock | a webhook for `request.created`, or the event stream and `GET /api/v1/state` | a webhook (no key), or a `read` key |
| **Tell** a person | anything: a push, a message, a light | yours |
| **Decide** | `POST /api/v1/decisions` (and `/endings`) | `relay` or `approve` key, see below |

`request.created` has what a notification needs (host, app, address, country, browser, the two-digit code to compare with the visitor's
screen) and what a signature needs (`requestId`, `challenge`, `code`, `host`, `ip`, `app.id`). When the request is decided or expires
(`request.decided`, `request.expired`) take the notification down. To know whom to notify, read `devices` in `GET /api/v1/state`: the
paired devices, and whether each may approve.

## Two ways to decide

**`approve`: the key decides.** The integration holds an API key with the `approve` scope and calls `POST /api/v1/decisions` without a
signature. It is simple, and it is exactly as strong as the key: whoever steals the key, or whatever bug in the integration calls it, lets
people in. Use it for something that is as trusted as your phone: a terminal on your own machine, a tool you wrote and run yourself. The
decision is recorded as `key:<id>`. Read the warning in [api.md](api.md#keys-and-scopes).

**`relay`: a device decides, the integration forwards.** A **paired device** holds a private key (in secure hardware on a phone). The
integration notifies the person, the phone shows the request, the person authenticates and the phone **signs** the decision message
with its device key. The integration then calls `POST /api/v1/decisions` with its `relay` key, passing the device's `keyId` and the
`signature` along. The server verifies the signature against the device's public key and against its own record of the request. The
integration can forward, but it cannot decide: without a phone's signature the call is `403 signature_required`, and a forged one
`403 bad_signature`. A compromised integration can drop or delay decisions, nothing more. This is the safer design for anything that sits
on the internet or that other people can reach, and it is how a general push relay should work.

| | `approve` | `relay` |
|---|---|---|
| who proves the person said yes | the integration's key | the device's signature |
| a stolen key lets someone in | yes, any waiting request | no |
| the integration must hold a device key | no | no (the phone does) |
| the device must be known to the server | no | yes: paired, or added by public key |

A device is known to the server either because a Knockie app paired with it (`knockknockie pair`), or because an `admin` key added it **by
its public key**:

```sh
# an admin call: to the console host ($KK_ADMIN), behind the gate; see api.md
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' \
  -d '{"name":"my client","platform":"other","publicKey":"<65-byte X9.63 point, base64url>","approve":true,"passHosts":[]}' $KK_ADMIN/api/v1/devices
```

so an app of your own can make its own P-256 key (in the platform's secure store), have the owner enrol its public key, and from then on
sign decisions. The key id is the first 16 hex characters of the SHA-256 of the 65 public-key bytes; the message to sign and the signature
format are in [api.md](api.md#post-apiv1decisions); the exact contract and test vectors are in `server/WIRE.md` and
`server/testdata/vectors.json`. Compare the device's fingerprint (`b9e19169 0651edd6`: the key id in two groups) with what your client
shows when enrolling.

The same device signature also works on the phone protocol directly (`POST /v1/decisions` with `X-KK-Auth`, see `WIRE.md`) if your client
can talk to the server itself; the relay exists for clients that cannot, or that go through a middleman.

## Example 1: a terminal that decides (`approve`)

`kkwatch` follows the event stream with a key that has `read` and `approve`, prints each waiting request and asks whether to let it in
for an hour (this app only) or refuse. It uses only the standard library. Make the key and run it:

```sh
knockknockie keys create --name terminal --scope read --scope approve        # prints the key once
KK_URL=https://knock.example.com KK_KEY=kk_... go run .
```

```go
// kkwatch: follow a KnockKnockie server and decide waiting requests from the terminal.
//
//	KK_URL=https://knock.example.com KK_KEY=kk_... go run .
//
// The key needs the scopes read and approve. Standard library only.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

var (
	base = strings.TrimRight(os.Getenv("KK_URL"), "/")
	key  = os.Getenv("KK_KEY")
)

type request struct {
	ID, Code, Host, Path, IP string
	Client                   struct{ Browser, System, Device string }
	App                      struct{ ID, Name string }
}

func call(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, base+path, rd)
	req.Header.Set("Authorization", "Bearer "+key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s %s: %s %s", method, path, resp.Status, data)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func main() {
	if base == "" || key == "" {
		fmt.Fprintln(os.Stderr, "set KK_URL and KK_KEY")
		os.Exit(2)
	}
	answers := make(chan string)
	go func() { // one line per answer: a, d or anything else to skip
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			answers <- strings.TrimSpace(sc.Text())
		}
		close(answers)
	}()
	seen := map[string]bool{}
	for {
		if err := follow(answers, seen); err != nil {
			fmt.Fprintln(os.Stderr, "stream:", err)
		}
		time.Sleep(3 * time.Second) // then reconnect
	}
}

// follow opens the event stream, then reads the state (so a change between the two is not lost) and again after each event.
func follow(answers chan string, seen map[string]bool) error {
	req, _ := http.NewRequest("GET", base+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("events: %s", resp.Status)
	}
	changes := make(chan struct{}, 1)
	changes <- struct{}{} // read once on connect
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if sc.Text() == "event: change" {
				select {
				case changes <- struct{}{}:
				default:
				}
			}
		}
		close(changes)
	}()
	for range changes {
		var state struct{ Pending []request }
		if err := call("GET", "/api/v1/state", nil, &state); err != nil {
			return err
		}
		for _, r := range state.Pending {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			fmt.Printf("%s: %s%s from %s (%s, %s) code %s. [a]pprove for 1 hour, [d]eny, anything else skips: ",
				r.App.Name, r.Host, r.Path, r.IP, r.Client.Browser, r.Client.System, r.Code)
			var decision string
			switch <-answers {
			case "a":
				decision = "approve"
			case "d":
				decision = "deny"
			default:
				fmt.Println("skipped")
				continue
			}
			ttl := 3600
			if decision == "deny" {
				ttl = 0
			}
			err := call("POST", "/api/v1/decisions", map[string]any{
				"requestId": r.ID, "decision": decision, "ttlSeconds": ttl, "scope": "app"}, nil)
			fmt.Println(decision, "->", err)
		}
	}
	return fmt.Errorf("the stream ended")
}
```

It was run against a real server: a knock appeared as

```
Grafana: stats.example.com/grafana/d/9 from 203.0.113.51 (curl, ) code 35. [a]pprove for 1 hour, [d]eny, anything else skips: approve -> <nil>
```

and the browser was let in. The program reconnects after a break in the stream, reads the state again on every reconnect (the stream sends
no history), and decides each request once. It does not check the code with the visitor: that is the human's part. (It needs a `go.mod`,
`go mod init kkwatch`.)

## Example 2: forwarding a phone's signature (`relay`)

`relay.sh` plays both halves with a test key standing in for a phone: `enrol` registers its public key as an approving device (an `admin`
key does that, on the console host), and `decide` reads the first waiting request, **signs** the decision message the way a phone does, and forwards it with a
`relay` key. In a real system the signing step lives on the phone and only the `keyId`, the `signature` and the decision travel through your
server.

```sh
knockknockie keys create --name relay --scope read --scope relay          # the relay key
./relay.sh enrol https://console.example.com "$ADMIN_KEY"              # once, to the console host: the "phone" becomes a device that may approve
./relay.sh decide https://knock.example.com "$RELAY_KEY" approve       # sign the first waiting request and forward it
```

```sh
#!/bin/sh
# relay.sh: the two halves of a relayed approval, with a test key standing in for a phone.
#   ./relay.sh enrol <console url> <admin key>              register the "phone" key as an approving device (by public key; an admin call)
#   ./relay.sh decide <api url> <relay key> <approve|deny>  sign the first waiting request and forward the signature
# Needs openssl, curl, xxd and python3 (to read JSON). The private key stays in phone-key.pem.
set -eu
KEY=phone-key.pem
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
sign() {   # raw r||s, base64url, of the message in $1
  printf '%s' "$1" | openssl dgst -sha256 -sign "$KEY" | openssl asn1parse -inform DER |
    awk -F: '/INTEGER/ { h = $NF; sub(/^0+/, "", h); while (length(h) < 64) h = "0" h; printf "%s", h }' | xxd -r -p | b64url
}
[ -f "$KEY" ] || openssl ecparam -name prime256v1 -genkey -noout -out "$KEY"
openssl ec -in "$KEY" -pubout -outform DER 2>/dev/null | tail -c 65 > "$KEY.pub"
PUB=$(b64url < "$KEY.pub")
KEYID=$(openssl dgst -sha256 -hex < "$KEY.pub" | awk '{ print substr($NF, 1, 16) }')
json() { python3 -c "import json,sys; d=json.load(sys.stdin); x=$1; print(x if isinstance(x, str) else json.dumps(x))"; }

case "$1" in
enrol)
  curl -fsS "$2/api/v1/devices" -H "Authorization: Bearer $3" -H 'Content-Type: application/json' \
    -d "{\"name\":\"test phone\",\"platform\":\"other\",\"publicKey\":\"$PUB\",\"approve\":true,\"passHosts\":[]}"
  echo ;;
decide)
  state=$(curl -fsS "$2/api/v1/state" -H "Authorization: Bearer $3")
  req=$(printf '%s' "$state" | json "d['pending'][0]")
  id=$(printf '%s' "$req" | json "d['id']");        challenge=$(printf '%s' "$req" | json "d['challenge']")
  host=$(printf '%s' "$req" | json "d['host']");    ip=$(printf '%s' "$req" | json "d['ip']")
  code=$(printf '%s' "$req" | json "d['code']");    app=$(printf '%s' "$req" | json "d['app']['id']")
  decision=$4; ttl=3600; scope=app
  [ "$decision" = deny ] && ttl=0
  # the message the phone signs: what the owner saw (the server rebuilds it from its own record)
  msg=$(printf 'kk-decision-v1\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s' "$id" "$challenge" "$decision" "$ttl" "$scope" "$app" "$host" "$ip" "$code")
  sig=$(sign "$msg")
  curl -sS -w '\n%{http_code}\n' "$2/api/v1/decisions" -H "Authorization: Bearer $3" -H 'Content-Type: application/json' \
    -d "{\"requestId\":\"$id\",\"decision\":\"$decision\",\"ttlSeconds\":$ttl,\"scope\":\"$scope\",\"keyId\":\"$KEYID\",\"signature\":\"$sig\"}" ;;
*) echo "usage: $0 enrol|decide ..." >&2; exit 2 ;;
esac
```

The output of `decide` is the decided request and `200`. If you leave out the signature, the same call is `403 signature_required`; with the
`relay` key alone nobody can be let in. The `approve` here is scope `app`: the request's own app only; scope `all` is the phone's choice and part
of the signed message.

Run on a real server this script enrolled the key (`{"…","fingerprint":"b9e19169 0651edd6","approve":true,…}`), forwarded an approval
(`200`, `state: approved`, `decidedBy` the device's key id) and a denial (`200`, `state: denied`).

## A checklist for a client

- **Answer once.** A decision is final: a second one is `409 already_decided`; an expired request is `410 expired`. Treat both as "someone else
  or time got there first", not as errors to retry.
- **Do not trust what the visitor typed.** `userAgent`, `path` and `client` come from the visitor; show them as text, never as markup or commands.
- **Sign what the person saw.** The decision message covers the host, the address and the code: build your confirmation screen from the same fields
  you sign, so the owner cannot approve one thing while a different one is shown.
- **Mind the clocks** when you sign endings and passes (they carry a time), and use `Retry-After` on `429`.
- **Keep keys out of logs and URLs.** Send them in the `Authorization` header only. Webhook secrets are shown once; store them like keys.
- **Verify webhooks** ([webhooks.md](webhooks.md#verifying-the-signature)) before acting, and make handlers idempotent: deliveries are retried.
- **Give each integration its own key**, with the least scope. Remove a key when the integration goes: that also takes back what it approved.
