# Changelog

## [2.0.0](https://github.com/aaronflorey/clone-hero-chart-manager/compare/v1.7.1...v2.0.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* the app installs next to Clone Hero Chart Manager instead of replacing it. The installer no longer removes that app, and releases no longer carry latest.yml, which its versions up to 1.7 update through.
* Linux needs GTK 4.14 and WebKitGTK 6.0, macOS needs 13.1.

### Features

* add a {source} template tag for the game a chart is from ([6cbda0e](https://github.com/aaronflorey/clone-hero-chart-manager/commit/6cbda0efa8386388ef33ee1792c02f92f4b8b7b3))
* add a chart editor and visualiser ([531aa22](https://github.com/aaronflorey/clone-hero-chart-manager/commit/531aa22986be7cd78201e53f87e1aa15c6ad43ec))
* **library:** add bulk organize and cleanup tools ([2729488](https://github.com/aaronflorey/clone-hero-chart-manager/commit/272948850298540dff7ba9b673415295b966e8a5))
* redesign the UI and rename the app to Chart Studio ([cd3b3ed](https://github.com/aaronflorey/clone-hero-chart-manager/commit/cd3b3ed87c1863e507abc6a86550192cd14f2120))
* replace the Electron main process with a Go app on MyGo ([7c69fce](https://github.com/aaronflorey/clone-hero-chart-manager/commit/7c69fce107685beb68a1164d82d5f54c31780f06))
* unpack archives in Go and download Onyx on first use ([86e5755](https://github.com/aaronflorey/clone-hero-chart-manager/commit/86e5755b36c279bb6272525b3b3f7ba37b53fdbc))
