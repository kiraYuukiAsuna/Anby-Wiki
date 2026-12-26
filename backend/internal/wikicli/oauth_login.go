package wikicli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	defaultOAuthClientID = "anby-cli"
	defaultOAuthScope    = "wiki:read wiki:write"
	oauthOOBRedirectURI  = "urn:ietf:wg:oauth:2.0:oob"
)

func (a *App) loginOAuth(ctx context.Context, input Input) (Result, int) {
	configPath, config, err := a.runtimeConfig(input)
	if err != nil {
		return failure(input.Action, "config_invalid", err.Error(), nil), 2
	}
	if config.BaseURL == "" {
		return failure(input.Action, "validation_failed", "base_url is required", nil), 2
	}
	persist := input.Persist == nil || *input.Persist
	if persist {
		if err := a.ensureConfigWritable(configPath); err != nil {
			return failure(input.Action, "config_write_failed", err.Error(), nil), 1
		}
	}
	clientID := strings.TrimSpace(input.ClientID)
	if clientID == "" {
		clientID = defaultOAuthClientID
	}
	scope := strings.TrimSpace(input.Scope)
	if scope == "" {
		scope = defaultOAuthScope
	}
	verifier, challenge, err := generatePKCE()
	if err != nil {
		return failure(input.Action, "internal", err.Error(), nil), 1
	}
	state, err := randomURLToken(24)
	if err != nil {
		return failure(input.Action, "internal", err.Error(), nil), 1
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return failure(input.Action, "internal", fmt.Sprintf("listen loopback callback: %v", err), nil), 1
	}
	defer listener.Close()

	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	authURL := buildAuthorizeURL(config.BaseURL, clientID, redirectURI, scope, state, challenge)

	type callbackResult struct {
		code  string
		state string
		err   string
		desc  string
	}
	done := make(chan callbackResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		res := callbackResult{
			code:  q.Get("code"),
			state: q.Get("state"),
			err:   q.Get("error"),
			desc:  q.Get("error_description"),
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if res.state != state || (res.code == "" && res.err == "") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("<!doctype html><html><body><h2>无效的 OAuth 回调</h2><p>请从终端重新打开授权链接。</p></body></html>"))
			return
		}
		select {
		case done <- res:
		default:
		}
		if res.err != "" {
			_, _ = w.Write([]byte("<!doctype html><html><body><h2>授权已取消或失败</h2><p>可以关闭此页面并返回终端。</p></body></html>"))
			return
		}
		_, _ = w.Write([]byte("<!doctype html><html><body><h2>Anby Wiki CLI 授权成功</h2><p>可以关闭此页面并返回终端。</p></body></html>"))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	_, _ = fmt.Fprintf(os.Stderr, "Open this URL in your browser to authorize Anby Wiki CLI:\n%s\n", authURL)

	timeout := 3 * time.Minute
	if input.TimeoutSeconds > 0 {
		timeout = time.Duration(input.TimeoutSeconds) * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var cb callbackResult
	select {
	case <-ctx.Done():
		return failure(input.Action, "cancelled", "authorization cancelled", nil), 1
	case <-timer.C:
		return failure(input.Action, "timeout", "timed out waiting for browser OAuth callback", nil), 1
	case cb = <-done:
	}

	if cb.err != "" {
		msg := cb.desc
		if msg == "" {
			msg = cb.err
		}
		return failure(input.Action, cb.err, msg, nil), 1
	}
	if cb.state != state || cb.code == "" {
		return failure(input.Action, "invalid_state", "OAuth callback state mismatch or missing code", nil), 1
	}

	exchangeInput := input
	exchangeInput.Code = cb.code
	exchangeInput.CodeVerifier = verifier
	exchangeInput.RedirectURI = redirectURI
	exchangeInput.ClientID = clientID
	return a.exchange(ctx, exchangeInput)
}

var errRefreshConfigWrite = errors.New("cannot persist refreshed credentials")

func (a *App) ensureFreshConfig(
	ctx context.Context,
	configPath string,
	config Config,
	timeoutSeconds int,
) (Config, bool, error) {
	if config.RefreshToken == "" || config.BaseURL == "" {
		return config, false, nil
	}
	if config.Token != "" && config.ExpiresAt != nil && time.Until(*config.ExpiresAt) > 60*time.Second {
		return config, false, nil
	}
	refreshed, err := a.refreshStoredToken(ctx, configPath, config, timeoutSeconds)
	return refreshed, true, err
}

func (a *App) refreshStoredToken(
	ctx context.Context,
	configPath string,
	config Config,
	timeoutSeconds int,
) (Config, error) {
	if config.RefreshToken == "" || config.BaseURL == "" {
		return config, nil
	}
	clientID := config.ClientID
	if clientID == "" {
		clientID = defaultOAuthClientID
	}
	if configPath != "" {
		if err := a.ensureConfigWritable(configPath); err != nil {
			return config, fmt.Errorf("%w: %w", errRefreshConfigWrite, err)
		}
	}
	body, _ := json.Marshal(map[string]any{
		"grant_type":    "refresh_token",
		"client_id":     clientID,
		"refresh_token": config.RefreshToken,
	})
	response, err := a.invoke(ctx, Input{
		Action:         "operation.call",
		OperationID:    "oauthToken",
		BaseURL:        config.BaseURL,
		Body:           body,
		TimeoutSeconds: timeoutSeconds,
	}, Config{BaseURL: config.BaseURL})
	if err != nil {
		return config, err
	}
	if response.Status < 200 || response.Status >= 300 {
		return config, nil
	}
	payload, ok := response.Body.(map[string]any)
	if !ok {
		return config, nil
	}
	accessToken, _ := payload["access_token"].(string)
	if accessToken == "" {
		return config, nil
	}
	now := time.Now().UTC()
	config.ClientID = clientID
	config.Token = accessToken
	config.TokenPrefix = redactToken(accessToken)
	if rt, _ := payload["refresh_token"].(string); rt != "" {
		config.RefreshToken = rt
	}
	if scope, _ := payload["scope"].(string); scope != "" {
		config.Scope = scope
	}
	if expSeconds := jsonInt64(payload["expires_in"]); expSeconds > 0 {
		exp := now.Add(time.Duration(expSeconds) * time.Second).Truncate(time.Second)
		config.ExpiresAt = &exp
	}
	if rtExpSeconds := jsonInt64(payload["refresh_expires_in"]); rtExpSeconds > 0 {
		exp := now.Add(time.Duration(rtExpSeconds) * time.Second).Truncate(time.Second)
		config.RefreshExpiresAt = &exp
	}
	if actorID, _ := payload["actor_id"].(string); actorID != "" {
		config.ActorID = actorID
	}
	if actorType, _ := payload["actor_type"].(string); actorType != "" {
		config.ActorType = actorType
	}
	if wikiID, _ := payload["wiki_id"].(string); wikiID != "" {
		config.WikiID = wikiID
	}
	if displayName, _ := payload["display_name"].(string); displayName != "" {
		config.DisplayName = displayName
	}
	if configPath != "" {
		if err := saveConfig(configPath, config); err != nil {
			return Config{}, fmt.Errorf("%w: %w", errRefreshConfigWrite, err)
		}
	}
	return config, nil
}

func generatePKCE() (verifier, challenge string, err error) {
	verifier, err = randomURLToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func randomURLToken(bytesLen int) (string, error) {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func buildAuthorizeURL(baseURL, clientID, redirectURI, scope, state, challenge string) string {
	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {scope},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	return strings.TrimRight(baseURL, "/") + "/oauth/authorize?" + values.Encode()
}

func jsonInt64(value any) int64 {
	switch v := value.(type) {
	case json.Number:
		n, _ := v.Int64()
		return n
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	default:
		return 0
	}
}
