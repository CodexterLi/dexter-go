package bootstrap

import (
	"fmt"

	pkgjwt "dexter/pkg/auth/jwt"
	passkeyApp "dexter/services/api/internal/application/passkey"
	sessionApp "dexter/services/api/internal/application/session"
	userApp "dexter/services/api/internal/application/user"
	walletApp "dexter/services/api/internal/application/wallet"
	"dexter/services/api/internal/config"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/passkey"
	"dexter/services/api/internal/domain/user"
)

// This file builds signing in from the configuration: the session service
// every sign-in ends in, and the sign-in methods (wallet, passkey). A setting
// a sign-in could not work with is reported here, at startup.

// AuthStores groups the Redis-backed stores behind signing in: the sessions,
// and the challenges of the sign-in methods.
type AuthStores struct {
	Sessions   authDomain.SessionStore
	Challenges authDomain.ChallengeStore
}

// ProvideSessionService provides the browser session service: where every way
// of signing in ends, and what authenticates the requests of a signed-in user.
func ProvideSessionService(
	userRepo user.Repository,
	cfg *config.Config,
	signer *pkgjwt.Signer,
	verifier *pkgjwt.Verifier,
	stores AuthStores,
) (sessionApp.Service, error) {
	return newSessionService(userRepo, cfg, signer, verifier, stores, sessionApp.Browser())
}

// newSessionService builds the session service of one kind of session. Every
// kind shares the users, the signing keys and the session store, which is what
// lets revoking a user's sessions end them all.
func newSessionService(
	userRepo user.Repository,
	cfg *config.Config,
	signer *pkgjwt.Signer,
	verifier *pkgjwt.Verifier,
	stores AuthStores,
	kind sessionApp.Kind,
) (sessionApp.Service, error) {
	previousKeys, err := previousSigningKeys(cfg)
	if err != nil {
		return nil, err
	}

	return sessionApp.NewService(sessionApp.Params{
		Users:        userRepo,
		JWT:          &cfg.JWT,
		Signer:       signer,
		Verifier:     verifier,
		PreviousKeys: previousKeys,
		Store:        stores.Sessions,
		Kind:         kind,
	}), nil
}

// ProvideWalletUseCase provides the wallet sign-in. A sign-in message the
// wallet could not render is a configuration error, reported at startup.
func ProvideWalletUseCase(
	userRepo user.Repository,
	users userApp.Service,
	cfg *config.Config,
	stores AuthStores,
	sessions sessionApp.Service,
) (*walletApp.UseCase, error) {
	useCase, err := walletApp.NewUseCase(walletApp.Params{
		Users:      userRepo,
		Challenges: stores.Challenges,
		Sessions:   sessions,
		Logins:     users,
		Config: walletApp.Config{
			Domain:    cfg.SIWE.Domain,
			URI:       cfg.SIWE.URI,
			Statement: cfg.SIWE.Statement,
			ChainID:   cfg.SIWE.ChainID,
			NonceTTL:  cfg.SIWE.NonceTTL,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("siwe: %w", err)
	}
	return useCase, nil
}

// ProvidePasskeyUseCase provides the passkey use case. It signs users in
// through the same session service as a wallet sign-in, so a passkey session
// is an ordinary session.
func ProvidePasskeyUseCase(
	userRepo user.Repository,
	users userApp.Service,
	passkeyRepo passkey.Repository,
	cfg *config.Config,
	stores AuthStores,
	sessions sessionApp.Service,
) (*passkeyApp.UseCase, error) {
	useCase, err := passkeyApp.NewUseCase(passkeyApp.Params{
		Users:      userRepo,
		Passkeys:   passkeyRepo,
		Challenges: stores.Challenges,
		Sessions:   sessions,
		Logins:     users,
		Config: passkeyApp.Config{
			RPID:         cfg.Passkey.RPID,
			RPName:       cfg.Passkey.RPName,
			Origins:      cfg.Passkey.Origins,
			ChallengeTTL: cfg.Passkey.ChallengeTTL,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("passkey: %w", err)
	}
	return useCase, nil
}
