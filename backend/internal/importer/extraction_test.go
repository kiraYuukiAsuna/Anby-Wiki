package importer

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ai"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/backend/internal/knowledge"
	"github.com/anby/wiki/backend/internal/platform/id"
)

type splittingExtractionGenerator struct {
	calls       int
	failureCode string
}

type plannedClaimKnowledge struct{}

type singleValuePlannedClaimKnowledge struct{ plannedClaimKnowledge }

type rejectingClaimKnowledge struct {
	property *knowledge.Property
	err      error
}

type existingClaimKnowledge struct {
	property *knowledge.Property
	entities map[uuid.UUID]*knowledge.Entity
	claims   []knowledge.Claim
}

func (f rejectingClaimKnowledge) GetEntity(context.Context, uuid.UUID) (*knowledge.Entity, error) {
	return nil, errors.New("planned IDs must not be read before Apply")
}

func (f rejectingClaimKnowledge) GetPropertyByKey(context.Context, string) (*knowledge.Property, error) {
	return f.property, f.err
}

func (rejectingClaimKnowledge) ListClaims(context.Context, knowledge.ListClaimsParams) ([]knowledge.Claim, error) {
	return nil, errors.New("rejected claims must not query existing claims")
}

func (f existingClaimKnowledge) GetEntity(_ context.Context, id uuid.UUID) (*knowledge.Entity, error) {
	entity := f.entities[id]
	if entity == nil {
		return nil, knowledge.ErrEntityNotFound
	}
	return entity, nil
}

func (f existingClaimKnowledge) GetPropertyByKey(context.Context, string) (*knowledge.Property, error) {
	return f.property, nil
}

func (f existingClaimKnowledge) ListClaims(context.Context, knowledge.ListClaimsParams) ([]knowledge.Claim, error) {
	return f.claims, nil
}

func (plannedClaimKnowledge) GetEntity(context.Context, uuid.UUID) (*knowledge.Entity, error) {
	return nil, errors.New("planned IDs must not be read before Apply")
}

func (plannedClaimKnowledge) GetPropertyByKey(_ context.Context, key string) (*knowledge.Property, error) {
	return &knowledge.Property{ID: uuid.New(), PropertyKey: key, ValueType: knowledge.ValueTypeEntity, IsMultivalued: true}, nil
}

func (plannedClaimKnowledge) ListClaims(context.Context, knowledge.ListClaimsParams) ([]knowledge.Claim, error) {
	return nil, errors.New("planned subjects cannot have existing claims")
}

func (singleValuePlannedClaimKnowledge) GetPropertyByKey(_ context.Context, key string) (*knowledge.Property, error) {
	return &knowledge.Property{
		ID: uuid.New(), PropertyKey: key, ValueType: knowledge.ValueTypeEntity,
		IsMultivalued: false,
	}, nil
}

func (g *splittingExtractionGenerator) Generate(_ context.Context, request ai.Request) (*ai.Result, error) {
	g.calls++
	var chunks []struct {
		ChunkID uuid.UUID `json:"chunk_id"`
		Text    string    `json:"text"`
	}
	if err := json.Unmarshal([]byte(request.Variables["chunks_json"].(string)), &chunks); err != nil {
		return nil, err
	}
	if len(chunks) > 1 {
		code := g.failureCode
		if code == "" {
			code = "output_truncated"
		}
		if code == "gateway_invalid_output" {
			return nil, ai.ErrInvalidOutput
		}
		if code != "evidence_invalid" {
			return nil, &ai.ProviderError{Code: code, Err: ai.ErrInvalidOutput}
		}
	}
	sourceVersionID := uuid.MustParse(request.Variables["source_version_id"].(string))
	quotation := chunks[0].Text
	if len(chunks) > 1 && g.failureCode == "evidence_invalid" {
		quotation = "invented quotation"
	}
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{{
			CandidateID: uuid.New(), TypeKey: "concept", Label: chunks[0].Text,
			Aliases: []string{}, Confidence: 0.9, Evidence: []CandidateEvidence{{
				ChunkID: chunks[0].ChunkID, Quotation: quotation,
				CharStart: 0, CharEnd: len([]rune(quotation)),
			}},
		}},
		Claims: []ClaimCandidate{},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		return nil, err
	}
	return &ai.Result{
		JSON: raw, PromptKey: ExtractionPromptKey, PromptVersion: 1, Model: "test-model",
	}, nil
}

func TestValidateCandidatesFromChunksRepairsUniqueWrongChunkAndDropsBadCandidate(t *testing.T) {
	sourceVersionID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d197")
	actualChunkID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d198")
	wrongChunkID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d199")
	chunks := []evidence.SourceChunk{{
		ID: actualChunkID, SourceVersionID: sourceVersionID, Ordinal: 0,
		TextContent: "prefix Unique fact suffix", LocatorJSON: []byte(`{"page":2}`),
	}}
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d200"), TypeKey: "concept",
				Label: "kept", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: wrongChunkID, Quotation: "Unique fact", CharStart: 0, CharEnd: 1}}},
			{CandidateID: uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d201"), TypeKey: "concept",
				Label: "dropped", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: actualChunkID, Quotation: "not present", CharStart: 0, CharEnd: 1}}},
		}, Claims: []ClaimCandidate{},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	validated, _, err := ValidateCandidatesFromChunks(raw, sourceVersionID, chunks)
	if err != nil {
		t.Fatal(err)
	}
	if len(validated.Entities) != 1 || validated.Entities[0].Label != "kept" {
		t.Fatalf("unexpected retained entities: %#v", validated.Entities)
	}
	item := validated.Entities[0].Evidence[0]
	if item.ChunkID != actualChunkID || item.CharStart != 7 || item.CharEnd != 18 {
		t.Fatalf("evidence was not canonicalized: %#v", item)
	}
	if item.Page == nil || *item.Page != 2 {
		t.Fatalf("page was not derived from chunk locator: %#v", item.Page)
	}
	if math.Abs(validated.QualityScore-0.45) > 0.000001 {
		t.Fatalf("quality score=%f, want 0.45", validated.QualityScore)
	}
}

