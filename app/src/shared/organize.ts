// Plans how a library maps onto one folder layout. No Node dependencies: the
// renderer runs this on every template keystroke, so the preview is exactly the
// list of moves the backend carries out.

import { renderFolderTemplate } from "./foldertemplate";
import { normText } from "./songid";
import type { LibScan, LibScanSong, OrganizeMove } from "./types";

export interface OrganizePlan {
  moves: OrganizeMove[];
  /** Songs that already sit where the layout wants them. */
  inPlace: number;
  /** `untagged` = no artist or title to build a path from, `blocked` = a song that stays put has the folder's name. */
  skipped: { rel: string; reason: "untagged" | "blocked" }[];
}

/** Same artist or genre regardless of case, accents and punctuation. */
export function nameKey(name: string): string {
  // Names without a letter or digit ("!!!") would otherwise all share one empty key.
  return normText(name) || name.trim().toLowerCase();
}

/** `nameKey` → the spelling used most often, so "Guns N Roses" joins "Guns N' Roses". */
export function commonSpellings(names: string[]): Map<string, string> {
  const counts = new Map<string, number>();

  for (const n of names) {
    counts.set(n, (counts.get(n) ?? 0) + 1);
  }

  const best = new Map<string, string>();

  for (const [name, count] of [...counts].sort((a, b) =>
    a[0] < b[0] ? -1 : 1
  )) {
    const cur = best.get(nameKey(name));

    if (cur === undefined || count > counts.get(cur)!) {
      best.set(nameKey(name), name);
    }
  }

  return best;
}

/** `scope` is '' (all of Songs), a folder in it, or the root of another library folder (`::id`). */
export function inScope(rel: string, scope: string): boolean {
  return !scope || rel === scope || rel.startsWith(`${scope}/`);
}

const leafOf = (rel: string): string => rel.slice(rel.lastIndexOf("/") + 1);

/**
 * `foldCase`: the file system ignores case (Windows, macOS), so a song in
 * `metallica/` is already in `Metallica/`.
 */
export function planOrganize(
  scan: LibScan,
  scope: string,
  template: string,
  foldCase: boolean
): OrganizePlan {
  const key = (p: string): string => p.toLowerCase();
  const plan: OrganizePlan = { moves: [], inPlace: 0, skipped: [] };
  const staying = new Set<string>();

  const skip = (song: LibScanSong, reason: "untagged" | "blocked"): void => {
    plan.skipped.push({ rel: song.rel, reason });
    staying.add(key(song.rel));
  };

  const rendered: { song: LibScanSong; dirs: string[]; name: string }[] = [];

  for (const song of scan.songs) {
    if (!inScope(song.rel, scope)) {
      staying.add(key(song.rel));
    } else if (song.guessed || !song.artist || !song.title) {
      skip(song, "untagged");
    } else {
      rendered.push({ song, ...renderFolderTemplate(song, template) });
    }
  }

  // Packs spell the same artist differently. Each folder level gets one spelling.
  const levels = Math.max(0, ...rendered.map((r) => r.dirs.length));

  const spellings = Array.from({ length: levels }, (_, i) =>
    commonSpellings(rendered.flatMap((r) => (r.dirs[i] ? [r.dirs[i]] : [])))
  );

  const taken = new Set([...scan.others.map(key), ...staying]);

  const rows: {
    song: LibScanSong;
    base: string;
    ext: string;
    settled: boolean;
  }[] = [];

  for (const { song, dirs, name } of rendered) {
    const parents: string[] = [];
    let dir = scan.root;

    for (const [i, d] of dirs.entries()) {
      dir = (dir ? `${dir}/` : "") + (spellings[i].get(nameKey(d)) ?? d);
      parents.push(key(dir));
    }

    // The game doesn't look for songs inside another song's folder.
    if (parents.some((p) => staying.has(p))) {
      skip(song, "blocked");
      taken.add(key(song.rel));
      continue;
    }

    for (const p of parents) {
      taken.add(p);
    }

    const base = dir ? `${dir}/${name}` : name;
    const ext = song.isSng ? ".sng" : "";
    const stem = ext ? song.rel.slice(0, -ext.length) : song.rel;
    rows.push({
      song,
      base,
      ext,
      settled:
        stem.startsWith(base) && /^( \(\d+\))?$/.test(stem.slice(base.length)),
    });
  }

  // Songs that already carry the name (or its numbered copy) choose first, so
  // running this again doesn't reshuffle the numbers.
  const order = new Intl.Collator("en", { numeric: true });
  rows.sort(
    (a, b) =>
      Number(b.settled) - Number(a.settled) ||
      order.compare(a.song.rel, b.song.rel)
  );

  for (const { song, base, ext } of rows) {
    let to = base + ext;

    for (let n = 2; taken.has(key(to)); n++) {
      to = `${base} (${n})${ext}`;
    }

    taken.add(key(to));

    const same = foldCase
      ? key(song.rel) === key(to) && leafOf(song.rel) === leafOf(to)
      : song.rel === to;

    if (same) {
      plan.inPlace++;
    } else {
      plan.moves.push({ from: song.rel, to });
    }
  }

  plan.moves.sort((a, b) => order.compare(a.to, b.to));

  return plan;
}
