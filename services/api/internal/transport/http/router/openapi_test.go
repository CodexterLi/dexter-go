package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	pkgjwt "dexter/pkg/auth/jwt"
	baseconfig "dexter/pkg/core/config"
	"dexter/pkg/http/response"
	sessionApp "dexter/services/api/internal/application/session"
	"dexter/services/api/internal/config"
	apikeyDTO "dexter/services/api/internal/transport/http/dto/apikey"
	authDTO "dexter/services/api/internal/transport/http/dto/auth"
	commonDTO "dexter/services/api/internal/transport/http/dto/common"
	oauthDTO "dexter/services/api/internal/transport/http/dto/oauth"
	passkeyDTO "dexter/services/api/internal/transport/http/dto/passkey"
	userDTO "dexter/services/api/internal/transport/http/dto/user"
	"dexter/services/api/internal/transport/http/handler"
	ws "dexter/services/api/internal/transport/websocket"

	"github.com/gin-gonic/gin"
	"go.yaml.in/yaml/v3"
)

// openAPIPath is docs/api/openapi.yaml (at the repository root) relative to this package.
const openAPIPath = "../../../../../../docs/api/openapi.yaml"

// The tests below keep docs/api/openapi.yaml in sync with the code: every
// registered route is documented (and nothing else), every request and
// response DTO matches its schema field by field, path parameters are
// declared, and every $ref resolves. They do not check descriptions, examples
// or status codes; those are covered by review.

type openAPIDoc map[string]any

func loadOpenAPI(t *testing.T) openAPIDoc {
	t.Helper()
	return readSpec(t, openAPIPath)
}

// readSpec parses a YAML OpenAPI document.
func readSpec(t *testing.T, path string) openAPIDoc {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	// Decode into a plain map: yaml.v3 reuses the target's map type for
	// nested mappings, and the helpers below expect map[string]any.
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return doc
}

func (d openAPIDoc) node(path ...string) map[string]any {
	var cur any = map[string]any(d)
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	m, _ := cur.(map[string]any)
	return m
}

// resolve follows a $ref (or a single-element allOf wrapping one).
func (d openAPIDoc) resolve(schema map[string]any) map[string]any {
	for i := 0; schema != nil && i < 8; i++ {
		if ref, ok := schema["$ref"].(string); ok {
			schema = d.node(strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
			continue
		}
		if all, ok := schema["allOf"].([]any); ok && len(all) == 1 {
			schema, _ = all[0].(map[string]any)
			continue
		}
		return schema
	}
	return schema
}

var httpMethods = []string{"get", "post", "put", "patch", "delete"}

func TestOpenAPI_DocumentsEveryRoute(t *testing.T) {
	doc := loadOpenAPI(t)

	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	r := Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}, MCP: &MCPEndpoint{
		Auth: func(*gin.Context) {}, Handler: http.NotFoundHandler(), OAuth: &handler.OAuthHandler{},
	}})

	param := regexp.MustCompile(`:([A-Za-z_]+)`)
	registered := map[string]bool{
		// Served by http.ServeMux in bootstrap/server.go, outside Gin.
		"GET /ws": true,
	}
	for _, route := range r.Routes() {
		registered[route.Method+" "+param.ReplaceAllString(route.Path, "{$1}")] = true
	}

	documented := map[string]bool{}
	for path, item := range doc.node("paths") {
		ops, _ := item.(map[string]any)
		for _, m := range httpMethods {
			if _, ok := ops[m]; ok {
				documented[strings.ToUpper(m)+" "+path] = true
			}
		}
	}

	for _, missing := range diff(registered, documented) {
		t.Errorf("route %s is not documented in docs/api/openapi.yaml", missing)
	}
	for _, extra := range diff(documented, registered) {
		t.Errorf("docs/api/openapi.yaml documents %s, which is not registered", extra)
	}
}

