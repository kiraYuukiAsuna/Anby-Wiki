package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/anby/wiki/backend/internal/platform/db"
)

const (
	DefaultAccessTokenTTLSeconds  = 8 * 3600        // 8 hours
	DefaultRefreshTokenTTLSeconds = 7 * 24 * 3600   // 7 days
	MinAccessTokenTTLSeconds      = 300             // 5 minutes
	MaxAccessTokenTTLSeconds      = 7 * 24 * 3600   // 7 days
	MinRefreshTokenTTLSeconds     = 3600            // 1 hour
	MaxRefreshTokenTTLSeconds     = 365 * 24 * 3600 // 365 days

	oauthAuthorizationCodeTTL = 10 * time.Minute
	oauthWSTicketTTL          = 30 * time.Second

	oauthCodePrefix         = "anby_ac_"
	oauthRefreshPrefix      = "anby_rt_"
	oauthClientSecretPrefix = "anby_cs_"
	oauthWSTicketPrefix     = "anby_ws_"

	securityOAuthSettingsUpdated     = "oauth_settings_updated"
	securityOAuthClientCreated       = "oauth_client_created"
	securityOAuthClientUpdated       = "oauth_client_updated"
	securityOAuthClientSecretRotated = "oauth_client_secret_rotated"
	securityOAuthClientDeleted       = "oauth_client_deleted"
)

var (
	oauthClientIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,63}$`)

	AllOAuthScopes = []string{
		ScopeWikiRead,
		ScopeWikiWrite,
		ScopeAccountManage,
		ScopeCLIManage,
		ScopeAdminManage,
	}
	ThirdPartyOAuthScopes = []string{
		ScopeWikiRead,
		ScopeWikiWrite,
	}
	WebDefaultScopes = []string{
		ScopeWikiRead,
		ScopeWikiWrite,
		ScopeAccountManage,
		ScopeCLIManage,
		ScopeAdminManage,
	}
	CLIDefaultScopes = []string{
		ScopeWikiRead,
		ScopeWikiWrite,
	}

	ErrOAuthClientNotFound  = errors.New("auth: oauth client not found")
	ErrOAuthClientExists    = errors.New("auth: oauth client already exists")
	ErrOAuthClientProtected = errors.New("auth: built-in oauth client is protected")
)

// OAuthError carries RFC 6749 §5.2 error codes and descriptions.
type OAuthError struct {
	Code        string
	Description string
	Status      int
}

func (e *OAuthError) Error() string {
	if e.Description == "" {
		return "oauth: " + e.Code
	}
	return "oauth: " + e.Code + ": " + e.Description
}

// OAuthTokens is the standard OAuth 2.0 token bundle minted for a grant.
type OAuthTokens struct {
	GrantID          uuid.UUID `json:"grant_id,omitempty"`
	TokenType        string    `json:"token_type"`
	AccessToken      string    `json:"access_token"`
	ExpiresIn        int64     `json:"expires_in"`
	AccessExpiresAt  time.Time `json:"-"`
	RefreshToken     string    `json:"refresh_token,omitempty"`
	RefreshExpiresIn int64     `json:"refresh_expires_in,omitempty"`
	RefreshExpiresAt time.Time `json:"-"`
	Scope            string    `json:"scope"`
}

// OAuthTokenResult pairs OAuth 2.0 tokens with the authenticated actor identity.
type OAuthTokenResult struct {
	OAuthTokens
	ActorID         uuid.UUID `json:"actor_id"`
	ActorType       string    `json:"actor_type"`
	WikiID          uuid.UUID `json:"wiki_id"`
	WikiName        string    `json:"wiki_name"`
	MainNamespaceID uuid.UUID `json:"main_namespace_id"`
	DisplayName     string    `json:"display_name"`
	ClientID        string    `json:"client_id"`
}

// OAuthClient is the administrative representation of a registered OAuth 2.0 client.
type OAuthClient struct {
	ClientID      string    `json:"client_id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	ClientType    string    `json:"client_type"`
	SecretPrefix  string    `json:"secret_prefix"`
	RedirectURIs  []string  `json:"redirect_uris"`
	AllowedScopes []string  `json:"allowed_scopes"`
	AllowedGrants []string  `json:"allowed_grants"`
	IsFirstParty  bool      `json:"is_first_party"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// OAuthClientWithSecret is returned only at creation or secret rotation.
type OAuthClientWithSecret struct {
	Client       OAuthClient `json:"client"`
	ClientSecret string      `json:"client_secret,omitempty"`
}

type CreateOAuthClientInput struct {
	ClientID      string   `json:"client_id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	ClientType    string   `json:"client_type"`
	RedirectURIs  []string `json:"redirect_uris"`
	AllowedScopes []string `json:"allowed_scopes"`
	AllowedGrants []string `json:"allowed_grants"`
	Password      string   `json:"password"`
	Code          string   `json:"code"`
}

type UpdateOAuthClientInput struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	RedirectURIs  []string `json:"redirect_uris"`
	AllowedScopes []string `json:"allowed_scopes"`
	AllowedGrants []string `json:"allowed_grants"`
	Status        string   `json:"status"`
	Password      string   `json:"password"`
	Code          string   `json:"code"`
}

type OAuthAuthorizeQuery struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
}

type OAuthAuthorizePrompt struct {
	Client        OAuthClient        `json:"client"`
	RedirectURI   string             `json:"redirect_uri"`
	Scopes        []string           `json:"scopes"`
	State         string             `json:"state"`
	CodeChallenge string             `json:"code_challenge"`
	ActorOptions  []CLIActorIdentity `json:"actor_options"`
}

type OAuthAuthorizeDecision struct {
	ClientID            string    `json:"client_id"`
	RedirectURI         string    `json:"redirect_uri"`
	ResponseType        string    `json:"response_type"`
	Scope               string    `json:"scope"`
	State               string    `json:"state"`
	CodeChallenge       string    `json:"code_challenge"`
	CodeChallengeMethod string    `json:"code_challenge_method"`
	Decision            string    `json:"decision"`
	ActorID             uuid.UUID `json:"actor_id"`
	Label               string    `json:"label"`
}

type OAuthAuthorizeResult struct {
	RedirectTo string     `json:"redirect_to,omitempty"`
	Code       string     `json:"code,omitempty"`
	State      string     `json:"state,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

type OAuthCodeExchangeInput struct {
	ClientID     string
	ClientSecret string
	Code         string
	RedirectURI  string
	CodeVerifier string
	UserAgent    string
}

type OAuthRefreshInput struct {
	ClientID     string
	ClientSecret string
	RefreshToken string
	Scope        string
	UserAgent    string
}

type OAuthRevokeInput struct {
	ClientID      string
	ClientSecret  string
	Token         string
	TokenTypeHint string
	RevokeGrant   bool
}

type OAuthIntrospection struct {
	Active    bool   `json:"active"`
	Scope     string `json:"scope,omitempty"`
	ClientID  string `json:"client_id,omitempty"`
	Subject   string `json:"sub,omitempty"`
	TokenType string `json:"token_type,omitempty"`
	Exp       int64  `json:"exp,omitempty"`
	Iat       int64  `json:"iat,omitempty"`
	JTI       string `json:"jti,omitempty"`
	ActorType string `json:"actor_type,omitempty"`
	WikiID    string `json:"wiki_id,omitempty"`
}

type WSTicket struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) oauthTokenTTLs(ctx context.Context, querier db.Querier) (time.Duration, time.Duration, error) {
	accessSeconds := DefaultAccessTokenTTLSeconds
	refreshSeconds := DefaultRefreshTokenTTLSeconds
	err := querier.QueryRow(ctx, `SELECT access_token_ttl_seconds,refresh_token_ttl_seconds
		FROM system_runtime_config WHERE singleton`).Scan(&accessSeconds, &refreshSeconds)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Duration(accessSeconds) * time.Second, time.Duration(refreshSeconds) * time.Second, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("auth: read oauth token ttl: %w", err)
	}
	if accessSeconds < MinAccessTokenTTLSeconds {
		accessSeconds = DefaultAccessTokenTTLSeconds
	}
	if refreshSeconds < accessSeconds {
		refreshSeconds = max(DefaultRefreshTokenTTLSeconds, accessSeconds)
	}
	return time.Duration(accessSeconds) * time.Second, time.Duration(refreshSeconds) * time.Second, nil
}

type oauthGrantIssueParams struct {
	ClientID          string
	ActorID           uuid.UUID
	IssuedBy          uuid.UUID
	Label             string
	Scope             string
	UserAgent         string
	MFAVerified       bool
	IssueRefreshToken bool
}

func (s *Service) issueOAuthGrantTx(
	ctx context.Context,
	tx pgx.Tx,
	in oauthGrantIssueParams,
) (OAuthTokenResult, error) {
	accessTTL, refreshTTL, err := s.oauthTokenTTLs(ctx, tx)
	if err != nil {
		return OAuthTokenResult{}, err
	}
	var actorType, displayName, wikiName string
	var wikiID, mainNamespaceID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT a.actor_type,a.display_name,a.wiki_id,w.name,n.id
		FROM actor a
		JOIN wiki_site w ON w.id=a.wiki_id
		JOIN namespace n ON n.wiki_id=w.id AND n.namespace_key='main'
		WHERE a.id=$1 AND a.status='active'`, in.ActorID).Scan(
		&actorType, &displayName, &wikiID, &wikiName, &mainNamespaceID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthTokenResult{}, ErrUnauthenticated
	}
	if err != nil {
		return OAuthTokenResult{}, fmt.Errorf("auth: lookup actor for oauth grant: %w", err)
	}
	grantID, err := s.ids.New()
	if err != nil {
		return OAuthTokenResult{}, fmt.Errorf("auth: generate oauth grant id: %w", err)
	}
	now := s.now().UTC()
	grantExpiresAt := now.Add(refreshTTL)
	if !in.IssueRefreshToken {
		grantExpiresAt = now.Add(accessTTL)
	}
	userAgent := sanitizeUserAgent(in.UserAgent)
	var issuedBy any
	if in.IssuedBy != uuid.Nil {
		issuedBy = in.IssuedBy
	}
	if _, err := tx.Exec(ctx, `INSERT INTO oauth_grant
		(id,client_id,actor_id,issued_by,label,scope,user_agent,mfa_verified,last_seen_at,expires_at,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$9)`,
		grantID, in.ClientID, in.ActorID, issuedBy, strings.TrimSpace(in.Label),
		in.Scope, userAgent, in.MFAVerified, now, grantExpiresAt,
	); err != nil {
		return OAuthTokenResult{}, fmt.Errorf("auth: insert oauth grant: %w", err)
	}

	accessToken, accessExp, err := s.mintAccessTokenTx(
		ctx, tx, grantID, in.ClientID, in.ActorID, actorType, in.Scope, in.MFAVerified, now, accessTTL,
	)
	if err != nil {
		return OAuthTokenResult{}, err
	}

	var refreshToken string
	var refreshExp time.Time
	var refreshExpiresIn int64
	if in.IssueRefreshToken {
		refreshToken, refreshExp, _, err = s.mintRefreshTokenTx(
			ctx, tx, grantID, in.ClientID, in.ActorID, in.Scope, now, refreshTTL,
		)
		if err != nil {
			return OAuthTokenResult{}, err
		}
		refreshExpiresIn = int64(refreshTTL / time.Second)
	}

	return OAuthTokenResult{
		OAuthTokens: OAuthTokens{
			GrantID:          grantID,
			TokenType:        "Bearer",
			AccessToken:      accessToken,
			ExpiresIn:        int64(accessTTL / time.Second),
			AccessExpiresAt:  accessExp,
			RefreshToken:     refreshToken,
			RefreshExpiresIn: refreshExpiresIn,
			RefreshExpiresAt: refreshExp,
			Scope:            in.Scope,
		},
		ActorID:         in.ActorID,
		ActorType:       actorType,
		WikiID:          wikiID,
		WikiName:        wikiName,
		MainNamespaceID: mainNamespaceID,
		DisplayName:     displayName,
		ClientID:        in.ClientID,
	}, nil
}

