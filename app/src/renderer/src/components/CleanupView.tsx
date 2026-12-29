import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";

import { userMsg } from "../../../shared/errors";
import { commonSpellings, inScope, nameKey } from "../../../shared/organize";
import type {
  ExtraFolderInfo,
  LibBulkFailure,
  LibScanSong,
} from "../../../shared/types";
import { IS_MAC } from "../platform";
import {
  isRowClick,
  noShiftSelect,
  setInSet,
  useChecklistKeys,
  useRangeToggle,
} from "../rangeToggle";
import { useStore } from "../store";
import { deleteWords, formatLength } from "../utils";
import { Icon } from "./Icon";
import { ScopeSelect, useLibraryScan } from "./LibraryScope";
import {
  SongArt,
  ToolHead,
  forgetSongExtras,
  useSongExtras,
} from "./SetlistsView";

type GroupBy = "artist" | "genre";

type Mark = "none" | "some" | "all";

interface Group {
  key: string;
  name: string;
  songs: LibScanSong[];
}

const NO_NAME: Record<GroupBy, string> = {
  artist: "Unknown artist",
  genre: "No genre",
};

const COLLATOR = new Intl.Collator(undefined, {
  sensitivity: "base",
  numeric: true,
});

/** Songs removed per call, so the progress count keeps moving. */
const REMOVE_BATCH = 10;
const songs = (n: number): string => `${n} ${n === 1 ? "song" : "songs"}`;

const parentOf = (rel: string): string =>
  rel
    .split("/")
    .slice(rel.startsWith("::") ? 1 : 0, -1)
    .join("/");

function Check({
  mark,
  label,
  onToggle,
}: {
  mark: Mark;
  label: string;
  onToggle: (shift: boolean) => void;
}): JSX.Element {
  return (
    <label
      className="chk"
      onClick={(e) => {
        e.stopPropagation();

        if (e.shiftKey) {
          e.preventDefault();
          onToggle(true);
        }
      }}
    >
      <input
        type="checkbox"
        aria-label={label}
        checked={mark === "all"}
        ref={(el) => {
          if (el) {
            el.indeterminate = mark === "some";
          }
        }}
        onChange={() => onToggle(false)}
      />
      <span className="chk__box">
        <Icon name={mark === "some" ? "minimize" : "check"} size={12} />
      </span>
    </label>
  );
}

const GroupRow = memo(
  ({
    id,
    name,
    count,
    mark,
    open,
    onToggle,
    onOpen,
  }: {
    id: string;
    name: string;
    count: number;
    mark: Mark;
    open: boolean;
    onToggle: (id: string, shift: boolean) => void;
    onOpen: (id: string) => void;
  }): JSX.Element => (
    <div
      className={`cln__group ${mark === "none" ? "" : "cln__group--on"}`}
      onClick={(e) => isRowClick(e) && onToggle(id, e.shiftKey)}
      onMouseDown={noShiftSelect}
    >
      <Check
        mark={mark}
        label={`Select ${name}`}
        onToggle={(shift) => onToggle(id, shift)}
      />
      <span className="cln__name" title={name}>
        {name}
      </span>
      <span className="cln__count">{songs(count)}</span>
      <button
        type="button"
        className="ltool__iconbtn"
        aria-expanded={open}
        aria-label={`Songs of ${name}`}
        title={open ? "Hide songs" : "Show songs"}
        onClick={() => onOpen(id)}
      >
        <Icon
          name="caret"
          size={14}
          style={{ transform: open ? "rotate(180deg)" : "none" }}
        />
      </button>
    </div>
  )
);

