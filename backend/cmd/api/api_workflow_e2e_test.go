package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

func TestAPICoreWorkflowsE2E(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("API_E2E_BASE_URL"), "/")
	password := os.Getenv("API_E2E_PASSWORD")
	if baseURL == "" || password == "" {
		t.Skip("set API_E2E_BASE_URL and API_E2E_PASSWORD")
	}
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)
	client, _ := apiE2EAdmin(t, baseURL, password)

	t.Run("pages history redirects and projections", func(t *testing.T) {
		testPageWorkflow(t, client, baseURL, runID)
	})
	t.Run("assets", func(t *testing.T) {
		testAssetWorkflow(t, client, baseURL, runID)
	})
	t.Run("sources", func(t *testing.T) {
		testSourceWorkflow(t, client, baseURL, runID)
	})
	t.Run("datasets", func(t *testing.T) {
		testDatasetWorkflow(t, client, baseURL, runID)
	})
	t.Run("components", func(t *testing.T) {
		testComponentWorkflow(t, client, baseURL, runID)
	})
	t.Run("collections", func(t *testing.T) {
		testCollectionWorkflow(t, client, baseURL, runID)
	})
}

func TestAPICLIAuthE2E(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("API_E2E_BASE_URL"), "/")
	password := os.Getenv("API_E2E_PASSWORD")
	if baseURL == "" || password == "" {
		t.Skip("set API_E2E_BASE_URL and API_E2E_PASSWORD")
	}
	admin, adminActor := apiE2EAdmin(t, baseURL, password)
	deletedCodeResponse := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/auth/cli/codes", map[string]any{
			"name": "API E2E Deleted Agent",
		}, http.StatusCreated)
	deletedCode, ok := deletedCodeResponse["code"].(string)
	if !ok || !strings.HasPrefix(deletedCode, "anby_ac_") {
		t.Fatalf("invalid deleted CLI authorization code response: %#v", deletedCodeResponse)
	}
	pendingDeleteList := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/auth/cli/tokens", nil, http.StatusOK)
	pendingCodes, ok := pendingDeleteList["pending_authorization_codes"].([]any)
	if !ok || len(pendingCodes) == 0 {
		t.Fatalf("CLI token list lacks pending authorization codes: %#v", pendingDeleteList)
	}
	var deletedCodeID uuid.UUID
	for _, raw := range pendingCodes {
		item, ok := raw.(map[string]any)
		if ok && item["name"] == "API E2E Deleted Agent" {
			deletedCodeID = e2eUUID(t, item, "id")
			break
		}
	}
	if deletedCodeID == uuid.Nil {
		t.Fatalf("pending CLI authorization code not found: %#v", pendingCodes)
	}
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/auth/cli/codes/%s", baseURL, deletedCodeID),
		http.StatusNoContent)
	anonymous := &http.Client{Timeout: collaborationE2ETimeout}
	requestE2EMap(t, anonymous, http.MethodPost,
		baseURL+"/oauth/token",
		map[string]any{
			"grant_type":   "authorization_code",
			"client_id":    "anby-cli",
			"code":         deletedCode,
			"redirect_uri": "urn:ietf:wg:oauth:2.0:oob",
		}, http.StatusBadRequest)

	codeResponse := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/auth/cli/codes", map[string]any{
			"name": "API E2E Agent",
		}, http.StatusCreated)
	code, ok := codeResponse["code"].(string)
	if !ok || !strings.HasPrefix(code, "anby_ac_") {
		t.Fatalf("invalid CLI authorization code response: %#v", codeResponse)
	}

	pendingList := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/auth/cli/tokens", nil, http.StatusOK)
	pendingCodes, ok = pendingList["pending_authorization_codes"].([]any)
	if !ok || len(pendingCodes) == 0 {
		t.Fatalf("CLI token list lacks pending authorization codes: %#v", pendingList)
	}
	pendingCode, ok := pendingCodes[0].(map[string]any)
	if !ok || pendingCode["status"] != "pending" ||
		pendingCode["name"] != "API E2E Agent" {
		t.Fatalf("invalid pending CLI authorization code: %#v", pendingCodes[0])
	}

	exchange := requestE2EMap(t, anonymous, http.MethodPost,
		baseURL+"/oauth/token",
		map[string]any{
			"grant_type":   "authorization_code",
			"client_id":    "anby-cli",
			"code":         code,
			"redirect_uri": "urn:ietf:wg:oauth:2.0:oob",
		}, http.StatusOK)
	token, ok := exchange["access_token"].(string)
	if !ok || strings.Count(token, ".") != 2 {
		t.Fatalf("invalid OAuth JWT access_token response: %#v", exchange)
	}
	if e2eUUID(t, exchange, "actor_id") != adminActor {
		t.Fatalf("CLI token actor=%v want=%s", exchange["actor_id"], adminActor)
	}
	tokenID := e2eUUID(t, exchange, "grant_id")

	bearer := &http.Client{Timeout: collaborationE2ETimeout}
	sessionRequest, err := http.NewRequest(
		http.MethodGet, baseURL+"/api/v1/auth/session", nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	sessionRequest.Header.Set("Authorization", "Bearer "+token)
	sessionResponse, err := bearer.Do(sessionRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer sessionResponse.Body.Close()
	if sessionResponse.StatusCode != http.StatusOK {
		t.Fatalf("CLI session status=%d: %s",
			sessionResponse.StatusCode, readE2EBody(sessionResponse.Body))
	}
	var session map[string]any
	if err := json.NewDecoder(sessionResponse.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	if session["method"] != "oauth2" || session["client_id"] != "anby-cli" {
		t.Fatalf("CLI auth session=%#v want method=oauth2 client_id=anby-cli", session)
	}

	codeRequest := doE2ERequest(t, bearer, http.MethodPost,
		baseURL+"/api/v1/auth/cli/codes",
		map[string]any{"name": "nested"},
		http.Header{"Authorization": []string{"Bearer " + token}})
	assertE2EStatus(t, codeRequest, http.StatusForbidden)

	tokens := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/auth/cli/tokens", nil, http.StatusOK)
	pendingCodes, ok = tokens["pending_authorization_codes"].([]any)
	if !ok || len(pendingCodes) != 0 {
		t.Fatalf("redeemed CLI code still listed as pending: %#v", tokens)
	}
	items, ok := tokens["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("CLI token list is empty: %#v", tokens)
	}
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/auth/cli/tokens/%s", baseURL, tokenID),
		http.StatusNoContent)

	revokedRequest, err := http.NewRequest(
		http.MethodGet, baseURL+"/api/v1/auth/session", nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	revokedRequest.Header.Set("Authorization", "Bearer "+token)
	revokedResponse, err := bearer.Do(revokedRequest)
	if err != nil {
		t.Fatal(err)
	}
	assertE2EStatus(t, revokedResponse, http.StatusUnauthorized)
	requestE2EMap(t, anonymous, http.MethodPost,
		baseURL+"/oauth/token",
		map[string]any{
			"grant_type":   "authorization_code",
			"client_id":    "anby-cli",
			"code":         code,
			"redirect_uri": "urn:ietf:wg:oauth:2.0:oob",
		}, http.StatusBadRequest)
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/auth/cli/token-records/%s", baseURL, tokenID),
		http.StatusNoContent)
	deleted := requestE2EMap(t, admin, http.MethodDelete,
		baseURL+"/api/v1/auth/cli/token-records", nil, http.StatusOK)
	if _, ok := deleted["deleted"].(float64); !ok {
		t.Fatalf("inactive token cleanup response lacks deleted count: %#v", deleted)
	}
}

func TestAPIPageSharingE2E(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("API_E2E_BASE_URL"), "/")
	password := os.Getenv("API_E2E_PASSWORD")
	if baseURL == "" || password == "" {
		t.Skip("set API_E2E_BASE_URL and API_E2E_PASSWORD")
	}
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)
	admin, _ := apiE2EAdmin(t, baseURL, password)
	adminSession := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/auth/session", nil, http.StatusOK)
	adminWikiID := e2eUUID(t, adminSession, "wiki_id")
	viewerUsername := "page_share_" + runID
	viewer, viewerActorID := registerE2EUser(
		t, baseURL, viewerUsername, viewerUsername+"@example.invalid", password,
	)
	linkViewerUsername := "page_link_" + runID
	linkViewer, linkViewerActorID := registerE2EUser(
		t, baseURL, linkViewerUsername, linkViewerUsername+"@example.invalid", password,
	)

	sharedPage := requestE2EMap(t, admin, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{
			"namespace": "main", "title": "Shared " + runID,
			"language": "zh-Hans", "content_model": "block-v1",
		}, http.StatusCreated)
	sharedPageID := e2eUUID(t, sharedPage, "id")
	otherPage := requestE2EMap(t, admin, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{
			"namespace": "main", "title": "Private " + runID,
			"language": "zh-Hans", "content_model": "block-v1",
		}, http.StatusCreated)
	otherPageID := e2eUUID(t, otherPage, "id")
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, sharedPageID),
		map[string]any{
			"ast":      documentE2E(uuid.New(), "Shared "+runID, "visible"),
			"summary":  "publish shared page",
			"is_minor": false,
		}, http.StatusCreated)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, otherPageID),
		map[string]any{
			"ast":      documentE2E(uuid.New(), "Private "+runID, "hidden"),
			"summary":  "publish private page",
			"is_minor": false,
		}, http.StatusCreated)

	onceLink := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/share-links", baseURL, sharedPageID),
		map[string]any{"role_key": "viewer", "link_type": "once"},
		http.StatusCreated)
	onceToken, ok := onceLink["token"].(string)
	if !ok || onceToken == "" {
		t.Fatalf("one-time share link lacks token: %#v", onceLink)
	}
	claim := requestE2EMap(t, viewer, http.MethodPost,
		baseURL+"/api/v1/page-share-links/accept",
		map[string]any{"token": onceToken}, http.StatusOK)
	if e2eUUID(t, claim, "wiki_id") != adminWikiID ||
		e2eUUID(t, claim, "page_id") != sharedPageID {
		t.Fatalf("claim target=%#v want wiki=%s page=%s", claim, adminWikiID, sharedPageID)
	}
	if e2eUUID(t, claim["share"].(map[string]any), "actor_id") != viewerActorID {
		t.Fatalf("claim share=%#v want actor %s", claim["share"], viewerActorID)
	}
	reuse := doE2ERequest(t, linkViewer, http.MethodPost,
		baseURL+"/api/v1/page-share-links/accept",
		map[string]any{"token": onceToken}, nil)
	assertE2EStatus(t, reuse, http.StatusNotFound)

	permanentLink := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/share-links", baseURL, sharedPageID),
		map[string]any{"role_key": "viewer", "link_type": "permanent"},
		http.StatusCreated)
	permanentToken, ok := permanentLink["token"].(string)
	if !ok || permanentToken == "" {
		t.Fatalf("permanent share link lacks token: %#v", permanentLink)
	}
	permanentClaim := requestE2EMap(t, linkViewer, http.MethodPost,
		baseURL+"/api/v1/page-share-links/accept",
		map[string]any{"token": permanentToken}, http.StatusOK)
	if e2eUUID(t, permanentClaim["share"].(map[string]any), "actor_id") != linkViewerActorID {
		t.Fatalf("permanent claim share=%#v want actor %s", permanentClaim["share"], linkViewerActorID)
	}
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/shares", baseURL, sharedPageID),
		nil, http.StatusOK)

	sharedWikiHeader := http.Header{"X-Wiki-ID": []string{adminWikiID.String()}}
	session := requestE2EMapHeaders(t, viewer, http.MethodGet,
		baseURL+"/api/v1/auth/session", nil, sharedWikiHeader, http.StatusOK)
	if e2eUUID(t, session, "wiki_id") != adminWikiID {
		t.Fatalf("shared session wiki=%v want %s", session["wiki_id"], adminWikiID)
	}
	wikis, ok := session["wikis"].([]any)
	if !ok {
		t.Fatalf("session wikis invalid: %#v", session["wikis"])
	}
	var sawPageViewer bool
	for _, raw := range wikis {
		item, ok := raw.(map[string]any)
		if !ok || item["wiki_id"] != adminWikiID.String() {
			continue
		}
		roles, ok := item["roles"].([]any)
		if !ok {
			continue
		}
		for _, role := range roles {
			sawPageViewer = sawPageViewer || role == "page_viewer"
		}
	}
	if !sawPageViewer {
		t.Fatalf("shared wiki roles do not include page_viewer: %#v", wikis)
	}

	for _, reader := range []*http.Client{viewer, linkViewer} {
		for _, mode := range []string{"auto", "full", "sections"} {
			read := requestE2EMapHeaders(t, reader, http.MethodGet,
				fmt.Sprintf("%s/api/v1/pages/%s?content_mode=%s", baseURL, sharedPageID, mode),
				nil, sharedWikiHeader, http.StatusOK)
			if read["can_edit"] != false {
				t.Fatalf("read-only share has can_edit=%v", read["can_edit"])
			}
		}
		rejected := doE2ERequest(t, reader, http.MethodGet,
			fmt.Sprintf("%s/api/v1/pages/%s/collaboration?client_id=%s", baseURL, sharedPageID, uuid.New()),
			nil, sharedWikiHeader)
		assertE2EStatus(t, rejected, http.StatusForbidden)
	}
	readByTitle := requestE2EMapHeaders(t, viewer, http.MethodGet,
		baseURL+"/api/v1/pages/by-title?namespace=main&title="+url.QueryEscape("Shared "+runID),
		nil, sharedWikiHeader, http.StatusOK)
	if readByTitle["can_edit"] != false {
		t.Fatalf("read-only title lookup has can_edit=%v", readByTitle["can_edit"])
	}
	ownerRead := requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, sharedPageID),
		nil, http.StatusOK)
	if ownerRead["can_edit"] != true {
		t.Fatalf("owner has can_edit=%v", ownerRead["can_edit"])
	}
	response := doE2ERequest(t, viewer, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, otherPageID),
		nil, sharedWikiHeader)
	assertE2EStatus(t, response, http.StatusForbidden)
	catalog := requestE2EMapHeaders(t, viewer, http.MethodGet,
		baseURL+"/api/v1/pages?status=published&page_size=20",
		nil, sharedWikiHeader, http.StatusOK)
	if !e2eCatalogContainsPage(catalog, sharedPageID) ||
		e2eCatalogContainsPage(catalog, otherPageID) {
		t.Fatalf("shared catalog leaked pages: %#v", catalog)
	}
	viewerPublish := doE2ERequest(t, viewer, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, sharedPageID),
		map[string]any{
			"ast":      documentE2E(uuid.New(), "Shared "+runID, "viewer edit"),
			"summary":  "viewer should not publish",
			"is_minor": false,
		},
		sharedWikiHeader)
	assertE2EStatus(t, viewerPublish, http.StatusForbidden)

	requestE2EMap(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/pages/%s/shares", baseURL, sharedPageID),
		map[string]any{"identifier": viewerUsername, "role_key": "editor"},
		http.StatusOK)
	editorRead := requestE2EMapHeaders(t, viewer, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, sharedPageID),
		nil, sharedWikiHeader, http.StatusOK)
	if editorRead["can_edit"] != true {
		t.Fatalf("editor share has can_edit=%v", editorRead["can_edit"])
	}
	// Editing one shared page must not grant editing of a second read-only page.
	requestE2EMap(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/pages/%s/shares", baseURL, otherPageID),
		map[string]any{"identifier": viewerUsername, "role_key": "viewer"},
		http.StatusOK)
	otherRead := requestE2EMapHeaders(t, viewer, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, otherPageID),
		nil, sharedWikiHeader, http.StatusOK)
	if otherRead["can_edit"] != false {
		t.Fatalf("other read-only page has can_edit=%v", otherRead["can_edit"])
	}
	requestE2EMapHeaders(t, viewer, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, sharedPageID),
		map[string]any{
			"expected_revision_id": e2eUUID(t, editorRead["page"].(map[string]any), "current_revision_id"),
			"ast":                  documentE2E(uuid.New(), "Shared "+runID, "editor edit"),
			"summary":              "editor publish",
			"is_minor":             false,
		},
		sharedWikiHeader, http.StatusCreated)

	setE2EWikiID(viewer, adminWikiID.String())
	editorConn, _ := dialE2ECollaboration(t, viewer, baseURL, sharedPageID, uuid.New(), 0)
	defer editorConn.CloseNow()
	setE2EWikiID(viewer, "")
	requestE2EMap(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/pages/%s/shares", baseURL, sharedPageID),
		map[string]any{"identifier": viewerUsername, "role_key": "viewer"},
		http.StatusOK)
	downgradedRead := requestE2EMapHeaders(t, viewer, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, sharedPageID),
		nil, sharedWikiHeader, http.StatusOK)
	if downgradedRead["can_edit"] != false {
		t.Fatalf("downgraded share has can_edit=%v", downgradedRead["can_edit"])
	}
	writeE2EBinary(t, editorConn, encodeE2EClientUpdate(uuid.New(), []byte("rejected update")))
	ctx, cancel := context.WithTimeout(context.Background(), collaborationE2ETimeout)
	_, _, readErr := editorConn.Read(ctx)
	cancel()
	if websocket.CloseStatus(readErr) != websocket.StatusPolicyViolation {
		t.Fatalf("downgraded editor websocket closed with %v, want policy violation", readErr)
	}
	ownerConn, recovery := dialE2ECollaboration(t, admin, baseURL, sharedPageID, uuid.New(), 0)
	defer ownerConn.CloseNow()
	if recovery.Ready != 0 || len(recovery.Updates) != 0 {
		t.Fatalf("downgraded editor persisted an update: %#v", recovery)
	}
	requestE2EMap(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/pages/%s/shares/%s", baseURL, otherPageID, viewerActorID),
		nil, http.StatusOK)

	requestE2EMap(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/pages/%s/shares/%s", baseURL, sharedPageID, viewerActorID),
		nil, http.StatusOK)
	revoked := doE2ERequest(t, viewer, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, sharedPageID),
		nil, sharedWikiHeader)
	assertE2EStatus(t, revoked, http.StatusUnauthorized)
}

