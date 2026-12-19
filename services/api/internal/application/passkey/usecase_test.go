package passkey

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	baseconfig "dexter/pkg/core/config"
	apperrors "dexter/pkg/core/errors"
	"dexter/services/api/internal/application/session"
	passkeyDomain "dexter/services/api/internal/domain/passkey"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/testkit"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
)

const (
	testIssuer        = "dexter-test"
	testRPID          = "app.example.com"
	testOrigin        = "https://app.example.com"
	testChallengeTTL  = 5 * time.Minute
	flagUserPresent   = 0x01
	flagUserVerified  = 0x04
	flagAttestedCreds = 0x40
)

var testConfig = Config{
	RPID:         testRPID,
	RPName:       "Test App",
	Origins:      []string{testOrigin},
	ChallengeTTL: testChallengeTTL,
}

// fakePasskeyRepository is an in-memory passkeyDomain.Repository.
type fakePasskeyRepository struct {
	mu   sync.Mutex
	rows []*passkeyDomain.Passkey
	err  error // returned by GetByCredentialID when set, to simulate an unreachable database
}

func (r *fakePasskeyRepository) Create(_ context.Context, p *passkeyDomain.Passkey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, row := range r.rows {
		if slices.Equal(row.CredentialID, p.CredentialID) {
			return passkeyDomain.ErrAlreadyExists
		}
	}
	p.ID = uuid.NewV7()
	p.CreatedAt = time.Now()
	stored := *p
	r.rows = append(r.rows, &stored)
	return nil
}

func (r *fakePasskeyRepository) GetByCredentialID(_ context.Context, credentialID []byte) (*passkeyDomain.Passkey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	for _, row := range r.rows {
		if slices.Equal(row.CredentialID, credentialID) {
			found := *row
			return &found, nil
		}
	}
	return nil, passkeyDomain.ErrNotFound
}

func (r *fakePasskeyRepository) ListByUserID(_ context.Context, userID uuid.UUID) ([]*passkeyDomain.Passkey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := []*passkeyDomain.Passkey{}
	for _, row := range r.rows {
		if row.UserID == userID {
			item := *row
			found = append(found, &item)
		}
	}
	return found, nil
}

func (r *fakePasskeyRepository) UpdateUsage(_ context.Context, id uuid.UUID, record []byte, usedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, row := range r.rows {
		if row.ID == id {
			row.Record = record
			row.LastUsedAt.Time, row.LastUsedAt.Valid = usedAt, true
			return nil
		}
	}
	return passkeyDomain.ErrNotFound
}

func (r *fakePasskeyRepository) Delete(_ context.Context, id, userID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, row := range r.rows {
		if row.ID == id && row.UserID == userID {
			r.rows = slices.Delete(r.rows, i, i+1)
			return nil
		}
	}
	return passkeyDomain.ErrNotFound
}

// softAuthenticator is a WebAuthn authenticator in software: it holds one
// credential and answers the two ceremonies the way a browser relays them, so
// the tests exercise the same verification a real passkey goes through.
type softAuthenticator struct {
	key          *ecdsa.PrivateKey
	credentialID []byte
	userHandle   []byte
	origin       string
	rpID         string
	signCount    uint32
}

func newSoftAuthenticator(t *testing.T) *softAuthenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	credentialID := make([]byte, 16)
	if _, err := rand.Read(credentialID); err != nil {
		t.Fatalf("generate credential ID: %v", err)
	}
	return &softAuthenticator{key: key, credentialID: credentialID, origin: testOrigin, rpID: testRPID}
}

func b64(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func (a *softAuthenticator) clientData(t *testing.T, ceremony string, challenge protocol.URLEncodedBase64) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"type": ceremony, "challenge": challenge.String(), "origin": a.origin, "crossOrigin": false,
	})
	if err != nil {
		t.Fatalf("marshal client data: %v", err)
	}
	return data
}

