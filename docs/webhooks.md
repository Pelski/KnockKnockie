# Webhooks

A webhook is a URL that the server calls when something happens: a visitor knocks, a phone decides, a session starts or ends, a device pairs.
Use it to notify yourself some other way (a chat message, a pager, a home-automation scene), to feed a dashboard, or to build your own
approval client ([integrations.md](integrations.md)). Webhooks tell; they cannot approve. Approving needs a paired device's signature or an
API key with the `approve` scope.

You can have any number of webhooks (at most 20), each with its own URL, secret and list of events. They are **created at runtime**: in the
[console](console.md) (Webhooks, with a test button and the delivery log), with the command line, or with the [API](api.md). (The
`webhook_url` and `webhook_secret` options of the first version are gone; a configuration that still sets them is an error that points here.)

## Creating one

```sh
$ knockknockie webhooks add --url https://hooks.example.com/knock --event request.created --event request.decided
whsec_V85WG3zXBcteFalxiOjEKwzrD8xp1UDPpGQjNOVAWLk
webhook 93567f83-c616-4a15-9250-2e36f36d1d73 added. This is the only time its signing secret is shown.
$ knockknockie webhooks                       # id, URL, events (never the secret)
$ knockknockie webhooks test <id>             # one test delivery, prints the result
$ knockknockie webhooks remove <id>
```

Without `--event` the webhook gets every event. Without a secret one is generated: it goes **alone to standard output** (the note and the id go to standard error, so
`SECRET=$(knockknockie webhooks add --url … 2>/dev/null)` captures just the secret), shown **once**, here or in the answer of `POST /api/v1/webhooks`; the server keeps it and uses it
to sign, but never shows it again (the list says only `hasSecret`). To choose the secret yourself, give it in a file or on standard input:
`knockknockie webhooks add --url … --secret-file /run/secrets/hook` or `… --secret-file -`. There is deliberately **no `--secret VALUE` option**: a secret on the command line is
visible in the process list and the shell history. To
rotate it, update the webhook with a new secret (`PUT /api/v1/webhooks/<id>` with `{"secret": "…"}`) or make a new webhook and remove the old one.

