package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	authdomain "github.com/anby/wiki/backend/internal/auth"
	"github.com/anby/wiki/backend/internal/platform/httpx"
)

// AuthAPI exposes local-account registration, password/MFA login, OAuth 2.0
// Authorization Server endpoints, account security, and system settings.
type AuthAPI struct {
	service             *authdomain.Service
	registrationEnabled bool
	trustedProxies      map[string]struct{}
}

func NewAuthAPI(service *authdomain.Service, registrationEnabled bool) *AuthAPI {
	return &AuthAPI{
		service:             service,
		registrationEnabled: registrationEnabled,
	}
}

func (a *AuthAPI) WithTrustedProxies(proxies map[string]struct{}) *AuthAPI {
	a.trustedProxies = proxies
	return a
}

type registerRequest struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

type loginRequest struct {
	Identifier string `json:"identifier"`
	Password   string `json:"password"`
}

type logoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type updateAccountProfileRequest struct {
	DefaultLanguage string `json:"default_language"`
	Email           string `json:"email"`
	DisplayName     string `json:"display_name"`
	WikiName        string `json:"wiki_name"`
}

type accountProfileResponse struct {
	DefaultLanguage string    `json:"default_language"`
	ActorID         string    `json:"actor_id"`
	WikiID          string    `json:"wiki_id"`
	Username        string    `json:"username"`
	Email           string    `json:"email"`
	DisplayName     string    `json:"display_name"`
	WikiName        string    `json:"wiki_name"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type authSessionResponse struct {
	ActorID         string               `json:"actor_id"`
	WikiID          string               `json:"wiki_id"`
	HomeWikiID      string               `json:"home_wiki_id"`
	WikiName        string               `json:"wiki_name"`
	MainNamespaceID string               `json:"main_namespace_id"`
	ActorType       string               `json:"actor_type"`
	DisplayName     string               `json:"display_name"`
	Method          string               `json:"method"`
	ClientID        string               `json:"client_id"`
	Scopes          []string             `json:"scopes"`
	GrantID         string               `json:"grant_id,omitempty"`
	AccessExpiresAt *time.Time           `json:"access_expires_at,omitempty"`
	GrantExpiresAt  *time.Time           `json:"grant_expires_at,omitempty"`
	Wikis           []authWikiMembership `json:"wikis"`
	SystemAdmin     bool                 `json:"system_admin"`
}

type authWikiMembership struct {
	WikiID          string   `json:"wiki_id"`
	WikiName        string   `json:"wiki_name"`
	MainNamespaceID string   `json:"main_namespace_id"`
	Roles           []string `json:"roles"`
}

func (a *AuthAPI) register(w http.ResponseWriter, r *http.Request) {
	enabled, err := a.service.RegistrationEnabled(r.Context(), a.registrationEnabled)
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法读取注册设置")
		return
	}
	if !enabled {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "账号注册已关闭")
		return
	}
	var payload registerRequest
	if !decodeAuthJSON(w, r, &payload) {
		return
	}
	session, err := a.service.Register(r.Context(), authdomain.RegisterInput{
		Username:    payload.Username,
		Email:       payload.Email,
		Password:    payload.Password,
		DisplayName: payload.DisplayName,
	})
	var validationErr *authdomain.ValidationError
	switch {
	case errors.As(err, &validationErr):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeValidationFailed, validationErr.Message)
		return
	case errors.Is(err, authdomain.ErrAccountExists):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "用户名或邮箱已被使用")
		return
	case err != nil:
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法创建账号")
		return
	}
	if !a.recordGrantDevice(w, r, session.GrantID) {
		return
	}
	writeAuthResult(w, http.StatusCreated, session)
}

func (a *AuthAPI) login(w http.ResponseWriter, r *http.Request) {
	var payload loginRequest
	if !decodeAuthJSON(w, r, &payload) {
		return
	}
	session, err := a.service.Login(r.Context(), authdomain.LoginInput{
		Identifier: payload.Identifier,
		Password:   payload.Password,
	})
	if errors.Is(err, authdomain.ErrInvalidCredentials) {
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "账号或密码错误")
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法创建会话")
		return
	}
	if session.MFAChallenge != "" {
		writeAuthResult(w, http.StatusOK, session)
		return
	}
	if !a.recordGrantDevice(w, r, session.GrantID) {
		return
	}
	writeAuthResult(w, http.StatusOK, session)
}

func (a *AuthAPI) getAccountProfile(w http.ResponseWriter, r *http.Request) {
	actorID, ok := actorIDFrom(w, r)
	if !ok {
		return
	}
	profile, err := a.service.GetProfile(r.Context(), actorID, wikiIDFromRequest(r))
	if err != nil {
		accountProfileError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toAccountProfileResponse(profile))
}

func (a *AuthAPI) updateAccountProfile(w http.ResponseWriter, r *http.Request) {
	actorID, ok := actorIDFrom(w, r)
	if !ok {
		return
	}
	var payload updateAccountProfileRequest
	if !decodeAuthJSON(w, r, &payload) {
		return
	}
	profile, err := a.service.UpdateProfile(r.Context(), authdomain.UpdateProfileInput{
		ActorID: actorID, WikiID: wikiIDFromRequest(r),
		DefaultLanguage: payload.DefaultLanguage, Email: payload.Email, DisplayName: payload.DisplayName, WikiName: payload.WikiName,
	})
	if err != nil {
		accountProfileError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toAccountProfileResponse(profile))
}

func (a *AuthAPI) session(w http.ResponseWriter, r *http.Request) {
	principal, ok := authdomain.PrincipalFrom(r.Context())
	if !ok {
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "需要登录")
		return
	}
	memberships, err := a.service.ListWikiMemberships(
		r.Context(), principal.ActorID,
	)
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法读取 Wiki 列表")
		return
	}
	admin, err := a.service.IsSystemAdmin(r.Context(), principal.ActorID)
	if err != nil {
		securityError(w, r, err)
		return
	}
	response := toAuthSessionResponse(principal, memberships)
	response.SystemAdmin = admin
	httpx.WriteJSON(w, http.StatusOK, response)
}

func (a *AuthAPI) logout(w http.ResponseWriter, r *http.Request) {
	if bearer := bearerTokenFromHeader(r); bearer != "" {
		if err := a.service.RevokeOAuthToken(r.Context(), authdomain.OAuthRevokeInput{
			Token:       bearer,
			RevokeGrant: true,
		}); err != nil {
			httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法退出登录")
			return
		}
	}
	if r.Body != nil {
		var payload logoutRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil && !errors.Is(err, io.EOF) {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeValidationFailed, "请求体无效")
			return
		}
		if strings.TrimSpace(payload.RefreshToken) != "" {
			if err := a.service.RevokeOAuthToken(r.Context(), authdomain.OAuthRevokeInput{
				Token:         payload.RefreshToken,
				TokenTypeHint: "refresh_token",
				RevokeGrant:   true,
			}); err != nil {
				httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法退出登录")
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func bearerTokenFromHeader(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if raw == "" {
		return ""
	}
	scheme, token, found := strings.Cut(raw, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func toAccountProfileResponse(profile authdomain.Profile) accountProfileResponse {
	return accountProfileResponse{
		ActorID: profile.ActorID.String(), WikiID: profile.WikiID.String(),
		DefaultLanguage: profile.DefaultLanguage, Username: profile.Username, Email: profile.Email,
		DisplayName: profile.DisplayName, WikiName: profile.WikiName,
		CreatedAt: profile.CreatedAt, UpdatedAt: profile.UpdatedAt,
	}
}

func toAuthSessionResponse(
	principal authdomain.Principal,
	memberships []authdomain.WikiMembership,
) authSessionResponse {
	wikis := make([]authWikiMembership, len(memberships))
	for index := range memberships {
		wikis[index] = authWikiMembership{
			WikiID:          memberships[index].WikiID.String(),
			WikiName:        memberships[index].WikiName,
			MainNamespaceID: memberships[index].MainNamespaceID.String(),
			Roles:           memberships[index].Roles,
		}
	}
	scopes := append([]string(nil), principal.Scopes...)
	if scopes == nil {
		scopes = []string{}
	}
	grantID := ""
	if principal.CredentialID.String() != "00000000-0000-0000-0000-000000000000" {
		grantID = principal.CredentialID.String()
	}
	return authSessionResponse{
		ActorID: principal.ActorID.String(), WikiID: principal.WikiID.String(),
		HomeWikiID: principal.HomeWikiID.String(),
		WikiName:   principal.WikiName, MainNamespaceID: principal.MainNamespaceID.String(),
		ActorType: principal.ActorType, DisplayName: principal.DisplayName,
		Method: principal.Method, ClientID: principal.ClientID, Scopes: scopes,
		GrantID: grantID, AccessExpiresAt: principal.AccessExpiresAt,
		GrantExpiresAt: principal.GrantExpiresAt, Wikis: wikis,
	}
}

func accountProfileError(w http.ResponseWriter, r *http.Request, err error) {
	var validationErr *authdomain.ValidationError
	switch {
	case errors.As(err, &validationErr):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeValidationFailed, validationErr.Message)
	case errors.Is(err, authdomain.ErrAccountExists):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "邮箱已被使用")
	case errors.Is(err, authdomain.ErrAccountNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "账号资料不存在")
	default:
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法处理账号资料")
	}
}

func decodeAuthJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeValidationFailed, "请求体无效")
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeValidationFailed, "请求体无效")
		return false
	}
	return true
}

func writeAuthResult(w http.ResponseWriter, status int, session authdomain.Session) {
	payload := map[string]any{
		"actor_id":          session.ActorID.String(),
		"wiki_id":           session.WikiID.String(),
		"wiki_name":         session.WikiName,
		"main_namespace_id": session.MainNamespaceID.String(),
		"display_name":      session.DisplayName,
		"mfa_required":      session.MFAChallenge != "",
		"challenge_token":   session.MFAChallenge,
	}
	if session.AccessToken != "" {
		payload["token_type"] = session.TokenType
		payload["access_token"] = session.AccessToken
		payload["expires_in"] = session.ExpiresIn
		payload["scope"] = session.Scope
		if session.RefreshToken != "" {
			payload["refresh_token"] = session.RefreshToken
			payload["refresh_expires_in"] = session.RefreshExpiresIn
		}
	}
	httpx.WriteJSON(w, status, payload)
}

func (a *AuthAPI) recordGrantDevice(w http.ResponseWriter, r *http.Request, grantID uuid.UUID) bool {
	if err := a.service.RecordSessionDevice(r.Context(), grantID, r.UserAgent()); err != nil {
		_ = a.service.RevokeGrant(r.Context(), grantID)
		securityError(w, r, err)
		return false
	}
	return true
}
