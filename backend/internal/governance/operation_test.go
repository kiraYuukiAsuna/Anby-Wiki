package governance

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ast"
)

func TestCreateEntityOperationRequiresPreallocatedEntityID(t *testing.T) {
	baseVersion := 0
	wikiID := uuid.New()
	payload, err := json.Marshal(map[string]any{
		"type_key": "concept", "canonical_key": "atomic-import",
		"labels": []map[string]any{{"language": "und", "label": "Atomic import", "is_primary": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	op := OperationV1{
		SchemaVersion: 1, OperationType: OpCreateEntity,
		Base:   OperationBase{StateVersion: &baseVersion},
		Target: OperationTarget{WikiID: &wikiID}, ExpectedHash: nil,
		Evidence: []OperationEvidence{},
		Risk:     OperationRisk{Level: RiskMedium, Reasons: []string{"review"}}, Payload: payload,
	}
	raw, _ := json.Marshal(op)
	if err := ValidateOperationJSON(raw); err == nil {
		t.Fatal("create_entity without a preallocated entity_id must be rejected")
	}

	entityID := uuid.New()
	op.Target.EntityID = &entityID
	raw, _ = json.Marshal(op)
	if err := ValidateOperationJSON(raw); err != nil {
		t.Fatalf("create_entity with stable target was rejected: %v", err)
	}
	params := operationParams(uuid.New(), &op)
	if params.TargetEntityID != nil {
		t.Fatal("planned create_entity ID must not populate the existing-entity FK index")
	}
	claimPayload := json.RawMessage(`{"property_key":"author","value":{"entity_id":"` + entityID.String() +
		`"},"origin_type":"import","citation_ids":[]}`)
	claim := OperationV1{
		SchemaVersion: 1, OperationType: OpCreateClaim,
		Base:     OperationBase{StateVersion: &baseVersion},
		Target:   OperationTarget{WikiID: &wikiID, EntityID: &entityID},
		Evidence: []OperationEvidence{}, Risk: OperationRisk{Level: RiskLow, Reasons: []string{"new"}},
		Payload: claimPayload,
	}
	if params := operationParams(uuid.New(), &claim); params.TargetEntityID != nil {
		t.Fatal("create_claim subject may be planned and must not populate the existing-entity FK index")
	}
}

func TestCreatePageOperationRequiresPreallocatedPageID(t *testing.T) {
	baseVersion := 0
	wikiID, namespaceID := uuid.New(), uuid.New()
	payload := json.RawMessage(`{"title":"Atomic page","language":"zh-Hans","content_model":"block-v1","initial_ast":{"type":"document","schema_version":1,"children":[]},"summary":"import"}`)
	op := OperationV1{
		SchemaVersion: 1, OperationType: OpCreatePage,
		Base:     OperationBase{StateVersion: &baseVersion},
		Target:   OperationTarget{WikiID: &wikiID, NamespaceID: &namespaceID},
		Evidence: []OperationEvidence{}, Risk: OperationRisk{Level: RiskMedium, Reasons: []string{"review"}},
		Payload: payload,
	}
	raw, _ := json.Marshal(op)
	if err := ValidateOperationJSON(raw); err == nil {
		t.Fatal("create_page without a preallocated page_id must be rejected")
	}

	pageID := uuid.New()
	op.Target.PageID = &pageID
	raw, _ = json.Marshal(op)
	if err := ValidateOperationJSON(raw); err != nil {
		t.Fatalf("create_page with stable target was rejected: %v", err)
	}
	if params := operationParams(uuid.New(), &op); params.TargetPageID != nil {
		t.Fatal("planned create_page ID must not populate the existing-page FK index")
	}
}

func TestSetPageEntityBindingOperationRequiresPrimaryRoleAndLanguage(t *testing.T) {
	baseVersion := 0
	wikiID, pageID, entityID := uuid.New(), uuid.New(), uuid.New()
	op := OperationV1{
		SchemaVersion: 1, OperationType: OpSetPageEntityBinding,
		Base: OperationBase{StateVersion: &baseVersion},
		Target: OperationTarget{
			WikiID: &wikiID, PageID: &pageID, EntityID: &entityID,
		},
		Evidence: []OperationEvidence{},
		Risk:     OperationRisk{Level: RiskMedium, Reasons: []string{"reviewed primary subject"}},
		Payload:  json.RawMessage(`{"role":"primary","language":"zh-Hans"}`),
	}
	raw, _ := json.Marshal(op)
	if err := ValidateOperationJSON(raw); err != nil {
		t.Fatalf("valid page binding was rejected: %v", err)
	}

	op.Payload = json.RawMessage(`{"role":"mentioned","language":"zh-Hans"}`)
	raw, _ = json.Marshal(op)
	if err := ValidateOperationJSON(raw); err == nil {
		t.Fatal("non-primary binding must be rejected by the frozen operation schema")
	}
	op.Payload = json.RawMessage(`{"role":"primary"}`)
	raw, _ = json.Marshal(op)
	if err := ValidateOperationJSON(raw); err == nil {
		t.Fatal("binding without language must be rejected")
	}
}

func TestLinkPageTranslationOperationValidationAndTargetIndexing(t *testing.T) {
	baseVersion := 0
	wikiID, sourcePageID, targetPageID := uuid.New(), uuid.New(), uuid.New()
	op := OperationV1{
		SchemaVersion: 1, OperationType: OpLinkPageTranslation,
		Base:     OperationBase{StateVersion: &baseVersion},
		Target:   OperationTarget{WikiID: &wikiID, PageID: &sourcePageID},
		Evidence: []OperationEvidence{},
		Risk:     OperationRisk{Level: RiskMedium, Reasons: []string{"bilingual pair"}},
		Payload:  json.RawMessage(`{"target_page_id":"` + targetPageID.String() + `"}`),
	}
	raw, _ := json.Marshal(op)
	if err := ValidateOperationJSON(raw); err != nil {
		t.Fatalf("valid link_page_translation was rejected: %v", err)
	}
	if params := operationParams(uuid.New(), &op); params.TargetPageID != nil {
		t.Fatal("planned link_page_translation source page ID must not populate existing-page FK index")
	}

	op.Payload = json.RawMessage(`{}`)
	raw, _ = json.Marshal(op)
	if err := ValidateOperationJSON(raw); err == nil {
		t.Fatal("link_page_translation without target_page_id must be rejected")
	}
	op.Payload = json.RawMessage(`{"target_page_id":"` + targetPageID.String() + `","extra":"nope"}`)
	raw, _ = json.Marshal(op)
	if err := ValidateOperationJSON(raw); err == nil {
		t.Fatal("link_page_translation with unknown payload field must be rejected")
	}
}

func TestPagePatchEngineBatchApplyPreservesInputAndValidatesOnce(t *testing.T) {
	pageID := uuid.New()
	entityID := uuid.New()
	blockID := uuid.NewString()
	engine := NewPagePatchEngine()
	base := ast.NewDocument()
	insertPayload := json.RawMessage(`{"index":0,"block":{"id":"` + blockID + `","type":"paragraph","content":[{"type":"text","text":"lead"}]}}`)
	refPayload := json.RawMessage(`{"index":1,"display_text":"Anby"}`)

	out, err := engine.Apply(base, pageID, []OperationV1{
		{OperationType: OpInsertBlock, Target: OperationTarget{PageID: &pageID}, Payload: insertPayload},
		{OperationType: OpInsertEntityReference, Target: OperationTarget{PageID: &pageID, BlockID: &blockID, EntityID: &entityID}, Payload: refPayload},
	})
	if err != nil {
		t.Fatalf("batch apply failed: %v", err)
	}
	if len(base.Children) != 0 || len(out.Children) != 1 {
		t.Fatalf("unexpected children counts: base=%d out=%d", len(base.Children), len(out.Children))
	}
	nodes, err := out.Children[0].InlineContent()
	if err != nil || len(nodes) != 2 || nodes[1].EntityID != entityID.String() {
		t.Fatalf("unexpected inline content: %+v err=%v", nodes, err)
	}
}
