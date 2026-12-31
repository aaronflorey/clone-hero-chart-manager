import { useEffect, useState } from "react";

import { errMsg } from "../../../shared/errors";
import type {
  Database,
  RhythmVerseSystem,
  UpdateAvailable,
} from "../../../shared/types";
import chLogo from "../assets/CloneHero_Logo.png";
import spotifyMark from "../assets/Spotify_Primary_Logo.webp";
import yargLogo from "../assets/YARG_Logo.png";
import { useStore } from "../store";
import { CatalogActivity } from "./CatalogActivity";
import { Icon } from "./Icon";
import { PlayQueue } from "./PlayQueue";

// Verzi, kterou uživatel „zavřel", si pamatujeme, ať ho stejné upozornění neotravuje.
const DISMISS_KEY = "chm.updateDismissed";

// Levý panel: launchery her, akce, svislé seznamy DATABASE a SYSTEM a dole
// verze; pod ní fronta přehrávače, když je otevřená.

type Game = "clone-hero" | "yarg" | null;

// `short` = zkratka v sbaleném panelu (plný název je v tooltipu).
const DATABASES: {
  id: Database;
  label: string;
  short: string;
  hint: string;
}[] = [
  {
    id: "rhythmverse",
    label: "RhythmVerse",
    short: "RV",
    hint: "Largest catalogue — CH, Phase Shift and Rock Band CON",
  },
  {
    id: "enchor",
    label: "Chorus Encore",
    short: "CE",
    hint: "Curated Clone Hero charts hosted directly as .sng files",
  },
  {
    id: "both",
    label: "Both",
    short: "Both",
    hint: "Merged & de-duplicated results from both sources",
  },
];

const SYSTEMS: {
  id: RhythmVerseSystem;
  label: string;
  short: string;
  hint: string;
}[] = [
  {
    id: "ch",
    label: "Clone Hero",
    short: "CH",
    hint: "Native charts (no conversion)",
  },
  {
    id: "ps",
    label: "Phase Shift",
    short: "PS",
    hint: "Read by Clone Hero directly",
  },
  { id: "rb3", label: "Rock Band", short: "RB", hint: "CON → converted to CH" },
  { id: "all", label: "All", short: "All", hint: "All formats" },
];

function gameName(g: Exclude<Game, null>): string {
  return g === "yarg" ? "YARG" : "Clone Hero";
}

