// Package fetch downloads song files, unpacks archives, recognizes what was
// downloaded and converts it to the Clone Hero format.
package fetch

import (
	"errors"
	"log/slog"
)

// Failures whose message is shown to the user as it is.
var (
	ErrCorrupted   = errors.New("Archive is corrupted (CRC errors during extraction). The original upload on the host is damaged. Try a different version of this song from the search results, or open the page in your browser and download it manually.")
	ErrNotArchive  = errors.New("Downloaded file is not a valid archive. The link may have returned an HTML error page or a partial download. Try again, or open the page in your browser.")
	ErrUnreachable = errors.New("Could not reach the download host. Check your internet connection, or try again later.")
)

// userError reads as kind and keeps the cause for the logs.
type userError struct{ kind, cause error }

func (e userError) Error() string   { return e.kind.Error() }
func (e userError) Unwrap() []error { return []error{e.kind, e.cause} }

// fail logs the cause, which the message of the returned error leaves out.
func fail(kind, cause error) error {
	slog.Warn("fetch failed", "shown", kind, "error", cause)
	return userError{kind, cause}
}
