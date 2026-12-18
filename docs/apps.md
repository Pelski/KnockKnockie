# The apps: building, signing, push and pairing

Knockie is the approval app. There is one for iPhone and one for Android, written natively, with no account, no analytics and
no third-party SDK beyond what push needs on Android. The project does not distribute binaries through an app store:
notifications are delivered through credentials that belong to whoever signs the app (an Apple key, a Firebase project), so you
build the app under your own bundle or application id. The unsigned artifacts of a release (an iOS archive, an Android APK)
are a convenience for that; see [releasing.md](releasing.md).

Without push credentials the app still works: it shows knocks while it is open and on every refresh. Push is what makes it a
doorbell.

The app READMEs have the full build details: [ios/README.md](../ios/README.md) and
[android/README.md](../android/README.md). This page is the path from a clean checkout to a paired phone with
notifications.

## What you need to decide first

| | iPhone | Android |
|---|---|---|
| Identity | a bundle id you own, for example `com.example.knockie` | an application id, for example `com.example.knockie` |
| Signing | an Apple developer team (a paid membership is required for push) | a keystore you create (for a release build) |
| Push | an APNs authentication key (`.p8`) | a Firebase project and its service account |
| Server settings | `apns_key`, `apns_key_id`, `apns_team_id`, `apns_bundle_id` | `fcm_service_account` |
| Minimum OS | iOS 18 | Android 9 (API 28) |

You can use one of them or both. Several phones, of either kind, can be paired with one server, and one phone can be paired
with several servers.

## iPhone

