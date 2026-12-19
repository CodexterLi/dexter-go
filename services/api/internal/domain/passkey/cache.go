package passkey

// Kinds of challenges a passkey ceremony keeps in the auth ChallengeStore
// between its two requests.
const (
	ChallengeRegistration = "passkey_register" // creating a passkey
	ChallengeSignIn       = "passkey_login"    // signing in with one
)