func TestAPIGovernanceKnowledgeE2E(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("API_E2E_BASE_URL"), "/")
	password := os.Getenv("API_E2E_PASSWORD")
	if baseURL == "" || password == "" {
		t.Skip("set API_E2E_BASE_URL and API_E2E_PASSWORD")
	}
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)
	admin, adminActor := apiE2EAdmin(t, baseURL, password)
	adminSession := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/auth/session", nil, http.StatusOK)
	adminWikiID := e2eUUID(t, adminSession, "wiki_id")
	isolatedUser, _ := registerE2EUser(
		t, baseURL, "gov_editor_"+runID,
		"gov_editor_"+runID+"@example.invalid", password,
	)
	isolatedSession := requestE2EMap(t, isolatedUser, http.MethodGet,
		baseURL+"/api/v1/auth/session", nil, http.StatusOK)
	if isolatedWikiID := e2eUUID(t, isolatedSession, "wiki_id"); isolatedWikiID == adminWikiID {
		t.Fatalf("registered accounts share Wiki %s", isolatedWikiID)
	}
	if e2eUUID(t, adminSession, "main_namespace_id") == uuid.Nil ||
		e2eUUID(t, isolatedSession, "main_namespace_id") == uuid.Nil {
		t.Fatal("session is missing a main namespace")
	}

	users := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/wiki/members?search=gov_editor_"+runID,
		nil, http.StatusOK)
	items, ok := users["items"].([]any)
	if !ok || len(items) != 0 {
		t.Fatalf("foreign Wiki account leaked into user list: %#v", users)
	}

	entityID, entityBatchID, entityProposalID := createEntityThroughProposalE2E(
		t, admin, admin, baseURL, adminWikiID, runID+"-primary",
	)
	secondEntityID, _, _ := createEntityThroughProposalE2E(
		t, admin, admin, baseURL, adminWikiID, runID+"-duplicate",
	)

	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/entities?page_size=20", nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/entities/%s", baseURL, entityID), nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/entities/%s/mentions?page_size=10",
			baseURL, entityID), nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/entities/%s/labels", baseURL, entityID),
		map[string]any{
			"language": "en", "label": "API E2E Entity " + runID,
			"description": "governance workflow", "is_primary": false,
		}, http.StatusCreated)
	requestE2ENoBody(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/entities/%s/labels/primary", baseURL, entityID),
		http.StatusNoContent, map[string]any{
			"language": "en", "label": "API E2E Entity " + runID,
		})
	alias := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/entities/%s/aliases", baseURL, entityID),
		map[string]any{
			"language": "en", "alias": "E2E Alias " + runID,
			"alias_type": "common",
		}, http.StatusCreated)
	aliasID := e2eUUID(t, alias, "id")
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/entities/%s/aliases/%s",
			baseURL, entityID, aliasID), http.StatusNoContent)
	requestE2ENoBody(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/entities/%s/labels/primary", baseURL, entityID),
		http.StatusNoContent, map[string]any{
			"language": "und", "label": "API E2E " + runID + "-primary",
		})
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/entities/%s/labels?language=en&label=%s",
			baseURL, entityID, url.QueryEscape("API E2E Entity "+runID)),
		http.StatusNoContent)

	page := requestE2EMap(t, admin, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{"namespace": "main", "title": "Entity Page " + runID},
		http.StatusCreated)
	pageID := e2eUUID(t, page, "id")
	requestE2EMap(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/pages/%s/entity-bindings", baseURL, pageID),
		map[string]any{
			"entity_id": entityID, "role": "primary", "language": "en",
		}, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/entity-bindings", baseURL, pageID),
		nil, http.StatusOK)
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/pages/%s/entity-bindings/%s?role=primary",
			baseURL, pageID, entityID), http.StatusNoContent)

	claimID, claimBatchID := createClaimThroughProposalE2E(
		t, admin, admin, baseURL, entityID,
	)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/claims/%s", baseURL, claimID), nil, http.StatusOK)
	requestE2ENoBody(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/claims/%s/verification", baseURL, claimID),
		http.StatusNoContent, map[string]any{"verification_status": "human_verified"})
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/claims/%s/usages?page_size=10", baseURL, claimID),
		nil, http.StatusOK)

	remote := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/federated-wikis", map[string]any{
			"wiki_key":            "api-e2e-" + runID,
			"display_name":        "API E2E Remote",
			"base_url":            "https://example.com",
			"entity_url_template": "https://example.com/entities/{entity_id}",
			"trust_level":         "trusted", "status": "active",
			"metadata": map[string]any{"e2e": true},
		}, http.StatusCreated)
	remoteID := e2eUUID(t, remote, "id")
	requestE2EMap(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/federated-wikis/%s", baseURL, remoteID),
		map[string]any{
			"display_name":        "API E2E Remote Updated",
			"base_url":            "https://example.com",
			"entity_url_template": "https://example.com/entities/{entity_id}",
			"trust_level":         "trusted", "status": "active",
			"metadata": map[string]any{"updated": true},
		}, http.StatusOK)
	link := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/entities/%s/federation-links", baseURL, entityID),
		map[string]any{
			"remote_wiki_id": remoteID, "remote_entity_id": "remote-1",
			"remote_canonical_key": "concept:remote", "remote_label": "Remote",
			"relation_type": "same_as", "verification_status": "human_verified",
			"metadata": map[string]any{},
		}, http.StatusCreated)
	linkID := e2eUUID(t, link, "id")
	requestE2EMap(t, admin, http.MethodPut,
		fmt.Sprintf("%s/api/v1/federation-links/%s", baseURL, linkID),
		map[string]any{
			"remote_canonical_key": "concept:remote-updated",
			"remote_label":         "Remote Updated", "relation_type": "same_as",
			"verification_status": "human_verified", "status": "active",
			"metadata": map[string]any{"updated": true},
		}, http.StatusOK)
	for _, endpoint := range []string{
		"/api/v1/federated-wikis?include_disabled=true",
		"/api/v1/federation-links?page_size=10",
		fmt.Sprintf("/api/v1/entities/%s/federation-links", entityID),
		fmt.Sprintf("/api/v1/entities/%s/graph", entityID),
	} {
		requestE2EMap(t, admin, http.MethodGet, baseURL+endpoint, nil, http.StatusOK)
	}
	requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/entity-graph/rebuild", map[string]any{}, http.StatusOK)

	merge := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/entities/%s/merge", baseURL, secondEntityID),
		map[string]any{
			"target_entity_id": entityID, "reason": "API E2E duplicate",
		}, http.StatusOK)
	mergeID := e2eUUID(t, merge, "id")
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/entities/%s/merge", baseURL, secondEntityID),
		nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/entity-merges/%s/rollback", baseURL, mergeID),
		map[string]any{}, http.StatusOK)

	requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/fact-consistency-scans", map[string]any{}, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/fact-consistency-issues?page_size=20", nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/roles", nil, http.StatusOK)

	protection := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/page-protections", map[string]any{
			"page_id": pageID, "action_type": "edit", "required_role_key": "editor",
		}, http.StatusCreated)
	protectionID := e2eUUID(t, protection, "id")
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/page-protections?include_expired=true", nil, http.StatusOK)
	requestE2ENoBody(t, admin, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/page-protections/%s", baseURL, protectionID),
		http.StatusNoContent)

	tag := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/change-tags", map[string]any{
			"tag_key": "api-e2e-" + runID, "name": "API E2E",
			"description": "isolated workflow",
		}, http.StatusCreated)
	tagID := e2eUUID(t, tag, "id")
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/change-tags/%s/assignments", baseURL, tagID),
		map[string]any{"target_type": "proposal", "target_id": entityProposalID},
		http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/change-tags", nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/audit-events?page_size=20&change_batch_id=%s",
			baseURL, entityBatchID), nil, http.StatusOK)

	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/change-batches/%s/rollback", baseURL, claimBatchID),
		map[string]any{}, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/apply-queue?page_size=20", nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/proposals?page_size=20", nil, http.StatusOK)

	profiles := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/ai-trust-profiles", nil, http.StatusOK)
	if items, ok := profiles["items"].([]any); ok && len(items) > 0 {
		item, _ := items[0].(map[string]any)
		actorID := e2eUUID(t, item, "actor_id")
		requestE2EMap(t, admin, http.MethodPut,
			fmt.Sprintf("%s/api/v1/ai-trust-profiles/%s", baseURL, actorID),
			map[string]any{
				"trust_level": "assisted", "required_sample_percent": 100,
			}, http.StatusOK)
	}

	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/revision-storage", nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/revision-storage/archive",
		map[string]any{"limit": 10}, http.StatusOK)
	requestE2EMap(t, isolatedUser, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, pageID),
		nil, http.StatusNotFound)
	requestE2EMap(t, isolatedUser, http.MethodGet,
		fmt.Sprintf("%s/api/v1/entities/%s", baseURL, entityID),
		nil, http.StatusNotFound)
	_ = adminActor
}

