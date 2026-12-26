package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/anby/wiki/backend/internal/ai"
	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/contracts"
)

const (
	ImportPlanFidelitySchemaURL = "https://anby.wiki/schemas/import-plan-fidelity/v1/audit.schema.json"
	ImportPlanFidelityPromptKey = "source-import-plan-fidelity-v7"

	planFidelityValidationAttempts = 3
	minimumPlanBlockGrounding      = 0.90
)

var compiledImportPlanFidelitySchema = mustCompileJSONSchema(
	ImportPlanFidelitySchemaURL,
	contracts.ImportPlanFidelitySchemaJSON,
)

func ImportPlanFidelitySchemaJSON() json.RawMessage {
	return append(json.RawMessage(nil), contracts.ImportPlanFidelitySchemaJSON...)
}

type PlanFidelityMissingBlock struct {
	RouteIndex      int                 `json:"route_index"`
	AfterHeading    string              `json:"after_heading"`
	Type            string              `json:"type,omitempty"`
	Text            string              `json:"text,omitempty"`
	Kind            string              `json:"kind,omitempty"`
	Caption         string              `json:"caption,omitempty"`
	HasColumnHeader bool                `json:"has_column_header,omitempty"`
	Items           []string            `json:"items,omitempty"`
	Rows            [][]string          `json:"rows,omitempty"`
	Evidence        []CandidateEvidence `json:"evidence"`
}

type generatedPlanFidelityMissingBlock struct {
	RouteIndex      int                     `json:"route_index"`
	AfterHeading    string                  `json:"after_heading"`
	Type            string                  `json:"type,omitempty"`
	Text            string                  `json:"text,omitempty"`
	Kind            string                  `json:"kind,omitempty"`
	Caption         string                  `json:"caption,omitempty"`
	HasColumnHeader bool                    `json:"has_column_header,omitempty"`
	Items           []string                `json:"items,omitempty"`
	Rows            [][]string              `json:"rows,omitempty"`
	Evidence        []generatedPlanEvidence `json:"evidence"`
}

type generatedPlanFidelityAudit struct {
	Complete       bool                                `json:"complete"`
	CoverageBefore float64                             `json:"coverage_before"`
	CoverageAfter  float64                             `json:"coverage_after"`
	MissingBlocks  []generatedPlanFidelityMissingBlock `json:"missing_blocks"`
}

type PlanFidelityAudit struct {
	Complete       bool                       `json:"complete"`
	CoverageBefore float64                    `json:"coverage_before"`
	CoverageAfter  float64                    `json:"coverage_after"`
	MissingBlocks  []PlanFidelityMissingBlock `json:"missing_blocks"`
}

type planFidelityRouteView struct {
	RouteIndex int      `json:"route_index"`
	Action     string   `json:"action"`
	Title      string   `json:"title"`
	Blocks     []string `json:"blocks"`
}

type planFidelityOutcome struct {
	audit  *PlanFidelityAudit
	weight int
	err    error
}

