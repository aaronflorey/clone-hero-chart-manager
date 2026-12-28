// Bulk library operations: read every song's tags, move songs into a folder
// layout, remove many songs at once. The layout itself is planned in
// shared/organize.ts.

import { existsSync } from 'fs'
import { mkdir, readdir, rename, rm, rmdir } from 'fs/promises'
import { basename, dirname, join, sep } from 'path'
import { titleWithTwoX } from '../../shared/songid'
import { errMsg } from '../../shared/errors'
import type { LibBulkFailure, LibScan, LibScanSong, OrganizeMove } from '../../shared/types'
import { invalidateOwnedIndex, SONG_MARKERS, splitName } from './library'
import { isJunkEntry, moveEntry, removePath, uniqueDest } from './librarymgr'
import { closeAudioUnder } from './localaudio'
import { invalidateLibraryIndex } from './playlists'
import { foldPath, isRootAbs, resolveRel, toRel } from './roots'
import { readSngMetadata } from './sngextract'
import { readSongInfo, stripRichTags } from './songmeta'

/** Linux keeps a drive's trash in its root, which may be the Songs folder itself. */
const TRASH_DIR = /^\.Trash(-\d+)?$/

async function describeSong(abs: string, isSng: boolean): Promise<LibScanSong> {
  const leaf = isSng ? basename(abs).replace(/\.sng$/i, '') : basename(abs)
  let tags: { title?: string; artist?: string; album?: string; genre?: string; charter?: string; year?: number | null } | null
  if (isSng) {
    const m = await readSngMetadata(abs)
    const year = parseInt(m?.year ?? '', 10)
    tags = m && { ...m, title: m.name, charter: m.charter ?? m.frets, year: Number.isFinite(year) ? year : null }
  } else tags = await readSongInfo(abs)
  const text = (s: string | undefined): string => stripRichTags(s ?? '')
  const guessed = !text(tags?.title)
  const named = guessed ? splitName(leaf) : { title: text(tags?.title), artist: text(tags?.artist) }
  return {
    rel: toRel(abs),
    isSng,
    guessed,
    // Rock Band conversions carry the 2x Bass Pedal mark only in the folder name.
    title: titleWithTwoX(named.title, leaf),
    artist: named.artist,
    album: text(tags?.album),
    genre: text(tags?.genre),
    year: tags?.year ?? null,
    charter: text(tags?.charter) || null
  }
}

/** Every song under a library root ('' = Songs, `::id` = another folder) with its tags. */
export async function libScan(root: string): Promise<LibScan> {
  const base = resolveRel(root).abs
  if (!existsSync(base)) throw new Error('Folder not found. Is the drive connected?')
  const found: { abs: string; isSng: boolean }[] = []
  const others: string[] = []
  // Returns whether there is a song at or below `dir`.
  const walk = async (dir: string, depth: number): Promise<boolean> => {
    if (depth > 12) return false
    let ents
    try {
      ents = await readdir(dir, { withFileTypes: true })
    } catch {
      return false
    }
    ents = ents.filter((e) => !isJunkEntry(e.name) && !TRASH_DIR.test(e.name))
    const below = await Promise.all(ents.filter((e) => e.isDirectory()).map((e) => walk(join(dir, e.name), depth + 1)))
    const files = ents.filter((e) => !e.isDirectory())
    const sngs = files.filter((e) => /\.sng$/i.test(e.name))
    const hasSongs = sngs.length > 0 || below.includes(true)
    // A pack folder with a stray song.ini is still a pack: treating it as one
    // song would move or delete everything inside it.
    if (dir !== base && !hasSongs && files.some((e) => SONG_MARKERS.includes(e.name.toLowerCase()))) {
      found.push({ abs: dir, isSng: false })
      return true
    }
    if (dir !== base) others.push(toRel(dir))
    for (const f of files) {
      if (sngs.includes(f)) found.push({ abs: join(dir, f.name), isSng: true })
      else others.push(toRel(join(dir, f.name)))
    }
    return hasSongs
  }
  await walk(base, 0)
  const songs: LibScanSong[] = []
  for (let i = 0; i < found.length; i += 32) {
    songs.push(...(await Promise.all(found.slice(i, i + 32).map((f) => describeSong(f.abs, f.isSng)))))
  }
  return { root, songs, others }
}