export function Sidebar(): JSX.Element {
  const database = useStore((s) => s.database);
  const setDatabase = useStore((s) => s.setDatabase);
  const system = useStore((s) => s.system);
  const setSystem = useStore((s) => s.setSystem);
  const doSearch = useStore((s) => s.doSearch);
  const surpriseMe = useStore((s) => s.surpriseMe);
  const setShowPlaylistImport = useStore((s) => s.setShowPlaylistImport);
  const openWhatsNew = useStore((s) => s.openWhatsNew);
  // Volby hledání (databáze, systém, Surprise me) z Library vrací na hledání.
  const setShowLibrary = useStore((s) => s.setShowLibrary);

  // Launch / focus her — přesunuto z TitleBaru, logika beze změny.
  const [runningGame, setRunningGame] = useState<Game>(null);
  const [busy, setBusy] = useState(false);

  // Lze hru spustit? (exe z config override nebo auto-detekce). path === null →
  // exe nenalezené → launcher označíme jako „nelze spustit" a klik pošle do Nastavení.
  const config = useStore((s) => s.config);
  const showSettings = useStore((s) => s.showSettings);
  const setShowSettings = useStore((s) => s.setShowSettings);
  const saveConfig = useStore((s) => s.saveConfig);
  // Sbalený panel: úzký pruh s ikonami a zkratkami (uloženo v nastavení).
  const queueOpen = useStore((s) => s.player.queueOpen);
  const toggleQueue = useStore((s) => s.playerToggleQueue);
  // The queue needs the full width, so it opens a collapsed sidebar for a while.
  const compact = !!config?.sidebarCompact && !queueOpen;

  const toggleCompact = (): void => {
    if (queueOpen) {
      toggleQueue();
    }

    void saveConfig({ sidebarCompact: !compact });
  };

  const [chOk, setChOk] = useState(true);
  const [yargOk, setYargOk] = useState(true);
  useEffect(() => {
    void window.api.chExeStatus().then((s) => setChOk(s.path !== null));
    void window.api.yargExeStatus().then((s) => setYargOk(s.path !== null));
  }, [config?.chExePath, config?.yargExePath, config?.songsDir]);

  // Verze + celý životní cyklus aktualizace (přesunuto sem z horního pruhu):
  // dostupné → stahování → připraveno k restartu.
  const [version, setVersion] = useState("");

  const [available, setAvailable] = useState<UpdateAvailable | null>(null);
  const [percent, setPercent] = useState<number | null>(null);
  const [downloading, setDownloading] = useState(false);
  const [downloaded, setDownloaded] = useState(false);

  useEffect(() => {
    void window.api.runningGame().then(setRunningGame);
    void window.api.appVersion().then(setVersion);
    const offGame = window.api.onGameStatus(setRunningGame);

    const offAvail = window.api.onUpdateAvailable((i) => {
      if (localStorage.getItem(DISMISS_KEY) === i.version) {
        return;
      } // tuhle verzi už zavřel

      setAvailable(i);
    });

    const offProg = window.api.onUpdateProgress((p) => setPercent(p.percent));

    const offDone = window.api.onUpdateDownloaded(() => {
      setDownloaded(true);
      setDownloading(false);
    });

    return () => {
      offGame();
      offAvail();
      offProg();
      offDone();
    };
  }, []);

  const dismissUpdate = (): void => {
    if (available) {
      localStorage.setItem(DISMISS_KEY, available.version);
    }

    setAvailable(null);
  };

  const downloadUpdate = async (): Promise<void> => {
    setDownloading(true);
    setPercent(0);

    try {
      const res = await window.api.downloadUpdate();

      if (!res.ok) {
        setDownloading(false);
        setPercent(null);
        window.alert(`Update download failed: ${res.error}`);
      }
    } catch (error) {
      setDownloading(false);
      setPercent(null);
      window.alert(`Update download failed: ${errMsg(error)}`);
    }
  };

  const launchGame = async (game: Exclude<Game, null>): Promise<void> => {
    if (busy) {
      return;
    }

    setBusy(true);

    try {
      const res = await window.api.bringGameToFront(game);

      if (!res.ok) {
        window.alert(res.error);
      } else if (!runningGame && res.game) {
        setRunningGame(res.game);
      }
    } finally {
      setBusy(false);
    }
  };

  const launcher = (game: Exclude<Game, null>, logo: string): JSX.Element => {
    const isRunning = runningGame === game;
    const launchable = game === "clone-hero" ? chOk : yargOk;
    // „Nelze spustit" jen když hra NEběží (běžící se dá přepnout i bez exe cesty).
    const missing = !isRunning && !launchable;

    // V tlačítku je jen logo (bez textu) — název hry je z loga čitelný. Stav (běží /
    // chybí exe) nese styl čtverce, plný popis akce je v `title` (tooltip).
    const title = missing
      ? `${gameName(game)} executable not found — click to set its path in Settings`
      : isRunning
        ? `${gameName(game)} is running — click to bring it to the front`
        : `Launch ${gameName(game)}`;

    return (
      <button
        key={game}
        className={`side-launch side-launch--${game} ${isRunning ? "side-launch--running" : ""} ${
          missing ? "side-launch--missing" : ""
        }`}
        title={title}
        onClick={() =>
          missing ? setShowSettings(true) : void launchGame(game)
        }
        disabled={busy}
      >
        <img
          className="side-launch__logo"
          src={logo}
          alt=""
          draggable={false}
        />
        {missing ? (
          <span className="side-launch__warn" aria-label="Executable not found">
            <Icon name="info" size={13} />
          </span>
        ) : null}
      </button>
    );
  };

  const showSystems = database !== "enchor";

  // Nastavení nejsou výsledky hledání → vybraná databáze a systém jen textem.
  const itemClass = (on: boolean): string =>
    `side-item ${on ? "side-item--on" : ""} ${on && !showSettings ? "side-item--current" : ""}`;

  return (
    <aside
      className={`sidebar ${compact ? "sidebar--rail" : ""} ${queueOpen ? "sidebar--queue" : ""}`}
    >
      <div className="side-main">
        <div className="side-launchers">
          {launcher("clone-hero", chLogo)}
          {launcher("yarg", yargLogo)}
        </div>

        {/* Akční tlačítka hned pod launchery. „Surprise me" = náhodný chart
          (respektuje dotaz i filtry). „Import playlist" = dohledat charty
          z odkazu na playlist. */}
        <div>
          <button
            type="button"
            className="side-surprise"
            title={
              compact ? "Surprise me: discover 5 random charts" : undefined
            }
            onClick={() => {
              setShowLibrary(false);
              void surpriseMe();
            }}
          >
            <Icon name="dice" size={20} className="side-surprise__dice" />
            <span className="side-surprise__text">
              <span className="side-surprise__title">Surprise me</span>
              <span className="side-surprise__sub">
                Discover 5 random charts
              </span>
            </span>
          </button>

          <button
            type="button"
            className="side-surprise"
            title={compact ? "Chart editor: edit or create a chart" : undefined}
            onClick={() => void window.api.openChartEditor("")}
          >
            <Icon name="wave" size={20} />
            <span className="side-surprise__text">
              <span className="side-surprise__title">Chart editor</span>
              <span className="side-surprise__sub">Edit or create a chart</span>
            </span>
          </button>

          <button
            type="button"
            className="side-surprise side-import"
            title={
              compact
                ? "Import playlist: turn a playlist into charts"
                : undefined
            }
            onClick={() => setShowPlaylistImport(true)}
          >
            <span
              className="side-import__logo"
              style={{
                WebkitMaskImage: `url(${spotifyMark})`,
                maskImage: `url(${spotifyMark})`,
              }}
              aria-hidden="true"
            />
            <span className="side-surprise__text">
              <span className="side-surprise__title">Import playlist</span>
              <span className="side-surprise__sub">
                Turn a playlist into charts
              </span>
            </span>
          </button>
        </div>

        <div className="side-group">
          <div className="side-label">Database</div>
          <div>
            {DATABASES.map((d) => (
              <button
                key={d.id}
                type="button"
                title={compact ? `${d.label}: ${d.hint}` : d.hint}
                className={itemClass(database === d.id)}
                onClick={() => {
                  setShowLibrary(false);
                  setDatabase(d.id);
                  // Vždy re-search: prázdný dotaz výsledky vyčistí (RV/Both)
                  // nebo přepne na browse-all (Encore) — žádné zatuchlé výsledky.
                  void doSearch(1);
                }}
              >
                <span className="side-item__full">{d.label}</span>
                <span className="side-item__short" aria-hidden="true">
                  {d.short}
                </span>
              </button>
            ))}
          </div>
        </div>

        {showSystems ? (
          <div className="side-group">
            <div className="side-label">System</div>
            <div>
              {SYSTEMS.map((sys) => (
                <button
                  key={sys.id}
                  type="button"
                  title={compact ? `${sys.label}: ${sys.hint}` : sys.hint}
                  className={itemClass(system === sys.id)}
                  onClick={() => {
                    setShowLibrary(false);
                    setSystem(sys.id);
                    // Re-search i v browse režimu (prázdný dotaz), ne jen u textu.
                    void doSearch(1);
                  }}
                >
                  <span className="side-item__full">{sys.label}</span>
                  <span className="side-item__short" aria-hidden="true">
                    {sys.short}
                  </span>
                </button>
              ))}
            </div>
          </div>
        ) : null}
      </div>

      <div className="side-footer">
        {compact ? (
          // Sbalený panel: jen ikony. Aktualizace = svítící tlačítko, klik panel rozbalí
          // (karta s podrobnostmi a tlačítky se do úzkého pruhu nevejde).
          <>
            <button
              type="button"
              className="side-railbtn side-railbtn--toggle"
              onClick={toggleCompact}
              title="Expand sidebar"
            >
              <Icon name="chevronLeft" size={16} />
            </button>
            {available ? (
              <button
                type="button"
                className="side-railbtn side-railbtn--update"
                onClick={toggleCompact}
                title={
                  downloaded
                    ? `Update ${available.version} ready to install`
                    : `Update ${available.version} available`
                }
              >
                <Icon name="download" size={16} />
              </button>
            ) : null}
          </>
        ) : downloaded && available ? (
          // Staženo → stačí restart.
          <div className="side-update-card side-update-card--ready">
            <div className="side-update-card__title">Update ready</div>
            <div className="side-update-card__desc">
              v{available.version} downloaded. Restart to install it.
            </div>
            <button
              type="button"
              className="side-update-card__btn"
              onClick={() => void window.api.installUpdate()}
            >
              Restart &amp; install
            </button>
          </div>
        ) : downloading ? (
          // Stahování na pozadí → průběh.
          <div className="side-update-card">
            <div className="side-update-card__title">Downloading update</div>
            <div className="side-update-card__desc">
              v{available?.version} · {percent ?? 0}%
            </div>
            <div className="side-update-progress">
              <div
                className="side-update-progress__fill"
                style={{ width: `${percent ?? 0}%` }}
              />
            </div>
          </div>
        ) : available ? (
          // Dostupná nová verze → výrazné upozornění v patičce panelu.
          <div className="side-update-card">
            <button
              type="button"
              className="side-update-card__close"
              onClick={dismissUpdate}
              title="Dismiss"
            >
              <Icon name="close" size={12} />
            </button>
            <div className="side-update-card__title">Update available</div>
            <div className="side-update-card__desc">
              Version {available.version} is ready to install.
            </div>
            {available.canAutoUpdate ? (
              <button
                type="button"
                className="side-update-card__btn"
                onClick={() => void downloadUpdate()}
              >
                Download update
              </button>
            ) : (
              <button
                type="button"
                className="side-update-card__btn"
                onClick={() =>
                  available.url && window.api.openExternal(available.url)
                }
              >
                View release
              </button>
            )}
          </div>
        ) : (
          // Klidový stav → verze (ruční kontrola je v Nastavení → Updates).
          <>
            {/* Dlouhá práce na lokálním katalogu (první build / obnova celého
                katalogu) — ať uživatel ví, proč jsou filtry chvíli pomalejší. */}
            <CatalogActivity onOpen={() => setShowSettings(true)} />
            {/* Verze je klikací → otevře „What's new" (bez `since` = poslední
                vydání). Jediná cesta, jak se k poznámkám dostat i bez updatu. */}
            <div className="side-footrow">
              <button
                type="button"
                className="side-version"
                title="See what's new in this version"
                onClick={() => openWhatsNew()}
              >
                version {version || "…"}
              </button>
              <button
                type="button"
                className="side-railbtn"
                onClick={toggleCompact}
                title="Collapse sidebar"
              >
                <Icon name="chevronLeft" size={15} />
              </button>
            </div>
          </>
        )}
      </div>

      {queueOpen ? <PlayQueue /> : null}
    </aside>
  );
}
