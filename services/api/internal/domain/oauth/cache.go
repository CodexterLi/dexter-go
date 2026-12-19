package oauth

import "time"

// Redis keys of the OAuth domain.
const (
	// CacheKeyClientDocument holds a validated client metadata document;
	// argument: the SHA-256 of the client ID, in hex.
	CacheKeyClientDocument = "oauth:client:%s"
)

// How long a fetched client metadata document is reused. The document's own
// Cache-Control max-age decides within these bounds, so a client can neither
// make this server fetch on every request nor pin an old document for good.
const (
	CacheTTLClientDocumentMin     = 5 * time.Minute
	CacheTTLClientDocumentDefault = time.Hour
	CacheTTLClientDocumentMax     = 24 * time.Hour
)