// authenticatorData is the rpIdHash | flags | signCount prefix every response carries.
func (a *softAuthenticator) authenticatorData(flags byte) []byte {
	rpIDHash := sha256.Sum256([]byte(a.rpID))
	data := append([]byte{}, rpIDHash[:]...)
	data = append(data, flags)
	return binary.BigEndian.AppendUint32(data, a.signCount)
}

// create answers the options of a registration ceremony.
func (a *softAuthenticator) create(t *testing.T, options *protocol.CredentialCreation) *protocol.ParsedCredentialCreationData {
	t.Helper()
	a.userHandle, _ = options.Response.User.ID.(protocol.URLEncodedBase64)

	// The credential public key as a COSE EC2 key (ES256, P-256).
	point, err := a.key.PublicKey.ECDH()
	if err != nil {
		t.Fatalf("public key: %v", err)
	}
	raw := point.Bytes() // 0x04 | X | Y
	coseKey, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: raw[1:33], -3: raw[33:65]})
	if err != nil {
		t.Fatalf("marshal COSE key: %v", err)
	}

	authData := a.authenticatorData(flagUserPresent | flagUserVerified | flagAttestedCreds)
	authData = append(authData, make([]byte, 16)...) // AAGUID
	authData = binary.BigEndian.AppendUint16(authData, uint16(len(a.credentialID)))
	authData = append(authData, a.credentialID...)
	authData = append(authData, coseKey...)

	attestation, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": authData})
	if err != nil {
		t.Fatalf("marshal attestation: %v", err)
	}

	body, err := json.Marshal(map[string]any{
		"id": b64(a.credentialID), "rawId": b64(a.credentialID), "type": "public-key",
		"authenticatorAttachment": "platform",
		"clientExtensionResults":  map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64(a.clientData(t, "webauthn.create", options.Response.Challenge)),
			"attestationObject": b64(attestation),
			"transports":        []string{"internal"},
		},
	})
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		t.Fatalf("parse creation response: %v", err)
	}
	return parsed
}

// get answers the options of a sign-in ceremony. Each use advances the
// signature counter, as a hardware authenticator does.
func (a *softAuthenticator) get(t *testing.T, options *protocol.CredentialAssertion) *protocol.ParsedCredentialAssertionData {
	t.Helper()
	a.signCount++

	clientData := a.clientData(t, "webauthn.get", options.Response.Challenge)
	authData := a.authenticatorData(flagUserPresent | flagUserVerified)
	clientDataHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(append([]byte{}, authData...), clientDataHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}

	body, err := json.Marshal(map[string]any{
		"id": b64(a.credentialID), "rawId": b64(a.credentialID), "type": "public-key",
		"clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64(clientData),
			"authenticatorData": b64(authData),
			"signature":         b64(signature),
			"userHandle":        b64(a.userHandle),
		},
	})
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		t.Fatalf("parse assertion response: %v", err)
	}
	return parsed
}

// fixture is a passkey use case next to the session service it signs users in
// with, as bootstrap puts them together.
type fixture struct {
	passkeys     *UseCase
	sessions     session.Service
	users        *testkit.UserRepository
	store        *fakePasskeyRepository
	sessionStore *testkit.SessionStore
	logins       *testkit.LoginRecorder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	signer := testkit.NewSigner(t)
	verifier, err := pkgjwt.NewVerifier(testIssuer, signer.PublicKey())
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	f := &fixture{
		users:        testkit.NewUserRepository(),
		store:        &fakePasskeyRepository{},
		sessionStore: testkit.NewSessionStore(),
		logins:       testkit.NewLoginRecorder(),
	}
	f.sessions = session.NewService(session.Params{
		Users:    f.users,
		JWT:      &baseconfig.JWTConfig{Issuer: testIssuer, AccessTokenExpire: 15 * time.Minute, RefreshTokenExpire: 24 * time.Hour},
		Signer:   signer,
		Verifier: verifier,
		Store:    f.sessionStore,
		Kind:     session.Browser(),
	})
	f.passkeys, err = NewUseCase(Params{
		Users: f.users, Passkeys: f.store, Challenges: testkit.NewChallengeStore(), Sessions: f.sessions,
		Logins: f.logins, Config: testConfig,
	})
	if err != nil {
		t.Fatalf("NewUseCase() error = %v", err)
	}
	return f
}

