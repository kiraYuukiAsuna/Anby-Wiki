package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	authdomain "github.com/anby/wiki/backend/internal/auth"
)

func TestRequireAuthenticatedWiki(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := RequireAuthenticatedWiki(next)

	t.Run("knowledge route rejects anonymous request", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/pages", nil)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d want=%d", response.Code, http.StatusUnauthorized)
		}
	})

	t.Run("knowledge route accepts principal with wiki and scope", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/pages", nil)
		request = request.WithContext(authdomain.WithPrincipal(
			request.Context(),
			authdomain.Principal{
				ActorID:  uuid.New(),
				WikiID:   uuid.New(),
				Method:   authdomain.MethodOAuth2,
				ClientID: authdomain.OAuthClientWeb,
				Scopes:   authdomain.WebDefaultScopes,
			},
		))
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusNoContent {
			t.Fatalf("status=%d want=%d", response.Code, http.StatusNoContent)
		}
	})

	t.Run("write route rejects token lacking wiki:write scope", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/pages", nil)
		request = request.WithContext(authdomain.WithPrincipal(
			request.Context(),
			authdomain.Principal{
				ActorID:  uuid.New(),
				WikiID:   uuid.New(),
				Method:   authdomain.MethodOAuth2,
				ClientID: "third-party-reader",
				Scopes:   []string{authdomain.ScopeWikiRead},
			},
		))
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusForbidden {
			t.Fatalf("status=%d want=%d", response.Code, http.StatusForbidden)
		}
	})

	t.Run("collaboration ticket websocket upgrade passes middleware", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/pages/"+uuid.NewString()+"/collaboration?ticket=anby_ws_test", nil)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusNoContent {
			t.Fatalf("status=%d want=%d", response.Code, http.StatusNoContent)
		}
	})

	for _, route := range []struct {
		name   string
		method string
		path   string
	}{
		{
			name:   "list CLI tokens",
			method: http.MethodGet,
			path:   "/api/v1/auth/cli/tokens",
		},
		{
			name:   "delete CLI authorization code",
			method: http.MethodDelete,
			path:   "/api/v1/auth/cli/codes/" + uuid.NewString(),
		},
	} {
		t.Run("account route accepts principal without wiki: "+route.name, func(t *testing.T) {
			request := httptest.NewRequest(route.method, route.path, nil)
			request = request.WithContext(authdomain.WithPrincipal(
				request.Context(),
				authdomain.Principal{
					ActorID:  uuid.New(),
					Method:   authdomain.MethodOAuth2,
					ClientID: authdomain.OAuthClientWeb,
					Scopes:   authdomain.WebDefaultScopes,
				},
			))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusNoContent {
				t.Fatalf("status=%d want=%d", response.Code, http.StatusNoContent)
			}
		})
	}

	for _, path := range []string{
		"/api/v1/auth/register",
		"/api/v1/auth/login",
		"/api/v1/auth/logout",
	} {
		t.Run(path+" remains public", func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusNoContent {
				t.Fatalf("status=%d want=%d", response.Code, http.StatusNoContent)
			}
		})
	}

	t.Run("session inspection remains public", func(t *testing.T) {
		request := httptest.NewRequest(
			http.MethodGet, "/api/v1/auth/session", nil,
		)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusNoContent {
			t.Fatalf("status=%d want=%d", response.Code, http.StatusNoContent)
		}
	})

	t.Run("root OAuth discovery and token routes bypass api/v1 wiki middleware", func(t *testing.T) {
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		router := NewRouter(logger, Deps{Environment: "production"}, nil, nil, nil, nil, nil, &AuthAPI{})
		metaReq := httptest.NewRequest(http.MethodGet, "https://wiki.test/.well-known/oauth-authorization-server", nil)
		metaRes := httptest.NewRecorder()
		router.ServeHTTP(metaRes, metaReq)
		if metaRes.Code != http.StatusOK {
			t.Fatalf("discovery status=%d want=%d", metaRes.Code, http.StatusOK)
		}
		tokReq := httptest.NewRequest(http.MethodPost, "https://wiki.test/oauth/token", nil)
		tokRes := httptest.NewRecorder()
		router.ServeHTTP(tokRes, tokReq)
		if tokRes.Code == http.StatusUnauthorized {
			t.Fatalf("oauth token endpoint blocked by wiki auth middleware: status=%d", tokRes.Code)
		}
	})
}
