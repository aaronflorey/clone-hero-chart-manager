package main

import "github.com/auron-labs/mygo"

// bindServices exposes the backend to the page. Each service is a thin front of
// the packages that do the work.
func bindServices(b *backend) {
	mygo.Bind(&Search{rv: b.rv, enchor: b.enchor, spotify: b.spotify, previewer: b.previewer, downloader: b.downloader})
	mygo.Bind(&Catalog{catalog: b.catalog, syncer: b.syncer})
	mygo.Bind(&Jobs{jobs: b.jobs})
	mygo.Bind(&Library{library: b.library})
	mygo.Bind(&Setlists{setlists: b.setlists, library: b.library})
	mygo.Bind(&Player{library: b.library, setlists: b.setlists, audio: b.audio})
	mygo.Bind(&Game{games: b.games})
	mygo.Bind(&Editor{roots: b.roots, editors: b.editors})
	mygo.Bind(&Settings{config: b.config, library: b.library, desktop: b.desktop})
	mygo.Bind(&App{dataDir: b.dataDir, desktop: b.desktop})
	mygo.Bind(&Updates{releases: b.releases, updates: b.updates})
}
