// Package passkey lets users register passkeys (WebAuthn) and sign in with
// them: an additional way of signing in to an account that already exists.
//
// It proves who the user is and nothing more. The session and its tokens come
// from application/session, as for every other way of signing in.
package passkey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/core/logger"
	"dexter/services/api/internal/application/session"
	authDomain "dexter/services/api/internal/domain/auth"
	passkeyDomain "dexter/services/api/internal/domain/passkey"
	"dexter/services/api/internal/domain/user"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"go.uber.org/zap"
)

// defaultPasskeyName labels a passkey whose owner gave it no name.
const defaultPasskeyName = "Passkey"

// Config identifies this site to browsers and authenticators (WebAuthn).
type Config struct {
	// RPID is the domain passkeys are bound to: no scheme, no port. Changing it
	// later orphans every passkey already registered.
	RPID string
	// RPName is what the browser shows the user when a passkey is created.
	RPName string
	// Origins are the pages allowed to create and use passkeys.
	Origins []string
	// ChallengeTTL is how long the user has to complete a ceremony.
	ChallengeTTL time.Duration
}

// Validate reports the first setting a ceremony could not work with.
func (c Config) Validate() error {
	switch {
	case c.RPID == "":
		return errors.New("rp_id is required")
	case strings.Contains(c.RPID, "://") || strings.Contains(c.RPID, ":"):
		return errors.New("rp_id is a bare domain, without scheme or port")
	case c.RPName == "":
		return errors.New("rp_name is required")
	case len(c.Origins) == 0:
		return errors.New("origins needs at least one origin")
	case c.ChallengeTTL <= 0:
		return errors.New("challenge_ttl must be positive")
	}
	return nil
}

// Why a passkey ceremony is refused. The message tells a developer which step
// failed; why a signature did not verify is logged, not sent.
var (
	errPasskeyRegistrationExpired  = apperrors.ErrBadRequest.WithMessage("passkey registration expired or already completed; start again")
	errPasskeyRegistrationRejected = apperrors.ErrBadRequest.WithMessage("passkey registration could not be verified")
	errPasskeyExists               = apperrors.ErrConflict.WithMessage("this passkey is already registered")
	errPasskeySignInExpired        = apperrors.ErrInvalidCredentials.WithMessage("passkey challenge expired or already used; start again")
	errPasskeyRejected             = apperrors.ErrInvalidCredentials.WithMessage("passkey could not be verified")
)

// SessionStarter opens the session a sign-in ends in. It is implemented by
// the browser session service of application/session.
type SessionStarter interface {
	Start(ctx context.Context, userEntity *user.User) (*session.TokenPair, error)
}

// LoginRecorder notes that a user has just signed in. It is implemented by
// application/user.Service, which stamps the last-login time and drops its
// cached copy of the user.
type LoginRecorder interface {
	RecordLogin(ctx context.Context, userID uuid.UUID) error
}

// Params are the collaborators and settings of UseCase.
type Params struct {
	Users      user.Repository
	Passkeys   passkeyDomain.Repository
	Challenges authDomain.ChallengeStore
	// Sessions is what a passkey sign-in ends in: the same session as every
	// other way of signing in.
	Sessions SessionStarter
	Logins   LoginRecorder
	Config   Config
}

// UseCase lets a signed-in user register passkeys and lets anyone sign
// in with one. It spans the user, passkey and session domains.
//
// Both ceremonies take two requests: the first hands the browser a challenge,
// the second brings back what the authenticator signed. The challenge is kept
// in between and can be answered once.
type UseCase struct {
	users      user.Repository
	passkeys   passkeyDomain.Repository
	challenges authDomain.ChallengeStore
	sessions   SessionStarter
	logins     LoginRecorder
	webAuthn   *webauthn.WebAuthn
	ttl        time.Duration
}

