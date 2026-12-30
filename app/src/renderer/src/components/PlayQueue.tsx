import { useEffect, useRef, useState } from "react";

import { useStore } from "../store";
import type { PlayerState } from "../store";
import { formatLength } from "../utils";
import { Icon } from "./Icon";

const SORTS: { id: PlayerState["sortBy"]; label: string }[] = [
  { id: "index", label: "Folder order" },
  { id: "title", label: "Title" },
  { id: "artist", label: "Artist" },
];

/** The songs of the music player, below the sidebar's own rows. */
export function PlayQueue(): JSX.Element {
  const player = useStore((s) => s.player);
  const playPos = useStore((s) => s.playerPlayPos);
  const sortQueue = useStore((s) => s.playerSortQueue);
  const [sorting, setSorting] = useState(false);
  const sortRef = useRef<HTMLDivElement>(null);
  const currentRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!sorting) {
      return;
    }

    const onDown = (e: MouseEvent): void => {
      if (!sortRef.current?.contains(e.target as Node)) {
        setSorting(false);
      }
    };

    document.addEventListener("mousedown", onDown);

    return () => document.removeEventListener("mousedown", onDown);
  }, [sorting]);

  useEffect(() => {
    currentRef.current?.scrollIntoView({ block: "nearest" });
  }, [player.pos, player.order]);

  return (
    <section className="playq" aria-label="Play queue">
      <div className="playq__head">
        <span className="playq__label" title={player.label}>
          {player.label}
        </span>
        <span className="playq__count">
          {player.queue.length} {player.queue.length === 1 ? "song" : "songs"}
        </span>
        <div className="dd playq__sort" ref={sortRef}>
          <button
            type="button"
            className="side-railbtn"
            title="Sort queue"
            aria-expanded={sorting}
            onClick={() => setSorting((o) => !o)}
          >
            <Icon name="arrowUpDown" size={14} />
          </button>
          {sorting ? (
            <ul className="dd__menu" role="listbox">
              {SORTS.map((sort) => {
                const on = !player.shuffle && player.sortBy === sort.id;

                return (
                  <li key={sort.id}>
                    <button
                      type="button"
                      role="option"
                      aria-selected={on}
                      className={`dd__item ${on ? "dd__item--sel" : ""}`}
                      onClick={() => {
                        sortQueue(sort.id);
                        setSorting(false);
                      }}
                    >
                      {sort.label}
                      {on ? (
                        <Icon
                          name={
                            player.sortDir === "asc" ? "sortAsc" : "sortDesc"
                          }
                          size={13}
                        />
                      ) : null}
                    </button>
                  </li>
                );
              })}
            </ul>
          ) : null}
        </div>
      </div>
      <div className="playq__list">
        {player.order.map((trackIndex, i) => {
          const track = player.queue[trackIndex];
          const on = i === player.pos;

          return (
            <button
              key={`${track.rel}#${i}`}
              ref={on ? currentRef : undefined}
              type="button"
              className={`playq__row ${on ? "playq__row--on" : ""}`}
              aria-current={on}
              onClick={() => void playPos(i)}
            >
              <span className="playq__idx">
                {on ? <Icon name="wave" size={14} /> : i + 1}
              </span>
              <span className="playq__text">
                <span className="playq__title">{track.title}</span>
                <span className="playq__artist">
                  {track.artist || "Unknown artist"}
                </span>
              </span>
              {track.lengthSeconds ? (
                <span className="playq__time">
                  {formatLength(track.lengthSeconds)}
                </span>
              ) : null}
            </button>
          );
        })}
      </div>
    </section>
  );
}
