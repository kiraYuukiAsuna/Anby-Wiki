package main

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	authdomain "github.com/anby/wiki/backend/internal/auth"
	"github.com/anby/wiki/backend/internal/platform/httpx"
)

type createCLIAuthCodeRequest struct {
	ActorID uuid.UUID `json:"actor_id"`
	Name    string    `json:"name"`
}

type cliAuthCodeResponse struct {
	authdomain.CLIActorIdentity
	Code           string    `json:"code"`
	Name           string    `json:"name"`
	ExpiresAt      time.Time `json:"expires_at"`
	TokenExpiresAt time.Time `json:"token_expires_at"`
}

type cliTokenResponse struct {
	authdomain.CLIActorIdentity
	ID          uuid.UUID  `json:"id"`
	ClientID    string     `json:"client_id"`
	ClientName  string     `json:"client_name"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	Scope       string     `json:"scope"`
	Status      string     `json:"status"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

type cliAuthCodeSummaryResponse struct {
	authdomain.CLIActorIdentity
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Status         string    `json:"status"`
	ExpiresAt      time.Time `json:"expires_at"`
	TokenExpiresAt time.Time `json:"token_expires_at"`
	CreatedAt      time.Time `json:"created_at"`
}

type cliTokenListResponse struct {
	Items                     []cliTokenResponse           `json:"items"`
	PendingAuthorizationCodes []cliAuthCodeSummaryResponse `json:"pending_authorization_codes"`
}

func (a *AuthAPI) createCLIAuthCode(w http.ResponseWriter, r *http.Request) {
	principal, ok := browserSessionPrincipal(w, r)
	if !ok {
		return
	}
	var request createCLIAuthCodeRequest
	if !decodeAuthJSON(w, r, &request) {
		return
	}
	result, err := a.service.CreateCLIAuthorizationCode(
		r.Context(), authdomain.CreateCLIAuthCodeParams{
			IssuedBy: principal.ActorID, ActorID: request.ActorID,
			Name: request.Name,
		},
	)
	switch {
	case errors.Is(err, authdomain.ErrInvalidCLIInput):
		httpx.WriteError(
			w, r, http.StatusBadRequest, httpx.CodeValidationFailed,
			"名称须为 1–120 个字符",
		)
	case errors.Is(err, authdomain.ErrUnauthenticated), errors.Is(err, authdomain.ErrInvalidCredentials):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "Actor 已停用或所属账户已失去管理员权限")
	case errors.Is(err, authdomain.ErrSecurityForbidden):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "当前 OAuth 令牌缺少所需权限范围")
	case errors.Is(err, authdomain.ErrMachineActorForbidden):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "只能绑定本人创建的机器 Actor")
	case err != nil:
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法创建 CLI 授权码")
	default:
		httpx.WriteJSON(w, http.StatusCreated, cliAuthCodeResponse{
			CLIActorIdentity: result.CLIActorIdentity,
			Code:             result.Code, Name: result.Name,
			ExpiresAt: result.ExpiresAt, TokenExpiresAt: result.TokenExpiresAt,
		})
	}
}

func (a *AuthAPI) listCLITokens(w http.ResponseWriter, r *http.Request) {
	principal, ok := browserSessionPrincipal(w, r)
	if !ok {
		return
	}
	items, err := a.service.ListCLITokens(r.Context(), principal.ActorID)
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法读取 CLI 授权列表")
		return
	}
	pendingCodes, err := a.service.ListCLIAuthorizationCodes(
		r.Context(), principal.ActorID,
	)
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法读取 CLI 授权码")
		return
	}
	response := make([]cliTokenResponse, len(items))
	for index := range items {
		response[index] = toCLITokenResponse(items[index])
	}
	pendingCodeResponse := make([]cliAuthCodeSummaryResponse, len(pendingCodes))
	for index := range pendingCodes {
		pendingCodeResponse[index] = toCLIAuthCodeSummaryResponse(
			pendingCodes[index],
		)
	}
	httpx.WriteJSON(w, http.StatusOK, cliTokenListResponse{
		Items:                     response,
		PendingAuthorizationCodes: pendingCodeResponse,
	})
}

