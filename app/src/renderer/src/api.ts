// window.api: what the UI uses to reach the Go side, over the client that
// `mygo generate` writes. Import it before anything that reads window.api.

import { onFileDrop, runtime } from "mygo-runtime";

import type {
  PreviewResult,
  RendererApi,
  SngPreview,
  SongResult,
  UpdateCheckResult,
} from "../../shared/types";
import {
  App,
  Catalog,
  Editor,
  events,
  Game,
  Jobs,
  Library,
  Player,
  Search,
  Setlists,
  Settings,
  Updates,
} from "./mygo";
import type { SongResult as GoSong } from "./mygo";

/** For calls nobody waits for. */
function send(call: Promise<unknown>): void {
  call.catch((error) => console.warn(error));
}

/** Go sends bytes as base64. */
function toArrayBuffer(base64: string): ArrayBuffer {
  const binary = atob(base64);
  const bytes = new Uint8Array(binary.length);

  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }

  return bytes.buffer;
}

/** JSON has no -Infinity, the loudness of silence, so it arrives as null. */
function toLoudness(value: unknown): { lufs: number; peak: number } {
  const { lufs, peak } = value as { lufs: number | null; peak: number };

  return { lufs: lufs ?? -Infinity, peak };
}

// The client leaves null out of the optional fields, which Go accepts.
const toGoSong = (song: SongResult): GoSong => song as GoSong;

// Calls run concurrently on the Go side: a query must not overtake the list of
// owned songs it filters by.
let ownedSent: Promise<unknown> = Promise.resolve();

