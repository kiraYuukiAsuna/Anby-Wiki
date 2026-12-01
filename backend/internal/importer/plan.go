package importer

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/anby/wiki/backend/internal/ai"
	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/collection"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/backend/internal/page"
	"github.com/anby/wiki/backend/internal/platform/id"
)

const (
	ImportPlanSchemaURL           = "https://anby.wiki/schemas/import-plan/v1/plan.schema.json"
	ImportPlanGenerationSchemaURL = "https://anby.wiki/schemas/import-plan-generation/v1/plan.schema.json"
	ImportPlanPromptKey           = "source-import-plan-v13"
	planBatchConcurrency          = 3
	planLeafValidationAttempts    = 3

	RouteCreate = "create"
	RouteUpdate = "update"
	RouteLink   = "link"
	RouteIgnore = "ignore"

	BlockAppend  = "append"
	BlockReplace = "replace"

	RouteModeAuto        = "auto"
	RouteModeForceCreate = "force_create"
	RouteModeForceUpdate = "force_update"
)

var (
	ErrImportPlanNotFound = errors.New("importer: ImportPlan 不存在")
	ErrNoPagePlan         = errors.New("importer: 没有形成可审核页面计划")
	ErrPlanTargetConflict = errors.New("importer: 页面规划目标冲突")
)

//go:embed schema/import-plan.schema.json
var importPlanSchemaJSON []byte

var compiledImportPlanSchema = mustCompileImportPlanSchema()

//go:embed schema/import-plan-generation.schema.json
var importPlanGenerationSchemaJSON []byte

var compiledImportPlanGenerationSchema = mustCompileJSONSchema(
	ImportPlanGenerationSchemaURL,
	importPlanGenerationSchemaJSON,
)

func ImportPlanSchemaJSON() json.RawMessage {
	return append(json.RawMessage(nil), importPlanSchemaJSON...)
}

// ImportPlanGenerationSchemaJSON is deliberately smaller than the persisted
// ImportPlan contract. The model supplies semantic choices and exact quotes;
// the service owns immutable IDs, offsets, page metadata, defaults, and score.
func ImportPlanGenerationSchemaJSON() json.RawMessage {
	return append(json.RawMessage(nil), importPlanGenerationSchemaJSON...)
}

type SourceProfile struct {
	Title    string          `json:"title"`
	Summary  string          `json:"summary"`
	Language string          `json:"language"`
	Useful   bool            `json:"useful"`
	Subjects []SourceSubject `json:"subjects"`
}

type SourceSubject struct {
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
}

// PlannedBlock is a model-authored content intent. It deliberately carries
// prose and evidence rather than authoritative AST IDs. The composer assigns
// IDs and compiles it into Typed Block AST or block-level Proposal operations.
type PlannedBlock struct {
	Type            string              `json:"type"`
	Mode            string              `json:"mode"`
	TargetBlockID   *string             `json:"target_block_id"`
	Text            string              `json:"text,omitempty"`
	Level           int                 `json:"level,omitempty"`
	IsToggleable    bool                `json:"is_toggleable,omitempty"`
	Checked         *bool               `json:"checked,omitempty"`
	Kind            string              `json:"kind,omitempty"`
	Icon            string              `json:"icon,omitempty"`
	Color           string              `json:"color,omitempty"`
	Language        string              `json:"language,omitempty"`
	Caption         string              `json:"caption,omitempty"`
	Expression      string              `json:"expression,omitempty"`
	Items           []string            `json:"items,omitempty"`
	Rows            [][]string          `json:"rows,omitempty"`
	HasColumnHeader bool                `json:"has_column_header,omitempty"`
	HasRowHeader    bool                `json:"has_row_header,omitempty"`
	Children        []PlannedBlock      `json:"children,omitempty"`
	Evidence        []CandidateEvidence `json:"evidence"`
	TargetBlockHash *string             `json:"target_block_hash,omitempty"`
}

type PageRoute struct {
	Action            string                        `json:"action"`
	Title             string                        `json:"title"`
	PageID            *uuid.UUID                    `json:"page_id"`
	PlannedRevisionID *uuid.UUID                    `json:"planned_revision_id,omitempty"`
	Reason            string                        `json:"reason"`
	Confidence        float64                       `json:"confidence"`
	RelatedTo         []string                      `json:"related_to"`
	Evidence          []CandidateEvidence           `json:"evidence"`
	Blocks            []PlannedBlock                `json:"blocks"`
	Collections       []PlannedCollectionMembership `json:"collections,omitempty"`
}

type PlannedCollectionMembership struct {
	CollectionID uuid.UUID           `json:"collection_id"`
	Title        string              `json:"title"`
	Reason       string              `json:"reason"`
	Confidence   float64             `json:"confidence"`
	Evidence     []CandidateEvidence `json:"evidence"`
}

