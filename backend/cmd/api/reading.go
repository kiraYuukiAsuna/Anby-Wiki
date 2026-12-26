// 页面阅读 API handlers（M1-T06）：按当前登录 Wiki 的标题/别名/ID
// 读取当前 Revision；
// HTML 优先取 RenderedPage 投影（M3-T05），未命中时直连 ContentSnapshot 实时渲染兜底。
// 重定向跟随与错误语义见契约 openapi.yaml。
package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/governance"
	"github.com/anby/wiki/backend/internal/page"
	"github.com/anby/wiki/backend/internal/platform/httpx"
	"github.com/anby/wiki/backend/internal/projection"
	"github.com/anby/wiki/backend/internal/render"
)

type ReadAPI struct {
	pages    *page.Service
	sections *projection.Queries
	dynamic  render.DynamicRenderer
	auth     *governance.AuthorizationService
}

func NewReadAPI(
	pages *page.Service,
	sectionQueries ...*projection.Queries,
) *ReadAPI {
	api := &ReadAPI{pages: pages}
	if len(sectionQueries) > 0 {
		api.sections = sectionQueries[0]
	}
	return api
}

// WithDynamicRenderer equips the authoritative snapshot fallback with the
// same trusted Component/Claim resolver used by projection workers.
func (a *ReadAPI) WithDynamicRenderer(
	dynamic render.DynamicRenderer,
) *ReadAPI {
	a.dynamic = dynamic
	return a
}

func (a *ReadAPI) WithAuthorization(auth *governance.AuthorizationService) *ReadAPI {
	a.auth = auth
	return a
}

// ---- 响应 DTO（与 contracts/openapi/openapi.yaml 对应，契约为准）----

// pageContentResponse 已发布页面的内容：当前 Revision 元信息 + canonical AST + 渲染 HTML。
type pageContentResponse struct {
	Revision        revisionResponse `json:"revision"`
	DeliveryMode    string           `json:"delivery_mode"`
	SectionCount    int              `json:"section_count"`
	AST             *json.RawMessage `json:"ast_json"`
	HTML            *string          `json:"html"`
	RendererVersion string           `json:"renderer_version"`
}

// redirectResponse 重定向跟随信息：响应返回的是落地页，from_* 回显请求命中的源页面。
type redirectResponse struct {
	FromPageID uuid.UUID                  `json:"from_page_id"`
	FromTitle  string                     `json:"from_title"`
	Target     pageRedirectTargetResponse `json:"target"`
	Resolved   bool                       `json:"resolved"`
	Hops       int                        `json:"hops"`
}

// pageWithContentResponse 阅读端点响应（PageWithContent）。
// Content 为 null 表示页面已创建但未发布过；Redirect 仅在跟随了重定向时出现。
type pageWithContentResponse struct {
	Page       pageResponse         `json:"page"`
	Content    *pageContentResponse `json:"content"`
	ViaAlias   bool                 `json:"via_alias"`
	CanEdit    bool                 `json:"can_edit"`
	AliasTitle string               `json:"alias_title,omitempty"`
	Redirect   *redirectResponse    `json:"redirect,omitempty"`
}

type pageCatalogItemResponse struct {
	pageResponse
	NamespaceKey string `json:"namespace_key"`
}

type pageCatalogResponse struct {
	Items      []pageCatalogItemResponse `json:"items"`
	NextCursor *string                   `json:"next_cursor"`
	Total      int                       `json:"total"`
}

// ---- handlers ----