// ensurePlanFidelity performs a source-vs-plan audit after deterministic plan
// merging. Each source window is checked against the complete draft, so facts
// lost at a window boundary return as small evidence-backed repairs rather than
// requiring another full-plan generation.
func (p *PagePlanner) ensurePlanFidelity(ctx context.Context, params PlanParams, plan *ImportPlan) (float64, error) {
	if plan == nil {
		return 0, ErrQualityGate
	}
	if !plan.Profile.Useful || actionablePageRouteCount(plan.Routes) == 0 {
		return 1, nil
	}
	if len(params.Chunks) == 0 {
		return 0, ErrEvidenceRequired
	}

	draftJSON, err := json.Marshal(planFidelityDraftView(plan))
	if err != nil {
		return 0, err
	}
	availableForChunks := params.MaxInputTokens - estimatePlanFidelityTokens(draftJSON) - extractionInputMinReserve
	if availableForChunks < extractionInputMinReserve {
		return 0, fmt.Errorf("%w: fidelity audit input budget", ErrModelInputTooLarge)
	}
	batches := batchModelSourceChunksWithinBudget(
		initialModelSourceChunks(params.Chunks), min(availableForChunks, extractionBatchTarget),
	)
	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	outcomes := make([]planFidelityOutcome, len(batches))
	limit := make(chan struct{}, planBatchConcurrency)
	var wait sync.WaitGroup
	var firstPermanentError error
	var errorMu sync.Mutex
	for index := range batches {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			select {
			case limit <- struct{}{}:
				defer func() { <-limit }()
			case <-batchCtx.Done():
				outcomes[index].err = batchCtx.Err()
				return
			}
			outcomes[index].audit, outcomes[index].err = p.auditPlanFidelityBatch(
				batchCtx, params, draftJSON, plan, batches[index],
			)
			outcomes[index].weight = modelSourceChunkRuneCount(batches[index])
			if outcomes[index].err != nil && !errors.Is(outcomes[index].err, context.Canceled) &&
				!errors.Is(outcomes[index].err, context.DeadlineExceeded) {
				errorMu.Lock()
				if firstPermanentError == nil {
					firstPermanentError = outcomes[index].err
					cancel()
				}
				errorMu.Unlock()
			}
		}(index)
	}
	wait.Wait()
	if firstPermanentError != nil {
		return 0, firstPermanentError
	}
	if err := planFidelityOutcomeError(ctx, outcomes); err != nil {
		return 0, err
	}

	audits := make([]*PlanFidelityAudit, 0, len(outcomes))
	weightedCoverage, totalWeight := 0.0, 0
	for index := range outcomes {
		outcome := outcomes[index]
		if outcome.audit == nil {
			return 0, fmt.Errorf("%w: empty fidelity audit", ai.ErrInvalidOutput)
		}
		weight := max(1, outcome.weight)
		totalWeight += weight
		weightedCoverage += outcome.audit.CoverageAfter * float64(weight)
		audits = append(audits, outcome.audit)
	}
	if totalWeight == 0 {
		return 0, ErrQualityGate
	}
	coverage := weightedCoverage / float64(totalWeight)
	if coverage < DefaultQualityThreshold {
		return coverage, ErrQualityGate
	}
	applyPlanFidelityAudits(plan, audits)
	refineImportPlan(plan)
	return coverage, nil
}

