# Passing the gate with your own client

A browser gets in by being approved. A program (a script, a `git` client, a mobile app of your own, a monitoring probe, a
webhook sender) cannot press a button and wait, and must not be handed a browser session. For these there is the **pass**: a
short-lived signature that the client attaches to each of its requests. The gate checks it and lets the request through, and
nobody is asked.

A pass is made by a key that was paired with the server for that purpose and for the hosts you named. It carries no secret that
can be replayed for long: it is valid for about two minutes after it is made (the server accepts a time from 120 seconds in the past to 60 seconds in the future
of its own clock) and for one host.

## The rule

The client adds one header to its request:

```
X-KK-Pass: v1.<keyId>.<unixSeconds>.<signature>
```

| Part | Value |
|---|---|
| `keyId` | the first 16 lowercase hex characters of SHA-256 of the 65-byte public key (the key id the server returned when pairing) |
| `unixSeconds` | the current time, in seconds since 1970, as decimal digits |
| `signature` | ECDSA P-256 over SHA-256 of the message below, as the raw 64 bytes `r` then `s`, base64url without padding |

The message is four lines joined with `\n`, with no trailing newline:

```
kk-pass-v1
<keyId>
<unixSeconds>
<host>
```

where `<host>` is the host the request goes to: lowercase, without a port, without a trailing dot (`app.example.com`, also when you
connect to `app.example.com:8443`). The gate accepts a pass whose time is between 120 seconds in the past and 60 seconds in the
future of its own clock, whose key belongs to a device that lists that host as a **pass host**, and whose signature verifies.
Both the low and high form of `s` are accepted.

If the pass is valid the request goes through, as if the gate were not there. If it is not, the request is refused with the plain
`403` (never the page, and the failure is recorded in the history as a `pass` entry, which you can see in the app). A request
without a pass header is treated as any other.

A pass is judged **after the rules** ([rules.md](rules.md)): a `block` rule refuses the request even with a valid pass, and an `allow` rule lets it through
without one. A pass is for a whole **host**, whatever the path and whatever app the host's paths belong to (an approval for one app does not
come into it). If a client should reach only one path of a host, give it a pass host and block the other paths with rules, or give it its own host.

Make a new pass for each request, or reuse one for a minute or so; making one costs a signature. A client that keeps a
connection open is checked on every request, not once.

The header name is the option `pass_header` (default `X-KK-Pass`). The proxy must forward it to the gate; the examples in
`deploy/` do (Caddy forwards every header, the Traefik example lists it in `authRequestHeaders`, nginx passes it on by default),
and they remove it again before the request reaches your application.

## One-time setup: a key and a pairing

The client makes its own P-256 key (the private key never leaves it), then pairs once, using a token from the server:

```sh
knockknockie pair --no-approve --pass-host app.example.com --pass-host git.example.com --name "backup job"
```

`--no-approve` makes this a device that cannot approve anything. `--pass-host` may be repeated; the hosts are **exact host names**
(no patterns) and must be hosts the gate protects. The command prints a link `knockie://pair?u=<api url>&t=<token>`; the token is
the `t` value (a 26-character string), valid for ten minutes and for one use. `pair` then waits until the client has paired and
prints the device's key fingerprint; run the client's pairing step from a second terminal (or add `--no-wait` to make `pair` return
at once).

The client then calls `POST <public_url>/v1/pair` with `Content-Type: application/json`:

```json
{
  "token": "<the token>",
  "name": "backup job",
  "platform": "android",
  "publicKey": "<65 bytes, X9.63 uncompressed point, base64url without padding>",
  "proof": "<signature over the message below, same format as a pass>"
}
```

with the proof message

```
kk-pair-v1
<keyId>
<the token, exactly as sent above>
```

The answer is `200 {"deviceId", "keyId", "approve": false, "serverName"}`. Note that `platform` must be `ios` or `android` (the
server knows no other); it is only a label. The name given to `pair` (`--name`) wins over the one in the body. Errors: `403
pairing_failed` (wrong or used or expired token, bad proof, bad key), `409 already_paired` (this key is already known),
`409 too_many_devices`, `429 rate_limited` (five failures per address per hour).

