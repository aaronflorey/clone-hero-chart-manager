import { useEffect, useState } from "react";

import { userMsg } from "../../../shared/errors";
import type { ExtraFolderInfo, LibScan } from "../../../shared/types";

/** Songs of the whole library with their tags, for the tools that work across folders. */
export function useLibraryScan(): {
  /** '' = all of Songs, a top-level folder in it, or another library folder (`::id`). */
  scope: string;
  setScope: (scope: string) => void;
  scan: LibScan | null;
  /** Top-level folders of Songs that have songs in them. */
  folders: string[];
  scanError: string | null;
  rescan: () => void;
} {
  const [scope, setScope] = useState("");
  const [scan, setScan] = useState<LibScan | null>(null);
  const [folders, setFolders] = useState<string[]>([]);
  const [scanError, setScanError] = useState<string | null>(null);
  const [round, setRound] = useState(0);
  const root = scope.startsWith("::") ? scope : "";
  useEffect(() => {
    let alive = true;
    setScan(null);
    setScanError(null);
    window.api
      .libScan(root)
      .then((s) => {
        if (!alive) {
          return;
        }

        setScan(s);

        if (root) {
          return;
        }

        const tops = new Set(
          s.songs
            .filter((x) => x.rel.includes("/"))
            .map((x) => x.rel.split("/")[0])
        );

        setFolders(
          [...tops].sort((a, b) =>
            a.localeCompare(b, undefined, {
              sensitivity: "base",
              numeric: true,
            })
          )
        );
      })
      .catch((error) => alive && setScanError(userMsg(error)));

    return () => {
      alive = false;
    };
  }, [root, round]);
  // The picked folder is gone once its last song has been moved or removed.
  useEffect(() => {
    if (scan && !scan.root && scope && !folders.includes(scope)) {
      setScope("");
    }
  }, [scan, folders, scope]);

  return {
    scope,
    setScope,
    scan,
    folders,
    scanError,
    rescan: () => setRound((r) => r + 1),
  };
}

export function ScopeSelect({
  scope,
  folders,
  extFolders,
  disabled,
  onChange,
}: {
  scope: string;
  folders: string[];
  extFolders: ExtraFolderInfo[];
  disabled: boolean;
  onChange: (scope: string) => void;
}): JSX.Element {
  return (
    <select
      className="lib__sortsel ltool__select"
      aria-label="Folder"
      value={scope}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">All of Songs</option>
      {folders.length ? (
        <optgroup label="Folders in Songs">
          {folders.map((f) => (
            <option key={f} value={f}>
              {f}
            </option>
          ))}
        </optgroup>
      ) : null}
      {extFolders.length ? (
        <optgroup label="Other folders">
          {extFolders.map((f) => (
            <option key={f.id} value={`::${f.id}`}>
              {f.name}
            </option>
          ))}
        </optgroup>
      ) : null}
    </select>
  );
}