func TestValidateCandidatesFromChunksUsesPageToResolveRepeatedQuotation(t *testing.T) {
	sourceVersionID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d210")
	firstChunkID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d211")
	secondChunkID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d212")
	page := 2
	chunks := []evidence.SourceChunk{
		{ID: firstChunkID, SourceVersionID: sourceVersionID, TextContent: "same quote", LocatorJSON: []byte(`{"page":1}`)},
		{ID: secondChunkID, SourceVersionID: sourceVersionID, TextContent: "same quote", LocatorJSON: []byte(`{"page":2}`)},
	}
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.8,
		Entities: []EntityCandidate{{
			CandidateID: uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d213"), TypeKey: "concept",
			Label: "kept", Aliases: []string{}, Confidence: 0.8,
			Evidence: []CandidateEvidence{{ChunkID: uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d214"),
				Quotation: "same quote", CharStart: 0, CharEnd: 10, Page: &page}},
		}}, Claims: []ClaimCandidate{},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	validated, _, err := ValidateCandidatesFromChunks(raw, sourceVersionID, chunks)
	if err != nil {
		t.Fatal(err)
	}
	if got := validated.Entities[0].Evidence[0].ChunkID; got != secondChunkID {
		t.Fatalf("chunk_id=%s, want page-matched %s", got, secondChunkID)
	}
}

func TestValidateCandidatesFromChunksRejectsWhenNoEvidenceSurvives(t *testing.T) {
	sourceVersionID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d220")
	chunkID := uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d221")
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{{
			CandidateID: uuid.MustParse("019ff0e9-0c3a-79cf-be14-d3e76bc8d222"), TypeKey: "concept",
			Label: "invalid", Aliases: []string{}, Confidence: 0.9,
			Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "hallucinated", CharStart: 0, CharEnd: 12}},
		}}, Claims: []ClaimCandidate{},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = ValidateCandidatesFromChunks(raw, sourceVersionID, []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: "actual source text", LocatorJSON: []byte(`{}`),
	}})
	if !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("error=%v, want ErrEvidenceRequired", err)
	}
}

