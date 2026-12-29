import { useEffect, useRef, useState } from "react";

import { useStore } from "../store";
import { INSTRUMENTS, MAX_DIFFICULTY } from "../utils";
import { DifficultyDots } from "./DifficultyDots";
import { Dropdown } from "./Dropdown";
import { Icon } from "./Icon";

// Přípony, které pipeline umí zpracovat (archivy + .sng + Rock Band CON).
// Soubory BEZ přípony pouštíme dál a necháme backend rozhodnout podle magic
// bytů — některé hostingy stripují přípony (RB3 CON downloady z Mediafire
// často přijdou jen jako "ArtistTitle" bez .rb3con).
const ACCEPTED_EXT = /\.(zip|rar|7z|sng|rb3con|con)$/i;

const LEVELS = Array.from({ length: MAX_DIFFICULTY + 1 }, (_, i) => i); // 0..6

export function FilterBar(): JSX.Element {
  const filters = useStore((s) => s.instrumentFilters);
  const toggle = useStore((s) => s.toggleInstrumentFilter);
  const diffMin = useStore((s) => s.diffMin);
  const diffMax = useStore((s) => s.diffMax);
  const setDiffRange = useStore((s) => s.setDiffRange);

  // Difficulty je použitelná vždy: s vybranými nástroji filtruje je, bez výběru
  // platí „jakýkoli nástroj v rozsahu".
  const anyInstrument = filters.length === 0;
  const openLocalDrop = useStore((s) => s.openLocalDrop);
  const openLocalBatch = useStore((s) => s.openLocalBatch);
  const [dragOver, setDragOver] = useState(false);

  const dropzone = useRef<HTMLButtonElement>(null);

  // Web view stránce nedá cesty přetažených souborů (na Linuxu ani soubory
  // samotné), proto je hlásí okno i s místem puštění.
  useEffect(
    () =>
      window.api.onFileDrop(({ paths, x, y }) => {
        if (!dropzone.current?.contains(document.elementFromPoint(x, y))) {
          return;
        }

        setDragOver(false);
        handleDrop(paths);
      }),
    [openLocalDrop, openLocalBatch]
  );

  const handleDrop = (paths: string[]): void => {
    if (paths.length === 0) {
      return;
    }

    // Jediný soubor s příponou → modal s potvrzením metadat (nejlepší UX).
    // Víc položek nebo složka → hromadná dávka (metadata z názvů, jeden výběr cíle).
    const name = paths[0].split(/[\\/]/).pop() || paths[0];
    const singleHasExt = /\.[a-z0-9]{1,8}$/i.test(name);

    if (paths.length === 1 && singleHasExt) {
      if (!ACCEPTED_EXT.test(name)) {
        window.alert(
          `Unsupported file: "${name}". Drop a .zip / .rar / .7z / .sng / Rock Band CON file, multiple files, or a folder.`
        );

        return;
      }

      void openLocalDrop(paths[0], name);

      return;
    }

    void openLocalBatch(paths);
  };

  return (
    <div className="filterbar">
      <div className="fgroup fgroup--instruments">
        <div className="fgroup__label">Instruments</div>
        <div className="instbtns">
          {INSTRUMENTS.map((inst) => {
            const active = filters.includes(inst.id);

            return (
              <button
                key={inst.id}
                className={`instbtn ${active ? "instbtn--active" : ""}`}
                onClick={() => toggle(inst.id)}
                style={
                  {
                    "--inst-color": inst.color,
                  } as React.CSSProperties
                }
              >
                <span className="instbtn__circle">
                  <Icon name={inst.icon} size={28} color={inst.color} />
                </span>
                <span className="instbtn__label">{inst.label}</span>
              </button>
            );
          })}
        </div>
      </div>

      <div className="fgroup fgroup--difficulty">
        <div className="fgroup__label">
          Intensity
          <span
            className="info"
            title={
              anyInstrument
                ? "How demanding a chart is, from 0 (lightest) to 6 (most intense). With no instrument selected, shows songs where ANY instrument falls within this range. Select instruments to target them specifically."
                : "Filters the selected instruments by intensity (0 = lightest, 6 = most intense). Only songs whose selected instruments fall within this MIN–MAX range are shown."
            }
          >
            <Icon name="info" size={13} />
          </span>
        </div>
        <div className="fgroup__row">
          <span className="diffpick">
            <span className="diffpick__cap">Min</span>
            <Dropdown
              value={diffMin}
              options={LEVELS}
              ariaLabel="Minimum intensity"
              onChange={(v) => setDiffRange(v, diffMax)}
            />
          </span>
          <span className="diffpick">
            <span className="diffpick__cap">Max</span>
            <Dropdown
              value={diffMax}
              options={LEVELS}
              ariaLabel="Maximum intensity"
              onChange={(v) => setDiffRange(diffMin, v)}
            />
          </span>
        </div>
      </div>

      <div className="fgroup fgroup--exact">
        <div className="fgroup__label">Exact&nbsp;&nbsp;Intensity</div>
        <div className="fgroup__row fgroup__row--dots">
          <DifficultyDots disabled={false} />
        </div>
      </div>

      <button
        ref={dropzone}
        type="button"
        className={`dropzone ${dragOver ? "dropzone--hover" : ""}`}
        onClick={async () => {
          const picked = await window.api.chooseSongFile();

          if (picked) {
            void openLocalDrop(picked.path, picked.name);
          }
        }}
        onDragOver={(e) => {
          e.preventDefault();
          e.dataTransfer.dropEffect = "copy";
          setDragOver(true);
        }}
        onDragEnter={(e) => {
          e.preventDefault();
          setDragOver(true);
        }}
        onDragLeave={(e) => {
          e.preventDefault();
          setDragOver(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          setDragOver(false);
        }}
      >
        <span className="dropzone__main">
          <Icon name="download" size={20} />
          <strong>
            Drop files or a folder,
            <br />
            or click to browse
          </strong>
        </span>
        <span className="dropzone__ext">
          .zip · .rar · .7z · .sng · .CON · .DTX
        </span>
      </button>
    </div>
  );
}
