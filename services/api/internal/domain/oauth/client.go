package oauth

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Client is a public OAuth client: an application a user may let act for them.
type Client struct {
	// ID is what the client calls itself: a name from the configuration, or the
	// HTTPS URL of its metadata document.
	ID string `json:"client_id"`
	// Name is shown to the user on the consent page. It is whatever the client
	// says about itself, so it identifies nothing.
	Name string `json:"client_name"`
	// RedirectURIs are the only places an authorization may be sent back to.
	RedirectURIs []string `json:"redirect_uris"`
	// Registered reports that the client comes from this service's
	// configuration rather than from a document fetched from the client's site.
	Registered bool `json:"-"`
}

// ClientResolver finds the client behind a client ID.
type ClientResolver interface {
	// Resolve returns the client, an *Error with CodeInvalidClient when there is
	// no such client or its metadata is not acceptable, or an error wrapping
	// ErrClientUnavailable when its metadata could not be fetched right now.
	Resolve(ctx context.Context, clientID string) (*Client, error)
}

// Validate reports what makes a client unusable.
func (c *Client) Validate() error {
	switch {
	case c.ID == "":
		return errors.New("client_id is required")
	case strings.TrimSpace(c.Name) == "":
		return errors.New("client_name is required")
	case len(c.RedirectURIs) == 0:
		return errors.New("redirect_uris needs at least one URI")
	}
	for _, uri := range c.RedirectURIs {
		if _, err := parseRedirectURI(uri); err != nil {
			return errors.New("redirect URI " + uri + ": " + err.Error())
		}
	}
	return nil
}

// AllowsRedirect reports whether an authorization for the client may be sent
// to uri. The URI must be one the client registered, compared as a plain
// string: no normalization, no prefix or pattern matching.
//
// The one exception is the port of a loopback redirect: a native application
// listens on whatever port the system hands it, so only scheme, host, path and
// query have to match (RFC 8252, section 7.3).
func (c *Client) AllowsRedirect(uri string) bool {
	if slices.Contains(c.RedirectURIs, uri) {
		return true
	}

	requested, err := parseRedirectURI(uri)
	if err != nil || !isLoopback(requested) {
		return false
	}
	return slices.ContainsFunc(c.RedirectURIs, func(registered string) bool {
		candidate, err := parseRedirectURI(registered)
		return err == nil && isLoopback(candidate) && sameExceptPort(candidate, requested)
	})
}

// ValidateRedirectURI reports why a URI cannot be registered as a redirect URI.
func ValidateRedirectURI(uri string) error {
	_, err := parseRedirectURI(uri)
	return err
}

// loopbackHosts are the hosts a redirect over plain HTTP may name.
var loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}

// parseRedirectURI accepts the redirect URIs the MCP authorization rules
// allow: HTTPS anywhere, or HTTP on this machine. Anything else could hand an
// authorization code to whoever sits on the network path, or to a script.
func parseRedirectURI(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("not a URL")
	}
	switch {
	case parsed.Host == "":
		return nil, errors.New("must be an absolute URL")
	case parsed.Fragment != "" || strings.Contains(raw, "#"):
		return nil, errors.New("must not have a fragment")
	case parsed.User != nil:
		return nil, errors.New("must not carry credentials")
	case parsed.Scheme == "https":
		return parsed, nil
	case parsed.Scheme == "http" && isLoopback(parsed):
		return parsed, nil
	}
	return nil, errors.New("must be https, or http on localhost")
}

func isLoopback(u *url.URL) bool {
	return u.Scheme == "http" && slices.Contains(loopbackHosts, u.Hostname())
}

func sameExceptPort(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Hostname() == b.Hostname() &&
		a.EscapedPath() == b.EscapedPath() && a.RawQuery == b.RawQuery
}

// IsMetadataDocumentID reports whether a client ID has the form of a Client ID
// Metadata Document URL, as opposed to a name from the configuration.
func IsMetadataDocumentID(clientID string) bool {
	return strings.HasPrefix(clientID, "https://")
}

// ValidateMetadataDocumentID checks a client ID that is the URL of a metadata
// document (draft-ietf-oauth-client-id-metadata-document, section 3). The URL
// is never normalized: it is compared and fetched exactly as the client gave it.
func ValidateMetadataDocumentID(clientID string) error {
	parsed, err := url.Parse(clientID)
	if err != nil {
		return errors.New("not a URL")
	}
	switch {
	case parsed.Scheme != "https":
		return errors.New("must use https")
	case parsed.Host == "":
		return errors.New("must name a host")
	case parsed.User != nil:
		return errors.New("must not carry credentials")
	case parsed.Fragment != "" || strings.Contains(clientID, "#"):
		return errors.New("must not have a fragment")
	case parsed.Path == "" || parsed.Path == "/":
		return errors.New("must have a path")
	}
	for segment := range strings.SplitSeq(parsed.EscapedPath(), "/") {
		if segment == "." || segment == ".." {
			return errors.New("must not have dot segments")
		}
	}
	return nil
}
