package wallet

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	apperrors "dexter/pkg/core/errors"
	"dexter/services/api/internal/application/session"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/testkit"

	ethcrypto "github.com/ethereum/go-ethereum/crypto"
)

const testNonceTTL = 5 * time.Minute

// testKey is the wallet most tests sign in with; testWallet is its address in
// the mixed-case form wallets display.
var (
	testKey    = mustWalletKey()
	testWallet = ethcrypto.PubkeyToAddress(testKey.PublicKey).Hex()
)

// testConfig is the sign-in message configuration of the test use cases.
var testConfig = Config{
	Domain:    "app.example.com",
	URI:       "https://app.example.com",
	Statement: "Sign in to the test app.",
	ChainID:   56,
	NonceTTL:  testNonceTTL,
}

func mustWalletKey() *ecdsa.PrivateKey {
	key, err := ethcrypto.GenerateKey()
	if err != nil {
		panic(err)
	}
	return key
}

// signMessage signs a message the way a wallet's personal_sign does (EIP-191).
func signMessage(t *testing.T, key *ecdsa.PrivateKey, message string) string {
	t.Helper()
	digest := ethcrypto.Keccak256(fmt.Appendf(nil, "\x19Ethereum Signed Message:\n%d%s", len(message), message))
	signature, err := ethcrypto.Sign(digest, key)
	if err != nil {
		t.Fatalf("sign message: %v", err)
	}
	signature[64] += 27 // wallets return the recovery ID as 27 or 28
	return "0x" + hex.EncodeToString(signature)
}

// recordingSessions is the session service as the use case sees it: it
// records who a session was started for, and fails on demand.
type recordingSessions struct {
	started []uuid.UUID
	err     error
}

func (s *recordingSessions) Start(_ context.Context, userEntity *user.User) (*session.TokenPair, error) {
	if s.err != nil {
		return nil, s.err
	}
	s.started = append(s.started, userEntity.ID)
	return &session.TokenPair{AccessToken: "access-token", RefreshToken: "refresh-token"}, nil
}

// fixture is a wallet sign-in use case with its collaborators.
type fixture struct {
	useCase  *UseCase
	users    user.Repository
	sessions *recordingSessions
	logins   *testkit.LoginRecorder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, testkit.NewUserRepository())
}

func newFixtureWith(t *testing.T, users user.Repository) *fixture {
	t.Helper()

	sessions := &recordingSessions{}
	logins := testkit.NewLoginRecorder()
	useCase, err := NewUseCase(Params{
		Users: users, Challenges: testkit.NewChallengeStore(), Sessions: sessions, Logins: logins, Config: testConfig,
	})
	if err != nil {
		t.Fatalf("NewUseCase() error = %v", err)
	}
	return &fixture{useCase: useCase, users: users, sessions: sessions, logins: logins}
}

// challenge asks for the sign-in message of the test wallet.
func (f *fixture) challenge(t *testing.T) (nonce, message string) {
	t.Helper()
	nonce, message, err := f.useCase.GetNonce(t.Context(), testWallet)
	if err != nil {
		t.Fatalf("GetNonce() error = %v", err)
	}
	return nonce, message
}

// attemptLogin takes the test wallet through the whole sign-in flow: it asks
// for the message, signs it and signs in.
func (f *fixture) attemptLogin(t *testing.T) (*user.User, *session.TokenPair, error) {
	t.Helper()
	_, message := f.challenge(t)
	return f.useCase.Login(t.Context(), testWallet, signMessage(t, testKey, message), message)
}

// login signs the test wallet in.
func (f *fixture) login(t *testing.T) *user.User {
	t.Helper()
	u, _, err := f.attemptLogin(t)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	return u
}

