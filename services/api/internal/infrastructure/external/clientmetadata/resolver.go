// Package clientmetadata finds the OAuth clients of the authorization server:
// the ones listed in the configuration, and the ones that identify themselves
// with a Client ID Metadata Document, a JSON document published at the HTTPS
// URL the client uses as its ID
// (draft-ietf-oauth-client-id-metadata-document).
package clientmetadata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"dexter/pkg/core/logger"
	"dexter/services/api/internal/domain/oauth"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// maxNameLength bounds the name a client gives itself, which ends up on the
// consent page.
const maxNameLength = 80

// Resolver implements oauth.ClientResolver.
type Resolver struct {
	registered map[string]*oauth.Client
	// fetcher downloads metadata documents; nil when they are switched off.
	fetcher *Fetcher
	cache   *redis.Client
	issuer  string
}

// NewResolver creates a resolver. registered are the clients of the
// configuration; fetcher may be nil, in which case only those exist. issuer is
// this authorization server's own URL, which no client may claim as its ID.
//
// A registered client always wins over fetching. Its ID may itself be the URL
// of a metadata document: that pins a known client to the redirect URIs
// written here, and lets it in where its document cannot be fetched (a
// deployment without outbound access, or a developer machine whose resolver
// answers with reserved addresses).
func NewResolver(registered []oauth.Client, fetcher *Fetcher, cache *redis.Client, issuer string) (*Resolver, error) {
	byID := make(map[string]*oauth.Client, len(registered))
	for _, client := range registered {
		if err := client.Validate(); err != nil {
			return nil, fmt.Errorf("client %q: %w", client.ID, err)
		}
		if _, exists := byID[client.ID]; exists {
			return nil, fmt.Errorf("client %q is listed twice", client.ID)
		}
		client.Registered = true
		byID[client.ID] = &client
	}
	return &Resolver{registered: byID, fetcher: fetcher, cache: cache, issuer: issuer}, nil
}

// Resolve implements oauth.ClientResolver.
func (r *Resolver) Resolve(ctx context.Context, clientID string) (*oauth.Client, error) {
	if client, ok := r.registered[clientID]; ok {
		return client, nil
	}
	if r.fetcher == nil || !oauth.IsMetadataDocumentID(clientID) {
		return nil, oauth.NewError(oauth.CodeInvalidClient, "unknown client")
	}

	if err := oauth.ValidateMetadataDocumentID(clientID); err != nil {
		return nil, oauth.NewError(oauth.CodeInvalidClient, "client_id "+err.Error())
	}
	if strings.HasPrefix(clientID, r.issuer+"/") {
		return nil, oauth.NewError(oauth.CodeInvalidClient, "client_id must not point at this server")
	}

	if client := r.cached(ctx, clientID); client != nil {
		return client, nil
	}
	return r.fetch(ctx, clientID)
}

// fetch downloads, checks and caches the metadata document of a client.
func (r *Resolver) fetch(ctx context.Context, clientID string) (*oauth.Client, error) {
	body, maxAge, err := r.fetcher.fetch(ctx, clientID)
	switch {
	case errors.Is(err, oauth.ErrClientUnavailable):
		logger.Warn("Client metadata document unavailable", zap.String("client_id", clientID), zap.Error(err))
		return nil, err
	case errors.Is(err, errAddressRefused):
		return nil, oauth.NewError(oauth.CodeInvalidClient, "client_id must resolve to a public address")
	case err != nil:
		logger.Warn("Client metadata document rejected", zap.String("client_id", clientID), zap.Error(err))
		return nil, oauth.NewError(oauth.CodeInvalidClient, "the client metadata document could not be read")
	}

	client, err := parseDocument(clientID, body)
	if err != nil {
		return nil, oauth.NewError(oauth.CodeInvalidClient, "client metadata document: "+err.Error())
	}

	r.store(ctx, client, cacheTTL(maxAge))
	return client, nil
}