// NewUseCase creates the passkey use case.
func NewUseCase(p Params) (*UseCase, error) {
	if err := p.Config.Validate(); err != nil {
		return nil, err
	}
	webAuthn, err := webauthn.New(&webauthn.Config{
		RPID:          p.Config.RPID,
		RPDisplayName: p.Config.RPName,
		RPOrigins:     p.Config.Origins,
	})
	if err != nil {
		return nil, fmt.Errorf("webauthn: %w", err)
	}

	return &UseCase{
		users:      p.Users,
		passkeys:   p.Passkeys,
		challenges: p.Challenges,
		sessions:   p.Sessions,
		logins:     p.Logins,
		webAuthn:   webAuthn,
		ttl:        p.Config.ChallengeTTL,
	}, nil
}

// webAuthnUser presents a user and their passkeys to the WebAuthn library.
type webAuthnUser struct {
	user        *user.User
	credentials []webauthn.Credential
}

// WebAuthnID is the user handle stored in the authenticator: the user ID, so a
// sign-in can name its user without the user typing anything.
func (u *webAuthnUser) WebAuthnID() []byte { return u.user.ID[:] }

func (u *webAuthnUser) WebAuthnName() string { return u.user.WalletAddress }

func (u *webAuthnUser) WebAuthnDisplayName() string { return u.user.WalletAddress }

func (u *webAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// BeginRegistration returns the options a browser creates a passkey with.
func (uc *UseCase) BeginRegistration(ctx context.Context, userID uuid.UUID) (*protocol.CredentialCreation, error) {
	owner, err := uc.owner(ctx, userID)
	if err != nil {
		return nil, err
	}

	// 1. Ask for a discoverable credential, so signing in needs no identifier,
	// and name the user's existing passkeys so an authenticator that already
	// holds one refuses to create a second.
	exclusions := make([]protocol.CredentialDescriptor, 0, len(owner.credentials))
	for i := range owner.credentials {
		exclusions = append(exclusions, owner.credentials[i].Descriptor())
	}
	options, ceremony, err := uc.webAuthn.BeginRegistration(owner,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithExclusions(exclusions),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to begin passkey registration: %w", err)
	}

	// 2. Remember the challenge until the browser answers.
	if err := uc.saveChallenge(ctx, passkeyDomain.ChallengeRegistration, ceremony); err != nil {
		return nil, err
	}
	return options, nil
}

// FinishRegistration verifies what the authenticator returned and stores the new passkey.
func (uc *UseCase) FinishRegistration(
	ctx context.Context, userID uuid.UUID, name string, response *protocol.ParsedCredentialCreationData,
) (*passkeyDomain.Passkey, error) {
	// 1. The response must answer a challenge issued to this user and not answered yet.
	ceremony, err := uc.takeChallenge(ctx, passkeyDomain.ChallengeRegistration, response.Response.CollectedClientData.Challenge)
	if errors.Is(err, authDomain.ErrChallengeNotFound) {
		return nil, errPasskeyRegistrationExpired
	}
	if err != nil {
		return nil, err
	}

	owner, err := uc.owner(ctx, userID)
	if err != nil {
		return nil, err
	}

	// 2. Verify the response: challenge, origin, relying party and attestation.
	credential, err := uc.webAuthn.CreateCredential(owner, *ceremony, response)
	if err != nil {
		logger.Ctx(ctx).Warn("Passkey registration rejected", zap.Stringer("user_id", userID), zap.Error(err))
		return nil, errPasskeyRegistrationRejected
	}

	// 3. Store it.
	record, err := json.Marshal(credential)
	if err != nil {
		return nil, fmt.Errorf("failed to encode passkey: %w", err)
	}
	created := &passkeyDomain.Passkey{
		UserID:       userID,
		Name:         passkeyName(name),
		CredentialID: credential.ID,
		Record:       record,
	}
	if err := uc.passkeys.Create(ctx, created); err != nil {
		if errors.Is(err, passkeyDomain.ErrAlreadyExists) {
			return nil, errPasskeyExists
		}
		return nil, fmt.Errorf("failed to store passkey: %w", err)
	}
	return created, nil
}

// List returns the passkeys of a user, newest first.
func (uc *UseCase) List(ctx context.Context, userID uuid.UUID) ([]*passkeyDomain.Passkey, error) {
	passkeys, err := uc.passkeys.ListByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list passkeys: %w", err)
	}
	return passkeys, nil
}

