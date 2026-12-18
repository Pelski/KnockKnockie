# Releasing

## First publication

1. Before the first push, check the destination, author and committer addresses in the entire history, not just the current
   files. Review `git log --all --format='%h %an <%ae> %cn <%ce>'` and `gitleaks git --log-opts=--all --redact .` locally.
   Review matches against the examples and test vectors. Rotate any real credentials before removing them from history.
   Check the clone, advisory and release URLs and GHCR owner against the intended repository.
2. Enable GitHub Actions with read-only default token permissions. No additional secrets are needed for GHCR.
   Protect `main` and restrict creation, updates and deletion of version tags (`2*`) to release maintainers. A commit on
   `main` is published as `:main` and `:main-<sha>` only after CI passed for that commit; a pull request only builds the
   image with read-only permissions. Manual image publication is limited to `main` and validated version tags.
   Dependabot (`.github/dependabot.yml`) opens weekly pull requests for the pinned actions and the Dockerfile's base images.
3. Enable *private vulnerability reporting* (Settings, Code security) so that `SECURITY.md` works. Enable secret scanning
   and push protection where available. Push `main` and confirm all CI jobs pass before tagging.
4. Put the first changelog section in order (below) and push a tag. `image.yml` publishes the image on the tag.
5. The first push of a package to GHCR creates it **private**. Open the package settings and make it public, and link it to the
   repository, otherwise `docker compose pull` fails for everyone else.