// planFidelityOutcomeError prefers a concrete batch failure over a parent
// cancellation so the job records the actionable cause.
func planFidelityOutcomeError(ctx context.Context, outcomes []planFidelityOutcome) error {
	var cancelled error
	for index := range outcomes {
		err := outcomes[index].err
		if err == nil {
			continue
		}
		if errors.Is(err, context.Canceled) {
			if cancelled == nil {
				cancelled = err
			}
			continue
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return cancelled
}

func (p *PagePlanner) auditPlanFidelityBatch(ctx context.Context, params PlanParams, draftJSON []byte,
	plan *ImportPlan, chunks []modelSourceChunk) (*PlanFidelityAudit, error) {
	audit, err := p.auditPlanFidelityWindow(ctx, params, draftJSON, plan, chunks)
	if err == nil {
		return audit, nil
	}
	leftChunks, rightChunks, ok := splitModelSourceChunks(chunks)
	if !ok || (!isAdaptiveBatchError(err) && !isPlanFidelityValidationError(err)) {
		return nil, err
	}
	left, leftErr := p.auditPlanFidelityBatch(ctx, params, draftJSON, plan, leftChunks)
	if leftErr != nil {
		return nil, leftErr
	}
	right, rightErr := p.auditPlanFidelityBatch(ctx, params, draftJSON, plan, rightChunks)
	if rightErr != nil {
		return nil, rightErr
	}
	leftWeight, rightWeight := max(1, modelSourceChunkRuneCount(leftChunks)), max(1, modelSourceChunkRuneCount(rightChunks))
	total := float64(leftWeight + rightWeight)
	return &PlanFidelityAudit{
		Complete:       left.Complete && right.Complete,
		CoverageBefore: (left.CoverageBefore*float64(leftWeight) + right.CoverageBefore*float64(rightWeight)) / total,
		CoverageAfter:  (left.CoverageAfter*float64(leftWeight) + right.CoverageAfter*float64(rightWeight)) / total,
		MissingBlocks:  append(append([]PlanFidelityMissingBlock{}, left.MissingBlocks...), right.MissingBlocks...),
	}, nil
}

func (p *PagePlanner) auditPlanFidelityWindow(ctx context.Context, params PlanParams, draftJSON []byte,
	plan *ImportPlan, chunks []modelSourceChunk) (*PlanFidelityAudit, error) {
	chunksJSON, err := json.Marshal(planModelChunkViews(chunks))
	if err != nil {
		return nil, err
	}
	validationFeedback := "No prior validation failure."
	var lastValidationErr error
	var lastOutput json.RawMessage
	for attempt := 0; attempt < planFidelityValidationAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := p.ai.Generate(ctx, ai.Request{
			Provider: params.Provider, Model: params.Model, PromptKey: ImportPlanFidelityPromptKey,
			Variables: map[string]any{
				"source_version_id":   params.SourceVersionID.String(),
				"source_label":        strings.TrimSpace(params.SourceLabel),
				"preferred_title":     strings.TrimSpace(params.PreferredTitle),
				"instructions":        strings.TrimSpace(params.Instructions),
				"route_mode":          params.RouteMode,
				"draft_plan_json":     string(draftJSON),
				"chunks_json":         string(chunksJSON),
				"validation_feedback": validationFeedback,
			},
			ImportJobID: params.ImportJobID, ImportRunID: params.ImportRunID,
		})
		if err != nil && isAdaptiveBatchError(err) {
			return nil, err
		}
		if err == nil {
			lastOutput = append(lastOutput[:0], result.JSON...)
			var audit *PlanFidelityAudit
			audit, _, err = parseAndGroundPlanFidelityAudit(result.JSON, params.SourceVersionID, modelSourceChunkViews(chunks), plan, false)
			if err == nil {
				remapPlanFidelityEvidence(audit, chunks)
				return audit, nil
			}
		}
		if !isPlanFidelityValidationError(err) {
			return nil, err
		}
		lastValidationErr = err
		validationFeedback = planFidelityValidationFeedback(err)
	}
	// Fidelity is a repair/quality pass over a plan whose existing blocks have
	// already passed strict evidence validation. After three failed correction
	// attempts, isolate only unverifiable repair blocks and revoke their claimed
	// coverage improvement. Never let an ungrounded repair into the plan, but do
	// not discard the independently grounded draft because one optional patch is
	// bad. The normal quality gate still rejects genuinely low coverage.
	if len(lastOutput) > 0 {
		audit, rejected, err := salvagePlanFidelityAudit(lastOutput, params.SourceVersionID, modelSourceChunkViews(chunks), plan)
		if err == nil && rejected > 0 {
			remapPlanFidelityEvidence(audit, chunks)
			return audit, nil
		}
	}
	return nil, lastValidationErr
}

func isPlanFidelityValidationError(err error) bool {
	var providerErr *ai.ProviderError
	if errors.As(err, &providerErr) {
		return false
	}
	return errors.Is(err, ai.ErrInvalidOutput) || errors.Is(err, ErrEvidenceRequired)
}

func planFidelityValidationFeedback(err error) string {
	if errors.Is(err, ErrEvidenceRequired) {
		return "The previous response cited unverifiable evidence. The requested article language applies only to missing_blocks.text, never to evidence.quotation. Keep each quotation in the source language and copy it verbatim, including punctuation, line breaks, and indentation, with its exact chunk_id. Do not calculate offsets."
	}
	return "The previous response failed server validation. Use only authoritative create/update route_index values, keep coverage_after greater than or equal to coverage_before, and satisfy the JSON schema exactly."
}

func ValidatePlanFidelityAudit(raw []byte, sourceVersionID uuid.UUID, chunks []evidence.SourceChunk,
	plan *ImportPlan) (*PlanFidelityAudit, error) {
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil || compiledImportPlanFidelitySchema.Validate(instance) != nil {
		return nil, fmt.Errorf("%w: import plan fidelity schema", ai.ErrInvalidOutput)
	}
	audit, _, err := parseAndGroundPlanFidelityAudit(raw, sourceVersionID, chunks, plan, false)
	return audit, err
}

// salvagePlanFidelityAudit is intentionally available only after strict
// validation and all correction attempts fail. It may remove invalid repair
// blocks, but it can never manufacture or broaden evidence.
func salvagePlanFidelityAudit(raw []byte, sourceVersionID uuid.UUID, chunks []evidence.SourceChunk,
	plan *ImportPlan) (*PlanFidelityAudit, int, error) {
	return parseAndGroundPlanFidelityAudit(raw, sourceVersionID, chunks, plan, true)
}

func parseAndGroundPlanFidelityAudit(raw []byte, sourceVersionID uuid.UUID, chunks []evidence.SourceChunk,
	plan *ImportPlan, discardInvalidRepairs bool) (*PlanFidelityAudit, int, error) {
	var generated generatedPlanFidelityAudit
	if err := json.Unmarshal(raw, &generated); err != nil {
		return nil, 0, fmt.Errorf("%w: import plan fidelity document", ai.ErrInvalidOutput)
	}
	audit := PlanFidelityAudit{
		Complete: generated.Complete, CoverageBefore: generated.CoverageBefore,
		CoverageAfter: generated.CoverageAfter, MissingBlocks: make([]PlanFidelityMissingBlock, 0, len(generated.MissingBlocks)),
	}
	for _, block := range generated.MissingBlocks {
		audit.MissingBlocks = append(audit.MissingBlocks, PlanFidelityMissingBlock{
			RouteIndex: block.RouteIndex, AfterHeading: block.AfterHeading,
			Type: block.Type, Text: block.Text, Kind: block.Kind,
			Caption: block.Caption, HasColumnHeader: block.HasColumnHeader,
			Items: normalizedGeneratedItems(block.Items), Rows: normalizedGeneratedRows(block.Rows),
			Evidence: generatedEvidenceCandidates(block.Evidence),
		})
	}
	if plan == nil {
		return nil, 0, fmt.Errorf("%w: import plan fidelity metadata", ai.ErrInvalidOutput)
	}
	metadataCorrections := 0
	if audit.CoverageAfter < audit.CoverageBefore {
		if !discardInvalidRepairs {
			return nil, 0, fmt.Errorf("%w: import plan fidelity metadata", ai.ErrInvalidOutput)
		}
		audit.CoverageAfter = audit.CoverageBefore
		metadataCorrections++
	}
	if audit.Complete != (len(audit.MissingBlocks) == 0) {
		if !discardInvalidRepairs {
			return nil, 0, fmt.Errorf("%w: import plan fidelity metadata", ai.ErrInvalidOutput)
		}
		audit.Complete = false
		if len(audit.MissingBlocks) == 0 {
			audit.CoverageAfter = audit.CoverageBefore
		}
		metadataCorrections++
	}
	catalog := newEvidenceCatalog(sourceVersionID, chunks)
	originalBlockCount := len(audit.MissingBlocks)
	retained := make([]PlanFidelityMissingBlock, 0, originalBlockCount)
	rejectedRepairs := 0
	for index := range audit.MissingBlocks {
		block := audit.MissingBlocks[index]
		block.Type = strings.TrimSpace(block.Type)
		if block.Type == "" {
			block.Type = string(ast.BlockParagraph)
		}
		block.Text = strings.TrimSpace(block.Text)
		block.Kind = strings.TrimSpace(block.Kind)
		block.Caption = strings.TrimSpace(block.Caption)
		block.AfterHeading = strings.TrimSpace(block.AfterHeading)
		if block.RouteIndex < 0 || block.RouteIndex >= len(plan.Routes) {
			if discardInvalidRepairs {
				rejectedRepairs++
				continue
			}
			return nil, 0, fmt.Errorf("%w: import plan fidelity route", ai.ErrInvalidOutput)
		}
		route := plan.Routes[block.RouteIndex]
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			if discardInvalidRepairs {
				rejectedRepairs++
				continue
			}
			return nil, 0, fmt.Errorf("%w: import plan fidelity action", ai.ErrInvalidOutput)
		}
		block.Evidence = catalog.normalize(block.Evidence)
		if len(block.Evidence) == 0 {
			if discardInvalidRepairs {
				rejectedRepairs++
				continue
			}
			return nil, 0, ErrEvidenceRequired
		}
		if _, ok := missingBlockToPlannedBlock(block); !ok {
			if discardInvalidRepairs {
				rejectedRepairs++
				continue
			}
			return nil, 0, fmt.Errorf("%w: import plan fidelity block content", ai.ErrInvalidOutput)
		}
		if block.AfterHeading != "" && !routeHasHeading(route, block.AfterHeading) {
			// A valid fact is more important than a guessed section label. Append
			// it to the route instead of allowing the model to invent structure.
			block.AfterHeading = ""
		}
		retained = append(retained, block)
	}
	audit.MissingBlocks = retained
	if rejectedRepairs > 0 && originalBlockCount > 0 {
		// Only verified repairs may earn coverage improvement. Rejected repairs
		// contribute zero; accepted repairs receive their proportional share.
		improvement := max(0.0, audit.CoverageAfter-audit.CoverageBefore)
		retainedFraction := float64(len(retained)) / float64(originalBlockCount)
		audit.CoverageAfter = audit.CoverageBefore + improvement*retainedFraction
		audit.Complete = false
	}
	return &audit, rejectedRepairs + metadataCorrections, nil
}

