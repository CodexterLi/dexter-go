# Application Layer

This layer is DDD's **application service layer**: the business entry points are gathered here. It coordinates domain objects, repository interfaces and infrastructure interfaces to complete one whole business action, and it manages transaction boundaries; the SQL and Redis implementations are in `infrastructure`, and pure domain rules are in `domain`.

## Current sub-packages

| Sub-package | Form | Responsibility |
| --- | --- | --- |
| `session/` | Service | The session core: opening sessions, signing tokens, verifying tokens, refreshing, signing out, revoking. Every sign-in method ends here |
| `wallet/` | UseCase | Wallet sign-in (Sign-In with Ethereum); registers the user automatically on first sign-in |
| `passkey/` | UseCase | Passkey (WebAuthn) registration and sign-in |
| `oauth/` | UseCase | The OAuth 2.1 authorization server for `/mcp`: authorization, consent, token exchange |
| `apikey/` | Service | Creating, verifying and revoking API keys |
| `user/` | Service | Reading users + Redis cache; recording sign-ins (updates the last sign-in time and clears the cache) |

## The session core and sign-in methods

```text
wallet ──┐
passkey ─┼──▶ session.Service ──▶ domain/auth.SessionStore (Redis)
oauth ───┘         │
                   └──▶ pkg/auth/jwt (sign / verify)
```

- A sign-in method only proves "who this is", then calls `session.Service.Start`; it doesn't sign tokens or touch the `SessionStore`. So however the user signs in, the tokens and the session are the same, and signing out and revoking have a single implementation.
- A new sign-in method (email and password, third-party sign-in): create a new package that depends on `user.Repository` and on a narrow interface defined in that package

  ```go
  // SessionStarter opens the session a sign-in ends in.
  type SessionStarter interface {
      Start(ctx context.Context, userEntity *user.User) (*session.TokenPair, error)
  }
  ```

  then, in `bootstrap/assemble.go`, pass it the `session.Service` for browser sessions. `Start` rejects deactivated accounts; a sign-in method doesn't need to (and can't) get around that.
- One token purpose maps to one `session.Kind` (token type + an optional `aud`) and one `session.Service` instance, all sharing the same `SessionStore`: browser sessions are `session.Browser()`, MCP authorizations are `oauth.SessionKind`. Tokens of different `Kind`s are not interchangeable, and `RevokeAll` ends all of a user's sessions and authorizations at once. For a new token purpose, add a new `Kind`; don't add a switch to an existing one.

## The two forms

- **Service**: business in a single domain, or a cross-cutting capability, with no transaction orchestration. Exposed as a `Service` interface + `NewService`, in `service.go`.
- **UseCase**: cross-domain orchestration, transactional guarantees, aggregating several data sources. Exposed as a `UseCase` struct (`{Business}UseCase` when a package has several), in `usecase.go`; transactions use `TxManager.WithTx`; dependencies on other application packages are described with **narrow interfaces defined in its own package**.

The test is "is there cross-domain collaboration or a transaction boundary", not "how many repositories does it use". CRUD that only forwards to a repository doesn't need an extra wrapper just to fit the layering.

## Dependency direction

```text
transport ──▶ application ──▶ domain (interfaces)
                                  ▲
                          infrastructure (implementations)
```

- application depends only on the interfaces `domain` defines and doesn't import `infrastructure`; the concrete implementations are passed in by `bootstrap/assemble.go` at startup.
- application doesn't depend on HTTP DTOs, read the Gin context or touch cookies.
- After a successful sign-in, a sign-in method calls `user.Service.RecordLogin` through the narrow `LoginRecorder` interface defined in its own package, not the repository's `UpdateLastLogin` directly: `user.Service` also clears the user it has cached, so the query endpoints don't return a stale last sign-in time.

## Tests

- Each package's tests replace the domain ports with in-memory implementations: the ones several packages share (user repository, session store, challenge store, sign-in recorder) are in `internal/testkit/`; one that only a single package uses stays in that package's tests.
- Time-dependent behavior such as expiry and grace periods uses the virtual clock of `testing/synctest`.
- `wallet` uses a `SessionStarter` stub that records its calls; `passkey` and `oauth` are wired to a real `session.Service`, because what they verify is that "what you get is an ordinary session" and that "authorizations are revoked along with the session".
