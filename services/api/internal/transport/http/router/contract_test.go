package router

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	pkgjwt "dexter/pkg/auth/jwt"
	"dexter/pkg/auth/wallet"
	baseconfig "dexter/pkg/core/config"
	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/httputil"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/constants"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/oauth"
	commonDTO "dexter/services/api/internal/transport/http/dto/common"
	"dexter/services/api/internal/transport/http/handler"
	mcptransport "dexter/services/api/internal/transport/mcp"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/propagation"
)

// contractPath is docs/api/contract.yaml (at the repository root) relative to this package.
const contractPath = "../../../../../../docs/api/contract.yaml"

// The tests below check this backend against docs/api/contract.yaml: the part
// of the API the frontends rely on and that must not change by accident.
// scaffold-only:begin
// The file is identical in every dexter backend scaffold (`make contract-check`
// compares the copies), so a backend that passes these tests agrees with the others.
// scaffold-only:end

func loadContract(t *testing.T) openAPIDoc {
	t.Helper()
	return readSpec(t, contractPath)
}

func TestContract_PathsAreDocumented(t *testing.T) {
	spec, contract := loadOpenAPI(t), loadContract(t)

	for path, item := range contract.node("paths") {
		ops, _ := item.(map[string]any)
		for _, method := range httpMethods {
			if _, ok := ops[method]; !ok {
				continue
			}
			if spec.node("paths", path, method) == nil {
				t.Errorf("contract operation %s %s is missing from docs/api/openapi.yaml", strings.ToUpper(method), path)
			}
		}
	}
}

// TestContract_SchemasMatch compares the structure of every contract schema
// with the schema of the same name in docs/api/openapi.yaml. Descriptions and
// examples may differ; types, properties, required lists and enums may not.
func TestContract_SchemasMatch(t *testing.T) {
	spec, contract := loadOpenAPI(t), loadContract(t)

	for name, raw := range contract.node("components", "schemas") {
		t.Run(name, func(t *testing.T) {
			ours := spec.node("components", "schemas", name)
			if ours == nil {
				t.Fatalf("schema %s is missing from docs/api/openapi.yaml", name)
			}
			want, got := schemaShape(raw), schemaShape(ours)
			if !reflect.DeepEqual(want, got) {
				t.Errorf("schema %s differs from the shared contract\ncontract: %s\nopenapi:  %s", name, dump(want), dump(got))
			}
		})
	}
}

// genericErrors are this backend's errors behind the contract's generic reasons.
func genericErrors() []*apperrors.Error {
	return []*apperrors.Error{
		apperrors.ErrBadRequest,
		apperrors.ErrUnauthorized,
		apperrors.ErrForbidden,
		apperrors.ErrNotFound,
		apperrors.ErrConflict,
		apperrors.ErrTooManyRequests,
		apperrors.ErrInternalServer,
	}
}

// TestContract_Errors checks the error model the contract fixes: the type
// and domain of the ErrorInfo detail, and for each generic reason the canonical
// status and HTTP status it is answered with.
func TestContract_Errors(t *testing.T) {
	contract := loadContract(t)
	shared := contract.node("x-contract", "errors")

	if shared["domain"] != apperrors.Domain {
		t.Errorf("error domain = %q, contract says %v", apperrors.Domain, shared["domain"])
	}
	if shared["error-info-type"] != response.ErrorInfoType {
		t.Errorf("ErrorInfo type = %q, contract says %v", response.ErrorInfoType, shared["error-info-type"])
	}

	ours := map[string]*apperrors.Error{}
	for _, err := range genericErrors() {
		ours[err.Reason] = err
	}
	reasons := contract.node("x-contract", "errors", "reasons")
	for reason, raw := range reasons {
		want, _ := raw.(map[string]any)
		got, ok := ours[reason]
		if !ok {
			t.Errorf("contract reason %s has no error in this test; add its sentinel from pkg/core/errors to genericErrors", reason)
			continue
		}
		if string(got.Status) != want["status"] {
			t.Errorf("%s: status = %s, contract says %v", reason, got.Status, want["status"])
		}
		if fmt.Sprint(got.HTTPStatus()) != fmt.Sprint(want["http"]) {
			t.Errorf("%s: HTTP status = %d, contract says %v", reason, got.HTTPStatus(), want["http"])
		}
	}
	for reason := range ours {
		if _, ok := reasons[reason]; !ok {
			t.Errorf("reason %s is checked here but is not in the contract", reason)
		}
	}
}

