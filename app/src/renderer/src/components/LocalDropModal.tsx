import { useEffect, useMemo, useState } from "react";

import { useStore } from "../store";
import { Icon } from "./Icon";

export function LocalDropModal(): JSX.Element | null {
  const pending = useStore((s) => s.pendingLocal);
  const folders = useStore((s) => s.folders);
  const foldersLoading = useStore((s) => s.foldersLoading);
  const lastSubfolder = useStore((s) => s.lastSubfolder);
  const confirm = useStore((s) => s.confirmLocalDrop);
  const cancel = useStore((s) => s.cancelLocalDrop);

  const [artist, setArtist] = useState("");
  const [title, setTitle] = useState("");
  const [selected, setSelected] = useState<string>(lastSubfolder);
  const [newFolder, setNewFolder] = useState("");
  const [filter, setFilter] = useState("");

  useEffect(() => {
    if (pending) {
      setArtist(pending.suggestedArtist);
      setTitle(pending.suggestedTitle);
      setSelected(lastSubfolder);
      setNewFolder("");
      setFilter("");
    }
  }, [pending, lastSubfolder]);

  const filtered = useMemo(
    () => folders.filter((f) => f.toLowerCase().includes(filter.toLowerCase())),
    [folders, filter]
  );

  if (!pending) {
    return null;
  }

  const target = newFolder.trim() || selected;

  const goLabel = newFolder.trim()
    ? "Create & install →"
    : target
      ? "Install →"
      : "Install to root";

  const submit = (): void => {
    void confirm(artist, title, target);
  };

  return (
    <div
      className="modal-overlay"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          cancel();
        }
      }}
    >
      <div
        className="modal modal--wide"
        onMouseDown={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (
            e.key === "Enter" &&
            (e.target as HTMLElement).tagName !== "INPUT"
          ) {
            e.preventDefault();
            e.stopPropagation(); // nesmí propadnout na window handler

            if (!e.repeat) {
              submit();
            }
          } else if (e.key === "Escape") {
            e.stopPropagation(); // jinak window handler schová celé okno aplikace
            cancel();
          }
        }}
      >
        <div className="modal__head">
          <h2>Add dropped file</h2>
          <button className="modal__close" onClick={cancel}>
            <Icon name="close" size={15} />
          </button>
        </div>

        <div className="modal__body">
          <p className="folder-song">
            <Icon name="file" size={13} /> {pending.fileName}
          </p>

          <div className="metadlg__grid">
            <label className="field">
              <span>Artist</span>
              <input
                value={artist}
                onChange={(e) => setArtist(e.target.value)}
                placeholder="Artist (e.g. Linkin Park)"
                autoFocus
              />
            </label>
            <label className="field">
              <span>Title</span>
              <input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="Song title"
              />
            </label>
          </div>

          <input
            className="folder-filter"
            placeholder="Filter folders…"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />

          <div className="folder-list">
            <button
              className={`folder-item ${selected === "" && !newFolder ? "folder-item--sel" : ""}`}
              onClick={() => {
                setSelected("");
                setNewFolder("");
              }}
            >
              <Icon name="folder" size={13} /> (Songs root)
            </button>
            {foldersLoading ? (
              <div className="folder-empty">Loading folders…</div>
            ) : filtered.length === 0 ? (
              <div className="folder-empty">No subfolders.</div>
            ) : (
              filtered.map((f) => (
                <button
                  key={f}
                  className={`folder-item ${selected === f && !newFolder ? "folder-item--sel" : ""}`}
                  onClick={() => {
                    setSelected(f);
                    setNewFolder("");
                  }}
                  onDoubleClick={() => {
                    setSelected(f);
                    setNewFolder("");
                    void confirm(artist, title, f);
                  }}
                >
                  <Icon name="folder" size={13} />
                  <span className="folder-item__name">{f}</span>
                </button>
              ))
            )}
          </div>

          <label className="field">
            <span>…or create a new folder</span>
            <input
              placeholder="New folder name"
              value={newFolder}
              onChange={(e) => setNewFolder(e.target.value)}
            />
          </label>
        </div>

        <div className="modal__foot">
          <button
            className="btn-primary tfm__go"
            onClick={submit}
            title={target ? `${goLabel} ${target}` : undefined}
          >
            <span>{goLabel}</span>
            {target ? <span className="tfm__goname">{target}</span> : null}
          </button>
          <button className="btn-secondary" onClick={cancel}>
            Cancel
          </button>
        </div>
      </div>
    </div>
  );
}
