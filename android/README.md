# Knockie for Android

Knockie is the approval app for [KnockKnockie](../README.md): when a browser knocks on your gate, Knockie shows the
application and host, the code and who is asking, and you let it in for a chosen time and scope or refuse it. Jetpack Compose, Material 3,
Kotlin, minimum Android 9 (API 28), English and Polish.

Licence: source-available under the [PolyForm Noncommercial License 1.0.0](../LICENSE.md): free at home and for other
noncommercial use, a paid licence for commercial use (see [COMMERCIAL.md](../COMMERCIAL.md)). It is not open source.

There is no account, no analytics, no crash reporting and no advertising id. The only network traffic is to the
servers you paired with (and Firebase Cloud Messaging if you build with push, see below).

## Build

You need a JDK (17 or newer; built and tested here with 21) and the Android SDK with **platform 37.1** (the current
AndroidX libraries ask to be compiled against it; the app itself targets API 36) and build tools 36.0.0 (Gradle
installs missing SDK components for you once the licences are accepted).

```sh
export ANDROID_HOME=$HOME/Android/Sdk      # or write sdk.dir=... to android/local.properties
cd android
./gradlew test assembleDebug               # unit tests + debug APK
```

The APK is `app/build/outputs/apk/debug/app-debug.apk`. Install it with `adb install`. **That is a debug build**: it is
debuggable, allows plain-HTTP servers and does not hide its content from screenshots. Do not use it as your everyday
approval app; build and sign a release (below).

A release build (R8 shrinking and obfuscation on, `app/proguard-rules.pro` keeps what is reached by name):

```sh
./gradlew assembleRelease                  # app/build/outputs/apk/release/app-release-unsigned.apk
```

### Versions this was built with

Gradle 9.9.4 (wrapper), Android Gradle Plugin 9.5.3, Kotlin 2.3.21, Compose BOM 2026.12.00, CameraX 1.7.0,
Biometric 1.4.0, WorkManager 2.12.0, kotlinx.serialization 1.11.0, ZXing core 3.5.4, Firebase BoM 35.3.0 (push builds only).
They live in `gradle/libs.versions.toml`.

### Debug builds may use plain HTTP

Release builds only talk HTTPS. Debug builds additionally allow plain `http://` addresses (see
`app/src/debug/res/xml/network_security_config.xml`) so you can try the app against a server on your local network.

## Your own application id

The application id of Togi Media's builds is `media.togi.knockknockie` (it is also the Kotlin namespace and package).
If you build and sign Knockie yourself under your own id, set it in **one** place, `gradle.properties`:

```properties
knockie.applicationId=com.example.knockie
```

or on the command line: `./gradlew assembleRelease -Pknockie.applicationId=com.example.knockie`. The Kotlin package
and the manifest do not depend on it (only the installed id changes). The version is `knockie.versionName` / `knockie.versionCode`, the same way.
If you use push, the Firebase app you register must have this application id.

## Signing a release

Create a keystore once and keep it (and its passwords) out of the repository:

```sh
keytool -genkeypair -v -keystore knockie-release.jks -alias knockie -keyalg RSA -keysize 4096 -validity 10000
```

Then give the build the details, either in `android/keystore.properties` (git-ignored)

```properties
storeFile=../knockie-release.jks
storePassword=...
keyAlias=knockie
keyPassword=...
```

or in the environment (`KNOCKIE_KEYSTORE`, `KNOCKIE_KEYSTORE_PASSWORD`, `KNOCKIE_KEY_ALIAS`, `KNOCKIE_KEY_PASSWORD`).
`./gradlew assembleRelease` then produces a signed `app-release.apk`; without them it produces
`app-release-unsigned.apk`. For the Play Store use `bundleRelease`.

## Push (optional)

Push is a **build-time switch**. Without `app/google-services.json` the app builds and runs without any Firebase code:
no notifications for new knocks, a quiet note on the device screen ("Not part of this build"), and knocks show up
live while the app is open. With the file, push is compiled in.