func TestAPIBulkReviewE2E(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("API_E2E_BASE_URL"), "/")
	password := os.Getenv("API_E2E_PASSWORD")
	if baseURL == "" || password == "" {
		t.Skip("set API_E2E_BASE_URL and API_E2E_PASSWORD")
	}
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)
	admin, _ := apiE2EAdmin(t, baseURL, password)
	session := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/auth/session", nil, http.StatusOK)
	proposalID, _ := createEntityProposalE2E(
		t, admin, baseURL, e2eUUID(t, session, "wiki_id"), "bulk-"+runID,
	)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/proposals/%s/submit", baseURL, proposalID),
		map[string]any{}, http.StatusOK)

	batch := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/bulk-review-batches", map[string]any{
			"proposal_ids": []any{proposalID}, "sample_percent": 100,
			"force_full": false, "wave_size": 1,
		}, http.StatusCreated)
	batchID := e2eUUID(t, batch, "id")
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/bulk-review-batches?page_size=20",
		nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s", baseURL, batchID),
		nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s/proposals/%s/decision",
			baseURL, batchID, proposalID),
		map[string]any{"approve": true, "reason": "API E2E bulk approval"},
		http.StatusOK)
	finalized := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s/finalize", baseURL, batchID),
		map[string]any{}, http.StatusOK)
	if finalized["status"] != "ready" {
		t.Fatalf("bulk review status after finalize=%v, want ready", finalized["status"])
	}
	paused := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s/pause", baseURL, batchID),
		map[string]any{}, http.StatusOK)
	if paused["status"] != "paused" {
		t.Fatalf("bulk review status after pause=%v, want paused", paused["status"])
	}
	resumed := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s/resume", baseURL, batchID),
		map[string]any{}, http.StatusOK)
	if resumed["status"] != "ready" {
		t.Fatalf("bulk review status after resume=%v, want ready", resumed["status"])
	}
	wave := requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s/apply-next-wave",
			baseURL, batchID), map[string]any{}, http.StatusOK)
	if wave["status"] != "completed" {
		t.Fatalf("bulk review status after apply=%v, want completed", wave["status"])
	}
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/bulk-review-batches/%s/audit-events",
			baseURL, batchID), nil, http.StatusOK)
}