func remapPlanFidelityEvidence(audit *PlanFidelityAudit, chunks []modelSourceChunk) {
	if audit == nil {
		return
	}
	for index := range audit.MissingBlocks {
		audit.MissingBlocks[index].Evidence = remapCandidateEvidence(audit.MissingBlocks[index].Evidence, chunks)
	}
}

func planFidelityDraftView(plan *ImportPlan) []planFidelityRouteView {
	if plan == nil {
		return []planFidelityRouteView{}
	}
	result := make([]planFidelityRouteView, 0, len(plan.Routes))
	for routeIndex := range plan.Routes {
		route := plan.Routes[routeIndex]
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		blocks := make([]string, 0, len(route.Blocks))
		for _, block := range route.Blocks {
			switch block.Type {
			case string(ast.BlockHeading):
				blocks = append(blocks, strings.Repeat("#", max(1, block.Level))+" "+block.Text)
			case string(ast.BlockBulletList), string(ast.BlockOrderedList):
				for _, item := range block.Items {
					blocks = append(blocks, "- "+item)
				}
			case string(ast.BlockCode):
				blocks = append(blocks, "```"+block.Language+"\n"+block.Text+"\n```")
			case string(ast.BlockPreformatted):
				blocks = append(blocks, "<preformatted kind=\""+block.Kind+"\">\n"+block.Text+"\n</preformatted>")
			case string(ast.BlockEquation):
				blocks = append(blocks, "$$\n"+block.Expression+"\n$$")
			case string(ast.BlockTable):
				blocks = append(blocks, plannedBlockText(block))
			default:
				blocks = append(blocks, plannedBlockText(block))
			}
		}
		result = append(result, planFidelityRouteView{
			RouteIndex: routeIndex, Action: route.Action, Title: route.Title, Blocks: blocks,
		})
	}
	return result
}

