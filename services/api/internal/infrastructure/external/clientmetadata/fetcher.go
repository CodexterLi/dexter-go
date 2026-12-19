package clientmetadata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dexter/services/api/internal/domain/oauth"
)

// Limits of fetching a client's metadata document. The size is the maximum the
// draft recommends; a document is a handful of short fields.
const (
	fetchTimeout     = 5 * time.Second
	maxDocumentBytes = 5 * 1024
)

// errDocumentRejected means the URL answered, but not with a document this
// server accepts. Unlike a network failure, asking again will not help.
var errDocumentRejected = errors.New("metadata document rejected")

// Fetcher downloads Client ID Metadata Documents. The URLs come from
// strangers, so it connects to public addresses only, follows no redirects,
// sends nothing that identifies a user, and reads a bounded amount.
type Fetcher struct {
	client *http.Client
}

// NewFetcher creates a Fetcher.
func NewFetcher() *Fetcher {
	dialer := &net.Dialer{Timeout: fetchTimeout, Control: refuseNonPublic}
	return newFetcher(&http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			// No proxy: it would connect on this server's behalf, past the address check.
			Proxy:                  nil,
			DialContext:            dialer.DialContext,
			TLSHandshakeTimeout:    fetchTimeout,
			ResponseHeaderTimeout:  fetchTimeout,
			MaxResponseHeaderBytes: 16 * 1024,
			// One connection per fetch: every fetch is a fresh, checked dial.
			DisableKeepAlives: true,
			ForceAttemptHTTP2: true,
		},
	})
}

// newFetcher wraps an HTTP client; tests pass one that reaches a local server.
func newFetcher(client *http.Client) *Fetcher {
	// A redirect would move the fetch to a URL nobody validated.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Fetcher{client: client}
}

// fetch returns the body served at documentURL and how long the server says it
// may be reused (zero when it does not say).
//
// It returns an error wrapping errAddressRefused or errDocumentRejected when
// the URL is not acceptable, and one wrapping oauth.ErrClientUnavailable when
// it could not be reached right now.
func (f *Fetcher) fetch(ctx context.Context, documentURL string) ([]byte, time.Duration, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, documentURL, http.NoBody)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", errDocumentRejected, err)
	}
	request.Header.Set("Accept", "application/json")

	response, err := f.client.Do(request)
	if err != nil {
		if errors.Is(err, errAddressRefused) {
			return nil, 0, errAddressRefused
		}
		return nil, 0, fmt.Errorf("%w: %v", oauth.ErrClientUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()

	switch {
	case response.StatusCode == http.StatusOK:
	case response.StatusCode >= http.StatusInternalServerError, response.StatusCode == http.StatusTooManyRequests:
		return nil, 0, fmt.Errorf("%w: status %d", oauth.ErrClientUnavailable, response.StatusCode)
	default:
		return nil, 0, fmt.Errorf("%w: status %d", errDocumentRejected, response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxDocumentBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", oauth.ErrClientUnavailable, err)
	}
	if len(body) > maxDocumentBytes {
		return nil, 0, fmt.Errorf("%w: larger than %d bytes", errDocumentRejected, maxDocumentBytes)
	}
	return body, maxAge(response.Header.Get("Cache-Control")), nil
}

// maxAge returns how long a Cache-Control header lets a response be reused, or
// zero when it does not say. A server that forbids caching gets the shortest
// answer there is; the caller's minimum still applies, so that a client cannot
// make this server fetch its document on every request.
func maxAge(cacheControl string) time.Duration {
	for directive := range strings.SplitSeq(cacheControl, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(directive), "=")
		switch strings.ToLower(name) {
		case "no-store", "no-cache":
			return time.Second
		case "max-age":
			seconds, err := strconv.Atoi(strings.Trim(value, `"`))
			if err != nil || seconds <= 0 {
				return 0
			}
			return time.Duration(seconds) * time.Second
		}
	}
	return 0
}
