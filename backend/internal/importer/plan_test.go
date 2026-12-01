package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ai"
	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/backend/internal/page"
	"github.com/anby/wiki/backend/internal/platform/id"
)

type mergingPlanGenerator struct {
	mu            sync.Mutex
	mapCalls      int
	fidelityCalls int
}

type retryingFidelityGenerator struct {
	mu         sync.Mutex
	calls      int
	validAfter int
	feedback   []string
}

type unverifiableFidelityGenerator struct {
	mu       sync.Mutex
	calls    int
	feedback []string
}

type retryingPlanGenerator struct {
	mu         sync.Mutex
	calls      int
	validAfter int
	feedback   []string
}

type selectivelyFailingPlanGenerator struct {
	failText string
	calls    []string
}

type recallPageCatalog struct {
	wikiID uuid.UUID
	pages  map[uuid.UUID]*page.Page
}

func (c recallPageCatalog) SearchPages(_ context.Context, _ uuid.UUID, _, term string, _ int) ([]page.PageSearchHit, error) {
	if strings.TrimSpace(term) == "" {
		return nil, nil
	}
	for _, item := range c.pages {
		if item.DisplayTitle == term {
			return []page.PageSearchHit{{
				ID: item.ID, DisplayTitle: item.DisplayTitle,
				NamespaceKey: "main", MatchedOn: page.MatchedOnTitle,
			}}, nil
		}
	}
	return nil, nil
}

func (c recallPageCatalog) ResolveTitle(context.Context, uuid.UUID, string, string) (*page.ResolvedPage, error) {
	return nil, page.ErrPageNotFound
}

func (c recallPageCatalog) GetPage(_ context.Context, id uuid.UUID) (*page.Page, error) {
	item := c.pages[id]
	if item == nil {
		return nil, page.ErrPageNotFound
	}
	return item, nil
}

func (recallPageCatalog) CurrentContent(context.Context, uuid.UUID) (*page.Revision, *page.ContentSnapshot, error) {
	return nil, nil, nil
}

func (g *selectivelyFailingPlanGenerator) Generate(_ context.Context, request ai.Request) (*ai.Result, error) {
	var chunks []struct {
		ChunkID uuid.UUID `json:"chunk_id"`
		Text    string    `json:"text"`
	}
	if err := json.Unmarshal([]byte(request.Variables["chunks_json"].(string)), &chunks); err != nil {
		return nil, err
	}
	texts := make([]string, len(chunks))
	for index := range chunks {
		texts[index] = chunks[index].Text
	}
	g.calls = append(g.calls, strings.Join(texts, "|"))
	if len(chunks) != 1 || chunks[0].Text == g.failText {
		return nil, &ai.ProviderError{Code: "invalid_structured_output", Err: ai.ErrInvalidOutput}
	}
	document := generatedImportPlanDocument{
		Profile: SourceProfile{Title: "Subject", Summary: "Summary", Language: "en", Useful: true,
			Subjects: []SourceSubject{}},
		Routes: []generatedPageRoute{{
			Action: RouteCreate, Title: "Subject", Reason: "documented", Confidence: 0.9,
			Blocks: []generatedPlannedBlock{{Type: string(ast.BlockParagraph), Text: chunks[0].Text,
				Evidence: []generatedPlanEvidence{{ChunkID: chunks[0].ChunkID, Quotation: chunks[0].Text}}}},
		}},
	}
	raw, _ := json.Marshal(document)
	return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, nil
}

func marshalGeneratedFidelityAudit(audit PlanFidelityAudit) ([]byte, error) {
	generated := generatedPlanFidelityAudit{
		Complete: audit.Complete, CoverageBefore: audit.CoverageBefore,
		CoverageAfter: audit.CoverageAfter,
		MissingBlocks: make([]generatedPlanFidelityMissingBlock, 0, len(audit.MissingBlocks)),
	}
	for _, block := range audit.MissingBlocks {
		items := make([]generatedPlanEvidence, 0, len(block.Evidence))
		for _, item := range block.Evidence {
			items = append(items, generatedPlanEvidence{ChunkID: item.ChunkID, Quotation: item.Quotation})
		}
		generated.MissingBlocks = append(generated.MissingBlocks, generatedPlanFidelityMissingBlock{
			RouteIndex: block.RouteIndex, AfterHeading: block.AfterHeading, Text: block.Text, Evidence: items,
		})
	}
	return json.Marshal(generated)
}

