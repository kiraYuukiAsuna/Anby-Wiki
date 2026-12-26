package main

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	authdomain "github.com/anby/wiki/backend/internal/auth"
	"github.com/anby/wiki/backend/internal/platform/httpx"
)

type oauthTokenRequest struct {
	GrantType    string `json:"grant_type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Code         string `json:"code"`
	RedirectURI  string `json:"redirect_uri"`
	CodeVerifier string `json:"code_verifier"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

type oauthRevokeRequest struct {
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	Token         string `json:"token"`
	TokenTypeHint string `json:"token_type_hint"`
}

type oauthIntrospectRequest struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Token        string `json:"token"`
}

type oauthClientReauthRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// oauthServerMetadata serves RFC 8414 Authorization Server Metadata.
func (a *AuthAPI) oauthServerMetadata(w http.ResponseWriter, r *http.Request) {
	origin := requestExternalOrigin(r, a.trustedProxies)
	w.Header().Set("Vary", "Host")
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"issuer":                                origin,
		"authorization_endpoint":                origin + "/oauth/authorize",
		"token_endpoint":                        origin + "/oauth/token",
		"revocation_endpoint":                   origin + "/oauth/revoke",
		"introspection_endpoint":                origin + "/oauth/introspect",
		"jwks_uri":                              origin + "/.well-known/jwks.json",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
		"revocation_endpoint_auth_methods_supported": []string{
			"none", "client_secret_basic", "client_secret_post",
		},
		"introspection_endpoint_auth_methods_supported": []string{
			"client_secret_basic", "client_secret_post",
		},
		"scopes_supported": authdomain.AllOAuthScopes,
	})
}

// oauthJWKS serves RFC 7517 public ES256 verification keys.
func (a *AuthAPI) oauthJWKS(w http.ResponseWriter, r *http.Request) {
	jwks, err := a.service.PublicJWKS(r.Context())
	if err != nil {
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeInternal, "签名密钥暂不可用")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, jwks)
}

func (a *AuthAPI) inspectOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	prompt, err := a.service.InspectOAuthAuthorize(r.Context(), principal, authdomain.OAuthAuthorizeQuery{
		ClientID:            q.Get("client_id"),
		RedirectURI:         q.Get("redirect_uri"),
		ResponseType:        q.Get("response_type"),
		Scope:               q.Get("scope"),
		State:               q.Get("state"),
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
	})
	if err != nil {
		writeOAuthOrSecurityError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, prompt)
}