1. In the [Firebase console](https://console.firebase.google.com/) create a project and add an Android app with your
   application id (see above).
2. Download `google-services.json` and put it in `android/app/`. It is git-ignored; never commit it.
3. Give the server the matching service account (see `docs/apps.md`, "FCM").
4. Build as usual. The build log of `:app:processDebugGoogleServices` shows the plugin was applied.

How it works: the server sends **data-only** high-priority messages (`requestId`, `challenge`, `code`, `host`, `ip`,
`expiresAt`, `deviceId`, optional `title`, `body`, `server`). The app writes the notification itself on the channel
`knock`, because only then it can carry the two buttons:

* **Let in** lets the browser in for one hour. It opens a transparent screen that asks for the fingerprint, face or
  device credential first (Android 12+ also asks to unlock before it opens), and only then signs. The prompt names the
  host and shows the code and the address of the very knock being approved, so a prompt for some other knock looks
  different. It is an activity, not
  a broadcast, on purpose: another app that can press a notification's buttons (a notification listener, an
  accessibility service, a wearable companion) cannot approve without the person being asked. A phone with **no screen
  lock** cannot approve from the notification; it says so. If you cancel the prompt, the notification comes back.
* **Refuse** works from the lock screen (it can never let anyone in). It is a broadcast signed and posted in the
  background.
* Tapping the notification opens that request. The app's own notifications carry a secret token in their intent; the
  exported `MainActivity` honours a request to show a given knock first only with that token, so no other app can steer
  which knock is shown.
* The notification's title and its first line (host, code, address) are always written from the signed fields. The
  operator's own template text, if any, follows underneath. Keep `{host}` and `{code}` in server templates anyway.

Both buttons end in a WorkManager job that signs the decision from the push data and posts it. WorkManager rather than the
receiver alone because a receiver has a few seconds, while the phone may be offline for a moment: the job waits for
the network, survives the process being killed, retries with a back-off while the request is still open, and is
expedited so it starts at once. Pressing a button replaces a still-waiting decision for the same knock.

The push data carries the device id the server knows this phone by. It is the only thing that picks the key: a push that
does not match exactly one paired server (no device id with several servers paired, an unknown device id, or an address
that disagrees) is not shown and is never signed or posted anywhere, so one server cannot learn another's requests.

## The mark

The logo is a door ajar with two eyes in the dark doorway, the same blue in light and dark (frame `#0A7AFF`, door
`#0062E0` to `#3D9BFF`, doorway `#070B18`, eyes `#FFF4DC`). It lives in the app as one vector, `logo_mark.xml`: the
launcher icon's foreground (inside the safe zone), the monochrome layer for themed icons (`logo_mark_mono.xml`); the door
illustration inside the app is drawn from the same geometry and colours. Only the icon's background changes: white in light, black in dark (`ic_launcher_background`,
`values-night`). Square and round PNGs are the density-based fallbacks and the store icon. The notification's small icon
is the same door, frame and eyes in one colour (`ic_stat_knock`, the very geometry of `logo_mark`), with the logo's blue
as the notification accent.

## The screens

Material 3 throughout, edge to edge, with the phone's **dynamic colour** where it has it (Android 12+) and a blue
baseline scheme where it has not; light and dark follow the system. No custom palette: green and amber are used only for
"let in" and "waiting", red for refusing. Controls are the stock Material components with their default shapes, sizes
and type roles (`Button` for the one primary action of a screen, `FilledTonalButton`, `OutlinedButton` and `TextButton`
for the rest, `ListItem`, `Card`, `TopAppBar`, `ModalBottomSheet`, `AlertDialog`, chips, `LinearProgressIndicator`),
text uses only `MaterialTheme.typography` roles, margins are 16 dp. Behind every screen sits the surface colour with a
very faint wash of the logo's blue from the top-leading corner.

* **First launch**: a four-page introduction in one fixed layout: the picture, the title, one paragraph, the page dots
  and **one** primary button, all in the same place on every page; only the page content moves. It pages with the finger
  (`HorizontalPager`), the button advances with the same motion, and the pictures move a little slower than the text.
  The pages are "Decide who gets in" (the door, alive), "How it works" (someone knocks, your phone, you answer),
  notifications (the button asks for the permission, then moves on whatever the answer), and "Only you decide" (your
  face, fingerprint or screen lock). "Skip" is a quiet text item in the top corner. With animations turned off the
  pages cross-fade in place.