func (g *retryingPlanGenerator) Generate(_ context.Context, request ai.Request) (*ai.Result, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.feedback = append(g.feedback, request.Variables["validation_feedback"].(string))
	var chunks []struct {
		ChunkID uuid.UUID `json:"chunk_id"`
		Text    string    `json:"text"`
	}
	if err := json.Unmarshal([]byte(request.Variables["chunks_json"].(string)), &chunks); err != nil {
		return nil, err
	}
	quotation := "invented quotation"
	if g.validAfter > 0 && g.calls >= g.validAfter {
		quotation = chunks[0].Text
	}
	plan := &generatedImportPlanDocument{
		Profile: SourceProfile{Title: "Subject", Summary: "Summary", Language: "en", Useful: true, Subjects: []SourceSubject{}},
		Routes: []generatedPageRoute{{
			Action: RouteCreate, Title: "Subject", Reason: "documented", Confidence: 0.9,
			Blocks: []generatedPlannedBlock{{
				Type: string(ast.BlockParagraph), Text: "Verified prose.",
				Evidence: []generatedPlanEvidence{{
					ChunkID: chunks[0].ChunkID, Quotation: quotation,
				}},
			}},
		}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, nil
}

func (g *retryingFidelityGenerator) Generate(_ context.Context, request ai.Request) (*ai.Result, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.feedback = append(g.feedback, request.Variables["validation_feedback"].(string))
	audit := PlanFidelityAudit{
		Complete:       true,
		CoverageBefore: 0.9, CoverageAfter: 0.8, MissingBlocks: []PlanFidelityMissingBlock{},
	}
	if g.validAfter > 0 && g.calls >= g.validAfter {
		audit.CoverageAfter = audit.CoverageBefore
	}
	raw, err := marshalGeneratedFidelityAudit(audit)
	if err != nil {
		return nil, err
	}
	return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, nil
}

func (g *unverifiableFidelityGenerator) Generate(_ context.Context, request ai.Request) (*ai.Result, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.feedback = append(g.feedback, request.Variables["validation_feedback"].(string))

	var chunks []struct {
		ChunkID uuid.UUID `json:"chunk_id"`
	}
	if err := json.Unmarshal([]byte(request.Variables["chunks_json"].(string)), &chunks); err != nil {
		return nil, err
	}
	audit := PlanFidelityAudit{
		Complete:       false,
		CoverageBefore: 0.82, CoverageAfter: 0.95,
		MissingBlocks: []PlanFidelityMissingBlock{{
			RouteIndex: 0, Text: "客户端必须在使用断言前进行验证。",
			Evidence: []CandidateEvidence{{
				ChunkID: chunks[0].ChunkID, Quotation: "客户端必须验证断言。", CharStart: 0, CharEnd: 10,
			}},
		}},
	}
	raw, err := marshalGeneratedFidelityAudit(audit)
	if err != nil {
		return nil, err
	}
	return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, nil
}

func (g *mergingPlanGenerator) Generate(_ context.Context, request ai.Request) (*ai.Result, error) {
	if request.PromptKey == ImportPlanFidelityPromptKey {
		g.mu.Lock()
		g.fidelityCalls++
		g.mu.Unlock()
		audit := PlanFidelityAudit{Complete: true, CoverageBefore: 0.95,
			CoverageAfter: 0.95, MissingBlocks: []PlanFidelityMissingBlock{}}
		raw, err := marshalGeneratedFidelityAudit(audit)
		if err != nil {
			return nil, err
		}
		return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, nil
	}
	plan := &generatedImportPlanDocument{
		Profile: SourceProfile{Title: "Source", Summary: "Summary", Language: "en", Useful: true, Subjects: []SourceSubject{}},
	}
	g.mu.Lock()
	g.mapCalls++
	g.mu.Unlock()
	var chunks []struct {
		ChunkID uuid.UUID `json:"chunk_id"`
		Text    string    `json:"text"`
	}
	if err := json.Unmarshal([]byte(request.Variables["chunks_json"].(string)), &chunks); err != nil {
		return nil, err
	}
	blocks := make([]generatedPlannedBlock, 0, len(chunks))
	for _, chunk := range chunks {
		blocks = append(blocks, generatedPlannedBlock{
			Type: string(ast.BlockParagraph), Text: chunk.Text,
			Evidence: []generatedPlanEvidence{{ChunkID: chunk.ChunkID, Quotation: chunk.Text}},
		})
	}
	plan.Routes = []generatedPageRoute{{Action: RouteCreate, Title: "Alpha", Reason: "window", Confidence: 0.8,
		Blocks: blocks}}
	raw, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	return &ai.Result{JSON: raw, PromptKey: request.PromptKey, PromptVersion: 1, Model: "test"}, nil
}

func TestValidateImportPlanRepairsEvidenceAndRejectsInventedTargets(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	pageID, inventedPageID := uuid.New(), uuid.New()
	blockID := uuid.New().String()
	chunks := []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID,
		TextContent: "Alpha is a documented topic.", LocatorJSON: json.RawMessage(`{"page":3}`),
	}}
	candidates := []PageCandidate{{PageID: pageID, Title: "Alpha", Blocks: []PageCandidateBlock{{
		ID: blockID, Type: string(ast.BlockParagraph), Text: "Old Alpha", Hash: HashBytes([]byte("old")),
	}}}}
	wrongChunkID := uuid.New()
	if start, ok := exactQuotationStart(chunks[0].TextContent, "Alpha is a documented topic.", 99); !ok || start != 0 {
		t.Fatalf("exact quotation lookup failed: start=%d ok=%v", start, ok)
	}
	repairedEvidence := newEvidenceCatalog(sourceVersionID, chunks).normalize([]CandidateEvidence{{
		ChunkID: wrongChunkID, Quotation: "Alpha is a documented topic.", CharStart: 99, CharEnd: 100,
	}})
	if len(repairedEvidence) != 1 {
		t.Fatal("evidence catalog did not repair a uniquely matching quotation")
	}
	plan := ImportPlan{
		SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Profile:      SourceProfile{Title: "Alpha source", Summary: "A source", Language: "en", Useful: true, Subjects: []SourceSubject{}},
		QualityScore: 0.9, Routes: []PageRoute{
			{Action: RouteUpdate, Title: "model title", PageID: &pageID, Reason: "new verified detail", Confidence: 0.9,
				RelatedTo: []string{}, Evidence: []CandidateEvidence{},
				Blocks: []PlannedBlock{{Type: string(ast.BlockParagraph), Mode: BlockReplace, TargetBlockID: &blockID,
					Text: "Alpha is a documented topic.", Evidence: []CandidateEvidence{{ChunkID: wrongChunkID, Quotation: "Alpha is a documented topic.", CharStart: 99, CharEnd: 100}}}}},
			{Action: RouteUpdate, Title: "invented", PageID: &inventedPageID, Reason: "invalid target", Confidence: 0.8,
				RelatedTo: []string{}, Evidence: []CandidateEvidence{},
				Blocks: []PlannedBlock{{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Alpha is a documented topic.",
					Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Alpha is a documented topic.", CharStart: 0, CharEnd: 28}}}}},
		},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	validated, _, err := ValidateImportPlan(raw, sourceVersionID, chunks, candidates, RouteModeAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(validated.Routes) != 1 || validated.Routes[0].PageID == nil || *validated.Routes[0].PageID != pageID {
		t.Fatalf("unexpected routes: %#v", validated.Routes)
	}
	if validated.Routes[0].Title != "Alpha" {
		t.Fatalf("title=%q, want authoritative candidate title", validated.Routes[0].Title)
	}
	item := validated.Routes[0].Blocks[0].Evidence[0]
	if item.ChunkID != chunkID || item.CharStart != 0 || item.CharEnd != 28 || item.Page == nil || *item.Page != 3 {
		t.Fatalf("evidence was not canonicalized: %#v", item)
	}
}

func TestGeneratePlanKeepsSmallSourceInOneGlobalWindow(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := make([]evidence.SourceChunk, 18)
	for index := range chunks {
		text := "Evidence window " + string(rune('A'+index)) + "."
		chunks[index] = evidence.SourceChunk{ID: uuid.New(), SourceVersionID: sourceVersionID,
			Ordinal: index, TextContent: text, LocatorJSON: json.RawMessage(`{}`)}
	}
	generator := &mergingPlanGenerator{}
	planner := &PagePlanner{ai: generator}
	jobID, runID := uuid.New(), uuid.New()
	generated, err := planner.generatePlan(context.Background(), PlanParams{
		SourceVersionID: sourceVersionID, RouteMode: RouteModeAuto, Chunks: chunks,
		Provider: "test", Model: "test", MaxInputTokens: DefaultModelMaxInputTokens,
		ImportJobID: &jobID, ImportRunID: &runID,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	generator.mu.Lock()
	mapCalls, fidelityCalls := generator.mapCalls, generator.fidelityCalls
	generator.mu.Unlock()
	if mapCalls != 1 || fidelityCalls != 0 {
		t.Fatalf("map calls=%d fidelity calls=%d, want 1/0", mapCalls, fidelityCalls)
	}
	if generated.PromptKey != ImportPlanPromptKey || len(generated.Plan.Routes) != 1 ||
		len(generated.Plan.Routes[0].Blocks) != len(chunks) {
		t.Fatalf("unexpected merged plan: %#v", generated)
	}
}

func TestGeneratePlanIsolatesSmallInvalidWindow(t *testing.T) {
	sourceVersionID := uuid.New()
	good := strings.Repeat("supported material ", 300)
	bad := "bad"
	chunks := []evidence.SourceChunk{
		{ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: 0, TextContent: good, LocatorJSON: json.RawMessage(`{}`)},
		{ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: 1, TextContent: bad, LocatorJSON: json.RawMessage(`{}`)},
	}
	gateway := &selectivelyFailingPlanGenerator{failText: bad}
	planner := &PagePlanner{ai: gateway}
	generated, err := planner.generatePlan(context.Background(), PlanParams{
		SourceVersionID: sourceVersionID, RouteMode: RouteModeAuto, Chunks: chunks,
		Provider: "test", Model: "test", MaxInputTokens: 4096,
	}, nil)
	if err != nil {
		t.Fatalf("%v; calls=%d lengths=%v", err, len(gateway.calls), func() []int {
			result := make([]int, len(gateway.calls))
			for index := range gateway.calls {
				result[index] = len([]rune(gateway.calls[index]))
			}
			return result
		}())
	}
	if len(generated.Plan.Routes) != 1 || len(generated.Plan.Routes[0].Blocks) == 0 ||
		!strings.Contains(generated.Plan.Routes[0].Blocks[0].Text, "supported material") ||
		generated.Plan.QualityScore < DefaultQualityThreshold ||
		generated.coverage >= 1 || generated.coverage < DefaultQualityThreshold {
		t.Fatalf("unexpected locally recovered plan: %#v", generated.Plan)
	}
}

func TestProviderSchemaErrorsAreNotAdaptivelySplit(t *testing.T) {
	err := &ai.ProviderError{Code: "invalid_schema", Err: ai.ErrInvalidOutput}
	if isAdaptiveBatchError(err) || isPlanSemanticValidationError(err) || isPlanFidelityValidationError(err) {
		t.Fatal("provider schema errors must remain hard configuration failures")
	}
}

func TestGenerateValidatedPlanBatchRetriesSingleChunkEvidenceFailure(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := []evidence.SourceChunk{{
		ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: 0,
		TextContent: "Clients MUST validate the assertion.", LocatorJSON: json.RawMessage(`{}`),
	}}
	generator := &retryingPlanGenerator{validAfter: planLeafValidationAttempts}
	planner := &PagePlanner{ai: generator}

	plan, _, err := planner.generateValidatedPlanBatch(context.Background(), PlanParams{
		SourceVersionID: sourceVersionID, Chunks: chunks, Provider: "test", Model: "test",
	}, nil, initialModelSourceChunks(chunks))
	if err != nil {
		t.Fatal(err)
	}
	generator.mu.Lock()
	calls := generator.calls
	feedback := append([]string(nil), generator.feedback...)
	generator.mu.Unlock()
	if plan == nil || calls != planLeafValidationAttempts {
		t.Fatalf("plan=%#v calls=%d, want success on attempt %d", plan, calls, planLeafValidationAttempts)
	}
	if len(feedback) != planLeafValidationAttempts || feedback[0] != "No prior validation failure." ||
		!strings.Contains(feedback[1], "verifiable evidence") {
		t.Fatalf("unexpected validation feedback: %#v", feedback)
	}
}

func TestValidateImportPlanRestoresLineWrappedEvidenceVerbatim(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	sourceText := "Clients MUST validate\n      the assertion before use."
	modelQuotation := "Clients MUST validate the assertion before use."
	plan := ImportPlan{
		SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Profile: SourceProfile{Title: "Subject", Summary: "Summary", Language: "en", Useful: true, Subjects: []SourceSubject{}},
		Routes: []PageRoute{{
			Action: RouteCreate, Title: "Subject", Reason: "documented", Confidence: 0.9,
			RelatedTo: []string{}, Evidence: []CandidateEvidence{}, Blocks: []PlannedBlock{{
				Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "客户端必须在使用前验证断言。",
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: modelQuotation, CharStart: 0, CharEnd: len([]rune(modelQuotation))}},
			}},
		}},
		QualityScore: 0.9,
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}

	validated, _, err := ValidateImportPlan(raw, sourceVersionID, []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: sourceText, LocatorJSON: json.RawMessage(`{}`),
	}}, nil, RouteModeAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	item := validated.Routes[0].Blocks[0].Evidence[0]
	if item.Quotation != sourceText || item.CharStart != 0 || item.CharEnd != len([]rune(sourceText)) {
		t.Fatalf("planning evidence was not restored verbatim: %#v", item)
	}
}

func TestValidatePlanFidelityAuditRepairsExactEvidenceAndRejectsInventedRoute(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	text := "Clients MUST reject an invalid JWT assertion."
	chunks := []evidence.SourceChunk{{ID: chunkID, SourceVersionID: sourceVersionID,
		TextContent: text, LocatorJSON: json.RawMessage(`{"page":7}`)}}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "JWT profile",
		Blocks: []PlannedBlock{{Type: string(ast.BlockParagraph), Text: "The profile defines JWT assertions."}}}}}
	audit := PlanFidelityAudit{Complete: false, CoverageBefore: 0.6, CoverageAfter: 0.9,
		MissingBlocks: []PlanFidelityMissingBlock{{RouteIndex: 0, AfterHeading: "Invented section",
			Text: text, Evidence: []CandidateEvidence{{ChunkID: uuid.New(), Quotation: text, CharStart: 99, CharEnd: 100}}}}}
	raw, _ := marshalGeneratedFidelityAudit(audit)
	validated, err := ValidatePlanFidelityAudit(raw, sourceVersionID, chunks, plan)
	if err != nil {
		t.Fatal(err)
	}
	if validated.MissingBlocks[0].AfterHeading != "" ||
		validated.MissingBlocks[0].Evidence[0].ChunkID != chunkID ||
		validated.MissingBlocks[0].Evidence[0].CharStart != 0 ||
		validated.MissingBlocks[0].Evidence[0].Page == nil || *validated.MissingBlocks[0].Evidence[0].Page != 7 {
		t.Fatalf("audit evidence was not canonicalized: %#v", validated.MissingBlocks[0])
	}
	audit.MissingBlocks[0].RouteIndex = 1
	raw, _ = marshalGeneratedFidelityAudit(audit)
	if _, err := ValidatePlanFidelityAudit(raw, sourceVersionID, chunks, plan); !errors.Is(err, ai.ErrInvalidOutput) {
		t.Fatalf("error=%v, want ai.ErrInvalidOutput", err)
	}
}

func TestValidatePlanFidelityAuditRejectsContradictoryCompleteState(t *testing.T) {
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "Subject"}}}
	raw := []byte(`{"complete":false,"coverage_before":0.8,"coverage_after":0.8,"missing_blocks":[]}`)
	if _, err := ValidatePlanFidelityAudit(raw, uuid.New(), nil, plan); !errors.Is(err, ai.ErrInvalidOutput) {
		t.Fatalf("error=%v, want ai.ErrInvalidOutput", err)
	}
	salvaged, corrected, err := salvagePlanFidelityAudit(raw, uuid.New(), nil, plan)
	if err != nil {
		t.Fatal(err)
	}
	if corrected != 1 || salvaged.Complete || salvaged.CoverageAfter != salvaged.CoverageBefore {
		t.Fatalf("unexpected salvaged metadata: corrected=%d audit=%#v", corrected, salvaged)
	}
}