func (a *AuthAPI) decideOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	var input authdomain.OAuthAuthorizeDecision
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	result, err := a.service.DecideOAuthAuthorize(r.Context(), principal, input)
	if err != nil {
		writeOAuthOrSecurityError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

// oauthToken implements RFC 6749 §5.1 / §5.2 token issuance and refresh.
func (a *AuthAPI) oauthToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	var req oauthTokenRequest
	if !decodeOAuthTokenRequest(w, r, &req) {
		return
	}
	if basicID, basicSecret, ok := r.BasicAuth(); ok {
		if req.ClientID == "" {
			req.ClientID = basicID
		}
		if req.ClientSecret == "" {
			req.ClientSecret = basicSecret
		}
	}

	var result authdomain.OAuthTokenResult
	var err error
	switch strings.TrimSpace(req.GrantType) {
	case "authorization_code":
		result, err = a.service.ExchangeOAuthAuthorizationCode(r.Context(), authdomain.OAuthCodeExchangeInput{
			ClientID:     req.ClientID,
			ClientSecret: req.ClientSecret,
			Code:         req.Code,
			RedirectURI:  req.RedirectURI,
			CodeVerifier: req.CodeVerifier,
			UserAgent:    r.UserAgent(),
		})
	case "refresh_token":
		result, err = a.service.RefreshOAuthToken(r.Context(), authdomain.OAuthRefreshInput{
			ClientID:     req.ClientID,
			ClientSecret: req.ClientSecret,
			RefreshToken: req.RefreshToken,
			Scope:        req.Scope,
			UserAgent:    r.UserAgent(),
		})
	default:
		writeOAuthError(w, r, &authdomain.OAuthError{
			Code:        "unsupported_grant_type",
			Description: "仅支持 authorization_code 与 refresh_token",
			Status:      http.StatusBadRequest,
		})
		return
	}
	if err != nil {
		writeOAuthOrSecurityError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

// oauthRevoke implements RFC 7009 token revocation.
func (a *AuthAPI) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	var req oauthRevokeRequest
	if !decodeOAuthRevokeRequest(w, r, &req) {
		return
	}
	if basicID, basicSecret, ok := r.BasicAuth(); ok {
		if req.ClientID == "" {
			req.ClientID = basicID
		}
		if req.ClientSecret == "" {
			req.ClientSecret = basicSecret
		}
	}
	if err := a.service.RevokeOAuthToken(r.Context(), authdomain.OAuthRevokeInput{
		ClientID:      req.ClientID,
		ClientSecret:  req.ClientSecret,
		Token:         req.Token,
		TokenTypeHint: req.TokenTypeHint,
		RevokeGrant:   req.TokenTypeHint != "access_token",
	}); err != nil {
		writeOAuthOrSecurityError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

// oauthIntrospect implements RFC 7662 token introspection.
func (a *AuthAPI) oauthIntrospect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	var req oauthIntrospectRequest
	if !decodeOAuthIntrospectRequest(w, r, &req) {
		return
	}
	if basicID, basicSecret, ok := r.BasicAuth(); ok {
		if req.ClientID == "" {
			req.ClientID = basicID
		}
		if req.ClientSecret == "" {
			req.ClientSecret = basicSecret
		}
	}
	var caller *authdomain.Principal
	if p, ok := authdomain.PrincipalFrom(r.Context()); ok {
		caller = &p
	}
	result, err := a.service.IntrospectOAuthToken(r.Context(), req.Token, req.ClientID, req.ClientSecret, caller)
	if err != nil {
		writeOAuthOrSecurityError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

// ---- System Admin OAuth Client Management ----

func (a *AuthAPI) listOAuthClients(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	items, err := a.service.ListOAuthClients(r.Context(), principal)
	if err != nil {
		oauthClientError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *AuthAPI) createOAuthClient(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	var input authdomain.CreateOAuthClientInput
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	created, err := a.service.CreateOAuthClient(r.Context(), principal, input)
	if err != nil {
		oauthClientError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, created)
}

func (a *AuthAPI) updateOAuthClient(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	clientID := strings.TrimSpace(chi.URLParam(r, "client_id"))
	var input authdomain.UpdateOAuthClientInput
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	updated, err := a.service.UpdateOAuthClient(r.Context(), principal, clientID, input)
	if err != nil {
		oauthClientError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, updated)
}

func (a *AuthAPI) rotateOAuthClientSecret(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	clientID := strings.TrimSpace(chi.URLParam(r, "client_id"))
	var input oauthClientReauthRequest
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	updated, err := a.service.RotateOAuthClientSecret(r.Context(), principal, clientID, input.Password, input.Code)
	if err != nil {
		oauthClientError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, updated)
}

func (a *AuthAPI) deleteOAuthClient(w http.ResponseWriter, r *http.Request) {
	principal, ok := securityPrincipal(w, r)
	if !ok {
		return
	}
	clientID := strings.TrimSpace(chi.URLParam(r, "client_id"))
	var input oauthClientReauthRequest
	if !decodeAuthJSON(w, r, &input) {
		return
	}
	if err := a.service.DeleteOAuthClient(r.Context(), principal, clientID, input.Password, input.Code); err != nil {
		oauthClientError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Helpers ----

func isFormURLEncoded(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	return err == nil && mediaType == "application/x-www-form-urlencoded"
}

func decodeOAuthTokenRequest(w http.ResponseWriter, r *http.Request, dst *oauthTokenRequest) bool {
	if isFormURLEncoded(r) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			writeOAuthError(w, r, &authdomain.OAuthError{Code: "invalid_request", Description: "表单请求体无效", Status: http.StatusBadRequest})
			return false
		}
		dst.GrantType = r.PostForm.Get("grant_type")
		dst.ClientID = r.PostForm.Get("client_id")
		dst.ClientSecret = r.PostForm.Get("client_secret")
		dst.Code = r.PostForm.Get("code")
		dst.RedirectURI = r.PostForm.Get("redirect_uri")
		dst.CodeVerifier = r.PostForm.Get("code_verifier")
		dst.RefreshToken = r.PostForm.Get("refresh_token")
		dst.Scope = r.PostForm.Get("scope")
		return true
	}
	return decodeOAuthJSON(w, r, dst)
}

func decodeOAuthRevokeRequest(w http.ResponseWriter, r *http.Request, dst *oauthRevokeRequest) bool {
	if isFormURLEncoded(r) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			writeOAuthError(w, r, &authdomain.OAuthError{Code: "invalid_request", Description: "表单请求体无效", Status: http.StatusBadRequest})
			return false
		}
		dst.ClientID = r.PostForm.Get("client_id")
		dst.ClientSecret = r.PostForm.Get("client_secret")
		dst.Token = r.PostForm.Get("token")
		dst.TokenTypeHint = r.PostForm.Get("token_type_hint")
		return true
	}
	return decodeOAuthJSON(w, r, dst)
}

func decodeOAuthIntrospectRequest(w http.ResponseWriter, r *http.Request, dst *oauthIntrospectRequest) bool {
	if isFormURLEncoded(r) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			writeOAuthError(w, r, &authdomain.OAuthError{Code: "invalid_request", Description: "表单请求体无效", Status: http.StatusBadRequest})
			return false
		}
		dst.ClientID = r.PostForm.Get("client_id")
		dst.ClientSecret = r.PostForm.Get("client_secret")
		dst.Token = r.PostForm.Get("token")
		return true
	}
	return decodeOAuthJSON(w, r, dst)
}

func decodeOAuthJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeOAuthError(w, r, &authdomain.OAuthError{Code: "invalid_request", Description: "请求体无效", Status: http.StatusBadRequest})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeOAuthError(w, r, &authdomain.OAuthError{Code: "invalid_request", Description: "请求体无效", Status: http.StatusBadRequest})
		return false
	}
	return true
}

