// Package wallet signs users in with their wallet: Sign-In with Ethereum
// (EIP-4361), registering a wallet on its first sign-in.
//
// It proves who the user is and nothing more. The session and its tokens come
// from application/session, as for every other way of signing in.
package wallet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	pkgwallet "dexter/pkg/auth/wallet"
	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/core/logger"
	"dexter/pkg/util/crypto"
	"dexter/services/api/internal/application/session"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/user"

	"go.uber.org/zap"
)

// Config is what a Sign-In with Ethereum message tells the wallet user, and
// how long they have to sign it.
type Config struct {
	Domain    string        // host[:port] of the site asking for the signature
	URI       string        // the origin the signature is for
	Statement string        // one line shown to the user; may be empty
	ChainID   int64         // EIP-155 chain ID shown to the user
	NonceTTL  time.Duration // how long an issued message may be signed and returned
}

// Validate reports the first setting that would produce a malformed message.
func (c Config) Validate() error {
	switch {
	case c.Domain == "":
		return errors.New("domain is required")
	case c.URI == "":
		return errors.New("uri is required")
	case strings.ContainsAny(c.Statement, "\r\n"):
		return errors.New("statement must be a single line")
	case c.ChainID <= 0:
		return errors.New("chain_id must be positive")
	case c.NonceTTL <= 0:
		return errors.New("nonce_ttl must be positive")
	}
	return nil
}

// Why a wallet sign-in is refused. All of them are answered as invalid
// credentials; the message tells a developer which step failed.
var (
	errInvalidWalletAddress = apperrors.ErrBadRequest.WithMessage("wallet_address is not a valid EVM address")
	errSignInExpired        = apperrors.ErrInvalidCredentials.WithMessage("sign-in message expired or already used; request a new one")
	errSignInMismatch       = apperrors.ErrInvalidCredentials.WithMessage("sign-in message is not the one issued to this wallet")
	errSignatureMismatch    = apperrors.ErrInvalidCredentials.WithMessage("signature does not match the wallet")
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
	Users user.Repository
	// Challenges holds the sign-in messages issued and not yet answered.
	Challenges authDomain.ChallengeStore
	Sessions   SessionStarter
	Logins     LoginRecorder
	Config     Config
}

// UseCase signs users in with a wallet signature. It spans the user and
// session domains.
//
// Signing in takes two requests: GetNonce hands the wallet the message to
// sign, Login brings the signature back. The message is kept in between and
// can be answered once.
type UseCase struct {
	users      user.Repository
	challenges authDomain.ChallengeStore
	sessions   SessionStarter
	logins     LoginRecorder
	cfg        Config
}

// NewUseCase creates the wallet sign-in use case. A message the wallet could
// not render is a configuration error.
func NewUseCase(p Params) (*UseCase, error) {
	if err := p.Config.Validate(); err != nil {
		return nil, err
	}
	return &UseCase{
		users: p.Users, challenges: p.Challenges, sessions: p.Sessions, logins: p.Logins, cfg: p.Config,
	}, nil
}

// GetNonce issues the message a wallet must sign to sign in, and the
// single-use nonce inside it.
//
// The message is remembered under its nonce until it is signed and returned,
// or the nonce expires. Building it here rather than in the client means the
// client cannot choose what the user signs.
func (uc *UseCase) GetNonce(ctx context.Context, walletAddress string) (nonce, message string, err error) {
	address, err := pkgwallet.ChecksumAddress(walletAddress)
	if err != nil {
		return "", "", errInvalidWalletAddress
	}

	nonce, err = crypto.GenerateNonce()
	if err != nil {
		return "", "", fmt.Errorf("failed to generate nonce: %w", err)
	}

	now := time.Now()
	message = authDomain.SignInMessage{
		Domain:    uc.cfg.Domain,
		Address:   address,
		Statement: uc.cfg.Statement,
		URI:       uc.cfg.URI,
		ChainID:   uc.cfg.ChainID,
		Nonce:     nonce,
		IssuedAt:  now,
		ExpiresAt: now.Add(uc.cfg.NonceTTL),
	}.String()

	err = uc.challenges.Put(ctx, authDomain.ChallengeWalletSignIn, nonce, []byte(message), uc.cfg.NonceTTL)
	if err != nil {
		return "", "", fmt.Errorf("failed to store sign-in message: %w", err)
	}
	return nonce, message, nil
}

// Login exchanges a signed sign-in message for a session, registering the
// wallet on its first sign-in.
func (uc *UseCase) Login(
	ctx context.Context, walletAddr, signature, message string,
) (*user.User, *session.TokenPair, error) {
	// 1. Verify that the wallet signed the message this service issued to it.
	if err := uc.verifySignIn(ctx, walletAddr, signature, message); err != nil {
		return nil, nil, err
	}

	// 2. Normalize the wallet address (lowercase).
	walletAddress := pkgwallet.NormalizeAddress(walletAddr)

	// 3. Look up the user.
	userEntity, err := uc.users.GetByWalletAddress(ctx, walletAddress)

	// 4. Auto-register if the user does not exist.
	// errors.Is keeps matching when a repository wraps the sentinel with extra context.
	if errors.Is(err, user.ErrNotFound) {
		userEntity = &user.User{
			WalletAddress: walletAddress,
			IsActive:      true,
		}

		if err := uc.users.Create(ctx, userEntity); err != nil {
			return nil, nil, fmt.Errorf("failed to create user: %w", err)
		}
	} else if err != nil {
		return nil, nil, fmt.Errorf("failed to get user: %w", err)
	}

	// 5. Ensure the user is active.
	if !userEntity.IsActive {
		return nil, nil, apperrors.ErrUserInactive
	}

	// 6. Start a session and issue its access and refresh tokens.
	tokens, err := uc.sessions.Start(ctx, userEntity)
	if err != nil {
		return nil, nil, err
	}

	// 7. Record the login. The user is signed in either way, so a failure
	// here is logged and not returned.
	if err := uc.logins.RecordLogin(ctx, userEntity.ID); err != nil {
		logger.Ctx(ctx).Warn("Failed to record login", zap.Stringer("user_id", userEntity.ID), zap.Error(err))
	}

	return userEntity, tokens, nil
}

// verifySignIn checks a signed sign-in message.
func (uc *UseCase) verifySignIn(ctx context.Context, walletAddr, signature, message string) error {
	address, err := pkgwallet.ChecksumAddress(walletAddr)
	if err != nil {
		return errInvalidWalletAddress
	}

	// 1. The message must be one this service issued and nobody answered yet.
	// Taking it removes it: a nonce is good for one attempt, right or wrong,
	// so a captured signature cannot be replayed and a nonce cannot be guessed at.
	nonce, ok := authDomain.SignInNonce(message)
	if !ok {
		return errSignInMismatch
	}
	issued, err := uc.challenges.Take(ctx, authDomain.ChallengeWalletSignIn, nonce)
	if errors.Is(err, authDomain.ErrChallengeNotFound) {
		return errSignInExpired
	}
	if err != nil {
		return fmt.Errorf("failed to load sign-in message: %w", err)
	}

	// 2. It must be exactly what was issued, and issued to this address: the
	// second line of a sign-in message is the address it was made for.
	if string(issued) != message || authDomain.SignInAddress(message) != address {
		return errSignInMismatch
	}

	// 3. The wallet must have signed it.
	if err := pkgwallet.VerifySignature(address, message, signature); err != nil {
		return errSignatureMismatch
	}
	return nil
}