func TestContract_Constants(t *testing.T) {
	contract := loadContract(t)
	shared := contract.node("x-contract")
	cookies := contract.node("x-contract", "cookies")

	checks := []struct {
		name string
		want any
		got  string
	}{
		{"request-id-header", shared["request-id-header"], httputil.HeaderRequestID},
		// The header the trace propagator reads and writes (telemetry.Setup installs this one).
		{"trace-header", shared["trace-header"], propagation.TraceContext{}.Fields()[0]},
		{"cookies.access-token", cookies["access-token"], constants.CookieAccessToken},
		{"cookies.refresh-token", cookies["refresh-token"], constants.CookieRefreshToken},
	}
	for _, c := range checks {
		if c.want != c.got {
			t.Errorf("%s = %q, contract says %v", c.name, c.got, c.want)
		}
	}

	// Business routes live under the shared prefix; only system endpoints do not.
	prefix, _ := shared["api-prefix"].(string)
	if prefix == "" {
		t.Fatal("contract has no x-contract.api-prefix")
	}
	system := map[string]bool{
		"/": true, "/health": true, "/ws/stats": true, pkgjwt.JWKSPath: true, mcptransport.Path: true,
		// The OAuth endpoints of the MCP endpoint: their paths are fixed by the RFCs they implement.
		handler.OAuthAuthorizePath: true, handler.OAuthTokenPath: true, handler.OAuthServerMetadataPath: true,
		handler.OAuthResourceMetadataPath: true, handler.OAuthResourceMetadataPath + mcptransport.Path: true,
	}

	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	r := Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}, MCP: &MCPEndpoint{
		Auth: func(*gin.Context) {}, Handler: http.NotFoundHandler(), OAuth: &handler.OAuthHandler{},
	}})
	for _, route := range r.Routes() {
		if !system[route.Path] && !strings.HasPrefix(route.Path, prefix+"/") {
			t.Errorf("route %s %s is outside %s", route.Method, route.Path, prefix)
		}
	}
}