type CollectionCandidate struct {
	CollectionID uuid.UUID `json:"collection_id"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
}

type CollectionPlanningCatalog interface {
	List(context.Context, uuid.UUID, string, int) (*collection.CollectionPage, error)
}

type ImportPlan struct {
	SchemaVersion           int           `json:"schema_version"`
	SourceVersionID         uuid.UUID     `json:"source_version_id"`
	Profile                 SourceProfile `json:"profile"`
	Routes                  []PageRoute   `json:"routes"`
	QualityScore            float64       `json:"quality_score"`
	Quality                 *PlanQuality  `json:"quality,omitempty"`
	PromptInjectionDetected bool          `json:"prompt_injection_detected"`
}

type PlanQuality struct {
	Fidelity  float64 `json:"fidelity"`
	Grounding float64 `json:"grounding"`
	Structure float64 `json:"structure"`
	Concision float64 `json:"concision"`
	Routing   float64 `json:"routing"`
	Overall   float64 `json:"overall"`
	Threshold float64 `json:"threshold"`
	Passed    bool    `json:"passed"`
}

type ImportPlanRecord struct {
	ID              uuid.UUID
	ImportJobID     uuid.UUID
	SourceVersionID uuid.UUID
	Revision        int
	ParentPlanID    *uuid.UUID
	PlanningInput   json.RawMessage
	InputHash       string
	SchemaVersion   int
	PromptKey       string
	PromptVersion   int
	Model           string
	PlanJSON        json.RawMessage
	QualityScore    float64
	CreatedBy       uuid.UUID
	CreatedAt       time.Time
}

type PlanVersion struct {
	ID            uuid.UUID       `json:"id"`
	Revision      int             `json:"revision"`
	ParentPlanID  *uuid.UUID      `json:"parent_plan_id"`
	PlanningInput json.RawMessage `json:"planning_input"`
	QualityScore  float64         `json:"quality_score"`
	CreatedBy     uuid.UUID       `json:"created_by"`
	CreatedAt     time.Time       `json:"created_at"`
}

type PageCandidateBlock struct {
	ID   string `json:"block_id"`
	Type string `json:"type"`
	Text string `json:"text"`
	Hash string `json:"hash"`
}

type PageCandidate struct {
	PageID            uuid.UUID            `json:"page_id"`
	Title             string               `json:"title"`
	MatchedOn         string               `json:"matched_on"`
	CurrentRevisionID *uuid.UUID           `json:"current_revision_id"`
	Blocks            []PageCandidateBlock `json:"blocks"`
}

type PagePlanningCatalog interface {
	SearchPages(context.Context, uuid.UUID, string, string, int) ([]page.PageSearchHit, error)
	ResolveTitle(context.Context, uuid.UUID, string, string) (*page.ResolvedPage, error)
	GetPage(context.Context, uuid.UUID) (*page.Page, error)
	CurrentContent(context.Context, uuid.UUID) (*page.Revision, *page.ContentSnapshot, error)
}

type PagePlanner struct {
	repo        *Repository
	pages       PagePlanningCatalog
	ai          StructuredGenerator
	ids         *id.Generator
	collections CollectionPlanningCatalog
}

func NewPagePlanner(repo *Repository, pages PagePlanningCatalog, gateway StructuredGenerator, ids *id.Generator) *PagePlanner {
	return &PagePlanner{repo: repo, pages: pages, ai: gateway, ids: ids}
}

func (p *PagePlanner) WithCollections(catalog CollectionPlanningCatalog) *PagePlanner {
	p.collections = catalog
	return p
}

type PlanParams struct {
	SourceVersionID      uuid.UUID
	SourceLabel          string
	PreferredTitle       string
	Instructions         string
	RouteMode            string
	TargetPageID         *uuid.UUID
	WikiID               uuid.UUID
	Chunks               []evidence.SourceChunk
	Candidates           *Candidates
	Provider             string
	Model                string
	MaxInputTokens       int
	QualityThreshold     float64
	SafetyReviewed       bool
	PlanningInput        json.RawMessage
	ActorID              uuid.UUID
	InputHash            string
	ImportJobID          *uuid.UUID
	ImportRunID          *uuid.UUID
	collectionCandidates []CollectionCandidate
}

type PlanResult struct {
	Record *ImportPlanRecord
	Plan   *ImportPlan
	Reused bool
}

func (p *PagePlanner) Plan(ctx context.Context, params PlanParams) (*PlanResult, error) {
	if p == nil || p.repo == nil || p.pages == nil || p.ai == nil || p.ids == nil ||
		params.SourceVersionID == uuid.Nil || params.WikiID == uuid.Nil ||
		params.ActorID == uuid.Nil || params.ImportJobID == nil ||
		*params.ImportJobID == uuid.Nil || !validSHA256(params.InputHash) {
		return nil, ErrInvalidJob
	}
	if params.RouteMode == "" {
		params.RouteMode = RouteModeAuto
	}
	if params.RouteMode != RouteModeAuto && params.RouteMode != RouteModeForceCreate &&
		params.RouteMode != RouteModeForceUpdate {
		return nil, ErrInvalidJob
	}
	if params.RouteMode == RouteModeForceCreate && strings.TrimSpace(params.PreferredTitle) == "" {
		return nil, ErrInvalidJob
	}
	if params.RouteMode == RouteModeForceUpdate &&
		(params.TargetPageID == nil || *params.TargetPageID == uuid.Nil) {
		return nil, ErrInvalidJob
	}
	if len(params.PlanningInput) == 0 {
		var err error
		params.PlanningInput, err = planningInputJSON(PlanningInput{
			Title: params.PreferredTitle, Instructions: params.Instructions,
			RouteMode: params.RouteMode, PageID: params.TargetPageID,
			QualityThreshold: params.QualityThreshold,
		})
		if err != nil {
			return nil, err
		}
	}
	if DetectPromptInjection(chunkTexts(params.Chunks)) {
		return nil, ErrQualityGate
	}
	if existing, err := p.repo.GetImportPlan(ctx, *params.ImportJobID, params.InputHash); err == nil {
		var plan ImportPlan
		if err := json.Unmarshal(existing.PlanJSON, &plan); err != nil {
			return nil, err
		}
		if plan.PromptInjectionDetected && !params.SafetyReviewed {
			return nil, ErrQualityGate
		}
		normalizeImportPlanCollections(&plan)
		return &PlanResult{Record: existing, Plan: &plan, Reused: true}, nil
	} else if !errors.Is(err, ErrImportPlanNotFound) {
		return nil, err
	}

	candidatePages, err := p.recallPages(ctx, params)
	if err != nil {
		return nil, err
	}
	params.collectionCandidates, err = p.recallCollections(ctx, params.WikiID)
	if err != nil {
		return nil, err
	}
	generated, err := p.generatePlan(ctx, params, candidatePages)
	if err != nil {
		return nil, err
	}
	plan := generated.Plan
	planCoverage := generated.coverage
	if plan.PromptInjectionDetected && !params.SafetyReviewed {
		return nil, ErrQualityGate
	}
	collisionPages, err := p.resolveCreateCollisions(ctx, params, plan)
	if err != nil {
		return nil, err
	}
	candidatePages = mergePageCandidates(candidatePages, collisionPages)
	p.removeNoOpUpdates(plan, candidatePages)
	plan.Routes = mergePageRoutes(plan.Routes)
	plan.Routes = normalizePlanLinks(plan.Routes)
	plan.Routes = ensureRequestedPlanLinks(plan.Routes, candidatePages, params.Instructions)
	plan.Routes = ensureMentionedPlanLinks(plan.Routes, candidatePages)
	refineImportPlan(plan)
	ensurePlanPreformattedBlocks(plan, params.Chunks, params.Instructions)
	ensurePlanStructuredBlocks(plan, params.Chunks)
	applyExplicitPlanBlockLimits(plan, params.Instructions)
	if plan.Profile.Useful && actionablePageRouteCount(plan.Routes) == 0 {
		return nil, ErrNoPagePlan
	}
	fidelity, err := p.ensurePlanFidelity(ctx, params, plan)
	if err != nil && !errors.Is(err, ErrQualityGate) {
		return nil, err
	}
	ensurePlanPreformattedBlocks(plan, params.Chunks, params.Instructions)
	ensurePlanStructuredBlocks(plan, params.Chunks)
	applyExplicitPlanBlockLimits(plan, params.Instructions)
	removeWeaklyGroundedPlanBlocks(plan)
	refineImportPlan(plan)
	if plan.Profile.Useful && actionablePageRouteCount(plan.Routes) == 0 {
		return nil, ErrNoPagePlan
	}
	fidelity = min(fidelity, constrainedPlanInstructionCoverage(plan, params.Instructions))
	fidelity = min(fidelity, preformattedPlanCoverage(plan, params.Chunks, params.Instructions))
	threshold := params.QualityThreshold
	if threshold < DefaultQualityThreshold {
		threshold = DefaultQualityThreshold
	}
	quality := assessImportPlanQuality(
		plan,
		params.Chunks,
		fidelity*planCoverage,
		importPlanExpansionWithinBudget(plan, candidatePages, params.Instructions),
		threshold,
	)
	plan.Quality = &quality
	plan.QualityScore = quality.Overall
	normalizeImportPlanCollections(plan)
	canonical, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	recordID, err := p.ids.New()
	if err != nil {
		return nil, err
	}
	record := &ImportPlanRecord{
		ID: recordID, ImportJobID: *params.ImportJobID, SourceVersionID: params.SourceVersionID, InputHash: params.InputHash,
		PlanningInput: params.PlanningInput, CreatedBy: params.ActorID,
		SchemaVersion: 1, PromptKey: generated.PromptKey, PromptVersion: generated.PromptVersion,
		Model: generated.Model, PlanJSON: canonical, QualityScore: plan.QualityScore,
	}
	inserted, err := p.repo.InsertImportPlanIfAbsent(ctx, record)
	if err != nil {
		return nil, err
	}
	if !inserted {
		record, err = p.repo.GetImportPlan(ctx, *params.ImportJobID, params.InputHash)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(record.PlanJSON, plan); err != nil {
			return nil, err
		}
		normalizeImportPlanCollections(plan)
	}
	return &PlanResult{Record: record, Plan: plan, Reused: !inserted}, nil
}

type generatedImportPlan struct {
	Plan          *ImportPlan
	PromptKey     string
	PromptVersion int
	Model         string
	coverage      float64
}

type generatedPlanBatch struct {
	plans          []*ImportPlan
	result         *ai.Result
	failedWeight   int
	recoverableErr error
}

func (p *PagePlanner) generatePlan(ctx context.Context, params PlanParams, candidates []PageCandidate) (*generatedImportPlan, error) {
	batches := batchPlanSourceChunks(initialModelSourceChunks(params.Chunks), params.MaxInputTokens)
	if overBudget := oversizedModelSourceChunks(batches, modelChunkBudget(params.MaxInputTokens)); len(overBudget) > 0 {
		return nil, ErrModelInputTooLarge
	}
	type planBatchOutcome struct {
		batch generatedPlanBatch
		err   error
	}
	outcomes := make([]planBatchOutcome, len(batches))
	limit := make(chan struct{}, planBatchConcurrency)
	var wait sync.WaitGroup
	for index := range batches {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			select {
			case limit <- struct{}{}:
				defer func() { <-limit }()
			case <-ctx.Done():
				outcomes[index].err = ctx.Err()
				return
			}
			outcomes[index].batch, outcomes[index].err =
				p.generatePlanBatch(ctx, params, candidates, batches[index])
		}(index)
	}
	wait.Wait()

	parts := make([]*ImportPlan, 0, len(batches))
	var first *ai.Result
	var firstError error
	totalWeight, failedWeight := 0, 0
	for index := range outcomes {
		outcome := outcomes[index]
		weight := max(1, modelSourceChunkRuneCount(batches[index]))
		totalWeight += weight
		if outcome.err != nil {
			return nil, outcome.err
		}
		failedWeight += outcome.batch.failedWeight
		if firstError == nil && outcome.batch.recoverableErr != nil {
			firstError = outcome.batch.recoverableErr
		}
		if outcome.batch.result == nil {
			continue
		}
		result := outcome.batch.result
		if first == nil {
			first = result
		} else if result.PromptKey != first.PromptKey || result.PromptVersion != first.PromptVersion ||
			result.Model != first.Model {
			return nil, fmt.Errorf("%w: inconsistent import plan batch metadata", ai.ErrInvalidOutput)
		}
		parts = append(parts, outcome.batch.plans...)
	}
	if firstError != nil && (len(parts) == 0 || totalWeight == 0 ||
		float64(totalWeight-failedWeight)/float64(totalWeight) < DefaultQualityThreshold) {
		return nil, firstError
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if first == nil || len(parts) == 0 {
		return nil, fmt.Errorf("%w: no import plan result", ai.ErrInvalidOutput)
	}
	merged := mergeImportPlanParts(params.SourceVersionID, parts)
	refineImportPlan(merged)
	if params.RouteMode == RouteModeForceCreate && !hasForcedCreateRoute(merged.Routes, params.PreferredTitle) {
		return nil, ErrNoPagePlan
	}
	if params.RouteMode == RouteModeForceUpdate &&
		!hasForcedUpdateRoute(merged.Routes, *params.TargetPageID) {
		return nil, ErrNoPagePlan
	}
	coverage := 1.0
	if failedWeight > 0 {
		coverage = float64(totalWeight-failedWeight) / float64(totalWeight)
	}
	return &generatedImportPlan{Plan: merged, PromptKey: first.PromptKey,
		PromptVersion: first.PromptVersion, Model: first.Model, coverage: coverage}, nil
}

func isRecoverablePlanWindowError(err error) bool {
	return isAdaptiveBatchError(err) || isPlanSemanticValidationError(err)
}

func (p *PagePlanner) generatePlanBatch(ctx context.Context, params PlanParams, candidates []PageCandidate,
	chunks []modelSourceChunk) (generatedPlanBatch, error) {
	plan, result, err := p.generateValidatedPlanBatch(ctx, params, candidates, chunks)
	if err == nil {
		return generatedPlanBatch{plans: []*ImportPlan{plan}, result: result}, nil
	}
	if !isRecoverablePlanWindowError(err) {
		return generatedPlanBatch{}, err
	}
	leftChunks, rightChunks, ok := splitModelSourceChunks(chunks)
	if !ok {
		return generatedPlanBatch{
			failedWeight: modelSourceChunkRuneCount(chunks), recoverableErr: err,
		}, nil
	}
	left, leftErr := p.generatePlanBatch(ctx, params, candidates, leftChunks)
	if leftErr != nil {
		return generatedPlanBatch{}, leftErr
	}
	right, rightErr := p.generatePlanBatch(ctx, params, candidates, rightChunks)
	if rightErr != nil {
		return generatedPlanBatch{}, rightErr
	}
	combined := generatedPlanBatch{
		plans:        append(append([]*ImportPlan{}, left.plans...), right.plans...),
		failedWeight: left.failedWeight + right.failedWeight,
	}
	if left.recoverableErr != nil {
		combined.recoverableErr = left.recoverableErr
	} else {
		combined.recoverableErr = right.recoverableErr
	}
	switch {
	case left.result == nil:
		combined.result = right.result
	case right.result == nil:
		combined.result = left.result
	case left.result.PromptKey != right.result.PromptKey ||
		left.result.PromptVersion != right.result.PromptVersion || left.result.Model != right.result.Model:
		return generatedPlanBatch{}, fmt.Errorf("%w: inconsistent split plan metadata", ai.ErrInvalidOutput)
	default:
		combined.result = left.result
	}
	return combined, nil
}

// generateValidatedPlanBatch lets adaptive splitting handle complex
// multi-chunk failures, but gives an irreducible single-chunk window three
// semantic attempts. Without this leaf correction a provider-valid response
// with one bad quotation could make the whole import fail after splitting had
// already exhausted every smaller input shape.
func (p *PagePlanner) generateValidatedPlanBatch(ctx context.Context, params PlanParams,
	candidates []PageCandidate, chunks []modelSourceChunk) (*ImportPlan, *ai.Result, error) {
	maxAttempts := 1
	if len(chunks) == 1 {
		maxAttempts = planLeafValidationAttempts
	}
	validationFeedback := "No prior validation failure."
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		result, err := p.generatePlanOnce(ctx, params, candidates, chunks, validationFeedback)
		if err != nil {
			return nil, nil, err
		}
		plan, _, err := DecodeGeneratedImportPlan(result.JSON, params.SourceVersionID, modelSourceChunkViews(chunks),
			candidates, params.collectionCandidates, params.RouteMode)
		if err == nil {
			remapImportPlanEvidence(plan, chunks)
			return plan, result, nil
		}
		if !isPlanSemanticValidationError(err) {
			return nil, nil, err
		}
		lastErr = err
		validationFeedback = planValidationFeedback(err)
	}
	return nil, nil, lastErr
}

func isPlanSemanticValidationError(err error) bool {
	var providerErr *ai.ProviderError
	if errors.As(err, &providerErr) {
		return false
	}
	return errors.Is(err, ai.ErrInvalidOutput) || errors.Is(err, ErrEvidenceRequired)
}

func planValidationFeedback(err error) string {
	if errors.Is(err, ErrEvidenceRequired) {
		return "The previous response lost all verifiable evidence in this source window. Copy each quotation from exactly one supplied chunk_id and preserve every letter, punctuation mark, line break, and indentation. Do not calculate offsets; the server derives them."
	}
	return "The previous response passed JSON generation but failed application validation. Use only supplied page_id and replace_block_id values, include only fields present in the schema, and keep every evidence quotation verbatim."
}

func (p *PagePlanner) generatePlanOnce(ctx context.Context, params PlanParams, candidates []PageCandidate,
	chunks []modelSourceChunk, validationFeedback string) (*ai.Result, error) {
	chunksJSON, err := json.Marshal(planModelChunkViews(chunks))
	if err != nil {
		return nil, err
	}
	candidatesJSON, err := json.Marshal(candidates)
	if err != nil {
		return nil, err
	}
	collections := params.collectionCandidates
	if collections == nil {
		collections = []CollectionCandidate{}
	}
	collectionsJSON, err := json.Marshal(collections)
	if err != nil {
		return nil, err
	}
	entities := []map[string]any{}
	for _, candidate := range rankedEntityCandidates(params.Candidates, 24) {
		entities = append(entities, map[string]any{
			"type": candidate.TypeKey, "label": candidate.Label, "aliases": candidate.Aliases,
		})
	}
	entitiesJSON, err := json.Marshal(entities)
	if err != nil {
		return nil, err
	}
	return p.ai.Generate(ctx, ai.Request{
		Provider: params.Provider, Model: params.Model, PromptKey: ImportPlanPromptKey,
		Variables: map[string]any{
			"source_version_id":     params.SourceVersionID.String(),
			"source_label":          strings.TrimSpace(params.SourceLabel),
			"preferred_title":       strings.TrimSpace(params.PreferredTitle),
			"instructions":          strings.TrimSpace(params.Instructions),
			"route_mode":            params.RouteMode,
			"entities_json":         string(entitiesJSON),
			"candidate_pages":       string(candidatesJSON),
			"candidate_collections": string(collectionsJSON),
			"chunks_json":           string(chunksJSON),
			"validation_feedback":   validationFeedback,
		},
		ImportJobID: params.ImportJobID, ImportRunID: params.ImportRunID,
	})
}

func ValidateImportPlan(raw []byte, sourceVersionID uuid.UUID, chunks []evidence.SourceChunk,
	candidates []PageCandidate, routeMode, preferredTitle string) (*ImportPlan, json.RawMessage, error) {
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil || compiledImportPlanSchema.Validate(instance) != nil {
		return nil, nil, fmt.Errorf("%w: import plan schema", ai.ErrInvalidOutput)
	}
	var plan ImportPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return nil, nil, fmt.Errorf("%w: import plan document", ai.ErrInvalidOutput)
	}
	if plan.SourceVersionID != sourceVersionID {
		plan.SourceVersionID = sourceVersionID
		plan.QualityScore *= 0.9
	}
	candidateByID := make(map[uuid.UUID]PageCandidate, len(candidates))
	blockOwner := map[string]uuid.UUID{}
	blockByID := map[string]PageCandidateBlock{}
	for _, candidate := range candidates {
		candidateByID[candidate.PageID] = candidate
		for _, block := range candidate.Blocks {
			blockOwner[block.ID] = candidate.PageID
			blockByID[block.ID] = block
		}
	}
	catalog := newEvidenceCatalog(sourceVersionID, chunks)
	originalBlocks, retainedBlocks := 0, 0
	routes := make([]PageRoute, 0, len(plan.Routes))
	for _, route := range plan.Routes {
		route.Title = strings.TrimSpace(route.Title)
		route.Reason = strings.TrimSpace(route.Reason)
		if route.Title == "" || route.Reason == "" {
			continue
		}
		if route.Action == RouteUpdate || route.Action == RouteLink {
			if route.PageID == nil {
				if route.Action == RouteUpdate {
					continue
				}
			} else {
				candidate, ok := candidateByID[*route.PageID]
				if !ok {
					continue
				}
				route.Title = candidate.Title
				if route.PlannedRevisionID == nil {
					route.PlannedRevisionID = candidate.CurrentRevisionID
				}
			}
		}
		if route.Action == RouteLink {
			route.Evidence = catalog.normalize(route.Evidence)
			if len(route.Evidence) == 0 {
				continue
			}
			route.RelatedTo = normalizedRelatedTitles(route.RelatedTo)
			if len(route.RelatedTo) == 0 {
				continue
			}
		}
		if routeMode == RouteModeForceCreate && route.Action != RouteCreate && route.Action != RouteIgnore {
			continue
		}
		if routeMode == RouteModeForceUpdate && route.Action != RouteUpdate && route.Action != RouteIgnore {
			continue
		}
		blocks := make([]PlannedBlock, 0, len(route.Blocks))
		for _, block := range route.Blocks {
			originalBlocks++
			block.Evidence = catalog.normalize(block.Evidence)
			if len(block.Evidence) == 0 {
				continue
			}
			if route.Action == RouteCreate && (block.Mode != BlockAppend || block.TargetBlockID != nil) {
				continue
			}
			if route.Action == RouteUpdate && block.Mode == BlockReplace {
				if block.TargetBlockID == nil || blockOwner[*block.TargetBlockID] != *route.PageID {
					continue
				}
				if block.TargetBlockHash == nil {
					if candidateBlock, ok := blockByID[*block.TargetBlockID]; ok {
						hash := candidateBlock.Hash
						block.TargetBlockHash = &hash
					}
				}
			}
			if route.Action == RouteUpdate && block.Mode == BlockAppend && block.TargetBlockID != nil {
				continue
			}
			if !validPlannedBlockContent(block) {
				continue
			}
			retainedBlocks++
			blocks = append(blocks, block)
		}
		route.Blocks = blocks
		if (route.Action == RouteCreate || route.Action == RouteUpdate) && len(route.Blocks) == 0 {
			continue
		}
		routes = append(routes, route)
	}
	plan.Routes = routes
	if routeMode == RouteModeForceCreate {
		wanted, err := page.NormalizeTitle(preferredTitle)
		if err != nil {
			return nil, nil, err
		}
		found := false
		for index := range plan.Routes {
			if plan.Routes[index].Action != RouteCreate {
				continue
			}
			title, titleErr := page.NormalizeTitle(plan.Routes[index].Title)
			if titleErr == nil && title == wanted {
				plan.Routes[index].Title = strings.TrimSpace(preferredTitle)
				found = true
			}
		}
		if !found {
			return nil, nil, ErrNoPagePlan
		}
	}
	if originalBlocks > 0 && retainedBlocks == 0 && plan.Profile.Useful {
		return nil, nil, ErrEvidenceRequired
	}
	if originalBlocks > 0 && retainedBlocks < originalBlocks {
		plan.QualityScore *= float64(retainedBlocks) / float64(originalBlocks)
	}
	canonical, _ := json.Marshal(&plan)
	return &plan, canonical, nil
}

func validPlannedBlockContent(block PlannedBlock) bool {
	for _, child := range block.Children {
		if child.Mode != BlockAppend || child.TargetBlockID != nil ||
			!validPlannedBlockContent(child) {
			return false
		}
	}
	switch block.Type {
	case string(ast.BlockHeading):
		return strings.TrimSpace(block.Text) != "" &&
			block.Level >= 1 && block.Level <= 6 &&
			(block.IsToggleable || len(block.Children) == 0)
	case string(ast.BlockParagraph), string(ast.BlockQuote):
		return strings.TrimSpace(block.Text) != "" && len(block.Children) == 0
	case string(ast.BlockCode), string(ast.BlockPreformatted):
		wanted := preformattedKey(block.Text)
		if wanted == "" || len(block.Children) != 0 {
			return false
		}
		if block.Type == string(ast.BlockPreformatted) &&
			!validPreformattedKind(block.Kind) {
			return false
		}
		for _, item := range block.Evidence {
			if preformattedKey(item.Quotation) == wanted {
				return true
			}
		}
		return false
	case string(ast.BlockBulletList), string(ast.BlockOrderedList):
		if strings.TrimSpace(block.Text) != "" || len(block.Items) == 0 ||
			len(block.Children) != 0 {
			return false
		}
		for _, item := range block.Items {
			if strings.TrimSpace(item) == "" {
				return false
			}
		}
		return true
	case string(ast.BlockTodo):
		return strings.TrimSpace(block.Text) != "" && block.Checked != nil
	case string(ast.BlockToggle):
		return strings.TrimSpace(block.Text) != ""
	case string(ast.BlockCallout):
		return strings.TrimSpace(block.Text) != "" &&
			validCalloutKind(block.Kind) && validCalloutColor(block.Color)
	case string(ast.BlockTable):
		if len(block.Rows) == 0 || len(block.Children) != 0 {
			return false
		}
		width := len(block.Rows[0])
		if width == 0 {
			return false
		}
		for _, row := range block.Rows {
			if len(row) != width {
				return false
			}
		}
		return true
	case string(ast.BlockEquation):
		return strings.TrimSpace(block.Expression) != "" && len(block.Children) == 0
	default:
		return false
	}
}

func validPreformattedKind(value string) bool {
	switch value {
	case string(ast.PreformattedASCIIDiagram), string(ast.PreformattedFixedTable),
		string(ast.PreformattedProtocolTrace), string(ast.PreformattedFormulaText),
		string(ast.PreformattedPlain):
		return true
	default:
		return false
	}
}

func validCalloutKind(value string) bool {
	switch value {
	case string(ast.CalloutInfo), string(ast.CalloutWarning), string(ast.CalloutDanger):
		return true
	default:
		return false
	}
}

func validCalloutColor(value string) bool {
	switch value {
	case "", string(ast.CalloutColorDefault), string(ast.CalloutColorGray),
		string(ast.CalloutColorBrown), string(ast.CalloutColorOrange),
		string(ast.CalloutColorYellow), string(ast.CalloutColorGreen),
		string(ast.CalloutColorBlue), string(ast.CalloutColorPurple),
		string(ast.CalloutColorPink), string(ast.CalloutColorRed):
		return true
	default:
		return false
	}
}

// normalizeImportPlanCollections keeps the Go representation aligned with the
// JSON Schema/OpenAPI contract. A nil slice is semantically empty in Go, but
// encoding/json emits it as null; generated clients expect required collection
// fields to always be arrays and deserialize them with Array.map.
//
// Keep this normalization on both persistence and read paths so plans written
// by an older worker remain readable without mutating the immutable plan row.
func normalizeImportPlanCollections(plan *ImportPlan) {
	if plan == nil {
		return
	}
	if plan.Profile.Subjects == nil {
		plan.Profile.Subjects = []SourceSubject{}
	}
	if plan.Routes == nil {
		plan.Routes = []PageRoute{}
	}
	for routeIndex := range plan.Routes {
		route := &plan.Routes[routeIndex]
		if route.RelatedTo == nil {
			route.RelatedTo = []string{}
		}
		if route.Evidence == nil {
			route.Evidence = []CandidateEvidence{}
		}
		if route.Blocks == nil {
			route.Blocks = []PlannedBlock{}
		}
		if route.Collections == nil || (route.Action != RouteCreate && route.Action != RouteUpdate) {
			route.Collections = []PlannedCollectionMembership{}
		}
		for blockIndex := range route.Blocks {
			normalizePlannedBlockCollections(&route.Blocks[blockIndex])
		}
	}
}

func normalizePlannedBlockCollections(block *PlannedBlock) {
	if block == nil {
		return
	}
	if block.Evidence == nil {
		block.Evidence = []CandidateEvidence{}
	}
	for index := range block.Children {
		normalizePlannedBlockCollections(&block.Children[index])
	}
}

func (p *PagePlanner) recallCollections(ctx context.Context, wikiID uuid.UUID) ([]CollectionCandidate, error) {
	candidates := []CollectionCandidate{}
	if p.collections == nil {
		return candidates, nil
	}
	cursor := ""
	for {
		items, err := p.collections.List(ctx, wikiID, cursor, collection.MaxPageSize)
		if err != nil {
			return nil, err
		}
		for _, item := range items.Items {
			if item.WikiID != wikiID || item.CollectionType != collection.TypeManual {
				continue
			}
			candidate := CollectionCandidate{CollectionID: item.ID, Title: item.Title}
			if item.DescriptionPageID != nil {
				target, err := p.pages.GetPage(ctx, *item.DescriptionPageID)
				if err != nil {
					return nil, err
				}
				if target.WikiID == wikiID && target.DeletedAt == nil && target.CurrentRevisionID != nil {
					_, snapshot, err := p.pages.CurrentContent(ctx, target.ID)
					if err != nil {
						return nil, err
					}
					document, err := ast.Parse(snapshot.AST)
					if err != nil {
						return nil, err
					}
					parts := []string{}
					for _, block := range ast.Blocks(document) {
						parts = append(parts, plannedBlockTextFromAST(block))
					}
					candidate.Description = boundedRunes(strings.Join(parts, "\n"), 1500)
				}
			}
			candidates = append(candidates, candidate)
			if len(candidates) == collection.MaxPageSize {
				return candidates, nil
			}
		}
		if items.NextCursor == nil {
			return candidates, nil
		}
		cursor = *items.NextCursor
	}
}

func (p *PagePlanner) recallPages(ctx context.Context, params PlanParams) ([]PageCandidate, error) {
	terms := []string{params.PreferredTitle, params.SourceLabel}
	for _, candidate := range rankedEntityCandidates(params.Candidates, 20) {
		terms = append(terms, candidate.Label)
		terms = append(terms, candidate.Aliases...)
	}
	seenTerm := map[string]bool{}
	type rankedHit struct {
		hit   page.PageSearchHit
		score int
		order int
	}
	hits := map[uuid.UUID]rankedHit{}
	termOrder := 0
	remember := func(hit page.PageSearchHit, score int) {
		if existing, ok := hits[hit.ID]; ok {
			if score > existing.score {
				existing.hit = hit
				existing.score = score
				hits[hit.ID] = existing
			}
			return
		}
		hits[hit.ID] = rankedHit{hit: hit, score: score, order: termOrder}
		termOrder++
	}
	if params.TargetPageID != nil && *params.TargetPageID != uuid.Nil {
		target, err := p.pages.GetPage(ctx, *params.TargetPageID)
		if err != nil || target.WikiID != params.WikiID || target.DeletedAt != nil {
			return nil, ErrPlanTargetConflict
		}
		remember(page.PageSearchHit{ID: target.ID, DisplayTitle: target.DisplayTitle,
			NamespaceKey: "main", MatchedOn: "explicit"}, 1000)
		if params.RouteMode == RouteModeForceUpdate {
			candidate, err := p.loadPageCandidate(ctx, hits[target.ID].hit)
			if err != nil {
				return nil, err
			}
			return []PageCandidate{candidate}, nil
		}
	}
	for _, rawTerm := range terms {
		term := strings.TrimSpace(rawTerm)
		key := strings.ToLower(term)
		if term == "" || seenTerm[key] || len(seenTerm) >= 32 {
			continue
		}
		seenTerm[key] = true
		found, err := p.pages.SearchPages(ctx, params.WikiID, "main", term, 5)
		if err != nil {
			return nil, err
		}
		for _, hit := range found {
			remember(hit, recallHitScore(hit, term))
		}
	}
	ordered := make([]rankedHit, 0, len(hits))
	for _, hit := range hits {
		ordered = append(ordered, hit)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].score != ordered[j].score {
			return ordered[i].score > ordered[j].score
		}
		if ordered[i].order != ordered[j].order {
			return ordered[i].order < ordered[j].order
		}
		if ordered[i].hit.DisplayTitle == ordered[j].hit.DisplayTitle {
			return ordered[i].hit.ID.String() < ordered[j].hit.ID.String()
		}
		return strings.ToLower(ordered[i].hit.DisplayTitle) < strings.ToLower(ordered[j].hit.DisplayTitle)
	})
	if len(ordered) > 12 {
		ordered = ordered[:12]
	}
	result := make([]PageCandidate, 0, len(ordered))
	for _, hit := range ordered {
		candidate, err := p.loadPageCandidate(ctx, hit.hit)
		if err != nil {
			return nil, err
		}
		result = append(result, candidate)
	}
	return result, nil
}

func recallHitScore(hit page.PageSearchHit, term string) int {
	if normalizedPlanText(hit.DisplayTitle) == normalizedPlanText(term) {
		if hit.MatchedOn == page.MatchedOnAlias {
			return 850
		}
		return 900
	}
	switch hit.MatchedOn {
	case page.MatchedOnTitle:
		return 500
	case page.MatchedOnAlias:
		return 850
	default:
		return 100
	}
}

func (p *PagePlanner) loadPageCandidate(ctx context.Context, hit page.PageSearchHit) (PageCandidate, error) {
	candidate := PageCandidate{PageID: hit.ID, Title: hit.DisplayTitle, MatchedOn: hit.MatchedOn,
		Blocks: []PageCandidateBlock{}}
	revision, snapshot, err := p.pages.CurrentContent(ctx, hit.ID)
	if err != nil {
		return PageCandidate{}, err
	}
	if revision == nil || snapshot == nil {
		return candidate, nil
	}
	candidate.CurrentRevisionID = &revision.ID
	doc, err := ast.Parse(snapshot.AST)
	if err != nil {
		return PageCandidate{}, err
	}
	characters := 0
	for _, block := range ast.Blocks(doc) {
		text := plannedBlockTextFromAST(block)
		if text == "" {
			continue
		}
		if characters+len([]rune(text)) > 6000 || len(candidate.Blocks) >= 40 {
			break
		}
		hash, err := governanceBlockHash(block)
		if err != nil {
			return PageCandidate{}, err
		}
		candidate.Blocks = append(candidate.Blocks, PageCandidateBlock{
			ID: block.ID, Type: string(block.Type), Text: text, Hash: hash,
		})
		characters += len([]rune(text))
	}
	return candidate, nil
}

// governanceBlockHash is kept local to avoid making importer depend on the
// governance package merely for a pure AST hash helper.
func governanceBlockHash(block *ast.Block) (string, error) {
	raw, err := json.Marshal(block)
	if err != nil {
		return "", err
	}
	canonical, err := ast.CanonicalizeJSON(raw)
	if err != nil {
		return "", err
	}
	return HashBytes(canonical), nil
}

func plannedBlockTextFromAST(block *ast.Block) string {
	if block == nil {
		return ""
	}
	if block.Type == ast.BlockParagraph || block.Type == ast.BlockHeading ||
		block.Type == ast.BlockTodo || block.Type == ast.BlockToggle {
		nodes, err := block.InlineContent()
		if err != nil {
			return ""
		}
		parts := make([]string, 0, len(nodes))
		for _, node := range nodes {
			if node == nil {
				continue
			}
			if node.Text != "" {
				parts = append(parts, node.Text)
			} else if node.DisplayText != "" {
				parts = append(parts, node.DisplayText)
			}
		}
		return strings.TrimSpace(strings.Join(parts, ""))
	}
	if block.Type == ast.BlockCode || block.Type == ast.BlockPreformatted {
		text, err := block.TextContent()
		if err == nil {
			return strings.TrimSpace(text)
		}
		return ""
	}
	if block.Type == ast.BlockEquation {
		return strings.TrimSpace(block.Expression)
	}
	parts := make([]string, 0, len(block.Children))
	for _, child := range block.Children {
		if text := plannedBlockTextFromAST(child); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func (p *PagePlanner) resolveCreateCollisions(ctx context.Context, params PlanParams, plan *ImportPlan) ([]PageCandidate, error) {
	collisions := []PageCandidate{}
	for index := range plan.Routes {
		route := &plan.Routes[index]
		if route.Action != RouteCreate {
			continue
		}
		resolved, err := p.pages.ResolveTitle(ctx, params.WikiID, "main", route.Title)
		if errors.Is(err, page.ErrPageNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if params.RouteMode == RouteModeForceCreate {
			return nil, fmt.Errorf("%w: title=%q", ErrPlanTargetConflict, route.Title)
		}
		candidate, err := p.loadPageCandidate(ctx, page.PageSearchHit{
			ID: resolved.Page.ID, DisplayTitle: resolved.Page.DisplayTitle,
			NamespaceKey: "main", MatchedOn: page.MatchedOnTitle,
		})
		if err != nil {
			return nil, err
		}
		// Exact title/alias resolution is stronger than a model create decision.
		// Reuse the authoritative Page and retain only append intents; the model
		// never saw this page's Block catalog, so replacing would be unsafe.
		previousTitle := route.Title
		route.Action = RouteUpdate
		route.PageID = &resolved.Page.ID
		route.Title = resolved.Page.DisplayTitle
		route.PlannedRevisionID = candidate.CurrentRevisionID
		rewriteRelatedTitle(plan.Routes, previousTitle, route.Title)
		for blockIndex := range route.Blocks {
			route.Blocks[blockIndex].Mode = BlockAppend
			route.Blocks[blockIndex].TargetBlockID = nil
			route.Blocks[blockIndex].TargetBlockHash = nil
		}
		collisions = append(collisions, candidate)
	}
	return collisions, nil
}

func (p *PagePlanner) removeNoOpUpdates(plan *ImportPlan, candidates []PageCandidate) {
	byID := make(map[uuid.UUID]PageCandidate, len(candidates))
	for _, candidate := range candidates {
		byID[candidate.PageID] = candidate
	}
	for routeIndex := range plan.Routes {
		route := &plan.Routes[routeIndex]
		if route.Action != RouteUpdate || route.PageID == nil {
			continue
		}
		candidate, ok := byID[*route.PageID]
		if !ok {
			continue
		}
		existingText := map[string]bool{}
		blockText := map[string]string{}
		for _, block := range candidate.Blocks {
			normalized := normalizedPlanText(block.Text)
			existingText[normalized] = true
			blockText[block.ID] = normalized
		}
		filtered := make([]PlannedBlock, 0, len(route.Blocks))
		for _, block := range route.Blocks {
			text := normalizedPlanText(plannedBlockText(block))
			if block.Mode == BlockReplace && block.TargetBlockID != nil && blockText[*block.TargetBlockID] == text {
				continue
			}
			if block.Mode == BlockAppend && existingText[text] {
				continue
			}
			filtered = append(filtered, block)
		}
		route.Blocks = filtered
		if len(filtered) == 0 {
			route.Action = RouteLink
		}
	}
}

func mergePageCandidates(existing, incoming []PageCandidate) []PageCandidate {
	result := append([]PageCandidate(nil), existing...)
	seen := make(map[uuid.UUID]bool, len(result)+len(incoming))
	for _, candidate := range result {
		seen[candidate.PageID] = true
	}
	for _, candidate := range incoming {
		if candidate.PageID == uuid.Nil || seen[candidate.PageID] {
			continue
		}
		seen[candidate.PageID] = true
		result = append(result, candidate)
	}
	return result
}

func mergeImportPlanParts(sourceVersionID uuid.UUID, parts []*ImportPlan) *ImportPlan {
	merged := &ImportPlan{SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Routes: []PageRoute{}, Profile: SourceProfile{Subjects: []SourceSubject{}}}
	qualityWeight := 0
	for _, part := range parts {
		if part == nil {
			continue
		}
		if merged.Profile.Title == "" || len([]rune(part.Profile.Summary)) > len([]rune(merged.Profile.Summary)) {
			merged.Profile.Title = part.Profile.Title
			merged.Profile.Summary = part.Profile.Summary
			merged.Profile.Language = part.Profile.Language
		}
		merged.Profile.Useful = merged.Profile.Useful || part.Profile.Useful
		merged.Profile.Subjects = mergeSourceSubjects(merged.Profile.Subjects, part.Profile.Subjects)
		merged.Routes = append(merged.Routes, part.Routes...)
		merged.PromptInjectionDetected = merged.PromptInjectionDetected || part.PromptInjectionDetected
		count := max(1, len(part.Routes))
		qualityWeight += count
		merged.QualityScore += part.QualityScore * float64(count)
	}
	if qualityWeight > 0 {
		merged.QualityScore /= float64(qualityWeight)
	}
	merged.Routes = mergePageRoutes(merged.Routes)
	return merged
}

func mergeSourceSubjects(existing, incoming []SourceSubject) []SourceSubject {
	result := append([]SourceSubject(nil), existing...)
	seen := map[string]bool{}
	for _, subject := range result {
		seen[strings.ToLower(strings.TrimSpace(subject.Title))] = true
	}
	for _, subject := range incoming {
		key := strings.ToLower(strings.TrimSpace(subject.Title))
		if key == "" || seen[key] || len(result) >= 20 {
			continue
		}
		seen[key] = true
		result = append(result, subject)
	}
	return result
}

func mergePageRoutes(routes []PageRoute) []PageRoute {
	result := make([]PageRoute, 0, len(routes))
	indexByKey := map[string]int{}
	for _, route := range routes {
		key := route.Action + "\x00" + strings.ToLower(strings.TrimSpace(route.Title))
		if route.PageID != nil {
			key = route.Action + "\x00" + route.PageID.String()
		}
		if index, ok := indexByKey[key]; ok {
			existing := &result[index]
			existing.Confidence = max(existing.Confidence, route.Confidence)
			existing.Blocks = mergePlannedBlocks(existing.Blocks, route.Blocks)
			existing.RelatedTo = mergeRelatedTitles(existing.RelatedTo, route.RelatedTo)
			existing.Evidence = mergeCandidateEvidence(existing.Evidence, route.Evidence)
			existing.Collections = mergePlannedCollections(existing.Collections, route.Collections)
			continue
		}
		indexByKey[key] = len(result)
		route.Blocks = mergePlannedBlocks(nil, route.Blocks)
		route.Collections = mergePlannedCollections(nil, route.Collections)
		result = append(result, route)
	}
	sort.SliceStable(result, func(i, j int) bool {
		rank := map[string]int{RouteCreate: 0, RouteUpdate: 1, RouteLink: 2, RouteIgnore: 3}
		if rank[result[i].Action] != rank[result[j].Action] {
			return rank[result[i].Action] < rank[result[j].Action]
		}
		return strings.ToLower(result[i].Title) < strings.ToLower(result[j].Title)
	})
	if len(result) > 20 {
		result = result[:20]
	}
	return result
}

func mergePlannedCollections(left, right []PlannedCollectionMembership) []PlannedCollectionMembership {
	result := make([]PlannedCollectionMembership, 0, len(left)+len(right))
	indexByID := map[uuid.UUID]int{}
	for _, item := range append(append([]PlannedCollectionMembership{}, left...), right...) {
		if index, ok := indexByID[item.CollectionID]; ok {
			existing := &result[index]
			if item.Confidence > existing.Confidence {
				existing.Reason = item.Reason
				existing.Confidence = item.Confidence
			}
			existing.Evidence = mergeCandidateEvidence(existing.Evidence, item.Evidence)
			if len(existing.Evidence) > 8 {
				existing.Evidence = existing.Evidence[:8]
			}
			continue
		}
		indexByID[item.CollectionID] = len(result)
		result = append(result, item)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].Confidence > result[j].Confidence
	})
	if len(result) > 8 {
		result = result[:8]
	}
	return result
}

func normalizePlanLinks(routes []PageRoute) []PageRoute {
	actionableTitles := map[string]string{}
	for _, route := range routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		actionableTitles[normalizedPlanText(route.Title)] = route.Title
	}
	result := make([]PageRoute, 0, len(routes))
	for _, route := range routes {
		if route.Action != RouteLink {
			result = append(result, route)
			continue
		}
		resolved := make([]string, 0, len(route.RelatedTo))
		seen := map[string]bool{}
		for _, rawTitle := range route.RelatedTo {
			key := normalizedPlanText(rawTitle)
			title, ok := actionableTitles[key]
			if !ok || seen[key] {
				continue
			}
			seen[key] = true
			resolved = append(resolved, title)
		}
		if len(resolved) == 0 || len(route.Evidence) == 0 {
			continue
		}
		route.RelatedTo = resolved
		result = append(result, route)
	}
	return result
}

func ensureRequestedPlanLinks(
	routes []PageRoute,
	candidates []PageCandidate,
	instructions string,
) []PageRoute {
	instructionText := " " + normalizedIdentityText(instructions) + " "
	if !strings.Contains(instructionText, " link ") || actionablePageRouteCount(routes) != 1 {
		return routes
	}
	actionableTitle := ""
	existing := map[uuid.UUID]bool{}
	for _, route := range routes {
		if route.Action == RouteCreate || route.Action == RouteUpdate {
			actionableTitle = route.Title
		}
		if route.PageID != nil {
			existing[*route.PageID] = true
		}
	}
	actionableKey := normalizedIdentityText(actionableTitle)
	for _, candidate := range candidates {
		titleKey := normalizedIdentityText(candidate.Title)
		if candidate.PageID == uuid.Nil || existing[candidate.PageID] ||
			titleKey == "" || titleKey == actionableKey ||
			!explicitlyRequestedLinkTitle(instructionText, titleKey, actionableTitle, candidates) {
			continue
		}
		linkEvidence := requestedLinkEvidence(routes, titleKey)
		if len(linkEvidence) == 0 {
			continue
		}
		pageID := candidate.PageID
		routes = append(routes, PageRoute{
			Action: RouteLink, Title: candidate.Title, PageID: &pageID,
			Reason:     "The requested related page is explicitly referenced by the source.",
			Confidence: 0.9, RelatedTo: []string{actionableTitle},
			Evidence: linkEvidence, Blocks: []PlannedBlock{},
		})
		existing[pageID] = true
	}
	return routes
}

func ensureMentionedPlanLinks(routes []PageRoute, candidates []PageCandidate) []PageRoute {
	if actionablePageRouteCount(routes) == 0 || len(candidates) == 0 || len(routes) >= 20 {
		return routes
	}
	result := append([]PageRoute(nil), routes...)
	linkIndexes := map[uuid.UUID]int{}
	for index := range result {
		if result[index].Action == RouteLink && result[index].PageID != nil {
			linkIndexes[*result[index].PageID] = index
		}
	}
	for _, route := range routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		sourceKey := normalizedIdentityText(route.Title)
		for _, candidate := range candidates {
			if candidate.PageID == uuid.Nil ||
				(route.PageID != nil && candidate.PageID == *route.PageID) {
				continue
			}
			titleKey := normalizedIdentityText(candidate.Title)
			if titleKey == "" || titleKey == sourceKey || weakIdentityKey(titleKey) {
				continue
			}
			if linkMentionShadowedByLongerCandidate(route, titleKey, candidates) {
				continue
			}
			evidence := routeLinkEvidence(route, titleKey)
			if len(evidence) == 0 {
				continue
			}
			if index, ok := linkIndexes[candidate.PageID]; ok {
				result[index].RelatedTo = mergeRelatedTitles(result[index].RelatedTo, []string{route.Title})
				result[index].Evidence = mergeCandidateEvidence(result[index].Evidence, evidence)
				continue
			}
			if len(result) >= 20 {
				return result
			}
			pageID := candidate.PageID
			linkIndexes[pageID] = len(result)
			result = append(result, PageRoute{
				Action: RouteLink, Title: candidate.Title, PageID: &pageID,
				Reason:     "The source explicitly mentions this existing page subject in related article content.",
				Confidence: 0.75, RelatedTo: []string{route.Title}, Evidence: evidence,
				Blocks: []PlannedBlock{},
			})
		}
	}
	return result
}

func routeLinkEvidence(route PageRoute, titleKey string) []CandidateEvidence {
	result := make([]CandidateEvidence, 0, 2)
	for _, block := range route.Blocks {
		for _, item := range block.Evidence {
			if !planTextContainsIdentity(item.Quotation, titleKey) {
				continue
			}
			result = mergeCandidateEvidence(result, []CandidateEvidence{item})
			if len(result) == 2 {
				return result
			}
		}
	}
	return result
}

func linkMentionShadowedByLongerCandidate(route PageRoute, titleKey string, candidates []PageCandidate) bool {
	titleWords := strings.Fields(titleKey)
	if len(titleWords) == 0 {
		return false
	}
	for _, other := range candidates {
		otherKey := normalizedIdentityText(other.Title)
		otherWords := strings.Fields(otherKey)
		if len(otherWords) <= len(titleWords) || !planWordsContainSequence(otherWords, titleWords) {
			continue
		}
		if len(routeLinkEvidence(route, otherKey)) > 0 {
			return true
		}
	}
	return false
}

func planWordsContainSequence(value, wanted []string) bool {
	for index := 0; index+len(wanted) <= len(value); index++ {
		if planWordsMatchAt(value, wanted, index) {
			return true
		}
	}
	return false
}

func explicitlyRequestedLinkTitle(
	instructionText string,
	titleKey string,
	actionableTitle string,
	candidates []PageCandidate,
) bool {
	instructionWords := strings.Fields(instructionText)
	titleWords := strings.Fields(titleKey)
	if len(titleWords) == 0 {
		return false
	}
	longerTitles := make([][]string, 0, len(candidates)+1)
	actionableWords := strings.Fields(normalizedIdentityText(actionableTitle))
	if len(actionableWords) > len(titleWords) {
		longerTitles = append(longerTitles, actionableWords)
	}
	for _, candidate := range candidates {
		words := strings.Fields(normalizedIdentityText(candidate.Title))
		if len(words) > len(titleWords) {
			longerTitles = append(longerTitles, words)
		}
	}
	for index := 0; index+len(titleWords) <= len(instructionWords); index++ {
		if !planWordsMatchAt(instructionWords, titleWords, index) {
			continue
		}
		contained := false
		for _, longer := range longerTitles {
			if planWordsMatchAt(instructionWords, longer, index) {
				contained = true
				break
			}
		}
		if !contained {
			return true
		}
	}
	return false
}

func planWordsMatchAt(value, wanted []string, start int) bool {
	if start < 0 || start+len(wanted) > len(value) {
		return false
	}
	for index := range wanted {
		if value[start+index] != wanted[index] {
			return false
		}
	}
	return true
}

func requestedLinkEvidence(routes []PageRoute, titleKey string) []CandidateEvidence {
	result := make([]CandidateEvidence, 0, 2)
	for _, route := range routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		for _, block := range route.Blocks {
			for _, item := range block.Evidence {
				quotation := " " + normalizedIdentityText(item.Quotation) + " "
				if !strings.Contains(quotation, " "+titleKey+" ") {
					continue
				}
				result = mergeCandidateEvidence(result, []CandidateEvidence{item})
				if len(result) == 2 {
					return result
				}
			}
		}
	}
	return result
}

func normalizedRelatedTitles(values []string) []string {
	result := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, raw := range values {
		title := strings.TrimSpace(raw)
		key := normalizedPlanText(title)
		if key == "" || seen[key] || len(result) >= 20 {
			continue
		}
		seen[key] = true
		result = append(result, title)
	}
	return result
}

func mergeRelatedTitles(existing, incoming []string) []string {
	return normalizedRelatedTitles(append(append([]string{}, existing...), incoming...))
}

func rewriteRelatedTitle(routes []PageRoute, previous, replacement string) {
	previousKey := normalizedPlanText(previous)
	if previousKey == "" {
		return
	}
	for index := range routes {
		for relatedIndex := range routes[index].RelatedTo {
			if normalizedPlanText(routes[index].RelatedTo[relatedIndex]) == previousKey {
				routes[index].RelatedTo[relatedIndex] = replacement
			}
		}
	}
}

func mergePlannedBlocks(existing, incoming []PlannedBlock) []PlannedBlock {
	result := append([]PlannedBlock(nil), existing...)
	seen := map[string]bool{}
	replaceTargets := map[string]bool{}
	for _, block := range result {
		seen[plannedBlockKey(block)] = true
		if block.Mode == BlockReplace && block.TargetBlockID != nil {
			replaceTargets[*block.TargetBlockID] = true
		}
	}
	for _, block := range incoming {
		key := plannedBlockKey(block)
		if seen[key] || len(result) >= 100 ||
			(block.Mode == BlockReplace && block.TargetBlockID != nil && replaceTargets[*block.TargetBlockID]) {
			continue
		}
		seen[key] = true
		if block.Mode == BlockReplace && block.TargetBlockID != nil {
			replaceTargets[*block.TargetBlockID] = true
		}
		result = append(result, block)
	}
	return result
}

func plannedBlockKey(block PlannedBlock) string {
	target := ""
	if block.TargetBlockID != nil {
		target = *block.TargetBlockID
	}
	return strings.Join([]string{block.Mode, target, block.Type, normalizedPlanText(plannedBlockText(block))}, "\x00")
}

func plannedBlockText(block PlannedBlock) string {
	var text string
	switch block.Type {
	case string(ast.BlockBulletList), string(ast.BlockOrderedList):
		text = strings.Join(block.Items, "\n")
	case string(ast.BlockTable):
		rows := make([]string, 0, len(block.Rows))
		for _, row := range block.Rows {
			rows = append(rows, strings.Join(row, "\t"))
		}
		text = strings.Join(rows, "\n")
	case string(ast.BlockEquation):
		text = block.Expression
	default:
		text = block.Text
	}
	for _, child := range block.Children {
		if childText := plannedBlockText(child); childText != "" {
			text += "\n" + childText
		}
	}
	return strings.TrimSpace(text)
}

func normalizedPlanText(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func actionablePageRouteCount(routes []PageRoute) int {
	count := 0
	for _, route := range routes {
		if route.Action == RouteCreate || route.Action == RouteUpdate {
			count++
		}
	}
	return count
}

func linkedPageRouteCount(routes []PageRoute) int {
	count := 0
	for _, route := range routes {
		if route.Action == RouteLink {
			count++
		}
	}
	return count
}

func chunkTexts(chunks []evidence.SourceChunk) []string {
	result := make([]string, len(chunks))
	for index := range chunks {
		result[index] = chunks[index].TextContent
	}
	return result
}

func mustCompileImportPlanSchema() *jsonschema.Schema {
	return mustCompileJSONSchema(ImportPlanSchemaURL, importPlanSchemaJSON)
}

func mustCompileJSONSchema(schemaURL string, raw []byte) *jsonschema.Schema {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		panic(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	if err := compiler.AddResource(schemaURL, doc); err != nil {
		panic(err)
	}
	schema, err := compiler.Compile(schemaURL)
	if err != nil {
		panic(err)
	}
	return schema
}
