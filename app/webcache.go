package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/auron-labs/mygo"
)

// bundleID is the identifier in mygo.config.ts, under which macOS keeps the web
// view's cache.
const bundleID = "com.aaronflorey.chartstudio"

// webCacheDirs are where the web view keeps what mygo.SiteDataCaches clears:
// downloaded images and responses, not what the page stored. No web view tells
// its size, so it is read from disk.
func webCacheDirs() ([]string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	name := filepath.Base(exe)
	switch runtime.GOOS {
	case "darwin":
		// An unbundled build is known by its executable.
		var dirs []string
		for _, id := range []string{bundleID, name} {
			dir := filepath.Join(cache, id, "WebKit")
			dirs = append(dirs, filepath.Join(dir, "NetworkCache"), filepath.Join(dir, "CacheStorage"))
		}
		return dirs, nil
	case "windows":
		// os.UserCacheDir is %LocalAppData%.
		profile := filepath.Join(cache, mygo.App.Name(), "WebView2", "EBWebView", "Default")
		return []string{filepath.Join(profile, "Cache"), filepath.Join(profile, "Service Worker", "CacheStorage")}, nil
	default:
		dir := filepath.Join(cache, name)
		return []string{filepath.Join(dir, "WebKitCache"), filepath.Join(dir, "CacheStorage")}, nil
	}
}

func webCacheSize() (int64, error) {
	dirs, err := webCacheDirs()
	if err != nil {
		return 0, fmt.Errorf("find the cache: %w", err)
	}
	var total int64
	for _, dir := range dirs {
		size, err := dirSize(dir)
		if err != nil {
			return 0, fmt.Errorf("measure the cache: %w", err)
		}
		total += size
	}
	return total, nil
}

// dirSize adds up the files below dir. The web view changes its cache meanwhile,
// so what vanishes is not counted. WebKit hard links each "-blob" file of a
// record to a file in "Blobs", which is counted there.
func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() && !strings.HasSuffix(entry.Name(), "-blob") {
			var info fs.FileInfo
			if info, err = entry.Info(); err == nil {
				total += info.Size()
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	return total, err
}