// newUser registers an active user under a wallet address of its own.
func (f *fixture) newUser(t *testing.T) *user.User {
	t.Helper()

	u := &user.User{WalletAddress: testkit.NewWalletAddress(), IsActive: true}
	if err := f.users.Create(t.Context(), u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

// register creates a passkey for the user on the given authenticator.
func (f *fixture) register(t *testing.T, userID uuid.UUID, authenticator *softAuthenticator, name string) *passkeyDomain.Passkey {
	t.Helper()
	options, err := f.passkeys.BeginRegistration(t.Context(), userID)
	if err != nil {
		t.Fatalf("BeginRegistration() error = %v", err)
	}
	created, err := f.passkeys.FinishRegistration(t.Context(), userID, name, authenticator.create(t, options))
	if err != nil {
		t.Fatalf("FinishRegistration() error = %v", err)
	}
	return created
}

// signIn runs a whole sign-in ceremony on the authenticator.
func (f *fixture) signIn(t *testing.T, authenticator *softAuthenticator) (*user.User, *session.TokenPair, error) {
	t.Helper()
	options, err := f.passkeys.BeginSignIn(t.Context())
	if err != nil {
		t.Fatalf("BeginSignIn() error = %v", err)
	}
	return f.passkeys.FinishSignIn(t.Context(), authenticator.get(t, options))
}

func TestUseCase_RegisterThenSignIn(t *testing.T) {
	f := newFixture(t)
	owner := f.newUser(t)
	authenticator := newSoftAuthenticator(t)

	created := f.register(t, owner.ID, authenticator, "  MacBook  ")
	if created.Name != "MacBook" || created.UserID != owner.ID || created.ID == uuid.Nil() {
		t.Errorf("registered passkey = %+v, want it named MacBook and owned by %s", created, owner.ID)
	}

	signedIn, tokens, err := f.signIn(t, authenticator)
	if err != nil {
		t.Fatalf("FinishSignIn() error = %v", err)
	}
	if signedIn.ID != owner.ID {
		t.Errorf("signed in as %s, want the passkey's owner %s", signedIn.ID, owner.ID)
	}

	// The tokens are ordinary tokens of an ordinary session.
	got, err := f.sessions.Authenticate(t.Context(), tokens.AccessToken)
	if err != nil || got.ID != owner.ID {
		t.Fatalf("Authenticate() with the passkey session = %v, %v, want user %s", got, err, owner.ID)
	}
	if err := f.sessions.Logout(t.Context(), tokens.AccessToken, tokens.RefreshToken); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	if _, err := f.sessions.Authenticate(t.Context(), tokens.AccessToken); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("Authenticate() after logout error = %v, want %v", err, apperrors.ErrInvalidToken)
	}

	// The sign-in is recorded on the passkey.
	stored, _ := f.passkeys.List(t.Context(), owner.ID)
	if len(stored) != 1 || !stored[0].LastUsedAt.Valid {
		t.Errorf("stored passkeys = %+v, want one with its last use recorded", stored)
	}

	// And reported to the user service, which keeps its cached user current.
	if got := f.logins.Recorded(); len(got) != 1 || got[0] != owner.ID {
		t.Errorf("logins recorded for %v, want one for %s", got, owner.ID)
	}
}

func TestUseCase_BeginRegistration_Options(t *testing.T) {
	f := newFixture(t)
	owner := f.newUser(t)

	options, err := f.passkeys.BeginRegistration(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("BeginRegistration() error = %v", err)
	}

	creation := options.Response
	if creation.RelyingParty.ID != testRPID || creation.RelyingParty.Name != "Test App" {
		t.Errorf("relying party = %+v, want %s / Test App", creation.RelyingParty, testRPID)
	}
	// The user handle is the user ID, which is what lets a sign-in name its user.
	if handle, _ := creation.User.ID.(protocol.URLEncodedBase64); !slices.Equal(handle, owner.ID[:]) {
		t.Errorf("user handle = %x, want the user ID %x", handle, owner.ID[:])
	}
	if creation.AuthenticatorSelection.ResidentKey != protocol.ResidentKeyRequirementRequired {
		t.Errorf("residentKey = %q, want required: sign-in names no user, so the passkey must be discoverable",
			creation.AuthenticatorSelection.ResidentKey)
	}
	if len(creation.CredentialExcludeList) != 0 {
		t.Errorf("excludeCredentials = %v, want none for a user without passkeys", creation.CredentialExcludeList)
	}

	// Once a passkey exists, it is excluded so the same authenticator is not registered twice.
	authenticator := newSoftAuthenticator(t)
	f.register(t, owner.ID, authenticator, "first")
	options, err = f.passkeys.BeginRegistration(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("BeginRegistration() error = %v", err)
	}
	excluded := options.Response.CredentialExcludeList
	if len(excluded) != 1 || !slices.Equal(excluded[0].CredentialID, authenticator.credentialID) {
		t.Errorf("excludeCredentials = %v, want the registered credential", excluded)
	}
}

func TestUseCase_FinishRegistration_Refused(t *testing.T) {
	t.Run("the same response twice", func(t *testing.T) {
		f := newFixture(t)
		owner := f.newUser(t)
		options, _ := f.passkeys.BeginRegistration(t.Context(), owner.ID)
		response := newSoftAuthenticator(t).create(t, options)

		if _, err := f.passkeys.FinishRegistration(t.Context(), owner.ID, "", response); err != nil {
			t.Fatalf("FinishRegistration() error = %v", err)
		}
		if _, err := f.passkeys.FinishRegistration(t.Context(), owner.ID, "", response); !errors.Is(err, apperrors.ErrBadRequest) {
			t.Fatalf("replayed FinishRegistration() error = %v, want %v", err, apperrors.ErrBadRequest)
		}
	})

	t.Run("a page of another origin", func(t *testing.T) {
		f := newFixture(t)
		owner := f.newUser(t)
		options, _ := f.passkeys.BeginRegistration(t.Context(), owner.ID)
		phishing := newSoftAuthenticator(t)
		phishing.origin = "https://app.example.com.evil.net"

		_, err := f.passkeys.FinishRegistration(t.Context(), owner.ID, "", phishing.create(t, options))
		if !errors.Is(err, apperrors.ErrBadRequest) || len(f.store.rows) != 0 {
			t.Fatalf("FinishRegistration() error = %v with %d stored, want %v and none", err, len(f.store.rows), apperrors.ErrBadRequest)
		}
	})

	t.Run("a challenge issued to another user", func(t *testing.T) {
		f := newFixture(t)
		owner := f.newUser(t)
		intruder := f.newUser(t)
		options, _ := f.passkeys.BeginRegistration(t.Context(), owner.ID)

		_, err := f.passkeys.FinishRegistration(t.Context(), intruder.ID, "", newSoftAuthenticator(t).create(t, options))
		if !errors.Is(err, apperrors.ErrBadRequest) || len(f.store.rows) != 0 {
			t.Fatalf("FinishRegistration() error = %v with %d stored, want %v and none", err, len(f.store.rows), apperrors.ErrBadRequest)
		}
	})

	t.Run("a credential that is already registered", func(t *testing.T) {
		f := newFixture(t)
		owner := f.newUser(t)
		other := f.newUser(t)
		authenticator := newSoftAuthenticator(t)
		f.register(t, owner.ID, authenticator, "")

		options, _ := f.passkeys.BeginRegistration(t.Context(), other.ID)
		_, err := f.passkeys.FinishRegistration(t.Context(), other.ID, "", authenticator.create(t, options))
		if !errors.Is(err, apperrors.ErrConflict) {
			t.Fatalf("FinishRegistration() of a taken credential error = %v, want %v", err, apperrors.ErrConflict)
		}
	})

	t.Run("an expired challenge", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFixture(t)
			owner := f.newUser(t)
			options, _ := f.passkeys.BeginRegistration(t.Context(), owner.ID)
			response := newSoftAuthenticator(t).create(t, options)

			time.Sleep(testChallengeTTL + time.Second)
			if _, err := f.passkeys.FinishRegistration(t.Context(), owner.ID, "", response); !errors.Is(err, apperrors.ErrBadRequest) {
				t.Fatalf("FinishRegistration() after the challenge expired error = %v, want %v", err, apperrors.ErrBadRequest)
			}
		})
	})
}