func TestSalvagePlanFidelityAuditDropsUnverifiableRepairAndRevokesCoverage(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	chunks := []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID,
		TextContent: "Clients MUST validate the assertion before use.", LocatorJSON: json.RawMessage(`{}`),
	}}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "Subject"}}}
	audit := PlanFidelityAudit{
		Complete:       false,
		CoverageBefore: 0.82, CoverageAfter: 0.95,
		MissingBlocks: []PlanFidelityMissingBlock{{
			RouteIndex: 0, Text: "客户端必须在使用断言前进行验证。",
			Evidence: []CandidateEvidence{{
				ChunkID: chunkID, Quotation: "客户端必须验证断言。", CharStart: 0, CharEnd: 10,
			}},
		}},
	}
	raw, err := marshalGeneratedFidelityAudit(audit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidatePlanFidelityAudit(raw, sourceVersionID, chunks, plan); !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("strict validation error=%v, want ErrEvidenceRequired", err)
	}

	salvaged, rejected, err := salvagePlanFidelityAudit(raw, sourceVersionID, chunks, plan)
	if err != nil {
		t.Fatal(err)
	}
	if rejected != 1 || len(salvaged.MissingBlocks) != 0 {
		t.Fatalf("rejected=%d missing_blocks=%#v, want 1/empty", rejected, salvaged.MissingBlocks)
	}
	if salvaged.CoverageAfter != salvaged.CoverageBefore || salvaged.Complete {
		t.Fatalf("unexpected salvaged coverage: %#v", salvaged)
	}
}

func TestSalvagePlanFidelityAuditKeepsOnlyVerifiedRepairCoverage(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	quotation := "Clients MUST validate the assertion before use."
	chunks := []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: quotation, LocatorJSON: json.RawMessage(`{}`),
	}}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "Subject"}}}
	audit := PlanFidelityAudit{
		Complete:       false,
		CoverageBefore: 0.6, CoverageAfter: 0.9,
		MissingBlocks: []PlanFidelityMissingBlock{
			{RouteIndex: 0, Text: "客户端必须在使用前验证断言。", Evidence: []CandidateEvidence{{
				ChunkID: chunkID, Quotation: quotation, CharStart: 0, CharEnd: len([]rune(quotation)),
			}}},
			{RouteIndex: 0, Text: "未经来源支持的补充。", Evidence: []CandidateEvidence{{
				ChunkID: chunkID, Quotation: "invented quotation", CharStart: 0, CharEnd: 18,
			}}},
		},
	}
	raw, err := marshalGeneratedFidelityAudit(audit)
	if err != nil {
		t.Fatal(err)
	}

	salvaged, rejected, err := salvagePlanFidelityAudit(raw, sourceVersionID, chunks, plan)
	if err != nil {
		t.Fatal(err)
	}
	if rejected != 1 || len(salvaged.MissingBlocks) != 1 ||
		salvaged.MissingBlocks[0].Evidence[0].Quotation != quotation {
		t.Fatalf("unexpected retained repairs: rejected=%d audit=%#v", rejected, salvaged)
	}
	if delta := salvaged.CoverageAfter - 0.75; delta < -1e-9 || delta > 1e-9 {
		t.Fatalf("coverage_after=%f, want proportional 0.75", salvaged.CoverageAfter)
	}
}

