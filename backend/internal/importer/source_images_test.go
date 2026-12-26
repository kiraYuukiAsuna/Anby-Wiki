package importer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/anby/wiki/backend/internal/ai"
	"github.com/anby/wiki/backend/internal/ast"
	authdomain "github.com/anby/wiki/backend/internal/auth"
	"github.com/anby/wiki/backend/internal/component"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/backend/internal/governance"
	"github.com/anby/wiki/backend/internal/knowledge"
	"github.com/anby/wiki/backend/internal/page"
	"github.com/anby/wiki/backend/internal/platform/db"
	"github.com/anby/wiki/backend/internal/platform/id"
	"github.com/anby/wiki/backend/internal/platform/storage"
	"github.com/anby/wiki/backend/internal/platform/testmigrate"
	"github.com/anby/wiki/backend/internal/render"
)

func TestHTMLAndMarkdownImageParsing(t *testing.T) {
	pngBytes := visionTestImage(t, 64, 48)
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	htmlDoc := fmt.Sprintf(`<!doctype html>
<html><body>
  <h1>网关服务</h1>
  <p>网关负责边缘鉴权与路由。</p>
  <figure>
    <img src="%s" alt="网关拓扑">
    <figcaption>图 1：网关请求链路</figcaption>
  </figure>
  <h2>流量调度</h2>
  <p>调度器按权重转发请求。<img src="/assets/flow.png" alt="握手时序图" title="时序说明"></p>
  <img src="https://cdn.example.com/pixel.gif" width="1" height="1" alt="tracker">
  <img src="https://cdn.example.com/spacer.png" role="presentation" alt="ignored">
  <img src="javascript:alert(1)" alt="xss">
</body></html>`, dataURI)

	parser := NewParser(2000, nil)
	htmlParsed, err := parser.Parse(context.Background(), ParseRequest{
		Filename: "gateway.html",
		MIMEType: "text/html",
		Content:  []byte(htmlDoc),
	})
	if err != nil {
		t.Fatal(err)
	}
	var figureChunks []evidence.ChunkInput
	for _, chunk := range htmlParsed.Chunks {
		if chunk.ChunkType == evidence.SourceChunkTypeFigure {
			figureChunks = append(figureChunks, chunk)
		}
	}
	if len(figureChunks) != 2 {
		t.Fatalf("figure chunks=%d, want 2: %#v", len(figureChunks), figureChunks)
	}
	firstMeta := decodeChunkImageMetadata(figureChunks[0].Content)
	if firstMeta.ImageSrc != dataURI || firstMeta.AltText != "网关拓扑" || firstMeta.Caption != "图 1：网关请求链路" {
		t.Fatalf("unexpected figure[0] metadata: %#v", firstMeta)
	}
	secondMeta := decodeChunkImageMetadata(figureChunks[1].Content)
	if secondMeta.ImageSrc != "/assets/flow.png" || secondMeta.AltText != "握手时序图" {
		t.Fatalf("unexpected figure[1] metadata: %#v", secondMeta)
	}
	if len(figureChunks[1].Locator.SectionPath) == 0 ||
		figureChunks[1].Locator.SectionPath[len(figureChunks[1].Locator.SectionPath)-1] != "流量调度" {
		t.Fatalf("figure[1] lost section path: %#v", figureChunks[1].Locator.SectionPath)
	}

	mdDoc := "# 分布式缓存\n\n缓存节点负责热点加速。\n\n## 拓扑结构\n\n![系统架构图](https://docs.example.com/arch.png \"图 2：核心模块边界\")\n"
	mdParsed, err := parser.Parse(context.Background(), ParseRequest{
		Filename: "cache.md",
		MIMEType: MIMEMarkdown,
		Content:  []byte(mdDoc),
	})
	if err != nil {
		t.Fatal(err)
	}
	var mdFigures []evidence.ChunkInput
	for _, chunk := range mdParsed.Chunks {
		if chunk.ChunkType == evidence.SourceChunkTypeFigure {
			mdFigures = append(mdFigures, chunk)
		}
	}
	if len(mdFigures) != 1 {
		t.Fatalf("markdown figure chunks=%d, want 1: %#v", len(mdFigures), mdFigures)
	}
	mdMeta := decodeChunkImageMetadata(mdFigures[0].Content)
	if mdMeta.ImageSrc != "https://docs.example.com/arch.png" ||
		mdMeta.AltText != "系统架构图" || mdMeta.Caption != "图 2：核心模块边界" {
		t.Fatalf("unexpected markdown image metadata: %#v", mdMeta)
	}
}