6. Check a release the way a user would ([Verifying a release](#verifying-a-release)).

## Cutting a release

Tags use `YYYY.M.N`: year, month without leading zeros and a revision starting at zero each month.
For example, `2026.12.0`, `2026.12.1`, then `2027.1.0`, with no `v` prefix. Pre-releases add a suffix such as `-rc.1`.
Both publishing workflows check the tag and changelog. Preview the notes with `bash .github/release-notes.sh 2026.12.0`.

1. Make sure `main` is green: `.github/workflows/ci.yml` passed, and the checks listed in [CONTRIBUTING.md](../CONTRIBUTING.md)
   pass locally if you changed anything the CI cannot cover (real devices, real push).
2. Update `CHANGELOG.md`: rename `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD`, add an empty `## [Unreleased]` above it, and update the
   links at the bottom. The release workflow takes the notes from the section of that exact version and fails without one.
3. Optional: the app version defaults (`MARKETING_VERSION` in `ios/project.yml`, `knockie.versionName` fallback in
   `android/app/build.gradle.kts`). The release workflow overrides both from the tag, so the defaults only matter for local builds.
4. Commit, then tag and push:

   ```sh
   git tag -a X.Y.Z -m "X.Y.Z"
   git push origin main X.Y.Z
   ```

5. Two workflows run on the tag:
   - **`release.yml`**: checks the tag and extracts the notes, runs the server tests, builds the binaries for linux and darwin on
     amd64 and arm64 (`knockknockie_X.Y.Z_<os>_<arch>.tar.gz`, with `LICENSE.md` and `COMMERCIAL.md`), an unsigned iOS archive
     (`Knockie_X.Y.Z_unsigned.xcarchive.zip`) and an unsigned Android APK (`Knockie_X.Y.Z_unsigned.apk`), writes `SHA256SUMS`,
     and creates a **draft** release with the changelog section as its notes. Releases here are immutable once published,
     so review or rewrite the text on the draft, then publish it by hand. The version in the server binary is the tag
     (`-ldflags -X main.version=X.Y.Z`).
   - **`image.yml`**: builds the multi-arch image (the tests run inside the build) and pushes `:X.Y.Z`, `:X.Y` and `:latest` to GHCR,
     with provenance and SBOM attestations. A pre-release tag (with a suffix) is pushed as `:X.Y.Z-rc.1`; docker/metadata-action leaves `:latest` and `:X.Y` alone for those (not run here, check
     the first time you tag one).
6. Check the result.

The binaries are built with `CGO_ENABLED=0` and `-trimpath`, with Go 1.27 (macOS requires a toolchain from 1.23 on: older ones
write binaries that current macOS refuses to start).

## Verifying a release

```sh
# the binaries
sha256sum -c SHA256SUMS --ignore-missing
tar xzf knockknockie_X.Y.Z_linux_amd64.tar.gz
./knockknockie_X.Y.Z_linux_amd64/knockknockie version      # knockknockie X.Y.Z

# the image and its attestations
docker buildx imagetools inspect ghcr.io/pelski/knockknockie:X.Y.Z
docker run --rm ghcr.io/pelski/knockknockie:X.Y.Z version
```

The image is `FROM scratch`: there is no shell, only the binary, which is why the commands are given as arguments to it.

## The mobile artifacts

The iOS archive and the Android APK in a release are **not signed** and use the default application id, so they cannot be
installed from the release and receive no push. They exist so that someone can sign and distribute under their own identity without
building:

- **Android**: sign the APK with your keystore, then verify it (`apksigner` is in the Android SDK build tools):

  ```sh
  apksigner sign --ks knockie-release.jks --out Knockie-signed.apk Knockie_X.Y.Z_unsigned.apk
  apksigner verify Knockie-signed.apk
  ```

  Push needs `google-services.json` at build time and an application id of your own, so for push build from source
  ([apps.md](apps.md)).
- **iOS**: re-signing an archive built under another bundle id does not give you push or your App ID; build from source with your
  team and bundle id ([apps.md](apps.md)), then archive and export in Xcode.

To publish signed apps from CI, add your own job that supplies the keystore and the Apple signing material as repository secrets;
the project does not ship that, because it would tie the repository to one identity.

## Maintaining the pins

- **Actions** are pinned by commit SHA with the version in a comment. To update one, resolve the new tag to a commit and edit all
  its uses:

  ```sh
  gh api repos/actions/checkout/commits/vX.Y.Z --jq .sha
  ```

  (For an action in a subdirectory, such as `gradle/actions/setup-gradle`, use the repository `gradle/actions`.)
- **Base images** in `server/Dockerfile` are pinned by digest of the multi-arch index. To update: pick the new tag, read its digest
  (`docker buildx imagetools inspect golang:<tag>`), change tag and digest together, build, run the tests.
- **Images in `deploy/`**: the compose files pin Caddy, Traefik, nginx and `whoami` by tag and registry digest, and
  `server/Dockerfile` pins its bases by digest. To update one, change tag and digest together (`docker buildx imagetools inspect <image>:<tag>`),
  then run the matching example and `make -C server e2e-proxies`.
- **The Gradle wrapper**: `android/gradle/wrapper/gradle-wrapper.properties` pins the distribution by SHA-256 and
  `android/gradle/verification-metadata.xml` pins every dependency; CI validates the wrapper jar (`gradle/actions/wrapper-validation`).
  After a version bump, regenerate the metadata as `android/README.md` describes.
- **Proxies in CI**: `ci.yml` downloads Caddy and Traefik release tarballs and checks their SHA-256. To update, change the
  version and the checksum together (the checksums are in each release's `checksums.txt`; Caddy publishes SHA-512, so compute the
  SHA-256 of the file you downloaded after comparing).
- **The signature vectors** are not a pin but a contract: see [CONTRIBUTING.md](../CONTRIBUTING.md).

## Gitea and other forges

The workflows are written to run on Gitea Actions as well: they use plain `run:` steps wherever they can, `ubuntu-latest` and
`macos-26` as runner labels, and no GitHub-only features beyond the actions listed. Differences to expect:

- Register runners with those labels, or edit `runs-on`. Without a macOS runner remove the `ios` jobs.
- `image.yml` reads the repository variable `IMAGE_REGISTRY` (default `ghcr.io`) and optionally `REGISTRY_USER` and the secret
  `REGISTRY_TOKEN`, to push to the forge's own registry. Provenance and SBOM need a registry that stores attestations.
  Gitea has no `workflow_run`: replace that trigger by `push: branches: [main]` (the image then no longer waits for CI).
- Artifact actions of version 4 and later may not be supported by Gitea's runner; if uploads fail, pin
  `actions/upload-artifact` and `actions/download-artifact` to v3 (and check that the matrix artifact names still merge).
- `softprops/action-gh-release` publishes to Gitea releases through the Gitea API.

These workflows were checked with `actionlint` and for YAML syntax; they have not been run on a hosted runner, on GitHub or on Gitea.
