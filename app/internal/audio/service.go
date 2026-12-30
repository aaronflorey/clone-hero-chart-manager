// Package audio serves the sound of library songs to the page and measures how
// loud they are.
package audio

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/config"
	"github.com/aaronflorey/clone-hero-chart-manager/app/internal/roots"
)

// Options configure a Service.
type Options struct {
	Config *config.Store
	Roots  *roots.Roots
	// Cache keeps measured loudness.
	Cache LoudnessCache
	// OggAsWAV serves .ogg and .opus files as WAV, for web views that cannot
	// play Ogg.
	OggAsWAV bool
}

// Service is a loopback HTTP server of library audio files, and the loudness
// measurement of songs. Close it to stop the server.
type Service struct {
	opts   Options
	server *http.Server
	host   string
	token  string
	// measuring holds a value while a measurement runs.
	measuring chan struct{}

	mu   sync.Mutex
	open map[*libraryFile]struct{}
}

// New starts the server on a random port of 127.0.0.1.
func New(opts Options) (*Service, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for audio: %w", err)
	}
	s := &Service{
		opts:      opts,
		host:      listener.Addr().String(),
		token:     rand.Text(),
		measuring: make(chan struct{}, 1),
		open:      map[*libraryFile]struct{}{},
	}
	s.server = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}
	go func() {
		if err := s.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("audio server stopped", "error", err)
		}
	}()
	return s, nil
}

// Close stops the server and drops its connections.
func (s *Service) Close() error {
	return s.server.Close()
}

// URL is where the server serves the file at an absolute path.
func (s *Service) URL(abs string) string {
	return "http://" + s.host + "/" + s.token + "/" + url.PathEscape(abs)
}

// ServeHTTP serves one library audio file, including byte ranges.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A foreign Host means a web page reached the server through DNS rebinding.
	if r.Host != s.host {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	token, escaped, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	header := w.Header()
	header.Set("Access-Control-Allow-Origin", "*")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodOptions:
		header.Set("Access-Control-Allow-Headers", "Range")
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	path, err := url.PathUnescape(escaped)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	abs, ok := s.allowed(path)
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	// Without a deadline a write to a paused player blocks forever; CloseUnder
	// expires it.
	response := http.NewResponseController(w)
	file, err := s.openFile(abs, func() {
		if err := response.SetWriteDeadline(time.Unix(1, 0)); err != nil {
			slog.Warn("abort audio response", "path", abs, "error", err)
		}
	})
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errNotAFile) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("open audio file", "path", abs, "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	defer file.Close()

	ext := extension(abs)
	if s.opts.OggAsWAV && (ext == ".ogg" || ext == ".opus" || startsAsOgg(file)) {
		wav, err := newWAVReader(file)
		if err != nil {
			slog.Error("convert audio file to WAV", "path", abs, "error", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		header.Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "", time.Time{}, wav)
		return
	}
	header.Set("Content-Type", mimeTypes[ext])
	http.ServeContent(w, r, "", time.Time{}, file)
}

// startsAsOgg finds Ogg audio under another extension, leaving the file at its
// start.
func startsAsOgg(file io.ReadSeeker) bool {
	magic := make([]byte, 4)
	_, err := io.ReadFull(file, magic)
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		slog.Warn("rewind audio file", "error", seekErr)
	}
	return err == nil && string(magic) == "OggS"
}

// allowed returns the cleaned path if it is an audio file inside the library.
// Anything else must stay unreadable to the page.
func (s *Service) allowed(path string) (string, bool) {
	if mimeTypes[extension(path)] == "" || s.opts.Config.Get().SongsDir == "" {
		return "", false
	}
	abs, err := filepath.Abs(path)
	if err != nil || !s.opts.Roots.Contains(abs) {
		return "", false
	}
	return abs, true
}

// CloseUnder aborts the responses and measurements reading a file, or any file
// in a folder, and releases their handles. Windows cannot delete or move a
// folder with open files.
func (s *Service) CloseUnder(path string) {
	abs, err := filepath.Abs(path)
	if err != nil {
		slog.Warn("close audio files", "path", path, "error", err)
		return
	}
	base := roots.FoldPath(abs)
	prefix := strings.TrimSuffix(base, string(filepath.Separator)) + string(filepath.Separator)

	s.mu.Lock()
	defer s.mu.Unlock()
	for file := range s.open {
		if name := roots.FoldPath(file.path); name != base && !strings.HasPrefix(name, prefix) {
			continue
		}
		if file.abort != nil {
			file.abort()
		}
		file.release()
		delete(s.open, file)
	}
}

var errNotAFile = errors.New("not a regular file")

// libraryFile is an open file that CloseUnder can take away from its reader.
type libraryFile struct {
	service *Service
	path    string
	// abort, if set, unblocks whatever the file's content is being written to.
	abort func()

	mu sync.Mutex
	f  *os.File
}

func (s *Service) openFile(path string, abort func()) (*libraryFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	// Opening a FIFO would block.
	if !info.Mode().IsRegular() {
		return nil, errNotAFile
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	file := &libraryFile{service: s, path: path, abort: abort, f: f}
	s.open[file] = struct{}{}
	return file, nil
}

func (l *libraryFile) Read(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Read(p)
}

func (l *libraryFile) Seek(offset int64, whence int) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Seek(offset, whence)
}

// release closes the handle once any read in progress returns.
func (l *libraryFile) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.f.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		slog.Warn("close audio file", "path", l.path, "error", err)
	}
}

// Close releases the handle and forgets the file.
func (l *libraryFile) Close() {
	l.service.mu.Lock()
	defer l.service.mu.Unlock()
	delete(l.service.open, l)
	l.release()
}

// ctxErr prefers the reason for cancellation over the error it caused.
func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
