// Package update tells about releases of the app and installs newer ones.
package update

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/natefinch/atomic"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/model"
)

const (
	repo         = "aaronflorey/clone-hero-chart-manager"
	apiBase      = "https://api.github.com/repos/" + repo
	releasesPage = "https://github.com/" + repo + "/releases/latest"

	// DefaultNotesSince is how many releases NotesSince returns unless asked
	// for another number.
	DefaultNotesSince = 8

	checkTimeout = 8 * time.Second
)

// Releases reads the app's releases on GitHub. It is safe for concurrent use.
type Releases struct {
	version   string
	cacheFile string
	client    *http.Client

	mu      sync.Mutex
	current *model.ReleaseNotes
}

// NewReleases describes the releases relative to the running version and keeps
// its notes in dataDir.
func NewReleases(version, dataDir string, client *http.Client) *Releases {
	return &Releases{
		version:   trimV(version),
		cacheFile: filepath.Join(dataDir, "release-notes.json"),
		client:    client,
	}
}

type release struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
}

func (r release) notes(version, tag string) model.ReleaseNotes {
	return model.ReleaseNotes{
		Version: version,
		Name:    cmp.Or(r.Name, "v"+version),
		Body:    r.Body,
		URL:     cmp.Or(r.HTMLURL, "https://github.com/"+repo+"/releases/tag/"+tag),
		Date:    r.PublishedAt,
	}
}

func (r *Releases) get(ctx context.Context, path, version string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ChartStudio/"+version)
	res, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("GET %s: %s", req.URL, res.Status)
	}
	if err := json.UnmarshalRead(res.Body, into); err != nil {
		return fmt.Errorf("GET %s: %w", req.URL, err)
	}
	return nil
}

// notes returns the notes of the running version, or nil if they cannot be read.
func (r *Releases) notes(ctx context.Context) *model.ReleaseNotes {
	tag := "v" + r.version
	var found release
	if err := r.get(ctx, "/releases/tags/"+url.PathEscape(tag), r.version, &found); err != nil {
		slog.Info("release notes unavailable", "version", r.version, "error", err)
		return nil
	}
	notes := found.notes(r.version, tag)
	return &notes
}

// CurrentNotes returns the notes of the running version. They are read once and
// kept on disk, so that they show at once after a restart.
func (r *Releases) CurrentNotes(ctx context.Context) *model.ReleaseNotes {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == nil {
		r.current = r.loadCurrent(ctx)
	}
	return r.current
}

func (r *Releases) loadCurrent(ctx context.Context) *model.ReleaseNotes {
	if data, err := os.ReadFile(r.cacheFile); err == nil {
		var cached model.ReleaseNotes
		if json.Unmarshal(data, &cached) == nil && cached.Version == r.version && cached.Body != "" {
			return &cached
		}
	}
	notes := r.notes(ctx)
	// Releases are often published before their notes are written.
	if notes == nil || strings.TrimSpace(notes.Body) == "" {
		return notes
	}
	data, err := json.Marshal(notes)
	if err == nil {
		err = atomic.WriteFile(r.cacheFile, strings.NewReader(string(data)))
	}
	if err != nil {
		slog.Warn("cache release notes", "file", r.cacheFile, "error", err)
	}
	return notes
}

// NotesSince returns up to limit releases, newest first: those newer than
// since, or the latest ones when since is empty.
func (r *Releases) NotesSince(ctx context.Context, since string, limit int) []model.ReleaseNotes {
	notes := r.all(ctx)
	if since != "" {
		notes = slices.DeleteFunc(notes, func(n model.ReleaseNotes) bool { return !IsNewer(n.Version, since) })
	}
	return notes[:max(0, min(limit, len(notes)))]
}

// NotesMilestone returns the releases from the running minor version's first
// up to the running version.
func (r *Releases) NotesMilestone(ctx context.Context) []model.ReleaseNotes {
	parts := append(parseVersion(r.version), 0, 0)
	milestone := fmt.Sprintf("%d.%d.0", parts[0], parts[1])
	return slices.DeleteFunc(r.all(ctx), func(n model.ReleaseNotes) bool {
		return IsNewer(milestone, n.Version) || IsNewer(n.Version, r.version)
	})
}

// all returns the published releases among the latest 30, newest first, and
// none if they cannot be read.
func (r *Releases) all(ctx context.Context) []model.ReleaseNotes {
	notes := []model.ReleaseNotes{}
	var found []release
	if err := r.get(ctx, "/releases?per_page=30", r.version, &found); err != nil {
		slog.Info("release list unavailable", "error", err)
		return notes
	}
	for _, f := range found {
		if f.TagName != "" && !f.Draft && !f.Prerelease {
			notes = append(notes, f.notes(trimV(f.TagName), f.TagName))
		}
	}
	slices.SortStableFunc(notes, func(a, b model.ReleaseNotes) int {
		return compareVersions(b.Version, a.Version)
	})
	return notes
}

// Latest compares the running version with the latest release. It returns nil
// if GitHub cannot be asked.
func (r *Releases) Latest(ctx context.Context) *model.UpdateInfo {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var found release
	if err := r.get(ctx, "/releases/latest", r.version, &found); err != nil {
		slog.Info("update check failed", "error", err)
		return nil
	}
	if found.TagName == "" || found.Draft {
		return nil
	}
	latest := trimV(found.TagName)
	return &model.UpdateInfo{
		Current:   r.version,
		Latest:    latest,
		HasUpdate: IsNewer(latest, r.version),
		URL:       cmp.Or(found.HTMLURL, releasesPage),
	}
}

func trimV(version string) string {
	if version != "" && (version[0] == 'v' || version[0] == 'V') {
		return version[1:]
	}
	return version
}

var (
	versionSeparator = regexp.MustCompile(`[.\-+]`)
	leadingDigits    = regexp.MustCompile(`^\s*\d+`)
)

// parseVersion returns the numbers of a version, skipping other parts.
func parseVersion(version string) []int {
	var numbers []int
	for _, part := range versionSeparator.Split(trimV(version), -1) {
		digits := strings.TrimSpace(leadingDigits.FindString(part))
		if digits == "" {
			continue
		}
		// Out of range saturates, which still orders correctly.
		n, _ := strconv.Atoi(digits)
		numbers = append(numbers, n)
	}
	return numbers
}

// compareVersions orders versions by their numbers, a missing one being 0.
func compareVersions(a, b string) int {
	x, y := parseVersion(a), parseVersion(b)
	length := max(len(x), len(y))
	x = append(x, make([]int, length-len(x))...)
	y = append(y, make([]int, length-len(y))...)
	return slices.Compare(x, y)
}

// IsNewer reports whether version latest is newer than current.
func IsNewer(latest, current string) bool {
	return compareVersions(latest, current) > 0
}