func TestAuditPlanFidelityBatchRetriesSemanticValidationWithFeedback(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := []evidence.SourceChunk{{
		ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: 0,
		TextContent: "A material fact.", LocatorJSON: json.RawMessage(`{}`),
	}}
	plan := &ImportPlan{Routes: []PageRoute{{
		Action: RouteCreate, Title: "Subject",
		Blocks: []PlannedBlock{{Type: string(ast.BlockParagraph), Text: "A material fact."}},
	}}}
	generator := &retryingFidelityGenerator{validAfter: 3}
	planner := &PagePlanner{ai: generator}

	audit, err := planner.auditPlanFidelityBatch(context.Background(), PlanParams{
		SourceVersionID: sourceVersionID, Chunks: chunks, Provider: "test", Model: "test",
	}, json.RawMessage(`[]`), plan, initialModelSourceChunks(chunks))
	if err != nil {
		t.Fatal(err)
	}
	generator.mu.Lock()
	calls := generator.calls
	feedback := append([]string(nil), generator.feedback...)
	generator.mu.Unlock()
	if audit == nil || calls != planFidelityValidationAttempts {
		t.Fatalf("audit=%#v calls=%d, want success on attempt %d", audit, calls, planFidelityValidationAttempts)
	}
	if len(feedback) != planFidelityValidationAttempts || feedback[0] != "No prior validation failure." ||
		!strings.Contains(feedback[1], "coverage_after") {
		t.Fatalf("unexpected validation feedback: %#v", feedback)
	}
}

func TestAuditPlanFidelityBatchSalvagesMetadataAfterValidationAttemptLimit(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := []evidence.SourceChunk{{
		ID: uuid.New(), SourceVersionID: sourceVersionID,
		TextContent: "A material fact.", LocatorJSON: json.RawMessage(`{}`),
	}}
	generator := &retryingFidelityGenerator{}
	planner := &PagePlanner{ai: generator}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "Subject"}}}

	audit, err := planner.auditPlanFidelityBatch(context.Background(), PlanParams{
		SourceVersionID: sourceVersionID, Provider: "test", Model: "test",
	}, json.RawMessage(`[]`), plan, initialModelSourceChunks(chunks))
	if err != nil {
		t.Fatal(err)
	}
	if audit == nil || audit.CoverageBefore != 0.9 || audit.CoverageAfter != 0.9 || !audit.Complete {
		t.Fatalf("unexpected salvaged audit: %#v", audit)
	}
	generator.mu.Lock()
	calls := generator.calls
	generator.mu.Unlock()
	if calls != planFidelityValidationAttempts {
		t.Fatalf("calls=%d, want %d", calls, planFidelityValidationAttempts)
	}
}

func TestAuditPlanFidelityBatchIsolatesBadRepairAfterRetryLimit(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := []evidence.SourceChunk{{
		ID: uuid.New(), SourceVersionID: sourceVersionID,
		TextContent: "Clients MUST validate the assertion before use.", LocatorJSON: json.RawMessage(`{}`),
	}}
	generator := &unverifiableFidelityGenerator{}
	planner := &PagePlanner{ai: generator}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "Subject"}}}

	audit, err := planner.auditPlanFidelityBatch(context.Background(), PlanParams{
		SourceVersionID: sourceVersionID, Provider: "test", Model: "test",
	}, json.RawMessage(`[]`), plan, initialModelSourceChunks(chunks))
	if err != nil {
		t.Fatal(err)
	}
	generator.mu.Lock()
	calls := generator.calls
	feedback := append([]string(nil), generator.feedback...)
	generator.mu.Unlock()
	if calls != planFidelityValidationAttempts {
		t.Fatalf("calls=%d, want %d", calls, planFidelityValidationAttempts)
	}
	if audit == nil || len(audit.MissingBlocks) != 0 || audit.CoverageAfter != audit.CoverageBefore {
		t.Fatalf("unexpected isolated audit: %#v", audit)
	}
	if len(feedback) != planFidelityValidationAttempts ||
		!strings.Contains(feedback[1], "never to evidence.quotation") {
		t.Fatalf("unexpected evidence correction feedback: %#v", feedback)
	}
}

func TestPlanFidelityOutcomeErrorPrefersCausalValidationFailure(t *testing.T) {
	causalErr := fmt.Errorf("%w: fidelity route", ai.ErrInvalidOutput)
	err := planFidelityOutcomeError(context.Background(), []planFidelityOutcome{
		{err: context.Canceled},
		{err: causalErr},
		{err: context.Canceled},
	})
	if !errors.Is(err, ai.ErrInvalidOutput) {
		t.Fatalf("error=%v, want causal validation failure", err)
	}
	if code := planErrorCode(err); code != "page_plan_invalid_output" {
		t.Fatalf("code=%q, want page_plan_invalid_output", code)
	}
}

func TestApplyPlanFidelityAuditsRepairsSectionWithoutDuplicating(t *testing.T) {
	evidenceItem := []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "MUST reject", CharStart: 0, CharEnd: 11}}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "JWT profile", Blocks: []PlannedBlock{
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "The profile defines JWT assertions.", Evidence: evidenceItem},
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Processing", Level: 2, Evidence: evidenceItem},
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Servers validate the assertion.", Evidence: evidenceItem},
	}}}}
	audits := []*PlanFidelityAudit{{MissingBlocks: []PlanFidelityMissingBlock{
		{RouteIndex: 0, AfterHeading: "Processing", Text: "Clients MUST reject invalid assertions.", Evidence: evidenceItem},
		{RouteIndex: 0, AfterHeading: "Processing", Text: "Clients MUST reject invalid assertions.", Evidence: evidenceItem},
	}}}
	if applied := applyPlanFidelityAudits(plan, audits); applied != 1 {
		t.Fatalf("applied=%d, want 1", applied)
	}
	if len(plan.Routes[0].Blocks) != 4 || plan.Routes[0].Blocks[3].Text != "Clients MUST reject invalid assertions." {
		t.Fatalf("unexpected repaired blocks: %#v", plan.Routes[0].Blocks)
	}
}

