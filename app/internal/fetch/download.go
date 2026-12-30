package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/songid"
)

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"

const (
	// stallTimeout bounds the wait for response headers and between two pieces
	// of a body. A whole download may take as long as it needs.
	stallTimeout = 5 * time.Minute
	// pageLimit bounds the hosting pages that are read into memory.
	pageLimit = 32 << 20
)

// Progress describes a running download.
type Progress struct {
	// Progress is 0..1, or -1 if the size is unknown.
	Progress      float64
	ReceivedBytes int64
	// TotalBytes is 0 if unknown.
	TotalBytes int64
	// FileName is the file of a folder download that is being fetched.
	FileName string
}

// DriveEntry is one item of a Google Drive folder.
type DriveEntry struct {
	ID       string
	Name     string
	IsFolder bool
}

// Downloader fetches song files from the hosts charts are published on.
type Downloader struct{ client *http.Client }

// NewDownloader returns a downloader using transport, or the network if nil.
func NewDownloader(transport http.RoundTripper) *Downloader {
	if transport == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ResponseHeaderTimeout = stallTimeout
		transport = t
	}
	return &Downloader{&http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 20 {
				return errors.New("redirect count exceeded")
			}
			req.Header.Del("Referer")
			return nil
		},
	}}
}

// unreachable reports a network failure in words the user can act on.
func unreachable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fail(ErrUnreachable, err)
}

// stallBody cancels its request when nothing arrives for stallTimeout.
type stallBody struct {
	io.ReadCloser
	timer  *time.Timer
	cancel context.CancelFunc
}

func (b stallBody) Read(p []byte) (int, error) {
	b.timer.Reset(stallTimeout)
	return b.ReadCloser.Read(p)
}

func (b stallBody) Close() error {
	b.timer.Stop()
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// get starts a request. The caller closes the body.
func (d *Downloader) get(ctx context.Context, rawURL string, header ...string) (*http.Response, error) {
	requestCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("request %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", userAgent)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := d.client.Do(req)
	if err != nil {
		cancel()
		return nil, unreachable(ctx, err)
	}
	res.Body = stallBody{res.Body, time.AfterFunc(stallTimeout, cancel), cancel}
	return res, nil
}

func readPage(ctx context.Context, res *http.Response) (string, *goquery.Document, error) {
	body, err := io.ReadAll(io.LimitReader(res.Body, pageLimit))
	if err != nil {
		return "", nil, unreachable(ctx, err)
	}
	page := string(body)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		return "", nil, fmt.Errorf("parse page: %w", err)
	}
	return page, doc, nil
}

// IsDriveFolder reports a link to a Google Drive folder.
func IsDriveFolder(link string) bool { return driveFolderRe.MatchString(link) }

var (
	driveFolderRe = regexp.MustCompile(`drive\.google\.com/.*/folders/`)
	folderIDRe    = regexp.MustCompile(`/folders/([a-zA-Z0-9_-]+)`)
	driveIDRes    = []*regexp.Regexp{
		regexp.MustCompile(`/file/d/([^/]+)`),
		regexp.MustCompile(`[?&]id=([^&]+)`),
		regexp.MustCompile(`/uc\?id=([^&]+)`),
		regexp.MustCompile(`/open\?id=([^&]+)`),
	}
	forbiddenNameRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	// "name.ext", possibly followed by a description such as "Audio".
	labelFileRe  = regexp.MustCompile(`(?s)^(.+\.[a-zA-Z0-9]{2,5})(?:[` + songid.SpaceClass + `].*)?$`)
	labelOtherRe = regexp.MustCompile(`(?is)^(.+?)(?:[` + songid.SpaceClass + `]+(?:Folder|File|Audio|Image|Video|Text|PDF).*)?$`)
	extensionRe  = regexp.MustCompile(`\.[a-zA-Z0-9]{2,5}$`)
)

// localName keeps a name taken from a server from pointing at another
// directory: "..", "." and what Windows reads as either.
func localName(name, fallback string) string {
	if strings.Trim(name, ". ") == "" {
		return fallback
	}
	return name
}