// TestContract_JWT checks how tokens are signed and what they carry, and that
// this backend verifies the tokens each implementation issued for the contract:
// a token signed by the Python backend must be as good here as one signed in Go.
func TestContract_JWT(t *testing.T) {
	contract := loadContract(t)
	shared := contract.node("x-contract", "jwt")
	claims := contract.node("x-contract", "jwt", "claims")
	types := contract.node("x-contract", "jwt", "token-types")

	checks := []struct {
		name string
		want any
		got  string
	}{
		{"algorithm", shared["algorithm"], pkgjwt.Algorithm},
		{"jwks-path", shared["jwks-path"], pkgjwt.JWKSPath},
		{"claims.issuer", claims["issuer"], pkgjwt.ClaimIssuer},
		{"claims.subject", claims["subject"], pkgjwt.ClaimSubject},
		{"claims.expires-at", claims["expires-at"], pkgjwt.ClaimExpiresAt},
		{"claims.issued-at", claims["issued-at"], pkgjwt.ClaimIssuedAt},
		{"claims.token-type", claims["token-type"], pkgjwt.ClaimTokenType},
		{"claims.session-id", claims["session-id"], pkgjwt.ClaimSessionID},
		{"refresh-token-id", shared["refresh-token-id"], pkgjwt.ClaimTokenID},
		{"token-types.access", types["access"], authDomain.TokenTypeAccess.String()},
		{"token-types.refresh", types["refresh"], authDomain.TokenTypeRefresh.String()},
	}
	for _, c := range checks {
		if c.want != c.got {
			t.Errorf("%s = %q, contract says %v", c.name, c.got, c.want)
		}
	}

	// The key ID is derived from the key, so every implementation must derive the same one.
	vectors := contract.node("x-contract", "jwt", "test-vectors")
	jwk := contract.node("x-contract", "jwt", "test-vectors", "jwk")
	raw, err := base64.RawURLEncoding.DecodeString(fmt.Sprint(jwk["x"]))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		t.Fatalf("test vector jwk.x is not an Ed25519 public key: %v", err)
	}
	key := ed25519.PublicKey(raw)
	if got := pkgjwt.KeyID(key); got != jwk["kid"] {
		t.Errorf("key ID = %q, contract says %v", got, jwk["kid"])
	}

	issuer := fmt.Sprint(vectors["issuer"])
	verifier, err := pkgjwt.NewVerifier(issuer, key)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	// Verifiers that must reject every vector, so the checks below cannot pass by accident.
	otherIssuer, err := pkgjwt.NewVerifier(issuer+"-other", key)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	strangerKey, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	otherKey, err := pkgjwt.NewVerifier(issuer, strangerKey)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	tokens, _ := vectors["tokens"].([]any)
	if len(tokens) == 0 {
		t.Fatal("contract has no JWT test vectors")
	}
	for _, item := range tokens {
		vector, _ := item.(map[string]any)
		t.Run(fmt.Sprintf("%v/%v", vector["signed-by"], vector["token-type"]), func(t *testing.T) {
			token := fmt.Sprint(vector["token"])

			var got pkgjwt.Claims
			if err := verifier.Verify(token, &got); err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if got.Issuer != issuer {
				t.Errorf("issuer = %q, contract says %q", got.Issuer, issuer)
			}
			if got.Subject != vectors["subject"] {
				t.Errorf("subject = %q, contract says %v", got.Subject, vectors["subject"])
			}
			if got.TokenType != vector["token-type"] {
				t.Errorf("token type = %q, contract says %v", got.TokenType, vector["token-type"])
			}
			if got.IssuedAt == nil || fmt.Sprint(got.IssuedAt.Unix()) != fmt.Sprint(vectors["issued-at"]) {
				t.Errorf("issued at = %v, contract says %v", got.IssuedAt, vectors["issued-at"])
			}
			if got.ExpiresAt == nil || fmt.Sprint(got.ExpiresAt.Unix()) != fmt.Sprint(vectors["expires-at"]) {
				t.Errorf("expires at = %v, contract says %v", got.ExpiresAt, vectors["expires-at"])
			}
			if got.SessionID != vectors["session-id"] {
				t.Errorf("session ID = %q, contract says %v", got.SessionID, vectors["session-id"])
			}
			// Only refresh tokens carry an ID: it is what makes them single use.
			wantID := ""
			if vector["token-type"] == authDomain.TokenTypeRefresh.String() {
				wantID = fmt.Sprint(vectors["refresh-token-id"])
			}
			if got.ID != wantID {
				t.Errorf("token ID = %q, want %q", got.ID, wantID)
			}

			if err := otherIssuer.Verify(token, &pkgjwt.Claims{}); err == nil {
				t.Error("a verifier expecting another issuer accepted the token")
			}
			if err := otherKey.Verify(token, &pkgjwt.Claims{}); err == nil {
				t.Error("a verifier trusting another key accepted the token")
			}
		})
	}
}