func TestOpenAPI_SchemasMatchDTOs(t *testing.T) {
	doc := loadOpenAPI(t)

	// Responses: a field is required unless it is tagged omitempty / omitzero.
	responses := map[string]reflect.Type{
		"ErrorResponse":       reflect.TypeFor[response.ErrorResponse](),
		"RootResponse":        reflect.TypeFor[rootResponse](),
		"WebSocketMessage":    reflect.TypeFor[ws.Message](),
		"WalletNonceResponse": reflect.TypeFor[authDTO.WalletNonceResponse](),
		"LoginResponse":       reflect.TypeFor[authDTO.LoginResponse](),
		"UserResponse":        reflect.TypeFor[userDTO.Response](),
		"PageResponse":        reflect.TypeFor[commonDTO.PageResponse[any]](),
		"JWKSResponse":        reflect.TypeFor[pkgjwt.JWKS](),

		"CreateApiKeyResponse": reflect.TypeFor[apikeyDTO.CreateApiKeyResponse](),
		"ApiKeyResponse":       reflect.TypeFor[apikeyDTO.ApiKeyResponse](),

		"PasskeyResponse": reflect.TypeFor[passkeyDTO.Response](),

		"ProtectedResourceMetadata":   reflect.TypeFor[oauthDTO.ProtectedResourceMetadata](),
		"AuthorizationServerMetadata": reflect.TypeFor[oauthDTO.AuthorizationServerMetadata](),
		"OAuthTokenResponse":          reflect.TypeFor[oauthDTO.TokenResponse](),
		"OAuthErrorResponse":          reflect.TypeFor[oauthDTO.ErrorResponse](),
		// +scaffold:responses (make new-domain registers the response DTOs of a new domain above this line)
	}
	for name, typ := range responses {
		t.Run(name, func(t *testing.T) {
			schema := doc.node("components", "schemas", name)
			if schema == nil {
				t.Fatalf("schema %s missing", name)
			}
			for _, err := range compareStruct(doc, typ, schema, name, false) {
				t.Error(err)
			}
		})
	}

	// Request bodies: "required" mirrors the binding tags instead.
	requests := map[string]reflect.Type{
		"WalletNonceRequest": reflect.TypeFor[authDTO.WalletNonceRequest](),
		"WalletLoginRequest": reflect.TypeFor[authDTO.WalletLoginRequest](),

		"CreateApiKeyRequest": reflect.TypeFor[apikeyDTO.CreateApiKeyRequest](),

		"PasskeyRegisterRequest": reflect.TypeFor[passkeyDTO.RegisterRequest](),
		"PasskeySignInRequest":   reflect.TypeFor[passkeyDTO.SignInRequest](),
		// +scaffold:requests (make new-domain registers the request DTOs of a new domain above this line)
	}
	for name, typ := range requests {
		t.Run(name, func(t *testing.T) {
			schema := doc.node("components", "schemas", name)
			if schema == nil {
				t.Fatalf("schema %s missing", name)
			}
			for _, err := range compareStruct(doc, typ, schema, name, true) {
				t.Error(err)
			}
		})
	}
}

// noSessions is a session service whose Logout finds no session to end.
type noSessions struct{ sessionApp.Service }

func (noSessions) Logout(context.Context, string, string) error { return nil }

// Handlers whose response types are unexported are checked on their JSON output.
func TestOpenAPI_UnexportedResponsesMatch(t *testing.T) {
	doc := loadOpenAPI(t)
	gin.SetMode(gin.TestMode)

	tests := []struct {
		schema string
		handle gin.HandlerFunc
	}{
		{"HealthResponse", handler.NewHealthHandler(nil).Check},
		{"WebSocketStatsResponse", ws.NewHandler(ws.NewHub()).GetStats},
		{"MessageResponse", handler.NewAuthHandler(nil, noSessions{}, handler.NewAuthCookies(&baseconfig.CookieConfig{})).Logout},
	}
	for _, tt := range tests {
		t.Run(tt.schema, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			tt.handle(c)

			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			got := map[string]bool{}
			for k := range body {
				got[k] = true
			}
			want := propertyNames(doc.node("components", "schemas", tt.schema))
			for _, k := range diff(got, want) {
				t.Errorf("%s: response field %q is not in the schema", tt.schema, k)
			}
			for _, k := range diff(want, got) {
				t.Errorf("%s: schema property %q is not in the response", tt.schema, k)
			}
		})
	}
}

// TestOpenAPI_PathParametersDeclared checks that every {name} in a path is
// declared as a required path parameter on each of its operations, and that no
// operation declares a path parameter the path does not have.
func TestOpenAPI_PathParametersDeclared(t *testing.T) {
	doc := loadOpenAPI(t)
	placeholder := regexp.MustCompile(`\{([^}]+)\}`)

	for path, item := range doc.node("paths") {
		inPath := map[string]bool{}
		for _, m := range placeholder.FindAllStringSubmatch(path, -1) {
			inPath[m[1]] = true
		}

		ops, _ := item.(map[string]any)
		for _, method := range httpMethods {
			op, ok := ops[method].(map[string]any)
			if !ok {
				continue
			}
			declared := map[string]bool{}
			params, _ := op["parameters"].([]any)
			for _, p := range params {
				m, _ := p.(map[string]any)
				m = doc.resolve(m)
				if m["in"] != "path" {
					continue
				}
				name := fmt.Sprint(m["name"])
				declared[name] = true
				if m["required"] != true {
					t.Errorf("%s %s: path parameter %q must be required", strings.ToUpper(method), path, name)
				}
			}
			for _, name := range diff(inPath, declared) {
				t.Errorf("%s %s: path parameter %q is not declared", strings.ToUpper(method), path, name)
			}
			for _, name := range diff(declared, inPath) {
				t.Errorf("%s %s: declares path parameter %q, which is not in the path", strings.ToUpper(method), path, name)
			}
		}
	}
}