func estimatePlanFidelityTokens(value []byte) int {
	ascii, nonASCII := 0, 0
	for _, r := range string(value) {
		if r <= utf8.RuneSelf {
			ascii++
		} else {
			nonASCII++
		}
	}
	return 1024 + (ascii+3)/4 + nonASCII*2
}

func sourceChunkRuneCount(chunks []evidence.SourceChunk) int {
	total := 0
	for _, chunk := range chunks {
		total += utf8.RuneCountInString(chunk.TextContent)
	}
	return total
}

func routeHasHeading(route PageRoute, wanted string) bool {
	wanted = canonicalHeadingTopic(wanted)
	if wanted == "" {
		return false
	}
	for _, block := range route.Blocks {
		if block.Type == string(ast.BlockHeading) && canonicalHeadingTopic(block.Text) == wanted {
			return true
		}
	}
	return false
}

func applyPlanFidelityAudits(plan *ImportPlan, audits []*PlanFidelityAudit) int {
	if plan == nil {
		return 0
	}
	applied := 0
	for _, audit := range audits {
		if audit == nil {
			continue
		}
		for _, missing := range audit.MissingBlocks {
			if missing.RouteIndex < 0 || missing.RouteIndex >= len(plan.Routes) {
				continue
			}
			block, ok := missingBlockToPlannedBlock(missing)
			if !ok {
				continue
			}
			route := &plan.Routes[missing.RouteIndex]
			if routeContainsEquivalentProse(*route, plannedBlockText(block)) {
				continue
			}
			route.Blocks = insertPlanBlockAfterSection(route.Blocks, block, missing.AfterHeading)
			applied++
		}
	}
	return applied
}

func missingBlockToPlannedBlock(missing PlanFidelityMissingBlock) (PlannedBlock, bool) {
	blockType := strings.TrimSpace(missing.Type)
	if blockType == "" {
		blockType = string(ast.BlockParagraph)
	}
	block := PlannedBlock{
		Type:            blockType,
		Mode:            BlockAppend,
		TargetBlockID:   nil,
		Text:            strings.TrimSpace(missing.Text),
		Kind:            strings.TrimSpace(missing.Kind),
		Caption:         strings.TrimSpace(missing.Caption),
		HasColumnHeader: missing.HasColumnHeader,
		Items:           append([]string(nil), missing.Items...),
		Rows:            cloneRows(missing.Rows),
		Children:        []PlannedBlock{},
		Evidence:        missing.Evidence,
	}
	if block.Type == string(ast.BlockCallout) && block.Kind == "" {
		block.Kind = string(ast.CalloutInfo)
	}
	if !validPlannedBlockContent(block) {
		return PlannedBlock{}, false
	}
	return block, true
}

func insertPlanBlockAfterSection(blocks []PlannedBlock, block PlannedBlock, afterHeading string) []PlannedBlock {
	if strings.TrimSpace(afterHeading) == "" {
		return append(blocks, block)
	}
	wanted := canonicalHeadingTopic(afterHeading)
	headingIndex, headingLevel := -1, 0
	for index := range blocks {
		if blocks[index].Type == string(ast.BlockHeading) && canonicalHeadingTopic(blocks[index].Text) == wanted {
			headingIndex, headingLevel = index, blocks[index].Level
			break
		}
	}
	if headingIndex < 0 {
		return append(blocks, block)
	}
	insertAt := len(blocks)
	for index := headingIndex + 1; index < len(blocks); index++ {
		if blocks[index].Type == string(ast.BlockHeading) && blocks[index].Level <= headingLevel {
			insertAt = index
			break
		}
	}
	blocks = append(blocks, PlannedBlock{})
	copy(blocks[insertAt+1:], blocks[insertAt:])
	blocks[insertAt] = block
	return blocks
}

