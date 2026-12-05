package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/anby/wiki/backend/internal/platform/db"
	"github.com/anby/wiki/backend/internal/platform/testmigrate"
)

func TestES256AndJWKRoundTrip(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("header.payload")
	sig, err := signES256(priv, payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(sig) != 64 {
		t.Fatalf("expected 64-byte IEEE P1363 signature, got %d", len(sig))
	}
	if !verifyES256(&priv.PublicKey, payload, sig) {
		t.Fatal("valid ES256 signature rejected")
	}
	tampered := append([]byte(nil), sig...)
	tampered[0] ^= 0xff
	if verifyES256(&priv.PublicKey, payload, tampered) {
		t.Fatal("tampered ES256 signature accepted")
	}
	if verifyES256(&priv.PublicKey, []byte("header.other"), sig) {
		t.Fatal("mismatched payload accepted")
	}

	jwk, err := publicKeyToJWK("kid-1", &priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if jwk.Kty != "EC" || jwk.Crv != "P-256" || jwk.Alg != "ES256" || jwk.Use != "sig" || jwk.Kid != "kid-1" {
		t.Fatalf("unexpected JWK fields: %+v", jwk)
	}
	decoded, err := jwkToPublicKey(jwk)
	if err != nil {
		t.Fatal(err)
	}
	if !verifyES256(decoded, payload, sig) {
		t.Fatal("signature failed verification with JWK-decoded public key")
	}
}

func TestPKCES256AndRedirectURIMatching(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])

	if !verifyPKCES256(verifier, challenge) {
		t.Fatal("valid S256 verifier rejected")
	}
	if verifyPKCES256(verifier+"x", challenge) {
		t.Fatal("wrong S256 verifier accepted")
	}
	if verifyPKCES256("short", challenge) {
		t.Fatal("too-short PKCE verifier accepted")
	}

	registered := []string{
		"http://127.0.0.1/callback",
		"http://localhost/callback",
		"https://app.example.com/oauth/callback",
		OAuthOOBRedirectURI,
	}
	cases := []struct {
		candidate string
		want      bool
	}{
		{"http://127.0.0.1:49152/callback", true},
		{"http://localhost:5173/callback", true},
		{"http://127.0.0.1:49152/other", false},
		{"https://app.example.com/oauth/callback", true},
		{"https://app.example.com:8443/oauth/callback", false},
		{"https://app.example.com/oauth/callback?extra=1", false},
		{OAuthOOBRedirectURI, true},
		{"http://evil.example.com/callback", false},
	}
	for _, tc := range cases {
		if got := matchRedirectURI(registered, tc.candidate); got != tc.want {
			t.Errorf("matchRedirectURI(%q) = %t, want %t", tc.candidate, got, tc.want)
		}
	}
}

func TestValidateRequestedScopes(t *testing.T) {
	allowed := []string{ScopeWikiRead, ScopeWikiWrite}
	got, err := validateRequestedScopes(allowed, "")
	if err != nil || len(got) != 2 {
		t.Fatalf("default scopes = %v, err = %v", got, err)
	}
	got, err = validateRequestedScopes(allowed, "wiki:read wiki:read")
	if err != nil || len(got) != 1 || got[0] != ScopeWikiRead {
		t.Fatalf("dedup scopes = %v, err = %v", got, err)
	}
	if _, err := validateRequestedScopes(allowed, "wiki:read admin:manage"); err == nil {
		t.Fatal("disallowed scope accepted")
	}
}