func TestAPIImportAndAIConfigE2E(t *testing.T) {
	baseURL := strings.TrimRight(os.Getenv("API_E2E_BASE_URL"), "/")
	password := os.Getenv("API_E2E_PASSWORD")
	if baseURL == "" || password == "" {
		t.Skip("set API_E2E_BASE_URL and API_E2E_PASSWORD")
	}
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)
	admin, _ := apiE2EAdmin(t, baseURL, password)

	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/account/ai-config", nil, http.StatusOK)
	configBody := map[string]any{
		"enabled": true, "provider": "openai-compatible",
		"base_url": "https://api-e2e.invalid/v1", "model": "api-e2e-model",
		"response_format": "json_schema", "max_input_tokens": 12800,
		"chunk_characters": 12800, "request_timeout_seconds": 5,
		"max_attempts": 1, "api_key": "api-e2e-not-a-real-key",
	}
	config := requestE2EMap(t, admin, http.MethodPut,
		baseURL+"/api/v1/account/ai-config", configBody, http.StatusOK)
	if config["api_key_configured"] != true {
		t.Fatalf("AI config did not report an encrypted credential: %#v", config)
	}
	if _, exposed := config["api_key"]; exposed {
		t.Fatal("AI config response exposed api_key")
	}
	delete(configBody, "api_key")
	configBody["api_key"] = ""
	config = requestE2EMap(t, admin, http.MethodPut,
		baseURL+"/api/v1/account/ai-config", configBody, http.StatusOK)
	if config["api_key_configured"] != true {
		t.Fatal("blank AI config update did not preserve the credential")
	}
	response := doE2ERequest(t, admin, http.MethodPost,
		baseURL+"/api/v1/account/ai-config/test", map[string]any{}, nil)
	testBody := readE2EBody(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusBadGateway &&
		response.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("AI config test status=%d want 502 or 504: %s",
			response.StatusCode, testBody)
	}
	configBody["enabled"] = false
	requestE2EMap(t, admin, http.MethodPut,
		baseURL+"/api/v1/account/ai-config", configBody, http.StatusOK)

	cancelled := requestE2EMapHeaders(t, admin, http.MethodPost,
		baseURL+"/api/v1/import-jobs", map[string]any{
			"job_type": "source_import",
			"config": map[string]any{
				"source": map[string]any{
					"kind": "url", "url": "https://example.com/api-e2e-" + runID,
				},
				"title": "API E2E Cancel " + runID,
			},
		}, http.Header{"Idempotency-Key": []string{uuid.NewString()}},
		http.StatusCreated)
	cancelledID := e2eUUID(t, cancelled, "id")
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/import-jobs/%s/cancel", baseURL, cancelledID),
		map[string]any{}, http.StatusOK)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/import-jobs/%s/retry", baseURL, cancelledID),
		map[string]any{}, http.StatusOK)
	requestE2EMap(t, admin, http.MethodPost,
		fmt.Sprintf("%s/api/v1/import-jobs/%s/cancel", baseURL, cancelledID),
		map[string]any{}, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/import-jobs/%s", baseURL, cancelledID),
		nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/import-jobs?status=cancelled&page_size=20",
		nil, http.StatusOK)

	configBody["enabled"] = true
	requestE2EMap(t, admin, http.MethodPut,
		baseURL+"/api/v1/account/ai-config", configBody, http.StatusOK)
	title := "API E2E Upload " + runID
	filename := "api-e2e-" + runID + ".txt"
	content := []byte("Anby Wiki API E2E evidence text.\nThis source validates immutable chunks.\n")
	uploadKey := uuid.NewString()
	upload := requestImportUploadE2E(
		t, admin, baseURL, filename, title, uploadKey, content, http.StatusCreated,
	)
	uploadID := e2eUUID(t, upload, "id")
	replayed := requestImportUploadE2E(
		t, admin, baseURL, filename, title, uploadKey, content, http.StatusCreated,
	)
	if e2eUUID(t, replayed, "id") != uploadID {
		t.Fatalf("idempotent upload returned a different job: %#v", replayed)
	}
	requestImportUploadE2E(
		t, admin, baseURL, filename, title, uploadKey,
		[]byte("different content must not replace the staged asset"),
		http.StatusConflict,
	)
	assets := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/assets?page_size=100", nil, http.StatusOK)
	assetItems, ok := assets["items"].([]any)
	if !ok {
		t.Fatalf("asset list has no items: %#v", assets)
	}
	expectedHash := fmt.Sprintf("%x", sha256.Sum256(content))
	foundAsset := false
	for _, rawAsset := range assetItems {
		asset, ok := rawAsset.(map[string]any)
		if !ok || asset["name"] != filename {
			continue
		}
		revision, ok := asset["current_revision"].(map[string]any)
		if !ok || revision["content_hash"] != expectedHash {
			t.Fatalf("idempotency mismatch changed the staged asset: %#v", asset)
		}
		foundAsset = true
		break
	}
	if !foundAsset {
		t.Fatalf("staged upload asset %q was not listed", filename)
	}
	detail := waitForE2EImportTerminal(t, admin,
		fmt.Sprintf("%s/api/v1/import-jobs/%s", baseURL, uploadID))
	job, ok := detail["job"].(map[string]any)
	if !ok {
		t.Fatalf("import detail has no job: %#v", detail)
	}
	sourceVersionID := e2eUUID(t, job, "source_version_id")
	chunks := requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/source-versions/%s/chunks?page_size=20",
			baseURL, sourceVersionID), nil, http.StatusOK)
	items, ok := chunks["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("parsed import exposed no source chunks: %#v", chunks)
	}
	citation := requestE2EMap(t, admin, http.MethodPost,
		baseURL+"/api/v1/citations",
		map[string]any{"source_version_id": sourceVersionID},
		http.StatusCreated)
	citationID := e2eUUID(t, citation, "id")
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/citations/%s", baseURL, citationID),
		nil, http.StatusOK)
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/citations/%s/usages?page_size=20",
			baseURL, citationID), nil, http.StatusOK)

	sources := requestE2EMap(t, admin, http.MethodGet,
		baseURL+"/api/v1/sources?q="+url.QueryEscape(title)+"&page_size=20",
		nil, http.StatusOK)
	sourceItems, ok := sources["items"].([]any)
	if !ok || len(sourceItems) == 0 {
		t.Fatalf("import source was not discoverable: %#v", sources)
	}
	source, ok := sourceItems[0].(map[string]any)
	if !ok {
		t.Fatalf("invalid source item: %#v", sourceItems[0])
	}
	sourceID := e2eUUID(t, source, "id")
	requestE2EMap(t, admin, http.MethodGet,
		fmt.Sprintf("%s/api/v1/sources/%s/versions?page_size=20",
			baseURL, sourceID), nil, http.StatusOK)
}