func (s *Service) mintAccessTokenTx(
	ctx context.Context,
	tx pgx.Tx,
	grantID uuid.UUID,
	clientID string,
	actorID uuid.UUID,
	actorType, scope string,
	mfaVerified bool,
	now time.Time,
	ttl time.Duration,
) (string, time.Time, error) {
	jti, err := s.ids.New()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: generate access token id: %w", err)
	}
	expiresAt := now.Add(ttl)
	jwtToken, err := s.signAccessJWT(ctx, JWTClaims{
		Issuer:    jwtDefaultIssuer,
		Subject:   actorID.String(),
		Audience:  jwtAudience,
		ClientID:  clientID,
		JTI:       jti.String(),
		GrantID:   grantID.String(),
		Scope:     scope,
		ActorType: actorType,
		MFA:       mfaVerified,
		IssuedAt:  now.Unix(),
		NotBefore: now.Unix(),
		ExpiresAt: expiresAt.Unix(),
	})
	if err != nil {
		return "", time.Time{}, err
	}
	hash := tokenHash(jwtToken)
	prefix := redactedTokenPrefix(jwtToken)
	if _, err := tx.Exec(ctx, `INSERT INTO oauth_access_token
		(id,grant_id,token_hash,token_prefix,actor_id,client_id,scope,expires_at,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		jti, grantID, hash[:], prefix, actorID, clientID, scope, expiresAt, now,
	); err != nil {
		return "", time.Time{}, fmt.Errorf("auth: insert oauth access token: %w", err)
	}
	return jwtToken, expiresAt, nil
}

func (s *Service) mintRefreshTokenTx(
	ctx context.Context,
	tx pgx.Tx,
	grantID uuid.UUID,
	clientID string,
	actorID uuid.UUID,
	scope string,
	now time.Time,
	ttl time.Duration,
) (string, time.Time, uuid.UUID, error) {
	id, err := s.ids.New()
	if err != nil {
		return "", time.Time{}, uuid.Nil, fmt.Errorf("auth: generate refresh token id: %w", err)
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", time.Time{}, uuid.Nil, err
	}
	token := oauthRefreshPrefix + raw
	hash := tokenHash(token)
	prefix := redactedTokenPrefix(token)
	expiresAt := now.Add(ttl)
	if _, err := tx.Exec(ctx, `INSERT INTO oauth_refresh_token
		(id,grant_id,token_hash,token_prefix,actor_id,client_id,scope,expires_at,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, grantID, hash[:], prefix, actorID, clientID, scope, expiresAt, now,
	); err != nil {
		return "", time.Time{}, uuid.Nil, fmt.Errorf("auth: insert oauth refresh token: %w", err)
	}
	return token, expiresAt, id, nil
}

// ResolveAccessToken verifies the ES256 JWT signature and live server-side
// token/grant/client/MFA/actor state on every request.
func (s *Service) ResolveAccessToken(ctx context.Context, rawToken string, requestedWikiID uuid.UUID) (Principal, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" || len(rawToken) > 4096 {
		return Principal{}, ErrUnauthenticated
	}
	claims, err := s.verifyAccessJWT(ctx, rawToken)
	if err != nil {
		return Principal{}, err
	}
	jti, err := uuid.Parse(claims.JTI)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	grantID, err := uuid.Parse(claims.GrantID)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	subActorID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	hash := tokenHash(rawToken)
	var actorID uuid.UUID
	var clientID, scope string
	var accessExp, grantExp time.Time
	err = s.pool.QueryRow(ctx, `WITH touched AS (
		UPDATE oauth_grant SET last_seen_at=now()
		WHERE id=$2 AND revoked_at IS NULL AND expires_at>now()
			AND last_seen_at<now()-interval '5 minutes'
	) SELECT t.actor_id,t.client_id,t.scope,t.expires_at,g.expires_at
		FROM oauth_access_token t
		JOIN oauth_grant g ON g.id=t.grant_id
		JOIN oauth_client c ON c.client_id=g.client_id
		JOIN actor a ON a.id=t.actor_id
		WHERE t.id=$1 AND t.grant_id=$2 AND t.token_hash=$3
			AND t.actor_id=$4 AND t.client_id=$5
			AND t.revoked_at IS NULL AND t.expires_at>now()
			AND g.revoked_at IS NULL AND g.expires_at>now()
			AND c.status='active'
			AND (a.actor_type<>'human' OR NOT EXISTS(
				SELECT 1 FROM local_account la
				WHERE la.actor_id=t.actor_id AND la.totp_ciphertext<>'' AND NOT g.mfa_verified
			))`,
		jti, grantID, hash[:], subActorID, claims.ClientID,
	).Scan(&actorID, &clientID, &scope, &accessExp, &grantExp)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, fmt.Errorf("auth: resolve oauth access token: %w", err)
	}
	principal, err := s.resolveActorPrincipal(ctx, actorID, requestedWikiID, grantID, MethodOAuth2)
	if err != nil {
		return Principal{}, err
	}
	principal.AccessTokenID = jti
	principal.ClientID = clientID
	principal.Scopes = splitScopes(scope)
	principal.AccessExpiresAt = &accessExp
	principal.GrantExpiresAt = &grantExp
	return principal, nil
}