// ListDriveFolder lists a public Google Drive folder by reading its page: rows
// start at a data-id attribute and are named by the aria-label attributes that
// follow it.
func (d *Downloader) ListDriveFolder(ctx context.Context, folderID string) ([]DriveEntry, error) {
	res, err := d.get(ctx, "https://drive.google.com/drive/folders/"+folderID, "Accept-Language", "en-US,en;q=0.9")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	_, doc, err := readPage(ctx, res)
	if err != nil {
		return nil, err
	}

	type row struct {
		id     string
		labels []string
	}
	var rows []row
	doc.Find("[data-id], [aria-label]").Each(func(_ int, s *goquery.Selection) {
		// In attribute order: a label ahead of the data-id of its element
		// still belongs to the row before.
		for _, attr := range s.Nodes[0].Attr {
			switch {
			case attr.Key == "data-id" && attr.Val != "" && attr.Val != "_gd":
				if len(rows) == 0 || rows[len(rows)-1].id != attr.Val {
					rows = append(rows, row{id: attr.Val})
				}
			case attr.Key == "aria-label" && len(rows) > 0:
				rows[len(rows)-1].labels = append(rows[len(rows)-1].labels, attr.Val)
			}
		}
	})

	entries := make([]DriveEntry, 0, len(rows))
	for _, r := range rows {
		name := r.id
	match:
		for _, re := range []*regexp.Regexp{labelFileRe, labelOtherRe} {
			for _, label := range r.labels {
				if m := re.FindStringSubmatch(label); m != nil {
					name = m[1]
					break match
				}
			}
		}
		isFolder := !extensionRe.MatchString(name)
		clean := songid.Trim(forbiddenNameRe.ReplaceAllString(name, "_"))
		entries = append(entries, DriveEntry{ID: r.id, Name: localName(clean, "file"), IsFolder: isFolder})
	}
	return entries, nil
}

// DownloadDriveFolder downloads a Google Drive folder and its subfolders into
// destDir. onProgress may be nil.
func (d *Downloader) DownloadDriveFolder(ctx context.Context, link, destDir string, onProgress func(Progress)) error {
	return d.driveFolder(ctx, link, destDir, onProgress, 0)
}

func (d *Downloader) driveFolder(ctx context.Context, link, destDir string, onProgress func(Progress), depth int) error {
	if depth > 4 {
		slog.Warn("not descending further into the Google Drive folder", "link", link)
		return nil
	}
	id := folderIDRe.FindStringSubmatch(link)
	if id == nil {
		return errors.New("Invalid Google Drive folder link")
	}
	entries, err := d.ListDriveFolder(ctx, id[1])
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("The Google Drive folder is empty or not publicly accessible")
	}

	var files, folders []DriveEntry
	for _, e := range entries {
		if e.IsFolder {
			folders = append(folders, e)
		} else {
			files = append(files, e)
		}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", destDir, err)
	}
	for done, f := range files {
		if onProgress != nil {
			onProgress(Progress{Progress: float64(done) / float64(len(files)), FileName: f.Name})
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := d.DownloadTo(ctx, "https://drive.google.com/uc?id="+f.ID+"&export=download", filepath.Join(destDir, f.Name), nil); err != nil {
			return err
		}
	}
	for _, sub := range folders {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.driveFolder(ctx, "https://drive.google.com/drive/folders/"+sub.ID, filepath.Join(destDir, sub.Name), onProgress, depth+1); err != nil {
			return err
		}
	}
	return nil
}

var shortenerRe = regexp.MustCompile(`(?i)(^|\.)(bit\.ly|tinyurl\.com|t\.co|goo\.gl|ow\.ly|rb\.gy|cutt\.ly|is\.gd|shorturl\.at|adf\.ly)$`)

// ExpandShortlink follows a link shortener to where it leads. Other links, and
// those that cannot be followed, are returned unchanged.
func (d *Downloader) ExpandShortlink(ctx context.Context, link string) string {
	u, err := url.Parse(link)
	if err != nil || !shortenerRe.MatchString(u.Hostname()) {
		return link
	}
	res, err := d.get(ctx, link)
	if err != nil {
		slog.Warn("expanding a short link", "link", link, "error", err)
		return link
	}
	_ = res.Body.Close()
	return res.Request.URL.String()
}

var (
	driveHostRe       = regexp.MustCompile(`drive\.google\.com|drive\.usercontent\.google\.com|docs\.google\.com`)
	megaRe            = regexp.MustCompile(`(?i)mega\.(nz|co\.nz)`)
	mediafireRe       = regexp.MustCompile(`(?i)mediafire\.com`)
	dropboxRe         = regexp.MustCompile(`(?i)dropbox\.com`)
	mediafireHrefRe   = regexp.MustCompile(`(?i)^(?:https?:)?//download\d+\.mediafire\.com/[^"]+$`)
	mediafireAnywhere = regexp.MustCompile(`(?i)https?://download\d+\.mediafire\.com/[^"'` + songid.SpaceClass + `]+`)
)