const api: RendererApi = {
  platform: runtime().platform,
  sentryDsn: () => App.sentryDSN(),

  search: (text, page, records, system, database, filters, sort, sortDir) =>
    Search.search(
      text,
      page,
      records,
      system ?? "ch",
      database ?? "rhythmverse",
      filters ?? null,
      // Empty means the default order.
      sort ?? ("" as never),
      sortDir ?? ("" as never)
    ),
  getFilterOptions: (system) => Search.filterOptions(system ?? "ch"),
  resolvePlaylist: async (url) =>
    (await Search.resolvePlaylist(url)) as Awaited<
      ReturnType<RendererApi["resolvePlaylist"]>
    >,
  resolveUrl: (url) => Search.resolveURL(url),
  preview: async (artist, title): Promise<PreviewResult> => {
    const { data, ...result } = await Search.preview(artist, title);

    return data === undefined
      ? result
      : { ...result, data: toArrayBuffer(data) };
  },
  sngPreview: async (url): Promise<SngPreview | null> => {
    const preview = await Search.sngPreview(url);

    return preview && { ...preview, data: toArrayBuffer(preview.data) };
  },

  catalogStatus: () => Catalog.status(),
  onCatalogStatus: (cb) => events.catalogStatus.on(cb),
  catalogGenres: () => Catalog.genres(),
  catalogQuery: async (query) => {
    await ownedSent;

    return Catalog.query(query);
  },
  catalogSetOwned: (keys) => {
    const sent = Catalog.setOwned(keys);
    ownedSent = sent.catch(() => {});

    return sent;
  },
  catalogSyncNow: () => Catalog.syncNow(),
  catalogRefreshAll: () => Catalog.refreshAll(),

  enqueueDownload: (song, targetSubfolder, opts) =>
    Jobs.enqueue(toGoSong(song), targetSubfolder ?? "", opts ?? {}),
  enqueueLocalFile: (path, song, targetSubfolder) =>
    Jobs.enqueueLocal(path, toGoSong(song), targetSubfolder ?? ""),
  enqueueLocalBatch: (paths, targetSubfolder) =>
    Jobs.enqueueLocalBatch(paths, targetSubfolder ?? ""),
  peekFileMeta: (path) => Jobs.peekFileMeta(path),
  getJobs: () => Jobs.all(),
  clearFinishedJobs: () => Jobs.clearFinished(),
  cancelJob: (id) => Jobs.cancel(id),
  cancelAllJobs: () => Jobs.cancelAll(),
  onJobUpdate: (cb) => events.jobsUpdate.on(cb),
  onFileDrop,

  listSongFolders: () => Library.listFolders(),
  ownedSongKeys: () => Library.ownedKeys(),
  ownedFolders: (artist, title) => Library.ownedFolders(artist, title),
  libList: (rel) => Library.list(rel),
  libFolderCounts: (rel) => Library.folderCounts(rel),
  libCreateFolder: (rel, name) => Library.createFolder(rel, name),
  libRename: (relItem, newName) => Library.rename(relItem, newName),
  libTrash: (relItem) => Library.trash(relItem),
  libUnpackSng: (relItem) => Library.unpackSNG(relItem),
  openChartEditor: (rel) => Editor.open(rel),
  libFindBroken: (rel) => Library.findBroken(rel),
  libFindSongs: (rel) => Library.findSongs(rel),
  libSongLevels: (rels) => Library.songLevels(rels),
  libExtraFolders: () => Library.extraFolders(),
  libAddExtraFolder: (absPath) => Library.addExtraFolder(absPath),
  libRemoveExtraFolder: (id) => Library.removeExtraFolder(id),
  libFindExisting: (srcRels, destRel) => Library.findExisting(srcRels, destRel),
  libReplaceBroken: (brokenRel, installAbs) =>
    Library.replaceBroken(brokenRel, installAbs),
  libMoveOut: (relItems, destAbsDir) => Library.moveOut(relItems, destAbsDir),
  libScan: (root) => Library.scan(root),
  libRelocate: (moves) => Library.relocate(moves),
  libRemoveSongs: (rels) => Library.removeSongs(rels),
  libMove: (src, destDir) => Library.move(src, destDir),
  libCopy: (src, destDir) => Library.copy(src, destDir),
  libOpen: (rel) => send(Library.open(rel)),
  libReveal: (relItem) => send(Library.reveal(relItem)),
  libReadMeta: (relItem) => Library.readMeta(relItem),
  libWriteMeta: (relItem, fields) => Library.writeMeta(relItem, fields),
  libSongInfo: (rels) => Library.songInfo(rels),
  libSongDetail: (rel) => Library.songDetail(rel),
  libAlbumThumbs: (rels) => Library.albumThumbs(rels),
  libAlbumCovers: (rels) => Library.albumCovers(rels),
  libFindDuplicates: (scope) => Library.findDuplicates(scope ?? []),

  libListPlaylists: () => Setlists.list(),
  libAddToPlaylist: (name, relItems) => Setlists.add(name, relItems),
  libDeletePlaylist: (name) => Setlists.delete(name),
  libRenamePlaylist: (oldName, newName) => Setlists.rename(oldName, newName),
  libPlaylistSongs: (name) => Setlists.songs(name),
  libRemoveFromPlaylist: (name, hashes) => Setlists.remove(name, hashes),

  songAudio: (rel) => Player.songAudio(rel),
  playerListFolder: (rel) => Player.listFolder(rel),
  playerListPlaylist: (name) => Player.listPlaylist(name),
  loudnessGet: async (rel) => {
    const cached = await Player.cachedLoudness(rel);

    return cached === null ? null : toLoudness(cached);
  },
  loudnessMeasure: async (rel, signal) =>
    toLoudness(await Player.measureLoudness.with({ signal })(rel)),

  runningGame: () => Game.running(),
  bringGameToFront: async (prefer) =>
    // Empty means no preference.
    (await Game.bringToFront(prefer ?? ("" as never))) as Awaited<
      ReturnType<RendererApi["bringGameToFront"]>
    >,
  chExeStatus: () => Game.chExeStatus(),
  yargExeStatus: () => Game.yargExeStatus(),
  redetectGame: (game) => Game.redetect(game),
  onGameStatus: (cb) => events.gameStatus.on(cb),

  getConfig: () => Settings.get(),
  setConfig: (patch) => Settings.set(patch),
  songsDirExists: () => Settings.songsDirExists(),
  setUiScale: (scale) => Settings.setUIScale(scale),
  chooseDirectory: (defaultPath) => Settings.chooseDirectory(defaultPath ?? ""),
  chooseSongFile: () => Settings.chooseSongFile(),
  chooseExeFile: () => Settings.chooseExe(),
  settingsExport: () => Settings.export(),
  settingsImport: () => Settings.import(),
  settingsReset: () => Settings.reset(),

  onWindowActive: (cb) => events.windowActive.on(cb),
  onMaximizeChange: (cb) => events.overlayMaximized.on(cb),
  onHotkey: (cb) => events.hotkey.on(cb),
  hideOverlay: () => send(App.hide()),
  toggleMaximize: () => send(App.toggleMaximize()),
  isMaximized: () => App.isMaximized(),
  quitApp: () => send(App.quit()),
  pauseHotkeys: () => send(App.pauseHotkeys()),
  resumeHotkeys: () => send(App.resumeHotkeys()),
  openExternal: (url) => send(App.openExternal(url)),
  openDataFolder: () => App.openDataFolder(),
  appVersion: () => App.version(),
  cacheSize: () => App.cacheSize(),
  cacheClear: () => App.clearCache(),

  checkForUpdates: async (): Promise<UpdateCheckResult> => Updates.check(),
  downloadUpdate: async () =>
    (await Updates.download()) as Awaited<
      ReturnType<RendererApi["downloadUpdate"]>
    >,
  installUpdate: () => Updates.restart(),
  onUpdateAvailable: (cb) => events.updateAvailable.on(cb),
  onUpdateProgress: (cb) => events.updateProgress.on(cb),
  onUpdateDownloaded: (cb) => events.updateDownloaded.on(cb),
  getReleaseNotesSince: (since, max) =>
    Updates.releaseNotesSince(since ?? "", max ?? null),
  getReleaseNotesMilestone: () => Updates.releaseNotesMilestone(),
  getReleaseNotesCurrent: () => Updates.releaseNotesCurrent(),
};

window.api = api;