// InspectOAuthAuthorize validates an OAuth 2.0 Authorization Code request and
// returns metadata for the Web consent screen.
func (s *Service) InspectOAuthAuthorize(
	ctx context.Context,
	principal Principal,
	query OAuthAuthorizeQuery,
) (OAuthAuthorizePrompt, error) {
	if err := requireSecuritySession(principal); err != nil {
		return OAuthAuthorizePrompt{}, err
	}
	if query.ResponseType != "code" {
		return OAuthAuthorizePrompt{}, &OAuthError{
			Code: "unsupported_response_type", Description: "仅支持 response_type=code", Status: http.StatusBadRequest,
		}
	}
	client, err := s.loadActiveOAuthClient(ctx, s.pool, query.ClientID)
	if err != nil {
		return OAuthAuthorizePrompt{}, err
	}
	if !slices.Contains(client.AllowedGrants, "authorization_code") {
		return OAuthAuthorizePrompt{}, &OAuthError{
			Code: "unauthorized_client", Description: "该客户端不允许使用授权码模式", Status: http.StatusBadRequest,
		}
	}
	redirectURI := strings.TrimSpace(query.RedirectURI)
	if redirectURI == "" || !matchRedirectURI(client.RedirectURIs, redirectURI) {
		return OAuthAuthorizePrompt{}, &OAuthError{
			Code: "invalid_request", Description: "redirect_uri 未注册或格式非法", Status: http.StatusBadRequest,
		}
	}
	if err := validatePKCEChallenge(client, redirectURI, query.CodeChallenge, query.CodeChallengeMethod); err != nil {
		return OAuthAuthorizePrompt{}, err
	}
	scopes, err := validateRequestedScopes(client.AllowedScopes, query.Scope)
	if err != nil {
		return OAuthAuthorizePrompt{}, err
	}
	if len(query.State) > 512 {
		return OAuthAuthorizePrompt{}, &OAuthError{
			Code: "invalid_request", Description: "state 过长", Status: http.StatusBadRequest,
		}
	}
	actorOptions := []CLIActorIdentity{{
		ActorID:     principal.ActorID,
		ActorType:   principal.ActorType,
		WikiID:      principal.HomeWikiID,
		DisplayName: principal.DisplayName,
	}}
	if client.ClientID == OAuthClientCLI {
		machines, err := s.ListCLIMachineActors(ctx, principal.ActorID)
		if err != nil {
			return OAuthAuthorizePrompt{}, err
		}
		for _, machine := range machines {
			if machine.Status == "active" {
				actorOptions = append(actorOptions, CLIActorIdentity{
					ActorID:     machine.ActorID,
					ActorType:   machine.ActorType,
					WikiID:      machine.WikiID,
					DisplayName: machine.DisplayName,
				})
			}
		}
	}
	return OAuthAuthorizePrompt{
		Client:        client,
		RedirectURI:   redirectURI,
		Scopes:        scopes,
		State:         query.State,
		CodeChallenge: strings.TrimSpace(query.CodeChallenge),
		ActorOptions:  actorOptions,
	}, nil
}