If the client cannot take part in a link pairing, an `admin` key can add it **by its public key** instead (`POST /api/v1/devices` with
`"approve": false` and the `passHosts`; see [api.md](api.md#devices)): no token, no pairing request.

Afterwards `knockknockie devices` shows the client with its pass hosts, and `knockknockie devices remove <id>` revokes it at
once.

All four programs below do both steps: **pair** and **get**. They were run against a real server behind a real Caddy and got the
protected page.

## curl and openssl

Needs `openssl`, `curl` and `xxd`. The private key is a PEM file, the same format the Go program below uses.

```sh
#!/bin/sh
# kkpass.sh: pair once with a knockknockie server, then call URLs through the gate with a signed pass.
#   ./kkpass.sh pair https://knock.example.com <token>   (token from `knockknockie pair --no-approve --pass-host HOST`)
#   ./kkpass.sh header https://app.example.com/path      prints the header line: X-KK-Pass: v1.<key id>.<time>.<signature>
#   ./kkpass.sh get https://app.example.com/path [curl options]
# Needs openssl, curl and xxd. The private key stays in kk-key.pem (keep it private: it is the client's credential).
set -eu
KEY=${KK_KEY:-kk-key.pem}

b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }

# The raw 64-byte r||s signature (base64url) of the message in $1. openssl prints DER; unpack the two integers.
sign() {
  printf '%s' "$1" | openssl dgst -sha256 -sign "$KEY" | openssl asn1parse -inform DER |
    awk -F: '/INTEGER/ { h = $NF; sub(/^0+/, "", h); while (length(h) < 64) h = "0" h; printf "%s", h }' |
    xxd -r -p | b64url
}

[ -f "$KEY" ] || openssl ecparam -name prime256v1 -genkey -noout -out "$KEY"
# The public key as the 65-byte X9.63 point: the last 65 bytes of the DER SubjectPublicKeyInfo.
openssl ec -in "$KEY" -pubout -outform DER 2>/dev/null | tail -c 65 >"$KEY.pub"
PUB=$(b64url <"$KEY.pub")
KEYID=$(openssl dgst -sha256 -hex <"$KEY.pub" | awk '{ print substr($NF, 1, 16) }')

pass_header() {
  host=$(printf '%s' "$1" | sed -E 's#^[a-z]+://([^/:?]+).*#\1#' | tr 'A-Z' 'a-z')
  ts=$(date +%s)
  printf 'X-KK-Pass: v1.%s.%s.%s' "$KEYID" "$ts" "$(sign "$(printf 'kk-pass-v1\n%s\n%s\n%s' "$KEYID" "$ts" "$host")")"
}

case "${1:-}" in
pair)
  api=${2:?api url}; token=${3:?pairing token}
  proof=$(sign "$(printf 'kk-pair-v1\n%s\n%s' "$KEYID" "$token")")
  curl -fsS "$api/v1/pair" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$token\",\"name\":\"my script\",\"platform\":\"android\",\"publicKey\":\"$PUB\",\"proof\":\"$proof\"}"
  echo
  ;;
header)
  pass_header "${2:?url}"; echo
  ;;
get)
  url=${2:?url}; shift 2
  curl -sS -H "$(pass_header "$url")" "$url" "$@"
  ;;
*) echo "usage: $0 pair <api url> <token> | header <url> | get <url> [curl options]" >&2; exit 2 ;;
esac
```

Use it:

```sh
./kkpass.sh pair https://knock.example.com ABCDEFGH23456789JKLMNPQRST      # once, with the token from `pair`
./kkpass.sh get https://app.example.com/api/status                         # a request through the gate
```

For tools that take a header option, `header` prints the line to hand them. Git, for example, sends the header with every
request of a clone or fetch:

```sh
git -c "http.extraHeader=$(./kkpass.sh header https://git.example.com/)" clone https://git.example.com/me/repo.git
```

(The pass is valid for a few minutes, so this suits one operation, not a stored configuration. For a long-running tool,
generate the header inside the tool.)

## Go

```go
// kkpass: pair once with a knockknockie server, then fetch URLs through the gate with a signed pass.
//
//	go run . pair https://knock.example.com <token>   (token from `knockknockie pair --no-approve --pass-host HOST`)
//	go run . get https://app.example.com/some/path
//
// The key is kept in kk-key.pem (an EC private key, the same file the shell version uses). Keep it private.
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const keyFile = "kk-key.pem"

var b64 = base64.RawURLEncoding

func loadKey() *ecdsa.PrivateKey {
	if data, err := os.ReadFile(keyFile); err == nil {
		block, _ := pem.Decode(data)
		if block == nil {
			fatal("%s is not PEM", keyFile)
		}
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			fatal("%s: %v", keyFile, err)
		}
		return key
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		fatal("%v", err)
	}
	der, _ := x509.MarshalECPrivateKey(key)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(keyFile, pemBytes, 0o600); err != nil {
		fatal("%v", err)
	}
	return key
}

// sign returns the raw 64-byte r||s ECDSA signature over SHA-256 of msg, base64url without padding.
func sign(key *ecdsa.PrivateKey, msg string) string {
	h := sha256.Sum256([]byte(msg))
	r, s, err := ecdsa.Sign(rand.Reader, key, h[:])
	if err != nil {
		fatal("%v", err)
	}
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	s.FillBytes(raw[32:])
	return b64.EncodeToString(raw)
}

func fatal(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 3 {
		fatal("usage: kkpass pair <api url> <token> | get <url>")
	}
	key := loadKey()
	pub, err := key.PublicKey.ECDH() // the 65-byte X9.63 point is pub.Bytes()
	if err != nil {
		fatal("%v", err)
	}
	point := pub.Bytes()
	sum := sha256.Sum256(point)
	keyID := hex.EncodeToString(sum[:])[:16]

	switch os.Args[1] {
	case "pair":
		if len(os.Args) != 4 {
			fatal("usage: kkpass pair <api url> <token>")
		}
		api, token := strings.TrimRight(os.Args[2], "/"), os.Args[3]
		body, _ := json.Marshal(map[string]string{
			"token": token, "name": "my program", "platform": "android",
			"publicKey": b64.EncodeToString(point),
			"proof":     sign(key, "kk-pair-v1\n"+keyID+"\n"+token),
		})
		resp, err := http.Post(api+"/v1/pair", "application/json", bytes.NewReader(body))
		if err != nil {
			fatal("%v", err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		fmt.Printf("%s %s\n", resp.Status, out)
	case "get":
		u, err := url.Parse(os.Args[2])
		if err != nil {
			fatal("%v", err)
		}
		ts := time.Now().Unix()
		msg := fmt.Sprintf("kk-pass-v1\n%s\n%d\n%s", keyID, ts, strings.ToLower(u.Hostname()))
		req, _ := http.NewRequest("GET", u.String(), nil)
		req.Header.Set("X-KK-Pass", fmt.Sprintf("v1.%s.%d.%s", keyID, ts, sign(key, msg)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			fatal("%v", err)
		}
		defer resp.Body.Close()
		fmt.Println(resp.Status)
		io.Copy(os.Stdout, resp.Body)
	default:
		fatal("unknown command %q", os.Args[1])
	}
}
```

```sh
go run . pair https://knock.example.com <token>
go run . get https://app.example.com/some/path
```

(It needs a `go.mod`: `go mod init kkpass`. Standard library only.)

## Swift

```swift
// kkpass.swift: pair once with a knockknockie server, then fetch a URL through the gate with a signed pass.
//   swift kkpass.swift pair https://knock.example.com <token>
//   swift kkpass.swift get https://app.example.com/some/path
// The private key is kept in kk-key.b64 (raw 32 bytes, base64). On an Apple device keep it in the Keychain instead.
import CryptoKit
import Foundation

func b64url(_ data: Data) -> String {
    data.base64EncodedString().replacingOccurrences(of: "+", with: "-")
        .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
}

func loadKey() throws -> P256.Signing.PrivateKey {
    let path = "kk-key.b64"
    if let text = try? String(contentsOfFile: path, encoding: .utf8), let raw = Data(base64Encoded: text.trimmingCharacters(in: .whitespacesAndNewlines)) {
        return try P256.Signing.PrivateKey(rawRepresentation: raw)
    }
    let key = P256.Signing.PrivateKey()
    try key.rawRepresentation.base64EncodedString().write(toFile: path, atomically: true, encoding: .utf8)
    try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: path)
    return key
}

let key = try loadKey()
let point = key.publicKey.x963Representation                         // 65 bytes, 0x04 || X || Y
let keyID = String(SHA256.hash(data: point).map { String(format: "%02x", $0) }.joined().prefix(16))

// ECDSA over SHA-256 of the UTF-8 message; rawRepresentation is the 64-byte r || s the server expects.
func sign(_ message: String) throws -> String {
    b64url(try key.signature(for: Data(message.utf8)).rawRepresentation)
}

let args = CommandLine.arguments
guard args.count >= 3 else { fatalError("usage: pair <api url> <token> | get <url>") }

switch args[1] {
case "pair":
    let api = args[2].hasSuffix("/") ? String(args[2].dropLast()) : args[2]
    let token = args[3]
    var request = URLRequest(url: URL(string: api + "/v1/pair")!)
    request.httpMethod = "POST"
    request.setValue("application/json", forHTTPHeaderField: "Content-Type")
    request.httpBody = try JSONSerialization.data(withJSONObject: [
        "token": token, "name": "my app", "platform": "ios",
        "publicKey": b64url(point),
        "proof": try sign("kk-pair-v1\n\(keyID)\n\(token)"),
    ])
    let (data, response) = try await URLSession.shared.data(for: request)
    print((response as! HTTPURLResponse).statusCode, String(decoding: data, as: UTF8.self))
case "get":
    let url = URL(string: args[2])!
    let timestamp = Int(Date().timeIntervalSince1970)
    let signature = try sign("kk-pass-v1\n\(keyID)\n\(timestamp)\n\(url.host!.lowercased())")
    var request = URLRequest(url: url)
    request.setValue("v1.\(keyID).\(timestamp).\(signature)", forHTTPHeaderField: "X-KK-Pass")
    let (data, response) = try await URLSession.shared.data(for: request)
    print((response as! HTTPURLResponse).statusCode, String(decoding: data, as: UTF8.self))
default:
    fatalError("unknown command")
}
```

```sh
swift kkpass.swift pair https://knock.example.com <token>
swift kkpass.swift get https://app.example.com/some/path
```

CryptoKit's `rawRepresentation` of a signature is already `r || s`, and `x963Representation` of the public key is the 65-byte
point. In an app, keep the key in the Keychain (or the Secure Enclave, `SecureEnclave.P256.Signing.PrivateKey`) instead of a file.

## Kotlin

A plain JVM program with the standard library only. The signing code is the same on Android; there, generate the key in the
Android Keystore (`KeyPairGenerator.getInstance("EC", "AndroidKeyStore")`) and use `Signature` with it.

```kotlin
// kkpass.kt: pair once with a knockknockie server, then fetch a URL through the gate with a signed pass.
// Plain JVM (JCA + java.net.http); on Android the same calls work with an Android Keystore key, see below.
//   kotlinc kkpass.kt -include-runtime -d kkpass.jar
//   java -jar kkpass.jar pair https://knock.example.com <token>
//   java -jar kkpass.jar get https://app.example.com/some/path
import java.io.File
import java.math.BigInteger
import java.net.URI
import java.net.http.HttpClient
import java.net.http.HttpRequest
import java.net.http.HttpResponse
import java.security.KeyFactory
import java.security.KeyPairGenerator
import java.security.MessageDigest
import java.security.PrivateKey
import java.security.PublicKey
import java.security.Signature
import java.security.interfaces.ECPublicKey
import java.security.spec.ECGenParameterSpec
import java.security.spec.PKCS8EncodedKeySpec
import java.security.spec.X509EncodedKeySpec
import java.util.Base64

val b64url: Base64.Encoder = Base64.getUrlEncoder().withoutPadding()

fun loadKeys(): Pair<PrivateKey, PublicKey> {
    val file = File("kk-key.p8")  // the PKCS#8 private key (keep it private); the public key is stored next to it
    val kf = KeyFactory.getInstance("EC")
    if (file.exists()) {
        val priv = kf.generatePrivate(PKCS8EncodedKeySpec(file.readBytes()))
        val pub = kf.generatePublic(X509EncodedKeySpec(File("kk-key.pub").readBytes()))
        return priv to pub
    }
    val gen = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }
    val pair = gen.generateKeyPair()
    file.writeBytes(pair.private.encoded)
    File("kk-key.pub").writeBytes(pair.public.encoded)
    return pair.private to pair.public
}

// The 65-byte X9.63 uncompressed point: 0x04 || X || Y, each coordinate padded to 32 bytes.
fun x963(pub: PublicKey): ByteArray {
    fun fixed(n: BigInteger): ByteArray {
        val b = n.toByteArray().dropWhile { it == 0.toByte() }.toByteArray()
        return ByteArray(32 - b.size) + b
    }
    val w = (pub as ECPublicKey).w
    return byteArrayOf(4) + fixed(w.affineX) + fixed(w.affineY)
}

// JCA signs to DER (SEQUENCE { INTEGER r, INTEGER s }); the server wants the raw 64 bytes r || s.
fun derToRaw(der: ByteArray): ByteArray {
    var i = 2                                  // skip the SEQUENCE header (a P-256 signature is under 128 bytes)
    fun integer(): ByteArray {
        val len = der[i + 1].toInt() and 0xff
        val v = der.copyOfRange(i + 2, i + 2 + len)
        i += 2 + len
        val t = v.dropWhile { it == 0.toByte() }.toByteArray()
        return ByteArray(32 - t.size) + t
    }
    return integer() + integer()
}

fun main(args: Array<String>) {
    val (priv, pub) = loadKeys()
    val point = x963(pub)
    val keyId = MessageDigest.getInstance("SHA-256").digest(point).joinToString("") { "%02x".format(it) }.take(16)
    fun sign(message: String): String {
        val s = Signature.getInstance("SHA256withECDSA").apply { initSign(priv); update(message.toByteArray()) }
        return b64url.encodeToString(derToRaw(s.sign()))
    }
    val http = HttpClient.newHttpClient()
    when (args.getOrNull(0)) {
        "pair" -> {
            val api = args[1].trimEnd('/')
            val token = args[2]
            val body = """{"token":"$token","name":"my service","platform":"android","publicKey":"${b64url.encodeToString(point)}","proof":"${sign("kk-pair-v1\n$keyId\n$token")}"}"""
            val request = HttpRequest.newBuilder(URI("$api/v1/pair")).header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(body)).build()
            val response = http.send(request, HttpResponse.BodyHandlers.ofString())
            println("${response.statusCode()} ${response.body()}")
        }
        "get" -> {
            val uri = URI(args[1])
            val ts = System.currentTimeMillis() / 1000
            val signature = sign("kk-pass-v1\n$keyId\n$ts\n${uri.host.lowercase()}")
            val request = HttpRequest.newBuilder(uri).header("X-KK-Pass", "v1.$keyId.$ts.$signature").GET().build()
            val response = http.send(request, HttpResponse.BodyHandlers.ofString())
            println("${response.statusCode()} ${response.body()}")
        }
        else -> System.err.println("usage: pair <api url> <token> | get <url>")
    }
}
```

```sh
kotlinc kkpass.kt -include-runtime -d kkpass.jar
java -jar kkpass.jar pair https://knock.example.com <token>
java -jar kkpass.jar get https://app.example.com/some/path
```

JCA signs to the DER encoding of the signature; the server wants the raw 64 bytes, which `derToRaw` makes.

## When it does not work

| Symptom | Likely cause |
|---|---|
| `403`, no body, and the app's history shows a `pass` entry | the pass failed. Check the next rows. |
| the clock | the time in the pass is more than 120 seconds old or 60 seconds ahead of the server: fix the client's clock (NTP) |
| the host | the host in the signed message is not the one the proxy reports (a port, an upper-case letter, a trailing dot, the name of the backend instead of the public name) or is not in the device's pass hosts (`knockknockie devices`) |
| the signature | DER instead of raw `r \|\| s`; base64 with padding or `+/` instead of base64url; a different message (a trailing newline, the wrong line order); SHA-256 not applied |
| the key | the key was not paired, or the device was removed |
| the proxy | it does not forward the pass header to the gate (see [proxies/other.md](proxies/other.md)) |
| `403` right away, `X-W: 1`, and no `pass` entry | the request never reached a gated host, or the host is outside `cookie_domain` |

The reason is deliberately not given in the response, so that a failed attempt tells an attacker nothing. The server log has the
`gate_bad_request` event for conflicting headers; for a refused pass look at the history entry and at the checks above.

## Security notes

- The key is the credential. Whoever holds it can pass the hosts you listed, until you remove the device. Keep it in a file
  with mode 0600 or in the platform's key store, one key per client.
- A pass observed on the wire can be replayed for the same host for about three minutes (the whole window above), and it is not bound
  to the method or the path of the request. Use https between client and proxy, which you do anyway, and keep the header away from
  your application (the examples strip it).
- Pass hosts are the narrowest scope the gate has: list only the hosts the client needs.
- Removing the device (`knockknockie devices remove`) ends the pass at once. If the removal answers with a storage error it is not done:
  fix the disk and repeat it.
- A client with a pass does not get a session and does not appear under "let in"; each request is checked on its own.