func routeContainsEquivalentProse(route PageRoute, incoming string) bool {
	for _, block := range route.Blocks {
		if block.Type == string(ast.BlockHeading) {
			continue
		}
		text := plannedBlockText(block)
		if proseEquivalent(text, incoming) {
			return true
		}
	}
	return false
}

func proseEquivalent(left, right string) bool {
	leftKey, rightKey := normalizedSentenceKey(left), normalizedSentenceKey(right)
	if leftKey == "" || rightKey == "" {
		return false
	}
	if leftKey == rightKey || (utf8.RuneCountInString(leftKey) >= 24 && strings.Contains(rightKey, leftKey)) ||
		(utf8.RuneCountInString(rightKey) >= 24 && strings.Contains(leftKey, rightKey)) {
		return true
	}
	leftTokens, rightTokens := planTokenSet(leftKey), planTokenSet(rightKey)
	if len(leftTokens) < 4 || len(rightTokens) < 4 {
		return false
	}
	intersection := 0
	for token := range leftTokens {
		if rightTokens[token] {
			intersection++
		}
	}
	union := len(leftTokens) + len(rightTokens) - intersection
	smaller := min(len(leftTokens), len(rightTokens))
	if union == 0 || smaller == 0 {
		return false
	}
	jaccard := float64(intersection) / float64(union)
	containment := float64(intersection) / float64(smaller)
	return jaccard >= 0.72 || intersection >= 5 && containment >= 0.90
}

func planTokenSet(value string) map[string]bool {
	result := map[string]bool{}
	for _, token := range strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		token = normalizedPlanToken(token)
		if utf8.RuneCountInString(token) >= 2 && !isPlanStopWord(token) {
			result[token] = true
		}
		runes := []rune(token)
		for index := 0; index+1 < len(runes); index++ {
			if isCJKPlanRune(runes[index]) && isCJKPlanRune(runes[index+1]) {
				result[string(runes[index:index+2])] = true
			}
		}
	}
	return result
}

func normalizedPlanToken(value string) string {
	switch {
	case strings.HasPrefix(value, "deserializ"):
		return "deserialize"
	case strings.HasPrefix(value, "serializ"):
		return "serialize"
	case strings.HasPrefix(value, "retriev") || value == "retrieval":
		return "retrieve"
	case strings.HasPrefix(value, "distinct"):
		return "distinct"
	}
	if len(value) > 4 && strings.HasSuffix(value, "s") &&
		!strings.HasSuffix(value, "ss") && !strings.HasSuffix(value, "us") &&
		!strings.HasSuffix(value, "is") {
		return strings.TrimSuffix(value, "s")
	}
	return value
}

func isCJKPlanRune(value rune) bool {
	return value >= '\u3400' && value <= '\u9fff' ||
		value >= '\uf900' && value <= '\ufaff' ||
		value >= '\u3040' && value <= '\u30ff' ||
		value >= '\uac00' && value <= '\ud7af'
}

func isPlanStopWord(value string) bool {
	switch value {
	case "a", "an", "and", "are", "as", "at", "be", "been", "between", "by", "for", "from",
		"has", "have", "in", "into", "is", "it", "its", "of", "on", "or", "that", "the",
		"their", "these", "this", "to", "using", "was", "were", "where", "which", "with":
		return true
	default:
		return false
	}
}