// DecideOAuthAuthorize approves or denies an authorization request and mints a
// single-use OAuth 2.0 authorization code when approved.
func (s *Service) DecideOAuthAuthorize(
	ctx context.Context,
	principal Principal,
	input OAuthAuthorizeDecision,
) (OAuthAuthorizeResult, error) {
	prompt, err := s.InspectOAuthAuthorize(ctx, principal, OAuthAuthorizeQuery{
		ClientID:            input.ClientID,
		RedirectURI:         input.RedirectURI,
		ResponseType:        input.ResponseType,
		Scope:               input.Scope,
		State:               input.State,
		CodeChallenge:       input.CodeChallenge,
		CodeChallengeMethod: input.CodeChallengeMethod,
	})
	if err != nil {
		return OAuthAuthorizeResult{}, err
	}
	if input.Decision != "approve" && input.Decision != "deny" {
		return OAuthAuthorizeResult{}, &OAuthError{
			Code: "invalid_request", Description: "decision 必须为 approve 或 deny", Status: http.StatusBadRequest,
		}
	}
	if input.Decision == "deny" {
		result := OAuthAuthorizeResult{State: prompt.State}
		if prompt.RedirectURI != OAuthOOBRedirectURI {
			redirectTo, err := appendQueryParams(prompt.RedirectURI, map[string]string{
				"error":             "access_denied",
				"error_description": "用户拒绝了授权请求",
				"state":             prompt.State,
			})
			if err != nil {
				return OAuthAuthorizeResult{}, err
			}
			result.RedirectTo = redirectTo
		}
		return result, nil
	}

	targetActorID := input.ActorID
	if targetActorID == uuid.Nil {
		targetActorID = principal.ActorID
	}
	if targetActorID != principal.ActorID && prompt.Client.ClientID != OAuthClientCLI {
		return OAuthAuthorizeResult{}, &OAuthError{
			Code: "access_denied", Description: "仅 CLI 客户端支持绑定机器 Actor", Status: http.StatusForbidden,
		}
	}
	label := strings.TrimSpace(input.Label)
	if utf8.RuneCountInString(label) > 120 {
		return OAuthAuthorizeResult{}, &OAuthError{
			Code: "invalid_request", Description: "授权名称不得超过 120 个字符", Status: http.StatusBadRequest,
		}
	}
	if label == "" {
		label = prompt.Client.Name
	}

	rawCode, err := randomToken(32)
	if err != nil {
		return OAuthAuthorizeResult{}, err
	}
	code := oauthCodePrefix + rawCode
	codeHash := tokenHash(code)
	codeID, err := s.ids.New()
	if err != nil {
		return OAuthAuthorizeResult{}, fmt.Errorf("auth: generate oauth code id: %w", err)
	}
	now := s.now().UTC()
	expiresAt := now.Add(oauthAuthorizationCodeTTL)
	challengeMethod := ""
	if prompt.CodeChallenge != "" {
		challengeMethod = "S256"
	}

	err = s.txm.InTx(ctx, func(tx pgx.Tx) error {
		account, err := s.securityAccountForPrincipal(ctx, tx, principal)
		if err != nil {
			return err
		}
		var mfaVerified bool
		if err := tx.QueryRow(ctx, `SELECT mfa_verified FROM oauth_grant WHERE id=$1`, principal.CredentialID).Scan(&mfaVerified); err != nil {
			return err
		}
		if account.TOTP != "" && !mfaVerified {
			return ErrUnauthenticated
		}
		if targetActorID != principal.ActorID {
			if _, err := lockCLIActor(ctx, tx, targetActorID, principal.ActorID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO oauth_authorization_code
			(id,code_hash,client_id,actor_id,issued_by,label,redirect_uri,scope,
			 code_challenge,code_challenge_method,state,mfa_verified,expires_at,created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			codeID, codeHash[:], prompt.Client.ClientID, targetActorID, principal.ActorID,
			label, prompt.RedirectURI, strings.Join(prompt.Scopes, " "),
			prompt.CodeChallenge, challengeMethod, prompt.State, mfaVerified, expiresAt, now,
		)
		return err
	})
	if err != nil {
		return OAuthAuthorizeResult{}, err
	}

	result := OAuthAuthorizeResult{
		State:     prompt.State,
		ExpiresAt: &expiresAt,
	}
	if prompt.RedirectURI == OAuthOOBRedirectURI {
		result.Code = code
		return result, nil
	}
	redirectTo, err := appendQueryParams(prompt.RedirectURI, map[string]string{
		"code":  code,
		"state": prompt.State,
	})
	if err != nil {
		return OAuthAuthorizeResult{}, err
	}
	result.RedirectTo = redirectTo
	return result, nil
}

// ExchangeOAuthAuthorizationCode implements RFC 6749 grant_type=authorization_code
// with PKCE S256 verification and single-use code consumption.
func (s *Service) ExchangeOAuthAuthorizationCode(
	ctx context.Context,
	input OAuthCodeExchangeInput,
) (OAuthTokenResult, error) {
	if _, err := s.activeSigningKey(ctx); err != nil {
		return OAuthTokenResult{}, err
	}
	client, err := s.authenticateOAuthClient(ctx, input.ClientID, input.ClientSecret)
	if err != nil {
		return OAuthTokenResult{}, err
	}
	if !slices.Contains(client.AllowedGrants, "authorization_code") {
		return OAuthTokenResult{}, &OAuthError{
			Code: "unauthorized_client", Description: "客户端未启用授权码模式", Status: http.StatusBadRequest,
		}
	}
	code := strings.TrimSpace(input.Code)
	if !strings.HasPrefix(code, oauthCodePrefix) || len(code) > 256 {
		return OAuthTokenResult{}, &OAuthError{
			Code: "invalid_grant", Description: "授权码无效、已使用或已过期", Status: http.StatusBadRequest,
		}
	}
	codeHash := tokenHash(code)

	var result OAuthTokenResult
	err = s.txm.InTx(ctx, func(tx pgx.Tx) error {
		var codeID, actorID uuid.UUID
		var issuedBy *uuid.UUID
		var clientID, label, redirectURI, scope, challenge, challengeMethod string
		var mfaVerified bool
		var expiresAt time.Time
		var usedAt *time.Time

		err := tx.QueryRow(ctx, `SELECT actor_id FROM oauth_authorization_code
			WHERE code_hash=$1`, codeHash[:]).Scan(&actorID)
		if errors.Is(err, pgx.ErrNoRows) {
			return &OAuthError{Code: "invalid_grant", Description: "授权码无效、已使用或已过期", Status: http.StatusBadRequest}
		}
		if err != nil {
			return err
		}
		if err := lockCLICredentialAccount(ctx, tx, actorID); err != nil {
			return err
		}
		if _, err := lockCLIActor(ctx, tx, actorID, uuid.Nil); err != nil {
			if errors.Is(err, ErrUnauthenticated) {
				return &OAuthError{Code: "invalid_grant", Description: "账号或 Actor 已停用", Status: http.StatusBadRequest}
			}
			return err
		}
		err = tx.QueryRow(ctx, `SELECT
			id,client_id,issued_by,label,redirect_uri,scope,
			code_challenge,code_challenge_method,mfa_verified,expires_at,used_at
			FROM oauth_authorization_code WHERE code_hash=$1 FOR UPDATE`, codeHash[:]).Scan(
			&codeID, &clientID, &issuedBy, &label, &redirectURI, &scope,
			&challenge, &challengeMethod, &mfaVerified, &expiresAt, &usedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return &OAuthError{Code: "invalid_grant", Description: "授权码无效、已使用或已过期", Status: http.StatusBadRequest}
		}
		if err != nil {
			return err
		}
		now := s.now().UTC()
		if usedAt != nil || !expiresAt.After(now) || clientID != client.ClientID {
			return &OAuthError{Code: "invalid_grant", Description: "授权码无效、已使用或已过期", Status: http.StatusBadRequest}
		}
		reqRedirect := strings.TrimSpace(input.RedirectURI)
		if redirectURI != OAuthOOBRedirectURI {
			if reqRedirect != redirectURI {
				return &OAuthError{Code: "invalid_grant", Description: "redirect_uri 不匹配", Status: http.StatusBadRequest}
			}
		} else if reqRedirect != "" && reqRedirect != OAuthOOBRedirectURI {
			return &OAuthError{Code: "invalid_grant", Description: "redirect_uri 不匹配", Status: http.StatusBadRequest}
		}
		if challenge != "" || redirectURI != OAuthOOBRedirectURI {
			if challengeMethod != "S256" || !verifyPKCES256(input.CodeVerifier, challenge) {
				return &OAuthError{Code: "invalid_grant", Description: "PKCE code_verifier 校验失败", Status: http.StatusBadRequest}
			}
		}
		// Ensure MFA state still matches if the human account enabled MFA after code issuance.
		var mfaMismatch bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM local_account la JOIN actor a ON a.id=la.actor_id
			WHERE la.actor_id=$1 AND a.actor_type='human' AND la.totp_ciphertext<>'' AND NOT $2
		)`, actorID, mfaVerified).Scan(&mfaMismatch); err != nil {
			return err
		}
		if mfaMismatch {
			return &OAuthError{Code: "invalid_grant", Description: "二次验证状态已变更，请重新授权", Status: http.StatusBadRequest}
		}

		tag, err := tx.Exec(ctx, `UPDATE oauth_authorization_code SET used_at=$2
			WHERE id=$1 AND used_at IS NULL`, codeID, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return &OAuthError{Code: "invalid_grant", Description: "授权码已使用", Status: http.StatusBadRequest}
		}
		var issuer uuid.UUID
		if issuedBy != nil {
			issuer = *issuedBy
		}
		result, err = s.issueOAuthGrantTx(ctx, tx, oauthGrantIssueParams{
			ClientID:          client.ClientID,
			ActorID:           actorID,
			IssuedBy:          issuer,
			Label:             label,
			Scope:             scope,
			UserAgent:         input.UserAgent,
			MFAVerified:       mfaVerified,
			IssueRefreshToken: slices.Contains(client.AllowedGrants, "refresh_token"),
		})
		return err
	})
	if err != nil {
		return OAuthTokenResult{}, err
	}
	return result, nil
}

// RefreshOAuthToken implements RFC 6749 grant_type=refresh_token with strict
// rotation and replay detection (reusing a rotated token revokes the entire grant).
func (s *Service) RefreshOAuthToken(
	ctx context.Context,
	input OAuthRefreshInput,
) (OAuthTokenResult, error) {
	if _, err := s.activeSigningKey(ctx); err != nil {
		return OAuthTokenResult{}, err
	}
	client, err := s.authenticateOAuthClient(ctx, input.ClientID, input.ClientSecret)
	if err != nil {
		return OAuthTokenResult{}, err
	}
	if !slices.Contains(client.AllowedGrants, "refresh_token") {
		return OAuthTokenResult{}, &OAuthError{
			Code: "unauthorized_client", Description: "客户端未启用 refresh_token 模式", Status: http.StatusBadRequest,
		}
	}
	rawToken := strings.TrimSpace(input.RefreshToken)
	if !strings.HasPrefix(rawToken, oauthRefreshPrefix) || len(rawToken) > 256 {
		return OAuthTokenResult{}, &OAuthError{
			Code: "invalid_grant", Description: "刷新令牌无效或已过期", Status: http.StatusBadRequest,
		}
	}
	hash := tokenHash(rawToken)

	// Look up actor_id before locking so we always lock local_account -> actor ->
	// oauth_refresh_token in the same order as ExchangeOAuthAuthorizationCode and MutateSecurity.
	var lookupActorID uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT actor_id FROM oauth_refresh_token WHERE token_hash=$1`, hash[:]).Scan(&lookupActorID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OAuthTokenResult{}, &OAuthError{Code: "invalid_grant", Description: "刷新令牌无效或已过期", Status: http.StatusBadRequest}
		}
		return OAuthTokenResult{}, err
	}

	var result OAuthTokenResult
	var oauthErr *OAuthError
	err = s.txm.InTx(ctx, func(tx pgx.Tx) error {
		if err := lockCLICredentialAccount(ctx, tx, lookupActorID); err != nil {
			return err
		}
		actorDisabled := false
		if _, err := lockCLIActor(ctx, tx, lookupActorID, uuid.Nil); err != nil {
			if errors.Is(err, ErrUnauthenticated) {
				actorDisabled = true
			} else {
				return err
			}
		}

		var rtID, grantID, actorID uuid.UUID
		var rtClientID, rtScope string
		var rtExpiresAt time.Time
		var rtUsedAt, rtRevokedAt *time.Time

		err := tx.QueryRow(ctx, `SELECT id,grant_id,actor_id,client_id,scope,expires_at,used_at,revoked_at
			FROM oauth_refresh_token WHERE token_hash=$1 FOR UPDATE`, hash[:]).Scan(
			&rtID, &grantID, &actorID, &rtClientID, &rtScope, &rtExpiresAt, &rtUsedAt, &rtRevokedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "刷新令牌无效或已过期", Status: http.StatusBadRequest}
			return nil
		}
		if err != nil {
			return err
		}
		if rtClientID != client.ClientID {
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "刷新令牌不属于当前客户端", Status: http.StatusBadRequest}
			return nil
		}
		// Refresh token reuse detected -> revoke entire grant family and commit!
		if rtUsedAt != nil {
			if err := revokeGrantFamilyTx(ctx, tx, grantID); err != nil {
				return err
			}
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "检测到刷新令牌重放，已吊销该授权会话", Status: http.StatusBadRequest}
			return nil
		}
		now := s.now().UTC()
		if rtRevokedAt != nil || !rtExpiresAt.After(now) {
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "刷新令牌已撤销或已过期", Status: http.StatusBadRequest}
			return nil
		}
		if actorDisabled || actorID != lookupActorID {
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "账号或 Actor 已停用", Status: http.StatusBadRequest}
			return nil
		}

		var grantScope string
		var grantMFA bool
		var grantExpiresAt time.Time
		var grantRevokedAt *time.Time
		err = tx.QueryRow(ctx, `SELECT scope,mfa_verified,expires_at,revoked_at
			FROM oauth_grant WHERE id=$1 FOR UPDATE`, grantID).Scan(
			&grantScope, &grantMFA, &grantExpiresAt, &grantRevokedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) || grantRevokedAt != nil || !grantExpiresAt.After(now) {
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "授权会话已失效", Status: http.StatusBadRequest}
			return nil
		}
		if err != nil {
			return err
		}
		var mfaMismatch bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM local_account la JOIN actor a ON a.id=la.actor_id
			WHERE la.actor_id=$1 AND a.actor_type='human' AND la.totp_ciphertext<>'' AND NOT $2
		)`, actorID, grantMFA).Scan(&mfaMismatch); err != nil {
			return err
		}
		if mfaMismatch {
			if err := revokeGrantFamilyTx(ctx, tx, grantID); err != nil {
				return err
			}
			oauthErr = &OAuthError{Code: "invalid_grant", Description: "二次验证已启用，请重新登录", Status: http.StatusBadRequest}
			return nil
		}

		// Per RFC 6749 §6, scope may only be preserved or narrowed relative to
		// the refresh token's current scope (never re-escalated from grantScope).
		baseScope := rtScope
		if strings.TrimSpace(baseScope) == "" {
			baseScope = grantScope
		}
		grantedScopes := splitScopes(baseScope)
		effectiveScopes := grantedScopes
		if strings.TrimSpace(input.Scope) != "" {
			var scopeErr error
			effectiveScopes, scopeErr = validateRequestedScopes(grantedScopes, input.Scope)
			if scopeErr != nil {
				if oe, ok := scopeErr.(*OAuthError); ok {
					oauthErr = oe
					return nil
				}
				return scopeErr
			}
		}
		effectiveScope := strings.Join(effectiveScopes, " ")

		accessTTL, refreshTTL, err := s.oauthTokenTTLs(ctx, tx)
		if err != nil {
			return err
		}
		var actorType, displayName, wikiName string
		var wikiID, mainNamespaceID uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT a.actor_type,a.display_name,a.wiki_id,w.name,n.id
			FROM actor a
			JOIN wiki_site w ON w.id=a.wiki_id
			JOIN namespace n ON n.wiki_id=w.id AND n.namespace_key='main'
			WHERE a.id=$1 AND a.status='active'`, actorID).Scan(
			&actorType, &displayName, &wikiID, &wikiName, &mainNamespaceID,
		); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				oauthErr = &OAuthError{Code: "invalid_grant", Description: "账号或 Actor 已停用", Status: http.StatusBadRequest}
				return nil
			}
			return err
		}

		newRefresh, newRefreshExp, newRefreshID, err := s.mintRefreshTokenTx(
			ctx, tx, grantID, client.ClientID, actorID, effectiveScope, now, refreshTTL,
		)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE oauth_refresh_token
			SET used_at=$2,replaced_by_id=$3 WHERE id=$1`, rtID, now, newRefreshID); err != nil {
			return err
		}
		userAgent := sanitizeUserAgent(input.UserAgent)
		if userAgent != "" {
			if _, err := tx.Exec(ctx, `UPDATE oauth_grant
				SET last_seen_at=$2,expires_at=$3,user_agent=$4 WHERE id=$1`,
				grantID, now, newRefreshExp, userAgent); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE oauth_grant
				SET last_seen_at=$2,expires_at=$3 WHERE id=$1`,
				grantID, now, newRefreshExp); err != nil {
				return err
			}
		}
		accessToken, accessExp, err := s.mintAccessTokenTx(
			ctx, tx, grantID, client.ClientID, actorID, actorType, effectiveScope, grantMFA, now, accessTTL,
		)
		if err != nil {
			return err
		}
		result = OAuthTokenResult{
			OAuthTokens: OAuthTokens{
				GrantID:          grantID,
				TokenType:        "Bearer",
				AccessToken:      accessToken,
				ExpiresIn:        int64(accessTTL / time.Second),
				AccessExpiresAt:  accessExp,
				RefreshToken:     newRefresh,
				RefreshExpiresIn: int64(refreshTTL / time.Second),
				RefreshExpiresAt: newRefreshExp,
				Scope:            effectiveScope,
			},
			ActorID:         actorID,
			ActorType:       actorType,
			WikiID:          wikiID,
			WikiName:        wikiName,
			MainNamespaceID: mainNamespaceID,
			DisplayName:     displayName,
			ClientID:        client.ClientID,
		}
		return nil
	})
	if err != nil {
		return OAuthTokenResult{}, err
	}
	if oauthErr != nil {
		return OAuthTokenResult{}, oauthErr
	}
	return result, nil
}

