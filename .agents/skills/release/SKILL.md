---
name: release
description: Cut a KnockKnockie release (server, container image, unsigned apps) from a calendar tag such as 2026.12.0. Use when asked to make, prepare, tag or publish a release or a pre-release, or to write release notes for one.
---

# Releasing KnockKnockie

Releases in `Pelski/KnockKnockie` are **immutable once published**: text and files can't change afterwards. The release
workflow therefore creates a **draft**; the notes are written and approved on the draft, and only then is it published.
Never publish without the owner's explicit approval of the final text.

Background and the reasons behind each step: [docs/releasing.md](../../../docs/releasing.md).

## Version and tag

- `YYYY.M.N`: year, month without a leading zero, revision from 0 each month. **No `v` prefix.** Examples: `2026.12.0`,
  `2026.12.1`, `2027.1.0`. Pre-release: `2026.12.1-rc.1` (published as a GitHub pre-release; the image gets no `:latest`).
- The next version: the latest tag (`git tag --sort=-creatordate | head -1`); same month → revision + 1, new month → `.0`.
- `.github/release-notes.sh <tag>` validates the tag and prints the changelog section; both publishing workflows run it.

## 1. Prepare `main`

1. Working tree clean, `main` equal to `origin/main` (`git status -sb`).
2. `CHANGELOG.md`: move everything under `## [Unreleased]` into a new `## [X.Y.Z] - YYYY-MM-DD` section (today's date),
   leave `## [Unreleased]` empty, and update the two links at the bottom:
   `[Unreleased]: …/compare/X.Y.Z...main` and `[X.Y.Z]: …/releases/tag/X.Y.Z`. A version that was never published can
   simply absorb the unreleased entries.
3. Check: `bash .github/release-notes.sh X.Y.Z` prints the section and exits 0.
4. App version defaults only if they should change (`MARKETING_VERSION` in `ios/project.yml`, the `knockie.versionName`
   fallback in `android/app/build.gradle.kts`); the release workflow passes the tag anyway.
5. Commit (`commit` namespace in eval, not `git add`), push `main`. Rulesets on `main` may report bypassed rules; the owner
   allows the agent to bypass them.
6. Wait for CI on that exact commit to be green — every job:
   ```sh
   id=$(gh run list -R Pelski/KnockKnockie -w CI -L 1 --json databaseId -q '.[0].databaseId')
   gh run watch "$id" -R Pelski/KnockKnockie --exit-status
   ```
   Red CI: fix first. A flaky test is a bug to fix (`go test -count=200 -run <Test>`), not a reason to re-run.

## 2. Tag

```sh
git tag -a X.Y.Z -m "X.Y.Z"
git push origin X.Y.Z
```

Two workflows start on the tag; watch both until they finish:

- **Release** (`release.yml`): notes from the changelog → server tests (race + e2e) → binaries for linux/darwin ×
  amd64/arm64, unsigned iOS archive, unsigned Android APK → **Draft the release** with all files and `SHA256SUMS`.
- **Container image** (`image.yml`): checks the tag and changelog, builds linux/amd64 + linux/arm64 (tests run inside the
  build), pushes `:X.Y.Z`, `:X.Y` and `:latest` to `ghcr.io/pelski/knockknockie`.

```sh
rid=$(gh run list -R Pelski/KnockKnockie -w Release -L 1 --json databaseId -q '.[0].databaseId')
iid=$(gh run list -R Pelski/KnockKnockie -w "Container image" -L 1 --json databaseId -q '.[0].databaseId')
gh run watch "$rid" -R Pelski/KnockKnockie --exit-status
gh run watch "$iid" -R Pelski/KnockKnockie --exit-status
```

If a job fails: read `gh run view <id> --log-failed`, fix on `main`, then move the tag only if nothing was published —
delete the draft (`gh release delete X.Y.Z --yes`), delete the tag locally and remotely, tag the fixed commit, push again.
A published release can't be replaced: cut the next revision instead.

## 3. Write the notes on the draft

The draft starts with the changelog section plus a generated `## Downloads` block. Replace the body with notes for
people, keeping the `## Downloads` block at the end. Follow the style of the releases in `Pelski/ytzero`
(`gh release view <tag> -R Pelski/ytzero`):

- **Title:** `X.Y.Z - <Short name>`, two or three words that capture the release (`2026.12.0 - First knock`).
- **Opening paragraph:** what the release is about, in plain English, for someone who runs it at home.
- **Sections** as needed: `## Highlights` / `## Why it's nice` for a first or big release, `## Security`, `## Improvements`,
  `## Fixes`. Bullets start with a **bold short phrase**, then one or two sentences on what changes for the user.
  Say what to do when behaviour changes (settings to check, steps after updating).
- **Callouts:** `> [!WARNING]` for anything that breaks or needs action before updating; keep the early-access warning
  ("not an authorization system", "not fully secure") until the project leaves early access.
- **Links** point at the tag, not `main`: `https://github.com/Pelski/KnockKnockie/blob/X.Y.Z/…`; images via
  `https://raw.githubusercontent.com/Pelski/KnockKnockie/X.Y.Z/docs/assets/screenshots/…`.
- **Licence line** at the end of a first or major release: source-available, PolyForm Noncommercial 1.0.0, commercial
  licence in COMMERCIAL.md.
- No internal details (job names, agents, refactors) unless they matter to the person running it.
- Language: English. Check every claim against the code or docs; no feature that isn't in the tag.

Apply it to the draft (the draft stays a draft):

```sh
gh release view X.Y.Z -R Pelski/KnockKnockie --json body -q .body | sed -n '/^## Downloads/,$p' > downloads.md
cat notes.md downloads.md > body.md
gh release edit X.Y.Z -R Pelski/KnockKnockie --title "X.Y.Z - Short name" --notes-file body.md --draft=true
```

Drafts have an `untagged-…` URL; get it with `gh release view X.Y.Z -R Pelski/KnockKnockie --json url -q .url`.

## 4. Approval, then publish

Show the owner the full title and text (in a markdown code block) and the draft URL, list what was built and what was
verified. Wait for an explicit yes. Then:

```sh
gh release edit X.Y.Z -R Pelski/KnockKnockie --draft=false --latest   # a pre-release: --prerelease, no --latest
gh release view X.Y.Z -R Pelski/KnockKnockie --json name,isDraft,isImmutable,url,assets \
  -q '[.name,.isDraft,.isImmutable,.url,(.assets|length)]|@tsv'        # expect false, true and 7 assets
```

## 5. Verify

- Image tags exist and are public (no login):
  ```sh
  tok=$(curl -fsS "https://ghcr.io/token?scope=repository:pelski/knockknockie:pull" | jq -r .token)
  curl -sS -H "Authorization: Bearer $tok" https://ghcr.io/v2/pelski/knockknockie/tags/list
  ```
- A binary reports the version: download the linux or darwin archive, check `sha256sum -c SHA256SUMS --ignore-missing`,
  run `knockknockie version` → `knockknockie X.Y.Z`.
- `## [Unreleased]` in `CHANGELOG.md` is empty and the compare link starts at the new tag.

## 6. After the release (ask first)

- **lab0** runs the image from `../home-stacks` (`deployments/infrastructure/knock/composed.yaml`, Gitea
  `git.wdomciu.pl/pelski/home-stacks`). If the owner wants it on the release: set `image:` to
  `ghcr.io/pelski/knockknockie:X.Y.Z`, commit and push to Gitea from the local clone (the updater on lab0 pulls Gitea
  every 15 s and redeploys changed stacks), then check
  `ssh lab0 'sudo docker exec infra-knock-knock-1 /knockknockie health'` → `ok X.Y.Z`.
  Commit on the server itself is not picked up by the updater (local and remote hash match).
- **The owner's iPhone:** if `ios/` changed since the last install, build and install the Debug app on the connected phone
  (team `4D92CTEL83`) with `xcodebuild … -destination id=<device>` and `xcrun devicectl device install app`.

## Don'ts

- Don't publish before the owner approved the text; don't tag a commit whose CI isn't green.
- Don't add a `v` to tags, image tags or file names.
- Don't edit `release.yml` to publish directly: with immutable releases the files must go onto a draft first.
- Don't reuse a version number that was ever published, even if the release was deleted.