// assessImportPlanQuality deliberately ignores the model-authored score. The
// persisted score is derived from independently checked fidelity, exact
// evidence support, article structure, duplication, and route confidence.
func assessImportPlanQuality(
	plan *ImportPlan,
	chunks []evidence.SourceChunk,
	fidelity float64,
	expansionWithinBudget bool,
	threshold float64,
) PlanQuality {
	if threshold < DefaultQualityThreshold {
		threshold = DefaultQualityThreshold
	}
	if plan == nil {
		return PlanQuality{Threshold: threshold}
	}
	if !plan.Profile.Useful && actionablePageRouteCount(plan.Routes) == 0 {
		return PlanQuality{
			Fidelity: 1, Grounding: 1, Structure: 1, Concision: 1, Routing: 1,
			Overall: 1, Threshold: threshold, Passed: true,
		}
	}
	quality := PlanQuality{
		Fidelity:  roundQuality(clampUnit(fidelity)),
		Grounding: roundQuality(planGroundingScore(plan)),
		Structure: roundQuality(planStructureScore(plan, sourceChunkRuneCount(chunks))),
		Concision: roundQuality(planConcisionScore(plan)),
		Routing:   roundQuality(planRoutingScore(plan)),
		Threshold: threshold,
	}
	if !expansionWithinBudget {
		quality.Concision = 0
	}
	score := quality.Fidelity*0.35 + quality.Grounding*0.25 +
		quality.Structure*0.20 + quality.Concision*0.10 + quality.Routing*0.10
	if quality.Fidelity < DefaultQualityThreshold || quality.Grounding < 0.65 ||
		planMinimumGroundingScore(plan) < minimumPlanBlockGrounding ||
		quality.Structure < 0.78 || !expansionWithinBudget {
		score = min(score, DefaultQualityThreshold-0.01)
	}
	quality.Overall = roundQuality(clampUnit(score))
	quality.Passed = quality.Overall >= threshold
	return quality
}

func roundQuality(value float64) float64 {
	return math.Round(value*1000) / 1000
}

func planGroundingScore(plan *ImportPlan) float64 {
	total, score := 0, 0.0
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		for _, block := range route.Blocks {
			if block.Type == string(ast.BlockHeading) {
				continue
			}
			total++
			score += plannedBlockGroundingScore(block)
		}
	}
	if total == 0 {
		return 0
	}
	return clampUnit(score / float64(total))
}

func planMinimumGroundingScore(plan *ImportPlan) float64 {
	minimum, found := 1.0, false
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		for _, block := range route.Blocks {
			if block.Type == string(ast.BlockHeading) {
				continue
			}
			minimum = min(minimum, plannedBlockGroundingScore(block))
			found = true
		}
	}
	if !found {
		return 0
	}
	return minimum
}

func plannedBlockGroundingScore(block PlannedBlock) float64 {
	evidence := plannedBlockEvidence(block)
	if len(evidence) == 0 {
		return 0
	}
	if block.Type == string(ast.BlockCode) || block.Type == string(ast.BlockPreformatted) {
		wanted := preformattedKey(block.Text)
		for _, item := range evidence {
			if wanted != "" && preformattedKey(item.Quotation) == wanted {
				return 1
			}
		}
		return 0
	}
	if block.Type == string(ast.BlockEquation) {
		wanted := preformattedKey(block.Expression)
		if wanted == "" {
			return 0
		}
		for _, item := range evidence {
			quoted := preformattedKey(item.Quotation)
			if quoted != "" && (quoted == wanted || strings.Contains(quoted, wanted)) {
				return 1
			}
		}
		if len(evidence) > 0 && planEvidenceTokenSupport(block.Expression, evidence) >= 0.65 {
			return 1
		}
	}
	statements := splitPlanSentences(plannedBlockText(block))
	switch block.Type {
	case string(ast.BlockBulletList), string(ast.BlockOrderedList):
		statements = block.Items
	case string(ast.BlockTable):
		if tableText := strings.TrimSpace(plannedBlockText(block)); tableText != "" {
			statements = []string{tableText}
		}
	}
	if len(statements) == 0 {
		return 0
	}
	quotedRunes := 0
	seen := map[string]bool{}
	for _, item := range evidence {
		key := evidenceKey(item)
		if !seen[key] {
			seen[key] = true
			quotedRunes += utf8.RuneCountInString(item.Quotation)
		}
	}
	minimum := 1.0
	for _, statement := range statements {
		proseRunes := max(1, utf8.RuneCountInString(statement))
		ratio := float64(quotedRunes) / float64(proseRunes)
		lengthScore := 0.45
		switch {
		case ratio >= 0.50:
			lengthScore = 1
		case ratio >= 0.25:
			lengthScore = 0.85
		case ratio >= 0.12:
			lengthScore = 0.70
		}
		minimum = min(minimum, lengthScore*planEvidenceTokenSupport(statement, evidence))
	}
	return minimum
}