func TestVisionImageCropsPreservedInChunkImages(t *testing.T) {
	jobID, runID := uuid.New(), uuid.New()
	generator := parserGeneratorFunc(func(_ context.Context, request ai.Request) (*ai.Result, error) {
		if request.PromptKey == DocumentPageLayoutPromptKey {
			return visionTestResult(request, `{
				"schema_version":1,"section_path":["架构"],"warnings":[],
				"elements":[
					{"kind":"figure","title":"数据面拓扑","section_path":[],"region":{"x":0,"y":0,"width":500,"height":900}},
					{"kind":"chart","title":"吞吐曲线","section_path":[],"region":{"x":500,"y":0,"width":500,"height":900}}
				]
			}`), nil
		}
		return visionTestResult(request, `{
			"schema_version":1,"text":"节点 A -> 节点 B","summary":"核心链路拓扑","structured_data":{},
			"confidence":0.92,"warnings":[]
		}`), nil
	})
	parsed, err := NewParser(32000, generator).Parse(context.Background(), ParseRequest{
		Filename: "arch.png", MIMEType: "image/png", Content: visionTestImage(t, 1200, 800),
		Provider: "semantic-kernel", Model: "vision-model", ImportJobID: &jobID, ImportRunID: &runID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Chunks) != 2 || len(parsed.ChunkImages) != 2 {
		t.Fatalf("chunks=%d chunkImages=%d, want 2 each", len(parsed.Chunks), len(parsed.ChunkImages))
	}
	for ordinal := 0; ordinal < 2; ordinal++ {
		crop, ok := parsed.ChunkImages[ordinal]
		if !ok || crop.MIMEType != "image/jpeg" || len(crop.Data) == 0 {
			t.Fatalf("missing JPEG crop at ordinal %d: %#v", ordinal, crop)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(crop.Data))
		if err != nil || cfg.Width < minEmbeddedImageEdge || cfg.Height < minEmbeddedImageEdge {
			t.Fatalf("invalid crop image at ordinal %d: cfg=%+v err=%v", ordinal, cfg, err)
		}
	}
	artifact, err := parsed.ArtifactJSON()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(artifact, []byte("ChunkImages")) {
		t.Fatalf("ParseArtifact JSON unexpectedly leaked binary ChunkImages field: %s", artifact)
	}
}

func TestStandaloneImageBindingAndComposerImageWeaving(t *testing.T) {
	rawRevID := uuid.New()
	singleParsed := &ParseResult{
		Chunks: []evidence.ChunkInput{{
			Ordinal:     0,
			ChunkType:   evidence.SourceChunkTypeFigure,
			TextContent: "网关控制面示意图",
			Content:     json.RawMessage(`{"title":"控制面拓扑","summary":"展示 API 网关与鉴权中心交互"}`),
		}},
	}
	if !bindStandaloneSourceImage(&AcquiredSource{Filename: "topology.png", MIMEType: "image/png"}, rawRevID, singleParsed) {
		t.Fatal("expected single-figure standalone image to bind raw asset revision directly")
	}
	boundMeta := decodeChunkImageMetadata(singleParsed.Chunks[0].Content)
	if boundMeta.AssetRevisionID != rawRevID.String() || !boundMeta.PrimarySource ||
		boundMeta.AltText != "控制面拓扑" || !strings.Contains(boundMeta.Caption, "展示 API 网关与鉴权中心交互") {
		t.Fatalf("unexpected standalone bound metadata: %#v", boundMeta)
	}

	multiParsed := &ParseResult{
		Chunks: []evidence.ChunkInput{
			{Ordinal: 0, ChunkType: evidence.SourceChunkTypeFigure, TextContent: "Fig 1"},
			{Ordinal: 1, ChunkType: evidence.SourceChunkTypeChart, TextContent: "Chart 2"},
		},
	}
	if bindStandaloneSourceImage(&AcquiredSource{Filename: "sheet.png", MIMEType: "image/png"}, rawRevID, multiParsed) {
		t.Fatal("multi-visual image must persist individual sub-crops rather than binding single raw asset")
	}

	sourceVersionID := uuid.New()
	chunkLead, chunkSecProse, chunkSecFig, chunkBeta := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	figAssetID := uuid.New()
	chunks := []evidence.SourceChunk{
		{ID: chunkLead, SourceVersionID: sourceVersionID, Ordinal: 0, TextContent: "Alpha 概述。", LocatorJSON: json.RawMessage(`{}`)},
		{ID: chunkSecProse, SourceVersionID: sourceVersionID, Ordinal: 1, TextContent: "Alpha 架构分层说明。", LocatorJSON: json.RawMessage(`{"section_path":["系统架构"]}`)},
		{
			ID: chunkSecFig, SourceVersionID: sourceVersionID, Ordinal: 2, ChunkType: evidence.SourceChunkTypeFigure,
			TextContent: "图 1：分层拓扑",
			LocatorJSON: json.RawMessage(`{"section_path":["系统架构"]}`),
			ContentJSON: mergeChunkImageContent(nil, figAssetID, "分层拓扑图", "图 1：Alpha 三层结构", false),
		},
		{ID: chunkBeta, SourceVersionID: sourceVersionID, Ordinal: 3, TextContent: "Beta 独立条目。", LocatorJSON: json.RawMessage(`{}`)},
	}
	plan := &ImportPlan{
		SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Profile: SourceProfile{Language: "zh-Hans", Useful: true},
		Routes: []PageRoute{
			{
				Action: RouteCreate, Title: "Alpha",
				Blocks: []PlannedBlock{
					{
						Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Alpha 概述。",
						Evidence: []CandidateEvidence{{ChunkID: chunkLead, Quotation: "Alpha 概述。"}},
					},
					{
						Type: string(ast.BlockHeading), Mode: BlockAppend, Level: 2, Text: "系统架构",
						Evidence: []CandidateEvidence{{ChunkID: chunkSecProse, Quotation: "Alpha 架构分层说明。"}},
					},
					{
						Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Alpha 架构分层说明。",
						Evidence: []CandidateEvidence{{ChunkID: chunkSecProse, Quotation: "Alpha 架构分层说明。"}},
					},
				},
			},
			{
				Action: RouteCreate, Title: "Beta",
				Blocks: []PlannedBlock{{
					Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Beta 独立条目。",
					Evidence: []CandidateEvidence{{ChunkID: chunkBeta, Quotation: "Beta 独立条目。"}},
				}},
			},
		},
	}

	assigned := assignRouteSourceImages(plan, chunks)
	if len(assigned[0]) != 1 || len(assigned[1]) != 0 {
		t.Fatalf("unexpected route image assignment: %#v", assigned)
	}
	bySlot := mapRouteImagesByAfterBlock(plan.Routes[0], assigned[0], chunks)
	if len(bySlot[2]) != 1 || bySlot[2][0].AssetRevisionID != figAssetID {
		t.Fatalf("expected section image placed after block 2, got %#v", bySlot)
	}

	composer := &ProposalComposer{ids: id.NewGenerator()}
	imgBlock, err := composer.newSourceImageBlock(bySlot[2][0], "Alpha", "zh-Hans")
	if err != nil {
		t.Fatal(err)
	}
	doc := ast.NewDocument()
	doc.Children = append(doc.Children, imgBlock)
	if err := ast.Validate(doc); err != nil {
		t.Fatalf("compiled image document failed AST validation: %v", err)
	}
	rendered, err := render.RenderHTML(doc)
	if err != nil {
		t.Fatalf("RenderHTML failed on compiled image block: %v", err)
	}
	wantSrc := `/api/v1/assets/revisions/` + figAssetID.String() + `/content`
	if !strings.Contains(rendered, wantSrc) ||
		!strings.Contains(rendered, `alt="分层拓扑图"`) ||
		!strings.Contains(rendered, `<figcaption>图 1：Alpha 三层结构</figcaption>`) {
		t.Fatalf("unexpected rendered HTML: %s", rendered)
	}
	existing := existingImageAssetRevisions(doc)
	if !existing[figAssetID] {
		t.Fatalf("existingImageAssetRevisions missed %s", figAssetID)
	}
}

type memObjectStore struct {
	mu      sync.Mutex
	objects map[string]memStoredObject
}

type memStoredObject struct {
	data        []byte
	contentType string
}

func newMemObjectStore() *memObjectStore {
	return &memObjectStore{objects: map[string]memStoredObject{}}
}

func (s *memObjectStore) Put(_ context.Context, key string, r io.Reader, _ int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.objects[key] = memStoredObject{data: data, contentType: contentType}
	s.mu.Unlock()
	return nil
}

func (s *memObjectStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	obj, ok := s.objects[key]
	s.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(obj.data)), nil
}

