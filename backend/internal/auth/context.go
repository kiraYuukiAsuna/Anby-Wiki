// Package auth owns local accounts, OAuth 2.0 authorization server tokens,
// device grants, and the authenticated request context.
package auth

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
)

const (
	MethodOAuth2            = "oauth2"
	MethodDevelopmentHeader = "development_header"
	MethodTestHeader        = "test_header"

	OAuthClientWeb      = "anby-web"
	OAuthClientCLI      = "anby-cli"
	OAuthOOBRedirectURI = "urn:ietf:wg:oauth:2.0:oob"

	ScopeWikiRead      = "wiki:read"
	ScopeWikiWrite     = "wiki:write"
	ScopeAccountManage = "account:manage"
	ScopeCLIManage     = "cli:manage"
	ScopeAdminManage   = "admin:manage"
)

type principalKey struct{}

// Principal is the authenticated identity for one request. Authorization roles
// are deliberately absent so role and protection changes take effect immediately.
type Principal struct {
	CredentialID    uuid.UUID
	AccessTokenID   uuid.UUID
	ClientID        string
	Scopes          []string
	AccessExpiresAt *time.Time
	GrantExpiresAt  *time.Time
	ActorID         uuid.UUID
	WikiID          uuid.UUID
	HomeWikiID      uuid.UUID
	WikiName        string
	MainNamespaceID uuid.UUID
	ActorType       string
	DisplayName     string
	Username        string
	Email           string
	Method          string
}

// HasScope reports whether the principal was granted the named OAuth scope.
// Explicit development/test headers bypass scope checks in non-production runs.
func (p Principal) HasScope(scope string) bool {
	if p.Method == MethodDevelopmentHeader || p.Method == MethodTestHeader {
		return true
	}
	return slices.Contains(p.Scopes, scope)
}

// IsFirstPartyWeb reports whether the principal authenticated as a human user
// via the built-in first-party Web OAuth client.
func (p Principal) IsFirstPartyWeb() bool {
	return p.Method == MethodOAuth2 &&
		p.ClientID == OAuthClientWeb &&
		p.ActorType == ActorTypeHuman &&
		p.CredentialID != uuid.Nil
}

// WithPrincipal attaches an authenticated principal to a request context.
func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

// PrincipalFrom returns the authenticated principal, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return principal, ok
}