func TestAssessImportPlanQualityUsesServerMetrics(t *testing.T) {
	evidenceItem := []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "The profile defines JWT assertions and validation requirements.", CharStart: 0, CharEnd: 63}}
	processingEvidence := []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "Clients validate JWT assertions before accepting them.", CharStart: 0, CharEnd: 54}}
	plan := &ImportPlan{Profile: SourceProfile{Useful: true}, QualityScore: 0.99,
		Routes: []PageRoute{{Action: RouteCreate, Title: "JWT profile", Confidence: 0.9, Blocks: []PlannedBlock{
			{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "The profile defines JWT assertions and validation requirements.", Evidence: evidenceItem},
			{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Processing", Level: 2, Evidence: evidenceItem},
			{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Clients validate JWT assertions before accepting them.", Evidence: processingEvidence},
		}}}}
	chunks := []evidence.SourceChunk{{TextContent: strings.Repeat("source material ", 20)}}
	good := assessImportPlanQuality(plan, chunks, 0.9, true, DefaultQualityThreshold)
	if !good.Passed {
		t.Fatalf("good score=%f, want >= threshold", good.Overall)
	}
	if bad := assessImportPlanQuality(plan, chunks, 0.5, true, DefaultQualityThreshold); bad.Passed {
		t.Fatalf("bad score=%f, want below threshold", bad.Overall)
	}
	unsupported := *plan
	unsupported.Routes = append([]PageRoute(nil), plan.Routes...)
	unsupported.Routes[0].Blocks = append([]PlannedBlock(nil), plan.Routes[0].Blocks...)
	for index := range unsupported.Routes[0].Blocks {
		unsupported.Routes[0].Blocks[index].Evidence = []CandidateEvidence{{
			ChunkID: uuid.New(), Quotation: "Working with JSON", CharStart: 0, CharEnd: 17,
		}}
	}
	if quality := assessImportPlanQuality(
		&unsupported, chunks, 0.9, true, DefaultQualityThreshold,
	); quality.Passed || quality.Grounding >= 0.65 {
		t.Fatalf("unsupported prose quality=%#v, want grounding failure", quality)
	}
	partiallyUnsupported := *plan
	partiallyUnsupported.Routes = append([]PageRoute(nil), plan.Routes...)
	partiallyUnsupported.Routes[0].Blocks = []PlannedBlock{{
		Type: string(ast.BlockParagraph), Mode: BlockAppend,
		Text:     "Clients validate JWT assertions before accepting them. Servers also publish unrelated deployment metadata.",
		Evidence: processingEvidence,
	}}
	if quality := assessImportPlanQuality(
		&partiallyUnsupported, chunks, 0.9, true, DefaultQualityThreshold,
	); quality.Passed {
		t.Fatalf("partially unsupported paragraph quality=%#v, want failure", quality)
	}
	headingHeavy := *plan
	headingHeavy.Routes = append([]PageRoute(nil), plan.Routes...)
	headingHeavy.Routes[0].Blocks = append([]PlannedBlock(nil), plan.Routes[0].Blocks...)
	for index := 0; index < 8; index++ {
		headingHeavy.Routes[0].Blocks = append(headingHeavy.Routes[0].Blocks,
			PlannedBlock{Type: string(ast.BlockHeading), Text: "Thin section " + string(rune('A'+index)), Level: 2, Evidence: evidenceItem},
			PlannedBlock{Type: string(ast.BlockParagraph), Text: "One short sentence.", Evidence: evidenceItem})
	}
	if quality := assessImportPlanQuality(
		&headingHeavy, chunks, 0.9, true, DefaultQualityThreshold,
	); quality.Passed {
		t.Fatalf("heading-heavy score=%f, want below threshold", quality.Overall)
	}
}

func TestPlanSimilarityPreservesNormativeDifferencesAndSupportsCJK(t *testing.T) {
	if proseEquivalent(
		"Clients must accept valid tokens after signature verification.",
		"Clients must not accept valid tokens before signature verification.",
	) {
		t.Fatal("opposite normative statements must not be merged")
	}
	support := planEvidenceTokenSupport(
		"JSON 文本在使用前必须解析为 JavaScript 对象。",
		[]CandidateEvidence{{
			ChunkID:   uuid.New(),
			Quotation: "JSON 文本必须先经过解析，然后才能作为 JavaScript 对象使用。",
		}},
	)
	if support < 0.65 {
		t.Fatalf("CJK evidence support=%f, want >= 0.65", support)
	}
}

func TestValidateImportPlanForceCreateRequiresExactTitle(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	chunks := []evidence.SourceChunk{{ID: chunkID, SourceVersionID: sourceVersionID, TextContent: "Evidence text", LocatorJSON: json.RawMessage(`{}`)}}
	plan := ImportPlan{
		SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Profile:      SourceProfile{Title: "Source", Summary: "", Language: "en", Useful: true, Subjects: []SourceSubject{}},
		QualityScore: 0.9, Routes: []PageRoute{{Action: RouteCreate, Title: "Different", Reason: "new", Confidence: 0.9,
			RelatedTo: []string{}, Evidence: []CandidateEvidence{},
			Blocks: []PlannedBlock{{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Evidence text",
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Evidence text", CharStart: 0, CharEnd: 13}}}}}},
	}
	raw, _ := json.Marshal(plan)
	_, _, err := ValidateImportPlan(raw, sourceVersionID, chunks, nil, RouteModeForceCreate, "Wanted")
	if !errors.Is(err, ErrNoPagePlan) {
		t.Fatalf("error=%v, want ErrNoPagePlan", err)
	}
}

func TestMergePlannedBlocksKeepsOnlyOneReplacementPerTarget(t *testing.T) {
	blockID := uuid.New().String()
	merged := mergePlannedBlocks(nil, []PlannedBlock{
		{Type: string(ast.BlockParagraph), Mode: BlockReplace, TargetBlockID: &blockID, Text: "first"},
		{Type: string(ast.BlockParagraph), Mode: BlockReplace, TargetBlockID: &blockID, Text: "second"},
	})
	if len(merged) != 1 || merged[0].Text != "first" {
		t.Fatalf("unexpected replacement merge: %#v", merged)
	}
}

func TestCompilePlannedHeadingKeepsEvidenceOutOfVisibleTitle(t *testing.T) {
	composer := &ProposalComposer{ids: id.NewGenerator()}
	citationID := uuid.New()
	block, err := composer.compilePlannedBlock(PlannedBlock{
		Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Verified heading", Level: 2,
	}, []uuid.UUID{citationID})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := block.InlineContent()
	if err != nil {
		t.Fatal(err)
	}
	if block.Level != 2 || len(nodes) != 1 || nodes[0].Type != ast.InlineText || nodes[0].Text != "Verified heading" {
		t.Fatalf("unexpected heading block: %#v nodes=%#v", block, nodes)
	}
}

func TestRefineImportPlanRemovesBatchStitchingArtifacts(t *testing.T) {
	if canonicalHeadingTopic("Authorization Grant Processing") == "authors" {
		t.Fatal("authorization heading must not be classified as an author section")
	}
	evidenceItem := []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "evidence", CharStart: 0, CharEnd: 8}}
	plan := &ImportPlan{Profile: SourceProfile{Subjects: []SourceSubject{
		{Title: "M. Jones", Kind: "person"},
		{Title: "Michael B. Jones", Kind: "person"},
	}}, Routes: []PageRoute{{Action: RouteCreate, Title: "RFC 7523", Blocks: []PlannedBlock{
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Overview", Level: 1, Evidence: evidenceItem},
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "RFC 7523 defines JWT use. It is an OAuth profile.", Evidence: evidenceItem},
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Empty section", Level: 2, Evidence: evidenceItem},
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Details", Level: 2, Evidence: evidenceItem},
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "RFC 7523 defines JWT use. It specifies token processing.", Evidence: evidenceItem},
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "References", Level: 2, Evidence: evidenceItem},
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "A bibliography dump.", Evidence: evidenceItem},
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Authors and Publication", Level: 2, Evidence: evidenceItem},
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Michael B. Jones authored the work.", Evidence: evidenceItem},
		{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Authors", Level: 2, Evidence: evidenceItem},
		{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Michael B. Jones authored the work.", Evidence: evidenceItem},
	}}}}

	refineImportPlan(plan)
	if len(plan.Profile.Subjects) != 1 || plan.Profile.Subjects[0].Title != "Michael B. Jones" {
		t.Fatalf("subjects were not consolidated: %#v", plan.Profile.Subjects)
	}
	blocks := plan.Routes[0].Blocks
	if len(blocks) != 5 {
		t.Fatalf("blocks=%d, want 5: %#v", len(blocks), blocks)
	}
	if blocks[0].Type != string(ast.BlockParagraph) || strings.Contains(blocks[0].Text, "Overview") {
		t.Fatalf("new page did not retain a lead paragraph: %#v", blocks[0])
	}
	combined := ""
	for _, block := range blocks {
		combined += "\n" + block.Text
	}
	for _, unwanted := range []string{"Empty section", "References", "bibliography dump", "\nAuthors\n"} {
		if strings.Contains(combined, unwanted) {
			t.Fatalf("refinement retained %q in %q", unwanted, combined)
		}
	}
	if strings.Count(combined, "RFC 7523 defines JWT use.") != 1 ||
		strings.Count(combined, "Michael B. Jones authored the work.") != 1 {
		t.Fatalf("duplicate sentences survived: %q", combined)
	}
}

func TestRefineImportPlanRemovesRoutesEmptiedByGroundingFilter(t *testing.T) {
	chunkID := uuid.New()
	groundedEvidence := []CandidateEvidence{{
		ChunkID: chunkID, Quotation: "RFC 7523 defines JWT assertion processing.", CharStart: 0, CharEnd: 43,
	}}
	weakEvidence := []CandidateEvidence{{
		ChunkID: chunkID, Quotation: "A tool name appears in passing.", CharStart: 0, CharEnd: 30,
	}}
	plan := &ImportPlan{Profile: SourceProfile{Useful: true}, Routes: []PageRoute{
		{Action: RouteCreate, Title: "RFC 7523", Blocks: []PlannedBlock{{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "RFC 7523 defines JWT assertion processing.", Evidence: groundedEvidence,
		}}},
		{Action: RouteCreate, Title: "Passing mention", Blocks: []PlannedBlock{{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "Passing mention should not become an empty page.", Evidence: weakEvidence,
		}}},
	}}

	removeWeaklyGroundedPlanBlocks(plan)
	refineImportPlan(plan)
	if len(plan.Routes) != 1 || plan.Routes[0].Title != "RFC 7523" {
		t.Fatalf("unexpected routes after final cleanup: %#v", plan.Routes)
	}
}

func TestRefineImportPlanPromotesLeadAndDropsThinCreateRoutes(t *testing.T) {
	if !isDiscardedImportSection("Repository files navigation") {
		t.Fatal("repository navigation heading should be discarded")
	}
	evidenceItem := []CandidateEvidence{{
		ChunkID: uuid.New(), Quotation: "dl-librescore can download scores and provides installation options.", CharStart: 0, CharEnd: 68,
	}}
	plan := &ImportPlan{Profile: SourceProfile{Useful: true}, Routes: []PageRoute{
		{Action: RouteCreate, Title: "dl-librescore", Blocks: []PlannedBlock{
			{Type: string(ast.BlockQuote), Mode: BlockAppend, Text: "DISCLAIMER: This is not an officially endorsed product.", Evidence: evidenceItem},
			{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Installation", Level: 2, Evidence: evidenceItem},
			{Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "dl-librescore can download scores and provides installation options.", Evidence: evidenceItem},
			{Type: string(ast.BlockOrderedList), Mode: BlockAppend, Items: []string{
				"Install the userscript.", "Use the command-line tool.",
			}, Evidence: evidenceItem},
		}},
		{Action: RouteCreate, Title: "Webmscore", Blocks: []PlannedBlock{
			{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Usage", Level: 2, Evidence: evidenceItem},
			{Type: string(ast.BlockOrderedList), Mode: BlockAppend, Items: []string{"Open the website."}, Evidence: evidenceItem},
		}},
	}}

	refineImportPlan(plan)
	if len(plan.Routes) != 1 || plan.Routes[0].Title != "dl-librescore" {
		t.Fatalf("unexpected routes: %#v", plan.Routes)
	}
	if got := plan.Routes[0].Blocks[0].Type; got == string(ast.BlockHeading) {
		t.Fatalf("first block type=%q, want lead content", got)
	}
}

func TestRefineImportPlanKeepsProceduralHeadingBeforeList(t *testing.T) {
	evidenceItem := []CandidateEvidence{{
		ChunkID: uuid.New(), Quotation: "Step evidence.", CharStart: 0, CharEnd: 14,
	}}
	plan := &ImportPlan{Profile: SourceProfile{Useful: true}, Routes: []PageRoute{{
		Action: RouteCreate, Title: "Basic flow", Blocks: []PlannedBlock{
			{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Steps", Level: 2, Evidence: evidenceItem},
			{Type: string(ast.BlockOrderedList), Mode: BlockAppend, Items: []string{
				"Start the request.", "Return the protected resource.",
			}, Evidence: evidenceItem},
		},
	}}}

	refineImportPlan(plan)
	blocks := plan.Routes[0].Blocks
	if len(blocks) != 2 ||
		blocks[0].Type != string(ast.BlockHeading) ||
		blocks[0].Text != "Steps" ||
		blocks[1].Type != string(ast.BlockOrderedList) {
		t.Fatalf("procedural heading/list order changed: %#v", blocks)
	}
}

func TestRefineImportPlanRepairsLateProceduralHeading(t *testing.T) {
	evidenceItem := []CandidateEvidence{{
		ChunkID: uuid.New(), Quotation: "Step evidence.", CharStart: 0, CharEnd: 14,
	}}
	plan := &ImportPlan{Profile: SourceProfile{Useful: true}, Routes: []PageRoute{{
		Action: RouteCreate, Title: "Basic flow", Blocks: []PlannedBlock{
			{Type: string(ast.BlockOrderedList), Mode: BlockAppend, Items: []string{
				"Start the request.", "Return the protected resource.",
			}, Evidence: evidenceItem},
			{Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Steps", Level: 2, Evidence: evidenceItem},
		},
	}}}

	refineImportPlan(plan)
	blocks := plan.Routes[0].Blocks
	if len(blocks) != 2 ||
		blocks[0].Type != string(ast.BlockHeading) ||
		blocks[0].Text != "Steps" ||
		blocks[1].Type != string(ast.BlockOrderedList) {
		t.Fatalf("late procedural heading was not repaired: %#v", blocks)
	}
}

func TestExplicitPlanBlockLimitsConsolidateCrossWindowJSONUpdate(t *testing.T) {
	pageID := uuid.New()
	evidenceItem := func(quotation string) []CandidateEvidence {
		return []CandidateEvidence{{
			ChunkID: uuid.New(), Quotation: quotation, CharStart: 0, CharEnd: len([]rune(quotation)),
		}}
	}
	blocks := []PlannedBlock{{
		Type: string(ast.BlockHeading), Mode: BlockAppend, Text: "Use in web applications", Level: 2,
		Evidence: evidenceItem("Working with JSON"),
	}}
	for index := 0; index < 36; index++ {
		blocks = append(blocks, PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: fmt.Sprintf(
				"JSON is widely used by web application example %d to exchange structured data between a browser and a server.",
				index,
			),
			Evidence: evidenceItem(fmt.Sprintf("Navigation example %d", index)),
		})
	}
	blocks = append(blocks,
		PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "JSON grammar requires double-quoted property names, disallows methods and comments, and rejects trailing commas.",
			Evidence: evidenceItem(
				`Property names must be string literals enclosed in double quotes. Comments and trailing commas are not allowed in JSON.`,
			),
		},
		PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "JSON.parse() deserializes JSON text into a JavaScript value, while JSON.stringify() serializes a JavaScript value into JSON text.",
			Evidence: evidenceItem(
				"Converting between objects and text using JSON.parse() and JSON.stringify().",
			),
		},
		PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "The fetch() API is asynchronous, so callers use async and await.",
			Evidence: evidenceItem(
				"The fetch() API is asynchronous. Use async and await with asynchronous functions.",
			),
		},
		PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "Web applications commonly retrieve JSON over the network by calling fetch(), then use Response.json() to obtain a JavaScript value.",
			Evidence: evidenceItem(
				"To obtain JSON, use the Fetch API: const response = await fetch(request); const value = await response.json().",
			),
		},
		PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "JSON text is a serialized string representation, whereas a JavaScript object is an in-memory value produced after parsing.",
			Evidence: evidenceItem(
				"JSON is a string whose format very much resembles JavaScript object literal format.",
			),
		},
	)
	instructions := "Update only the existing JSON page with one concise section about using JSON in web applications. The content must cover the distinction between JSON text and JavaScript values, serialization and deserialization with JSON.stringify() and JSON.parse(), and network retrieval with fetch() and Response.json(). Do not include JSON grammar, syntax restrictions, RFC history, media types, interoperability, security, tutorial setup, DOM rendering steps, async/await mechanics, or superhero example details. Use at most one heading and at most three focused content blocks, each directly supported by exact MDN evidence."
	plan := &ImportPlan{Profile: SourceProfile{Useful: true}, Routes: []PageRoute{{
		Action: RouteUpdate, Title: "JSON", PageID: &pageID, Blocks: blocks,
	}}}

	refineImportPlan(plan)
	if dropped := applyExplicitPlanBlockLimits(plan, instructions); dropped < 1 {
		t.Fatal("expected duplicate cross-window blocks to be consolidated")
	}
	got := plan.Routes[0].Blocks
	headings, content := 0, 0
	var combined strings.Builder
	for _, block := range got {
		if block.Type == string(ast.BlockHeading) {
			headings++
		} else {
			content++
		}
		combined.WriteString(" ")
		combined.WriteString(plannedBlockText(block))
	}
	if headings != 1 || content < 2 || content > 3 {
		t.Fatalf("headings/content=%d/%d, want 1/2..3: %#v", headings, content, got)
	}
	for _, required := range []string{"JSON.parse()", "JSON.stringify()", "fetch()", "Response.json()", "JSON text"} {
		if !strings.Contains(combined.String(), required) {
			t.Fatalf("consolidated update lost %q: %q", required, combined.String())
		}
	}
	if strings.Contains(combined.String(), "trailing commas") {
		t.Fatalf("consolidated update retained excluded grammar content: %q", combined.String())
	}
	if strings.Contains(combined.String(), "callers use async") {
		t.Fatalf("narrow fetch mechanics displaced requested network retrieval: %q", combined.String())
	}
	if grounding := planMinimumGroundingScore(plan); grounding < minimumPlanBlockGrounding {
		t.Fatalf("minimum grounding=%f, want >= %f", grounding, minimumPlanBlockGrounding)
	}
	if coverage := constrainedPlanInstructionCoverage(plan, instructions); coverage < DefaultQualityThreshold {
		t.Fatalf("instruction coverage=%f, want >= %f", coverage, DefaultQualityThreshold)
	}
	if !importPlanExpansionWithinBudget(plan, []PageCandidate{{
		PageID: pageID, Title: "JSON", Blocks: []PageCandidateBlock{
			{Type: string(ast.BlockParagraph), Text: strings.Repeat("existing article ", 100)},
		},
	}}, instructions) {
		t.Fatal("explicitly constrained update should fit the expansion budget")
	}
}