With the API (these are admin calls: `$KK_ADMIN` is the console host, see [api.md](api.md#where-it-is-served)):

```sh
curl -s -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' \
  -d '{"url":"https://hooks.example.com/kk","events":["request.created"]}' $KK_ADMIN/api/v1/webhooks
# 201 {"events":["request.created"],"id":"2ad66d24-9561-4609-bd68-3bc70cb81af1","secret":"whsec_bnsXCwz9JbdK05bcwaIxHsVEgK6AB7UBoRdNVtLTIRk","url":"https://hooks.example.com/kk"}
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/webhooks
# {"webhooks":[{"id":"…","url":"…","events":["request.created"],"hasSecret":true,"createdAt":"…"}]}
curl -s -X PUT -H "Authorization: Bearer $KK_KEY" -H 'Content-Type: application/json' -d '{"events":["request.created","request.expired"]}' $KK_ADMIN/api/v1/webhooks/<id>
curl -s -X DELETE -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/webhooks/<id>
```

**The URL** must be `https`, or `http` to a loopback or private address (a receiver on the same machine or network). Link-local and
cloud-metadata addresses are refused; the check is made when the connection is opened, so a host name that later resolves to such an
address does not get through. Nothing is sent to a URL that fails these rules (`400 invalid`).

## What a delivery looks like

```
POST /hook HTTP/1.1
Content-Type: application/json
X-KK-Event: request.created
X-KK-Timestamp: 1797332291
X-KK-Signature: v1=3b0c8e9f…          (hex HMAC-SHA256)

{"id":"461a12b3-e8ff-4683-a711-219c78968437","event":"request.created","at":"2026-12-15T10:58:11Z","data":{ … }}
```

`id` is unique per event delivery (the same `id` is repeated on every retry of one event), `event` the event name, `at` the time
the event happened. The signature is `v1=` and the hex of the HMAC-SHA256, keyed with the webhook's secret, of the string
`<timestamp>.<body>`, where `<timestamp>` is the `X-KK-Timestamp` header and `<body>` the **exact bytes** of the request body.

## Events and their `data`

| Event | When | `data` |
|---|---|---|
| `request.created` | a browser pressed and a request now waits | `requestId`, `challenge`, `code`, `host`, `path`, `ip`, `country`, `userAgent`, `client` (`browser`, `system`, `device`), `app` (`id`, `name`), `createdAt`, `expiresAt` |
| `request.decided` | a device or key decided | `requestId`, `host`, `app`, `state` (`approved` or `denied`), `scope` (`app`, `all` or `null`), `bind` (`address` or `network`, only when the approval bound its session), `decidedBy` (a device's 16-hex key id, or `key:<id>`), `decidedAt` |
| `request.expired` | nobody decided in time | `requestId`, `host`, `app`, `expiresAt` |
| `request.undone` | a refusal was taken back | `requestId`, `host`, `app`, `ip`, `undoneBy` (a device's 16-hex key id, or `key:<id>`, as `decidedBy`), `undoneAt` |
| `session.created` | the browser collected its approval (also when a grant is added to its existing session) | `sessionId`, `requestId` (the request just approved), `host`, `ip`, `country`, `client`, `createdAt`, `expiresAt`, `grants` (`app` or `*`, `appName`, `expiresAt`, `requestId`, `approvedBy`) |
| `session.ended` | a session ended, or one grant of it | `sessionId`, `reason` (a short text such as `expired`, `ended`, `ended by admin`, `approver removed`, `idle`, or for a bound session used from elsewhere `address changed`, `country changed`, `browser changed`), and `app` only when one grant ended and the session lives on |
| `device.paired` | a device paired or was added by key | `deviceId`, `name`, `platform`, `keyId`, `approve` |
| `device.removed` | a device was removed | `deviceId`, `keyId` |
| `webhook.test` | the test button, `webhooks test` | `webhookId` |

`request.created` carries everything a receiver needs to **notify a person** (who, what, where, the code to compare) and to **build the
decision message** that a phone signs (`requestId`, `challenge`, `code`, `host`, `ip`, `app.id`; the signer adds the scope and the time).
Fields that the visitor controls (`userAgent`, `path`, `client`) are untrusted text.

A real `request.created`, as received:

```json
{"id":"461a12b3-e8ff-4683-a711-219c78968437","event":"request.created","at":"2026-12-15T10:58:11Z","data":{
  "app":{"id":"app.example.com","name":"app.example.com"},"challenge":"v5xnNJns891RhTyQ1HAvkA",
  "client":{"browser":"curl","system":null,"device":null},"code":"76","country":null,
  "createdAt":"2026-12-15T10:58:11Z","expiresAt":"2026-12-15T11:00:11Z","host":"app.example.com","ip":"203.0.113.20",
  "path":"/reports","requestId":"a0f09bab-df40-43ab-bb59-4bbc27677650","userAgent":"curl/8.7.1"}}
```

and a `request.decided`:

```json
{"id":"55a42e78-f233-4452-90e5-f06ae01d4700","event":"request.decided","at":"2026-12-15T10:58:11Z","data":{
  "app":{"id":"app.example.com","name":"app.example.com"},"decidedAt":"2026-12-15T10:58:11Z","decidedBy":"key:d03bc208174c",
  "host":"app.example.com","requestId":"a0f09bab-df40-43ab-bb59-4bbc27677650","scope":"all","state":"approved"}}
```

## Verifying the signature

**Always verify**: anyone who learns your URL can post to it. Check, in this order: the timestamp is within five minutes of your clock (this
limits replays), the signature matches (compare in constant time), and then use the body. Compute the HMAC over the raw bytes you
received, not over JSON you parsed and re-serialised. Treat the delivery `id` as an idempotency key (a delivery can arrive more than once).

**Python**, standard library only. This program was run against a real server; every event above arrived through it.

```python
# receiver.py: receive KnockKnockie webhooks and verify their signature. Standard library only.
#   KK_WEBHOOK_SECRET=... python3 receiver.py            (listens on 127.0.0.1:9000)
import hashlib
import hmac
import json
import os
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

SECRET = os.environ["KK_WEBHOOK_SECRET"].encode()


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))  # the exact bytes that were signed
        timestamp = self.headers.get("X-KK-Timestamp", "")
        signature = self.headers.get("X-KK-Signature", "")
        expected = "v1=" + hmac.new(SECRET, timestamp.encode() + b"." + body, hashlib.sha256).hexdigest()
        fresh = timestamp.isdigit() and abs(time.time() - int(timestamp)) <= 300
        if not (fresh and hmac.compare_digest(signature, expected)):
            self.send_response(401)
            self.end_headers()
            return
        event = json.loads(body)
        print(event["event"], event["id"], json.dumps(event["data"]), flush=True)
        self.send_response(204)  # any 2xx is success; anything else is retried
        self.end_headers()

    def log_message(self, *args):
        pass


HTTPServer(("127.0.0.1", 9000), Handler).serve_forever()
```

**Go**, standard library only (also run):

```go
// receiver: receive KnockKnockie webhooks and verify their signature. Standard library only.
//
//	KK_WEBHOOK_SECRET=... go run .        (listens on 127.0.0.1:9000)
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"
)

func main() {
	secret := []byte(os.Getenv("KK_WEBHOOK_SECRET"))
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20)) // the exact bytes that were signed
		if err != nil {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		timestamp := r.Header.Get("X-KK-Timestamp")
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte(timestamp + "."))
		mac.Write(body)
		expected := "v1=" + hex.EncodeToString(mac.Sum(nil))
		sec, err := strconv.ParseInt(timestamp, 10, 64)
		fresh := err == nil && time.Since(time.Unix(sec, 0)).Abs() <= 5*time.Minute
		if !fresh || !hmac.Equal([]byte(r.Header.Get("X-KK-Signature")), []byte(expected)) {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		var event struct {
			ID    string          `json:"id"`
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(body, &event); err != nil {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		fmt.Println(event.Event, event.ID, string(event.Data))
		w.WriteHeader(http.StatusNoContent) // any 2xx is success; anything else is retried
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:9000", nil))
}
```

Use the secret that was shown when the webhook was created (`whsec_…`, the whole string, as the key).

**Shell**, to check one captured delivery by hand:

```sh
printf '%s.%s' "$TIMESTAMP" "$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | awk '{print "v1=" $NF}'
```

## Delivery, retries and the log

- A delivery is one `POST` with a **5-second timeout**. **Redirects are not followed.** Any `2xx` is success.
- Anything else (another status, a timeout, a refused connection) is retried with a growing pause: after 5 seconds, 15 seconds, 45
  seconds, 2 minutes and 5 minutes, and then given up: ten minutes at most. The retries carry the same `id`, a fresh timestamp and signature.
  Your endpoint must answer fast and do slow work afterwards.
- Deliveries (including those waiting for a retry) are bounded at 1000. When that many are outstanding, new events are dropped (the server logs `webhook_dropped`). Ordering is not guaranteed across events
  or across retries: use the timestamps in `data`, and the `id` to drop duplicates.
- The **delivery log** keeps the last 20 results for each webhook: the delivery id, the event, the time, the HTTP status (0 when no
  answer came), whether it was ok, the attempt number, and the error. It never holds the body, the URL's secret parts or the signing
  secret.

```sh
curl -s -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/webhooks/<id>/deliveries
# {"deliveries":[{"id":"9ddd3071-…","event":"request.decided","at":"2026-12-15T10:58:13Z","status":204,"ok":true,"attempt":1},
#                {"id":"caa72099-…","event":"device.removed","at":"2026-12-15T11:01:44Z","status":401,"ok":false,"attempt":2,"error":"HTTP 401"}]}
```

An entry with `"status":401,"attempt":2` is how a receiver with the wrong secret looks: the first try failed, the second (15 seconds later) did
too, and the delivery will be tried three more times. If you then fix the secret on the receiver, the pending retries go through.

**Test it.** `knockknockie webhooks test <id>`, the Test button in the console, or

```sh
curl -s -X POST -H "Authorization: Bearer $KK_KEY" $KK_ADMIN/api/v1/webhooks/<id>/test
# {"id":"b6cea6f3-…","event":"webhook.test","at":"…","status":0,"ok":false,"attempt":1,"error":"dial tcp 127.0.0.1:9000: connect: connection refused"}
```

sends a `webhook.test` event once and answers with the result at once (no retries), which is the quickest way to find a wrong URL or firewall.

## Safety

- Secrets and URLs never appear in the server's log, in lists or in updates.
- Receivers see the same information as a push provider would (host, visitor address, country, code, browser): see
  [security.md](security.md).
- A receiver that is itself attacked can lie about nothing it cannot sign: it cannot approve anything unless you give it a key with the
  `approve` scope. Give a webhook receiver at most a `read` key, if it needs to look things up.