func TestValidateCandidatesFromChunksCanonicalizesWhitespaceOnlyQuotationDifference(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	canonicalQuotation := "Clients MUST validate\n      the assertion before use."
	sourceText := "prefix " + canonicalQuotation + " suffix"
	modelQuotation := "Clients MUST validate the assertion before use."
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{{
			CandidateID: uuid.New(), TypeKey: "concept", Label: "assertion validation",
			Aliases: []string{}, Confidence: 0.9, Evidence: []CandidateEvidence{{
				ChunkID: chunkID, Quotation: modelQuotation, CharStart: 0, CharEnd: len([]rune(modelQuotation)),
			}},
		}}, Claims: []ClaimCandidate{},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	validated, _, err := ValidateCandidatesFromChunks(raw, sourceVersionID, []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: sourceText, LocatorJSON: []byte(`{}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	item := validated.Entities[0].Evidence[0]
	wantStart := len([]rune("prefix "))
	if item.Quotation != canonicalQuotation || item.CharStart != wantStart ||
		item.CharEnd != wantStart+len([]rune(canonicalQuotation)) {
		t.Fatalf("evidence was not restored to exact source text: %#v", item)
	}
}

func TestValidateCandidatesFromChunksDoesNotCanonicalizeContentDifference(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{{
			CandidateID: uuid.New(), TypeKey: "concept", Label: "assertion validation",
			Aliases: []string{}, Confidence: 0.9, Evidence: []CandidateEvidence{{
				ChunkID: chunkID, Quotation: "Clients MAY validate the assertion.", CharStart: 0, CharEnd: 35,
			}},
		}}, Claims: []ClaimCandidate{},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = ValidateCandidatesFromChunks(raw, sourceVersionID, []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID,
		TextContent: "Clients MUST validate\n  the assertion.", LocatorJSON: []byte(`{}`),
	}})
	if !errors.Is(err, ErrEvidenceRequired) {
		t.Fatalf("error=%v, want ErrEvidenceRequired for changed normative wording", err)
	}
}

func TestValidateCandidatesFromChunksRepairsSourceAndDropsOnlyAmbiguousClaims(t *testing.T) {
	sourceVersionID := uuid.New()
	wrongSourceVersionID := uuid.New()
	chunkID := uuid.New()
	duplicateID := uuid.New()
	uniqueID := uuid.New()
	from := time.Date(2026, 8, 12, 0, 0, 0, 0, time.UTC)
	to := from.Add(-time.Hour)
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: wrongSourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: duplicateID, TypeKey: "concept", Label: "Alpha", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Alpha", CharStart: 0, CharEnd: 5}}},
			{CandidateID: duplicateID, TypeKey: "concept", Label: "Beta", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Beta", CharStart: 6, CharEnd: 10}}},
			{CandidateID: uniqueID, TypeKey: "concept", Label: "Gamma", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Gamma", CharStart: 11, CharEnd: 16}}},
		},
		Claims: []ClaimCandidate{
			{CandidateID: duplicateID, Subject: CandidateSubject{CandidateID: &duplicateID},
				PropertyKey: "release_date", Value: json.RawMessage(`{"date":"2026-08-12"}`), Confidence: 0.8,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Alpha", CharStart: 0, CharEnd: 5}}},
			{CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &uniqueID},
				PropertyKey: "release_date", Value: json.RawMessage(`{"date":"2026-08-12"}`),
				ValidFrom: &from, ValidTo: &to, Confidence: 0.8,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Gamma", CharStart: 11, CharEnd: 16}}},
		},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	validated, _, err := ValidateCandidatesFromChunks(raw, sourceVersionID, []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: "Alpha Beta Gamma", LocatorJSON: []byte(`{}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if validated.SourceVersionID != sourceVersionID {
		t.Fatalf("source version=%s, want authoritative %s", validated.SourceVersionID, sourceVersionID)
	}
	if len(validated.Entities) != 3 || len(validated.Claims) != 0 {
		t.Fatalf("entities=%d claims=%d, want all evidenced entities and no invalid claims",
			len(validated.Entities), len(validated.Claims))
	}
	if validated.QualityScore >= candidates.QualityScore {
		t.Fatalf("quality=%f, repaired output must be penalized", validated.QualityScore)
	}
}

func TestValidateCandidatesFromChunksDropsSelfReferentialClaim(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	workID, organizationID := uuid.New(), uuid.New()
	quotation := "RFC 7523 was published by the Internet Engineering Task Force."
	evidenceItem := []CandidateEvidence{{
		ChunkID: chunkID, Quotation: quotation, CharStart: 0, CharEnd: len([]rune(quotation)),
	}}
	entityValue := func(candidateID uuid.UUID) json.RawMessage {
		value, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": candidateID})
		return value
	}
	candidates := Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: workID, TypeKey: "work", Label: "RFC 7523", Aliases: []string{}, Confidence: 0.9, Evidence: evidenceItem},
			{CandidateID: organizationID, TypeKey: "organization", Label: "Internet Engineering Task Force", Aliases: []string{}, Confidence: 0.9, Evidence: evidenceItem},
		},
		Claims: []ClaimCandidate{
			{CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &workID}, PropertyKey: "part_of", Value: entityValue(workID), Confidence: 0.9, Evidence: evidenceItem},
			{CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &workID}, PropertyKey: "issued_by", Value: entityValue(organizationID), Confidence: 0.9, Evidence: evidenceItem},
		},
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		t.Fatal(err)
	}

	validated, _, err := ValidateCandidatesFromChunks(raw, sourceVersionID, []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID, TextContent: quotation, LocatorJSON: []byte(`{}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(validated.Claims) != 1 || validated.Claims[0].PropertyKey != "issued_by" {
		t.Fatalf("self relation was not isolated from valid claims: %#v", validated.Claims)
	}
}

func TestBatchModelSourceChunksBoundsOutputAndPreservesOrder(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := make([]evidence.SourceChunk, 78)
	for index := range chunks {
		chunks[index] = evidence.SourceChunk{
			ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: index,
			TextContent: "small chunk", LocatorJSON: []byte(`{}`),
		}
	}
	batches := batchModelSourceChunks(initialModelSourceChunks(chunks), DefaultModelMaxInputTokens)
	wantBatches := (len(chunks) + extractionBatchMaxChunks - 1) / extractionBatchMaxChunks
	if len(batches) != wantBatches {
		t.Fatalf("batch count=%d, want %d", len(batches), wantBatches)
	}
	ordinal := 0
	for _, batch := range batches {
		if len(batch) > extractionBatchMaxChunks {
			t.Fatalf("batch has %d chunks, max=%d", len(batch), extractionBatchMaxChunks)
		}
		for _, chunk := range batch {
			if chunk.View.Ordinal != ordinal {
				t.Fatalf("ordinal=%d, want %d", chunk.View.Ordinal, ordinal)
			}
			ordinal++
		}
	}
}

func TestBatchModelSourceChunksUsesConfiguredInputBudget(t *testing.T) {
	sourceVersionID := uuid.New()
	chunks := make([]evidence.SourceChunk, 6)
	for index := range chunks {
		chunks[index] = evidence.SourceChunk{
			ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: index,
			TextContent: strings.Repeat("a", 1200), LocatorJSON: []byte(`{}`),
		}
	}
	batches := batchModelSourceChunks(initialModelSourceChunks(chunks), 4096)
	if len(batches) < 2 {
		t.Fatalf("batch count=%d, configured input budget was not applied", len(batches))
	}
}

func TestGenerateCandidatesSplitsInvalidStructuredBatchesAndMergesResults(t *testing.T) {
	for _, failureCode := range []string{
		"output_truncated", "invalid_structured_output", "gateway_invalid_output", "evidence_invalid",
	} {
		t.Run(failureCode, func(t *testing.T) {
			sourceVersionID := uuid.New()
			chunks := []evidence.SourceChunk{
				{ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: 0, TextContent: "Alpha", LocatorJSON: []byte(`{}`)},
				{ID: uuid.New(), SourceVersionID: sourceVersionID, Ordinal: 1, TextContent: "Beta", LocatorJSON: []byte(`{}`)},
			}
			gateway := &splittingExtractionGenerator{failureCode: failureCode}
			service := NewExtractionService(nil, nil, gateway, id.NewGenerator())

			result, err := service.generateCandidates(context.Background(), ExtractParams{
				SourceVersionID: sourceVersionID, SourceLabel: "test", Chunks: chunks,
				Provider: "test", Model: "test", MaxInputTokens: DefaultModelMaxInputTokens,
			})
			if err != nil {
				t.Fatal(err)
			}
			if gateway.calls != 3 {
				t.Fatalf("calls=%d, want initial plus two halves", gateway.calls)
			}
			if len(result.Candidates.Entities) != 2 || result.Candidates.Entities[0].Label != "Alpha" ||
				result.Candidates.Entities[1].Label != "Beta" {
				t.Fatalf("unexpected merged entities: %#v", result.Candidates.Entities)
			}
			if result.Candidates.Entities[0].CandidateID == result.Candidates.Entities[1].CandidateID {
				t.Fatal("merged candidates must receive unique server IDs")
			}
		})
	}
}

func TestMergeCandidateBatchesDeduplicatesAndRemapsClaimSubject(t *testing.T) {
	sourceVersionID := uuid.New()
	firstEntityID, secondEntityID := uuid.New(), uuid.New()
	firstChunkID, secondChunkID := uuid.New(), uuid.New()
	part := func(entityID, chunkID uuid.UUID) extractionBatchResult {
		return extractionBatchResult{Candidates: &Candidates{
			SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.8,
			Entities: []EntityCandidate{{
				CandidateID: entityID, TypeKey: "work", Label: "Alpha", Aliases: []string{},
				Confidence: 0.8, Evidence: []CandidateEvidence{{
					ChunkID: chunkID, Quotation: "Alpha", CharStart: 0, CharEnd: 5,
				}},
			}},
			Claims: []ClaimCandidate{{
				CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &entityID},
				PropertyKey: "release_date", Value: json.RawMessage(`{"date":"2026-08-11"}`),
				Confidence: 0.8, Evidence: []CandidateEvidence{{
					ChunkID: chunkID, Quotation: "Alpha", CharStart: 0, CharEnd: 5,
				}},
			}},
		}}
	}
	service := NewExtractionService(nil, nil, nil, id.NewGenerator())
	merged, err := service.mergeCandidateBatches(sourceVersionID, []extractionBatchResult{
		part(firstEntityID, firstChunkID), part(secondEntityID, secondChunkID),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Entities) != 1 || len(merged.Claims) != 1 {
		t.Fatalf("entities=%d claims=%d, want one deduplicated candidate each", len(merged.Entities), len(merged.Claims))
	}
	if len(merged.Entities[0].Evidence) != 2 || len(merged.Claims[0].Evidence) != 2 {
		t.Fatal("deduplicated candidates must retain evidence from both batches")
	}
	if merged.Claims[0].Subject.CandidateID == nil ||
		*merged.Claims[0].Subject.CandidateID != merged.Entities[0].CandidateID {
		t.Fatal("claim subject was not remapped to the server-generated entity candidate ID")
	}
}

func TestMergeCandidateBatchesRemapsEntityValuedClaimCandidate(t *testing.T) {
	sourceVersionID := uuid.New()
	subjectID, valueID := uuid.New(), uuid.New()
	chunkID := uuid.New()
	part := extractionBatchResult{Candidates: &Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: subjectID, TypeKey: "work", Label: "Story", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Story", CharStart: 0, CharEnd: 5}}},
			{CandidateID: valueID, TypeKey: "person", Label: "Author", Aliases: []string{}, Confidence: 0.9,
				Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Author", CharStart: 6, CharEnd: 12}}},
		},
		Claims: []ClaimCandidate{{CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &subjectID},
			PropertyKey: "author", Value: json.RawMessage(`{"entity_candidate_id":"` + valueID.String() + `"}`),
			Confidence: 0.9, Evidence: []CandidateEvidence{{ChunkID: chunkID, Quotation: "Author", CharStart: 6, CharEnd: 12}}}},
	}}
	service := NewExtractionService(nil, nil, nil, id.NewGenerator())
	merged, err := service.mergeCandidateBatches(sourceVersionID, []extractionBatchResult{part})
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Entities) != 2 || len(merged.Claims) != 1 {
		t.Fatalf("entities=%d claims=%d", len(merged.Entities), len(merged.Claims))
	}
	valueCandidate, ok, valid := claimValueCandidateReference(merged.Claims[0].Value)
	if !valid || !ok || valueCandidate != merged.Entities[1].CandidateID {
		t.Fatalf("entity value was not remapped: value=%s ok=%v valid=%v", valueCandidate, ok, valid)
	}
}

func TestResolveClaimCandidateReferencesUsesPlannedStableIDs(t *testing.T) {
	subjectCandidateID, valueCandidateID := uuid.New(), uuid.New()
	subjectEntityID, valueEntityID := uuid.New(), uuid.New()
	claim := ClaimCandidate{
		CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &subjectCandidateID},
		PropertyKey: "author",
		Value:       json.RawMessage(`{"entity_candidate_id":"` + valueCandidateID.String() + `"}`),
	}
	resolved, ok := resolveClaimCandidateReferences(claim, map[uuid.UUID]uuid.UUID{
		subjectCandidateID: subjectEntityID,
		valueCandidateID:   valueEntityID,
	})
	if !ok || resolved.Subject.EntityID == nil || *resolved.Subject.EntityID != subjectEntityID {
		t.Fatalf("subject was not resolved: %#v", resolved.Subject)
	}
	if got, ok := claimValueEntityID(resolved.Value); !ok || got != valueEntityID {
		t.Fatalf("value entity=%s ok=%v, want %s", got, ok, valueEntityID)
	}
}

func TestClassifyCreatesClaimBetweenTwoPlannedEntities(t *testing.T) {
	subjectCandidateID, valueCandidateID := uuid.New(), uuid.New()
	classifier := NewClaimClassifier(plannedClaimKnowledge{})
	decisions, err := classifier.Classify(context.Background(), []ClaimCandidate{{
		CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &subjectCandidateID},
		PropertyKey: "author",
		Value:       json.RawMessage(`{"entity_candidate_id":"` + valueCandidateID.String() + `"}`),
	}}, []EntityResolution{
		{CandidateID: subjectCandidateID, Outcome: EntityNewReview, PlannedEntityID: &subjectCandidateID},
		{CandidateID: valueCandidateID, Outcome: EntityNewReview, PlannedEntityID: &valueCandidateID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 1 || decisions[0].Outcome != ClaimNew || decisions[0].SubjectEntityID != subjectCandidateID {
		t.Fatalf("unexpected decisions: %#v", decisions)
	}
	if got, ok := claimValueEntityID(decisions[0].ResolvedValue); !ok || got != valueCandidateID {
		t.Fatalf("resolved target=%s ok=%v, want %s", got, ok, valueCandidateID)
	}
}

func TestClassifyFindsExistingMultivalueSupportBeforeDifferentValue(t *testing.T) {
	subjectID, authorAID, authorBID := uuid.New(), uuid.New(), uuid.New()
	claimAID, claimBID, candidateID := uuid.New(), uuid.New(), uuid.New()
	valueB, _ := json.Marshal(map[string]uuid.UUID{"entity_id": authorBID})
	classifier := NewClaimClassifier(existingClaimKnowledge{
		property: &knowledge.Property{
			ID: uuid.New(), PropertyKey: "author",
			ValueType: knowledge.ValueTypeEntity, IsMultivalued: true,
		},
		entities: map[uuid.UUID]*knowledge.Entity{
			subjectID: {ID: subjectID},
			authorBID: {ID: authorBID},
		},
		claims: []knowledge.Claim{
			{
				ID: claimAID, Status: knowledge.ClaimStatusPublished,
				ValueJSON: json.RawMessage(`{"entity_id":"` + authorAID.String() + `"}`),
			},
			{
				ID: claimBID, Status: knowledge.ClaimStatusPublished,
				ValueJSON: json.RawMessage(`{"entity_id":"` + authorBID.String() + `"}`),
			},
		},
	})

	decisions, err := classifier.Classify(context.Background(), []ClaimCandidate{{
		CandidateID: candidateID, Subject: CandidateSubject{EntityID: &subjectID},
		PropertyKey: "author", Value: valueB,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 1 || decisions[0].Outcome != ClaimSupport ||
		decisions[0].ExistingClaimID == nil || *decisions[0].ExistingClaimID != claimBID {
		t.Fatalf("decisions=%#v, want support for existing author B", decisions)
	}
}

func TestClassifyKeepsBestSingleValueClaimWithinPlannedBatch(t *testing.T) {
	subjectCandidateID := uuid.New()
	lowValueCandidateID, highValueCandidateID := uuid.New(), uuid.New()
	lowClaimID, highClaimID := uuid.New(), uuid.New()
	classifier := NewClaimClassifier(singleValuePlannedClaimKnowledge{})
	decisions, err := classifier.Classify(context.Background(), []ClaimCandidate{
		{
			CandidateID: lowClaimID, Subject: CandidateSubject{CandidateID: &subjectCandidateID},
			PropertyKey: "instance_of", Confidence: 0.7,
			Value: json.RawMessage(`{"entity_candidate_id":"` + lowValueCandidateID.String() + `"}`),
		},
		{
			CandidateID: highClaimID, Subject: CandidateSubject{CandidateID: &subjectCandidateID},
			PropertyKey: "instance_of", Confidence: 0.95,
			Value: json.RawMessage(`{"entity_candidate_id":"` + highValueCandidateID.String() + `"}`),
		},
	}, []EntityResolution{
		{CandidateID: subjectCandidateID, Outcome: EntityNewReview, PlannedEntityID: &subjectCandidateID},
		{CandidateID: lowValueCandidateID, Outcome: EntityNewReview, PlannedEntityID: &lowValueCandidateID},
		{CandidateID: highValueCandidateID, Outcome: EntityNewReview, PlannedEntityID: &highValueCandidateID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 1 || decisions[0].CandidateID != highClaimID {
		t.Fatalf("single-value decisions=%#v, want only %s", decisions, highClaimID)
	}
	if got, ok := claimValueEntityID(decisions[0].ResolvedValue); !ok || got != highValueCandidateID {
		t.Fatalf("resolved target=%s ok=%v, want %s", got, ok, highValueCandidateID)
	}
}

func TestInstanceOfRequiresExplicitClassificationEvidence(t *testing.T) {
	proofID, jwtID := uuid.New(), uuid.New()
	entities := map[uuid.UUID]EntityCandidate{
		proofID: {CandidateID: proofID, TypeKey: "concept", Label: "DPoP proof"},
		jwtID:   {CandidateID: jwtID, TypeKey: "concept", Label: "JWT"},
	}
	value, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": jwtID})
	explicit := ClaimCandidate{
		Subject: CandidateSubject{CandidateID: &proofID}, PropertyKey: "instance_of", Value: value,
		Evidence: []CandidateEvidence{{
			Quotation: "A DPoP proof is a JWT signed by the client.",
		}}}
	if !claimCandidateRelationExplicit(explicit, entities) {
		t.Fatal("explicit classification was rejected")
	}
	implicit := explicit
	implicit.Evidence = []CandidateEvidence{{
		Quotation: "The DPoP mechanism uses a JWT and a JWK.",
	}}
	if claimCandidateRelationExplicit(implicit, entities) {
		t.Fatal("associative mention was accepted as instance_of")
	}
	jsonID, javascriptID := uuid.New(), uuid.New()
	jsonValue, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": javascriptID})
	if claimCandidateRelationExplicit(ClaimCandidate{
		Subject: CandidateSubject{CandidateID: &jsonID}, PropertyKey: "instance_of", Value: jsonValue,
		Evidence: []CandidateEvidence{{
			Quotation: "JSON is a standard text-based format based on JavaScript object syntax.",
		}},
	}, map[uuid.UUID]EntityCandidate{
		jsonID:       {CandidateID: jsonID, TypeKey: "concept", Label: "JSON"},
		javascriptID: {CandidateID: javascriptID, TypeKey: "concept", Label: "JavaScript"},
	}) {
		t.Fatal("a later associative mention was accepted as the classification value")
	}
	if !claimCandidateRelationExplicit(ClaimCandidate{PropertyKey: "author"}, nil) {
		t.Fatal("non-taxonomic properties must not use the instance_of guard")
	}
}

func TestClassifySkipsSelfReferenceAfterStableResolution(t *testing.T) {
	firstCandidateID, aliasCandidateID, stableEntityID := uuid.New(), uuid.New(), uuid.New()
	classifier := NewClaimClassifier(plannedClaimKnowledge{})
	decisions, err := classifier.Classify(context.Background(), []ClaimCandidate{{
		CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &firstCandidateID},
		PropertyKey: "part_of",
		Value:       json.RawMessage(`{"entity_candidate_id":"` + aliasCandidateID.String() + `"}`),
	}}, []EntityResolution{
		{CandidateID: firstCandidateID, Outcome: EntityNewReview, PlannedEntityID: &stableEntityID},
		{CandidateID: aliasCandidateID, Outcome: EntityNewReview, PlannedEntityID: &stableEntityID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 0 {
		t.Fatalf("self relation survived stable-ID resolution: %#v", decisions)
	}
}

func TestClassifySkipsOneUnsupportedOrMalformedClaim(t *testing.T) {
	subjectCandidateID := uuid.New()
	resolutions := []EntityResolution{{
		CandidateID: subjectCandidateID, Outcome: EntityNewReview, PlannedEntityID: &subjectCandidateID,
	}}
	claim := ClaimCandidate{
		CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &subjectCandidateID},
		PropertyKey: "unsupported", Value: json.RawMessage(`{"string":"value"}`),
	}
	classifier := NewClaimClassifier(rejectingClaimKnowledge{err: knowledge.ErrPropertyNotFound})
	decisions, err := classifier.Classify(context.Background(), []ClaimCandidate{claim}, resolutions)
	if err != nil || len(decisions) != 0 {
		t.Fatalf("unsupported property decisions=%#v error=%v", decisions, err)
	}

	claim.PropertyKey = "release_date"
	classifier = NewClaimClassifier(rejectingClaimKnowledge{property: &knowledge.Property{
		ID: uuid.New(), PropertyKey: "release_date", ValueType: knowledge.ValueTypeDate,
	}})
	decisions, err = classifier.Classify(context.Background(), []ClaimCandidate{claim}, resolutions)
	if err != nil || len(decisions) != 0 {
		t.Fatalf("malformed value decisions=%#v error=%v", decisions, err)
	}
}

func TestCompositeOperationsUseStableEntityIDs(t *testing.T) {
	wikiID, subjectID, valueID := uuid.New(), uuid.New(), uuid.New()
	params := ComposeParams{WikiID: wikiID}
	entityOp, err := newEntityOperation(params, EntityCandidate{
		CandidateID: subjectID, TypeKey: "work", Label: "Story", Aliases: []string{},
	}, subjectID)
	if err != nil {
		t.Fatal(err)
	}
	if entityOp.Target.EntityID == nil || *entityOp.Target.EntityID != subjectID {
		t.Fatalf("create target=%v, want %s", entityOp.Target.EntityID, subjectID)
	}
	var entityPayload struct {
		CanonicalKey string `json:"canonical_key"`
	}
	if err := json.Unmarshal(entityOp.Payload, &entityPayload); err != nil || entityPayload.CanonicalKey != "work:Story" {
		t.Fatalf("canonical key=%q error=%v, want work:Story", entityPayload.CanonicalKey, err)
	}
	claimOp, err := claimOperation(wikiID, 0, ClaimCandidate{PropertyKey: "author"}, ClaimDecision{
		SubjectEntityID: subjectID, Outcome: ClaimNew, Risk: RiskLow, Reason: "new",
		ResolvedValue: json.RawMessage(`{"entity_id":"` + valueID.String() + `"}`),
	}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if claimOp.Target.EntityID == nil || *claimOp.Target.EntityID != subjectID {
		t.Fatalf("claim subject=%v, want %s", claimOp.Target.EntityID, subjectID)
	}
	var payload struct {
		Value struct {
			EntityID uuid.UUID `json:"entity_id"`
		} `json:"value"`
	}
	if err := json.Unmarshal(claimOp.Payload, &payload); err != nil || payload.Value.EntityID != valueID {
		t.Fatalf("claim value=%s error=%v, want %s", payload.Value.EntityID, err, valueID)
	}
}

func TestNewEntityOperationBoundsLongCanonicalKey(t *testing.T) {
	wikiID, entityID := uuid.New(), uuid.New()
	op, err := newEntityOperation(ComposeParams{WikiID: wikiID}, EntityCandidate{
		CandidateID: entityID, TypeKey: "concept", Label: strings.Repeat("界", 255), Aliases: []string{},
	}, entityID)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		CanonicalKey string `json:"canonical_key"`
	}
	if err := json.Unmarshal(op.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len([]rune(payload.CanonicalKey)) > 255 || !strings.HasPrefix(payload.CanonicalKey, "concept:") {
		t.Fatalf("unexpected bounded canonical key %q", payload.CanonicalKey)
	}
}

func TestNormalizeCandidatesDeduplicatesNamesAndRejectsWrongRelationDirection(t *testing.T) {
	shortPersonID, fullPersonID := uuid.New(), uuid.New()
	workID, organizationID := uuid.New(), uuid.New()
	correctClaimID, reversedClaimID, affiliationClaimID := uuid.New(), uuid.New(), uuid.New()
	value := func(id uuid.UUID) json.RawMessage {
		raw, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": id})
		return raw
	}
	candidates := &Candidates{SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: shortPersonID, TypeKey: "person", Label: "M. Jones", Aliases: []string{}},
			{CandidateID: fullPersonID, TypeKey: "person", Label: "Michael B. Jones", Aliases: []string{}},
			{CandidateID: workID, TypeKey: "work", Label: "RFC 7523", Aliases: []string{}},
			{CandidateID: organizationID, TypeKey: "organization", Label: "Microsoft", Aliases: []string{}},
		},
		Claims: []ClaimCandidate{
			{CandidateID: correctClaimID, Subject: CandidateSubject{CandidateID: &workID}, PropertyKey: "author", Value: value(fullPersonID)},
			{CandidateID: reversedClaimID, Subject: CandidateSubject{CandidateID: &fullPersonID}, PropertyKey: "author", Value: value(workID)},
			{CandidateID: affiliationClaimID, Subject: CandidateSubject{CandidateID: &fullPersonID}, PropertyKey: "located_in", Value: value(organizationID)},
		}}

	normalized := normalizeCandidatesForUse(candidates)
	if len(normalized.Entities) != 3 || len(normalized.Claims) != 1 {
		t.Fatalf("unexpected normalized candidates: entities=%#v claims=%#v", normalized.Entities, normalized.Claims)
	}
	person := normalized.Entities[0]
	if person.CandidateID != shortPersonID || person.Label != "Michael B. Jones" || len(person.Aliases) != 1 || person.Aliases[0] != "M. Jones" {
		t.Fatalf("person identity was not consolidated: %#v", person)
	}
	claim := normalized.Claims[0]
	valueID, referenced, valid := claimValueCandidateReference(claim.Value)
	if claim.Subject.CandidateID == nil || *claim.Subject.CandidateID != workID || !referenced || !valid || valueID != shortPersonID {
		t.Fatalf("claim dependency was not remapped: %#v value=%s", claim, valueID)
	}

	plan := &ImportPlan{Profile: SourceProfile{Subjects: []SourceSubject{{Title: "RFC 7523", Kind: "work"}}},
		Routes: []PageRoute{{Action: RouteCreate, Title: "RFC 7523"}}}
	selected := selectCandidatesForPlan(normalized, plan)
	if len(selected.Entities) != 2 || len(selected.Claims) != 1 {
		t.Fatalf("plan relevance filter retained unrelated graph data: %#v", selected)
	}
	plan.Profile.Subjects = append(plan.Profile.Subjects, SourceSubject{Title: "Microsoft", Kind: "organization"})
	selected = selectCandidatesForPlan(normalized, plan)
	if len(selected.Entities) != 2 || len(selected.Claims) != 1 {
		t.Fatalf("profile-only subject became an authoritative graph write: %#v", selected)
	}
}

func TestNormalizeCandidatesPreservesSymbolicNamesAndAmbiguousAbbreviations(t *testing.T) {
	cID, cSharpID, cPlusPlusID := uuid.New(), uuid.New(), uuid.New()
	shortPersonID, michaelID, maryID := uuid.New(), uuid.New(), uuid.New()
	candidates := &Candidates{SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: cID, TypeKey: "software", Label: "C", Aliases: []string{}},
			{CandidateID: cSharpID, TypeKey: "software", Label: "C#", Aliases: []string{}},
			{CandidateID: cPlusPlusID, TypeKey: "software", Label: "C++", Aliases: []string{}},
			{CandidateID: shortPersonID, TypeKey: "person", Label: "M. Jones", Aliases: []string{}},
			{CandidateID: michaelID, TypeKey: "person", Label: "Michael Jones", Aliases: []string{}},
			{CandidateID: maryID, TypeKey: "person", Label: "Mary Jones", Aliases: []string{}},
		},
		Claims: []ClaimCandidate{}}

	normalized := normalizeCandidatesForUse(candidates)
	if len(normalized.Entities) != 6 {
		t.Fatalf("distinct identities were merged: %#v", normalized.Entities)
	}
	labels := map[string]bool{}
	for _, candidate := range normalized.Entities {
		labels[candidate.Label] = true
	}
	for _, label := range []string{"C", "C#", "C++", "M. Jones", "Michael Jones", "Mary Jones"} {
		if !labels[label] {
			t.Fatalf("missing label %q after normalization: %#v", label, normalized.Entities)
		}
	}
}

func TestNormalizeCandidatesRequiresExplicitUpdatesAndObsoletesEvidence(t *testing.T) {
	incidentID, operationsID, architectureID, oldOperationsID :=
		uuid.New(), uuid.New(), uuid.New(), uuid.New()
	relationChunkID := uuid.New()
	value := func(id uuid.UUID) json.RawMessage {
		raw, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": id})
		return raw
	}
	evidence := func(quotation string) []CandidateEvidence {
		return []CandidateEvidence{{
			ChunkID: uuid.New(), Quotation: quotation,
			CharStart: 0, CharEnd: len([]rune(quotation)),
		}}
	}
	candidates := &Candidates{
		SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: incidentID, TypeKey: "work", Label: "AG-INC-042"},
			{
				CandidateID: operationsID, TypeKey: "work", Label: "AG-OPS-2026",
				Aliases: []string{"Aurora Grid Operations Handbook"},
				Evidence: []CandidateEvidence{{
					ChunkID: relationChunkID, Quotation: "Aurora Grid Operations Handbook",
					CharStart: 48, CharEnd: 79,
				}},
			},
			{CandidateID: architectureID, TypeKey: "work", Label: "AG-ARCH-2026"},
			{CandidateID: oldOperationsID, TypeKey: "work", Label: "AG-OPS-2025"},
		},
		Claims: []ClaimCandidate{
			{
				CandidateID: uuid.New(),
				Subject:     CandidateSubject{CandidateID: &incidentID},
				PropertyKey: "updates", Value: value(operationsID),
				Evidence: evidence("AG-INC-042 updates AG-OPS-2026."),
			},
			{
				CandidateID: uuid.New(),
				Subject:     CandidateSubject{CandidateID: &operationsID},
				PropertyKey: "obsoletes", Value: value(oldOperationsID),
				Evidence: []CandidateEvidence{{
					ChunkID:   relationChunkID,
					Quotation: "It updates and obsoletes AG-OPS-2025.",
					CharStart: 275, CharEnd: 312,
				}},
			},
			{
				CandidateID: uuid.New(),
				Subject:     CandidateSubject{CandidateID: &operationsID},
				PropertyKey: "updates", Value: value(oldOperationsID),
				Evidence: []CandidateEvidence{{
					ChunkID:   relationChunkID,
					Quotation: "It updates and obsoletes AG-OPS-2025.",
					CharStart: 275, CharEnd: 312,
				}},
			},
			{
				CandidateID: uuid.New(),
				Subject:     CandidateSubject{CandidateID: &operationsID},
				PropertyKey: "updates", Value: value(architectureID),
				Evidence: evidence(
					"AG-OPS-2026 operationalizes the topology defined in AG-ARCH-2026.",
				),
			},
			{
				CandidateID: uuid.New(),
				Subject:     CandidateSubject{CandidateID: &incidentID},
				PropertyKey: "updates", Value: value(architectureID),
				Evidence: evidence(
					"AG-INC-042 updates AG-OPS-2026; AG-ARCH-2026 remains authoritative.",
				),
			},
		},
	}

	normalized := normalizeCandidatesForUse(candidates)
	if len(normalized.Claims) != 3 {
		t.Fatalf("unexpected normalized claims: %#v", normalized.Claims)
	}
	if normalized.Claims[0].PropertyKey != "updates" ||
		normalized.Claims[1].PropertyKey != "obsoletes" ||
		normalized.Claims[2].PropertyKey != "updates" {
		t.Fatalf("explicit work relations were not retained: %#v", normalized.Claims)
	}
}

func TestPronounWorkRelationRequiresUnambiguousPrecedingSubject(t *testing.T) {
	chunkID := uuid.New()
	subject := EntityCandidate{
		CandidateID: uuid.New(), TypeKey: "work", Label: "AG-OPS-2026",
		Evidence: []CandidateEvidence{{
			ChunkID: chunkID, Quotation: "AG-OPS-2026",
			CharStart: 20, CharEnd: 31,
		}},
	}
	value := EntityCandidate{
		CandidateID: uuid.New(), TypeKey: "work", Label: "AG-OPS-2025",
	}
	evidence := CandidateEvidence{
		ChunkID: chunkID, Quotation: "It updates and obsoletes AG-OPS-2025.",
		CharStart: 100, CharEnd: 137,
	}
	entities := map[uuid.UUID]EntityCandidate{
		subject.CandidateID: subject,
		value.CandidateID:   value,
	}
	if !claimEvidenceExplicitlyRelatesWorks(evidence, subject, value, "updates", entities) ||
		!claimEvidenceExplicitlyRelatesWorks(evidence, subject, value, "obsoletes", entities) {
		t.Fatal("unambiguous pronoun relation was not retained")
	}

	withoutContext := subject
	withoutContext.Evidence = nil
	entities[subject.CandidateID] = withoutContext
	if claimEvidenceExplicitlyRelatesWorks(evidence, withoutContext, value, "updates", entities) {
		t.Fatal("pronoun relation without subject context was retained")
	}

	other := EntityCandidate{
		CandidateID: uuid.New(), TypeKey: "work", Label: "AG-ARCH-2026",
		Evidence: []CandidateEvidence{{
			ChunkID: chunkID, Quotation: "AG-ARCH-2026",
			CharStart: 50, CharEnd: 62,
		}},
	}
	entities[subject.CandidateID] = subject
	entities[other.CandidateID] = other
	if claimEvidenceExplicitlyRelatesWorks(evidence, subject, value, "updates", entities) {
		t.Fatal("pronoun relation with an intervening work was retained")
	}
}

func TestSelectCandidatesForPlanPrefersExactLabelOverAlias(t *testing.T) {
	conceptID, workID, authorID := uuid.New(), uuid.New(), uuid.New()
	value, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": authorID})
	candidates := &Candidates{SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: workID, TypeKey: "work", Label: "RFC 6901", Aliases: []string{"JSON Pointer"}},
			{CandidateID: conceptID, TypeKey: "concept", Label: "JSON Pointer", Aliases: []string{}},
			{CandidateID: authorID, TypeKey: "person", Label: "Example Author", Aliases: []string{}},
		},
		Claims: []ClaimCandidate{{
			CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &workID},
			PropertyKey: "author", Value: value,
		}},
	}
	plan := &ImportPlan{Routes: []PageRoute{{Action: RouteCreate, Title: "JSON Pointer"}}}

	selected := selectCandidatesForPlan(candidates, plan)
	if len(selected.Entities) != 1 || selected.Entities[0].CandidateID != conceptID ||
		len(selected.Claims) != 0 {
		t.Fatalf("alias match competed with exact page subject: %#v", selected)
	}

	candidates.Entities[0].Label = "JSON Pointer"
	selected = selectCandidatesForPlan(candidates, plan)
	if len(selected.Entities) != 0 || len(selected.Claims) != 0 {
		t.Fatalf("ambiguous exact page subjects must require review: %#v", selected)
	}

	candidates.Entities[0].Label = "RFC 6901"
	candidates.Entities = []EntityCandidate{candidates.Entities[0], candidates.Entities[2]}
	selected = selectCandidatesForPlan(candidates, plan)
	if len(selected.Entities) != 2 || len(selected.Claims) != 1 {
		t.Fatalf("alias-only page subject did not retain its claim dependency: %#v", selected)
	}
}

func TestSelectCandidatesForPlanRetainsMentionedArticleEntities(t *testing.T) {
	articleID, conceptID, weakID, unusedID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	quote := "JSON Patch uses JSON Pointer paths to identify changed values."
	candidates := &Candidates{SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: articleID, TypeKey: "work", Label: "JSON Patch", Evidence: []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "JSON Patch"}}},
			{CandidateID: conceptID, TypeKey: "concept", Label: "JSON Pointer", Evidence: []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "JSON Pointer"}}},
			{CandidateID: weakID, TypeKey: "concept", Label: "JS", Evidence: []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "JS"}}},
			{CandidateID: unusedID, TypeKey: "concept", Label: "HTTP PATCH", Evidence: []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "HTTP PATCH"}}},
		},
	}
	plan := &ImportPlan{Routes: []PageRoute{{
		Action: RouteCreate, Title: "JSON Patch", Blocks: []PlannedBlock{{
			Text: quote, Evidence: []CandidateEvidence{{ChunkID: uuid.New(), Quotation: quote}},
		}},
	}}}

	selected := selectCandidatesForPlan(candidates, plan)
	ids := map[uuid.UUID]bool{}
	for _, candidate := range selected.Entities {
		ids[candidate.CandidateID] = true
	}
	if !ids[articleID] || !ids[conceptID] || ids[weakID] || ids[unusedID] {
		t.Fatalf("unexpected selected candidates: %#v", selected.Entities)
	}
}

func TestNormalizeCandidatesDropsSelfReferenceCreatedByIdentityMerge(t *testing.T) {
	shortID, fullID := uuid.New(), uuid.New()
	value, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": fullID})
	candidates := &Candidates{SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: shortID, TypeKey: "person", Label: "M. Jones", Aliases: []string{}},
			{CandidateID: fullID, TypeKey: "person", Label: "Michael B. Jones", Aliases: []string{}},
		},
		Claims: []ClaimCandidate{{
			CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &shortID},
			PropertyKey: "part_of", Value: value,
		}},
	}

	normalized := normalizeCandidatesForUse(candidates)
	if len(normalized.Entities) != 1 {
		t.Fatalf("equivalent identities were not consolidated: %#v", normalized.Entities)
	}
	if len(normalized.Claims) != 0 {
		t.Fatalf("identity merge created a retained self relation: %#v", normalized.Claims)
	}
}

func TestNormalizeCandidatesUsesIssuedByForWorkOrganizationRelation(t *testing.T) {
	workID, organizationID := uuid.New(), uuid.New()
	value, _ := json.Marshal(map[string]uuid.UUID{"entity_candidate_id": organizationID})
	candidates := &Candidates{SchemaVersion: 1, SourceVersionID: uuid.New(), QualityScore: 0.9,
		Entities: []EntityCandidate{
			{CandidateID: workID, TypeKey: "work", Label: "RFC 7523", Aliases: []string{}},
			{CandidateID: organizationID, TypeKey: "organization", Label: "IETF", Aliases: []string{}},
		},
		Claims: []ClaimCandidate{
			{CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &workID}, PropertyKey: "part_of", Value: value},
			{CandidateID: uuid.New(), Subject: CandidateSubject{CandidateID: &workID}, PropertyKey: "issued_by", Value: value},
		},
	}

	normalized := normalizeCandidatesForUse(candidates)
	if len(normalized.Claims) != 1 || normalized.Claims[0].PropertyKey != "issued_by" {
		t.Fatalf("work-to-organization relation was not normalized safely: %#v", normalized.Claims)
	}
}

func TestPassesExtractionQualityGateAcceptsOnlyStrongVerifiedSalvage(t *testing.T) {
	evidenceItem := []CandidateEvidence{{ChunkID: uuid.New(), Quotation: "verified", CharStart: 0, CharEnd: 8}}
	candidates := &Candidates{QualityScore: 0.52, Entities: []EntityCandidate{
		{Confidence: 0.9, Evidence: evidenceItem},
		{Confidence: 0.8, Evidence: evidenceItem},
	}}
	if !passesExtractionQualityGate(candidates, 0.7) {
		t.Fatal("strong evidence-verified salvage should pass")
	}
	candidates.QualityScore = 0.34
	if passesExtractionQualityGate(candidates, 0.7) {
		t.Fatal("aggregate quality below half the threshold must fail")
	}
	candidates.QualityScore = 0.52
	candidates.Entities[1].Confidence = 0.4
	if passesExtractionQualityGate(candidates, 0.7) {
		t.Fatal("low retained average confidence must fail")
	}
	candidates.Entities[1].Confidence = 0.8
	candidates.PromptInjectionDetected = true
	if passesExtractionQualityGate(candidates, 0.7) {
		t.Fatal("prompt injection must always fail")
	}
}

func TestTrustedPlanningCandidatesDropsWeakEnrichmentButRejectsInjection(t *testing.T) {
	sourceVersionID := uuid.New()
	weak := &Candidates{
		SchemaVersion: 1, SourceVersionID: sourceVersionID, QualityScore: 0.55,
		Entities: []EntityCandidate{{Confidence: 0.68}},
		Claims:   []ClaimCandidate{{Confidence: 0.69}},
	}
	trusted, err := trustedPlanningCandidates(weak, 0.7)
	if err != nil {
		t.Fatal(err)
	}
	if trusted == weak || trusted.SourceVersionID != sourceVersionID ||
		trusted.QualityScore != weak.QualityScore ||
		len(trusted.Entities) != 0 || len(trusted.Claims) != 0 {
		t.Fatalf("weak enrichment was not safely removed: %#v", trusted)
	}

	weak.PromptInjectionDetected = true
	if _, err := trustedPlanningCandidates(weak, 0.7); !errors.Is(err, ErrQualityGate) {
		t.Fatalf("prompt injection error=%v, want quality gate", err)
	}
}