func TestImportPlanExpansionBudgetRejectsUnboundedUpdate(t *testing.T) {
	pageID := uuid.New()
	blocks := make([]PlannedBlock, 30)
	for index := range blocks {
		blocks[index] = PlannedBlock{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: strings.Repeat(fmt.Sprintf("distinct update %d ", index), 30),
		}
	}
	plan := &ImportPlan{Routes: []PageRoute{{
		Action: RouteUpdate, Title: "JSON", PageID: &pageID, Blocks: blocks,
	}}}
	candidates := []PageCandidate{{
		PageID: pageID, Title: "JSON", Blocks: []PageCandidateBlock{
			{Type: string(ast.BlockParagraph), Text: strings.Repeat("existing article ", 100)},
		},
	}}
	if importPlanExpansionWithinBudget(plan, candidates, "") {
		t.Fatal("unbounded update expansion should fail the quality budget")
	}
	quality := assessImportPlanQuality(
		plan,
		[]evidence.SourceChunk{{TextContent: strings.Repeat("source material ", 500)}},
		1,
		false,
		DefaultQualityThreshold,
	)
	if quality.Passed || quality.Concision != 0 || quality.Overall >= DefaultQualityThreshold {
		t.Fatalf("unexpected expansion quality: %#v", quality)
	}
}

