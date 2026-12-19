package auth

import (
	"fmt"
	"strings"
	"time"
)

// signInNoncePrefix starts the line of a sign-in message that carries its nonce.
const signInNoncePrefix = "Nonce: "

// SignInMessage is a Sign-In with Ethereum message (EIP-4361): the text a
// wallet shows its user and signs to prove control of an address. Unlike an
// opaque string, the wallet can parse it, show the site and the purpose, and
// warn when the site asking for the signature is not the one named in it.
type SignInMessage struct {
	Domain    string    // host[:port] of the site asking for the signature
	Address   string    // the signing address in EIP-55 checksum form
	Statement string    // one line telling the user what they agree to; may be empty
	URI       string    // the origin the signature is for
	ChainID   int64     // EIP-155 chain ID shown to the user
	Nonce     string    // single-use value binding the signature to one login attempt
	IssuedAt  time.Time // when the message was issued
	ExpiresAt time.Time // when it stops being accepted
}

// String renders the message exactly as EIP-4361 lays it out. The layout is
// what gets signed, so a single different byte is a different message.
func (m SignInMessage) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s wants you to sign in with your Ethereum account:\n%s\n\n", m.Domain, m.Address)
	if m.Statement != "" {
		fmt.Fprintf(&b, "%s\n", m.Statement)
	}
	fmt.Fprintf(&b, "\nURI: %s\nVersion: 1\nChain ID: %d\n%s%s\nIssued At: %s\nExpiration Time: %s",
		m.URI, m.ChainID, signInNoncePrefix, m.Nonce,
		m.IssuedAt.UTC().Format(time.RFC3339), m.ExpiresAt.UTC().Format(time.RFC3339))
	return b.String()
}

// SignInAddress returns the address a sign-in message was made for: its
// second line, as rendered by SignInMessage.String. It returns "" for text
// that has no second line.
func SignInAddress(message string) string {
	lines := strings.SplitN(message, "\n", 3)
	if len(lines) < 2 {
		return ""
	}
	return lines[1]
}

// SignInNonce returns the nonce of a sign-in message, as rendered by
// SignInMessage.String. It reports false when the text carries none.
func SignInNonce(message string) (string, bool) {
	for line := range strings.SplitSeq(message, "\n") {
		if nonce, ok := strings.CutPrefix(line, signInNoncePrefix); ok && nonce != "" {
			return nonce, true
		}
	}
	return "", false
}