func (s *memObjectStore) Head(_ context.Context, key string) (storage.ObjectMeta, error) {
	s.mu.Lock()
	obj, ok := s.objects[key]
	s.mu.Unlock()
	if !ok {
		return storage.ObjectMeta{}, storage.ErrNotFound
	}
	return storage.ObjectMeta{Key: key, Size: int64(len(obj.data)), ContentType: obj.contentType}, nil
}

func (s *memObjectStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	delete(s.objects, key)
	s.mu.Unlock()
	return nil
}

type staticPublicResolver struct{}

func (staticPublicResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IPAddr{{IP: ip}}, nil
	}
	return []net.IPAddr{{IP: net.IPv4(93, 184, 216, 34)}}, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

type imageImportE2EGenerator struct {
	plans mergingPlanGenerator
}

func (g *imageImportE2EGenerator) Generate(ctx context.Context, request ai.Request) (*ai.Result, error) {
	switch request.PromptKey {
	case DocumentPageLayoutPromptKey:
		return visionTestResult(request, `{
			"schema_version":1,"section_path":["架构图"],"warnings":[],
			"elements":[
				{"kind":"figure","title":"零信任网关架构图","section_path":[],"region":{"x":40,"y":40,"width":920,"height":920}}
			]
		}`), nil
	case DocumentRegionAnalysisPromptKey:
		return visionTestResult(request, `{
			"schema_version":1,"text":"零信任网关包含策略引擎与代理平面。","summary":"展示策略引擎与代理平面的双向鉴权拓扑","structured_data":{},
			"confidence":0.95,"warnings":[]
		}`), nil
	case ExtractionPromptKey:
		versionID, err := uuid.Parse(request.Variables["source_version_id"].(string))
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(Candidates{
			SchemaVersion: 1, SourceVersionID: versionID,
			Entities: []EntityCandidate{}, Claims: []ClaimCandidate{}, QualityScore: 0.85,
		})
		return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, err
	default:
		result, err := g.plans.Generate(ctx, request)
		if err != nil || request.PromptKey != ImportPlanPromptKey {
			return result, err
		}
		var plan generatedImportPlanDocument
		if err := json.Unmarshal(result.JSON, &plan); err != nil {
			return nil, err
		}
		title, _ := request.Variables["preferred_title"].(string)
		routeMode, _ := request.Variables["route_mode"].(string)
		var candidates []struct {
			PageID uuid.UUID `json:"page_id"`
			Title  string    `json:"title"`
		}
		if rawCandidates, ok := request.Variables["candidate_pages"].(string); ok {
			_ = json.Unmarshal([]byte(rawCandidates), &candidates)
		}
		for idx := range plan.Routes {
			if routeMode == RouteModeForceUpdate && len(candidates) > 0 {
				pageID := candidates[0].PageID
				plan.Routes[idx].Action = RouteUpdate
				plan.Routes[idx].PageID = &pageID
				plan.Routes[idx].Title = candidates[0].Title
				continue
			}
			if title != "" && (plan.Routes[idx].Action == RouteCreate || plan.Routes[idx].Action == RouteUpdate) {
				plan.Routes[idx].Title = title
			}
		}
		result.JSON, err = json.Marshal(plan)
		return result, err
	}
}