func TestCompilePlannedBlockLinksSelectedEntities(t *testing.T) {
	composer := &ProposalComposer{ids: id.NewGenerator()}
	workID, personID := uuid.New(), uuid.New()
	block, err := composer.compilePlannedBlockWithReferences(PlannedBlock{
		Type: string(ast.BlockParagraph), Mode: BlockAppend,
		Text: "RFC 7523 was authored by Michael B. Jones.",
	}, nil, []entityReferenceTarget{
		{EntityID: workID, Label: "RFC 7523"},
		{EntityID: personID, Label: "Michael B. Jones"},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := block.InlineContent()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 4 || nodes[0].Type != ast.InlineEntityReference || nodes[0].EntityID != workID.String() ||
		nodes[2].Type != ast.InlineEntityReference || nodes[2].EntityID != personID.String() {
		t.Fatalf("unexpected linked prose: %#v", nodes)
	}
}

func TestCompileRelatedPagesBlocksUseStandardSeeAlsoAndDeduplicate(t *testing.T) {
	composer := &ProposalComposer{ids: id.NewGenerator()}
	sourceID, existingID, targetID := uuid.New(), uuid.New(), uuid.New()
	blocks, err := composer.compileRelatedPagesBlocks("zh-Hans", sourceID, []relatedPageTarget{
		{PageID: sourceID, Title: "自己"},
		{PageID: existingID, Title: "已有"},
		{PageID: targetID, Title: "目标"},
		{PageID: targetID, Title: "重复目标"},
	}, map[uuid.UUID]bool{existingID: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 || blocks[0].Type != ast.BlockHeading || blocks[0].Level != 2 || blocks[1].Type != ast.BlockBulletList {
		t.Fatalf("unexpected See also blocks: %#v", blocks)
	}
	heading, err := blocks[0].InlineContent()
	if err != nil {
		t.Fatal(err)
	}
	if len(heading) != 1 || heading[0].Text != "参见" {
		t.Fatalf("unexpected See also heading: %#v", heading)
	}
	if len(blocks[1].Children) != 1 || len(blocks[1].Children[0].Children) != 1 {
		t.Fatalf("unexpected See also list: %#v", blocks[1])
	}
	nodes, err := blocks[1].Children[0].Children[0].InlineContent()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Type != ast.InlinePageReference || nodes[0].TargetPageID != targetID.String() {
		t.Fatalf("unexpected related-page nodes: %#v", nodes)
	}
}

func TestRecallPagesKeepsExplicitTargetBeforeAlphabeticalTruncation(t *testing.T) {
	wikiID := uuid.New()
	zebraID := uuid.New()
	pages := map[uuid.UUID]*page.Page{
		zebraID: {ID: zebraID, WikiID: wikiID, DisplayTitle: "Zebra"},
	}
	candidates := &Candidates{Entities: []EntityCandidate{}}
	for index := 0; index < 13; index++ {
		title := fmt.Sprintf("A%02d", index)
		pageID := uuid.New()
		pages[pageID] = &page.Page{ID: pageID, WikiID: wikiID, DisplayTitle: title}
		candidates.Entities = append(candidates.Entities, EntityCandidate{
			CandidateID: uuid.New(), TypeKey: "topic", Label: title,
		})
	}
	planner := &PagePlanner{pages: recallPageCatalog{wikiID: wikiID, pages: pages}}

	recalled, err := planner.recallPages(context.Background(), PlanParams{
		WikiID: wikiID, TargetPageID: &zebraID, Candidates: candidates,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(recalled) != 12 {
		t.Fatalf("recalled=%d, want capped 12", len(recalled))
	}
	for _, candidate := range recalled {
		if candidate.PageID == zebraID {
			return
		}
	}
	t.Fatalf("explicit Zebra target was dropped: %#v", recalled)
}

func TestPrimaryEntityLabelScoreRejectsGenericTitleFragments(t *testing.T) {
	tests := []struct {
		name, title, label string
		want               int
	}{
		{name: "exact", title: "Semantic Kernel", label: "Semantic Kernel", want: 100},
		{name: "specific phrase", title: "Microsoft Semantic Kernel", label: "Semantic Kernel", want: 75},
		{name: "short acronym", title: "OpenAI API", label: "AI", want: 0},
		{name: "generic fragment", title: "Anby Wiki architecture", label: "Wiki", want: 0},
		{name: "CJK subject", title: "中华人民共和国历史", label: "中华人民共和国", want: 75},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := primaryEntityLabelScore(
				normalizedIdentityText(test.title), test.label,
			); got != test.want {
				t.Fatalf("score=%d, want %d", got, test.want)
			}
		})
	}
}

func TestInspectArticleEndMatterKeepsSeeAlsoAsSingleTerminalSection(t *testing.T) {
	heading := func(title string) *ast.Block {
		content, err := json.Marshal([]*ast.InlineNode{{Type: ast.InlineText, Text: title}})
		if err != nil {
			t.Fatal(err)
		}
		return &ast.Block{
			ID: uuid.NewString(), Type: ast.BlockHeading, Level: 2, Content: content,
		}
	}
	seeAlsoList := &ast.Block{
		ID: uuid.NewString(), Type: ast.BlockBulletList, Children: []*ast.Block{},
	}
	document := &ast.Document{
		Type: "document", SchemaVersion: ast.SchemaVersion,
		Children: []*ast.Block{
			{ID: uuid.NewString(), Type: ast.BlockParagraph, Content: json.RawMessage(`[{"type":"text","text":"body"}]`)},
			heading("参见"), seeAlsoList, heading("拓展阅读"),
		},
	}
	endMatter := inspectArticleEndMatter(document)
	if endMatter.FirstIndex != 1 || endMatter.SeeAlsoIndex != 1 || endMatter.SeeAlsoList != seeAlsoList {
		t.Fatalf("unexpected end-matter inspection: %#v", endMatter)
	}
}

func TestNormalizePlanLinksKeepsExplicitGroundedEdgesOnly(t *testing.T) {
	targetID := uuid.New()
	evidenceItem := CandidateEvidence{ChunkID: uuid.New(), Quotation: "related", CharStart: 0, CharEnd: 7}
	routes := normalizePlanLinks([]PageRoute{
		{Action: RouteCreate, Title: "Alpha", RelatedTo: []string{}, Evidence: []CandidateEvidence{}},
		{Action: RouteUpdate, Title: "Beta", RelatedTo: []string{}, Evidence: []CandidateEvidence{}},
		{Action: RouteLink, Title: "Gamma", PageID: &targetID,
			RelatedTo: []string{" alpha ", "invented", "ALPHA", "Beta"}, Evidence: []CandidateEvidence{evidenceItem}},
	})
	if len(routes) != 3 {
		t.Fatalf("unexpected routes: %#v", routes)
	}
	link := routes[2]
	if len(link.RelatedTo) != 2 || link.RelatedTo[0] != "Alpha" || link.RelatedTo[1] != "Beta" {
		t.Fatalf("unexpected explicit link mapping: %#v", link.RelatedTo)
	}
}

func TestEnsureRequestedPlanLinksRecoversGroundedExistingPages(t *testing.T) {
	jsonID, pointerID, unrelatedID := uuid.New(), uuid.New(), uuid.New()
	evidenceItem := CandidateEvidence{
		ChunkID:   uuid.New(),
		Quotation: "JSON Patch uses JSON Pointer paths to modify JSON documents.",
		CharStart: 0, CharEnd: 59,
	}
	routes := ensureRequestedPlanLinks(
		normalizePlanLinks([]PageRoute{
			{
				Action: RouteCreate, Title: "JSON Patch", Reason: "new subject", Confidence: 0.9,
				Blocks: []PlannedBlock{{
					Type: string(ast.BlockParagraph), Mode: BlockAppend,
					Text: "JSON Patch uses JSON Pointer paths.", Evidence: []CandidateEvidence{evidenceItem},
				}},
			},
			{Action: RouteLink, Title: "JSON", PageID: &jsonID},
		}),
		[]PageCandidate{
			{PageID: jsonID, Title: "JSON"},
			{PageID: pointerID, Title: "JSON Pointer"},
			{PageID: unrelatedID, Title: "HTTP PATCH"},
		},
		"Include link routes to the existing JSON and JSON Pointer pages.",
	)
	routes = normalizePlanLinks(routes)
	if len(routes) != 3 {
		t.Fatalf("routes=%#v, want one actionable route and two links", routes)
	}
	links := map[uuid.UUID]PageRoute{}
	for _, route := range routes {
		if route.Action == RouteLink && route.PageID != nil {
			links[*route.PageID] = route
		}
	}
	for _, pageID := range []uuid.UUID{jsonID, pointerID} {
		link, ok := links[pageID]
		if !ok || len(link.RelatedTo) != 1 || link.RelatedTo[0] != "JSON Patch" ||
			len(link.Evidence) != 1 {
			t.Fatalf("missing grounded link for %s: %#v", pageID, links)
		}
	}
	if _, ok := links[unrelatedID]; ok {
		t.Fatalf("unrequested page received a link route: %#v", links[unrelatedID])
	}

	onlyPointer := normalizePlanLinks(ensureRequestedPlanLinks(
		routes[:1],
		[]PageCandidate{
			{PageID: jsonID, Title: "JSON"},
			{PageID: pointerID, Title: "JSON Pointer"},
		},
		"Include a link route to the existing JSON Pointer page.",
	))
	if len(onlyPointer) != 2 || onlyPointer[1].PageID == nil ||
		*onlyPointer[1].PageID != pointerID {
		t.Fatalf("short title was inferred from a longer requested title: %#v", onlyPointer)
	}
}

func TestEnsureMentionedPlanLinksAddsGroundedCandidateLinks(t *testing.T) {
	jsonID, pointerID, unrelatedID := uuid.New(), uuid.New(), uuid.New()
	evidenceItem := CandidateEvidence{
		ChunkID:   uuid.New(),
		Quotation: "JSON Pointer paths identify changed values.",
		CharStart: 0, CharEnd: 59,
	}
	routes := ensureMentionedPlanLinks([]PageRoute{{
		Action: RouteCreate, Title: "JSON Patch", Reason: "new subject", Confidence: 0.9,
		Blocks: []PlannedBlock{{
			Type: string(ast.BlockParagraph), Mode: BlockAppend,
			Text: "JSON Patch uses JSON Pointer paths.", Evidence: []CandidateEvidence{evidenceItem},
		}},
	}}, []PageCandidate{
		{PageID: jsonID, Title: "JSON"},
		{PageID: pointerID, Title: "JSON Pointer"},
		{PageID: unrelatedID, Title: "HTTP PATCH"},
	})
	routes = normalizePlanLinks(routes)
	if len(routes) != 2 || routes[1].PageID == nil || *routes[1].PageID != pointerID ||
		len(routes[1].RelatedTo) != 1 || routes[1].RelatedTo[0] != "JSON Patch" ||
		len(routes[1].Evidence) != 1 {
		t.Fatalf("unexpected mentioned links: %#v", routes)
	}
}

func TestValidateImportPlanAcceptsGroundedExplicitLink(t *testing.T) {
	sourceVersionID, chunkID, targetPageID := uuid.New(), uuid.New(), uuid.New()
	text := "Alpha is related to Gamma."
	chunks := []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: text, LocatorJSON: json.RawMessage(`{}`),
	}}
	plan := ImportPlan{
		SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Profile:      SourceProfile{Title: "Alpha", Summary: "", Language: "en", Useful: true, Subjects: []SourceSubject{}},
		QualityScore: 0.9,
		Routes: []PageRoute{
			{Action: RouteCreate, Title: "Alpha", Reason: "new subject", Confidence: 0.9,
				RelatedTo: []string{}, Evidence: []CandidateEvidence{},
				Blocks: []PlannedBlock{{Type: string(ast.BlockParagraph), Mode: BlockAppend,
					Text: text, Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: text, CharStart: 0, CharEnd: len([]rune(text))}}}}},
			{Action: RouteLink, Title: "Gamma", PageID: &targetPageID, Reason: "explicit relation", Confidence: 0.8,
				RelatedTo: []string{"Alpha"},
				Evidence:  []CandidateEvidence{{ChunkID: chunkID, Quotation: text, CharStart: 0, CharEnd: len([]rune(text))}},
				Blocks:    []PlannedBlock{}},
		},
	}
	raw, _ := json.Marshal(plan)
	validated, _, err := ValidateImportPlan(raw, sourceVersionID, chunks,
		[]PageCandidate{{PageID: targetPageID, Title: "Gamma", Blocks: []PageCandidateBlock{}}}, RouteModeAuto, "")
	if err != nil {
		t.Fatal(err)
	}
	validated.Routes = normalizePlanLinks(validated.Routes)
	if len(validated.Routes) != 2 || len(validated.Routes[1].RelatedTo) != 1 ||
		validated.Routes[1].RelatedTo[0] != "Alpha" || len(validated.Routes[1].Evidence) != 1 {
		t.Fatalf("unexpected grounded link: %#v", validated.Routes)
	}
}

