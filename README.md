# Chart Studio

<p>
  <a href="https://github.com/aaronflorey/clone-hero-chart-manager/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/aaronflorey/clone-hero-chart-manager?style=flat-square&label=release&color=2fd6c0" /></a>
  <a href="#install"><img alt="Platforms: Windows, macOS, Linux" src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-4d8cff?style=flat-square" /></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/github/license/aaronflorey/clone-hero-chart-manager?style=flat-square&color=e15cf7" /></a>
</p>

A free desktop app for **Windows, macOS and Linux** that finds charts on
[RhythmVerse](https://rhythmverse.co/songfiles/game) and
[Chorus Encore](https://www.enchor.us), lets you hear them before you download, installs
them straight into your Clone Hero or YARG `Songs` folder, and keeps that folder in order.

## What it does

<table>
  <tr>
    <td width="50%" valign="top">
      <img alt="Searching charts with instrument and exact intensity filters" width="100%" src="docs/img/search.gif" />
      <p><b>Search and download.</b> Both databases in one search bar, filters by instrument, intensity, difficulty, genre, year, charter and more, previews on the album art, one click into any folder.</p>
    </td>
    <td width="50%" valign="top">
      <img alt="Browsing the Songs folder in My Library" width="100%" src="docs/img/library.gif" />
      <p><b>My Library.</b> Your Songs folder with album art, difficulties and the real chart audio. Sort, filter, rename, move and clean up, including folders outside Songs.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img alt="Importing a Spotify playlist and matching charts" width="100%" src="docs/img/spotify.gif" />
      <p><b>Spotify import.</b> Paste a public playlist link and get a chart for every song in it, then download them all at once.</p>
    </td>
    <td width="50%" valign="top">
      <img alt="Setlists and duplicate charts" width="100%" src="docs/img/tools.gif" />
      <p><b>Setlists and duplicates.</b> Play and edit your Clone Hero setlists, compare duplicate charts side by side and keep the best copy.</p>
    </td>
  </tr>
</table>

Also included:

- **Organize and clean up.** Rename and sort the whole library, or a single pack, into one
  folder layout with a preview and undo. Remove every song by the artists or genres you
  don't want in one go.
- **Chart editor.** Edit or create `notes.chart` and `notes.mid` files in their own window:
  five-fret, six-fret, drums and vocals, on a note grid with a highway preview, the song's
  stems at 25 to 150% speed, note clicks, tempo, time signature and section editing, and
  undo. The first save keeps the original as `notes.chart.bak` or `notes.mid.bak`. Open it
  from the sidebar, or with **Edit chart** on a song in My Library.
- **Rock Band conversion.** Xbox 360 CON and `.rb3con` charts are converted to Clone Hero
  format while they download with [Onyx](https://github.com/mtolly/onyx), which the app
  downloads the first time it needs it (about 60 MB). Drag and
  drop works too, for `.zip`, `.rar`, `.7z`, `.sng` and CON files.
- **Fast, offline-first catalog.** A local index of both databases ships with the app and
  updates in the background, so browsing and every filter respond instantly.
- **Music player.** Listen to any folder or setlist with the real song audio, at an even
  volume.
- **Game launcher.** Start Clone Hero or YARG from the sidebar and jump back with a global
  hotkey. An optional hotkey reminder can float over the game.
- **Many download hosts.** Google Drive, Mediafire, Dropbox, link shorteners and direct
  links. MEGA and other manual hosts open in your browser.

## Install

| Platform | File | Notes |
| --- | --- | --- |
| Windows | `chart-studio-setup-<version>-amd64.exe` | Installer with automatic updates. |
| Windows | `chart-studio-<version>-windows-portable.zip` | No install: unzip anywhere and run. |
| macOS 13.1 or later | `chart-studio-<version>-arm64.dmg` | Unsigned: the first launch needs right-click, then **Open**. Onyx needs Rosetta 2 (`softwareupdate --install-rosetta`). |
| Linux (x86-64) | `chart-studio-<version>-linux-x86_64.AppImage` | `chmod +x` and run. |
| Debian, Ubuntu | `chart-studio_<version>_amd64.deb` | |
| Fedora | `chart-studio-<version>-1.x86_64.rpm` | |

Windows needs the [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/),
which Windows 11 and up-to-date Windows 10 already have. Linux needs GTK 4.14 or later and
WebKitGTK 6.0. Song previews also need GStreamer's libav plugin: the `.deb` and `.rpm`
install it, with the AppImage install it yourself (`gstreamer1.0-libav` on Debian and
Ubuntu).

Get them from the [latest release](https://github.com/aaronflorey/clone-hero-chart-manager/releases/latest). On
first launch the app finds your Songs folder and games where it can; otherwise Settings
opens and you point it at the Songs folder once.

After a download, open **Settings, then Scan Songs** in Clone Hero to see the new charts.

Building from source is described in [docs/building.md](docs/building.md).

## Origin

Chart Studio is a fork of
[Clone Hero Chart Manager](https://github.com/xlzipx/clone-hero-chart-manager) by ZIPEEK.
It is developed separately. It is also unrelated to ZIPEEK's chart editor,
[Clone Hero Chart Studio](https://github.com/xlzipx/clone-hero-chart-studio).

## License

The app's own code (`app/`) is licensed under the **MIT** license, see [LICENSE](LICENSE).
Rock Band conversion runs **Onyx** (GPLv3), a separate program downloaded on first use. The
libraries the app is built with are under their own licenses; see
[THIRD-PARTY.txt](THIRD-PARTY.txt).