// RevokeOAuthToken implements RFC 7009 token revocation.
func (s *Service) RevokeOAuthToken(ctx context.Context, input OAuthRevokeInput) error {
	var authenticatedClient *OAuthClient
	if strings.TrimSpace(input.ClientID) != "" {
		client, err := s.authenticateOAuthClient(ctx, input.ClientID, input.ClientSecret)
		if err != nil {
			return err
		}
		authenticatedClient = &client
	}
	token := strings.TrimSpace(input.Token)
	if token == "" {
		return nil
	}
	hash := tokenHash(token)

	return s.txm.InTx(ctx, func(tx pgx.Tx) error {
		checkRefresh := func() (bool, error) {
			var grantID uuid.UUID
			var clientID, clientType string
			err := tx.QueryRow(ctx, `SELECT rt.grant_id,rt.client_id,c.client_type
				FROM oauth_refresh_token rt
				JOIN oauth_client c ON c.client_id=rt.client_id
				WHERE rt.token_hash=$1`, hash[:]).Scan(&grantID, &clientID, &clientType)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if clientType == "confidential" && authenticatedClient == nil {
				return true, &OAuthError{Code: "invalid_client", Description: "机密客户端撤销令牌须提供客户端凭据", Status: http.StatusUnauthorized}
			}
			if authenticatedClient != nil && authenticatedClient.ClientID != clientID {
				return true, nil
			}
			return true, revokeGrantFamilyTx(ctx, tx, grantID)
		}
		checkAccess := func() (bool, error) {
			var accessID, grantID uuid.UUID
			var clientID, clientType string
			err := tx.QueryRow(ctx, `SELECT at.id,at.grant_id,at.client_id,c.client_type
				FROM oauth_access_token at
				JOIN oauth_client c ON c.client_id=at.client_id
				WHERE at.token_hash=$1`, hash[:]).Scan(&accessID, &grantID, &clientID, &clientType)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if clientType == "confidential" && authenticatedClient == nil {
				return true, &OAuthError{Code: "invalid_client", Description: "机密客户端撤销令牌须提供客户端凭据", Status: http.StatusUnauthorized}
			}
			if authenticatedClient != nil && authenticatedClient.ClientID != clientID {
				return true, nil
			}
			if input.RevokeGrant {
				return true, revokeGrantFamilyTx(ctx, tx, grantID)
			}
			_, err = tx.Exec(ctx, `UPDATE oauth_access_token SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1`, accessID)
			return true, err
		}

		// Per RFC 7009 §2.1, honor token_type_hint first and fall back to the
		// other token type if not found.
		if input.TokenTypeHint == "access_token" {
			if found, err := checkAccess(); found || err != nil {
				return err
			}
			_, err := checkRefresh()
			return err
		}
		if found, err := checkRefresh(); found || err != nil {
			return err
		}
		_, err := checkAccess()
		return err
	})
}

// RevokeGrant revokes a grant and all associated access/refresh tokens and WS tickets.
func (s *Service) RevokeGrant(ctx context.Context, grantID uuid.UUID) error {
	if grantID == uuid.Nil {
		return nil
	}
	return s.txm.InTx(ctx, func(tx pgx.Tx) error {
		return revokeGrantFamilyTx(ctx, tx, grantID)
	})
}

// IntrospectOAuthToken implements RFC 7662 token introspection.
func (s *Service) IntrospectOAuthToken(
	ctx context.Context,
	token string,
	clientID, clientSecret string,
	caller *Principal,
) (OAuthIntrospection, error) {
	var callerClientID string
	if strings.TrimSpace(clientID) != "" {
		client, err := s.authenticateOAuthClient(ctx, clientID, clientSecret)
		if err != nil {
			return OAuthIntrospection{}, err
		}
		callerClientID = client.ClientID
	} else if caller == nil || caller.ActorID == uuid.Nil {
		return OAuthIntrospection{}, ErrUnauthenticated
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return OAuthIntrospection{Active: false}, nil
	}
	// Access token path (JWT)
	if strings.Count(token, ".") == 2 {
		principal, err := s.ResolveAccessToken(ctx, token, uuid.Nil)
		if err != nil {
			if errors.Is(err, ErrUnauthenticated) {
				return OAuthIntrospection{Active: false}, nil
			}
			return OAuthIntrospection{}, err
		}
		if callerClientID != "" && principal.ClientID != callerClientID {
			return OAuthIntrospection{Active: false}, nil
		}
		if callerClientID == "" && caller != nil && principal.ActorID != caller.ActorID {
			return OAuthIntrospection{Active: false}, nil
		}
		claims, err := s.verifyAccessJWT(ctx, token)
		if err != nil {
			return OAuthIntrospection{Active: false}, nil
		}
		return OAuthIntrospection{
			Active:    true,
			Scope:     strings.Join(principal.Scopes, " "),
			ClientID:  principal.ClientID,
			Subject:   principal.ActorID.String(),
			TokenType: "Bearer",
			Exp:       claims.ExpiresAt,
			Iat:       claims.IssuedAt,
			JTI:       claims.JTI,
			ActorType: principal.ActorType,
			WikiID:    principal.WikiID.String(),
		}, nil
	}
	// Refresh token path (opaque)
	if strings.HasPrefix(token, oauthRefreshPrefix) {
		hash := tokenHash(token)
		var rtID, actorID uuid.UUID
		var rtClientID, scope, actorType string
		var wikiID uuid.UUID
		var createdAt, expiresAt time.Time
		err := s.pool.QueryRow(ctx, `SELECT rt.id,rt.actor_id,rt.client_id,rt.scope,rt.created_at,rt.expires_at,
			a.actor_type,a.wiki_id
			FROM oauth_refresh_token rt
			JOIN oauth_grant g ON g.id=rt.grant_id
			JOIN oauth_client c ON c.client_id=g.client_id
			JOIN actor a ON a.id=rt.actor_id
			LEFT JOIN local_account la ON la.actor_id=a.id
			WHERE rt.token_hash=$1
				AND rt.used_at IS NULL AND rt.revoked_at IS NULL AND rt.expires_at>now()
				AND g.revoked_at IS NULL AND g.expires_at>now()
				AND c.status='active' AND a.status='active'
				AND (la.id IS NULL OR la.status='active')
				AND (a.actor_type NOT IN ('ai','import') OR (
					starts_with(a.external_key,$2)
					AND EXISTS (SELECT 1 FROM local_account owner_account
						JOIN actor owner ON owner.id=owner_account.actor_id
						JOIN actor_role ar ON ar.actor_id=owner.id AND ar.wiki_id=a.wiki_id
						JOIN role r ON r.id=ar.role_id AND r.role_key='admin'
						WHERE owner_account.id=a.user_id AND owner_account.status='active'
							AND owner.status='active' AND owner.actor_type='human')
				))
				AND (a.actor_type<>'human' OR NOT EXISTS(
					SELECT 1 FROM local_account la2 WHERE la2.actor_id=rt.actor_id
						AND la2.totp_ciphertext<>'' AND NOT g.mfa_verified
				))`, hash[:], MachineActorKeyPrefix).Scan(
			&rtID, &actorID, &rtClientID, &scope, &createdAt, &expiresAt, &actorType, &wikiID,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return OAuthIntrospection{Active: false}, nil
		}
		if err != nil {
			return OAuthIntrospection{}, err
		}
		if callerClientID != "" && rtClientID != callerClientID {
			return OAuthIntrospection{Active: false}, nil
		}
		if callerClientID == "" && caller != nil && actorID != caller.ActorID {
			return OAuthIntrospection{Active: false}, nil
		}
		return OAuthIntrospection{
			Active:    true,
			Scope:     scope,
			ClientID:  rtClientID,
			Subject:   actorID.String(),
			TokenType: "refresh_token",
			Exp:       expiresAt.Unix(),
			Iat:       createdAt.Unix(),
			JTI:       rtID.String(),
			ActorType: actorType,
			WikiID:    wikiID.String(),
		}, nil
	}
	return OAuthIntrospection{Active: false}, nil
}