func TestNormalizeImportPlanCollectionsProducesContractArrays(t *testing.T) {
	plan := &ImportPlan{
		SchemaVersion:   1,
		SourceVersionID: uuid.New(),
		Profile: SourceProfile{
			Title: "Source", Summary: "Summary", Language: "en", Useful: true,
		},
		Routes: []PageRoute{{
			Action: RouteCreate, Title: "Page", Reason: "new", Confidence: 0.9,
			Blocks: []PlannedBlock{{
				Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Text",
			}},
		}},
		QualityScore: 0.9,
	}

	normalizeImportPlanCollections(plan)
	encoded, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	profile := document["profile"].(map[string]any)
	routes := document["routes"].([]any)
	route := routes[0].(map[string]any)
	blocks := route["blocks"].([]any)
	block := blocks[0].(map[string]any)
	for name, value := range map[string]any{
		"profile.subjects": profile["subjects"],
		"route.related_to": route["related_to"],
		"route.evidence":   route["evidence"],
		"route.blocks":     route["blocks"],
		"block.evidence":   block["evidence"],
	} {
		if _, ok := value.([]any); !ok {
			t.Fatalf("%s encoded as %T (%v), want JSON array", name, value, value)
		}
	}
}

func TestPlanningInputJSONPreservesSameJobReplanInputs(t *testing.T) {
	pageID := uuid.New()
	raw, err := planningInputJSON(PlanningInput{
		Title: "  Target page  ", Instructions: "  Focus on verified changes.  ",
		RouteMode: RouteModeForceUpdate, PageID: &pageID, QualityThreshold: 0.82,
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodePlanningInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Title != "Target page" ||
		decoded.Instructions != "Focus on verified changes." ||
		decoded.RouteMode != RouteModeForceUpdate ||
		decoded.PageID == nil || *decoded.PageID != pageID ||
		decoded.QualityThreshold != 0.82 {
		t.Fatalf("unexpected planning input: %#v", decoded)
	}
}

func TestPlanningInputForceUpdateRequiresTargetPage(t *testing.T) {
	if _, err := planningInputJSON(PlanningInput{
		RouteMode: RouteModeForceUpdate,
	}); !errors.Is(err, ErrInvalidJob) {
		t.Fatalf("error=%v, want ErrInvalidJob", err)
	}
}
