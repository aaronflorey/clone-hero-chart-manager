import { useDeferredValue, useMemo, useState } from "react";

import { userMsg } from "../../../shared/errors";
import {
  DEFAULT_FOLDER_TEMPLATE,
  FOLDER_TAGS,
} from "../../../shared/foldertemplate";
import { planOrganize } from "../../../shared/organize";
import type { ExtraFolderInfo, OrganizeMove } from "../../../shared/types";
import { IS_LINUX } from "../platform";
import { useStore } from "../store";
import { Icon } from "./Icon";
import { ScopeSelect, useLibraryScan } from "./LibraryScope";
import { ToolHead, forgetSongExtras } from "./SetlistsView";

const BY_ARTIST = "{artist}/{artist} - {title}";

const LAYOUTS = [
  { label: "By artist", template: BY_ARTIST },
  {
    label: "By artist and album",
    template: "{artist}/{album}/{artist} - {title}",
  },
  {
    label: "By genre and artist",
    template: "{genre}/{artist}/{artist} - {title}",
  },
  { label: "No subfolders", template: DEFAULT_FOLDER_TEMPLATE },
];

const SKIP_REASON = {
  untagged: "No artist or title in the song. Add them with Edit metadata.",
  blocked: "A song that isn’t moving has the same name as the folder it needs.",
};

const songs = (n: number): string => `${n} ${n === 1 ? "song" : "songs"}`;