/** Removing many songs at once: tick artists or genres instead of single songs. */
export function CleanupView({
  extFolders,
  onChanged,
  onReveal,
}: {
  extFolders: ExtraFolderInfo[];
  onChanged: () => void;
  onReveal: (rel: string) => void;
}): JSX.Element {
  const del = deleteWords(
    useStore((s) => s.config?.deleteMode),
    IS_MAC
  );

  const { scope, setScope, scan, folders, scanError, rescan } =
    useLibraryScan();

  const [by, setBy] = useState<GroupBy>("artist");
  const [sort, setSort] = useState<"name" | "count">("name");
  const [q, setQ] = useState("");
  const [open, setOpen] = useState<Set<string>>(new Set());
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [confirm, setConfirm] = useState(false);

  const [progress, setProgress] = useState<{
    done: number;
    total: number;
  } | null>(null);

  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    if (!notice) {
      return;
    }

    const t = setTimeout(() => setNotice(null), 4000);

    return () => clearTimeout(t);
  }, [notice]);

  const here = useMemo(
    () => (scan?.songs ?? []).filter((s) => inScope(s.rel, scope)),
    [scan, scope]
  );

  const groups = useMemo(() => {
    const spelling = commonSpellings(here.map((s) => s[by]));
    const map = new Map<string, Group>();

    for (const s of here) {
      const key = nameKey(s[by]);
      const g = map.get(key);

      if (g) {
        g.songs.push(s);
      } else {
        map.set(key, {
          key,
          name: spelling.get(key) || NO_NAME[by],
          songs: [s],
        });
      }
    }

    for (const g of map.values()) {
      g.songs.sort((a, b) => COLLATOR.compare(a.title, b.title));
    }

    return map;
  }, [here, by]);

  const shown = useMemo(() => {
    const needle = nameKey(q);

    return [...groups.values()]
      .filter((g) => nameKey(g.name).includes(needle))
      .sort(
        (a, b) =>
          (sort === "count" ? b.songs.length - a.songs.length : 0) ||
          COLLATOR.compare(a.name, b.name)
      );
  }, [groups, q, sort]);

  const markOf = (g: Group): Mark => {
    const n = g.songs.filter((s) => checked.has(s.rel)).length;

    return n === 0 ? "none" : n === g.songs.length ? "all" : "some";
  };

  const setMany = setInSet(setChecked);

  const toggleGroup = useRangeToggle(
    shown.map((g) => g.key),
    (k) => markOf(groups.get(k)!) === "all",
    (keys, on) =>
      setMany(
        keys.flatMap((k) => groups.get(k)!.songs.map((s) => s.rel)),
        on
      )
  );

  const openSongs = shown
    .filter((g) => open.has(g.key))
    .flatMap((g) => g.songs);

  const toggleSong = useRangeToggle(
    openSongs.map((s) => s.rel),
    (r) => checked.has(r),
    setMany
  );

  // Stable handlers for the memoized rows.
  const toggleGroupRef = useRef(toggleGroup);
  toggleGroupRef.current = toggleGroup;

  const onToggleGroup = useCallback(
    (id: string, shift: boolean) => toggleGroupRef.current(id, shift),
    []
  );

  const onOpenGroup = useCallback(
    (id: string) =>
      setOpen((o) => {
        const n = new Set(o);

        if (!n.delete(id)) {
          n.add(id);
        }

        return n;
      }),
    []
  );

  const { thumbs, infos } = useSongExtras(
    openSongs.filter((s) => !s.isSng).map((s) => s.rel)
  );

  const shownRels = shown.flatMap((g) => g.songs.map((s) => s.rel));

  const allShown =
    shownRels.length > 0 && shownRels.every((r) => checked.has(r));

  const busy = progress !== null;
  useChecklistKeys(
    () => !busy && setMany(shownRels, true),
    () => {
      if (!checked.size || busy) {
        return false;
      }

      setChecked(new Set());

      return true;
    }
  );

  const removeSelected = async (): Promise<void> => {
    const rels = [...checked];
    setConfirm(false);
    setError(null);
    setProgress({ done: 0, total: rels.length });
    useStore.getState().releaseFiles(rels);
    const failed: LibBulkFailure[] = [];
    let stopped: string | null = null;
    let done = 0;

    try {
      for (; done < rels.length; done += REMOVE_BATCH) {
        failed.push(
          ...(await window.api.libRemoveSongs(
            rels.slice(done, done + REMOVE_BATCH)
          ))
        );
        setProgress({
          done: Math.min(done + REMOVE_BATCH, rels.length),
          total: rels.length,
        });
      }
    } catch (error_) {
      stopped = userMsg(error_);
    }

    const removed = Math.min(done, rels.length) - failed.length;

    if (stopped || failed.length) {
      const why = stopped
        ? [stopped]
        : failed.slice(0, 5).map((f) => `${f.rel}: ${f.error}`);

      setError(
        `Removed ${songs(removed)}, ${rels.length - removed} not removed:\n${why.join("\n")}`
      );
    } else {
      setNotice(
        del.permanent
          ? `Deleted ${songs(removed)} permanently`
          : `Moved ${songs(removed)} to the ${del.bin}`
      );
    }

    forgetSongExtras(rels);
    setChecked(new Set());
    setProgress(null);
    rescan();
    onChanged();
  };

  const affected = [...groups.values()].flatMap((g) => {
    const n = g.songs.filter((s) => checked.has(s.rel)).length;

    return n ? [{ key: g.key, name: g.name, n, of: g.songs.length }] : [];
  });

  affected.sort((a, b) => COLLATOR.compare(a.name, b.name));

  return (
    <div
      className="ltool"
      style={{ "--sc": "var(--g-vocals)" } as React.CSSProperties}
    >
      <ToolHead
        icon="trash"
        color="var(--g-vocals)"
        title="Clean up"
        sub="Pick the artists or genres you don't want and remove all their songs at once."
      >
        {notice ? (
          <span className="stv__notice">
            <Icon name="check" size={12} /> {notice}
          </span>
        ) : null}
      </ToolHead>

      <div className="dpv__bar">
        <Check
          mark={allShown ? "all" : "none"}
          label={allShown ? "Deselect all" : "Select all"}
          onToggle={() => !busy && setMany(shownRels, !allShown)}
        />
        <div className="ltool__search">
          <Icon name="search" size={14} />
          <input
            placeholder={by === "artist" ? "Find an artist…" : "Find a genre…"}
            aria-label={by === "artist" ? "Find an artist" : "Find a genre"}
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
        <div className="seg" role="group" aria-label="Group songs by">
          <button
            type="button"
            className={by === "artist" ? "on" : ""}
            onClick={() => setBy("artist")}
          >
            Artists
          </button>
          <button
            type="button"
            className={by === "genre" ? "on" : ""}
            onClick={() => setBy("genre")}
          >
            Genres
          </button>
        </div>
        <select
          className="lib__sortsel ltool__select"
          aria-label="Sort by"
          value={sort}
          onChange={(e) => setSort(e.target.value as "name" | "count")}
        >
          <option value="name">Name</option>
          <option value="count">Most songs</option>
        </select>
        <ScopeSelect
          scope={scope}
          folders={folders}
          extFolders={extFolders}
          disabled={busy}
          onChange={(s) => {
            setScope(s);
            setChecked(new Set());
          }}
        />
      </div>

      <div className="ltool__body cln__list">
        {error ? <div className="lib__error lvpre">⚠ {error}</div> : null}
        {scanError ? (
          <div className="lib__error">⚠ {scanError}</div>
        ) : scan ? (
          shown.length === 0 ? (
            <div className="ltool__empty">
              <Icon name="note" size={30} />
              <p>{here.length ? "Nothing matches." : "No songs here."}</p>
            </div>
          ) : (
            shown.map((g) => (
              <div key={g.key}>
                <GroupRow
                  id={g.key}
                  name={g.name}
                  count={g.songs.length}
                  mark={markOf(g)}
                  open={open.has(g.key)}
                  onToggle={onToggleGroup}
                  onOpen={onOpenGroup}
                />
                {open.has(g.key) ? (
                  <div className="cln__songs">
                    {g.songs.map((s) => {
                      const on = checked.has(s.rel);
                      const length = infos[s.rel]?.lengthSeconds;
                      const where = parentOf(s.rel) || "Songs";

                      return (
                        <div
                          key={s.rel}
                          className={`slv__song cln__song ${on ? "slv__song--on" : ""}`}
                          onClick={(e) =>
                            isRowClick(e) && toggleSong(s.rel, e.shiftKey)
                          }
                          onMouseDown={noShiftSelect}
                        >
                          <Check
                            mark={on ? "all" : "none"}
                            label={`Select ${s.title}`}
                            onToggle={(shift) => toggleSong(s.rel, shift)}
                          />
                          <span onClick={(e) => e.stopPropagation()}>
                            <SongArt
                              rel={s.isSng ? undefined : s.rel}
                              thumb={thumbs[s.rel]}
                              previewKey={`cln:${s.rel}`}
                            />
                          </span>
                          <span className="slv__songtext">
                            <span className="slv__songtitle">{s.title}</span>
                            <span className="slv__songsub" title={where}>
                              {[by === "genre" ? s.artist : s.album, where]
                                .filter(Boolean)
                                .join(" · ")}
                            </span>
                          </span>
                          <span className="slv__len">
                            {length ? formatLength(length) : ""}
                          </span>
                          <button
                            type="button"
                            className="ltool__iconbtn"
                            title="Show in Songs"
                            onClick={() => onReveal(s.rel)}
                          >
                            <Icon name="folder" size={14} />
                          </button>
                        </div>
                      );
                    })}
                  </div>
                ) : null}
              </div>
            ))
          )
        ) : (
          <p className="ltool__muted">Reading your songs…</p>
        )}
      </div>

      {checked.size > 0 ? (
        <div className="ltool__bar">
          {progress ? (
            <span role="status">
              Removing {progress.done} of {progress.total}…
            </span>
          ) : (
            <span>
              <strong>{songs(checked.size)}</strong> selected
            </span>
          )}
          <div className="lib__spacer" />
          <button
            className="btn-secondary"
            disabled={busy}
            onClick={() => setChecked(new Set())}
          >
            Clear
          </button>
          <button
            className="btn-secondary"
            disabled={busy}
            title="Select every other song instead. Handy when it's quicker to pick what you want to keep."
            onClick={() =>
              setChecked(
                new Set(
                  here.filter((s) => !checked.has(s.rel)).map((s) => s.rel)
                )
              )
            }
          >
            Invert selection
          </button>
          <button
            className="btn-primary ltool__dangerbtn"
            disabled={busy}
            onClick={() => setConfirm(true)}
          >
            <Icon name="trash" size={13} /> {del.verb}
          </button>
        </div>
      ) : null}

      {confirm ? (
        <div
          className="lib__dialog-overlay"
          onMouseDown={(e) => e.target === e.currentTarget && setConfirm(false)}
        >
          <div
            className="lib__dialog lvdlg lvdlg--sm"
            role="alertdialog"
            aria-label="Remove songs"
            onKeyDown={(e) => {
              if (e.key !== "Escape") {
                return;
              }

              e.stopPropagation();
              setConfirm(false);
            }}
          >
            <p className="metadlg__head">
              {del.permanent
                ? `Permanently delete ${songs(checked.size)}?`
                : `Move ${songs(checked.size)} to the ${del.bin}?`}
            </p>
            <ul className="lvexist__list">
              {affected.map((a) => (
                <li key={a.key}>
                  <span className="lvexist__name">{a.name}</span>
                  <span className="ltool__dim">
                    {a.n === a.of ? songs(a.n) : `${a.n} of ${songs(a.of)}`}
                  </span>
                </li>
              ))}
            </ul>
            {del.permanent ? (
              <p className="lvexist__hint">This can’t be undone.</p>
            ) : null}
            <div className="lib__dialog-foot">
              <button
                className="btn-secondary"
                autoFocus
                onClick={() => setConfirm(false)}
              >
                Cancel
              </button>
              <button
                className="btn-primary ltool__dangerbtn"
                onClick={() => void removeSelected()}
              >
                {del.verb}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </div>
  );
}