func testPageWorkflow(
	t *testing.T,
	client *http.Client,
	baseURL, runID string,
) {
	t.Helper()
	first := requestE2EMap(t, client, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{"namespace": "main", "title": "API E2E A " + runID,
			"language": "en", "content_model": "block-v1"}, http.StatusCreated)
	second := requestE2EMap(t, client, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{"namespace": "main", "title": "API E2E B " + runID,
			"language": "en", "content_model": "block-v1"}, http.StatusCreated)
	draft := requestE2EMap(t, client, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{"namespace": "main", "title": "API E2E Draft " + runID,
			"language": "en", "content_model": "block-v1"}, http.StatusCreated)
	firstID := e2eUUID(t, first, "id")
	secondID := e2eUUID(t, second, "id")
	draftID := e2eUUID(t, draft, "id")
	firstHeading := uuid.New()
	secondHeading := uuid.New()

	firstRevision := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, firstID),
		map[string]any{
			"ast":     documentE2E(firstHeading, "API E2E Section", "first revision"),
			"summary": "api e2e first",
		}, http.StatusCreated)
	secondRevision := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, secondID),
		map[string]any{
			"ast":     documentE2E(secondHeading, "Target Section", "target"),
			"summary": "api e2e target",
		}, http.StatusCreated)
	firstRevisionID := e2eUUID(t, firstRevision, "id")
	secondRevisionID := e2eUUID(t, secondRevision, "id")

	updatedRevision := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, firstID),
		map[string]any{
			"expected_revision_id": firstRevisionID,
			"ast":                  documentE2E(firstHeading, "API E2E Section", "second revision"),
			"summary":              "api e2e second",
		}, http.StatusCreated)
	updatedRevisionID := e2eUUID(t, updatedRevision, "id")

	publishedCatalog := requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/pages?page_size=10", nil, http.StatusOK)
	if e2eCatalogContainsPage(publishedCatalog, draftID) {
		t.Fatalf("default page catalog includes unpublished draft %s", draftID)
	}
	draftCatalog := requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/pages?status=draft&page_size=20", nil, http.StatusOK)
	if !e2eCatalogContainsPage(draftCatalog, draftID) {
		t.Fatalf("draft page catalog does not include %s: %#v", draftID, draftCatalog)
	}
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s", baseURL, firstID), nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/pages/by-title?namespace=main&title="+
			url.QueryEscape("API E2E A "+runID), nil, http.StatusOK)
	renamedTitle := "API E2E A Renamed " + runID
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/rename", baseURL, firstID),
		map[string]any{"title": renamedTitle}, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/pages/by-title?namespace=main&title="+
			url.QueryEscape(renamedTitle), nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/pages/search?q="+url.QueryEscape(renamedTitle),
		nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/search/capabilities", nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions?page_size=10", baseURL, firstID),
		nil, http.StatusOK)
	detail := requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions/%s",
			baseURL, firstID, updatedRevisionID), nil, http.StatusOK)
	preview := requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions/%s?include_render=true",
			baseURL, firstID, updatedRevisionID), nil, http.StatusOK)
	if detail["html"] != nil || preview["renderer_version"] == nil ||
		!strings.Contains(fmt.Sprint(preview["html"]), "data-history-block-id=") ||
		fmt.Sprint(preview["ast_json"]) != fmt.Sprint(detail["ast_json"]) {
		t.Fatal("historical preview must be opt-in and preserve the immutable AST")
	}
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions/%s?include_render=invalid",
			baseURL, firstID, updatedRevisionID), nil, http.StatusBadRequest)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions/%s?include_render=true",
			baseURL, secondID, updatedRevisionID), nil, http.StatusNotFound)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/diff?from=%s&to=%s",
			baseURL, firstID, firstRevisionID, updatedRevisionID), nil, http.StatusOK)
	testPageProposalPreviewE2E(
		t, client, baseURL, firstID, updatedRevisionID,
	)
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/rollback", baseURL, firstID),
		map[string]any{"target_revision_id": firstRevisionID, "summary": "api e2e rollback"},
		http.StatusCreated)

	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/redirect", baseURL, secondID),
		map[string]any{"target": map[string]any{
			"kind": "page", "target_page_id": firstID,
		}}, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/redirect", baseURL, secondID),
		nil, http.StatusOK)
	requestE2ENoBody(t, client, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/pages/%s/redirect", baseURL, secondID),
		http.StatusNoContent)

	slug := waitForE2EOutline(t, client,
		fmt.Sprintf("%s/api/v1/pages/%s/outline", baseURL, firstID),
		firstHeading)
	sectionKey := waitForE2ESections(t, client,
		fmt.Sprintf("%s/api/v1/pages/%s/sections", baseURL, firstID),
		firstHeading)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/sections/%s",
			baseURL, firstID, url.PathEscape(sectionKey)), nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/section-locator/%s",
			baseURL, firstID, firstHeading), nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/anchors/%s",
			baseURL, firstID, url.PathEscape(slug)), nil, http.StatusOK)
	legacyBlockID := uuid.New()
	requestE2EMap(t, client, http.MethodPut,
		fmt.Sprintf("%s/api/v1/pages/%s/block-redirects/%s",
			baseURL, firstID, legacyBlockID),
		map[string]any{
			"target_page_id": firstID, "target_block_id": firstHeading,
		}, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/pages/%s/block-redirects", baseURL, firstID),
		nil, http.StatusOK)
	requestE2ENoBody(t, client, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/pages/%s/block-redirects/%s",
			baseURL, firstID, legacyBlockID), http.StatusNoContent)

	_ = waitForE2EOutline(t, client,
		fmt.Sprintf("%s/api/v1/pages/%s/outline", baseURL, firstID),
		firstHeading)
	for _, endpoint := range []string{
		fmt.Sprintf("/api/v1/pages/%s/backlinks?page_size=10", firstID),
		fmt.Sprintf("/api/v1/pages/%s/references", firstID),
		fmt.Sprintf("/api/v1/pages/%s/related", firstID),
		fmt.Sprintf("/api/v1/pages/%s/sections", firstID),
		fmt.Sprintf("/api/v1/pages/%s/collections", firstID),
	} {
		requestE2EMap(t, client, http.MethodGet, baseURL+endpoint, nil, http.StatusOK)
	}

	_ = secondRevisionID
}