func TestUseCase_GetNonce_IssuesASignInMessage(t *testing.T) {
	f := newFixture(t)

	nonce, message := f.challenge(t)

	if got, ok := authDomain.SignInNonce(message); !ok || got != nonce {
		t.Errorf("message nonce = %q, %v, want the returned nonce %q", got, ok, nonce)
	}
	for _, want := range []string{
		"app.example.com wants you to sign in with your Ethereum account:\n" + testWallet + "\n",
		"\nSign in to the test app.\n",
		"\nURI: https://app.example.com\n",
		"\nVersion: 1\n",
		"\nChain ID: 56\n",
		"\nIssued At: ",
		"\nExpiration Time: ",
	} {
		if !strings.Contains(message, want) {
			t.Errorf("message lacks %q:\n%s", want, message)
		}
	}

	// The address is rendered in checksum form whatever case the client sent.
	_, lower, err := f.useCase.GetNonce(t.Context(), strings.ToLower(testWallet))
	if err != nil || !strings.Contains(lower, "\n"+testWallet+"\n") {
		t.Errorf("message for a lower-case address = %q, %v, want the checksum address %s", lower, err, testWallet)
	}

	// Every request gets its own nonce.
	if again, _ := f.challenge(t); again == nonce {
		t.Error("two requests were issued the same nonce")
	}
}

func TestUseCase_GetNonce_RejectsAMalformedAddress(t *testing.T) {
	f := newFixture(t)

	for _, address := range []string{"", "0x1234", strings.Repeat("z", 42), "52908400098527886E0F7030069857D2E4169EE7xx"} {
		if _, _, err := f.useCase.GetNonce(t.Context(), address); !errors.Is(err, apperrors.ErrBadRequest) {
			t.Errorf("GetNonce(%q) error = %v, want %v", address, err, apperrors.ErrBadRequest)
		}
	}
}

func TestUseCase_Login_RegistersNewUser(t *testing.T) {
	f := newFixture(t)

	u, tokens, err := f.attemptLogin(t)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	if u.ID == uuid.Nil() {
		t.Error("Login() left the new user's ID unset")
	}
	if u.WalletAddress != strings.ToLower(testWallet) {
		t.Errorf("WalletAddress = %q, want lower-cased %q", u.WalletAddress, strings.ToLower(testWallet))
	}
	if tokens == nil || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Errorf("Login() tokens = %+v, want the pair of the started session", tokens)
	}
	if len(f.sessions.started) != 1 || f.sessions.started[0] != u.ID {
		t.Errorf("sessions started for %v, want one for the new user %s", f.sessions.started, u.ID)
	}

	if again := f.login(t); again.ID != u.ID {
		t.Errorf("second sign-in created a new user: ID %s, want %s", again.ID, u.ID)
	}
}

// TestUseCase_Login_RecordsTheLogin guards how a sign-in is recorded. The use
// case used to stamp the last-login time on the repository itself, which left
// the cached copy of the user stale: the user service has to hear about it.
func TestUseCase_Login_RecordsTheLogin(t *testing.T) {
	f := newFixture(t)

	u := f.login(t)

	if got := f.logins.Recorded(); len(got) != 1 || got[0] != u.ID {
		t.Errorf("logins recorded for %v, want one for %s", got, u.ID)
	}
}

// TestUseCase_Login_SucceedsWhenTheLoginCannotBeRecorded: the session exists
// by then, so failing to note the time must not turn the sign-in into an error.
func TestUseCase_Login_SucceedsWhenTheLoginCannotBeRecorded(t *testing.T) {
	f := newFixture(t)
	f.logins.FailWith(errors.New("database is down"))

	u, tokens, err := f.attemptLogin(t)
	if err != nil {
		t.Fatalf("Login() error = %v, want the sign-in to stand", err)
	}
	if u == nil || tokens == nil {
		t.Errorf("Login() = %v, %v, want the user and the tokens", u, tokens)
	}
}

// wrappingUserRepository returns the not-found sentinel wrapped with context,
// as a repository does after fmt.Errorf("...: %w", err).
type wrappingUserRepository struct{ *testkit.UserRepository }

func (r wrappingUserRepository) GetByWalletAddress(ctx context.Context, address string) (*user.User, error) {
	u, err := r.UserRepository.GetByWalletAddress(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("query user by wallet: %w", err)
	}
	return u, nil
}