/** Path as shown to the user, without the id of another library folder. */
const shownPath = (rel: string): string => rel.replace(/^::[^/]*\//, "");

/** The last run, so it can be undone even after a visit to another screen. */
let lastMoves: OrganizeMove[] | null = null;

/** Moves and renames the whole library (or one folder) into a single layout. */
export function OrganizeView({
  extFolders,
  onChanged,
  onReveal,
}: {
  extFolders: ExtraFolderInfo[];
  onChanged: () => void;
  onReveal: (rel: string) => void;
}): JSX.Element {
  const saved =
    useStore((s) => s.config?.folderTemplate) || DEFAULT_FOLDER_TEMPLATE;

  const { scope, setScope, scan, folders, scanError, rescan } =
    useLibraryScan();

  // The default template has no folders at all, so it says nothing about the wanted layout.
  const [template, setTemplate] = useState(
    saved === DEFAULT_FOLDER_TEMPLATE ? BY_ARTIST : saved
  );

  const [forDownloads, setForDownloads] = useState(true);
  const [tab, setTab] = useState<"moves" | "skipped">("moves");
  const [undo, setUndo] = useState(lastMoves);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const deferred = useDeferredValue(template);

  const plan = useMemo(
    () => scan && planOrganize(scan, scope, deferred, !IS_LINUX),
    [scan, scope, deferred]
  );

  const relocate = async (
    moves: OrganizeMove[],
    undoing: boolean
  ): Promise<void> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    useStore.getState().releaseFiles(moves.map((m) => m.from));

    try {
      const { moved, failed } = await window.api.libRelocate(moves);
      forgetSongExtras(moved.flatMap((m) => [m.from, m.to]));
      lastMoves = undoing || !moved.length ? null : moved;
      setUndo(lastMoves);

      if (failed.length) {
        const why = failed
          .slice(0, 5)
          .map((f) => `${shownPath(f.rel)}: ${f.error}`);

        setError(
          `Moved ${songs(moved.length)}, ${failed.length} failed:\n${why.join("\n")}`
        );
      } else {
        setNotice(
          undoing
            ? `Moved ${songs(moved.length)} back.`
            : `Moved ${songs(moved.length)}. Rescan songs in your game to see the new folders.`
        );
      }
    } catch (error_) {
      setError(userMsg(error_));
    }

    setBusy(false);
    rescan();
    onChanged();
  };

  const apply = async (): Promise<void> => {
    if (!plan) {
      return;
    }

    if (forDownloads && template.trim() !== saved) {
      await useStore.getState().saveConfig({ folderTemplate: template.trim() });
    }

    await relocate(plan.moves, false);
  };

  return (
    <div
      className="ltool"
      style={{ "--sc": "var(--g-vocals)" } as React.CSSProperties}
    >
      <ToolHead
        icon="folder"
        color="var(--g-vocals)"
        title="Organize"
        sub="Rename your songs and sort them into one folder layout, using each song's own artist, title and album."
      />

      <div className="org__setup">
        <div className="org__row">
          <div className="seg" role="group" aria-label="Folder layout">
            {LAYOUTS.map((l) => (
              <button
                key={l.label}
                type="button"
                className={template.trim() === l.template ? "on" : ""}
                disabled={busy}
                onClick={() => setTemplate(l.template)}
              >
                {l.label}
              </button>
            ))}
          </div>
          <ScopeSelect
            scope={scope}
            folders={folders}
            extFolders={extFolders}
            disabled={busy}
            onChange={setScope}
          />
        </div>
        <label className="metadlg__field">
          <span>Layout (use / for subfolders)</span>
          <input
            value={template}
            spellCheck={false}
            disabled={busy}
            placeholder={DEFAULT_FOLDER_TEMPLATE}
            onChange={(e) => setTemplate(e.target.value)}
          />
        </label>
        <div className="org__row">
          <div className="lvtags">
            {FOLDER_TAGS.map((t) => (
              <button
                key={t}
                type="button"
                title={`Insert {${t}}`}
                disabled={busy}
                onClick={() => setTemplate((v) => `${v}{${t}}`)}
              >
                {`{${t}}`}
              </button>
            ))}
          </div>
          {template.trim() && template.trim() !== saved ? (
            <label className="chk org__follow">
              <input
                type="checkbox"
                checked={forDownloads}
                disabled={busy}
                onChange={(e) => setForDownloads(e.target.checked)}
              />
              <span className="chk__box">
                <Icon name="check" size={12} />
              </span>
              <span>Use this layout for new downloads too</span>
            </label>
          ) : null}
        </div>
      </div>

      <div className="ltool__body org__body">
        {error ? <div className="lib__error lvpre">⚠ {error}</div> : null}
        {notice ? (
          <div className="org__notice" role="status">
            <Icon name="check" size={14} /> {notice}
          </div>
        ) : null}
        {scanError ? (
          <div className="lib__error">⚠ {scanError}</div>
        ) : plan ? (
          <>
            {plan.skipped.length ? (
              <div className="seg" role="group" aria-label="Show">
                <button
                  type="button"
                  className={tab === "moves" ? "on" : ""}
                  onClick={() => setTab("moves")}
                >
                  To move{" "}
                  <span className="dpv__count">{plan.moves.length}</span>
                </button>
                <button
                  type="button"
                  className={tab === "skipped" ? "on" : ""}
                  onClick={() => setTab("skipped")}
                >
                  Staying put{" "}
                  <span className="dpv__count dpv__count--warn">
                    {plan.skipped.length}
                  </span>
                </button>
              </div>
            ) : null}
            {tab === "skipped" && plan.skipped.length ? (
              <div className="org__list">
                {plan.skipped.map((s) => (
                  <div key={s.rel} className="org__move org__move--skip">
                    <span title={shownPath(s.rel)}>{shownPath(s.rel)}</span>
                    <span className="ltool__dim" title={SKIP_REASON[s.reason]}>
                      {SKIP_REASON[s.reason]}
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
                ))}
              </div>
            ) : plan.moves.length ? (
              <div className="org__list">
                {plan.moves.map((m) => (
                  <div key={m.from} className="org__move">
                    <span className="ltool__dim" title={shownPath(m.from)}>
                      {shownPath(m.from)}
                    </span>
                    <Icon name="arrowRight" size={13} />
                    <strong title={shownPath(m.to)}>{shownPath(m.to)}</strong>
                  </div>
                ))}
              </div>
            ) : (
              <div className="ltool__empty">
                <Icon name="check" size={30} />
                <p>
                  {plan.inPlace && !plan.skipped.length
                    ? "Every song is already in this layout."
                    : "No songs left to move."}
                </p>
              </div>
            )}
          </>
        ) : (
          <p className="ltool__muted">Reading your songs…</p>
        )}
      </div>

      <div className="ltool__bar">
        <span>
          {plan ? (
            <>
              <strong>{songs(plan.moves.length)}</strong> to move
              {plan.inPlace ? ` · ${plan.inPlace} already in place` : ""}
            </>
          ) : null}
        </span>
        <div className="lib__spacer" />
        {undo ? (
          <button
            className="btn-secondary"
            disabled={busy}
            onClick={() =>
              void relocate(
                undo.map((m) => ({ from: m.to, to: m.from })),
                true
              )
            }
          >
            Undo last move ({undo.length})
          </button>
        ) : null}
        <button
          className="btn-primary"
          disabled={busy || !plan?.moves.length || deferred !== template}
          onClick={() => void apply()}
        >
          {busy ? "Moving…" : `Move ${songs(plan?.moves.length ?? 0)}`}
        </button>
      </div>
    </div>
  );
}
