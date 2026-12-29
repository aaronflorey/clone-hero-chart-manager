import { existsSync } from "node:fs";

import pkg from "./package.json" with { type: "json" };

// The public half of the key pair that signs updates (`mygo keygen`). Builds
// without it cannot update themselves and link to the release instead.
const publicKey = process.env.MYGO_UPDATER_PUBLIC_KEY?.trim();

// `mise run seed` makes it; development builds work without.
const seed = "build/catalog-seed.db.gz";

export default {
  name: "Clone Hero Chart Manager",
  slug: "chm",
  identifier: "com.zipeek.chm",
  version: pkg.version,
  publisher: pkg.author,
  icon: "build/icon-1024.png",

  devUrl: "http://localhost:5173",
  devCommand: "npx vite",
  buildCommand: "npm run build",
  frontendDist: "dist-web",
  out: "build",
  bindings: "src/renderer/src/mygo.ts",

  // Onyx and 7-Zip ship from resources/<platform>/{onyx,7zip}, when they are there.
  targetBuildCommand: `node -e "fs.mkdirSync('resources',{recursive:true});fs.copyFileSync('../LICENSE','resources/LICENSE.txt')"`,
  resources: [
    "../THIRD-PARTY.txt",
    "../LGPL-2.1.txt",
    ...(existsSync(seed) ? [seed] : []),
  ],

  ...(publicKey && {
    updates: { publicKey, github: "xlzipx/clone-hero-chart-manager" },
  }),

  macos: {
    // 13.0 ships a WebKit without color-mix(), which the styles rely on.
    minimumSystemVersion: "13.1",
    infoPlist: { LSApplicationCategoryType: "public.app-category.music" },
  },
  windows: { icon: "build/icon.ico", installerInclude: "build/installer.nsh" },
  linux: {
    comment: pkg.description,
    categories: ["AudioVideo"],
    formats: ["deb", "rpm", "appimage"],
    // The preview clips are AAC, which the plugins that WebKitGTK depends on
    // cannot decode.
    depends: {
      deb: ["gstreamer1.0-libav"],
      rpm: ["(gstreamer1-plugin-libav or gstreamer-plugins-libav)"],
    },
  },
};
