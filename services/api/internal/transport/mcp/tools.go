package mcp

import (
	"context"
	"errors"
	"time"
	"uuid"

	"dexter/pkg/core/logger"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"
)

// Tool names. They are part of the interface agents program against: renaming
// one breaks every agent that calls it.
const (
	ToolGetCurrentUser = "get_current_user"
	ToolListAPIKeys    = "list_api_keys"
)

// errToolFailed is what a tool reports when its service call fails. The cause
// is logged, not sent: an agent has no use for a database error and must not
// be handed one.
var errToolFailed = errors.New("the request could not be completed; try again later")

// noInput is the input of tools that take no arguments.
type noInput struct{}

// userOutput describes the user the caller is authenticated as.
type userOutput struct {
	ID            string    `json:"id" jsonschema:"user ID (UUID)"`
	WalletAddress string    `json:"wallet_address" jsonschema:"the user's EVM wallet address, lower-case"`
	IsActive      bool      `json:"is_active" jsonschema:"whether the account is enabled"`
	CreatedAt     time.Time `json:"created_at" jsonschema:"when the account was created"`
}

// apiKeyOutput is one API key, without its secret.
type apiKeyOutput struct {
	ID         string     `json:"id" jsonschema:"API key ID (UUID)"`
	Name       string     `json:"name" jsonschema:"label the user gave the key"`
	Key        string     `json:"key" jsonschema:"the public key identifier; the secret is never returned"`
	IsActive   bool       `json:"is_active" jsonschema:"false once the key was revoked"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty" jsonschema:"when the key stops working; absent when it never expires"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty" jsonschema:"last time the key authenticated a request; absent when never used"`
	CreatedAt  time.Time  `json:"created_at" jsonschema:"when the key was created"`
}

// apiKeysOutput wraps the list: a tool result is a JSON object.
type apiKeysOutput struct {
	APIKeys []apiKeyOutput `json:"api_keys" jsonschema:"the caller's API keys, newest first"`
}

// registerTools adds the tools one user may call. Both are read-only examples
// of the pattern: take the user from the closure, call one application
// service, return a typed result.
func registerTools(server *sdk.Server, services Services, userID uuid.UUID) {
	readOnly := &sdk.ToolAnnotations{ReadOnlyHint: true}

	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolGetCurrentUser,
		Description: "Return the account the caller is authenticated as.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, userOutput, error) {
		u, err := services.Users.GetByID(ctx, userID)
		if err != nil {
			return nil, userOutput{}, toolFailed(ctx, ToolGetCurrentUser, userID, err)
		}
		return nil, userOutput{
			ID:            u.ID.String(),
			WalletAddress: u.WalletAddress,
			IsActive:      u.IsActive,
			CreatedAt:     u.CreatedAt,
		}, nil
	})

	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolListAPIKeys,
		Description: "List the caller's API keys. Secrets are never included.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, apiKeysOutput, error) {
		keys, err := services.APIKeys.List(ctx, userID)
		if err != nil {
			return nil, apiKeysOutput{}, toolFailed(ctx, ToolListAPIKeys, userID, err)
		}

		out := apiKeysOutput{APIKeys: make([]apiKeyOutput, 0, len(keys))}
		for _, key := range keys {
			item := apiKeyOutput{
				ID:        key.ID.String(),
				Name:      key.Name,
				Key:       key.Key,
				IsActive:  key.IsActive,
				CreatedAt: key.CreatedAt,
			}
			if key.ExpiresAt.Valid {
				item.ExpiresAt = &key.ExpiresAt.Time
			}
			if key.LastUsedAt.Valid {
				item.LastUsedAt = &key.LastUsedAt.Time
			}
			out.APIKeys = append(out.APIKeys, item)
		}
		return nil, out, nil
	})
}

// toolFailed logs why a tool call failed and returns what the agent is told.
func toolFailed(ctx context.Context, tool string, userID uuid.UUID, err error) error {
	logger.Ctx(ctx).Error("MCP tool failed",
		zap.String("tool", tool), zap.Stringer("user_id", userID), zap.Error(err))
	return errToolFailed
}