// Delete removes one of a user's passkeys. Sessions it started stay valid:
// removing a way to sign in does not sign anyone out.
func (uc *UseCase) Delete(ctx context.Context, userID, id uuid.UUID) error {
	if err := uc.passkeys.Delete(ctx, id, userID); err != nil {
		return fmt.Errorf("failed to delete passkey: %w", err)
	}
	return nil
}

// BeginSignIn returns the options a browser asks an authenticator to sign in
// with. No user is named: the authenticator offers the passkeys it holds for
// this site, and the one chosen names its user.
func (uc *UseCase) BeginSignIn(ctx context.Context) (*protocol.CredentialAssertion, error) {
	options, ceremony, err := uc.webAuthn.BeginDiscoverableLogin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin passkey sign-in: %w", err)
	}
	if err := uc.saveChallenge(ctx, passkeyDomain.ChallengeSignIn, ceremony); err != nil {
		return nil, err
	}
	return options, nil
}

// FinishSignIn verifies a passkey assertion and starts a session for its user.
func (uc *UseCase) FinishSignIn(
	ctx context.Context, response *protocol.ParsedCredentialAssertionData,
) (*user.User, *session.TokenPair, error) {
	// 1. The response must answer a challenge this service issued and nobody answered yet.
	ceremony, err := uc.takeChallenge(ctx, passkeyDomain.ChallengeSignIn, response.Response.CollectedClientData.Challenge)
	if errors.Is(err, authDomain.ErrChallengeNotFound) {
		return nil, nil, errPasskeySignInExpired
	}
	if err != nil {
		return nil, nil, err
	}

	// 2. Find the passkey the response names and verify the signature with its
	// public key. The library also checks the challenge, the origin, the relying
	// party and that the user handle is the passkey owner's.
	var (
		used     *passkeyDomain.Passkey
		owner    *user.User
		storeErr error
	)
	_, credential, err := uc.webAuthn.ValidatePasskeyLogin(func(rawID, _ []byte) (webauthn.User, error) {
		found, account, err := uc.signInCandidate(ctx, rawID)
		if err != nil {
			// A storage failure is not the caller's fault; keep it apart from a rejection.
			if !errors.Is(err, passkeyDomain.ErrNotFound) && !errors.Is(err, user.ErrNotFound) {
				storeErr = err
			}
			return nil, err
		}
		used, owner = found, account.user
		return account, nil
	}, *ceremony, response)
	if storeErr != nil {
		return nil, nil, fmt.Errorf("failed to load passkey: %w", storeErr)
	}
	if err != nil {
		logger.Ctx(ctx).Warn("Passkey sign-in rejected", zap.Error(err))
		return nil, nil, errPasskeyRejected
	}
	// A signature counter that went backwards means two copies of the key exist.
	if credential.Authenticator.CloneWarning {
		logger.Ctx(ctx).Warn("Passkey sign-in rejected: authenticator may be cloned",
			zap.Stringer("user_id", owner.ID), zap.Stringer("passkey_id", used.ID))
		return nil, nil, errPasskeyRejected
	}

	// 3. Ensure the user is active.
	if !owner.IsActive {
		return nil, nil, apperrors.ErrUserInactive
	}

	// 4. Keep the record current: the signature counter and backup state move with every use.
	record, err := json.Marshal(credential)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encode passkey: %w", err)
	}
	if err := uc.passkeys.UpdateUsage(ctx, used.ID, record, time.Now()); err != nil {
		return nil, nil, fmt.Errorf("failed to update passkey: %w", err)
	}

	// 5. Start a session and issue its tokens.
	tokens, err := uc.sessions.Start(ctx, owner)
	if err != nil {
		return nil, nil, err
	}

	// 6. Record the login. The user is signed in either way, so a failure
	// here is logged and not returned.
	if err := uc.logins.RecordLogin(ctx, owner.ID); err != nil {
		logger.Ctx(ctx).Warn("Failed to record login", zap.Stringer("user_id", owner.ID), zap.Error(err))
	}

	return owner, tokens, nil
}