func TestOpenAPI_RefsResolve(t *testing.T) {
	doc := loadOpenAPI(t)
	var walk func(v any, at string)
	walk = func(v any, at string) {
		switch n := v.(type) {
		case map[string]any:
			if ref, ok := n["$ref"].(string); ok {
				if !strings.HasPrefix(ref, "#/") || doc.node(strings.Split(strings.TrimPrefix(ref, "#/"), "/")...) == nil {
					t.Errorf("%s: unresolved $ref %s", at, ref)
				}
			}
			for k, child := range n {
				walk(child, at+"/"+k)
			}
		case []any:
			for i, child := range n {
				walk(child, fmt.Sprintf("%s[%d]", at, i))
			}
		}
	}
	walk(map[string]any(doc), "#")
}

// ==================== Helpers ====================

var timeType = reflect.TypeFor[time.Time]()

// isLeaf reports struct types that encode as JSON scalars.
func isLeaf(t reflect.Type) bool {
	return t == timeType
}

// compareStruct checks the JSON fields of typ against schema, recursing into
// nested structs, pointers and slices. For responses a field is required
// unless it is tagged omitempty or omitzero, and a pointer must be tagged so;
// for requests a field is required only when its binding tag says so.
func compareStruct(doc openAPIDoc, typ reflect.Type, schema map[string]any, at string, request bool) []error {
	schema = doc.resolve(schema)
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		return []error{fmt.Errorf("%s: schema has no properties", at)}
	}

	var errs []error
	fields := map[string]reflect.StructField{}
	wantRequired := map[string]bool{}
	for f := range typ.Fields() {
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "-" || name == "" {
			continue
		}
		fields[name] = f
		if request {
			if strings.Contains(f.Tag.Get("binding"), "required") {
				wantRequired[name] = true
			}
			continue
		}
		if strings.Contains(opts, "omitempty") || strings.Contains(opts, "omitzero") {
			continue
		}
		wantRequired[name] = true
		// A field without a value is left out of a response, never sent as
		// null (docs/api/contract.yaml); an untagged nil pointer would be null.
		if f.Type.Kind() == reflect.Pointer {
			errs = append(errs, fmt.Errorf("%s: %q is a pointer without omitempty, so nil would be sent as null", at, name))
		}
	}

	goNames := map[string]bool{}
	for name := range fields {
		goNames[name] = true
	}
	for _, name := range diff(goNames, propertyNames(schema)) {
		errs = append(errs, fmt.Errorf("%s: Go field %q is not documented", at, name))
	}
	for _, name := range diff(propertyNames(schema), goNames) {
		errs = append(errs, fmt.Errorf("%s: documented property %q does not exist in Go", at, name))
	}

	gotRequired := map[string]bool{}
	if req, ok := schema["required"].([]any); ok {
		for _, r := range req {
			gotRequired[fmt.Sprint(r)] = true
		}
	}
	for _, name := range diff(wantRequired, gotRequired) {
		errs = append(errs, fmt.Errorf("%s: %q should be listed as required", at, name))
	}
	for _, name := range diff(gotRequired, wantRequired) {
		errs = append(errs, fmt.Errorf("%s: %q is listed as required but is optional in Go", at, name))
	}

	for name, f := range fields {
		prop, _ := props[name].(map[string]any)
		if prop == nil {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Slice {
			ft = ft.Elem()
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			items, _ := doc.resolve(prop)["items"].(map[string]any)
			prop = items
		}
		if ft.Kind() == reflect.Struct && !isLeaf(ft) && prop != nil {
			errs = append(errs, compareStruct(doc, ft, prop, at+"."+name, request)...)
		}
	}
	return errs
}

func propertyNames(schema map[string]any) map[string]bool {
	names := map[string]bool{}
	props, _ := schema["properties"].(map[string]any)
	for name := range props {
		names[name] = true
	}
	return names
}

// diff returns the sorted keys of a that are not in b.
func diff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