// Resolve turns the link of a chart into the address to download from.
func (d *Downloader) Resolve(ctx context.Context, link string) (string, error) {
	link = d.ExpandShortlink(ctx, link)

	switch {
	case driveHostRe.MatchString(link):
		if IsDriveFolder(link) {
			return "", errors.New("This chart is a Google Drive FOLDER — handled separately. Open the link and download manually if this fails.")
		}
		for _, re := range driveIDRes {
			if m := re.FindStringSubmatch(link); m != nil {
				return "https://drive.usercontent.google.com/download?id=" + m[1] + "&export=download&confirm=t", nil
			}
		}
		return "", errors.New("Could not extract the file ID from the Google Drive link")
	case megaRe.MatchString(link):
		return "", errors.New("Hosted on MEGA, which can’t be downloaded automatically. Open the page in your browser to download it.")
	case mediafireRe.MatchString(link):
		return d.resolveMediafire(ctx, link)
	case dropboxRe.MatchString(link):
		// Ask for the file itself rather than its preview page.
		if u, err := url.Parse(link); err == nil && u.IsAbs() {
			q := u.Query()
			q.Set("dl", "1")
			u.RawQuery = q.Encode()
			return u.String(), nil
		}
	}
	return link, nil
}

func (d *Downloader) resolveMediafire(ctx context.Context, link string) (string, error) {
	res, err := d.get(ctx, link)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	page, doc, err := readPage(ctx, res)
	if err != nil {
		return "", err
	}
	var direct string
	doc.Find("[href]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if href := s.AttrOr("href", ""); mediafireHrefRe.MatchString(href) {
			direct = href
		}
		return direct == ""
	})
	if direct == "" {
		// The link may only appear inside a script.
		direct = strings.ReplaceAll(mediafireAnywhere.FindString(page), "&amp;", "&")
	}
	if direct == "" {
		return "", errors.New("Could not find a direct Mediafire link (open the page in your browser).")
	}
	if strings.HasPrefix(direct, "//") {
		direct = "https:" + direct
	}
	return direct, nil
}

// httpError words an unsuccessful response of a hosting.
func httpError(status int) error {
	switch {
	case status == 404 || status == 410:
		return fmt.Errorf("The file is no longer on the host (HTTP %d). Try a different version of this song, or open the page in your browser.", status)
	case status == 401 || status == 403:
		return fmt.Errorf("The host refused the download (HTTP %d). Open the page in your browser to download it.", status)
	case status == 429:
		return errors.New("The host is limiting downloads right now (HTTP 429). Wait a moment and try again.")
	case status >= 500:
		return fmt.Errorf("The download host is having problems (HTTP %d). Try again later.", status)
	}
	return fmt.Errorf("Download failed: HTTP %d", status)
}

var googleRe = regexp.MustCompile(`google\.com`)

// confirmDrive answers the virus scan warning page Google Drive puts before
// large files.
func (d *Downloader) confirmDrive(ctx context.Context, res *http.Response) (*http.Response, error) {
	defer res.Body.Close()
	_, doc, err := readPage(ctx, res)
	if err != nil {
		return nil, err
	}
	action := doc.Find(`[action]:not([action=""])`).First().AttrOr("action", "")
	if action == "" {
		return nil, errors.New("Google Drive download is not available (quota exceeded, private, or sign-in required). Open the page in your browser to download it.")
	}
	u, err := url.Parse(action)
	if err != nil || !u.IsAbs() {
		return nil, fmt.Errorf("Invalid URL: %s", action)
	}
	q := u.Query()
	doc.Find("[name][value]").Each(func(_ int, s *goquery.Selection) {
		if name := s.AttrOr("name", ""); name != "" {
			q.Set(name, s.AttrOr("value", ""))
		}
	})
	u.RawQuery = q.Encode()
	return d.get(ctx, u.String())
}

// transfer is the outcome of one attempt. total is 0 if the server did not say.
type transfer struct {
	received, total int64
	fileName        string
}

// downloadBody counts and reports what arrives and remembers why it stopped.
type downloadBody struct {
	r          io.Reader
	total      int64
	received   int64
	onProgress func(Progress)
	err        error
}

