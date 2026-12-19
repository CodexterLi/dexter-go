package bootstrap

import (
	"errors"
	"fmt"
	"net/url"

	pkgjwt "dexter/pkg/auth/jwt"
	"dexter/pkg/infra/database"
	oauthApp "dexter/services/api/internal/application/oauth"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/domain/oauth"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/infrastructure/external/clientmetadata"
	"dexter/services/api/internal/transport/http/handler"
	"dexter/services/api/internal/transport/http/middleware"
	"dexter/services/api/internal/transport/http/router"
	mcptransport "dexter/services/api/internal/transport/mcp"

	"github.com/gin-gonic/gin"
)

// This file builds the MCP endpoint and the OAuth authorization in front of it.

// ProvideOAuthUseCase provides the OAuth authorization of the MCP endpoint, or
// nil when mcp.enabled or mcp.oauth.enabled is off. A grant is a session of a
// kind of its own, kept in the same store as the browser sessions, so revoking
// a user's sessions revokes their grants.
func ProvideOAuthUseCase(
	cfg *config.Config,
	userRepo user.Repository,
	signer *pkgjwt.Signer,
	verifier *pkgjwt.Verifier,
	stores AuthStores,
	redis *database.RedisClient,
) (*oauthApp.UseCase, error) {
	if !cfg.MCP.Enabled || !cfg.MCP.OAuth.Enabled {
		return nil, nil
	}

	oauthCfg, err := oauthSettings(cfg)
	if err != nil {
		return nil, fmt.Errorf("mcp.oauth: %w", err)
	}

	clients := make([]oauth.Client, 0, len(cfg.MCP.OAuth.Clients))
	for _, client := range cfg.MCP.OAuth.Clients {
		clients = append(clients, oauth.Client{ID: client.ClientID, Name: client.Name, RedirectURIs: client.RedirectURIs})
	}
	var fetcher *clientmetadata.Fetcher
	if cfg.MCP.OAuth.ClientMetadataDocuments {
		fetcher = clientmetadata.NewFetcher()
	}
	resolver, err := clientmetadata.NewResolver(clients, fetcher, redis.GetClient(), oauthCfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("mcp.oauth.clients: %w", err)
	}

	useCaseCfg := oauthApp.Config{Issuer: oauthCfg.Issuer, Resource: oauthCfg.Resource}
	grants, err := newSessionService(userRepo, cfg, signer, verifier, stores, oauthApp.SessionKind(useCaseCfg))
	if err != nil {
		return nil, err
	}

	return oauthApp.NewUseCase(oauthApp.Params{
		Users:      userRepo,
		Clients:    resolver,
		Challenges: stores.Challenges,
		Sessions:   grants,
		Config:     useCaseCfg,
	}), nil
}

// oauthSettings checks the mcp.oauth settings and returns what the OAuth
// endpoints publish. A setting the flow could not work with is reported at
// startup rather than to the first client that tries.
func oauthSettings(cfg *config.Config) (handler.OAuthConfig, error) {
	oauthCfg := oauthHandlerConfig(cfg)

	// Codes and tokens travel over the issuer's URL: plain HTTP is for a
	// developer's own machine only.
	useCaseCfg := oauthApp.Config{Issuer: oauthCfg.Issuer, Resource: oauthCfg.Resource}
	if err := useCaseCfg.Validate(cfg.Server.Mode == gin.ReleaseMode); err != nil {
		return handler.OAuthConfig{}, err
	}

	login, err := url.Parse(oauthCfg.LoginURL)
	if err != nil || login.Host == "" || (login.Scheme != "http" && login.Scheme != "https") {
		return handler.OAuthConfig{}, errors.New("login_url must be an absolute http(s) URL")
	}
	return oauthCfg, nil
}

// oauthHandlerConfig derives what the OAuth endpoints publish from the configuration.
func oauthHandlerConfig(cfg *config.Config) handler.OAuthConfig {
	issuer := cfg.MCP.OAuth.Issuer
	return handler.OAuthConfig{
		Issuer:                  issuer,
		Resource:                issuer + mcptransport.Path,
		LoginURL:                cfg.MCP.OAuth.LoginURL,
		ClientMetadataDocuments: cfg.MCP.OAuth.ClientMetadataDocuments,
	}
}

// ProvideMCPEndpoint provides the Model Context Protocol endpoint, or nil when
// mcp.enabled is off. An agent authenticates with an API key or, when
// mcp.oauth is on, with an access token a user granted it.
func ProvideMCPEndpoint(
	cfg *config.Config,
	services *Services,
	userRepo user.Repository,
	oauthUseCase *oauthApp.UseCase,
) *router.MCPEndpoint {
	if !cfg.MCP.Enabled {
		return nil
	}

	endpoint := &router.MCPEndpoint{
		Handler: mcptransport.NewHandler(mcptransport.Services{
			Users:   services.User,
			APIKeys: services.ApiKey,
		}),
	}
	apiKeyAuth := middleware.ApiKeyAuth(services.ApiKey, userRepo)
	if oauthUseCase == nil {
		endpoint.Auth = middleware.MCPAuth(nil, apiKeyAuth, "")
		return endpoint
	}

	oauthCfg := oauthHandlerConfig(cfg)
	endpoint.OAuth = handler.NewOAuthHandler(oauthUseCase, services.Session, oauthCfg)
	endpoint.Auth = middleware.MCPAuth(
		oauthUseCase.Authenticate,
		apiKeyAuth,
		// The metadata document of the MCP endpoint itself: the path-suffixed form.
		oauthCfg.Issuer+handler.OAuthResourceMetadataPath+mcptransport.Path,
	)
	return endpoint
}