// document is the part of a Client ID Metadata Document this server reads.
// The property names are those of dynamic client registration (RFC 7591);
// properties it does not know are ignored.
type document struct {
	ClientID        string   `json:"client_id"`
	ClientName      string   `json:"client_name"`
	RedirectURIs    []string `json:"redirect_uris"`
	GrantTypes      []string `json:"grant_types"`
	ResponseTypes   []string `json:"response_types"`
	AuthMethod      string   `json:"token_endpoint_auth_method"`
	AuthMethods     []string `json:"token_endpoint_auth_methods_supported"`
	ClientSecret    any      `json:"client_secret"`
	SecretExpiresAt any      `json:"client_secret_expires_at"`
}

// parseDocument checks a metadata document fetched from clientID and returns
// the client it describes.
func parseDocument(clientID string, body []byte) (*oauth.Client, error) {
	var doc document
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("is not a JSON object with the expected properties")
	}

	switch {
	// The document must say it is the document of this very URL, compared as
	// plain strings: otherwise one site could present another site's document.
	case doc.ClientID != clientID:
		return nil, errors.New("client_id does not match the URL it was fetched from")
	case doc.ClientSecret != nil || doc.SecretExpiresAt != nil:
		return nil, errors.New("must not carry a client secret")
	case !allows(doc.authMethods(), oauth.AuthMethodNone):
		return nil, errors.New("only public clients are supported (token_endpoint_auth_method none)")
	case !allows(doc.GrantTypes, oauth.GrantAuthorizationCode):
		return nil, errors.New("grant_types must include authorization_code")
	case !allows(doc.ResponseTypes, oauth.ResponseTypeCode):
		return nil, errors.New("response_types must include code")
	}

	client := &oauth.Client{
		ID:   clientID,
		Name: displayName(doc.ClientName),
		// A redirect URI this server would never send anyone to is dropped
		// rather than failing the document: it simply never matches.
		RedirectURIs: slices.DeleteFunc(slices.Clone(doc.RedirectURIs), func(uri string) bool {
			return oauth.ValidateRedirectURI(uri) != nil
		}),
	}
	if err := client.Validate(); err != nil {
		return nil, err
	}
	return client, nil
}

// authMethods returns how the client says it authenticates at the token
// endpoint. Saying nothing means not at all.
func (d *document) authMethods() []string {
	if len(d.AuthMethods) > 0 {
		return d.AuthMethods
	}
	if d.AuthMethod != "" {
		return []string{d.AuthMethod}
	}
	return nil
}

// allows reports whether a list the client declared includes want. An absent
// list leaves the default in place, which is always what this server needs.
func allows(declared []string, want string) bool {
	return len(declared) == 0 || slices.Contains(declared, want)
}

// displayName makes a client-supplied name fit for one line of the consent page.
func displayName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
	if runes := []rune(name); len(runes) > maxNameLength {
		name = string(runes[:maxNameLength]) + "…"
	}
	return name
}

// cacheTTL bounds how long a document is reused, whatever its server asked for.
func cacheTTL(maxAge time.Duration) time.Duration {
	if maxAge <= 0 {
		return oauth.CacheTTLClientDocumentDefault
	}
	return min(max(maxAge, oauth.CacheTTLClientDocumentMin), oauth.CacheTTLClientDocumentMax)
}

func cacheKey(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return fmt.Sprintf(oauth.CacheKeyClientDocument, hex.EncodeToString(sum[:]))
}

// cached returns the client from the cache, or nil. A cache that cannot be
// read only costs a fetch.
func (r *Resolver) cached(ctx context.Context, clientID string) *oauth.Client {
	payload, err := r.cache.Get(ctx, cacheKey(clientID)).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			logger.Warn("Client metadata cache unavailable", zap.Error(err))
		}
		return nil
	}

	client := &oauth.Client{}
	if err := json.Unmarshal(payload, client); err != nil || client.ID != clientID {
		return nil
	}
	return client
}

// store caches a checked client. Only valid documents get here, so a failure
// is never remembered.
func (r *Resolver) store(ctx context.Context, client *oauth.Client, ttl time.Duration) {
	payload, err := json.Marshal(client)
	if err != nil {
		return
	}
	if err := r.cache.Set(ctx, cacheKey(client.ID), payload, ttl).Err(); err != nil {
		logger.Warn("Client metadata cache unavailable", zap.Error(err))
	}
}