// TestUseCase_Login_RegistersOnWrappedNotFound is a regression test: the
// not-found check compared with ==, so a wrapped sentinel was taken for a
// storage failure and a first sign-in failed instead of registering the user.
func TestUseCase_Login_RegistersOnWrappedNotFound(t *testing.T) {
	f := newFixtureWith(t, wrappingUserRepository{testkit.NewUserRepository()})

	u, _, err := f.attemptLogin(t)
	if err != nil {
		t.Fatalf("Login() error = %v, want the wallet to be registered", err)
	}
	if u.ID == uuid.Nil() {
		t.Error("Login() left the new user's ID unset")
	}
}

func TestUseCase_Login_InactiveUser(t *testing.T) {
	f := newFixture(t)
	u := f.login(t)

	u.IsActive = false
	if err := f.users.Update(t.Context(), u); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if _, _, err := f.attemptLogin(t); !errors.Is(err, apperrors.ErrUserInactive) {
		t.Fatalf("Login() error = %v, want %v", err, apperrors.ErrUserInactive)
	}
	if len(f.sessions.started) != 1 {
		t.Errorf("sessions started = %d, want none for the disabled account", len(f.sessions.started)-1)
	}
}

// TestUseCase_Login_FailsWithoutASession keeps a sign-in from succeeding
// without the session its tokens belong to.
func TestUseCase_Login_FailsWithoutASession(t *testing.T) {
	f := newFixture(t)
	f.sessions.err = errors.New("redis: connection refused")

	_, tokens, err := f.attemptLogin(t)
	if !errors.Is(err, f.sessions.err) || tokens != nil {
		t.Fatalf("Login() = %v, %v, want the session failure and no tokens", tokens, err)
	}
}

// TestUseCase_Login_VerifiesTheSignature is a regression test: the sign-in
// used to accept any signature, so anyone could sign in as any wallet.
func TestUseCase_Login_VerifiesTheSignature(t *testing.T) {
	stranger := mustWalletKey()

	tests := []struct {
		name string
		// attempt returns the address, signature and message to sign in with.
		attempt func(t *testing.T, message string) (address, signature, sent string)
	}{
		{
			name: "signed by another wallet",
			attempt: func(t *testing.T, message string) (string, string, string) {
				return testWallet, signMessage(t, stranger, message), message
			},
		},
		{
			name: "placeholder signature",
			attempt: func(_ *testing.T, message string) (string, string, string) {
				return testWallet, "0xsignature", message
			},
		},
		{
			name: "signature of another message",
			attempt: func(t *testing.T, message string) (string, string, string) {
				return testWallet, signMessage(t, testKey, "something else"), message
			},
		},
		{
			name: "message altered after it was issued",
			attempt: func(t *testing.T, message string) (string, string, string) {
				altered := strings.Replace(message, "app.example.com", "evil.example.net", 1)
				return testWallet, signMessage(t, testKey, altered), altered
			},
		},
		{
			name: "message the client made up around a real nonce",
			attempt: func(t *testing.T, message string) (string, string, string) {
				nonce, _ := authDomain.SignInNonce(message)
				forged := "Sign this message to login\nNonce: " + nonce
				return testWallet, signMessage(t, testKey, forged), forged
			},
		},
		{
			name: "message issued to another wallet",
			attempt: func(t *testing.T, message string) (string, string, string) {
				address := ethcrypto.PubkeyToAddress(stranger.PublicKey).Hex()
				return address, signMessage(t, stranger, message), message
			},
		},
		{
			name: "message without a nonce",
			attempt: func(t *testing.T, _ string) (string, string, string) {
				return testWallet, signMessage(t, testKey, "hello"), "hello"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			_, message := f.challenge(t)

			address, signature, sent := tt.attempt(t, message)
			_, _, err := f.useCase.Login(t.Context(), address, signature, sent)

			if !errors.Is(err, apperrors.ErrInvalidCredentials) {
				t.Fatalf("Login() error = %v, want %v", err, apperrors.ErrInvalidCredentials)
			}
			if len(f.sessions.started) != 0 {
				t.Error("a refused sign-in started a session")
			}
			if _, err := f.users.GetByWalletAddress(t.Context(), address); err == nil {
				t.Error("a refused sign-in registered the wallet")
			}
		})
	}
}

