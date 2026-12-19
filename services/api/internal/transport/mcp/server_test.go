package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	apikeyApp "dexter/services/api/internal/application/apikey"
	userApp "dexter/services/api/internal/application/user"
	"dexter/services/api/internal/domain/apikey"
	"dexter/services/api/internal/domain/user"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeUsers answers GetByID from a fixed set of users.
type fakeUsers struct {
	userApp.Service
	users map[uuid.UUID]*user.User
	err   error
}

func (f fakeUsers) GetByID(_ context.Context, id uuid.UUID) (*user.User, error) {
	if f.err != nil {
		return nil, f.err
	}
	u, ok := f.users[id]
	if !ok {
		return nil, user.ErrNotFound
	}
	return u, nil
}

// fakeAPIKeys answers List with the keys of the asked user.
type fakeAPIKeys struct {
	apikeyApp.Service
	keys map[uuid.UUID][]*apikey.ApiKey
}

func (f fakeAPIKeys) List(_ context.Context, userID uuid.UUID) ([]*apikey.ApiKey, error) {
	return f.keys[userID], nil
}

// connect serves the handler on an in-memory network and returns an MCP client
// session authenticated as userID. The stand-in for the auth middleware reads
// the user from a test header.
func connect(t *testing.T, services Services, userID uuid.UUID) *sdk.ClientSession {
	t.Helper()

	handler := NewHandler(services)
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, err := uuid.Parse(r.Header.Get("X-Test-User")); err == nil {
			r = r.WithContext(WithUserID(r.Context(), id))
		}
		handler.ServeHTTP(w, r)
	}))

	client := sdk.NewClient(&sdk.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint:             server.URL,
		HTTPClient:           &http.Client{Transport: asUser{base: server.Client().Transport, userID: userID}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// asUser marks every request as coming from one user.
type asUser struct {
	base   http.RoundTripper
	userID uuid.UUID
}

func (a asUser) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Test-User", a.userID.String())
	return a.base.RoundTrip(r)
}

func testServices(alice, bob *user.User) Services {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return Services{
		Users: fakeUsers{users: map[uuid.UUID]*user.User{alice.ID: alice, bob.ID: bob}},
		APIKeys: fakeAPIKeys{keys: map[uuid.UUID][]*apikey.ApiKey{
			alice.ID: {{
				ID: uuid.NewV7(), UserID: alice.ID, Name: "ci", Key: "dk_alice", SecretHash: "bcrypt-hash-of-the-secret",
				IsActive: true, CreatedAt: created, LastUsedAt: sql.NullTime{Time: created, Valid: true},
			}},
		}},
	}
}

func newUser(wallet string) *user.User {
	return &user.User{ID: uuid.NewV7(), WalletAddress: wallet, IsActive: true, CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

// structured decodes the structured result of a tool call.
func structured(t *testing.T, result *sdk.CallToolResult, into any) {
	t.Helper()
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode structured content %s: %v", raw, err)
	}
}

func TestServer_ListsItsTools(t *testing.T) {
	alice, bob := newUser("0xaaaa"), newUser("0xbbbb")
	session := connect(t, testServices(alice, bob), alice.ID)

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}

	got := map[string]*sdk.Tool{}
	for _, tool := range tools.Tools {
		got[tool.Name] = tool
	}
	for _, name := range []string{ToolGetCurrentUser, ToolListAPIKeys} {
		tool, ok := got[name]
		if !ok {
			t.Errorf("tool %s is not listed", name)
			continue
		}
		if tool.Description == "" {
			t.Errorf("tool %s has no description; an agent cannot tell what it is for", name)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %s is not marked read-only", name)
		}
	}
	if len(got) != 2 {
		t.Errorf("listed %d tools, want 2: an unexpected tool is an unreviewed capability", len(got))
	}
}

// TestServer_ToolsActForTheAuthenticatedUser is the property the whole adapter
// rests on: the caller is whoever authenticated the request, never an argument.
func TestServer_ToolsActForTheAuthenticatedUser(t *testing.T) {
	alice, bob := newUser("0xaaaa"), newUser("0xbbbb")
	services := testServices(alice, bob)

	for _, caller := range []*user.User{alice, bob} {
		other := bob
		if caller == bob {
			other = alice
		}
		session := connect(t, services, caller.ID)

		result, err := session.CallTool(t.Context(), &sdk.CallToolParams{
			Name: ToolGetCurrentUser, Arguments: map[string]any{},
		})
		if err != nil || result.IsError {
			t.Fatalf("CallTool(%s) = %+v, %v", ToolGetCurrentUser, result, err)
		}
		var who userOutput
		structured(t, result, &who)
		if who.ID != caller.ID.String() || who.WalletAddress != caller.WalletAddress {
			t.Errorf("%s as %s returned %+v", ToolGetCurrentUser, caller.WalletAddress, who)
		}

		// An argument naming another user changes nothing: the tool takes no
		// input, so the call is refused or the argument ignored, never obeyed.
		named, err := session.CallTool(t.Context(), &sdk.CallToolParams{
			Name: ToolGetCurrentUser, Arguments: map[string]any{"user_id": other.ID.String()},
		})
		if err == nil {
			raw, _ := json.Marshal(named)
			if strings.Contains(string(raw), other.ID.String()) || strings.Contains(string(raw), other.WalletAddress) {
				t.Errorf("%s as %s answered for the user named in an argument: %s", ToolGetCurrentUser, caller.WalletAddress, raw)
			}
		}
	}
}

func TestServer_ListAPIKeys(t *testing.T) {
	alice, bob := newUser("0xaaaa"), newUser("0xbbbb")
	services := testServices(alice, bob)

	t.Run("returns the caller's keys without secrets", func(t *testing.T) {
		result, err := connect(t, services, alice.ID).CallTool(t.Context(), &sdk.CallToolParams{Name: ToolListAPIKeys})
		if err != nil || result.IsError {
			t.Fatalf("CallTool() = %+v, %v", result, err)
		}

		var out apiKeysOutput
		structured(t, result, &out)
		if len(out.APIKeys) != 1 || out.APIKeys[0].Key != "dk_alice" || out.APIKeys[0].LastUsedAt == nil {
			t.Errorf("api keys = %+v, want alice's one key with its last use", out.APIKeys)
		}
		raw, _ := json.Marshal(result)
		if strings.Contains(string(raw), "bcrypt-hash-of-the-secret") {
			t.Error("the tool result leaks the secret hash")
		}
		// A field without a value is absent, as in the HTTP API.
		if strings.Contains(string(raw), `"expires_at"`) {
			t.Errorf("result carries expires_at for a key that never expires: %s", raw)
		}
	})

	t.Run("a user without keys gets an empty list", func(t *testing.T) {
		result, err := connect(t, services, bob.ID).CallTool(t.Context(), &sdk.CallToolParams{Name: ToolListAPIKeys})
		if err != nil || result.IsError {
			t.Fatalf("CallTool() = %+v, %v", result, err)
		}
		raw, _ := json.Marshal(result.StructuredContent)
		if string(raw) != `{"api_keys":[]}` {
			t.Errorf("structured content = %s, want an empty array, not null", raw)
		}
	})
}

// A failing service is reported as a tool error without the cause.
func TestServer_ToolFailureDoesNotLeakInternals(t *testing.T) {
	alice := newUser("0xaaaa")
	services := Services{Users: fakeUsers{err: errors.New("pgx: connection refused (10.0.0.5:5432)")}}

	result, err := connect(t, services, alice.ID).CallTool(t.Context(), &sdk.CallToolParams{Name: ToolGetCurrentUser})
	if err != nil {
		t.Fatalf("CallTool() error = %v, want a tool error in the result", err)
	}
	raw, _ := json.Marshal(result)
	if !result.IsError {
		t.Fatalf("result = %s, want isError", raw)
	}
	if strings.Contains(string(raw), "pgx") || strings.Contains(string(raw), "10.0.0.5") {
		t.Errorf("the tool error leaks the cause: %s", raw)
	}
}

// Without an authenticated user there is no server to talk to.
func TestHandler_RefusesRequestsWithoutAUser(t *testing.T) {
	handler := NewHandler(Services{})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, req)

	if w.Code < 400 {
		t.Fatalf("status = %d with body %s, want the request refused", w.Code, w.Body)
	}
}