func testAssetWorkflow(t *testing.T, client *http.Client, baseURL, runID string) {
	t.Helper()
	png, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
	)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "api-e2e.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, writeErr := part.Write(png); writeErr != nil {
		t.Fatal(writeErr)
	}
	if writeErr := writer.WriteField("name", "API E2E Asset "+runID); writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	request, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/assets", &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("upload asset status=%d: %s",
			response.StatusCode, readE2EBody(response.Body))
	}
	var asset map[string]any
	if err := json.NewDecoder(response.Body).Decode(&asset); err != nil {
		t.Fatal(err)
	}
	revision, ok := asset["current_revision"].(map[string]any)
	if !ok {
		t.Fatalf("asset has no current_revision: %#v", asset)
	}
	revisionID := e2eUUID(t, revision, "id")
	requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/assets?page_size=10", nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/assets/revisions/%s", baseURL, revisionID),
		nil, http.StatusOK)
	response = doE2ERequest(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/assets/revisions/%s/content", baseURL, revisionID),
		nil, nil)
	assertE2EStatus(t, response, http.StatusOK)
}

func requestImportUploadE2E(
	t *testing.T,
	client *http.Client,
	baseURL, filename, title, key string,
	content []byte,
	expectedStatus int,
) map[string]any {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"title": title, "instructions": "API E2E evidence import",
		"route_mode": "auto",
	} {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(
		http.MethodPost, baseURL+"/api/v1/import-jobs/uploads", &body,
	)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Idempotency-Key", key)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != expectedStatus {
		t.Fatalf("upload import status=%d want=%d: %s",
			response.StatusCode, expectedStatus, readE2EBody(response.Body))
	}
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func waitForE2EImportTerminal(
	t *testing.T,
	client *http.Client,
	endpoint string,
) map[string]any {
	t.Helper()
	var lastStatus int
	var lastBody string
	for range 120 {
		response := doE2ERequest(t, client, http.MethodGet, endpoint, nil, nil)
		lastStatus = response.StatusCode
		lastBody = readE2EBody(response.Body)
		response.Body.Close()
		if lastStatus == http.StatusOK {
			var detail map[string]any
			if json.Unmarshal([]byte(lastBody), &detail) == nil {
				if job, ok := detail["job"].(map[string]any); ok {
					switch job["status"] {
					case "succeeded", "failed", "cancelled":
						return detail
					}
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("GET %s did not reach a terminal import state; status=%d: %s",
		endpoint, lastStatus, lastBody)
	return nil
}

func testSourceWorkflow(t *testing.T, client *http.Client, baseURL, runID string) {
	t.Helper()
	source := requestE2EMap(t, client, http.MethodPost,
		baseURL+"/api/v1/sources", map[string]any{
			"source_type": "webpage",
			"url":         "https://example.com/api-e2e-" + runID,
			"title":       "API E2E Source " + runID,
			"metadata":    map[string]any{"e2e": true},
		}, http.StatusCreated)
	sourceID := e2eUUID(t, source, "id")
	requestE2EMap(t, client, http.MethodGet,
		baseURL+"/api/v1/sources?page_size=10", nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/sources/%s", baseURL, sourceID), nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/sources/%s/versions?page_size=10", baseURL, sourceID),
		nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/sources/%s/usages?page_size=10", baseURL, sourceID),
		nil, http.StatusOK)
	page := requestE2EMap(t, client, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{"namespace": "main", "title": "Source Usage " + runID},
		http.StatusCreated)
	pageID := e2eUUID(t, page, "id")
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/sources/%s/usages/%s?page_size=10",
			baseURL, sourceID, pageID), nil, http.StatusOK)
}

func testDatasetWorkflow(t *testing.T, client *http.Client, baseURL, runID string) {
	t.Helper()
	dataset := requestE2EMap(t, client, http.MethodPost,
		baseURL+"/api/v1/datasets", map[string]any{
			"name": "API E2E Dataset " + runID,
			"schema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":   map[string]any{"type": "string"},
					"status": map[string]any{"type": "string"},
					"score":  map[string]any{"type": "number"},
					"due":    map[string]any{"type": "string", "format": "date"},
				},
				"required": []string{"name"}, "additionalProperties": false,
			},
		}, http.StatusCreated)
	datasetID := e2eUUID(t, dataset, "id")
	record := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/datasets/%s/records", baseURL, datasetID),
		map[string]any{"values": map[string]any{"name": "first"}}, http.StatusCreated)
	recordID := e2eUUID(t, record, "id")
	requestE2EMap(t, client, http.MethodPut,
		fmt.Sprintf("%s/api/v1/dataset-records/%s", baseURL, recordID),
		map[string]any{"values": map[string]any{"name": "updated"}}, http.StatusOK)
	view := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/datasets/%s/views", baseURL, datasetID),
		map[string]any{
			"name": "API E2E View", "view_type": "table",
			"config": map[string]any{"columns": []string{"name"}},
		}, http.StatusCreated)
	viewID := e2eUUID(t, view, "id")
	board := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/datasets/%s/views", baseURL, datasetID),
		map[string]any{
			"name": "API E2E Board", "view_type": "board",
			"config": map[string]any{
				"columns": []string{"name", "status", "score", "due"},
				"filter": map[string]any{
					"logic": "and",
					"conditions": []any{
						map[string]any{"field": "name", "operator": "contains", "value": "up"},
						map[string]any{
							"logic": "or",
							"conditions": []any{
								map[string]any{"field": "score", "operator": "gte", "value": 0},
								map[string]any{"field": "due", "operator": "before", "value": "2030-01-01"},
							},
						},
					},
				},
				"sorts": []any{
					map[string]any{"field": "score", "direction": "desc"},
					map[string]any{"field": "name", "direction": "asc"},
				},
				"groups": []any{
					map[string]any{
						"field": "status", "display": "expanded",
						"sort_direction": "asc", "options": []any{"todo", "done"},
					},
				},
				"title_field": "name",
			},
		}, http.StatusCreated)
	boardID := e2eUUID(t, board, "id")
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/dataset-views/%s/query?page_size=10", baseURL, boardID),
		map[string]any{
			"filter": map[string]any{
				"field": "name", "operator": "not_empty",
			},
		}, http.StatusOK)
	form := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/datasets/%s/views", baseURL, datasetID),
		map[string]any{
			"name": "API E2E Form", "view_type": "form",
			"config": map[string]any{
				"columns":     []string{"name", "status", "due"},
				"form_fields": []string{"name", "status", "due"},
				"public":      true,
			},
		}, http.StatusCreated)
	formID := e2eUUID(t, form, "id")
	requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/public/dataset-forms/%s", baseURL, formID),
		nil, http.StatusOK)
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/public/dataset-forms/%s/submissions", baseURL, formID),
		map[string]any{"values": map[string]any{
			"name": "public", "status": "todo", "due": "2029-01-02",
		}}, http.StatusCreated)
	for _, endpoint := range []string{
		"/api/v1/datasets?page_size=10",
		fmt.Sprintf("/api/v1/datasets/%s", datasetID),
		fmt.Sprintf("/api/v1/datasets/%s/records?page_size=10", datasetID),
		fmt.Sprintf("/api/v1/datasets/%s/views", datasetID),
		fmt.Sprintf("/api/v1/dataset-views/%s", viewID),
		fmt.Sprintf("/api/v1/dataset-views/%s/records?page_size=10", viewID),
	} {
		requestE2EMap(t, client, http.MethodGet, baseURL+endpoint, nil, http.StatusOK)
	}
}