// CreateCollaborationTicket mints a single-use 30-second WebSocket upgrade ticket
// bound to the caller's active OAuth grant, Wiki, and Page.
func (s *Service) CreateCollaborationTicket(
	ctx context.Context,
	principal Principal,
	pageID uuid.UUID,
) (WSTicket, error) {
	if principal.ActorID == uuid.Nil || principal.WikiID == uuid.Nil || pageID == uuid.Nil {
		return WSTicket{}, ErrUnauthenticated
	}
	if principal.Method != MethodOAuth2 || principal.CredentialID == uuid.Nil {
		return WSTicket{}, ErrUnauthenticated
	}
	raw, err := randomToken(32)
	if err != nil {
		return WSTicket{}, err
	}
	ticket := oauthWSTicketPrefix + raw
	hash := tokenHash(ticket)
	now := s.now().UTC()
	expiresAt := now.Add(oauthWSTicketTTL)
	err = s.txm.InTx(ctx, func(tx pgx.Tx) error {
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM oauth_grant g
			JOIN oauth_client c ON c.client_id=g.client_id
			WHERE g.id=$1 AND g.actor_id=$2 AND g.revoked_at IS NULL AND g.expires_at>now()
				AND c.status='active'
		)`, principal.CredentialID, principal.ActorID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrUnauthenticated
		}
		_, err := tx.Exec(ctx, `INSERT INTO oauth_ws_ticket
			(ticket_hash,grant_id,actor_id,wiki_id,page_id,expires_at,created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			hash[:], principal.CredentialID, principal.ActorID, principal.WikiID, pageID, expiresAt, now,
		)
		return err
	})
	if err != nil {
		return WSTicket{}, err
	}
	return WSTicket{Ticket: ticket, ExpiresAt: expiresAt}, nil
}

// ConsumeCollaborationTicket atomically redeems a single-use WebSocket ticket
// and returns the live Principal scoped to the ticket's Wiki.
func (s *Service) ConsumeCollaborationTicket(
	ctx context.Context,
	ticket string,
	pageID uuid.UUID,
) (Principal, error) {
	ticket = strings.TrimSpace(ticket)
	if !strings.HasPrefix(ticket, oauthWSTicketPrefix) || len(ticket) > 256 || pageID == uuid.Nil {
		return Principal{}, ErrUnauthenticated
	}
	hash := tokenHash(ticket)
	var grantID, actorID, wikiID uuid.UUID
	var clientID, scope string
	var grantExp time.Time
	err := s.txm.InTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE oauth_ws_ticket t
			SET used_at=now()
			FROM oauth_grant g
			JOIN oauth_client c ON c.client_id=g.client_id
			JOIN actor a ON a.id=g.actor_id
			WHERE t.ticket_hash=$1 AND t.page_id=$2
				AND t.used_at IS NULL AND t.expires_at>now()
				AND g.id=t.grant_id AND g.revoked_at IS NULL AND g.expires_at>now()
				AND c.status='active'
				AND (a.actor_type<>'human' OR NOT EXISTS(
					SELECT 1 FROM local_account la WHERE la.actor_id=g.actor_id
						AND la.totp_ciphertext<>'' AND NOT g.mfa_verified
				))
			RETURNING t.grant_id,t.actor_id,t.wiki_id,g.client_id,g.scope,g.expires_at`,
			hash[:], pageID,
		).Scan(&grantID, &actorID, &wikiID, &clientID, &scope, &grantExp)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthenticated
		}
		return err
	})
	if err != nil {
		return Principal{}, err
	}
	principal, err := s.resolveActorPrincipal(ctx, actorID, wikiID, grantID, MethodOAuth2)
	if err != nil {
		return Principal{}, err
	}
	principal.ClientID = clientID
	principal.Scopes = splitScopes(scope)
	principal.GrantExpiresAt = &grantExp
	return principal, nil
}

// IsGrantActive reports whether an OAuth grant is still active and unrevoked.
func (s *Service) IsGrantActive(ctx context.Context, grantID uuid.UUID) (bool, error) {
	if grantID == uuid.Nil {
		return true, nil
	}
	var active bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM oauth_grant g
		JOIN oauth_client c ON c.client_id=g.client_id
		JOIN actor a ON a.id=g.actor_id
		LEFT JOIN local_account la ON la.actor_id=a.id
		WHERE g.id=$1 AND g.revoked_at IS NULL AND g.expires_at>now()
			AND c.status='active' AND a.status='active'
			AND (la.id IS NULL OR la.status='active')
			AND (a.actor_type NOT IN ('ai','import') OR (
				starts_with(a.external_key,$2)
				AND EXISTS (SELECT 1 FROM local_account owner_account
					JOIN actor owner ON owner.id=owner_account.actor_id
					JOIN actor_role ar ON ar.actor_id=owner.id AND ar.wiki_id=a.wiki_id
					JOIN role r ON r.id=ar.role_id AND r.role_key='admin'
					WHERE owner_account.id=a.user_id AND owner_account.status='active'
						AND owner.status='active' AND owner.actor_type='human')
			))
			AND (a.actor_type<>'human' OR NOT EXISTS(
				SELECT 1 FROM local_account la2 WHERE la2.actor_id=g.actor_id
					AND la2.totp_ciphertext<>'' AND NOT g.mfa_verified
			))
	)`, grantID, MachineActorKeyPrefix).Scan(&active)
	return active, err
}

// ---- System Admin OAuth Client Management ----

func (s *Service) ListOAuthClients(ctx context.Context, principal Principal) ([]OAuthClient, error) {
	if err := s.requireSystemAdmin(ctx, principal); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT
		client_id,name,description,client_type,secret_prefix,
		redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,
		created_at,updated_at
		FROM oauth_client
		ORDER BY is_first_party DESC,created_at ASC,client_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("auth: list oauth clients: %w", err)
	}
	defer rows.Close()
	items := make([]OAuthClient, 0)
	for rows.Next() {
		client, err := scanOAuthClient(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, client)
	}
	return items, rows.Err()
}

func (s *Service) CreateOAuthClient(
	ctx context.Context,
	principal Principal,
	input CreateOAuthClientInput,
) (OAuthClientWithSecret, error) {
	if err := s.requireSystemAdmin(ctx, principal); err != nil {
		return OAuthClientWithSecret{}, err
	}
	clientID := strings.ToLower(strings.TrimSpace(input.ClientID))
	if clientID == "" {
		suffix, err := randomToken(12)
		if err != nil {
			return OAuthClientWithSecret{}, err
		}
		clientID = "app_" + strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(suffix, "-", ""), "_", ""))
		if len(clientID) > 32 {
			clientID = clientID[:32]
		}
	}
	if !oauthClientIDPattern.MatchString(clientID) {
		return OAuthClientWithSecret{}, &ValidationError{
			Field: "client_id", Message: "client_id 须为 3–64 位小写字母、数字、下划线或连字符",
		}
	}
	name, desc, clientType, redirectURIs, scopes, grants, err := validateOAuthClientFields(
		input.Name, input.Description, input.ClientType, input.RedirectURIs, input.AllowedScopes, input.AllowedGrants,
	)
	if err != nil {
		return OAuthClientWithSecret{}, err
	}
	var plaintextSecret, secretPrefix string
	var secretHash []byte
	if clientType == "confidential" {
		raw, err := randomToken(32)
		if err != nil {
			return OAuthClientWithSecret{}, err
		}
		plaintextSecret = oauthClientSecretPrefix + raw
		sum := tokenHash(plaintextSecret)
		secretHash = sum[:]
		secretPrefix = redactedTokenPrefix(plaintextSecret)
	}

	var created OAuthClient
	err = s.securityTx(ctx, func(tx pgx.Tx) error {
		account, err := s.securityAccountForPrincipal(ctx, tx, principal)
		if err != nil {
			return err
		}
		if !account.SystemAdmin {
			return ErrSecurityForbidden
		}
		if err := s.securityProof(ctx, tx, &account, input.Password, input.Code, true); err != nil {
			return err
		}
		row := tx.QueryRow(ctx, `INSERT INTO oauth_client
			(client_id,name,description,client_type,secret_hash,secret_prefix,
			 redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,false,'active',$10)
			RETURNING client_id,name,description,client_type,secret_prefix,
				redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,
				created_at,updated_at`,
			clientID, name, desc, clientType, secretHash, secretPrefix,
			redirectURIs, scopes, grants, principal.ActorID,
		)
		created, err = scanOAuthClient(row)
		if err != nil {
			return err
		}
		return s.securityAudit(ctx, tx, principal.ActorID, principal.ActorID, securityOAuthClientCreated)
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return OAuthClientWithSecret{}, ErrOAuthClientExists
		}
		return OAuthClientWithSecret{}, err
	}
	return OAuthClientWithSecret{Client: created, ClientSecret: plaintextSecret}, nil
}

