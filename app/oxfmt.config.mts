import { defineConfig } from "oxfmt";
import ultracite from "ultracite/oxfmt";

export default defineConfig({
  ...ultracite,
  // tombi formats TOML and sort-package-json orders package.json.
  ignorePatterns: [
    ...(ultracite.ignorePatterns ?? []),
    "**/*.toml",
    "build/**",
    "dist-web/**",
    "resources/**",
    "**/testdata/**",
    "src/renderer/src/mygo.ts", // generated
  ],
  sortPackageJson: false,
});
