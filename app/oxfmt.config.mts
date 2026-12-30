import { defineConfig } from "oxfmt";
import ultracite from "ultracite/oxfmt";

export default defineConfig({
  ...ultracite,
  // tombi formats TOML and sort-package-json orders package.json.
  ignorePatterns: [
    ...(ultracite.ignorePatterns ?? []),
    "**/*.toml",
    // release-please writes it.
    "CHANGELOG.md",
    "build/**",
    "dist-web/**",
    "resources/**",
    "**/testdata/**",
    // Generated.
    "src/renderer/src/mygo.ts",
  ],
  sortPackageJson: false,
});