// listPages GET /api/v1/pages?status=&sort=&page=&cursor=&page_size= exposes the
// Page directory used by the Wiki home and all-pages browser.
func (a *ReadAPI) listPages(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageSizeFrom(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	pageNumber := 0
	if query.Has("page") {
		var err error
		pageNumber, err = strconv.Atoi(query.Get("page"))
		if err != nil || pageNumber < 1 || pageNumber > page.MaxCatalogPageNumber || query.Get("cursor") != "" {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest,
				"page 必须是 1.."+strconv.Itoa(page.MaxCatalogPageNumber)+" 的整数，且不能与 cursor 同时使用")
			return
		}
	}
	wikiID := wikiIDFromRequest(r)
	var result *page.CatalogPage
	var err error
	if a.auth == nil {
		result, err = a.pages.ListCatalogPages(
			r.Context(), wikiID, query.Get("status"),
			query.Get("sort"),
			query.Get("cursor"), limit, pageNumber,
		)
	} else {
		actorID, ok := actorIDFrom(w, r)
		if !ok {
			return
		}
		hasWikiAccess, accessErr := a.auth.HasWikiAccess(
			r.Context(), actorID, wikiID,
		)
		if accessErr != nil {
			serviceError(w, r, accessErr)
			return
		}
		if hasWikiAccess {
			result, err = a.pages.ListCatalogPages(
				r.Context(), wikiID, query.Get("status"),
				query.Get("sort"),
				query.Get("cursor"), limit, pageNumber,
			)
		} else {
			result, err = a.pages.ListSharedCatalogPages(
				r.Context(), wikiID, actorID, query.Get("status"),
				query.Get("sort"),
				query.Get("cursor"), limit, pageNumber,
			)
		}
	}
	if err != nil {
		serviceError(w, r, err)
		return
	}
	items := make([]pageCatalogItemResponse, len(result.Items))
	for index := range result.Items {
		items[index] = pageCatalogItemResponse{
			pageResponse: toPageResponse(&result.Items[index].Page),
			NamespaceKey: result.Items[index].NamespaceKey,
		}
	}
	httpx.WriteJSON(w, http.StatusOK, pageCatalogResponse{
		Items: items, NextCursor: result.NextCursor, Total: result.Total,
	})
}

// getPageByTitle GET /api/v1/pages/by-title?namespace=&title=：
// 规范化标题解析（活页面优先，其次别名）；命中后跟随站内重定向。
func (a *ReadAPI) getPageByTitle(w http.ResponseWriter, r *http.Request) {
	namespace := r.URL.Query().Get("namespace")
	title := r.URL.Query().Get("title")
	if namespace == "" || title == "" {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "namespace 与 title 为必填查询参数")
		return
	}
	resolved, err := a.pages.ResolveTitle(r.Context(), wikiIDFromRequest(r), namespace, title)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	aliasTitle := ""
	if resolved.ViaAlias {
		aliasTitle = title
	}
	a.respondPage(w, r, resolved.Page, resolved.ViaAlias, aliasTitle, false)
}