/** Removes the given folders and their parents while nothing is left in them but OS clutter. */
async function pruneEmpty(dirs: string[]): Promise<void> {
  for (const start of new Set(dirs)) {
    for (let dir = start; !isRootAbs(dir); dir = dirname(dir)) {
      const names = await readdir(dir).catch(() => null)
      if (!names) continue // already gone, its parent may be empty too
      if (!names.every(isJunkEntry)) break
      try {
        for (const n of names) await rm(join(dir, n))
        await rmdir(dir)
      } catch {
        break
      }
    }
  }
}

/** Moves songs exactly as planned. A song that can't be moved stays where it was. */
export async function libRelocate(moves: OrganizeMove[]): Promise<{ moved: OrganizeMove[]; failed: LibBulkFailure[] }> {
  const todo = moves.map((move) => {
    const src = resolveRel(move.from).abs
    const dest = resolveRel(move.to).abs
    if (isRootAbs(src) || isRootAbs(dest)) throw new Error('Cannot move a library root folder')
    return { move, src, dest, at: src }
  })
  const moved: OrganizeMove[] = []
  const failed: LibBulkFailure[] = []

  // A song folder can sit where another song (or its own artist folder) has to
  // go: "Black Sabbath" → "Black Sabbath/Black Sabbath". Those step aside first
  // and go last. Undoing that, the song has to leave the folder it will replace.
  const needed = new Set<string>()
  for (const t of todo) for (let p = t.dest; !isRootAbs(p); p = dirname(p)) needed.add(foldPath(p))
  for (const t of todo) {
    closeAudioUnder(t.src)
    const inside = foldPath(t.src).startsWith(foldPath(t.dest) + sep)
    if (!inside && !needed.has(foldPath(t.src))) continue
    const aside = uniqueDest(dirname(inside ? t.dest : t.src), `${basename(t.src)}.chm-move`)
    try {
      await rename(t.src, aside)
      t.at = aside
    } catch {
      /* reported below, when the move itself fails */
    }
  }

  for (const t of [...todo.filter((x) => x.at === x.src), ...todo.filter((x) => x.at !== x.src)]) {
    try {
      if (t.at !== t.src) await pruneEmpty([dirname(t.src)])
      if (existsSync(t.dest)) throw new Error('An item with that name already exists')
      await mkdir(dirname(t.dest), { recursive: true })
      await moveEntry(t.at, t.dest)
      moved.push(t.move)
    } catch (e) {
      failed.push({ rel: t.move.from, error: errMsg(e) })
      if (t.at === t.src) continue
      await mkdir(dirname(t.src), { recursive: true }).catch(() => undefined)
      await rename(t.at, uniqueDest(dirname(t.src), basename(t.src))).catch(() => undefined)
    }
  }
  await pruneEmpty(todo.flatMap((t) => [dirname(t.src), dirname(t.dest)]))
  invalidateLibraryIndex()
  invalidateOwnedIndex()
  return { moved, failed }
}

/** Deletes songs (to the trash or for good, as set in Settings) and the folders that leaves empty. */
export async function libRemoveSongs(rels: string[]): Promise<LibBulkFailure[]> {
  const failed: LibBulkFailure[] = []
  const parents: string[] = []
  for (const rel of rels) {
    try {
      const { abs } = resolveRel(rel)
      if (isRootAbs(abs)) throw new Error('Cannot delete a library root folder')
      await removePath(abs)
      parents.push(dirname(abs))
    } catch (e) {
      failed.push({ rel, error: errMsg(e) })
    }
  }
  await pruneEmpty(parents)
  invalidateLibraryIndex()
  invalidateOwnedIndex()
  return failed
}