* **Pairing** uses the same frame: the picture, a title, a paragraph and a primary **Scan the QR code**; **Type the
  code** is a quiet item in the top corner that opens a screen of its own. The scanner is its own screen too; when the
  camera is not allowed it says so and links to the settings. A link that was scanned, pasted or opened asks you to
  agree in a **bottom sheet** (a `ModalBottomSheet`) before anything is sent: the mark, "Pair with <server>?", the
  address as the fact to check (a warning row when it is not https), what pairing grants, **Pair** pinned at the
  bottom and a quiet **Cancel**. The same sheet shows the progress, then turns into the success (the server's name and
  the key fingerprint to compare, **Done**), or shows what went wrong with **Try again**. It cannot be dismissed while
  pairing is under way.
* **Access**: one top app bar row with the server's name (tap it to switch or add one) and the settings button on the
  same row. Whoever is knocking is the hero (code, application, host and path, address, country, client, how often this
  address tried, "let in before"), several knocks are cards, and the browsers that are let in are list items. Pull to
  refresh. When nobody is knocking, the door ajar with its two eyes (drawn natively; the eyes blink and glance, the
  door breathes, all off when the phone has animations turned off) says so, with the time of the last knock and how
  many browsers are in when the server tells.
* **Session names**: open an active session in **Access** to give it a name, change it or clear it. The name is only on this phone, not sent to the server.
* **History**: switch to the second tab. It lists
  only what was **let in** by default; chips switch to **Refused** or **All**, and a field searches host, application,
  address, country, client and who decided. Rows open a detail screen.
* **Details** for a knock, a browser that is let in and an attempt show everything the server knows as labelled rows;
  tap a row to copy it. A field an older server does not send is simply absent. A browser's grants each show their
  own expiry and can be ended alone.