You need a Mac with Xcode 26 or newer and [XcodeGen](https://github.com/yonaskolb/XcodeGen) (`brew install xcodegen`).

### 1. Set your identity in one place

`ios/Config/Signing.xcconfig` holds the defaults (the bundle id `media.togi.knockknockie`, which is the licensor's, and an empty team). Do not
edit it; create the git-ignored `ios/Config/Signing.local.xcconfig` next to it:

```
PRODUCT_BUNDLE_IDENTIFIER = com.example.knockie
DEVELOPMENT_TEAM = ABCDE12345
```

`DEVELOPMENT_TEAM` is your ten-character team id (developer.apple.com, Membership details).

### 2. Generate the project and build

```sh
cd ios
xcodegen generate
open Knockie.xcodeproj
```

The Xcode project is generated from `project.yml` and not committed. Choose your iPhone as the run destination and run. With
automatic signing Xcode creates the App ID and the provisioning profile, including the Push Notifications capability (the
entitlement `aps-environment` is already in `ios/Knockie/Knockie.entitlements`; Xcode turns it into `production` when you
archive for TestFlight or the App Store).

From the command line, without signing (this is what continuous integration does):

```sh
xcodebuild -project Knockie.xcodeproj -scheme Knockie \
  -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build
```

The package that holds all the logic can be tested on the Mac without a simulator:

```sh
cd ios/Packages/KnockieKit && swift test
```

A free personal team cannot create the Push Notifications capability. If you only want to try the app with such a team, the
README of the app states that without the capability it builds and runs, registers no push token and shows requests when
opened; you may have to remove the entitlement from `Knockie.entitlements` for signing to succeed (this combination was not
tested).

To distribute to your own devices use Xcode's Archive, then TestFlight or an Ad Hoc export under your own team.

### 3. Create an APNs key and give it to the server

1. In the Apple developer portal open *Certificates, Identifiers and Profiles*, *Keys*, and create a key with *Apple Push
   Notifications service (APNs)* enabled. Download the `AuthKey_<KEYID>.p8` file; Apple lets you download it once.
2. Note the **key id** (ten characters, also in the file name), your **team id**, and the **bundle id** from step 1.
3. Give them to the server, **either in the console** (the setup guide's *Get notified* step: upload or paste the `.p8`, type the key id, team id and bundle id, choose the environment, then
   **Send a test notification** to see Apple's real answer; [console.md](console.md#the-setup-guide)), **or in the configuration**. Options in the configuration or environment win over what the console
   holds. The key is a multi-line PEM, so for the configuration use a file:

   ```sh
   KNOCKKNOCKIE_APNS_KEY_FILE=/run/secrets/apns.p8
   KNOCKKNOCKIE_APNS_KEY_ID=ABC123DEFG
   KNOCKKNOCKIE_APNS_TEAM_ID=ABCDE12345
   KNOCKKNOCKIE_APNS_BUNDLE_ID=com.example.knockie
   ```

   or in the JSON file: `"apns_key_file": "/run/secrets/apns.p8"`, `"apns_key_id"`, `"apns_team_id"`, `"apns_bundle_id"`. With
   docker compose, mount the file and set the variable on the `knockknockie` service:

   ```yaml
       volumes:
         - ./AuthKey_ABC123DEFG.p8:/run/secrets/apns.p8:ro
       environment:
         KNOCKKNOCKIE_APNS_KEY_FILE: /run/secrets/apns.p8
   ```

   (The example compose files pass an empty `KNOCKKNOCKIE_APNS_KEY` from `.env`; an empty value counts as not set, so the
   `_FILE` variable takes effect.) All four values are needed, or none; `config check` says so, and also rejects a key that is
   not a PKCS#8 P-256 PEM.

The bundle id and team id must be the ones the app was signed with; a mismatch is the usual reason a push does not arrive.

**Sandbox and production.** An app run from Xcode gets a *sandbox* token, an archived (TestFlight, App Store, Ad Hoc) app a
*production* token. The app reads which one it has from its provisioning profile and tells the server when it registers; the
server then uses the matching APNs endpoint. `apns_environment` (default `production`) is only the fallback for a registration
that does not say.

## Android

You need a JDK 17 or newer (21 was used), and the Android SDK with **platform 37.1** and build tools 36.0.0 (the current
AndroidX libraries require compiling against 37.1; the app targets API 36). Gradle installs missing SDK components once the
licences are accepted.

### 1. Set your application id

In `android/gradle.properties`:

```properties
knockie.applicationId=com.example.knockie
```

or on the command line: `./gradlew assembleRelease -Pknockie.applicationId=com.example.knockie`. The version is
`knockie.versionName` and `knockie.versionCode` in the same way. The Kotlin package and the manifest do not depend on the id.

### 2. Build

```sh
export ANDROID_HOME=$HOME/Android/Sdk        # or write sdk.dir=... to android/local.properties
cd android
./gradlew test assembleDebug                 # unit tests and app/build/outputs/apk/debug/app-debug.apk
adb install app/build/outputs/apk/debug/app-debug.apk
```

That is a **debug** build: it accepts plain `http://` server addresses (to try the app against a server on your local network) and is
debuggable, which means a computer connected with `adb` can drive it. Use it to try things out; for the phone you carry, build and
sign a release (next step), which talks HTTPS only, is not debuggable and keeps its content out of screenshots and the app
switcher.

### 3. Sign a release

```sh
keytool -genkeypair -v -keystore knockie-release.jks -alias knockie -keyalg RSA -keysize 4096 -validity 10000
```

Keep the keystore and its passwords out of the repository (`*.jks` and `keystore.properties` are git-ignored). Give the build the
details in `android/keystore.properties`:

```properties
storeFile=../knockie-release.jks
storePassword=...
keyAlias=knockie
keyPassword=...
```

or in the environment: `KNOCKIE_KEYSTORE`, `KNOCKIE_KEYSTORE_PASSWORD`, `KNOCKIE_KEY_ALIAS`, `KNOCKIE_KEY_PASSWORD`. Then
`./gradlew assembleRelease` produces a signed `app/build/outputs/apk/release/app-release.apk` (without the details:
`app-release-unsigned.apk`). Use `bundleRelease` for the Play Store.

### 4. FCM, for push

Push on Android is a build-time switch. Without `android/app/google-services.json` the app contains no Firebase code at all and
shows knocks only while it is open.

1. In the [Firebase console](https://console.firebase.google.com/) create a project and add an Android app with **your
   application id**.
2. Download `google-services.json` and put it in `android/app/` (it is git-ignored; never commit it). Build again: the build log
   of `:app:processDebugGoogleServices` shows that the plugin was applied.
3. Give the server a service account that may send messages. In the project settings, *Service accounts*, generate a new private
   key (a JSON file). Make sure the *Firebase Cloud Messaging API (V1)* is enabled for the project. Then:

   ```sh
   KNOCKKNOCKIE_FCM_SERVICE_ACCOUNT_FILE=/run/secrets/fcm.json
   ```

   or `"fcm_service_account_file"` in the JSON file, or the whole JSON in `KNOCKKNOCKIE_FCM_SERVICE_ACCOUNT`. With docker
   compose, mount the file as for APNs above. The server needs `project_id`, `client_email` and `private_key` from it. Or upload the JSON in the console's setup guide
   (*Get notified*), which validates it (its `token_uri` must be exactly `https://oauth2.googleapis.com/token`) and offers a test notification; configuration options win over the console.

The server sends data-only, high-priority messages; the app builds the notification itself, which is how it can carry the two
buttons. The project id of the service account must be the Firebase project the app was built for, or the server's messages do
not reach the app.

## Push without Apple or Google: webhooks

For any other way of telling yourself (a chat message, a pager, a home-automation scene) the server calls a URL for every event: a visitor knocks,
a request is decided, a session starts. Webhooks are created at runtime in the console, with `knockknockie webhooks add --url …`, or through the API, and
are signed. They tell you; they cannot approve. See [webhooks.md](webhooks.md) for the events, the payloads, how to verify the signature (with code) and
the retries, and [integrations.md](integrations.md) for building your own approval client on top of them.

## Pairing

On the server:

```sh
knockknockie pair                                     # a phone that can approve
knockknockie pair --name "My phone"                   # name it for `knockknockie devices`
knockknockie pair --no-approve                        # a phone that can only look
knockknockie pair --no-approve --pass-host api.example.com   # a client for the pass header, see own-clients.md
knockknockie pair --no-wait                           # print the link and return at once
```

(In docker compose: `docker compose exec knockknockie /knockknockie pair`; as a service user: see
[install.md](install.md). The console's *Devices* screen makes the same pairing code and shows it as a QR code in the browser, and
`POST /api/v1/pairings` does it for software; the fingerprint check below applies to all of them.) The output is:

```
Pairing link (one use, valid until 22:41):

  knockie://pair?u=https%3A%2F%2Fknock.example.com&t=7XW4QDT1DGN4R2DZYRYW3V2WA4

<a QR code, when the command runs in a terminal>

Or in the app choose "Enter code" and type:

  Server  https://knock.example.com
  Code    7XW4-QDT1-DGN4-R2DZ-YRYW-3V2W-A4

Waiting for the app to pair (Ctrl-C to stop waiting; the link stays valid until it expires)...
```

and, once a phone has paired,

```
Paired: "Pixel 9" (android), can approve
  Key fingerprint  974864f0 ba07c97d
  Compare it with the fingerprint on the phone (Settings > this server); if it differs, remove it: knockknockie devices remove <id>
```

`pair` waits by default, exits with status 1 if the link expires unused and 130 if you press Ctrl-C. **Compare the fingerprint it
prints with the one on the phone's device screen.** If they differ, someone else used the link first and enrolled their own key:
remove that device and start again.

In the app: scan the QR code **inside Knockie**, or paste the link, or type the server address and the code. Whatever comes from
the camera or the clipboard is shown as "Pair with knock.example.com?" before anything is sent; read the name. Do not scan the
code with the system camera or open the link from a chat: another app on the phone can register the `knockie://` scheme and
read a link that is opened outside Knockie. Knockie creates a new P-256 key for that server in the Secure Enclave on an iPhone
or the Android Keystore (StrongBox where available, possibly software-only). It proves possession of the key with the
pairing token and signs every later request. Private keys are not backed up, so a restored or replaced phone
must be paired again.

Things to know:

- **The code is the whole token.** The typed code is not a short PIN: it is the 128-bit pairing token in a typable alphabet
  (26 characters, shown in groups of four). It is case-insensitive and hyphens and spaces are ignored. A short code could not be
  both easy to type and safe against guessing.
- **One use, ten minutes.** A token works once and expires after `pair_ttl` (10 minutes). Tokens are kept in memory: restarting
  the server invalidates tokens not yet used.
- **Guessing is limited.** Five failed attempts per address per hour (`pair_attempts`, `pair_window`), counted on the API
  listener. Behind a proxy the address comes from `api_client_ip_header`; if it is not set, every phone is "one address".
- **The server address** in a link or typed must be an `https` origin without a path. Plain `http` is accepted only in debug builds (the
  iPhone app additionally only for loopback, and App Transport Security needs a local exception to allow it; see `ios/README.md`);
  release builds of both apps speak https only, with plain ASCII host names (international names as `xn--...`).
- **The name** given with `--name` wins over the name the phone sends; otherwise the phone's own name is used.
- **The link is a bearer secret.** Whoever completes the pairing first gets a phone that can approve (unless you used
  `--no-approve`), and the token travels to the API URL, so anyone who terminates TLS in front of the API can see it too. It is
  good for ten minutes and one use; do not send it through a chat or mail. A rejected code may have expired or already been
  used, including when the server registered your phone but the response was lost. Check Devices, remove any registration
  you cannot verify and create a fresh pairing link.
- `knockknockie devices` lists paired devices (id, name, platform, key fingerprint, may approve, pass hosts, push provider, last
  seen) and `knockknockie devices remove <id>` unpairs one, **revokes that device's grants** and withdraws its approvals
  not yet collected; the id may be shortened to a unique prefix. The phone can also unpair itself
  from its device screen.
- The limit is `max_devices` (default 20).

## Using the app

### What it looks like

The screenshots use made-up data. They show iPhone; the Android app has the same tabs and screens.

| Access | Several knocks | History | A session | Settings |
|---|---|---|---|---|
| <img src="assets/screenshots/ios-access.png" alt="A knock: code 47, dots, browser and address, Refuse and Let In" width="170"> | <img src="assets/screenshots/ios-knocking.png" alt="Three knocks waiting, each with what Let In will do" width="170"> | <img src="assets/screenshots/ios-history.png" alt="History with Let in, Refused and All filters" width="170"> | <img src="assets/screenshots/ios-session.png" alt="A browser that is in: its name, address and grants" width="170"> | <img src="assets/screenshots/ios-settings.png" alt="Settings: key fingerprint, server, app icon, pairing" width="170"> |

- **First launch:** a short introduction (what the app is, pairing, notifications asked in context, Face ID), skipped for good once a server is paired; the pairing screen says what to do on the
  server ("open your console, Devices, Pair a phone") and shows the server's name and the fingerprint to compare. Empty states say what will happen when somebody knocks.
- **Access** shows the application, host and path. Compare the code and dot pattern with the visitor's screen before
  approving. The bar shows the time left. Tap the browser and address row for details. An address can be shared by
  a network or a VPN. An earlier approval from the same address does not identify the person asking now.
  Several waiting requests are compact rows. Below: who is let in now (end one, or end all).
- In **Access**, open a browser session to name it, for example *Anna's laptop*. Edit or clear the name there.
  It is local to this phone and pairing, not sent to the server. It identifies the session, not a person. A new session starts unnamed.
- **History** is the second tab. **By default it lists only the attempts that were let in**; *Refused* and *All* are one tap away, and a search
  finds hosts, addresses, applications and who decided. Every row, and every session, opens a detail view with everything the server knows (times, host and path, address, country, client, who approved and for how long, the
  scope, the last request and the count of requests of a session; the last path is shown as the site sent it, so a site with secret tokens in its URLs shows them there, see [security.md](security.md)). Fields an older server does not send are simply absent.
- The apps use the system's own look: system colours with the default blue as the accent (on Android Material 3 with dynamic colour where the phone has it), light and dark follow the phone, English and Polish.
- **Let in** uses the settings shown on screen, initially **one hour for this application**. You still authenticate
  with Face ID, fingerprint or the device credential (Android 9 and 10 also accept weak biometrics). **Refuse** does not ask.
- **The options button** shows the duration and scope. Choose 15 minutes, 1, 3, 8 or 24 hours, or 3, 7, 14 or 30 days.
  The server raises or lowers the requested time to fit `min_session` and `max_session`, and the app tells you when the
  time it gave differs from the one you chose. Keep *Only this application*
  for the narrowest grant. By default this is one host, but [apps](rules.md#apps) can group hosts or paths, and any
  live grant also opens [shared apps](rules.md#shared-apps). *Everything* covers every gated app under the cookie domain.
  A `block` rule still wins. *Only from this address* makes the browser's session work only from the address it knocked
  from (for IPv6, its /64): a copied cookie, or the same browser on another network, is turned away and the session ends.
  When the server binds every session to the address anyway, the switch is on and cannot be turned off. The choice is for this request unless you explicitly save it for future knocks on this
  paired server. It does not change the notification buttons.
- Check that the code in the app matches the dots on the visitor's screen before you let anyone in. That is the point of the
  code: it ties the request you see to the browser in front of the person who pressed.
- A notification has two actions: **Let in** (one hour, this app only) and **Refuse**. Tapping it opens the request. On the iPhone **Let in**
  needs only an unlocked phone that has a passcode; on Android it opens the biometric prompt first (and is refused on a phone
  without a screen lock). **Refuse** works on a locked phone. The notification's title and text come from the server's templates and
  are not signed: keep `{host}` and `{code}` in `push_title` and `push_body`, and compare the code with the visitor's page. (The
  Android app writes the host, code and address from the signed fields above the server's text.) A notification action is
  answered only by the server whose device id the push names.
- While the app is open it follows the server over an event stream; it also refreshes whenever it opens. A new request, a decision
  or a session change reaches it at once; a new line of refused attempts in the history is announced at most every five seconds (it may
  take five to seven), and the apps themselves read the state at most once per second (Android) or once per two seconds (iPhone), so
  a flood of refused attempts cannot use up the API's rate limit.
- When the server answers `storage_error` (it could not write its state), the app says "The server could not save this. Try again." and
  keeps the local session, request or pairing. Treat a failed "End session" or "Unpair" as incomplete and
  [verify the server state after repairing storage](operations.md#revoking-and-when-it-fails).
- Sessions list their grants (one per app, or "everything") under "Let in now"; you can end the whole session or one grant.
- The device screen shows the key's fingerprint, the server, whether the phone may approve, and an unpair button.
- The app talks only to the servers you paired it with. It has no key attestation and no certificate pinning; see
  [security.md](security.md) for what that means.

If the phone's clock is far off, the server answers `401` and the app reports that the server does not recognise the phone
(the Android app retries once using the server's clock). Set the clock automatically.

## Updating the apps

The server and the apps agree on a wire contract (keys, signatures, JSON), pinned by `server/testdata/vectors.json`, which each
app tests against. Update the server first, then the apps; [CHANGELOG.md](../CHANGELOG.md) says when the contract changes.
