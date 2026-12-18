# Knockie for iPhone

The iOS app of [KnockKnockie](../README.md): it pairs with your server, shows who is knocking and lets them in (or not). SwiftUI, iOS 18+, no third-party
dependencies, no account, no analytics.

Knockie is source-available, not open source: it is licensed under the [PolyForm Noncommercial License 1.0.0](../LICENSE.md), and commercial use needs a paid
licence (see [COMMERCIAL.md](../COMMERCIAL.md)).

```
ios/
  project.yml                 XcodeGen project (the .xcodeproj is generated, not committed)
  Config/Signing.xcconfig     bundle id and team: the one place you set who you are
  Knockie/                    the app: screens, system glue (camera, Face ID, notifications), demo mode
  Packages/KnockieKit/        everything that is logic, as a Swift package: keys, messages, API client, pairing, models, notification action
```

## Build

You need Xcode 26 or newer (the app uses iOS 26 SDK APIs behind availability checks; it still runs on iOS 18) and
[XcodeGen](https://github.com/yonaskolb/XcodeGen) (`brew install xcodegen`).

```sh
cd ios
xcodegen generate
open Knockie.xcodeproj
```

Run the package tests (no simulator needed, they run on the Mac):

```sh
cd ios/Packages/KnockieKit
swift build && swift test
```

Drive the app on a simulator the way a person would (the attempts sheet between its heights, a row and back, search with the keyboard, the "Let in" choice, the
confirmations); it uses demo mode, so it needs no server:

```sh
xcodebuild test -project Knockie.xcodeproj -scheme Knockie -destination 'platform=iOS Simulator,name=iPhone 17 Pro' \
  -derivedDataPath /tmp/knockie-dd CODE_SIGNING_ALLOWED=NO
```

Build for a simulator from the command line:

```sh
xcodebuild -project Knockie.xcodeproj -scheme Knockie \
  -destination 'platform=iOS Simulator,name=iPhone 17 Pro' \
  -derivedDataPath /tmp/knockie-dd CODE_SIGNING_ALLOWED=NO build
```

## Bundle id and signing team

Both are set in one file, `Config/Signing.xcconfig`:

| Setting | Default | What to put there |
|---|---|---|
| `PRODUCT_BUNDLE_IDENTIFIER` | `media.togi.knockknockie` (the publisher's id, Togi Media) | an id you own, e.g. `com.example.knockie`; you cannot sign a build with the default unless you are the publisher |
| `DEVELOPMENT_TEAM` | empty | your Apple developer team id (ten characters) |

To keep your values out of version control, create `Config/Signing.local.xcconfig` (it is git-ignored and included by the file above):

```
PRODUCT_BUNDLE_IDENTIFIER = com.example.knockie
DEVELOPMENT_TEAM = ABCDE12345
```

Then run `xcodegen generate` again. The same id and team go into the server's APNs settings (`apns_bundle_id`, `apns_team_id`, see
[docs/apps.md](../docs/apps.md)); a mismatch is the usual reason a push does not arrive.

## Push notifications (APNs)

Notifications need the *Push Notifications* capability, which only a paid developer account can grant. The entitlement is already in
`Knockie/Knockie.entitlements` (`aps-environment`, `development`; Xcode turns it into `production` when you archive for TestFlight or the App Store).

1. Set your bundle id and team as above; Xcode's automatic signing creates the App ID and the provisioning profile with the capability.
2. In the Apple developer portal create an APNs key (Keys, "Apple Push Notifications service"); give the `.p8`, its key id and your team id to the server.
3. The app registers its token with every paired server (`PUT /v1/push`), saying whether it is a `sandbox` (development-signed) or `production` token. It reads that
   from the provisioning profile it was signed with, so the same build logic works for Xcode runs, ad-hoc builds and TestFlight.

Without the capability the app still builds and runs; it then does not register for push and shows requests when it is opened.

## Pairing

On the server run `knockknockie pair`. It prints a QR code, a `knockie://pair?u=<api url>&t=<token>` link and a short code. In the app:

- **Scan** the QR code (the camera permission is asked the first time), or
- **paste** the link, or open it on the phone (the app asks before it pairs), or
- **type** the server address and the short code.

The app makes a new P-256 key for that server (in the Secure Enclave on a device; a software key in the keychain on the simulator, which has no
Enclave), proves it holds it with the token, and from then on signs every request. Several servers can be paired; each has its own key. The device screen
(the key icon) shows the key's fingerprint, what the server allows this phone to do, and unpairs it.

## Using it

- **First launch:** three short pages (what Knockie is, why it asks for notifications, why it asks for Face ID), each skippable, then the pairing screen with what to do on the server
  ("open your console, Devices, Pair a phone, scan"). After pairing you see the server's name and the key's fingerprint to compare with the console.
- **Home:** whoever is knocking now fills the screen: application (with its id when that says more than its name), host and path, the code (large, and as dots), address and
  country, browser, how often that address knocked today and whether it was let in before (when the server says), the time left, and two answers. Several knocks are rows: tap
  for details, swipe to answer, hold for more. Below: the browsers that are in now, each with its grants and when they end; tap for everything the server knows, swipe to end.
- **Attempts:** the history is a sheet at the bottom of the screen. At rest it shows a handle, its title and a count; pull it up for the list. By default it lists only the
  browsers that were let in; *Refused* and *All* are one tap away, and the search finds hosts, addresses, applications, countries, browsers and who decided. Every row opens
  its details.
- **Letting in** needs Face ID or the passcode first. *Let in* opens a short sheet that keeps the application, host and code in front of you and asks two things: how far the approval
  goes (**only this application**, the default, or **everything** behind the gate) and for how long (15 minutes to 30 days). The notification's *Let in* action (the phone must be
  unlocked) lets in for one hour, for this application only, and *Refuse* refuses; both answer without opening the app.