func testComponentWorkflow(t *testing.T, client *http.Client, baseURL, runID string) {
	t.Helper()
	component := requestE2EMap(t, client, http.MethodPost,
		baseURL+"/api/v1/components", map[string]any{
			"component_key": "api-e2e-" + runID,
			"name":          "API E2E Component " + runID,
		}, http.StatusCreated)
	componentID := e2eUUID(t, component, "id")
	versionBody := map[string]any{
		"props_schema": map[string]any{
			"type": "object", "additionalProperties": true,
		},
		"renderer_ref": "builtin.key_value",
	}
	version := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/components/%s/versions", baseURL, componentID),
		versionBody, http.StatusCreated)
	versionNumber := int(version["version"].(float64))
	requestE2EMap(t, client, http.MethodPut,
		fmt.Sprintf("%s/api/v1/components/%s/versions/%d",
			baseURL, componentID, versionNumber), versionBody, http.StatusOK)
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/components/%s/versions/%d/preview",
			baseURL, componentID, versionNumber),
		map[string]any{"props": map[string]any{"name": "value"}}, http.StatusOK)
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/components/%s/versions/%d/publish",
			baseURL, componentID, versionNumber), map[string]any{}, http.StatusOK)
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/components/%s/versions/%d/deprecate",
			baseURL, componentID, versionNumber), map[string]any{}, http.StatusOK)
	for _, endpoint := range []string{
		"/api/v1/components?page_size=10",
		fmt.Sprintf("/api/v1/components/%s", componentID),
		fmt.Sprintf("/api/v1/components/%s/versions", componentID),
		fmt.Sprintf("/api/v1/components/%s/usages?page_size=10", componentID),
	} {
		requestE2EMap(t, client, http.MethodGet, baseURL+endpoint, nil, http.StatusOK)
	}
}

func testCollectionWorkflow(t *testing.T, client *http.Client, baseURL, runID string) {
	t.Helper()
	page := requestE2EMap(t, client, http.MethodPost, baseURL+"/api/v1/pages",
		map[string]any{"namespace": "main", "title": "Collection Page " + runID},
		http.StatusCreated)
	pageID := e2eUUID(t, page, "id")
	headingID := uuid.New()
	revision := requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/pages/%s/revisions", baseURL, pageID),
		map[string]any{"ast": documentE2E(headingID, "Collection", "member")},
		http.StatusCreated)
	revisionID := e2eUUID(t, revision, "id")
	collection := requestE2EMap(t, client, http.MethodPost,
		baseURL+"/api/v1/collections", map[string]any{
			"collection_type": "manual", "title": "API E2E Collection " + runID,
		}, http.StatusCreated)
	collectionID := e2eUUID(t, collection, "id")
	requestE2ENoBody(t, client, http.MethodPut,
		fmt.Sprintf("%s/api/v1/collections/%s/members", baseURL, collectionID),
		http.StatusNoContent, map[string]any{"items": []any{map[string]any{
			"member_type": "page", "page_id": pageID,
			"sort_key": "0001", "source_revision_id": revisionID,
		}}})
	for _, endpoint := range []string{
		"/api/v1/collections?page_size=10",
		fmt.Sprintf("/api/v1/collections/%s", collectionID),
		fmt.Sprintf("/api/v1/collections/%s/members?page_size=10", collectionID),
		fmt.Sprintf("/api/v1/pages/%s/collections", pageID),
	} {
		requestE2EMap(t, client, http.MethodGet, baseURL+endpoint, nil, http.StatusOK)
	}
	rule := requestE2EMap(t, client, http.MethodPost,
		baseURL+"/api/v1/collections", map[string]any{
			"collection_type": "rule", "title": "API E2E Rule " + runID,
			"query": map[string]any{
				"version": 1, "kind": "entity_type", "entity_type": "concept",
			},
		}, http.StatusCreated)
	ruleID := e2eUUID(t, rule, "id")
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/collections/%s/rebuild", baseURL, ruleID),
		map[string]any{"source_revision_id": revisionID}, http.StatusOK)
}

func createEntityThroughProposalE2E(
	t *testing.T,
	proposer, reviewer *http.Client,
	baseURL string,
	wikiID uuid.UUID,
	suffix string,
) (uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	proposalID, entityID := createEntityProposalE2E(
		t, proposer, baseURL, wikiID, suffix,
	)
	result := approveAndApplyProposalE2E(
		t, proposer, reviewer, baseURL, proposalID,
	)
	entityIDs := e2eUUIDSlice(t, result, "entity_ids")
	if len(entityIDs) != 1 || entityIDs[0] != entityID {
		t.Fatalf("apply entity ids=%v want=%s", entityIDs, entityID)
	}
	return entityID, e2eUUID(t, result, "change_batch_id"), proposalID
}

func testPageProposalPreviewE2E(
	t *testing.T,
	client *http.Client,
	baseURL string,
	pageID, baseRevisionID uuid.UUID,
) {
	t.Helper()
	proposal := requestE2EMapHeaders(
		t, client, http.MethodPost, baseURL+"/api/v1/proposals",
		map[string]any{
			"target_type": "page", "target_id": pageID,
			"base_revision_id": baseRevisionID, "risk_level": "medium",
		},
		http.Header{"Idempotency-Key": []string{uuid.NewString()}},
		http.StatusCreated,
	)
	proposalID := e2eUUID(t, proposal, "id")
	requestE2EMap(t, client, http.MethodPost,
		fmt.Sprintf("%s/api/v1/proposals/%s/operations", baseURL, proposalID),
		map[string]any{
			"schema_version": 1, "operation_type": "insert_block",
			"base":          map[string]any{"revision_id": baseRevisionID},
			"target":        map[string]any{"page_id": pageID},
			"expected_hash": nil,
			"evidence": []any{
				map[string]any{"note": "API E2E read-only preview"},
			},
			"risk": map[string]any{
				"level": "medium", "reasons": []string{"api e2e preview"},
			},
			"payload": map[string]any{
				"index": 2,
				"block": map[string]any{
					"id": uuid.New(), "type": "paragraph",
					"content": []any{
						map[string]any{"type": "text", "text": "preview only"},
					},
				},
			},
		}, http.StatusCreated)
	preview := requestE2EMap(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/v1/proposals/%s/preview", baseURL, proposalID),
		nil, http.StatusOK)
	impact, ok := preview["impact"].(map[string]any)
	if !ok || impact["added_blocks"] != float64(1) {
		t.Fatalf("proposal preview impact=%#v, want one added block", preview["impact"])
	}
}

func createEntityProposalE2E(
	t *testing.T,
	proposer *http.Client,
	baseURL string,
	wikiID uuid.UUID,
	suffix string,
) (uuid.UUID, uuid.UUID) {
	t.Helper()
	entityID := uuid.New()
	proposal := requestE2EMapHeaders(
		t, proposer, http.MethodPost, baseURL+"/api/v1/proposals",
		map[string]any{
			"target_type": "entity", "risk_level": "medium",
			"base_state_version": 0,
		},
		http.Header{"Idempotency-Key": []string{uuid.NewString()}},
		http.StatusCreated,
	)
	proposalID := e2eUUID(t, proposal, "id")
	requestE2EMap(t, proposer, http.MethodPost,
		fmt.Sprintf("%s/api/v1/proposals/%s/operations", baseURL, proposalID),
		map[string]any{
			"schema_version": 1, "operation_type": "create_entity",
			"base": map[string]any{"state_version": 0},
			"target": map[string]any{
				"wiki_id":   wikiID,
				"entity_id": entityID,
			},
			"expected_hash": nil,
			"evidence":      []any{map[string]any{"note": "API E2E isolated entity"}},
			"risk": map[string]any{
				"level": "medium", "reasons": []string{"api e2e review"},
			},
			"payload": map[string]any{
				"type_key": "concept", "canonical_key": "api-e2e-" + suffix,
				"labels": []any{map[string]any{
					"language": "und", "label": "API E2E " + suffix,
					"description": "", "is_primary": true,
				}},
			},
		}, http.StatusCreated)
	return proposalID, entityID
}