func writeOAuthError(w http.ResponseWriter, r *http.Request, oauthErr *authdomain.OAuthError) {
	status := oauthErr.Status
	if status == 0 {
		status = http.StatusBadRequest
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="anby-wiki"`)
	}
	code := httpx.CodeBadRequest
	switch status {
	case http.StatusUnauthorized:
		code = httpx.CodeUnauthorized
	case http.StatusForbidden:
		code = httpx.CodeForbidden
	}
	httpx.WriteJSON(w, status, map[string]any{
		"error":             oauthErr.Code,
		"error_description": oauthErr.Description,
		"code":              code,
		"message":           oauthErr.Description,
		"request_id":        httpx.RequestIDFrom(r.Context()),
	})
}

func writeOAuthOrSecurityError(w http.ResponseWriter, r *http.Request, err error) {
	var oauthErr *authdomain.OAuthError
	if errors.As(err, &oauthErr) {
		writeOAuthError(w, r, oauthErr)
		return
	}
	securityError(w, r, err)
}

func oauthClientError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, authdomain.ErrOAuthClientNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "OAuth 客户端不存在")
	case errors.Is(err, authdomain.ErrOAuthClientExists):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "client_id 已被使用")
	case errors.Is(err, authdomain.ErrOAuthClientProtected):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "内置第一方客户端受保护，不可修改或删除")
	default:
		securityError(w, r, err)
	}
}

func requestExternalOrigin(r *http.Request, trustedProxies map[string]struct{}) string {
	trusted := false
	if len(trustedProxies) > 0 {
		peerIP, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			peerIP = r.RemoteAddr
		}
		if parsed := net.ParseIP(peerIP); parsed != nil {
			_, trusted = trustedProxies[parsed.String()]
		}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if trusted {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto == "https" || proto == "http" {
			scheme = proto
		}
	}
	host := ""
	if trusted {
		candidate := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
		if comma := strings.IndexByte(candidate, ','); comma > 0 {
			candidate = strings.TrimSpace(candidate[:comma])
		}
		if validExternalHost(candidate) {
			host = candidate
		}
	}
	if host == "" {
		candidate := strings.TrimSpace(r.Host)
		if validExternalHost(candidate) {
			host = candidate
		}
	}
	if host == "" {
		host = "localhost:8080"
	}
	return scheme + "://" + host
}

func validExternalHost(host string) bool {
	if host == "" || len(host) > 255 {
		return false
	}
	if strings.ContainsAny(host, " \t\r\n/@\\?#") {
		return false
	}
	parsed, err := url.Parse("http://" + host)
	return err == nil && parsed.Host == host && parsed.Hostname() != ""
}