func (b *downloadBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.received += int64(n)
		if b.onProgress != nil {
			progress := -1.0
			if b.total > 0 {
				progress = float64(b.received) / float64(b.total)
			}
			b.onProgress(Progress{Progress: progress, ReceivedBytes: b.received, TotalBytes: b.total})
		}
	}
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

func (d *Downloader) attempt(ctx context.Context, link, destPath string, onProgress func(Progress)) (transfer, error) {
	res, err := d.get(ctx, link, "Accept", "*/*")
	if err != nil {
		return transfer{}, err
	}
	if strings.Contains(res.Header.Get("Content-Type"), "text/html") && googleRe.MatchString(link) {
		if res, err = d.confirmDrive(ctx, res); err != nil {
			return transfer{}, err
		}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 || res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusResetContent {
		slog.Warn("download refused", "link", link, "status", res.StatusCode)
		return transfer{}, httpError(res.StatusCode)
	}

	file, err := os.Create(destPath)
	if err != nil {
		return transfer{}, fmt.Errorf("save download: %w", err)
	}
	body := &downloadBody{r: res.Body, total: max(res.ContentLength, 0), onProgress: onProgress}
	_, err = io.Copy(file, body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	switch {
	case body.err == nil && err != nil:
		return transfer{}, fmt.Errorf("save download: %w", err)
	// A body shorter than announced is judged by its size.
	case body.err != nil && (body.total <= 0 || !errors.Is(body.err, io.ErrUnexpectedEOF)):
		return transfer{}, unreachable(ctx, body.err)
	}

	name := dispositionName(res.Header.Get("Content-Disposition"))
	if name == "" {
		name = GuessFileName(res.Request.URL.String())
	}
	return transfer{body.received, body.total, name}, nil
}

// DownloadTo saves what a chart link leads to as destPath and checks that it
// arrived whole. It returns the file name the server gave. onProgress may be
// nil.
func (d *Downloader) DownloadTo(ctx context.Context, sourceURL, destPath string, onProgress func(Progress)) (string, error) {
	link, err := d.Resolve(ctx, sourceURL)
	if err != nil {
		return "", err
	}
	// A second attempt: some hosts close the connection early now and then.
	for attempt := 1; ; attempt++ {
		t, err := d.attempt(ctx, link, destPath, onProgress)
		if err != nil {
			return "", err
		}
		// Small differences from the announced size are tolerated.
		if t.total == 0 || t.received >= int64(math.Floor(float64(t.total)*0.99)) {
			return t.fileName, nil
		}
		slog.Warn("download was cut short", "link", link, "received", t.received, "total", t.total, "attempt", attempt)
		if attempt == 2 {
			return "", fmt.Errorf("Download was truncated (got %d of %d bytes). The host closed the connection early. Try again, or open the page in your browser.", t.received, t.total)
		}
	}
}

var (
	extendedNameRe = regexp.MustCompile(`(?i)filename\*=(?:UTF-8'')?([^;]+)`)
	plainNameRe    = regexp.MustCompile(`(?i)filename="?([^";]+)"?`)
)

// dispositionName is the file name of a Content-Disposition header, or "".
func dispositionName(header string) string {
	// Header bytes that are not UTF-8 are Latin-1.
	if !utf8.ValidString(header) {
		runes := make([]rune, len(header))
		for i := range len(header) {
			runes[i] = rune(header[i])
		}
		header = string(runes)
	}
	if m := extendedNameRe.FindStringSubmatch(header); m != nil {
		if name, err := url.PathUnescape(songid.Trim(strings.ReplaceAll(m[1], `"`, ""))); err == nil && utf8.ValidString(name) {
			return name
		}
	}
	if m := plainNameRe.FindStringSubmatch(header); m != nil {
		return songid.Trim(m[1])
	}
	return ""
}

// GuessFileName is the last path segment of a link, or "download". It is always
// a single file name.
func GuessFileName(link string) string {
	// Browsers read a backslash in a web address as a slash.
	u, err := url.Parse(strings.ReplaceAll(link, `\`, "/"))
	if err != nil || !u.IsAbs() {
		return "download"
	}
	last := "download"
	for _, segment := range strings.Split(u.EscapedPath(), "/") {
		if segment != "" {
			last = segment
		}
	}
	name, err := url.PathUnescape(last)
	if err != nil || !utf8.ValidString(name) {
		return "download"
	}
	return localName(strings.NewReplacer("/", "_", `\`, "_", "\x00", "_").Replace(name), "download")
}
