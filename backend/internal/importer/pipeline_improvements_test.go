package importer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/backend/internal/platform/id"
)

func TestParentheticalAliasesAndExtendedProperties(t *testing.T) {
	sourceVersionID, chunkID := uuid.New(), uuid.New()
	characterID, factionID, softwareID := uuid.New(), uuid.New(), uuid.New()
	text := "Anby Demara (安比·德玛拉) is a tactical agent of Cunning Hares (狡兔屋). AnbyOS v2.4 is written in Go under MIT at https://example.com/anbyos."
	chunks := []evidence.SourceChunk{{
		ID: chunkID, SourceVersionID: sourceVersionID,
		TextContent: text, LocatorJSON: json.RawMessage(`{}`),
	}}
	rawPayload := map[string]any{
		"schema_version":            1,
		"source_version_id":         sourceVersionID,
		"quality_score":             0.92,
		"prompt_injection_detected": false,
		"entities": []map[string]any{
			{
				"candidate_id": characterID, "type_key": "character",
				"label": "Anby Demara (安比·德玛拉)", "description": "狡兔屋战术代理人",
				"aliases": []string{}, "confidence": 0.95,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "Anby Demara (安比·德玛拉) is a tactical agent",
					"char_start": 0, "char_end": 40,
				}},
			},
			{
				"candidate_id": factionID, "type_key": "organization",
				"label": "Cunning Hares (狡兔屋)", "aliases": []string{}, "confidence": 0.93,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "Cunning Hares (狡兔屋)",
					"char_start": 44, "char_end": 63,
				}},
			},
			{
				"candidate_id": softwareID, "type_key": "software",
				"label": "AnbyOS (2025)", "aliases": []string{}, "confidence": 0.90,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "AnbyOS v2.4 is written in Go under MIT at https://example.com/anbyos.",
					"char_start": 65, "char_end": len([]rune(text)),
				}},
			},
		},
		"claims": []map[string]any{
			{
				"candidate_id": uuid.New(), "subject": map[string]any{"candidate_id": characterID},
				"property_key": "affiliated_with", "value": map[string]any{"entity_candidate_id": factionID},
				"confidence": 0.94,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "Anby Demara (安比·德玛拉) is a tactical agent of Cunning Hares (狡兔屋).",
					"char_start": 0, "char_end": 64,
				}},
			},
			{
				"candidate_id": uuid.New(), "subject": map[string]any{"candidate_id": characterID},
				"property_key": "role_or_occupation", "value": map[string]any{"string": "tactical agent"},
				"confidence": 0.91,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "is a tactical agent",
					"char_start": 21, "char_end": 40,
				}},
			},
			{
				"candidate_id": uuid.New(), "subject": map[string]any{"candidate_id": softwareID},
				"property_key": "programming_language", "value": map[string]any{"string": "Go"},
				"confidence": 0.92,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "AnbyOS v2.4 is written in Go",
					"char_start": 65, "char_end": 93,
				}},
			},
			{
				"candidate_id": uuid.New(), "subject": map[string]any{"candidate_id": softwareID},
				"property_key": "official_url", "value": map[string]any{"string": "not-a-valid-url"},
				"confidence": 0.80,
				"evidence": []map[string]any{{
					"chunk_id": chunkID, "quotation": "https://example.com/anbyos",
					"char_start": 107, "char_end": 133,
				}},
			},
		},
	}
	raw, _ := json.Marshal(rawPayload)
	validated, _, err := ValidateCandidatesFromChunks(raw, sourceVersionID, chunks)
	if err != nil {
		t.Fatal(err)
	}
	normalized := normalizeCandidatesForUse(validated)
	if len(normalized.Entities) != 3 {
		t.Fatalf("entities=%d, want 3", len(normalized.Entities))
	}
	// Parenthetical bilingual alias should be extracted, while pure year "(2025)" should not become an alias.
	anbyNames := entityCandidateNames(normalized.Entities[0])
	if !anbyNames["anby demara"] || !anbyNames["安比 德玛拉"] {
		t.Fatalf("expected parenthetical bilingual aliases, got %#v", normalized.Entities[0].Aliases)
	}
	osNames := entityCandidateNames(normalized.Entities[2])
	if !osNames["anbyos"] || osNames["2025"] {
		t.Fatalf("year qualifier became an alias: %#v", normalized.Entities[2].Aliases)
	}
	// Invalid official_url must be dropped while valid new properties are retained.
	if len(normalized.Claims) != 3 {
		t.Fatalf("claims=%d, want 3 valid claims: %#v", len(normalized.Claims), normalized.Claims)
	}

	// Prose-grounded secondary entity (AnbyOS) is retained by selectCandidatesForPlan,
	// and newEntityOperation populates localized language + description.
	plan := &ImportPlan{
		Profile: SourceProfile{
			Language: "zh-Hans",
			Subjects: []SourceSubject{
				{Title: "Anby Demara", Kind: "character", Summary: "新艾利都狡兔屋代理人"},
				{Title: "AnbyOS", Kind: "software", Summary: "轻量战术系统"},
			},
		},
		Routes: []PageRoute{{
			Action: RouteCreate, Title: "Anby Demara",
			Blocks: []PlannedBlock{{
				Type: string(ast.BlockParagraph), Mode: BlockAppend,
				Text: "Anby Demara belongs to Cunning Hares and uses AnbyOS.",
			}},
		}},
	}
	selected := selectCandidatesForPlan(normalized, plan)
	if len(selected.Entities) != 3 || len(selected.Claims) != 3 {
		t.Fatalf("prose-grounded co-subjects were dropped: entities=%d claims=%d", len(selected.Entities), len(selected.Claims))
	}
	op, err := newEntityOperation(
		ComposeParams{WikiID: uuid.New(), Plan: plan},
		selected.Entities[0], uuid.New(),
	)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Labels []struct {
			Language    string `json:"language"`
			Label       string `json:"label"`
			Description string `json:"description"`
			IsPrimary   bool   `json:"is_primary"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(op.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Labels) == 0 || payload.Labels[0].Language != "zh-Hans" ||
		payload.Labels[0].Description != "狡兔屋战术代理人" {
		t.Fatalf("unexpected entity labels payload: %#v", payload.Labels)
	}
}

func TestSiblingLinksAndInlineRichPageReferences(t *testing.T) {
	chunkID := uuid.New()
	ev := []CandidateEvidence{{ChunkID: chunkID, Quotation: "evidence", CharStart: 0, CharEnd: 8}}
	routes := ensureSiblingPlanLinks([]PageRoute{
		{
			Action: RouteCreate, Title: "OAuth 2.0", Confidence: 0.9,
			Blocks: []PlannedBlock{{
				Type: string(ast.BlockParagraph), Mode: BlockAppend,
				Text: "OAuth 2.0 relies on JSON Web Token assertions.", Evidence: ev,
			}},
		},
		{
			Action: RouteCreate, Title: "JSON Web Token", Confidence: 0.9,
			Blocks: []PlannedBlock{{
				Type: string(ast.BlockParagraph), Mode: BlockAppend,
				Text: "A compact token format.", Evidence: ev,
			}},
		},
	})
	routes = normalizePlanLinks(mergePageRoutes(routes))
	if linkedPageRouteCount(routes) != 2 {
		t.Fatalf("expected bidirectional sibling link routes, got %#v", routes)
	}

	composer := &ProposalComposer{ids: id.NewGenerator()}
	oauthPageID, jwtPageID, ietfEntityID := uuid.New(), uuid.New(), uuid.New()
	ctx := newInlineCompileContext(
		oauthPageID,
		[]pageReferenceTarget{
			{PageID: oauthPageID, Label: "OAuth 2.0"},
			{PageID: jwtPageID, Label: "JSON Web Token"},
		},
		[]entityReferenceTarget{
			{EntityID: ietfEntityID, Label: "IETF"},
		},
		nil, nil,
	)
	block, err := composer.compilePlannedBlockWithContext(PlannedBlock{
		Type: string(ast.BlockParagraph), Mode: BlockAppend,
		Text: "**OAuth 2.0** uses JSON Web Token (`alg=RS256`) standardized by IETF in $O(1)$ verification; license fee is $10 to $20.",
	}, nil, ctx)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := block.InlineContent()
	if err != nil {
		t.Fatal(err)
	}
	var sawBoldSelf, sawPageRef, sawInlineCode, sawEntityRef, sawInlineMath bool
	for _, n := range nodes {
		switch n.Type {
		case ast.InlineText:
			if n.Text == "OAuth 2.0" && len(n.Marks) == 1 && n.Marks[0] == ast.MarkBold {
				sawBoldSelf = true
			}
		case ast.InlinePageReference:
			if n.TargetPageID == jwtPageID.String() && n.DisplayText == "JSON Web Token" {
				sawPageRef = true
			}
			if n.TargetPageID == oauthPageID.String() {
				t.Fatalf("page must not self-link via page_reference: %#v", n)
			}
		case ast.InlineCode:
			if n.Text == "alg=RS256" {
				sawInlineCode = true
			}
		case ast.InlineEntityReference:
			if n.EntityID == ietfEntityID.String() {
				sawEntityRef = true
			}
		case ast.InlineMath:
			if n.Expression == "O(1)" {
				sawInlineMath = true
			}
			if n.Expression == "10 to " {
				t.Fatalf("currency range was misparsed as math: %#v", n)
			}
		}
	}
	if !sawBoldSelf || !sawPageRef || !sawInlineCode || !sawEntityRef || !sawInlineMath {
		t.Fatalf("missing expected rich inline nodes: bold=%v page=%v code=%v entity=%v math=%v nodes=%#v",
			sawBoldSelf, sawPageRef, sawInlineCode, sawEntityRef, sawInlineMath, nodes)
	}

	// Second paragraph in the same page should not repeat the same page_reference or entity_reference.
	secondBlock, err := composer.compilePlannedBlockWithContext(PlannedBlock{
		Type: string(ast.BlockParagraph), Mode: BlockAppend,
		Text: "JSON Web Token and IETF appear again.",
	}, nil, ctx)
	if err != nil {
		t.Fatal(err)
	}
	secondNodes, err := secondBlock.InlineContent()
	if err != nil {
		t.Fatal(err)
	}
	if len(secondNodes) != 1 || secondNodes[0].Type != ast.InlineText {
		t.Fatalf("expected repeated mentions in same page to stay plain text, got %#v", secondNodes)
	}

	// See also deduplicates targets already linked inline in body prose.
	related, err := composer.compileRelatedPagesBlocks("en", oauthPageID, []relatedPageTarget{
		{PageID: jwtPageID, Title: "JSON Web Token"},
	}, ctx.usedPages)
	if err != nil {
		t.Fatal(err)
	}
	if len(related) != 0 {
		t.Fatalf("inline-linked page was duplicated in See also: %#v", related)
	}
}

func TestMultiRouteStructuredRecoveryAndStructuredFidelityRepairs(t *testing.T) {
	sourceVersionID := uuid.New()
	chunkA1, chunkA2, chunkB1 := uuid.New(), uuid.New(), uuid.New()
	chunks := []evidence.SourceChunk{
		{ID: chunkA1, SourceVersionID: sourceVersionID, TextContent: "Alpha protocol overview.", LocatorJSON: json.RawMessage(`{}`)},
		{
			ID: chunkA2, SourceVersionID: sourceVersionID,
			TextContent: "Field | Type\nid | uuid",
			ContentJSON: sourceBlockHintJSON(sourceBlockHint{
				BlockType: "table", HasColumnHeader: true,
				Rows: [][]string{{"Field", "Type"}, {"id", "uuid"}},
			}),
			LocatorJSON: json.RawMessage(`{}`),
		},
		{ID: chunkB1, SourceVersionID: sourceVersionID, TextContent: "Beta service lifecycle.", LocatorJSON: json.RawMessage(`{}`)},
	}
	plan := &ImportPlan{
		SchemaVersion: 1, SourceVersionID: sourceVersionID,
		Profile: SourceProfile{Title: "Spec", Language: "en", Useful: true},
		Routes: []PageRoute{
			{
				Action: RouteCreate, Title: "Alpha Protocol", Confidence: 0.9,
				Blocks: []PlannedBlock{{
					Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Alpha protocol overview.",
					Evidence: []CandidateEvidence{{ChunkID: chunkA1, Quotation: "Alpha protocol overview.", CharStart: 0, CharEnd: 24}},
				}},
			},
			{
				Action: RouteCreate, Title: "Beta Service", Confidence: 0.9,
				Blocks: []PlannedBlock{{
					Type: string(ast.BlockParagraph), Mode: BlockAppend, Text: "Beta service lifecycle.",
					Evidence: []CandidateEvidence{{ChunkID: chunkB1, Quotation: "Beta service lifecycle.", CharStart: 0, CharEnd: 23}},
				}},
			},
		},
	}
	if added := ensurePlanStructuredBlocks(plan, chunks); added != 1 {
		t.Fatalf("added=%d, want 1 structured table restored in multi-route plan", added)
	}
	if len(plan.Routes[0].Blocks) != 2 || plan.Routes[0].Blocks[1].Type != string(ast.BlockTable) {
		t.Fatalf("table was not attached to Alpha route: %#v", plan.Routes[0].Blocks)
	}
	if len(plan.Routes[1].Blocks) != 1 {
		t.Fatalf("Beta route should remain untouched: %#v", plan.Routes[1].Blocks)
	}

	// Fidelity audit accepts structured callout and bullet_list repairs.
	auditRaw, _ := json.Marshal(map[string]any{
		"complete":        false,
		"coverage_before": 0.75,
		"coverage_after":  0.95,
		"missing_blocks": []map[string]any{
			{
				"route_index":   1,
				"after_heading": "",
				"type":          "callout",
				"kind":          "warning",
				"text":          "Beta service MUST NOT run without TLS.",
				"evidence": []map[string]any{{
					"chunk_id": chunkB1, "quotation": "Beta service lifecycle.",
				}},
			},
		},
	})
	audit, err := ValidatePlanFidelityAudit(auditRaw, sourceVersionID, chunks, plan)
	if err != nil {
		t.Fatal(err)
	}
	if applied := applyPlanFidelityAudits(plan, []*PlanFidelityAudit{audit}); applied != 1 {
		t.Fatalf("applied=%d, want 1", applied)
	}
	if plan.Routes[1].Blocks[1].Type != string(ast.BlockCallout) ||
		plan.Routes[1].Blocks[1].Kind != string(ast.CalloutWarning) {
		t.Fatalf("structured fidelity callout was not applied: %#v", plan.Routes[1].Blocks)
	}

	// Empty infobox is suppressed when primary entity has 0 claims.
	composer := &ProposalComposer{ids: id.NewGenerator()}
	entityID := uuid.New()
	if composer.shouldRenderArticleInfobox(context.Background(), ComposeParams{}, entityID) {
		t.Fatal("infobox should be suppressed when entity has no planned or published claims")
	}
	if !composer.shouldRenderArticleInfobox(context.Background(), ComposeParams{
		Decisions: []ClaimDecision{{SubjectEntityID: entityID, Outcome: ClaimNew}},
	}, entityID) {
		t.Fatal("infobox should render when primary entity has planned claims")
	}
}

func TestSchemaMigrationsRoundTripWithExtendedProperties(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = os.Getenv("DATABASE_URL")
	}
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL or DATABASE_URL for isolated schema up/down/up verification")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer conn.Close(ctx)

	schemaName := "mig_verify_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	schemaSQL := pgx.Identifier{schemaName}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schemaSQL); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(ctx, "SET search_path TO public")
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+schemaSQL+" CASCADE"); err != nil {
			t.Errorf("drop isolated schema: %v", err)
		}
	}()
	if _, err := conn.Exec(ctx, "SET search_path TO "+schemaSQL+",public"); err != nil {
		t.Fatal(err)
	}

	upFiles, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(upFiles) == 0 {
		t.Fatal("no up migrations found")
	}
	slices.Sort(upFiles)
	applyAllUp := func() {
		t.Helper()
		for _, upPath := range upFiles {
			sqlBytes, err := os.ReadFile(upPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(ctx, string(sqlBytes), pgx.QueryExecModeSimpleProtocol); err != nil {
				t.Fatalf("up %s failed: %v", filepath.Base(upPath), err)
			}
		}
	}

	applyAllUp()
	var propCount int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM property").Scan(&propCount); err != nil {
		t.Fatal(err)
	}
	if propCount < 26 {
		t.Fatalf("property count=%d, want >= 26", propCount)
	}

	for idx := len(upFiles) - 1; idx >= 0; idx-- {
		downPath := strings.TrimSuffix(upFiles[idx], ".up.sql") + ".down.sql"
		sqlBytes, err := os.ReadFile(downPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sqlBytes), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("down %s failed: %v", filepath.Base(downPath), err)
		}
	}
	var remainingTables int
	if err := conn.QueryRow(ctx,
		"SELECT count(*) FROM information_schema.tables WHERE table_schema = $1", schemaName,
	).Scan(&remainingTables); err != nil {
		t.Fatal(err)
	}
	if remainingTables != 0 {
		t.Fatalf("remaining tables after full down=%d, want 0", remainingTables)
	}

	applyAllUp()
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM property").Scan(&propCount); err != nil {
		t.Fatal(err)
	}
	if propCount < 26 {
		t.Fatalf("second up property count=%d, want >= 26", propCount)
	}
}