// getPageByID GET /api/v1/pages/{id}：按 ID 读取，软删除页返回 410 gone，
// 命中站内重定向源时跟随到落地页。
func (a *ReadAPI) getPageByID(w http.ResponseWriter, r *http.Request) {
	pageID, ok := pageIDFrom(w, r)
	if !ok {
		return
	}
	p, err := getPageInWiki(r.Context(), a.pages, wikiIDFromRequest(r), pageID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	if !a.authorizeReadPage(w, r, p.ID) {
		return
	}
	if p.DeletedAt != nil {
		httpx.WriteError(w, r, http.StatusGone, httpx.CodeGone, "页面已删除: id="+p.ID.String())
		return
	}
	a.respondPage(w, r, p, false, "", true)
}

// respondPage 跟随重定向并组装 PageWithContent 响应：
// 未发布过的页面 Content 为 null；渲染失败按内部错误处理
// （ContentSnapshot 入库时已通过 AST 校验，渲染失败即服务端缺陷）。
func (a *ReadAPI) respondPage(w http.ResponseWriter, r *http.Request, from *page.Page, viaAlias bool, aliasTitle string, fromAuthorized bool) {
	contentMode := r.URL.Query().Get("content_mode")
	switch contentMode {
	case "", "auto", "full", "sections":
	default:
		httpx.WriteError(
			w, r, http.StatusBadRequest, httpx.CodeValidationFailed,
			"content_mode 必须是 auto、full 或 sections",
		)
		return
	}
	if contentMode == "" {
		contentMode = "auto"
	}
	if !fromAuthorized && !a.authorizeReadPage(w, r, from.ID) {
		return
	}
	resolution, err := a.pages.ResolveRedirect(r.Context(), from.ID, 0)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	final := resolution.Page
	if final.ID != from.ID && !a.authorizeReadPage(w, r, final.ID) {
		return
	}

	resp := pageWithContentResponse{
		Page:       toPageResponse(final),
		ViaAlias:   viaAlias,
		AliasTitle: aliasTitle,
	}
	if a.auth != nil {
		actorID, ok := actorIDFrom(w, r)
		if !ok {
			return
		}
		err := a.auth.Check(r.Context(), actorID, wikiIDFromRequest(r), governance.ActionEdit, &final.ID)
		if err != nil && !errors.Is(err, governance.ErrPermissionDenied) {
			governanceError(w, r, err)
			return
		}
		resp.CanEdit = err == nil
	}
	if resolution.Hops > 0 {
		target := page.RedirectTarget{
			Kind: page.RedirectTargetPage, PageID: &final.ID,
			TargetPageTitle: final.DisplayTitle,
		}
		if resolution.TerminalTarget != nil {
			target = *resolution.TerminalTarget
		}
		resp.Redirect = &redirectResponse{
			FromPageID: from.ID, FromTitle: from.DisplayTitle,
			Target: toPageRedirectResponse(&page.PageRedirect{
				Target: target,
			}).Target,
			Resolved: resolution.Resolved, Hops: resolution.Hops,
		}
	}
	if !resolution.Resolved {
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}

	rev, snap, err := a.pages.CurrentRevisionMetadata(r.Context(), final.ID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	if rev != nil {
		const autoSectionThreshold = 64 * 1024
		wantsSections := contentMode == "sections" ||
			(contentMode == "auto" && snap.SizeBytes >= autoSectionThreshold)
		if wantsSections && a.sections != nil {
			manifest, manifestErr := a.sections.Sections(
				r.Context(), final.ID, render.RendererVersion,
			)
			if manifestErr == nil && manifest.Ready &&
				manifest.RevisionID == rev.ID &&
				(contentMode == "sections" || len(manifest.Items) > 1) {
				resp.Content = &pageContentResponse{
					Revision:     toRevisionResponse(rev),
					DeliveryMode: "sections", SectionCount: len(manifest.Items),
					RendererVersion: render.RendererVersion,
				}
				httpx.WriteJSON(w, http.StatusOK, resp)
				return
			}
		}
		rev, snap, err = a.pages.CurrentContent(r.Context(), final.ID)
		if err != nil {
			serviceError(w, r, err)
			return
		}
		if rev == nil {
			httpx.WriteJSON(w, http.StatusOK, resp)
			return
		}
		html, err := a.renderHTML(r, final.ID, rev.ID, snap)
		if err != nil {
			serviceError(w, r, err)
			return
		}
		astJSON := snap.AST
		resp.Content = &pageContentResponse{
			Revision:        toRevisionResponse(rev),
			DeliveryMode:    "full",
			SectionCount:    1,
			AST:             &astJSON,
			HTML:            &html,
			RendererVersion: render.RendererVersion,
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// renderHTML 阅读路径的 HTML 来源决策（M3-T05，设计 §17.1）：
// 先查 RenderedPage 投影（page_id + revision_id + renderer_version 三者匹配才命中）；
// 命中返回投影 HTML；未命中（投影缺失/Revision 落后/渲染器升版）降级为
// 从 ContentSnapshot 实时渲染——投影是缓存语义，权威兜底永远在。
func (a *ReadAPI) renderHTML(r *http.Request, pageID, revisionID uuid.UUID, snap *page.ContentSnapshot) (string, error) {
	if html, ok, err := a.pages.RenderedHTML(r.Context(), pageID, revisionID); err != nil {
		return "", err
	} else if ok {
		return html, nil
	}
	doc, err := ast.Parse(snap.AST)
	if err != nil {
		return "", err
	}
	if a.dynamic != nil {
		return render.RenderHTMLWithResolvers(
			r.Context(),
			doc,
			a.dynamic,
			a.dynamic,
		)
	}
	return render.RenderHTML(doc)
}

func (a *ReadAPI) authorizeReadPage(w http.ResponseWriter, r *http.Request, pageID uuid.UUID) bool {
	if a.auth == nil {
		return true
	}
	actorID, ok := actorIDFrom(w, r)
	if !ok {
		return false
	}
	if err := a.auth.CheckReadPage(
		r.Context(), actorID, wikiIDFromRequest(r), pageID,
	); err != nil {
		governanceError(w, r, err)
		return false
	}
	return true
}
