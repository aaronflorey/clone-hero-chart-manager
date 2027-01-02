# Building Chart Studio for macOS

The macOS build is **unsigned** for now (signed ad hoc): Gatekeeper will block the first
launch, so users open it with **right-click → Open** once. Auto-update is disabled on
macOS (the app shows a "View release" banner that opens the download page).

The disk image needs a **Mac**. It runs on macOS 13.1 or later, and the build targets your
Mac's own architecture.

## 1. Get the code and install deps

Install [mise](https://mise.jdx.dev), then:

```bash
git clone https://github.com/aaronflorey/clone-hero-chart-manager
cd clone-hero-chart-manager
mise trust
mise run setup
```

## 2. Build

```bash
mise run build
```

Output lands in `app/build/darwin-<arch>/`: the app and `chart-studio-<version>-<arch>.dmg`.

## 3. First launch on a clean Mac

Because the build is unsigned:
1. Open the `.dmg`, drag **Chart Studio** to Applications.
2. In Applications, **right-click the app → Open**, then confirm in the dialog.
   (A normal double-click shows "cannot be opened because the developer cannot be
   verified" and only offers *Cancel* — right-click → Open adds the *Open* button.)

## What's different on macOS vs Windows

- **Rock Band conversion** uses the Intel (x64) build of Onyx, which the app downloads on
  first use. On Apple Silicon it needs Rosetta 2:
  `softwareupdate --install-rosetta --agree-to-license`.
- **Clone Hero** is fully supported: detection, launch (`open -a`), and focus-back
  (AppleScript `activate`) all work. Songs auto-detects from `~/Clone Hero/Songs`
  and other common locations.
- **YARG** is supported too — it has an official macOS universal build (via the
  YARC Launcher). Chart Studio detects `YARG.app` (in /Applications or under the YARC
  Launcher folder), launches it and brings it back to the foreground, same as
  Clone Hero. Set the path manually in Settings if it isn't found.
- **Auto-update** is off (unsigned) — manual "View release" banner instead.
- The window uses the same custom title bar; there are also standard macOS menu
  shortcuts (⌘Q, ⌘C/V/A, ⌘W).
