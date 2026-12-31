# Building Chart Studio

The app is a Go program with a React UI, packaged with
[MyGo](https://github.com/auron-labs/mygo). The MyGo CLI is pinned in `app/go.mod`, so it
needs no separate install.

## Requirements

- [mise](https://mise.jdx.dev), which installs the pinned Go, Node.js and linters from
  `mise.toml`.
- Linux: GTK 4.14 or later and WebKitGTK 6.0 to run the app
  (`sudo apt install libwebkitgtk-6.0-4 gstreamer1.0-libav`; without the second,
  song previews stay silent).
- Windows installer: [NSIS](https://nsis.sourceforge.io). Windows builds download it when
  it is missing; elsewhere install it (`apt install nsis`, `brew install makensis`).
- macOS disk image and signing: a Mac, see [mac-build.md](mac-build.md).

## Onyx

[Onyx](https://github.com/mtolly/onyx/releases) converts Rock Band files. It is not in the
repository; put it where the build picks it up. A build without it works, but cannot
convert.

| Target | Folder | What goes in it |
| --- | --- | --- |
| Windows | `app/resources/windows-amd64/onyx/` | the files of `onyx-command-line-*-windows-x64.zip` (`onyx.exe` and its libraries) |
| macOS | `app/resources/darwin/onyx/` | the unzipped `onyx-*-macos-x64.zip` |
| Linux | `app/resources/linux-amd64/onyx/` | `squashfs-root/` from `onyx-*-linux-x64.AppImage --appimage-extract`, renamed to `onyx` |

## 7-Zip

[7-Zip](https://www.7-zip.org) unpacks the downloads. It is not in the repository either, and
a build without it cannot extract archives. The tests use it too: the copy below, or else
`7zz` or `7z` from `PATH`; without one, the extraction tests are skipped. Releases use
[version 26.06](https://github.com/ip7z/7zip/releases/tag/26.06).

| Target | Folder | What goes in it |
| --- | --- | --- |
| Windows | `app/resources/windows-amd64/7zip/` | `7z.exe`, `7z.dll` and `License.txt` from `7z2606-x64.exe` (7-Zip opens its own installer) |
| macOS | `app/resources/darwin/7zip/` | `7zz` and `License.txt` from `7z2606-mac.tar.xz` |
| Linux | `app/resources/linux-amd64/7zip/` | `7zz` and `License.txt` from `7z2606-linux-x64.tar.xz` |

## Build

```bash
mise run setup          # install dependencies and Git hooks
mise run dev            # run with live reload
mise run test
mise run check          # lint, formatting and types; `mise run fix` applies fixes
mise run build          # package for this machine into app/build/<os>-<arch>/
mise run build:install  # build and install for the current user
```

Windows and Linux can be built from any system:

```bash
mise run seed
cd app
go tool mygo build -platform windows/amd64,linux/amd64
```

`mise run seed` crawls both databases into the bundled catalog snapshot
(`app/build/catalog-seed.db.gz`). It needs network access and takes a few minutes; a
snapshot younger than a week is kept. `mise run build` runs it for you.

`mise run generate` rewrites `app/src/renderer/src/mygo.ts` after a change to the methods the UI calls.

## Releases

[release-please](https://github.com/googleapis/release-please) reads the
[conventional commits](https://www.conventionalcommits.org) on `main` that touch `app/` and
keeps a release pull request open with the next version and its changelog. Merge it, and
`.github/workflows/release.yml` builds all three platforms, attaches the files to a draft
[GitHub release](https://github.com/aaronflorey/clone-hero-chart-manager/releases) and
publishes it. Do not edit the version or push tags by hand. Run the workflow from the Actions
tab to get the files as workflow artifacts only.

The repository needs **Settings → Actions → General → Allow GitHub Actions to create and
approve pull requests**.

### Update keys

Windows and Linux builds update themselves when they are built with a signing key. Create
it once:

```bash
cd app
go tool mygo keygen
```

The command prints where it wrote `mygo-update.pub` and `mygo-update.key`. Add them to the
repository:

```bash
gh variable set MYGO_UPDATER_PUBLIC_KEY < path/to/mygo-update.pub
gh secret set MYGO_UPDATER_PRIVATE_KEY < path/to/mygo-update.key
```

Keep a copy of the private key somewhere safe. Installed apps accept only updates signed
with it, so losing it strands them, and anyone who has it can ship code to them. Builds
without the keys work and link to new releases instead of installing them. macOS builds
always do.

### Error reporting

Errors are reported to Sentry only when there is a DSN. Release builds take the
`SENTRY_DSN` repository secret or variable and compile it in. A build without one reads
`SENTRY_DSN` from the environment the app starts in. To compile a DSN into a local build:

```bash
MYGO_LDFLAGS="-X github.com/auron-labs/mygo/framework/errorreport.buildDSN=<dsn>" mise run build
```

## Project layout

```
app/
  main.go, services*.go  app setup and the methods the UI calls
  internal/              catalog (SQLite), RhythmVerse / Encore clients, downloads,
                         7-Zip extraction, Onyx conversion, library manager, game detection
  internal/chart/        reads and writes notes.chart and notes.mid
  internal/editor/       editing operations and undo of the chart editor
  internal/editorui/     the chart editor's window, drawn with MyGo's native UI
  cmd/seedgen/           builds the bundled catalog snapshot
  src/renderer/          React UI
  src/shared/            TypeScript shared by the UI
  build/                 icons
  mygo.config.ts         packaging
worker/                  Cloudflare Worker that reads full Spotify playlists
```
