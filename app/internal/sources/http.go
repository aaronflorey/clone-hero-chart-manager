package sources

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// defaultTimeout bounds requests that have no tighter limit of their own.
	defaultTimeout = 5 * time.Minute

	browserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
	// plainUserAgent is sent where no particular agent is needed; some servers
	// reject Go's default one.
	plainUserAgent = "node"
)

type request struct {
	method  string // GET when empty
	url     string
	headers map[string]string
	body    []byte
	timeout time.Duration // defaultTimeout when zero
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r response) ok() bool { return r.status >= 200 && r.status < 300 }

// json parses the body. Some servers put a byte order mark before it.
func (r response) json() (any, error) {
	return decodeJSON(bytes.TrimPrefix(r.body, []byte("\uFEFF")))
}

// send performs one request and reads the whole response within its timeout.
func send(ctx context.Context, r request) (response, error) {
	if r.timeout == 0 {
		r.timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, bytes.NewReader(r.body))
	if err != nil {
		return response{}, fmt.Errorf("fetch failed: %w", err)
	}
	req.Header.Set("User-Agent", plainUserAgent)
	for name, value := range r.headers {
		req.Header.Set(name, value)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return response{}, fmt.Errorf("fetch failed: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return response{}, fmt.Errorf("fetch failed: %s %s: %w", req.Method, r.url, err)
	}
	return response{status: res.StatusCode, header: res.Header, body: body}, nil
}

// orDefault returns url, or fallback when url is empty.
func orDefault(url, fallback string) string {
	if url == "" {
		return fallback
	}
	return url
}