- **Look:** system components and system colours only; the accent is the system blue, and light and dark mode both follow the phone. English and Polish.

## Taking back a refusal

A refusal blocks the refused address from asking again for a while. Right after refusing, an **Undo** banner rests above the attempts sheet for a few seconds. Later the refusal is listed under **Refused, still blocked** on the home screen and in the attempts (swipe, or open it) with **Let Them Ask Again**. Both send `kk-undo-v1` over the refused request's challenge (`POST /v1/undo`); nothing is let in, so no Face ID is asked.

## App icon

The device screen (the key button) has an **App Icon** list: *Automatic* (the default; the primary icon, which iOS shows in its light or dark version by the system appearance) and six that stay as they are: Light, Dark, Blue, Graphite, Indigo and Orange. They are alternate icon sets in `Assets.xcassets` (`AppIcon-<Name>`; `ASSETCATALOG_COMPILER_INCLUDE_ALL_APPICON_ASSETS` puts them into the app) and the icon changes only when a row is tapped. The coloured ones are the logo's geometry with other colours; their vector sources are in `Design/AppIconVariants`.

## Demo mode

In **debug builds only** (a release build ignores the argument), launch with `-KnockieDemo <scenario>` to see every state with an in-memory key and a fake server, with no network and no keychain:
`onboarding` (with `-KnockiePage 0|1|2`), `pairing`, `paired`, `one`, `several`, `sessions`, `empty`, `offline`, `device`, `scope` (the choice of scope and duration open), `attempts`, `attemptsAll`, `attemptsEmpty`, `knockDetail`, `sessionDetail`, `entryDetail`, `servers`, `watcher`. In Xcode: *Edit Scheme, Run, Arguments*. From the command line:

```sh
xcrun simctl launch booted media.togi.knockknockie -KnockieDemo several
xcrun simctl ui booted appearance dark
xcrun simctl ui booted content_size accessibility-extra-extra-extra-large
```

## Languages

English (base) and Polish, in `Knockie/Localizable.xcstrings` and `Knockie/InfoPlist.xcstrings`. Text that comes from the server (the notification's
title and body) is whatever the operator configured there.

## Security notes

What the app does, and what you have to know to use it safely.

- **Keys.** One P-256 key per paired server, made only while pairing. On a device it lives in the Secure Enclave (not exportable, readable after the first
  unlock, this device only, not in backups). Software keys exist on the simulator only; on a device without an enclave pairing fails. If a key cannot be
  loaded the app says so and the server must be paired again; it never makes a replacement key behind your back.
- **Presence.** Letting someone in asks for Face ID or the passcode first. From a notification, *Let in* works only on an unlocked phone that has a passcode
  (without one it opens the app, where the decision is refused for the same reason); *Refuse* works on a locked phone. The check is made by the app, not by the
  key: on a jailbroken phone anything can sign.
- **Pairing is a bearer secret.** The pairing link, QR code and short code are valid for ten minutes and let whoever uses them first enrol a key as an
  approver. Another app can claim the `knockie://` scheme and see a link that is opened outside Knockie. So: scan the QR code *inside Knockie*; do not send the
  link through chats, mail or the clipboard; if the app says "code rejected" right after you opened a link, somebody else has used it; after every pairing
  compare the fingerprint on the device screen with the one `knockknockie devices` prints for the new device. Whatever comes from the camera or the clipboard
  is shown as "Pair with <server>?" before anything is sent; look at the name.
- **Addresses.** Only `https` servers, with plain ASCII host names (write international names as `xn--…`). Plain `http` to the loopback is accepted in debug
  builds and in tests only, and App Transport Security has no exceptions, so to try a server on `http://127.0.0.1` add `NSAllowsLocalNetworking` to a local
  debug copy of `Info.plist`; never to a build you ship. No pinning: the system trust store decides, so a TLS-terminating proxy or CDN in front of the API sees
  challenges but cannot forge a decision.
- **The notification text is the server's.** The title and body come from the server's templates and are not covered by the signature; the decision covers the
  host, address and code in the payload, which the app shows only after you open it. Keep `{host}` and `{code}` in `push_title` and `push_body`, and compare the
  code with the visitor's page. A notification action is answered only by the server whose `deviceId` the push names; any other push is opened in the app.
- **Lock screen.** A notification shows host, code, address and browser while the phone is locked. Turn previews off in iOS Settings if that matters to you.
- **Limits.** Responses over 4 MiB and event-stream lines over 16 KiB are refused, and a flood of events causes at most one signed read every two seconds.
- **Not hidden.** The app does not blank its screen in the app switcher or in screenshots.
- **A paired server** learns this phone's name, its address and its push token, and can show arbitrary requests. Pair only with servers you run.
- **Lost phone.** Keys cannot be wiped remotely: run `knockknockie devices remove <id>` on the server.

## Privacy

The app talks only to the servers you pair it with. It has no account, no analytics and no third-party code. The keys never leave the phone; the list of
servers is a file in the app's own storage, excluded from backups (the keys are not in them either, so a restored phone has to be paired again).
