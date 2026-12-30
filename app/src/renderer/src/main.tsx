// First: the modules below read window.api as they load.
import "./api";
import * as Sentry from "@sentry/react";
import React from "react";
import ReactDOM from "react-dom/client";

import { App } from "./App";

import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/shell.css";
import "./styles/search.css";
import "./styles/player.css";
import "./styles/library.css";
import "./styles/tools.css";
import "./styles/settings.css";
import "./styles/dialogs.css";

// Okno v pozadí (uživatel hraje): pozastavit nekonečné dekorativní animace.
// Jinak se překreslují v každém
// snímku i ve chvíli, kdy se na ně nikdo nedívá — na Macu (Retina, 120 Hz) to
// znatelně vytěžovalo CPU a baterii, když běžel Clone Hero současně s appkou.
// Stav okna posílá backend (události okna jsou spolehlivější než
// focus/blur stránky, zvlášť na macu a při skrytí do tray).
window.api.onWindowActive((active) => {
  document.documentElement.classList.toggle("app-blurred", !active);
});

// The home folder in a path names the user. Matches plain, URL-encoded and
// JSON-escaped Windows paths.
const HOME_DIR =
  /(?:[A-Za-z](?::|%3A))?(?:\/|\\\\|%2F|%5C)(?:home|Users)(?:\/|\\\\|%2F|%5C)(?:(?!%2F|%5C)[^/\\"'])+/gi;

const withoutHomeDirs = <T,>(event: T): T =>
  JSON.parse(JSON.stringify(event).replaceAll(HOME_DIR, "~"));

// The DSN comes from the Go side; render after Sentry is up, so that no error
// of the UI is missed.
void Promise.all([window.api.sentryDsn(), window.api.appVersion()])
  .then(([dsn, release]) => {
    if (dsn) {
      Sentry.init({ dsn, release, beforeSend: withoutHomeDirs });
    }
  })
  .catch((error) => console.error(error))
  .finally(() => {
    ReactDOM.createRoot(document.querySelector("#root")!).render(
      <React.StrictMode>
        <App />
      </React.StrictMode>
    );
  });
