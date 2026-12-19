// Package jwt signs and verifies the tokens that carry a user's identity
// from the issuer to every service that accepts them.
//
// Tokens are signed with EdDSA (Ed25519). Only the issuer holds the private
// key; every other service verifies with the public key, published as a JWKS,
// and can therefore never mint a token itself. Verification is local: no call
// to the issuer per request.
//
// The algorithm, the claim names and the JWKS path are fixed by
// docs/api/contract.yaml, so a token issued by one backend verifies in
// another, whatever language it is written in.
//
//	Issuer:   NewSigner(key).Sign(claims)
//	Verifier: NewVerifier(issuer, publicKeys...).Verify(token, &claims)
package jwt