func TestOAuth2AuthorizationServerE2E(t *testing.T) {
	databaseURL := os.Getenv("AUTH_E2E_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set AUTH_E2E_DATABASE_URL for isolated OAuth 2.0 E2E tests")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	schemaName := "oauth2_e2e_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	schemaSQL := pgx.Identifier{schemaName}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schemaSQL); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schemaSQL+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schemaName + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := testmigrate.Up(ctx, pool); err != nil {
		t.Fatal(err)
	}

	service := NewService(pool, db.NewTxManager(pool), testIDGenerator{})
	if err := service.ConfigureSecurity(base64.StdEncoding.EncodeToString(make([]byte, 32))); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	service.now = func() time.Time { return now }

	const password = "oauth2-e2e-test-password"
	owner, err := service.Register(ctx, RegisterInput{
		Username: "oauth_admin",
		Email:    "oauth_admin@example.invalid",
		Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	if owner.TokenType != "Bearer" || owner.AccessToken == "" || owner.RefreshToken == "" {
		t.Fatalf("registration did not return OAuth 2.0 tokens: %+v", owner)
	}
	if owner.ExpiresIn != DefaultAccessTokenTTLSeconds || owner.RefreshExpiresIn != DefaultRefreshTokenTTLSeconds {
		t.Fatalf("default TTL mismatch: access=%d refresh=%d", owner.ExpiresIn, owner.RefreshExpiresIn)
	}
	if err := service.SetSystemAdminByUsername(ctx, "oauth_admin", true); err != nil {
		t.Fatal(err)
	}
	principal, err := service.ResolveAccessToken(ctx, owner.AccessToken, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if principal.Method != MethodOAuth2 || !principal.IsFirstPartyWeb() || !principal.HasScope(ScopeAdminManage) {
		t.Fatalf("unexpected principal: %+v", principal)
	}

	// JWKS publishes the active P-256 public signing key.
	jwks, err := service.PublicJWKS(ctx)
	if err != nil || len(jwks.Keys) != 1 || jwks.Keys[0].Alg != "ES256" {
		t.Fatalf("PublicJWKS failed: %+v, %v", jwks, err)
	}

	// Admin registers a confidential third-party OAuth client.
	created, err := service.CreateOAuthClient(ctx, principal, CreateOAuthClientInput{
		ClientID:      "partner-docs",
		Name:          "Partner Docs",
		Description:   "Third-party integration",
		ClientType:    "confidential",
		RedirectURIs:  []string{"https://partner.example.com/callback"},
		AllowedScopes: []string{ScopeWikiRead, ScopeWikiWrite},
		AllowedGrants: []string{"authorization_code", "refresh_token"},
		Password:      password,
	})
	if err != nil || created.ClientSecret == "" || created.Client.ClientID != "partner-docs" {
		t.Fatalf("CreateOAuthClient failed: %+v, %v", created, err)
	}

	// Authorization Code + PKCE S256 flow.
	verifier := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])

	prompt, err := service.InspectOAuthAuthorize(ctx, principal, OAuthAuthorizeQuery{
		ClientID:            "partner-docs",
		RedirectURI:         "https://partner.example.com/callback",
		ResponseType:        "code",
		Scope:               "wiki:read wiki:write",
		State:               "state-123",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
	})
	if err != nil || prompt.Client.ClientID != "partner-docs" || len(prompt.Scopes) != 2 {
		t.Fatalf("InspectOAuthAuthorize failed: %+v, %v", prompt, err)
	}

	decision, err := service.DecideOAuthAuthorize(ctx, principal, OAuthAuthorizeDecision{
		ClientID:            "partner-docs",
		RedirectURI:         "https://partner.example.com/callback",
		ResponseType:        "code",
		Scope:               "wiki:read wiki:write",
		State:               "state-123",
		CodeChallenge:       challenge,
		CodeChallengeMethod: "S256",
		Decision:            "approve",
		Label:               "Partner session",
	})
	if err != nil || decision.RedirectTo == "" {
		t.Fatalf("DecideOAuthAuthorize failed: %+v, %v", decision, err)
	}
	parsedRedirect, err := url.Parse(decision.RedirectTo)
	if err != nil {
		t.Fatal(err)
	}
	authCode := parsedRedirect.Query().Get("code")
	if authCode == "" || parsedRedirect.Query().Get("state") != "state-123" {
		t.Fatalf("redirect missing code/state: %s", decision.RedirectTo)
	}

	// Wrong PKCE verifier is rejected.
	if _, err := service.ExchangeOAuthAuthorizationCode(ctx, OAuthCodeExchangeInput{
		ClientID:     "partner-docs",
		ClientSecret: created.ClientSecret,
		Code:         authCode,
		RedirectURI:  "https://partner.example.com/callback",
		CodeVerifier: "wrong-verifier-000000000000000000000000000000000000000000",
	}); err == nil {
		t.Fatal("wrong PKCE verifier accepted")
	}

	// Valid exchange mints ES256 JWT access token + opaque refresh token.
	exchanged, err := service.ExchangeOAuthAuthorizationCode(ctx, OAuthCodeExchangeInput{
		ClientID:     "partner-docs",
		ClientSecret: created.ClientSecret,
		Code:         authCode,
		RedirectURI:  "https://partner.example.com/callback",
		CodeVerifier: verifier,
	})
	if err != nil {
		t.Fatalf("ExchangeOAuthAuthorizationCode failed: %v", err)
	}
	partnerPrincipal, err := service.ResolveAccessToken(ctx, exchanged.AccessToken, uuid.Nil)
	if err != nil || partnerPrincipal.ClientID != "partner-docs" || partnerPrincipal.HasScope(ScopeAdminManage) {
		t.Fatalf("unexpected partner principal: %+v, %v", partnerPrincipal, err)
	}

	// Introspection reports active=true for valid token and active=false for unknown.
	intro, err := service.IntrospectOAuthToken(ctx, exchanged.AccessToken, "partner-docs", created.ClientSecret, nil)
	if err != nil || !intro.Active || intro.ClientID != "partner-docs" || intro.Subject != owner.ActorID.String() {
		t.Fatalf("IntrospectOAuthToken failed: %+v, %v", intro, err)
	}

	// Refresh token rotation succeeds once, and replaying the rotated token revokes the entire grant family.
	rotated, err := service.RefreshOAuthToken(ctx, OAuthRefreshInput{
		ClientID:     "partner-docs",
		ClientSecret: created.ClientSecret,
		RefreshToken: exchanged.RefreshToken,
	})
	if err != nil || rotated.AccessToken == exchanged.AccessToken || rotated.RefreshToken == exchanged.RefreshToken {
		t.Fatalf("RefreshOAuthToken rotation failed: %+v, %v", rotated, err)
	}
	if _, err := service.RefreshOAuthToken(ctx, OAuthRefreshInput{
		ClientID:     "partner-docs",
		ClientSecret: created.ClientSecret,
		RefreshToken: exchanged.RefreshToken,
	}); err == nil {
		t.Fatal("replayed refresh token accepted")
	}
	if _, err := service.ResolveAccessToken(ctx, rotated.AccessToken, uuid.Nil); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("refresh token reuse did not revoke grant family: %v", err)
	}

	// Collaboration one-time WS ticket mint + single-use consumption.
	pageID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO page (id, wiki_id, namespace_id, normalized_title, display_title, language, content_model, status, created_by)
		VALUES ($1, $2, $3, 'oauth-ws-test', 'OAuth WS Test', 'zh-Hans', 'block-v1', 'active', $4)
	`, pageID, owner.WikiID, owner.MainNamespaceID, owner.ActorID); err != nil {
		t.Fatal(err)
	}
	ticket, err := service.CreateCollaborationTicket(ctx, principal, pageID)
	if err != nil || ticket.Ticket == "" {
		t.Fatalf("CreateCollaborationTicket failed: %+v, %v", ticket, err)
	}
	if _, err := service.ConsumeCollaborationTicket(ctx, ticket.Ticket, uuid.New()); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("WS ticket accepted for wrong page: %v", err)
	}
	consumed, err := service.ConsumeCollaborationTicket(ctx, ticket.Ticket, pageID)
	if err != nil || consumed.ActorID != owner.ActorID || consumed.CredentialID != owner.GrantID {
		t.Fatalf("ConsumeCollaborationTicket failed: %+v, %v", consumed, err)
	}
	if _, err := service.ConsumeCollaborationTicket(ctx, ticket.Ticket, pageID); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("replayed WS ticket accepted: %v", err)
	}

	// Secret rotation invalidates old client secret and disables/deletes clean up cleanly.
	rotatedSecret, err := service.RotateOAuthClientSecret(ctx, principal, "partner-docs", password, "")
	if err != nil || rotatedSecret.ClientSecret == "" || rotatedSecret.ClientSecret == created.ClientSecret {
		t.Fatalf("RotateOAuthClientSecret failed: %+v, %v", rotatedSecret, err)
	}
	if _, err := service.IntrospectOAuthToken(ctx, rotated.AccessToken, "partner-docs", created.ClientSecret, nil); err == nil {
		t.Fatal("old client secret still accepted after rotation")
	}
	if err := service.DeleteOAuthClient(ctx, principal, "partner-docs", password, ""); err != nil {
		t.Fatalf("DeleteOAuthClient failed: %v", err)
	}
}