* **Taking a refusal back**: right after refusing, a Snackbar offers **Undo** for a few seconds. Later, a refusal whose
  block is still in force says "Blocked until ..." in the attempts list and on its detail screen, which has **Let them
  ask again**; Home lists the blocked addresses under "Refused, still blocked" with the same action. It is signed like a
  decision (`kk-undo-v1`, over the refused request's own challenge) but asks for no Face ID, because nothing is let in;
  the address can knock again at once, and the server's knock limits still apply. A refusal that was taken back says so,
  and by whom.
* **App icon**: the device screen has a choice of seven icons shown as a grid of previews with a check on the one in use:
  **Automatic** (the default: white background in light, black in dark), Light, Dark, and four colour variants (Blue,
  Graphite, Indigo, Orange) of the same mark, the same set as the iPhone app. Each is an `activity-alias` in the manifest
  with its own adaptive icon (and a monochrome layer); choosing one enables its alias and then disables the old one
  (`PackageManager`, `DONT_KILL_APP`), only when you choose. The launcher may refresh for a moment.
* **Haptics** on letting in and refusing, predictive back, and per-app language on Android 13+ (the device screen
  links to the system's language setting; English and Polish).

## Scope: what a "Let in" covers

Every request belongs to an *application* (the server's rules group hosts and paths into applications; one that matches
none is named like its host). The hero and the rows show the application's name above the host.

**Let in** uses the displayed duration and scope after device authentication. Each pairing starts at **one hour for
this application**. Tap the options row above the buttons to choose the scope (**Only this application** or **Everything**
behind the gate) and duration (15 minutes to 30 days) for this request. Save the choice as the new default only if
you want to use it for later knocks on this server.
Both are part of what the phone signs (`kk-decision-v1` carries the scope and the request's application id), so the
server can check them, and the biometric prompt repeats host, code, address, application and scope.

A browser's session is a set of *grants*, one per application or one for everything. The list of who is let in shows
every grant with its remaining time; with several grants one of them can be ended alone (**End access to ...**), or the
whole session, or all sessions. A refusal is always signed as scope `app`.

The notification's **Let in** lets in for one hour, for **this application only**, after the same biometric prompt. The
wire is in [`server/WIRE.md`](../server/WIRE.md).

## Pairing

Run `knockknockie pair` on the server. It prints a QR code, a `knockie://pair?u=<api url>&t=<code>` link and the code
to type. In the app:

* scan the QR code (CameraX; QR decoding by [ZXing core](https://github.com/zxing/zxing): a small pure-Java library
  with no Google Play services and no model download, so it works on phones without them),
* or open the link (the app registers `knockie://pair`),
* or type the server address and the code (the address field also accepts the whole link).

A scanned, opened or pasted link only fills in a confirmation ("Pair with knock.example.com?"): nothing is sent, and no
key is made, until you tap **Pair**. A confirmation that is on screen is not replaced by another link. After pairing the app checks that the key id the server enrolled is the one this phone made, and always shows the id it
computed from its own key. Several servers can be paired; each has its own key. The server address must be an
origin (`https://knock.example.com`), not a path.

## The device key

Every paired server gets its own EC P-256 key in the **Android Keystore**, in **StrongBox** when the phone has it and
otherwise in the trusted environment. It cannot be exported. The device screen says where it lives. Signatures are
converted from the DER the Keystore produces to the raw `r || s` the server expects, the public key is sent as an X9.63
point, and the key id is the first 16 hex characters of its SHA-256 (all pinned by `server/testdata/vectors.json`,
copied to `app/src/test/resources`).

Deliberately **not** set on the key (see "Security notes" for what that means): `setUnlockedDeviceRequired` and `setUserAuthenticationRequired`. Either would stop
a notification's **Refuse** from signing on a locked phone, and `setUnlockedDeviceRequired` would also break a decision
that is retried after the phone locked again. Presence is asked where it matters instead: before every **Let in** inside
the app a `BiometricPrompt` asks for a strong biometric or the device credential, with explicit confirmation (on Android
9 and 10, where that combination is unsupported, a weak biometric is accepted too), and the notification's **Let in**
asks the same before it signs. A phone with no screen lock cannot let anyone in, and says so. This is the same split as the iOS app.

Nothing is backed up or moved to another phone (`allowBackup=false`, empty data-extraction rules): the keys cannot
follow, so a restored list of servers would be dead. After a factory reset, pair again.

## Permissions

| Permission | Why |
|---|---|
| `INTERNET` | talk to your servers |
| `CAMERA` | scan the pairing QR code (optional: the app runs without a camera) |
| `POST_NOTIFICATIONS` | notifications for knocks (asked once, only in builds with push) |

Libraries add a few normal install-time permissions: `USE_BIOMETRIC` (BiometricPrompt), `ACCESS_NETWORK_STATE` and
`WAKE_LOCK` (WorkManager), `FOREGROUND_SERVICE` (WorkManager's expedited jobs on Android 9 to 11), and
`com.google.android.c2dm.permission.RECEIVE` with push. `RECEIVE_BOOT_COMPLETED` and `USE_FINGERPRINT` are removed.

## Security notes

What the app does about the usual local attacks, and what it cannot do. Read this before relying on it.

**Pairing.** The `knockie://pair` link (and the code in it) is a *bearer secret* valid for ten minutes, and any app on the
phone may register that scheme.

* Scan the QR code **inside Knockie**, not with the system camera; do not send the link through chats or the clipboard.
* If the app says the code was rejected right after you opened a link, someone else may have used it: run
  `knockknockie devices` and look.
* After every pairing compare the fingerprint on the device screen with the one `knockknockie devices` lists.

**Hardening in the app.** A server that answers `storage_error` (its disk failed) is told to the person as "could not
save, try again" and never counts as done: a session stays listed and an unpair leaves the phone paired. Taps are dropped while another app draws over Knockie. Release builds keep the content out of
screenshots and the app switcher. Every response is size-limited, and state reads are at least one second apart whatever the server's events do, so a
flood of knocks cannot use up the server's rate limit that "Let in", "Refuse" and "End" share. The signing clock follows the server's `Date` header
only after a `401`, and never by more than 15 minutes. A request whose signed fields contain a control character is not
signed. The default device name is make and model (the name a person gives a phone often contains their own); it can be
edited before pairing, and it is sent to every server you pair with.

**Residual risks.**

1. Presence is enforced by the app, not by the key. A rooted phone, or a debug build driven over adb, can sign approvals silently.
2. A notification's **Let in** asks for biometrics or the credential, but anyone who holds the *unlocked* phone and knows the
   credential, or the person themselves tricked by a fake knock, can approve. Compare the code with the visitor's screen.
3. **Refuse** works on a locked phone, so whoever holds it can refuse knocks and trigger the server's deny cool-down.
4. The device credential is an accepted fallback for the biometric. Android 9 and 10 also accept weak biometrics.
5. The pairing link or code is a bearer secret (above).
6. A paired server learns the phone's name, IP address and push token and can show arbitrary requests. Pair only with
   servers you run.
7. Lock-screen previews reveal host, code, address and browser. Hide sensitive notification content in the phone's
   settings if that matters.
8. Anyone can cause notifications by knocking.
9. Trust is the system certificate store, with no pinning. A TLS-terminating proxy or CDN in front of the API sees
   challenges but cannot forge decisions.
10. Keys may be software-only on phones without secure hardware (the device screen says which). There is no key
    attestation, so the server cannot tell.
11. Debug builds allow cleartext and are debuggable (see Build).
12. For a lost phone, run `knockknockie devices remove` on the server; keys cannot be wiped remotely.
13. Whoever holds the FCM service account of the server can raise notifications on phones whose token they know.
14. The app shows one host per request. Whether an approval opens other hosts under the same cookie domain is decided by
    the server; see the server's documentation.

## Supply chain

The wrapper pins the Gradle distribution by SHA-256 (`distributionSha256Sum`), and `gradle/verification-metadata.xml`
pins the checksum of every build and library dependency (including the push ones), so a changed artifact fails the
build. The checked-in `gradle-wrapper.jar` is the one Gradle 9.9.4 publishes
(`621008afc4f5d59357fcf06ffa644dd5aade5e091bdc363742710445f73cdaf8`); CI should validate it with the
`gradle/actions/wrapper-validation` action. After a version bump, regenerate the metadata:
`./gradlew --write-verification-metadata sha256 test assembleDebug assembleRelease lintDebug` (with a
`google-services.json` present once, so the Firebase artifacts are recorded, then delete it).

## Tests

`./gradlew test` runs JVM unit tests (no device needed):

* the message builders and signatures against the server's `vectors.json` (every decision scope, the application id, the
  end-one-grant message, high-`s` signatures and the published dots), DER ↔ raw conversion, base64url, the canonical API request string and the `X-KK-Auth` header,
* the signed client against a real local HTTP server that verifies the signature as the real server does (clock-skew
  retry, event stream, pairing, error mapping),
* wire decoding (applications, scopes, grants, unknown values, unreadable elements, nulls), the SSE reader, pairing links and addresses,
* the view models with a fake server: reading, deciding with presence, refusing, ending one or all, live updates and
  reconnects, pairing and unpairing, push registration, the notification responder.

Compose previews exist for every state of every screen (`app/src/main/kotlin/media/togi/knockknockie/ui/Previews.kt`):
the home screen as a whole, loading, failed, nobody, nobody waiting, one knock (also of a named application), several, focused, the scope and duration
choice (only this application, everything, a long application name), sessions with several grants, deciding, failed decision, settled, expired,
offline, viewer-only, sessions, the History tab (let in, refused, all, search, empty), the detail screens, the introduction page by page, the device
screen, pairing and its success, in light, dark and Polish at a large font scale. Open the
file in Android Studio.

## Layout

```
app/src/main/kotlin/media/togi/knockknockie/
  crypto/   Keystore key, DER↔raw, message builders
  api/      wire models, signed HTTP client, SSE reader
  data/     paired servers, pairing links and addresses
  model/    view models, decisions, push responder (no Android UI types: JVM-testable)
  push/     notifications, WorkManager job, receiver
  ui/       Compose screens, QR scanner, previews
app/src/push/    FCM service and token (compiled only with google-services.json)
app/src/nopush/  the same API without Firebase
app/src/debug/   cleartext allowed (debug builds only)
```
