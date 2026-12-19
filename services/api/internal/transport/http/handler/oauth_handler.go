package handler

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"

	"dexter/pkg/http/response"
	oauthApp "dexter/services/api/internal/application/oauth"
	sessionApp "dexter/services/api/internal/application/session"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/oauth"
	"dexter/services/api/internal/domain/user"
	oauthDTO "dexter/services/api/internal/transport/http/dto/oauth"

	"github.com/gin-gonic/gin"
)

// Where the OAuth endpoints are served. They sit at the root, like /mcp: the
// well-known paths are fixed by RFC 8414 and RFC 9728, and the metadata
// documents tell clients where the other two are.
const (
	OAuthAuthorizePath        = "/oauth/authorize"
	OAuthTokenPath            = "/oauth/token"
	OAuthServerMetadataPath   = "/.well-known/oauth-authorization-server"
	OAuthResourceMetadataPath = "/.well-known/oauth-protected-resource"
)

// LoginReturnParameter tells the sign-in page where to send the browser once
// the user is signed in. Frontends read it, so the name is part of the shared
// contract (docs/api/contract.yaml, x-contract.mcp-oauth).
const LoginReturnParameter = "return_to"

// metadataCacheControl lets clients reuse the metadata documents briefly.
const metadataCacheControl = "public, max-age=300"

// OAuthConfig is what the OAuth endpoints publish about themselves.
type OAuthConfig struct {
	// Issuer is the public base URL of this API.
	Issuer string
	// Resource is the URL of the MCP endpoint tokens are issued for.
	Resource string
	// LoginURL is the page that signs a user in. A browser that arrives at the
	// authorization endpoint without a session is sent there.
	LoginURL string
	// ClientMetadataDocuments reports whether a client may identify itself
	// with a Client ID Metadata Document.
	ClientMetadataDocuments bool
}

// OAuthHandler serves the OAuth 2.1 authorization server MCP clients use:
// the two metadata documents, the authorization endpoint with its consent
// page, and the token endpoint.
type OAuthHandler struct {
	oauth    *oauthApp.UseCase
	sessions sessionApp.Service
	cfg      OAuthConfig
}

// NewOAuthHandler creates an OAuthHandler instance. sessions tells who is
// signed in at the browser that reaches the authorization endpoint.
func NewOAuthHandler(oauthUseCase *oauthApp.UseCase, sessions sessionApp.Service, cfg OAuthConfig) *OAuthHandler {
	return &OAuthHandler{oauth: oauthUseCase, sessions: sessions, cfg: cfg}
}

// ResourceMetadata tells a client which authorization server to use for the
// MCP endpoint.
func (h *OAuthHandler) ResourceMetadata(c *gin.Context) {
	c.Header("Cache-Control", metadataCacheControl)
	response.OK(c, oauthDTO.ProtectedResourceMetadata{
		Resource:               h.cfg.Resource,
		AuthorizationServers:   []string{h.cfg.Issuer},
		ScopesSupported:        []string{oauth.ScopeMCP},
		BearerMethodsSupported: []string{"header"},
	})
}

// ServerMetadata describes the authorization server.
func (h *OAuthHandler) ServerMetadata(c *gin.Context) {
	c.Header("Cache-Control", metadataCacheControl)
	response.OK(c, oauthDTO.AuthorizationServerMetadata{
		Issuer:                            h.cfg.Issuer,
		AuthorizationEndpoint:             h.cfg.Issuer + OAuthAuthorizePath,
		TokenEndpoint:                     h.cfg.Issuer + OAuthTokenPath,
		ResponseTypesSupported:            []string{oauth.ResponseTypeCode},
		GrantTypesSupported:               []string{oauth.GrantAuthorizationCode, oauth.GrantRefreshToken},
		CodeChallengeMethodsSupported:     []string{oauth.ChallengeMethodS256},
		TokenEndpointAuthMethodsSupported: []string{oauth.AuthMethodNone},
		ScopesSupported:                   []string{oauth.ScopeMCP},
		AuthorizationResponseIssParameter: true,
		ClientIDMetadataDocumentSupported: h.cfg.ClientMetadataDocuments,
	})
}