func TestUseCase_FinishSignIn_Refused(t *testing.T) {
	// registered returns a fixture whose test wallet owns a passkey on the authenticator.
	registered := func(t *testing.T) (*fixture, *user.User, *softAuthenticator) {
		t.Helper()
		f := newFixture(t)
		owner := f.newUser(t)
		authenticator := newSoftAuthenticator(t)
		f.register(t, owner.ID, authenticator, "")
		return f, owner, authenticator
	}
	refused := func(t *testing.T, f *fixture, err error) {
		t.Helper()
		if !errors.Is(err, apperrors.ErrInvalidCredentials) {
			t.Fatalf("FinishSignIn() error = %v, want %v", err, apperrors.ErrInvalidCredentials)
		}
		if f.sessionStore.Count() != 0 {
			t.Errorf("sessions = %d, want no session started by the refused sign-in", f.sessionStore.Count())
		}
	}

	t.Run("a passkey nobody registered", func(t *testing.T) {
		f, owner, _ := registered(t)
		stranger := newSoftAuthenticator(t)
		stranger.userHandle = owner.ID[:]

		_, _, err := f.signIn(t, stranger)
		refused(t, f, err)
	})

	t.Run("a registered credential ID signed with another key", func(t *testing.T) {
		f, _, authenticator := registered(t)
		forger := newSoftAuthenticator(t)
		forger.credentialID, forger.userHandle = authenticator.credentialID, authenticator.userHandle

		_, _, err := f.signIn(t, forger)
		refused(t, f, err)
	})

	t.Run("the same assertion twice", func(t *testing.T) {
		f, _, authenticator := registered(t)
		options, _ := f.passkeys.BeginSignIn(t.Context())
		assertion := authenticator.get(t, options)
		if _, _, err := f.passkeys.FinishSignIn(t.Context(), assertion); err != nil {
			t.Fatalf("FinishSignIn() error = %v", err)
		}

		_, _, err := f.passkeys.FinishSignIn(t.Context(), assertion)
		if !errors.Is(err, apperrors.ErrInvalidCredentials) {
			t.Fatalf("replayed FinishSignIn() error = %v, want %v", err, apperrors.ErrInvalidCredentials)
		}
	})

	t.Run("a page of another origin", func(t *testing.T) {
		f, _, authenticator := registered(t)
		authenticator.origin = "https://app.example.com.evil.net"

		_, _, err := f.signIn(t, authenticator)
		refused(t, f, err)
	})

	t.Run("a signature counter that went backwards", func(t *testing.T) {
		f, _, authenticator := registered(t)
		if _, _, err := f.signIn(t, authenticator); err != nil {
			t.Fatalf("FinishSignIn() error = %v", err)
		}
		// A copy of the authenticator made before that sign-in still has the old counter.
		authenticator.signCount = 0

		_, _, err := f.signIn(t, authenticator)
		if !errors.Is(err, apperrors.ErrInvalidCredentials) || f.sessionStore.Count() != 1 {
			t.Fatalf("FinishSignIn() from a cloned authenticator error = %v with %d sessions, want %v and only the first sign-in's",
				err, f.sessionStore.Count(), apperrors.ErrInvalidCredentials)
		}
	})

	t.Run("a deleted passkey", func(t *testing.T) {
		f, owner, authenticator := registered(t)
		stored, _ := f.passkeys.List(t.Context(), owner.ID)
		if err := f.passkeys.Delete(t.Context(), owner.ID, stored[0].ID); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}

		_, _, err := f.signIn(t, authenticator)
		refused(t, f, err)
	})

	t.Run("an expired challenge", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, _, authenticator := registered(t)
			options, _ := f.passkeys.BeginSignIn(t.Context())
			assertion := authenticator.get(t, options)

			time.Sleep(testChallengeTTL + time.Second)
			_, _, err := f.passkeys.FinishSignIn(t.Context(), assertion)
			if !errors.Is(err, apperrors.ErrInvalidCredentials) {
				t.Fatalf("FinishSignIn() after the challenge expired error = %v, want %v", err, apperrors.ErrInvalidCredentials)
			}
		})
	})
}