func createClaimThroughProposalE2E(
	t *testing.T,
	proposer, reviewer *http.Client,
	baseURL string,
	entityID uuid.UUID,
) (uuid.UUID, uuid.UUID) {
	t.Helper()
	proposal := requestE2EMapHeaders(
		t, proposer, http.MethodPost, baseURL+"/api/v1/proposals",
		map[string]any{
			"target_type": "entity", "target_id": entityID,
			"risk_level": "medium", "base_state_version": 0,
		},
		http.Header{"Idempotency-Key": []string{uuid.NewString()}},
		http.StatusCreated,
	)
	proposalID := e2eUUID(t, proposal, "id")
	requestE2EMap(t, proposer, http.MethodPost,
		fmt.Sprintf("%s/api/v1/proposals/%s/operations", baseURL, proposalID),
		map[string]any{
			"schema_version": 1, "operation_type": "create_claim",
			"base":          map[string]any{"state_version": 0},
			"target":        map[string]any{"entity_id": entityID},
			"expected_hash": nil,
			"evidence":      []any{map[string]any{"note": "API E2E isolated claim"}},
			"risk": map[string]any{
				"level": "medium", "reasons": []string{"api e2e review"},
			},
			"payload": map[string]any{
				"property_key": "release_date",
				"value":        map[string]any{"date": "2026-08-18"},
				"qualifiers":   map[string]any{}, "rank": "normal",
				"origin_type": "human", "citation_ids": []any{},
			},
		}, http.StatusCreated)
	result := approveAndApplyProposalE2E(
		t, proposer, reviewer, baseURL, proposalID,
	)
	claimIDs := e2eUUIDSlice(t, result, "claim_ids")
	if len(claimIDs) != 1 {
		t.Fatalf("apply claim ids=%v, want one", claimIDs)
	}
	return claimIDs[0], e2eUUID(t, result, "change_batch_id")
}

func approveAndApplyProposalE2E(
	t *testing.T,
	proposer, reviewer *http.Client,
	baseURL string,
	proposalID uuid.UUID,
) map[string]any {
	t.Helper()
	requestE2EMap(t, proposer, http.MethodGet,
		fmt.Sprintf("%s/api/v1/proposals/%s", baseURL, proposalID),
		nil, http.StatusOK)
	submitted := requestE2EMap(t, proposer, http.MethodPost,
		fmt.Sprintf("%s/api/v1/proposals/%s/submit", baseURL, proposalID),
		map[string]any{}, http.StatusOK)
	if rawTask, ok := submitted["review_task"]; ok && rawTask != nil {
		task, ok := rawTask.(map[string]any)
		if !ok {
			t.Fatalf("invalid review_task: %#v", rawTask)
		}
		taskID := e2eUUID(t, task, "id")
		requestE2EMap(t, reviewer, http.MethodGet,
			baseURL+"/api/v1/review-tasks?page_size=100", nil, http.StatusOK)
		requestE2EMap(t, reviewer, http.MethodPost,
			fmt.Sprintf("%s/api/v1/review-tasks/%s/decision", baseURL, taskID),
			map[string]any{"approve": true, "reason": "API E2E approval"},
			http.StatusOK)
	}
	requestE2EMap(t, reviewer, http.MethodGet,
		baseURL+"/api/v1/apply-queue?page_size=100", nil, http.StatusOK)
	return requestE2EMap(t, reviewer, http.MethodPost,
		fmt.Sprintf("%s/api/v1/proposals/%s/apply", baseURL, proposalID),
		map[string]any{}, http.StatusOK)
}

func documentE2E(headingID uuid.UUID, heading, paragraph string) map[string]any {
	return map[string]any{
		"type": "document", "schema_version": 1,
		"children": []any{
			map[string]any{
				"id": headingID, "type": "heading", "level": 2,
				"content": []any{map[string]any{"type": "text", "text": heading}},
			},
			map[string]any{
				"id": uuid.New(), "type": "paragraph",
				"content": []any{map[string]any{"type": "text", "text": paragraph}},
			},
		},
	}
}

func requestE2EMapHeaders(
	t *testing.T,
	client *http.Client,
	method, endpoint string,
	body any,
	headers http.Header,
	wantStatus int,
) map[string]any {
	t.Helper()
	response := doE2ERequest(t, client, method, endpoint, body, headers)
	defer response.Body.Close()
	if response.StatusCode != wantStatus {
		t.Fatalf("%s %s status=%d want=%d: %s",
			method, endpoint, response.StatusCode, wantStatus,
			readE2EBody(response.Body))
	}
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode %s %s: %v", method, endpoint, err)
	}
	return result
}

func requestE2EMap(
	t *testing.T,
	client *http.Client,
	method, endpoint string,
	body any,
	wantStatus int,
) map[string]any {
	t.Helper()
	response := doE2ERequest(t, client, method, endpoint, body, nil)
	defer response.Body.Close()
	if response.StatusCode != wantStatus {
		t.Fatalf("%s %s status=%d want=%d: %s",
			method, endpoint, response.StatusCode, wantStatus,
			readE2EBody(response.Body))
	}
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode %s %s: %v", method, endpoint, err)
	}
	return result
}

func requestE2ENoBody(
	t *testing.T,
	client *http.Client,
	method, endpoint string,
	wantStatus int,
	body ...any,
) {
	t.Helper()
	var payload any
	if len(body) > 0 {
		payload = body[0]
	}
	response := doE2ERequest(t, client, method, endpoint, payload, nil)
	assertE2EStatus(t, response, wantStatus)
}

func e2eUUID(t *testing.T, value map[string]any, key string) uuid.UUID {
	t.Helper()
	raw, ok := value[key].(string)
	if !ok {
		t.Fatalf("%s is not a string UUID in %#v", key, value)
	}
	parsed, err := uuid.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", key, err)
	}
	return parsed
}

func e2eCatalogContainsPage(value map[string]any, pageID uuid.UUID) bool {
	items, ok := value["items"].([]any)
	if !ok {
		return false
	}
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if item["id"] == pageID.String() {
			return true
		}
	}
	return false
}

func e2eUUIDSlice(t *testing.T, value map[string]any, key string) []uuid.UUID {
	t.Helper()
	raw, ok := value[key].([]any)
	if !ok {
		t.Fatalf("%s is not an array in %#v", key, value)
	}
	result := make([]uuid.UUID, len(raw))
	for index, item := range raw {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("%s[%d] is not a UUID string", key, index)
		}
		parsed, err := uuid.Parse(text)
		if err != nil {
			t.Fatalf("parse %s[%d]: %v", key, index, err)
		}
		result[index] = parsed
	}
	return result
}

func waitForE2EOutline(
	t *testing.T,
	client *http.Client,
	endpoint string,
	headingID uuid.UUID,
) string {
	t.Helper()
	var lastStatus int
	var lastBody string
	for range 30 {
		response := doE2ERequest(t, client, http.MethodGet, endpoint, nil, nil)
		lastStatus = response.StatusCode
		lastBody = readE2EBody(response.Body)
		response.Body.Close()
		if lastStatus == http.StatusOK {
			var outline struct {
				Items []struct {
					HeadingBlockID uuid.UUID `json:"heading_block_id"`
					Slug           string    `json:"slug"`
				} `json:"items"`
			}
			if json.Unmarshal([]byte(lastBody), &outline) == nil {
				for _, item := range outline.Items {
					if item.HeadingBlockID == headingID {
						return item.Slug
					}
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("GET %s did not expose heading %s; status=%d: %s",
		endpoint, headingID, lastStatus, lastBody)
	return ""
}

func waitForE2ESections(
	t *testing.T,
	client *http.Client,
	endpoint string,
	headingID uuid.UUID,
) string {
	t.Helper()
	var lastStatus int
	var lastBody string
	for range 30 {
		response := doE2ERequest(t, client, http.MethodGet, endpoint, nil, nil)
		lastStatus = response.StatusCode
		lastBody = readE2EBody(response.Body)
		response.Body.Close()
		if lastStatus == http.StatusOK {
			var manifest struct {
				Ready bool `json:"ready"`
				Items []struct {
					Key            string    `json:"key"`
					HeadingBlockID uuid.UUID `json:"heading_block_id"`
				} `json:"items"`
			}
			if json.Unmarshal([]byte(lastBody), &manifest) == nil && manifest.Ready {
				for _, item := range manifest.Items {
					if item.HeadingBlockID == headingID {
						return item.Key
					}
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("GET %s did not expose section for heading %s; status=%d: %s",
		endpoint, headingID, lastStatus, lastBody)
	return ""
}