func TestPipelineSourceImagesEndToEnd(t *testing.T) {
	databaseURL := os.Getenv("IMPORT_E2E_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = os.Getenv("TEST_DATABASE_URL")
	}
	if databaseURL == "" {
		databaseURL = os.Getenv("DATABASE_URL")
	}
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL or DATABASE_URL for PostgreSQL source-image import E2E test")
	}

	ctx := context.Background()
	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	schemaName := "import_images_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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

	txm, ids := db.NewTxManager(pool), id.NewGenerator()
	auth := authdomain.NewService(pool, txm, ids)
	owner, err := auth.Register(ctx, authdomain.RegisterInput{
		Username: "img_owner", Email: "img_owner@example.invalid",
		Password: "image-import-test-password", DisplayName: "Image Owner",
	})
	if err != nil {
		t.Fatal(err)
	}

	store := newMemObjectStore()
	remotePNG := visionTestImage(t, 96, 64)
	inlinePNG := visionTestImage(t, 80, 60)
	inlineDataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(inlinePNG)

	htmlPage := fmt.Sprintf(`<!doctype html>
<html><head><title>边缘网关</title></head><body>
  <h1>边缘网关</h1>
  <p>边缘网关提供统一南北向流量接入与零信任鉴权。</p>
  <figure>
    <img src="%s" alt="边缘网关鉴权流程">
    <figcaption>图 1：南北向流量鉴权流程</figcaption>
  </figure>
  <p>控制面通过增量快照下发路由。<img src="/static/control-plane.png" alt="控制面快照下发图"></p>
  <figure>
    <img src="https://docs.example.com/static/missing.png" alt="缺失图">
    <figcaption>缺失资源不会中断正文导入</figcaption>
  </figure>
  <figure>
    <img src="http://127.0.0.1/internal.png" alt="内网图">
    <figcaption>SSRF 地址必须被拦截且降级跳过</figcaption>
  </figure>
</body></html>`, inlineDataURI)

	fetcher := NewFetcher(DefaultURLPolicy(), staticPublicResolver{}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case "https://docs.example.com/articles/gateway":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(htmlPage)),
				Request:    req,
			}, nil
		case "https://docs.example.com/static/control-plane.png":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/png"}},
				Body:       io.NopCloser(bytes.NewReader(remotePNG)),
				Request:    req,
			}, nil
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    req,
			}, nil
		}
	}))

	pageRepo := page.NewRepository(pool)
	pages := page.NewService(pageRepo, txm, ids)
	evidenceRepo := evidence.NewRepository(pool)
	sources := evidence.NewService(evidenceRepo, pageRepo, store, "test", txm, ids)
	knowledgeService := knowledge.NewService(knowledge.NewRepository(pool), pageRepo, txm, ids).WithCitationChecker(evidenceRepo)
	governanceRepo := governance.NewRepository(pool)
	proposals := governance.NewService(governanceRepo, txm, ids)
	authorization := governance.NewAuthorizationService(pool)
	trust := governance.NewAITrustService(governanceRepo, authorization, txm, ids)
	reviews := governance.NewReviewService(governanceRepo, txm, ids, governance.NewRiskEvaluator(knowledgeService)).
		WithAuthorization(authorization).WithAITrust(trust)
	apply := governance.NewApplyService(
		governanceRepo, pages, governance.NewPagePatchEngine(),
		governance.NewKnowledgePatchEngine(knowledgeService),
		governance.NewConflictService(governanceRepo, pages, knowledgeService, txm, ids),
		txm, ids,
	).WithAuthorization(authorization)
	components := component.NewService(component.NewRepository(pool), pageRepo, txm, ids, component.NewKnowledgeRegistry(pool))
	repo := NewRepository(pool)
	jobs := NewService(repo, txm, ids)
	generator := &imageImportE2EGenerator{}
	pipeline := NewPipeline(PipelineServices{
		Jobs: jobs, Repository: repo, Evidence: sources,
		Parser:     NewParser(32000, generator),
		Extraction: NewExtractionService(repo, generator, ids),
		Planner:    NewPagePlanner(repo, pages, generator, ids),
		Matcher:    NewEntityMatcher(knowledgeService),
		Classifier: NewClaimClassifier(knowledgeService),
		Composer:   NewProposalComposer(sources, proposals, knowledgeService, pages, components, ids),
		Reviews:    reviews,
		Fetcher:    fetcher,
	})
	runner := NewRunner(jobs, pipeline, RunnerConfig{
		UploadStore: store,
		Runtime: func(_ context.Context, _ uuid.UUID) (RunnerRuntime, error) {
			return RunnerRuntime{Available: true, Model: "vision-model", MaxInputTokens: 128000}, nil
		},
	})

	approveAndApply := func(t *testing.T, jobID uuid.UUID) *JobDetail {
		t.Helper()
		processed, err := runner.ProcessOne(ctx)
		if err != nil || !processed {
			t.Fatalf("runner ProcessOne processed=%v err=%v", processed, err)
		}
		done, err := jobs.Detail(ctx, jobID)
		if err != nil || done.Job.Status != JobSucceeded || done.Job.ProposalID == nil {
			t.Fatalf("job did not succeed: detail=%+v err=%v", done, err)
		}
		tasks, err := reviews.Pending(ctx, owner.WikiID, 20)
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if task.ProposalID == *done.Job.ProposalID {
				if _, err := reviews.Decide(ctx, owner.WikiID, task.ID, owner.ActorID, true, "ok"); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := apply.Apply(ctx, *done.Job.ProposalID, owner.ActorID); err != nil {
			t.Fatalf("apply proposal failed: %v", err)
		}
		return done
	}

	// 1. URL HTML import with Base64 image + relative remote PNG + skipped 404/SSRF images.
	urlCfg, _ := json.Marshal(map[string]any{
		"source":     map[string]any{"kind": "url", "url": "https://docs.example.com/articles/gateway"},
		"title":      "边缘网关",
		"route_mode": RouteModeForceCreate,
	})
	htmlJob, err := jobs.Create(ctx, owner.ActorID, owner.WikiID, "source_import", uuid.NewString(), urlCfg)
	if err != nil {
		t.Fatal(err)
	}
	htmlDone := approveAndApply(t, htmlJob.ID)

	versionContent, err := sources.LoadSourceVersionContent(ctx, owner.WikiID, *htmlDone.Job.SourceVersionID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(versionContent.Version.ParseMetadataJSON, []byte(warningImageSkipped)) {
		t.Fatalf("expected skipped-image warning in metadata, got %s", versionContent.Version.ParseMetadataJSON)
	}

	resolvedGateway, err := pages.ResolveTitle(ctx, owner.WikiID, "main", "边缘网关")
	if err != nil || resolvedGateway == nil || resolvedGateway.Page == nil {
		t.Fatalf("published page 边缘网关 not found: %v", err)
	}
	gatewayPageID := resolvedGateway.Page.ID
	_, gatewaySnap, err := pages.CurrentContent(ctx, gatewayPageID)
	if err != nil || gatewaySnap == nil {
		t.Fatalf("load published gateway content: %v", err)
	}
	gatewayDoc, err := ast.Parse(gatewaySnap.AST)
	if err != nil {
		t.Fatal(err)
	}
	var embeddedImages []*ast.Block
	for _, child := range gatewayDoc.Children {
		if child.Type == ast.BlockImage {
			embeddedImages = append(embeddedImages, child)
		}
	}
	if len(embeddedImages) != 2 {
		t.Fatalf("embedded image blocks=%d, want 2: %#v", len(embeddedImages), gatewayDoc.Children)
	}
	for _, imgBlock := range embeddedImages {
		revID, err := uuid.Parse(imgBlock.AssetRevisionID)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := sources.OpenAssetRevision(ctx, owner.WikiID, revID)
		if err != nil {
			t.Fatalf("OpenAssetRevision(%s) failed: %v", revID, err)
		}
		payload, _ := io.ReadAll(opened.Content)
		_ = opened.Content.Close()
		if opened.Value.Revision.MimeType != "image/png" || len(payload) == 0 {
			t.Fatalf("unexpected stored asset %+v len=%d", opened.Value.Revision, len(payload))
		}
	}
	if _, err := render.RenderHTML(gatewayDoc); err != nil {
		t.Fatalf("RenderHTML failed on published gatewayDoc: %v", err)
	}

	// 2. Standalone image/png upload binds lossless original AssetRevision directly,
	// and subsequent RouteUpdate deduplicates already-present AssetRevisionIDs.
	standalonePNG := visionTestImage(t, 320, 200)
	standaloneHash := HashBytes(standalonePNG)
	standaloneKey := "test/import-images/" + standaloneHash
	if err := store.Put(ctx, standaloneKey, bytes.NewReader(standalonePNG), int64(len(standalonePNG)), "image/png"); err != nil {
		t.Fatal(err)
	}
	imgCfg, _ := json.Marshal(map[string]any{
		"source": map[string]any{
			"kind": "upload", "storage_key": standaloneKey,
			"filename": "zero-trust.png", "mime_type": "image/png", "content_hash": standaloneHash,
		},
		"title":      "零信任网关",
		"route_mode": RouteModeForceCreate,
	})
	imgJob, err := jobs.Create(ctx, owner.ActorID, owner.WikiID, "source_import", uuid.NewString(), imgCfg)
	if err != nil {
		t.Fatal(err)
	}
	imgDone := approveAndApply(t, imgJob.ID)
	imgVersion, err := sources.LoadSourceVersionContent(ctx, owner.WikiID, *imgDone.Job.SourceVersionID)
	if err != nil || imgVersion.Version.RawAssetID == nil {
		t.Fatalf("load standalone image source version: %v", err)
	}

	resolvedZT, err := pages.ResolveTitle(ctx, owner.WikiID, "main", "零信任网关")
	if err != nil || resolvedZT == nil || resolvedZT.Page == nil {
		t.Fatalf("published page 零信任网关 not found: %v", err)
	}
	ztPageID := resolvedZT.Page.ID
	_, ztSnap, err := pages.CurrentContent(ctx, ztPageID)
	if err != nil || ztSnap == nil {
		t.Fatal(err)
	}
	ztDoc, err := ast.Parse(ztSnap.AST)
	if err != nil {
		t.Fatal(err)
	}
	var ztImages []*ast.Block
	for _, child := range ztDoc.Children {
		if child.Type == ast.BlockImage {
			ztImages = append(ztImages, child)
		}
	}
	if len(ztImages) != 1 {
		t.Fatalf("standalone image blocks=%d, want 1: %#v", len(ztImages), ztImages)
	}
	ztRevID, err := uuid.Parse(ztImages[0].AssetRevisionID)
	if err != nil {
		t.Fatal(err)
	}
	openedZT, err := sources.OpenAssetRevision(ctx, owner.WikiID, ztRevID)
	if err != nil {
		t.Fatal(err)
	}
	_ = openedZT.Content.Close()
	if openedZT.Value.Revision.ID != *imgVersion.Version.RawAssetID || openedZT.Value.Revision.MimeType != "image/png" {
		t.Fatalf("standalone image did not bind lossless RawAssetID: got rev=%s mime=%s, want rawRev=%s",
			openedZT.Value.Revision.ID, openedZT.Value.Revision.MimeType, *imgVersion.Version.RawAssetID)
	}

	// Follow-up Markdown update on 零信任网关 embeds new figure cleanly without duplicating existing image.
	extraPNG := visionTestImage(t, 72, 72)
	mdUpdate := fmt.Sprintf("# 零信任网关补充\n\n新增细粒度审计模块。\n\n![审计流水线图](data:image/png;base64,%s \"图 2：实时审计流水线\")\n",
		base64.StdEncoding.EncodeToString(extraPNG))
	mdHash := HashBytes([]byte(mdUpdate))
	mdKey := "test/import-images/" + mdHash
	if err := store.Put(ctx, mdKey, strings.NewReader(mdUpdate), int64(len(mdUpdate)), MIMEMarkdown); err != nil {
		t.Fatal(err)
	}
	updateCfg, _ := json.Marshal(map[string]any{
		"source": map[string]any{
			"kind": "upload", "storage_key": mdKey,
			"filename": "zt-audit.md", "mime_type": MIMEMarkdown, "content_hash": mdHash,
		},
		"page_id":    ztPageID,
		"title":      "零信任网关",
		"route_mode": RouteModeForceUpdate,
	})
	updateJob, err := jobs.Create(ctx, owner.ActorID, owner.WikiID, "source_import", uuid.NewString(), updateCfg)
	if err != nil {
		t.Fatal(err)
	}
	approveAndApply(t, updateJob.ID)

	_, updatedSnap, err := pages.CurrentContent(ctx, ztPageID)
	if err != nil || updatedSnap == nil {
		t.Fatal(err)
	}
	updatedDoc, err := ast.Parse(updatedSnap.AST)
	if err != nil {
		t.Fatal(err)
	}
	seenRevs := map[string]int{}
	for _, child := range updatedDoc.Children {
		if child.Type == ast.BlockImage {
			seenRevs[child.AssetRevisionID]++
		}
	}
	if len(seenRevs) != 2 {
		t.Fatalf("expected 2 distinct images after RouteUpdate, got %#v", seenRevs)
	}
	for rev, count := range seenRevs {
		if count != 1 {
			t.Fatalf("duplicate image asset_revision_id %s count=%d", rev, count)
		}
	}
}