func (a *AuthAPI) deleteCLIAuthCode(w http.ResponseWriter, r *http.Request) {
	principal, ok := browserSessionPrincipal(w, r)
	if !ok {
		return
	}
	codeID, ok := pageIDFrom(w, r)
	if !ok {
		return
	}
	err := a.service.DeleteCLIAuthorizationCode(
		r.Context(), principal.ActorID, codeID,
	)
	if errors.Is(err, authdomain.ErrCLIAuthorizationCodeNotFound) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "CLI 授权码不存在")
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法删除 CLI 授权码")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AuthAPI) revokeCLIToken(w http.ResponseWriter, r *http.Request) {
	principal, ok := browserSessionPrincipal(w, r)
	if !ok {
		return
	}
	tokenID, ok := pageIDFrom(w, r)
	if !ok {
		return
	}
	err := a.service.RevokeCLIToken(r.Context(), principal.ActorID, tokenID)
	if errors.Is(err, authdomain.ErrCLITokenNotFound) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "授权记录不存在")
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法撤销授权")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AuthAPI) deleteCLITokenRecord(w http.ResponseWriter, r *http.Request) {
	principal, ok := browserSessionPrincipal(w, r)
	if !ok {
		return
	}
	tokenID, ok := pageIDFrom(w, r)
	if !ok {
		return
	}
	err := a.service.DeleteCLITokenRecord(r.Context(), principal.ActorID, tokenID)
	if errors.Is(err, authdomain.ErrCLITokenNotFound) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "授权记录不存在")
		return
	}
	if errors.Is(err, authdomain.ErrActiveCLITokenDeletion) {
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeConflict, "有效授权必须先撤销")
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法删除授权记录")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AuthAPI) deleteInactiveCLITokenRecords(w http.ResponseWriter, r *http.Request) {
	principal, ok := browserSessionPrincipal(w, r)
	if !ok {
		return
	}
	deleted, err := a.service.DeleteInactiveCLITokenRecords(r.Context(), principal.ActorID)
	if errors.Is(err, authdomain.ErrUnauthenticated) {
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "需要登录")
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "无法清理授权记录")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]int64{"deleted": deleted})
}

func browserSessionPrincipal(
	w http.ResponseWriter,
	r *http.Request,
) (authdomain.Principal, bool) {
	principal, ok := authdomain.PrincipalFrom(r.Context())
	if !ok {
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "需要登录")
		return authdomain.Principal{}, false
	}
	if !principal.IsFirstPartyWeb() || !principal.HasScope(authdomain.ScopeCLIManage) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "需要第一方 Web 登录会话")
		return authdomain.Principal{}, false
	}
	return principal, true
}

func toCLITokenResponse(value authdomain.CLIToken) cliTokenResponse {
	return cliTokenResponse{
		CLIActorIdentity: value.CLIActorIdentity,
		ID:               value.ID, ClientID: value.ClientID, ClientName: value.ClientName,
		Name: value.Name, TokenPrefix: value.TokenPrefix, Scope: value.Scope,
		Status: value.Status, ExpiresAt: value.ExpiresAt,
		LastUsedAt: value.LastUsedAt, RevokedAt: value.RevokedAt,
		CreatedAt: value.CreatedAt,
	}
}

func toCLIAuthCodeSummaryResponse(
	value authdomain.CLIAuthorizationCodeSummary,
) cliAuthCodeSummaryResponse {
	return cliAuthCodeSummaryResponse{
		CLIActorIdentity: value.CLIActorIdentity,
		ID:               value.ID,
		Name:             value.Name,
		Status:           "pending",
		ExpiresAt:        value.ExpiresAt,
		TokenExpiresAt:   value.TokenExpiresAt,
		CreatedAt:        value.CreatedAt,
	}
}