// Authorize is where a client sends the user's browser to ask for access. A
// signed-in user gets the consent page; anyone else is sent to sign in first.
func (h *OAuthHandler) Authorize(c *gin.Context) {
	// 1. Who is at the browser? The request is only looked at for a signed-in
	// user, so a stranger cannot make this server fetch client metadata.
	userEntity, err := h.sessionUser(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if userEntity == nil {
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusFound, h.loginURL(c))
		return
	}

	// 2. Check the request and remember it for the decision.
	var query oauthDTO.AuthorizeQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		renderErrorPage(c, http.StatusBadRequest, "The authorization request is malformed.")
		return
	}
	consent, err := h.oauth.Authorize(c.Request.Context(), oauthApp.AuthorizationParams{
		ResponseType:        query.ResponseType,
		ClientID:            query.ClientID,
		RedirectURI:         query.RedirectURI,
		CodeChallenge:       query.CodeChallenge,
		CodeChallengeMethod: query.CodeChallengeMethod,
		State:               query.State,
		Scope:               query.Scope,
		Resource:            query.Resource,
	}, userEntity.ID)
	if err != nil {
		h.refuse(c, err)
		return
	}

	// 3. Ask the user.
	renderPage(c, http.StatusOK, "consent", consentPage{
		Title:        "Authorize " + consent.Client.Name,
		Style:        template.CSS(pageStyle),
		Action:       OAuthAuthorizePath,
		RequestID:    consent.RequestID,
		ClientName:   consent.Client.Name,
		ClientOrigin: clientOrigin(consent.Client),
		RedirectHost: hostOf(consent.RedirectURI),
		Account:      userEntity.WalletAddress,
	})
}

// Decide receives the consent page's answer and sends the browser back to the
// client, with an authorization code or with the refusal.
func (h *OAuthHandler) Decide(c *gin.Context) {
	userEntity, err := h.sessionUser(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if userEntity == nil {
		renderErrorPage(c, http.StatusUnauthorized, "You are no longer signed in. Sign in and start again from the application.")
		return
	}

	var form oauthDTO.DecisionForm
	if err := c.ShouldBind(&form); err != nil ||
		(form.Decision != oauthDTO.DecisionApprove && form.Decision != oauthDTO.DecisionDeny) {
		renderErrorPage(c, http.StatusBadRequest, "The answer to the authorization request is malformed.")
		return
	}

	target, err := h.oauth.Decide(c.Request.Context(), form.RequestID, userEntity.ID, form.Decision == oauthDTO.DecisionApprove)
	if err != nil {
		h.refuse(c, err)
		return
	}

	// 303: the browser must fetch the client's redirect URI with GET, not
	// repeat this POST there.
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusSeeOther, target)
}

// Token is where a client trades an authorization code or a refresh token for
// tokens. It answers in the shapes of RFC 6749, which OAuth clients parse.
func (h *OAuthHandler) Token(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	// Only public clients exist here. One that tries to authenticate expects a
	// kind of client this server does not have.
	if c.GetHeader(constants.AuthorizationHeader) != "" || c.PostForm("client_secret") != "" || c.PostForm("client_assertion") != "" {
		tokenError(c, http.StatusUnauthorized, oauth.CodeInvalidClient, "client authentication is not supported: clients are public")
		return
	}

	var form oauthDTO.TokenForm
	if err := c.ShouldBind(&form); err != nil {
		tokenError(c, http.StatusBadRequest, oauth.CodeInvalidRequest, "the request body must be form-encoded")
		return
	}

	tokens, err := h.oauth.Token(c.Request.Context(), oauthApp.TokenParams{
		GrantType:    form.GrantType,
		ClientID:     form.ClientID,
		Code:         form.Code,
		CodeVerifier: form.CodeVerifier,
		RedirectURI:  form.RedirectURI,
		Resource:     form.Resource,
		RefreshToken: form.RefreshToken,
	})
	if err != nil {
		refuseToken(c, err)
		return
	}

	response.OK(c, oauthDTO.TokenResponse{
		AccessToken:  tokens.AccessToken,
		TokenType:    oauthDTO.TokenTypeBearer,
		ExpiresIn:    int(tokens.ExpiresIn.Seconds()),
		RefreshToken: tokens.RefreshToken,
		Scope:        tokens.Scope,
	})
}

