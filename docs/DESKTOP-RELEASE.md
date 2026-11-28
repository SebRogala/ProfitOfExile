# Desktop release

**Status:** current procedure.

**Last verified:** 2026-11-28 against `desktop.yml`, `discord-announce.yml` and
the `v-desktop-0.11.1` release.

**Canonical for:** releasing a desktop version (version bump, tag, push) and
posting its Discord announcement. Channel mechanics, beta roles and the
server-first order live in [DEPLOY.md](DEPLOY.md); this file links to them.
Agent-host adapters (for example `.claude/commands/release.md`) point here.

## Input

A version `X.Y.Z` (stable) or `X.Y.Z-beta.N` (beta). If none was given, ask
the owner.

A version with a `-<prerelease>` suffix ships on the beta channel. See
[Desktop release channels](DEPLOY.md#desktop-release-channels).

## Before tagging

After a Rust toolchain bump, warm the Windows build cache first. Otherwise the
tag build compiles cold (about 10 minutes).

```
gh workflow run desktop-cache.yml --ref main
```

Let that run finish before pushing the tag. The tag build restores its cache
only from `main`, and the cache key includes the rustc version. The
`desktop-cache.yml` header has the details; its weekly cron re-warms on its own.

## Steps

1. **Bump the version** in all three files. They must match: the Tauri updater
   compares the installed version with the update manifest. A `-beta.N` suffix
   goes in verbatim.
   - `desktop/src-tauri/tauri.conf.json` → `"version": "X.Y.Z"`
   - `desktop/src-tauri/Cargo.toml` → `version = "X.Y.Z"` (first occurrence,
     under `[package]`)
   - `desktop/package.json` → `"version": "X.Y.Z"`

2. **Update `Cargo.lock`.** Skip this when cargo is not available locally.

   ```
   (cd desktop/src-tauri && cargo check --message-format=short)
   ```

3. **Commit** the bump on `dev` (see AGENTS.md → Branches).

   ```
   VERSION=0.11.2
   git add desktop/src-tauri/tauri.conf.json desktop/src-tauri/Cargo.toml desktop/src-tauri/Cargo.lock desktop/package.json
   git commit -m "chore(desktop): bump version to v$VERSION"
   ```

4. **Tag** the bump commit. CI builds only tags with the `v-desktop-` prefix.

   ```
   git tag "v-desktop-$VERSION"
   ```

   Stable is `v-desktop-X.Y.Z`; beta is `v-desktop-X.Y.Z-beta.N`. Same prefix,
   same workflow; the suffix routes the build to beta.

5. **Check the order.** When this desktop version needs server changes, the
   server must be live before the tag is pushed. Merged is not live. Follow the
   [general server-first rule](DEPLOY.md#general-server-first-rule); it also
   covers mercenary family changes, growth and shrink alike.

6. **Push, after the owner confirms.** Pushing `main` deploys the server.

   ```
   git push origin dev
   git push origin dev:main
   ```

   When step 5 applies, verify the server landed
   ([Verifying a deploy landed](DEPLOY.md#verifying-a-deploy-landed)) before
   the tag push.

   When the `main` push changed `Cargo.lock`, it starts `desktop-cache.yml`
   on its own. Wait for that run to finish before the tag push, or the tag
   build compiles cold.

   ```
   gh run list --workflow desktop-cache.yml --branch main --limit 1
   ```

   ```
   git push origin "v-desktop-$VERSION"
   ```

7. **Confirm** the `desktop.yml` run started for the tag, and the release page
   shows the build when it ends.

## Public-repo rules

The repository and every release page are public. Release notes are generated
from commit subjects, prereleases included.

- Never put a tester's alias, fingerprint or name in a commit, tag or release
  note.
- Never describe a beta feature in a commit as private. The beta gate hides;
  it does not secure.
- Beta testers are not a build concern: a device's server-side role decides its
  channel. See
  [Who is on the beta channel](DEPLOY.md#who-is-on-the-beta-channel-and-what-hidden-means-in-a-public-repo).

## Discord announcement

Post one announcement per release, after the release page shows the build.

### Dispatch

The manual workflow `.github/workflows/discord-announce.yml` posts it. The post
is public: show the owner the full text and dispatch only after they confirm.

```
TITLE='v0.11.2 — Two Headline Themes'
DESKTOP_NOTES='...'
BACKEND_NOTES='...'
GENERAL_NOTES=''
gh workflow run discord-announce.yml --ref main -f title="$TITLE" -f desktop_notes="$DESKTOP_NOTES" -f backend_notes="$BACKEND_NOTES" -f general_notes="$GENERAL_NOTES"
```

The workflow skips empty sections. When desktop notes are present, it appends
the Download link and the auto-update note itself. Notes never contain download
links.

### Title

`vX.Y.Z — <Two Headline Themes>`, for example
`v0.11.0 — Key-Press Reads & Covens (3.30)`.

### Desktop notes

- **Lead (optional):** one bold paragraph for a change every player must know.
- **Groups:** a bold heading line ending in a colon, in this order:
  `**New and changed:**`, `**Fixes:**`, `**Beta modules:**`. Skip an empty
  group.
- **Items:** one line each, starting with ` - `. Player-facing, short, no
  ticket IDs.

**Beta modules** holds every item only beta devices can see, and nothing else.
Never mix such an item into the other groups. The beta-only surfaces are listed
in [Who is on the beta channel](DEPLOY.md#who-is-on-the-beta-channel-and-what-hidden-means-in-a-public-repo).
Temple is visible to every device, so its items go in the main groups.

### Backend and general notes

- **Backend notes:** short ` - ` lines.
- **General notes:** one paragraph, such as a `**Heads up:**` note, or empty.

### Sourcing the notes

List the commit subjects since the previous tag.

- **Skip:** tests, docs, refactors, review rounds and internal tooling.
- **Keep visible UI polish:** layout, tooltips, notices, keyboard access and
  copy. Gather it into one `UI polish` item, or a `**UI polish:**` group placed
  before `**Beta modules:**`.
- **Summarise module reworks:** when many commits reshape one module's
  workflow (e.g. the Temple run), add one general-improvements item naming the
  module and what got better, instead of listing each commit.

```
PREVIOUS_VERSION=0.11.1
git log --format=%s "v-desktop-$PREVIOUS_VERSION..v-desktop-$VERSION"
```

For consistent wording, read the previous announcement's inputs in the env
block of its run log. The webhook secret is in that block too; filter it out
and never print it.

```
gh run list --workflow discord-announce.yml --limit 1
RUN_ID=123456789
gh run view "$RUN_ID" --log | grep -vi webhook
```