// TestContract_WalletLogin checks the sign-in message format the contract
// fixes: built from the contract's fields, this backend's message must be
// the contract's message byte for byte, and its signature check must accept the
// contract's signature for it and nothing else.
func TestContract_WalletLogin(t *testing.T) {
	contract := loadContract(t)
	shared := contract.node("x-contract", "wallet-login")
	vector := contract.node("x-contract", "wallet-login", "test-vector")
	if shared["message-format"] != "eip-4361" || shared["signature"] != "eip-191" {
		t.Fatalf("contract wallet-login = %v, this backend implements eip-4361 / eip-191", shared)
	}

	field := func(name string) string { return fmt.Sprint(vector[name]) }
	parse := func(name string) time.Time {
		at, err := time.Parse(time.RFC3339, field(name))
		if err != nil {
			t.Fatalf("contract %s: %v", name, err)
		}
		return at
	}
	chainID, err := strconv.ParseInt(field("chain-id"), 10, 64)
	if err != nil {
		t.Fatalf("contract chain-id: %v", err)
	}

	built := authDomain.SignInMessage{
		Domain:    field("domain"),
		Address:   field("address"),
		Statement: field("statement"),
		URI:       field("uri"),
		ChainID:   chainID,
		Nonce:     field("nonce"),
		IssuedAt:  parse("issued-at"),
		ExpiresAt: parse("expires-at"),
	}.String()
	if built != field("message") {
		t.Fatalf("sign-in message differs from the contract\nbuilt:    %q\ncontract: %q", built, field("message"))
	}
	if nonce, ok := authDomain.SignInNonce(built); !ok || nonce != field("nonce") {
		t.Errorf("nonce read back from the message = %q, %v, contract says %s", nonce, ok, field("nonce"))
	}
	if checksum, err := wallet.ChecksumAddress(strings.ToLower(field("address"))); err != nil || checksum != field("address") {
		t.Errorf("checksum address = %q, %v, contract says %s", checksum, err, field("address"))
	}

	if err := wallet.VerifySignature(field("address"), built, field("signature")); err != nil {
		t.Errorf("the contract's signature does not verify: %v", err)
	}
	// The same signature must not pass for anything but this message and this wallet.
	if err := wallet.VerifySignature(field("address"), built+" ", field("signature")); err == nil {
		t.Error("the signature verified for an altered message")
	}
	if err := wallet.VerifySignature("0x52908400098527886E0F7030069857D2E4169EE7", built, field("signature")); err == nil {
		t.Error("the signature verified for another wallet")
	}
}

// TestContract_ValidationError sends a body that fails validation through the
// real middleware chain and checks the answer the contract prescribes.
func TestContract_ValidationError(t *testing.T) {
	contract := loadContract(t)
	want := contract.node("x-contract", "validation-error")

	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	r := Setup(&Dependencies{Config: cfg, Handlers: &Handlers{
		Auth: handler.NewAuthHandler(nil, nil, handler.NewAuthCookies(&baseconfig.CookieConfig{})),
	}})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/wallet/nonce", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if fmt.Sprint(w.Code) != fmt.Sprint(want["status"]) {
		t.Errorf("status = %d, contract says %v", w.Code, want["status"])
	}
	var body response.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if body.Error.Reason() != want["reason"] {
		t.Errorf("reason = %q, contract says %v", body.Error.Reason(), want["reason"])
	}
	if body.Error.Code != w.Code {
		t.Errorf("body code = %d, want the HTTP status %d", body.Error.Code, w.Code)
	}
	if !strings.Contains(body.Error.Message, "wallet_address") {
		t.Errorf("message = %q, want it to name the offending field as the client sent it", body.Error.Message)
	}
}