// A nonce is good for one attempt: a captured request cannot be replayed, and a
// failed attempt cannot be retried against the same nonce.
func TestUseCase_Login_NonceIsSingleUse(t *testing.T) {
	t.Run("after a successful sign-in", func(t *testing.T) {
		f := newFixture(t)
		_, message := f.challenge(t)
		signature := signMessage(t, testKey, message)

		if _, _, err := f.useCase.Login(t.Context(), testWallet, signature, message); err != nil {
			t.Fatalf("Login() error = %v", err)
		}
		if _, _, err := f.useCase.Login(t.Context(), testWallet, signature, message); !errors.Is(err, apperrors.ErrInvalidCredentials) {
			t.Fatalf("replayed Login() error = %v, want %v", err, apperrors.ErrInvalidCredentials)
		}
	})

	t.Run("after a failed attempt", func(t *testing.T) {
		f := newFixture(t)
		_, message := f.challenge(t)

		if _, _, err := f.useCase.Login(t.Context(), testWallet, "0xsignature", message); err == nil {
			t.Fatal("Login() with a bad signature returned nil")
		}
		// Even the right signature is too late now.
		_, _, err := f.useCase.Login(t.Context(), testWallet, signMessage(t, testKey, message), message)
		if !errors.Is(err, apperrors.ErrInvalidCredentials) {
			t.Fatalf("Login() after a failed attempt error = %v, want %v", err, apperrors.ErrInvalidCredentials)
		}
	})
}

func TestUseCase_Login_NonceExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)

		_, message := f.challenge(t)
		time.Sleep(testNonceTTL - time.Second)
		if _, _, err := f.useCase.Login(t.Context(), testWallet, signMessage(t, testKey, message), message); err != nil {
			t.Fatalf("Login() just before the nonce expires error = %v", err)
		}

		_, message = f.challenge(t)
		time.Sleep(testNonceTTL + time.Second)
		_, _, err := f.useCase.Login(t.Context(), testWallet, signMessage(t, testKey, message), message)
		if !errors.Is(err, apperrors.ErrInvalidCredentials) {
			t.Fatalf("Login() after the nonce expired error = %v, want %v", err, apperrors.ErrInvalidCredentials)
		}
	})
}

// The address may arrive in any case; it names the same wallet and the same user.
func TestUseCase_Login_AddressCaseDoesNotMatter(t *testing.T) {
	f := newFixture(t)
	first := f.login(t)

	// The message is requested with one spelling of the address and answered with another.
	_, message, err := f.useCase.GetNonce(t.Context(), strings.ToUpper(testWallet[2:]))
	if err != nil {
		t.Fatalf("GetNonce() error = %v", err)
	}
	again, _, err := f.useCase.Login(t.Context(), strings.ToLower(testWallet), signMessage(t, testKey, message), message)
	if err != nil {
		t.Fatalf("Login() with a lower-case address error = %v", err)
	}
	if again.ID != first.ID {
		t.Errorf("lower-case address signed in as %s, want the same user %s", again.ID, first.ID)
	}
}

func TestConfig_Validate(t *testing.T) {
	valid := testConfig
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() of a complete configuration error = %v", err)
	}

	broken := map[string]func(*Config){
		"domain":    func(c *Config) { c.Domain = "" },
		"uri":       func(c *Config) { c.URI = "" },
		"statement": func(c *Config) { c.Statement = "line one\nline two" },
		"chain_id":  func(c *Config) { c.ChainID = 0 },
		"nonce_ttl": func(c *Config) { c.NonceTTL = 0 },
	}
	for field, mutate := range broken {
		cfg := testConfig
		mutate(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("Validate() with a bad %s error = %v, want one naming it", field, err)
		}
		// The use case refuses to be built on it.
		if _, err := NewUseCase(Params{Config: cfg}); err == nil {
			t.Errorf("NewUseCase() with a bad %s returned nil", field)
		}
	}

	// A statement is optional.
	cfg := testConfig
	cfg.Statement = ""
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() without a statement error = %v", err)
	}
}