func (s *Service) UpdateOAuthClient(
	ctx context.Context,
	principal Principal,
	clientID string,
	input UpdateOAuthClientInput,
) (OAuthClient, error) {
	if err := s.requireSystemAdmin(ctx, principal); err != nil {
		return OAuthClient{}, err
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return OAuthClient{}, ErrOAuthClientNotFound
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "disabled" {
		return OAuthClient{}, &ValidationError{Field: "status", Message: "状态必须为 active 或 disabled"}
	}
	name, desc, _, redirectURIs, scopes, grants, err := validateOAuthClientFields(
		input.Name, input.Description, "public", input.RedirectURIs, input.AllowedScopes, input.AllowedGrants,
	)
	if err != nil {
		return OAuthClient{}, err
	}
	var updated OAuthClient
	err = s.securityTx(ctx, func(tx pgx.Tx) error {
		account, err := s.securityAccountForPrincipal(ctx, tx, principal)
		if err != nil {
			return err
		}
		if !account.SystemAdmin {
			return ErrSecurityForbidden
		}
		if err := s.securityProof(ctx, tx, &account, input.Password, input.Code, true); err != nil {
			return err
		}
		var isFirstParty bool
		if err := tx.QueryRow(ctx, `SELECT is_first_party FROM oauth_client WHERE client_id=$1 FOR UPDATE`, clientID).Scan(&isFirstParty); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrOAuthClientNotFound
			}
			return err
		}
		if isFirstParty {
			return ErrOAuthClientProtected
		}
		row := tx.QueryRow(ctx, `UPDATE oauth_client
			SET name=$2,description=$3,redirect_uris=$4,allowed_scopes=$5,
			    allowed_grants=$6,status=$7,updated_at=now()
			WHERE client_id=$1
			RETURNING client_id,name,description,client_type,secret_prefix,
				redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,
				created_at,updated_at`,
			clientID, name, desc, redirectURIs, scopes, grants, status,
		)
		updated, err = scanOAuthClient(row)
		if err != nil {
			return err
		}
		if status == "disabled" {
			if err := revokeClientCredentialsTx(ctx, tx, clientID); err != nil {
				return err
			}
		}
		return s.securityAudit(ctx, tx, principal.ActorID, principal.ActorID, securityOAuthClientUpdated)
	})
	return updated, err
}

func (s *Service) RotateOAuthClientSecret(
	ctx context.Context,
	principal Principal,
	clientID, password, code string,
) (OAuthClientWithSecret, error) {
	if err := s.requireSystemAdmin(ctx, principal); err != nil {
		return OAuthClientWithSecret{}, err
	}
	raw, err := randomToken(32)
	if err != nil {
		return OAuthClientWithSecret{}, err
	}
	plaintextSecret := oauthClientSecretPrefix + raw
	sum := tokenHash(plaintextSecret)
	secretPrefix := redactedTokenPrefix(plaintextSecret)

	var updated OAuthClient
	err = s.securityTx(ctx, func(tx pgx.Tx) error {
		account, err := s.securityAccountForPrincipal(ctx, tx, principal)
		if err != nil {
			return err
		}
		if !account.SystemAdmin {
			return ErrSecurityForbidden
		}
		if err := s.securityProof(ctx, tx, &account, password, code, true); err != nil {
			return err
		}
		var clientType string
		var isFirstParty bool
		if err := tx.QueryRow(ctx, `SELECT client_type,is_first_party FROM oauth_client WHERE client_id=$1 FOR UPDATE`, clientID).Scan(&clientType, &isFirstParty); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrOAuthClientNotFound
			}
			return err
		}
		if isFirstParty {
			return ErrOAuthClientProtected
		}
		if clientType != "confidential" {
			return &ValidationError{Field: "client_type", Message: "公开客户端没有 client_secret"}
		}
		row := tx.QueryRow(ctx, `UPDATE oauth_client
			SET secret_hash=$2,secret_prefix=$3,updated_at=now()
			WHERE client_id=$1
			RETURNING client_id,name,description,client_type,secret_prefix,
				redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,
				created_at,updated_at`,
			clientID, sum[:], secretPrefix,
		)
		updated, err = scanOAuthClient(row)
		if err != nil {
			return err
		}
		return s.securityAudit(ctx, tx, principal.ActorID, principal.ActorID, securityOAuthClientSecretRotated)
	})
	if err != nil {
		return OAuthClientWithSecret{}, err
	}
	return OAuthClientWithSecret{Client: updated, ClientSecret: plaintextSecret}, nil
}

func (s *Service) DeleteOAuthClient(
	ctx context.Context,
	principal Principal,
	clientID, password, code string,
) error {
	if err := s.requireSystemAdmin(ctx, principal); err != nil {
		return err
	}
	return s.securityTx(ctx, func(tx pgx.Tx) error {
		account, err := s.securityAccountForPrincipal(ctx, tx, principal)
		if err != nil {
			return err
		}
		if !account.SystemAdmin {
			return ErrSecurityForbidden
		}
		if err := s.securityProof(ctx, tx, &account, password, code, true); err != nil {
			return err
		}
		var isFirstParty bool
		if err := tx.QueryRow(ctx, `SELECT is_first_party FROM oauth_client WHERE client_id=$1 FOR UPDATE`, clientID).Scan(&isFirstParty); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrOAuthClientNotFound
			}
			return err
		}
		if isFirstParty {
			return ErrOAuthClientProtected
		}
		if _, err := tx.Exec(ctx, `DELETE FROM oauth_client WHERE client_id=$1`, clientID); err != nil {
			return err
		}
		return s.securityAudit(ctx, tx, principal.ActorID, principal.ActorID, securityOAuthClientDeleted)
	})
}

// ---- Helpers ----

func (s *Service) loadActiveOAuthClient(ctx context.Context, querier db.Querier, clientID string) (OAuthClient, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return OAuthClient{}, &OAuthError{
			Code: "invalid_client", Description: "缺少 client_id", Status: http.StatusUnauthorized,
		}
	}
	row := querier.QueryRow(ctx, `SELECT
		client_id,name,description,client_type,secret_prefix,
		redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,
		created_at,updated_at
		FROM oauth_client WHERE client_id=$1`, clientID)
	client, err := scanOAuthClient(row)
	if errors.Is(err, pgx.ErrNoRows) || client.Status != "active" {
		return OAuthClient{}, &OAuthError{
			Code: "invalid_client", Description: "客户端不存在或已停用", Status: http.StatusUnauthorized,
		}
	}
	if err != nil {
		return OAuthClient{}, err
	}
	return client, nil
}

func (s *Service) authenticateOAuthClient(ctx context.Context, clientID, clientSecret string) (OAuthClient, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return OAuthClient{}, &OAuthError{
			Code: "invalid_client", Description: "缺少 client_id", Status: http.StatusUnauthorized,
		}
	}
	var client OAuthClient
	var secretHash []byte
	err := s.pool.QueryRow(ctx, `SELECT
		client_id,name,description,client_type,secret_hash,secret_prefix,
		redirect_uris,allowed_scopes,allowed_grants,is_first_party,status,
		created_at,updated_at
		FROM oauth_client WHERE client_id=$1`, clientID).Scan(
		&client.ClientID, &client.Name, &client.Description, &client.ClientType,
		&secretHash, &client.SecretPrefix, &client.RedirectURIs,
		&client.AllowedScopes, &client.AllowedGrants, &client.IsFirstParty,
		&client.Status, &client.CreatedAt, &client.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) || client.Status != "active" {
		return OAuthClient{}, &OAuthError{
			Code: "invalid_client", Description: "客户端认证失败", Status: http.StatusUnauthorized,
		}
	}
	if err != nil {
		return OAuthClient{}, err
	}
	if client.ClientType == "confidential" {
		if strings.TrimSpace(clientSecret) == "" || len(secretHash) != sha256.Size {
			return OAuthClient{}, &OAuthError{
				Code: "invalid_client", Description: "客户端密钥校验失败", Status: http.StatusUnauthorized,
			}
		}
		sum := tokenHash(strings.TrimSpace(clientSecret))
		if subtle.ConstantTimeCompare(secretHash, sum[:]) != 1 {
			return OAuthClient{}, &OAuthError{
				Code: "invalid_client", Description: "客户端密钥校验失败", Status: http.StatusUnauthorized,
			}
		}
	}
	normalizeOAuthClientSlices(&client)
	return client, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanOAuthClient(row rowScanner) (OAuthClient, error) {
	var client OAuthClient
	err := row.Scan(
		&client.ClientID, &client.Name, &client.Description, &client.ClientType,
		&client.SecretPrefix, &client.RedirectURIs, &client.AllowedScopes,
		&client.AllowedGrants, &client.IsFirstParty, &client.Status,
		&client.CreatedAt, &client.UpdatedAt,
	)
	if err != nil {
		return OAuthClient{}, err
	}
	normalizeOAuthClientSlices(&client)
	return client, nil
}

