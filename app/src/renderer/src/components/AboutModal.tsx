import { useEffect, useState } from "react";

import githubLogo from "../assets/github.svg";
import redditLogo from "../assets/reddit_logo.png";
import xLogo from "../assets/X_logo.jpg";
import zipeekLogo from "../assets/zipeek_logo.webp";
import { IS_LINUX, IS_MAC } from "../platform";
import { useStore } from "../store";
import { Icon } from "./Icon";

const REPO_URL = "https://github.com/aaronflorey/clone-hero-chart-manager";
const EDITOR_URL = "https://github.com/xlzipx/clone-hero-chart-studio";
const X_URL = "https://x.com/xlZiPx";
const REDDIT_URL = "https://www.reddit.com/user/xlZiPx/";

// GitHub logo přes CSS masku (ne <img>): jednobarevné SVG by přes <img> NEzdědilo
// currentColor a vyšlo by natvrdo skoro černé = na tmavém neviditelné. Maskou barvu
// řídí CSS (`background: currentColor`). URL v uvozovkách je NUTNOST, ne kosmetika:
// github.svg je pod 4 kB, takže ho Vite v produkci inlinuje jako data URI — a ten
// obsahuje apostrofy (viewBox='0 0 16 16'). Neuvozovkovaný url() je pak podle CSS
// specifikace nevalidní → maska se nenačte a zbyde prázdný čtverec. V devu to
// nevyjde najevo (tam se servíruje jako cesta k souboru).
const GH_MASK = {
  WebkitMaskImage: `url("${githubLogo}")`,
  maskImage: `url("${githubLogo}")`,
};

// Co appka umí. Odrážky místo odstavce: tohle si nikdo nečte, tohle si scanuje.
const FEATURES = [
  "Search RhythmVerse and Chorus Encore together, or one at a time.",
  "Preview a song before you download it, so you know what you are getting.",
  "Rock Band charts are converted to Clone Hero for you.",
  "Paste a Spotify playlist and get a chart for every song that has one.",
  "Keep the library tidy: duplicates, setlists, metadata and artwork.",
];

/** About okno — otevírá se klikem na logo v titlebaru. */
export function AboutModal(): JSX.Element | null {
  const show = useStore((s) => s.showAbout);
  const close = useStore((s) => s.setShowAbout);
  const [version, setVersion] = useState("");

  useEffect(() => {
    if (show) {
      void window.api.appVersion().then(setVersion);
    }
  }, [show]);

  if (!show) {
    return null;
  }

  const open = (url: string) => (): void => window.api.openExternal(url);
  const platform = IS_MAC ? "macOS" : IS_LINUX ? "Linux" : "Windows";

  const ghIcon = (
    <span className="about__ghicon" style={GH_MASK} aria-hidden="true" />
  );

  return (
    <div
      className="modal-overlay"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          close(false);
        }
      }}
    >
      <div className="modal" onMouseDown={(e) => e.stopPropagation()}>
        <div className="modal__head">
          <h2>
            <Icon name="info" size={16} /> About
          </h2>
          <button className="modal__close" onClick={() => close(false)}>
            <Icon name="close" size={15} />
          </button>
        </div>

        <div className="modal__body about">
          <section className="about__section">
            <div className="about__hero">
              {/* Značka PŘESNĚ jako v titlebaru: `brand-mark` + `brand-text` =
                  tytéž třídy. About si NESMÍ kreslit vlastní variantu. */}
              <div className="about__logo">
                <span className="brand-mark" aria-hidden="true">
                  <i />
                  <i />
                  <i />
                  <i />
                </span>
                <span className="brand-text">
                  <span className="brand-w1">Chart</span> Studio.
                </span>
              </div>
              <p>
                {version ? (
                  <span className="about__ver">v{version}</span>
                ) : null}
                for {platform}. Free and open source, MIT licence.
              </p>
            </div>

            <p className="about__lead">
              One place to find, preview, download and organise charts for Clone
              Hero and YARG.
            </p>

            <ul className="wn__list">
              {FEATURES.map((f) => (
                <li key={f}>{f}</li>
              ))}
            </ul>

            <button className="about__gh" onClick={open(REPO_URL)}>
              {ghIcon}
              View Chart Studio on GitHub
              <Icon name="external" size={11} />
            </button>
          </section>

          <section className="about__section about__editor">
            <div>
              <h3>Chart editor</h3>
              <p>
                A separate app for building your own charts: drums and 5‑fret
                guitar or bass, with lyric sync and playtesting.
              </p>
            </div>
            <button className="about__gh" onClick={open(EDITOR_URL)}>
              {ghIcon}
              View on GitHub
              <Icon name="external" size={11} />
            </button>
          </section>

          <section className="about__section about__contact">
            <p>Got a question or an issue? Feel free to reach out.</p>
            <div className="about__contactrow">
              <img className="about__avatar" src={zipeekLogo} alt="" />
              <span className="about__who">
                <strong>ZIPEEK</strong>
                <span>Creator of Chart Studio</span>
              </span>
              <button className="about__social" onClick={open(X_URL)}>
                <img src={xLogo} alt="" />
                <strong>X</strong> @xlZiPx
              </button>
              <button className="about__social" onClick={open(REDDIT_URL)}>
                <img src={redditLogo} alt="" />
                <strong>Reddit</strong> u/xlZiPx
              </button>
            </div>
          </section>

          <p className="about__section about__credits">
            Charts come from{" "}
            <button
              className="linkbtn"
              onClick={open("https://rhythmverse.co")}
            >
              RhythmVerse
            </button>{" "}
            and{" "}
            <button className="linkbtn" onClick={open("https://www.enchor.us")}>
              Chorus Encore
            </button>
            . Not affiliated with either, nor with Clone Hero or Harmonix.
          </p>
        </div>
      </div>
    </div>
  );
}