func TestContract_Pagination(t *testing.T) {
	contract := loadContract(t)
	want := contract.node("x-contract", "pagination")

	// Query parameter names come from the form tags of the request type.
	typ := reflect.TypeFor[commonDTO.PageRequest]()
	params := map[string]string{}
	for f := range typ.Fields() {
		params[f.Name] = f.Tag.Get("form")
	}
	if params["Page"] != want["page-param"] {
		t.Errorf("page query parameter = %q, contract says %v", params["Page"], want["page-param"])
	}
	if params["PageSize"] != want["page-size-param"] {
		t.Errorf("page size query parameter = %q, contract says %v", params["PageSize"], want["page-size-param"])
	}

	var defaults commonDTO.PageRequest
	defaults.DefaultPage()
	if defaults.Page != 1 {
		t.Errorf("default page = %d, want 1", defaults.Page)
	}
	if fmt.Sprint(defaults.PageSize) != fmt.Sprint(want["default-page-size"]) {
		t.Errorf("default page size = %d, contract says %v", defaults.PageSize, want["default-page-size"])
	}

	// The envelope's shape is compared by TestContract_SchemasMatch and
	// TestOpenAPI_SchemasMatchDTOs; here only "a page without data is [], not
	// null", including when the handler passes a nil slice.
	var none []string
	out, err := json.Marshal(commonDTO.NewPageResponse(none, 0, 1, defaults.PageSize))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"list":[]`) {
		t.Errorf("page without data = %s, want \"list\":[]", out)
	}
}

// TestContract_MCPOAuth checks the names of the MCP authorization that clients
// and frontends depend on, and that PKCE is computed as everywhere else.
func TestContract_MCPOAuth(t *testing.T) {
	shared := loadContract(t).node("x-contract", "mcp-oauth")
	for name, ours := range map[string]string{
		"scope":                  oauth.ScopeMCP,
		"resource-path":          mcptransport.Path,
		"access-token-type":      authDomain.TokenTypeMCPAccess.String(),
		"refresh-token-type":     authDomain.TokenTypeMCPRefresh.String(),
		"code-challenge-method":  oauth.ChallengeMethodS256,
		"login-return-parameter": handler.LoginReturnParameter,
	} {
		if shared[name] != ours {
			t.Errorf("mcp-oauth %s = %q, contract says %v", name, ours, shared[name])
		}
	}

	vector := loadContract(t).node("x-contract", "mcp-oauth", "pkce-test-vector")
	verifier, challenge := fmt.Sprint(vector["code-verifier"]), fmt.Sprint(vector["code-challenge"])
	if !oauth.ValidChallenge(challenge) || !oauth.VerifyChallenge(verifier, challenge) {
		t.Errorf("the contract's PKCE pair is not accepted")
	}
	if oauth.VerifyChallenge(verifier+"x", challenge) {
		t.Errorf("the contract's challenge is accepted for another verifier")
	}
}

// TestContract_OptionalFeatures checks the features the contract marks optional:
// this backend documents either all operations of a feature or none, and no
// other documented path uses the feature's segment.
func TestContract_OptionalFeatures(t *testing.T) {
	spec, contract := loadOpenAPI(t), loadContract(t)

	// Path parameter names are free, so compare with them blanked out.
	param := regexp.MustCompile(`\{[^}]+\}`)
	normalize := func(operation string) string { return param.ReplaceAllString(operation, "{}") }

	documented := map[string]bool{}
	for path, item := range spec.node("paths") {
		ops, _ := item.(map[string]any)
		for _, method := range httpMethods {
			if _, ok := ops[method]; ok {
				documented[normalize(strings.ToUpper(method)+" "+path)] = true
			}
		}
	}

	for name, raw := range contract.node("x-contract", "optional-features") {
		t.Run(name, func(t *testing.T) {
			feature, _ := raw.(map[string]any)
			segment, _ := feature["segment"].(string)
			operations, _ := feature["operations"].([]any)
			if segment == "" || len(operations) == 0 {
				t.Fatalf("feature %s needs a segment and operations", name)
			}

			wanted := map[string]bool{}
			for _, op := range operations {
				wanted[normalize(fmt.Sprint(op))] = true
			}
			missing := diff(wanted, documented)
			if len(missing) != 0 && len(missing) != len(wanted) {
				t.Errorf("feature %s is only partly served; missing %v", name, missing)
			}
			for op := range documented {
				if strings.Contains(op, "/"+segment) && !wanted[op] {
					t.Errorf("%s uses the %q segment but is not one of the feature's operations", op, segment)
				}
			}
		})
	}
}

// schemaShape reduces a schema to what the contract fixes: types, formats,
// enums, required lists and the nested structure. Prose is dropped.
func schemaShape(v any) any {
	schema, ok := v.(map[string]any)
	if !ok {
		return v // e.g. additionalProperties: true
	}

	shape := map[string]any{}
	for key, child := range schema {
		switch key {
		case "type", "format", "enum", "$ref":
			shape[key] = child
		case "required":
			names := []string{}
			if list, ok := child.([]any); ok {
				for _, name := range list {
					names = append(names, fmt.Sprint(name))
				}
			}
			sort.Strings(names)
			shape[key] = names
		case "properties":
			props := map[string]any{}
			if m, ok := child.(map[string]any); ok {
				for name, prop := range m {
					props[name] = schemaShape(prop)
				}
			}
			shape[key] = props
		case "items", "additionalProperties":
			shape[key] = schemaShape(child)
		}
	}
	return shape
}

func dump(v any) string {
	out, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(out)
}