// sessionUser returns the user signed in at the browser, or nil when nobody
// is. Only the session cookie counts: these are pages a browser navigates to.
// A failure to tell (the session store is down) is an error, never "nobody".
func (h *OAuthHandler) sessionUser(c *gin.Context) (*user.User, error) {
	accessToken, err := c.Cookie(constants.CookieAccessToken)
	if err != nil || accessToken == "" {
		return nil, nil
	}

	userEntity, err := h.sessions.Authenticate(c.Request.Context(), accessToken)
	if err != nil {
		if sessionApp.IsCredentialError(err) {
			return nil, nil
		}
		return nil, err
	}
	return userEntity, nil
}

// loginURL returns the sign-in page's URL, telling it to come back to this
// very authorization request afterwards.
func (h *OAuthHandler) loginURL(c *gin.Context) string {
	login, err := url.Parse(h.cfg.LoginURL)
	if err != nil {
		return h.cfg.LoginURL
	}
	query := login.Query()
	query.Set(LoginReturnParameter, h.cfg.Issuer+c.Request.URL.RequestURI())
	login.RawQuery = query.Encode()
	return login.String()
}

// refuse answers a failed step of the authorization endpoint.
func (h *OAuthHandler) refuse(c *gin.Context, err error) {
	// The client can be told: its redirect URI is known to be its own.
	if redirect, ok := errors.AsType[*oauthApp.RedirectError](err); ok {
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusFound, redirect.URL)
		return
	}
	// It cannot: the browser stays here and the person is told instead.
	if refusal, ok := errors.AsType[*oauth.Error](err); ok {
		renderErrorPage(c, http.StatusBadRequest, "This authorization request cannot be completed: "+refusal.Description+".")
		return
	}
	if errors.Is(err, oauth.ErrClientUnavailable) {
		renderErrorPage(c, http.StatusServiceUnavailable, "The application's details could not be loaded right now. Try again in a moment.")
		return
	}
	_ = c.Error(err)
}

// refuseToken answers a failed token request.
func refuseToken(c *gin.Context, err error) {
	if refusal, ok := errors.AsType[*oauth.Error](err); ok {
		status := http.StatusBadRequest
		if refusal.Code == oauth.CodeInvalidClient {
			status = http.StatusUnauthorized
		}
		tokenError(c, status, refusal.Code, refusal.Description)
		return
	}
	if errors.Is(err, oauth.ErrClientUnavailable) {
		tokenError(c, http.StatusServiceUnavailable, "temporarily_unavailable", "the client metadata could not be loaded right now")
		return
	}
	_ = c.Error(err)
}

// tokenError writes a token endpoint error.
func tokenError(c *gin.Context, status int, code, description string) {
	response.JSON(c, status, oauthDTO.ErrorResponse{Error: code, ErrorDescription: description})
}

// clientOrigin says where a client's identity comes from: the site that
// publishes its metadata document, or this service's own configuration.
func clientOrigin(client *oauth.Client) string {
	if client.Registered {
		return "this service's configuration (" + client.ID + ")"
	}
	return hostOf(client.ID)
}

// hostOf returns the host of a URL, for showing the user where something leads.
func hostOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	return parsed.Host
}