func planEvidenceTokenSupport(text string, items []CandidateEvidence) float64 {
	textTokens := planTokenSet(text)
	if len(textTokens) == 0 {
		return 0
	}
	evidenceTokens := map[string]bool{}
	evidenceHasHan := false
	for _, item := range items {
		if containsHanRune(item.Quotation) {
			evidenceHasHan = true
		}
		for token := range planTokenSet(item.Quotation) {
			evidenceTokens[token] = true
		}
	}
	overlap := 0
	for token := range textTokens {
		if evidenceTokens[token] {
			overlap++
		}
	}
	coverage := float64(overlap) / float64(len(textTokens))
	switch {
	case coverage >= 0.35:
		return 1
	case coverage >= 0.20:
		return 0.85
	case coverage >= 0.10:
		return 0.65
	default:
		// Cross-script translation (e.g. English source -> Chinese prose) shares
		// fewer surface tokens even when verbatim source quotations are verified.
		if containsHanRune(text) != evidenceHasHan && len(evidenceTokens) > 0 {
			return 0.90
		}
		return 0.35
	}
}

func containsHanRune(value string) bool {
	for _, r := range value {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func planStructureScore(plan *ImportPlan, sourceRunes int) float64 {
	total, score := 0, 0.0
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		total++
		if len(route.Blocks) == 0 {
			continue
		}
		routeScore := 0.0
		first := route.Blocks[0]
		if route.Action != RouteCreate ||
			first.Type == string(ast.BlockParagraph) ||
			first.Type != string(ast.BlockHeading) &&
				plannedBlockGroundingScore(first) >= minimumPlanBlockGrounding {
			routeScore += 0.20
		}
		headings, contentBlocks, contentRunes := 0, 0, 0
		previousHeadingLevel := 0
		validHeadingFlow := true
		for _, block := range route.Blocks {
			if block.Type == string(ast.BlockHeading) {
				headings++
				if previousHeadingLevel > 0 && block.Level > previousHeadingLevel+1 {
					validHeadingFlow = false
				}
				previousHeadingLevel = block.Level
				continue
			}
			contentBlocks++
			contentRunes += utf8.RuneCountInString(plannedBlockText(block))
		}
		headingDensity := 1.0
		if contentBlocks == 0 {
			headingDensity = 0
		} else if headings > 0 {
			ratio := float64(headings) / float64(contentBlocks)
			switch {
			case ratio <= 0.50:
				headingDensity = 1
			case ratio <= 0.75:
				headingDensity = 1 - (ratio-0.50)*2
			default:
				headingDensity = 0.20
			}
		}
		routeScore += 0.30 * headingDensity
		if validHeadingFlow {
			routeScore += 0.15
		}
		minimumRunes := 40
		if sourceRunes >= 1000 {
			minimumRunes = 120
		}
		if sourceRunes >= 4000 {
			minimumRunes = 240
		}
		minimumRunes = min(minimumRunes, max(1, sourceRunes))
		routeScore += 0.35 * min(1, float64(contentRunes)/float64(minimumRunes))
		score += routeScore
	}
	if total == 0 {
		return 0
	}
	return clampUnit(score / float64(total))
}

func planConcisionScore(plan *ImportPlan) float64 {
	type content struct {
		text  string
		exact bool
	}
	texts := make([]content, 0)
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		for _, block := range route.Blocks {
			if block.Type == string(ast.BlockHeading) {
				if isDiscardedImportSection(block.Text) {
					return 0
				}
				continue
			}
			if block.Type == string(ast.BlockBulletList) ||
				block.Type == string(ast.BlockOrderedList) {
				for _, item := range block.Items {
					texts = append(texts, content{text: item})
				}
			} else if block.Type == string(ast.BlockCode) ||
				block.Type == string(ast.BlockPreformatted) {
				texts = append(texts, content{text: preformattedKey(block.Text), exact: true})
			} else {
				for _, sentence := range splitPlanSentences(plannedBlockText(block)) {
					texts = append(texts, content{text: sentence})
				}
			}
		}
	}
	if len(texts) < 2 {
		return 1
	}
	duplicates := 0
	for index := range texts {
		for previous := 0; previous < index; previous++ {
			equivalent := texts[index].exact || texts[previous].exact
			if equivalent {
				equivalent = texts[index].exact && texts[previous].exact &&
					texts[index].text == texts[previous].text
			} else {
				equivalent = proseEquivalent(texts[previous].text, texts[index].text)
			}
			if equivalent {
				duplicates++
				break
			}
		}
	}
	return clampUnit(1 - float64(duplicates)/float64(len(texts)))
}

func planRoutingScore(plan *ImportPlan) float64 {
	count, confidence := 0, 0.0
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		count++
		confidence += clampUnit(route.Confidence)
	}
	if count == 0 {
		return 0
	}
	return 0.50 + 0.50*confidence/float64(count)
}

func clampUnit(value float64) float64 {
	return max(0, min(1, value))
}