func normalizeOAuthClientSlices(client *OAuthClient) {
	if client.RedirectURIs == nil {
		client.RedirectURIs = []string{}
	}
	if client.AllowedScopes == nil {
		client.AllowedScopes = []string{}
	}
	if client.AllowedGrants == nil {
		client.AllowedGrants = []string{}
	}
}

func validateOAuthClientFields(
	rawName, rawDesc, rawType string,
	rawRedirects, rawScopes, rawGrants []string,
) (name, desc, clientType string, redirects, scopes, grants []string, err error) {
	name = strings.TrimSpace(rawName)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return "", "", "", nil, nil, nil, &ValidationError{
			Field: "name", Message: "客户端名称须为 1–120 个字符",
		}
	}
	desc = strings.TrimSpace(rawDesc)
	if utf8.RuneCountInString(desc) > 500 {
		return "", "", "", nil, nil, nil, &ValidationError{
			Field: "description", Message: "客户端描述不得超过 500 个字符",
		}
	}
	clientType = strings.TrimSpace(rawType)
	if clientType != "public" && clientType != "confidential" {
		return "", "", "", nil, nil, nil, &ValidationError{
			Field: "client_type", Message: "客户端类型必须为 public 或 confidential",
		}
	}
	if len(rawRedirects) == 0 || len(rawRedirects) > 20 {
		return "", "", "", nil, nil, nil, &ValidationError{
			Field: "redirect_uris", Message: "请提供 1–20 个有效回调地址",
		}
	}
	seenRedirect := make(map[string]struct{}, len(rawRedirects))
	redirects = make([]string, 0, len(rawRedirects))
	for _, uri := range rawRedirects {
		uri = strings.TrimSpace(uri)
		if !isValidRedirectURI(uri) {
			return "", "", "", nil, nil, nil, &ValidationError{
				Field: "redirect_uris", Message: "回调地址必须为 HTTPS、本机回环 HTTP 或 urn:ietf:wg:oauth:2.0:oob，且不含 fragment",
			}
		}
		if _, dup := seenRedirect[uri]; !dup {
			seenRedirect[uri] = struct{}{}
			redirects = append(redirects, uri)
		}
	}
	if len(rawScopes) == 0 {
		rawScopes = []string{ScopeWikiRead}
	}
	scopes = make([]string, 0, len(rawScopes))
	for _, scope := range rawScopes {
		scope = strings.TrimSpace(scope)
		if !slices.Contains(ThirdPartyOAuthScopes, scope) {
			return "", "", "", nil, nil, nil, &ValidationError{
				Field: "allowed_scopes", Message: "第三方客户端仅允许申请 wiki:read 与 wiki:write",
			}
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	if len(rawGrants) == 0 {
		rawGrants = []string{"authorization_code", "refresh_token"}
	}
	grants = make([]string, 0, len(rawGrants))
	for _, grant := range rawGrants {
		grant = strings.TrimSpace(grant)
		if grant != "authorization_code" && grant != "refresh_token" {
			return "", "", "", nil, nil, nil, &ValidationError{
				Field: "allowed_grants", Message: "仅支持 authorization_code 与 refresh_token 授权模式",
			}
		}
		if !slices.Contains(grants, grant) {
			grants = append(grants, grant)
		}
	}
	if !slices.Contains(grants, "authorization_code") {
		return "", "", "", nil, nil, nil, &ValidationError{
			Field: "allowed_grants", Message: "客户端必须包含 authorization_code 授权模式",
		}
	}
	return name, desc, clientType, redirects, scopes, grants, nil
}

func isValidRedirectURI(raw string) bool {
	if raw == "" || len(raw) > 2048 {
		return false
	}
	if raw == OAuthOOBRedirectURI {
		return true
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	return parsed.Scheme == "http" && loopbackHost(parsed.Hostname())
}

func matchRedirectURI(registered []string, candidate string) bool {
	if !isValidRedirectURI(candidate) {
		return false
	}
	if slices.Contains(registered, candidate) {
		return true
	}
	// RFC 8252 §7.3: loopback redirect URIs without an explicit port match any ephemeral port.
	candURL, err := url.Parse(candidate)
	if err != nil || candURL.Scheme != "http" || !loopbackHost(candURL.Hostname()) || candURL.RawQuery != "" || candURL.Fragment != "" {
		return false
	}
	for _, item := range registered {
		regURL, regErr := url.Parse(item)
		if regErr != nil || regURL.Scheme != "http" || regURL.Port() != "" || !loopbackHost(regURL.Hostname()) {
			continue
		}
		if strings.EqualFold(regURL.Hostname(), candURL.Hostname()) && regURL.Path == candURL.Path {
			return true
		}
	}
	return false
}

func validatePKCEChallenge(client OAuthClient, redirectURI, challenge, method string) error {
	challenge = strings.TrimSpace(challenge)
	method = strings.TrimSpace(method)
	if challenge == "" {
		if client.ClientID == OAuthClientCLI && redirectURI == OAuthOOBRedirectURI {
			return nil
		}
		return &OAuthError{
			Code: "invalid_request", Description: "必须提供 PKCE code_challenge（S256）", Status: http.StatusBadRequest,
		}
	}
	if method != "S256" {
		return &OAuthError{
			Code: "invalid_request", Description: "仅支持 PKCE code_challenge_method=S256", Status: http.StatusBadRequest,
		}
	}
	if len(challenge) < 43 || len(challenge) > 128 {
		return &OAuthError{
			Code: "invalid_request", Description: "PKCE code_challenge 格式非法", Status: http.StatusBadRequest,
		}
	}
	return nil
}

func verifyPKCES256(verifier, expectedChallenge string) bool {
	verifier = strings.TrimSpace(verifier)
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(expectedChallenge)) == 1
}

func validateRequestedScopes(allowed []string, raw string) ([]string, error) {
	requested := splitScopes(raw)
	if len(requested) == 0 {
		if len(allowed) == 0 {
			return nil, &OAuthError{Code: "invalid_scope", Description: "未配置可用权限范围", Status: http.StatusBadRequest}
		}
		return append([]string(nil), allowed...), nil
	}
	result := make([]string, 0, len(requested))
	for _, scope := range requested {
		if !slices.Contains(allowed, scope) {
			return nil, &OAuthError{
				Code: "invalid_scope", Description: "请求的 scope 超出客户端允许范围: " + scope, Status: http.StatusBadRequest,
			}
		}
		if !slices.Contains(result, scope) {
			result = append(result, scope)
		}
	}
	return result, nil
}

func splitScopes(raw string) []string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if !slices.Contains(out, field) {
			out = append(out, field)
		}
	}
	return out
}

func appendQueryParams(rawURI string, params map[string]string) (string, error) {
	parsed, err := url.Parse(rawURI)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	for key, value := range params {
		if value == "" {
			continue
		}
		query.Set(key, value)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func revokeGrantFamilyTx(ctx context.Context, tx pgx.Tx, grantID uuid.UUID) error {
	for _, statement := range []string{
		`UPDATE oauth_grant SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1`,
		`UPDATE oauth_access_token SET revoked_at=COALESCE(revoked_at,now()) WHERE grant_id=$1 AND revoked_at IS NULL`,
		`UPDATE oauth_refresh_token SET revoked_at=COALESCE(revoked_at,now()) WHERE grant_id=$1 AND revoked_at IS NULL`,
		`UPDATE oauth_ws_ticket SET used_at=COALESCE(used_at,now()) WHERE grant_id=$1 AND used_at IS NULL`,
	} {
		if _, err := tx.Exec(ctx, statement, grantID); err != nil {
			return err
		}
	}
	return nil
}

func revokeClientCredentialsTx(ctx context.Context, tx pgx.Tx, clientID string) error {
	for _, statement := range []string{
		`UPDATE oauth_grant SET revoked_at=COALESCE(revoked_at,now()) WHERE client_id=$1 AND revoked_at IS NULL`,
		`UPDATE oauth_access_token SET revoked_at=COALESCE(revoked_at,now()) WHERE client_id=$1 AND revoked_at IS NULL`,
		`UPDATE oauth_refresh_token SET revoked_at=COALESCE(revoked_at,now()) WHERE client_id=$1 AND revoked_at IS NULL`,
		`UPDATE oauth_authorization_code SET used_at=COALESCE(used_at,now()) WHERE client_id=$1 AND used_at IS NULL`,
	} {
		if _, err := tx.Exec(ctx, statement, clientID); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeUserAgent(userAgent string) string {
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}
	return strings.ToValidUTF8(strings.TrimSpace(userAgent), "")
}

func redactedTokenPrefix(token string) string {
	if len(token) <= 16 {
		return token
	}
	return token[:16]
}