func TestUseCase_FinishSignIn_InactiveUser(t *testing.T) {
	f := newFixture(t)
	owner := f.newUser(t)
	authenticator := newSoftAuthenticator(t)
	f.register(t, owner.ID, authenticator, "")

	owner.IsActive = false
	if err := f.users.Update(t.Context(), owner); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if _, _, err := f.signIn(t, authenticator); !errors.Is(err, apperrors.ErrUserInactive) {
		t.Fatalf("FinishSignIn() of a disabled user error = %v, want %v", err, apperrors.ErrUserInactive)
	}
}

// A database outage must not be reported as bad credentials.
func TestUseCase_FinishSignIn_StorageFailureIsNotARejection(t *testing.T) {
	f := newFixture(t)
	owner := f.newUser(t)
	authenticator := newSoftAuthenticator(t)
	f.register(t, owner.ID, authenticator, "")
	f.store.err = errors.New("pgx: connection refused")

	_, _, err := f.signIn(t, authenticator)
	if err == nil || errors.Is(err, apperrors.ErrInvalidCredentials) {
		t.Fatalf("FinishSignIn() with the database down error = %v, want a storage error", err)
	}
}

func TestUseCase_Delete_OnlyOwnPasskeys(t *testing.T) {
	f := newFixture(t)
	owner := f.newUser(t)
	other := f.newUser(t)
	created := f.register(t, owner.ID, newSoftAuthenticator(t), "")

	if err := f.passkeys.Delete(t.Context(), other.ID, created.ID); !errors.Is(err, passkeyDomain.ErrNotFound) {
		t.Fatalf("Delete() of another user's passkey error = %v, want %v", err, passkeyDomain.ErrNotFound)
	}
	if err := f.passkeys.Delete(t.Context(), owner.ID, created.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if stored, _ := f.passkeys.List(t.Context(), owner.ID); len(stored) != 0 {
		t.Errorf("passkeys after delete = %d, want 0", len(stored))
	}
}

func TestPasskeyName(t *testing.T) {
	tests := map[string]string{
		"":                      "Passkey",
		"   ":                   "Passkey",
		"Work laptop":           "Work laptop",
		strings.Repeat("钥", 60): strings.Repeat("钥", passkeyDomain.MaxNameLength),
	}
	for input, want := range tests {
		if got := passkeyName(input); got != want {
			t.Errorf("passkeyName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestConfig_Validate(t *testing.T) {
	if err := testConfig.Validate(); err != nil {
		t.Fatalf("Validate() of a complete configuration error = %v", err)
	}

	broken := map[string]func(*Config){
		"rp_id":         func(c *Config) { c.RPID = "" },
		"rp_id is a":    func(c *Config) { c.RPID = "https://app.example.com" },
		"scheme or":     func(c *Config) { c.RPID = "localhost:5173" },
		"rp_name":       func(c *Config) { c.RPName = "" },
		"origins":       func(c *Config) { c.Origins = nil },
		"challenge_ttl": func(c *Config) { c.ChallengeTTL = 0 },
	}
	for want, mutate := range broken {
		cfg := testConfig
		mutate(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Validate() error = %v, want one mentioning %q", err, want)
		}
	}
}