// signInCandidate loads the passkey with the given credential ID and its owner.
func (uc *UseCase) signInCandidate(ctx context.Context, credentialID []byte) (*passkeyDomain.Passkey, *webAuthnUser, error) {
	found, err := uc.passkeys.GetByCredentialID(ctx, credentialID)
	if err != nil {
		return nil, nil, err
	}
	owner, err := uc.users.GetByID(ctx, found.UserID)
	if err != nil {
		return nil, nil, err
	}
	credential, err := decodeCredential(found)
	if err != nil {
		return nil, nil, err
	}
	return found, &webAuthnUser{user: owner, credentials: []webauthn.Credential{credential}}, nil
}

// owner loads an active user together with the passkeys they already have.
func (uc *UseCase) owner(ctx context.Context, userID uuid.UUID) (*webAuthnUser, error) {
	account, err := uc.users.GetByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}
	if !account.IsActive {
		return nil, apperrors.ErrUserInactive
	}

	stored, err := uc.passkeys.ListByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list passkeys: %w", err)
	}
	credentials := make([]webauthn.Credential, 0, len(stored))
	for _, p := range stored {
		credential, err := decodeCredential(p)
		if err != nil {
			return nil, err
		}
		credentials = append(credentials, credential)
	}
	return &webAuthnUser{user: account, credentials: credentials}, nil
}

// saveChallenge keeps the state of a ceremony until its second request.
func (uc *UseCase) saveChallenge(ctx context.Context, kind string, ceremony *webauthn.SessionData) error {
	state, err := json.Marshal(ceremony)
	if err != nil {
		return fmt.Errorf("failed to encode passkey challenge: %w", err)
	}
	if err := uc.challenges.Put(ctx, kind, ceremony.Challenge, state, uc.ttl); err != nil {
		return fmt.Errorf("failed to store passkey challenge: %w", err)
	}
	return nil
}

// takeChallenge returns the state of a ceremony and removes it, so a response
// can be presented once. It returns authDomain.ErrChallengeNotFound unwrapped.
func (uc *UseCase) takeChallenge(ctx context.Context, kind, challenge string) (*webauthn.SessionData, error) {
	state, err := uc.challenges.Take(ctx, kind, challenge)
	if errors.Is(err, authDomain.ErrChallengeNotFound) {
		return nil, authDomain.ErrChallengeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load passkey challenge: %w", err)
	}

	var ceremony webauthn.SessionData
	if err := json.Unmarshal(state, &ceremony); err != nil {
		return nil, fmt.Errorf("failed to decode passkey challenge: %w", err)
	}
	return &ceremony, nil
}

// decodeCredential reads the WebAuthn credential record of a stored passkey.
func decodeCredential(p *passkeyDomain.Passkey) (webauthn.Credential, error) {
	var credential webauthn.Credential
	if err := json.Unmarshal(p.Record, &credential); err != nil {
		return credential, fmt.Errorf("failed to decode passkey %s: %w", p.ID, err)
	}
	return credential, nil
}

// passkeyName returns the label to store for a passkey.
func passkeyName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultPasskeyName
	}
	if runes := []rune(name); len(runes) > passkeyDomain.MaxNameLength {
		return string(runes[:passkeyDomain.MaxNameLength])
	}
	return name
}
