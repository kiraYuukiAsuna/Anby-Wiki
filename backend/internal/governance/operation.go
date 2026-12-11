package governance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/anby/wiki/contracts"
)

const (
	OperationSchemaURL = "https://anby.wiki/schemas/proposal-operation/v1/operation.schema.json"
	OperationVersion   = 1

	OpCreatePage                 = "create_page"
	OpRenamePage                 = "rename_page"
	OpCreateRedirect             = "create_redirect"
	OpInsertBlock                = "insert_block"
	OpDeleteBlock                = "delete_block"
	OpMoveBlock                  = "move_block"
	OpReplaceBlock               = "replace_block"
	OpInsertPageReference        = "insert_page_reference"
	OpRetargetPageReference      = "retarget_page_reference"
	OpInsertEntityReference      = "insert_entity_reference"
	OpRetargetEntityReference    = "retarget_entity_reference"
	OpInsertClaimReference       = "insert_claim_reference"
	OpRetargetClaimReference     = "retarget_claim_reference"
	OpInsertCitationReference    = "insert_citation_reference"
	OpRetargetCitationReference  = "retarget_citation_reference"
	OpRetargetExternalLink       = "retarget_external_link"
	OpCreateEntity               = "create_entity"
	OpMergeEntity                = "merge_entity"
	OpCreateClaim                = "create_claim"
	OpSupersedeClaim             = "supersede_claim"
	OpAddClaimSource             = "add_claim_source"
	OpSetPageEntityBinding       = "set_page_entity_binding"
	OpLinkPageTranslation        = "link_page_translation"
	OpAddCollectionMembership    = "add_collection_membership"
	OpRemoveCollectionMembership = "remove_collection_membership"
)

var compiledOperationSchema = mustCompileOperationSchema()

type OperationBase struct {
	RevisionID   *uuid.UUID `json:"revision_id,omitempty"`
	StateVersion *int       `json:"state_version,omitempty"`
}

// OperationTarget 是所有 v1 操作稳定目标字段的并集；具体必填组合由 JSON Schema
// 的 discriminator 分支约束。
type OperationTarget struct {
	WikiID             *uuid.UUID `json:"wiki_id,omitempty"`
	NamespaceID        *uuid.UUID `json:"namespace_id,omitempty"`
	PageID             *uuid.UUID `json:"page_id,omitempty"`
	BlockID            *string    `json:"block_id,omitempty"`
	NodeID             *string    `json:"node_id,omitempty"`
	EntityID           *uuid.UUID `json:"entity_id,omitempty"`
	CollectionID       *uuid.UUID `json:"collection_id,omitempty"`
	ClaimID            *uuid.UUID `json:"claim_id,omitempty"`
	CitationID         *uuid.UUID `json:"citation_id,omitempty"`
	ExternalResourceID *uuid.UUID `json:"external_resource_id,omitempty"`
}

type OperationEvidence struct {
	CitationID    *uuid.UUID `json:"citation_id,omitempty"`
	SourceChunkID *uuid.UUID `json:"source_chunk_id,omitempty"`
	Note          string     `json:"note,omitempty"`
}

type OperationRisk struct {
	Level   string   `json:"level"`
	Reasons []string `json:"reasons"`
}

// OperationV1 是语言绑定。Payload 保持 JSON object，由每种 Operation 的 Patch
// Engine 解码成自己的强类型参数；ParseOperationV1 先执行权威 Schema 校验。
type OperationV1 struct {
	SchemaVersion int                 `json:"schema_version"`
	OperationType string              `json:"operation_type"`
	Base          OperationBase       `json:"base"`
	Target        OperationTarget     `json:"target"`
	ExpectedHash  *string             `json:"expected_hash"`
	Evidence      []OperationEvidence `json:"evidence"`
	Risk          OperationRisk       `json:"risk"`
	Payload       json.RawMessage     `json:"payload"`
}

func mustCompileOperationSchema() *jsonschema.Schema {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(contracts.ProposalOperationSchemaJSON))
	if err != nil {
		panic(fmt.Sprintf("governance: 解析 Operation Schema 失败: %v", err))
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(OperationSchemaURL, doc); err != nil {
		panic(fmt.Sprintf("governance: 注册 Operation Schema 失败: %v", err))
	}
	sch, err := c.Compile(OperationSchemaURL)
	if err != nil {
		panic(fmt.Sprintf("governance: 编译 Operation Schema 失败: %v", err))
	}
	return sch
}

func ValidateOperationJSON(raw []byte) error {
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("%w: JSON 解码失败: %v", ErrInvalidOperation, err)
	}
	if err := compiledOperationSchema.Validate(instance); err != nil {
		return fmt.Errorf("%w: Schema 校验失败: %v", ErrInvalidOperation, err)
	}
	return nil
}

func ParseOperationV1(raw []byte) (*OperationV1, error) {
	if err := ValidateOperationJSON(raw); err != nil {
		return nil, err
	}
	var op OperationV1
	if err := json.Unmarshal(raw, &op); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOperation, err)
	}
	return &op, nil
}

// AddOperationV1 校验权威契约后，把 envelope 各字段无损拆入 proposal_operation。
func (s *Service) AddOperationV1(ctx context.Context, proposalID uuid.UUID, raw []byte) (*OperationRecord, error) {
	return s.addOperationV1(ctx, proposalID, nil, raw)
}

// AddOperationV1As 是用户请求使用的所有者绑定版本。
func (s *Service) AddOperationV1As(
	ctx context.Context,
	proposalID, actorID uuid.UUID,
	raw []byte,
) (*OperationRecord, error) {
	if actorID == uuid.Nil {
		return nil, ErrInvalidActor
	}
	return s.addOperationV1(ctx, proposalID, &actorID, raw)
}

func (s *Service) addOperationV1(
	ctx context.Context,
	proposalID uuid.UUID,
	actorID *uuid.UUID,
	raw []byte,
) (*OperationRecord, error) {
	params, targetWikiID, err := parseOperationParamsV1(proposalID, raw)
	if err != nil {
		return nil, err
	}
	operations, err := s.addValidatedOperations(ctx, []AddOperationParams{params}, []*uuid.UUID{targetWikiID}, actorID, false)
	if err != nil {
		return nil, err
	}
	return &operations[0], nil
}

// AddOperationsV1 validates the complete frozen operation set before writing
// it and then appends every operation in one transaction.
func (s *Service) AddOperationsV1(
	ctx context.Context,
	proposalID uuid.UUID,
	rawOperations [][]byte,
) ([]OperationRecord, error) {
	if proposalID == uuid.Nil || len(rawOperations) == 0 {
		return nil, ErrInvalidOperation
	}
	params := make([]AddOperationParams, len(rawOperations))
	targetWikiIDs := make([]*uuid.UUID, len(rawOperations))
	for index := range rawOperations {
		p, targetWikiID, err := parseOperationParamsV1(proposalID, rawOperations[index])
		if err != nil {
			return nil, err
		}
		params[index] = p
		targetWikiIDs[index] = targetWikiID
	}
	return s.addValidatedOperations(ctx, params, targetWikiIDs, nil, true)
}

func parseOperationParamsV1(proposalID uuid.UUID, raw []byte) (AddOperationParams, *uuid.UUID, error) {
	if proposalID == uuid.Nil {
		return AddOperationParams{}, nil, ErrInvalidOperation
	}
	if err := ValidateOperationJSON(raw); err != nil {
		return AddOperationParams{}, nil, err
	}
	var env struct {
		SchemaVersion int             `json:"schema_version"`
		OperationType string          `json:"operation_type"`
		Base          json.RawMessage `json:"base"`
		Target        json.RawMessage `json:"target"`
		ExpectedHash  *string         `json:"expected_hash"`
		Evidence      json.RawMessage `json:"evidence"`
		Risk          json.RawMessage `json:"risk"`
		Payload       json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return AddOperationParams{}, nil, fmt.Errorf("%w: %v", ErrInvalidOperation, err)
	}
	var target OperationTarget
	if err := json.Unmarshal(env.Target, &target); err != nil {
		return AddOperationParams{}, nil, fmt.Errorf("%w: %v", ErrInvalidOperation, err)
	}
	indexedEntityID, indexedPageID := indexedOperationTargets(env.OperationType, &target)
	return AddOperationParams{
		ProposalID: proposalID, SchemaVersion: env.SchemaVersion, OperationType: env.OperationType,
		TargetPageID: indexedPageID, TargetBlockID: target.BlockID,
		TargetNodeID: target.NodeID, TargetEntityID: indexedEntityID,
		TargetClaimID: target.ClaimID, ExpectedHash: env.ExpectedHash,
		Target: env.Target, Base: env.Base, Evidence: env.Evidence, Risk: env.Risk, Payload: env.Payload,
	}, target.WikiID, nil
}

func indexedOperationTargets(operationType string, target *OperationTarget) (*uuid.UUID, *uuid.UUID) {
	// target_entity_id is an indexed FK for an already authoritative Entity.
	// CreateEntity and CreateClaim may target a preallocated UUID that does not
	// exist until Apply commits the ChangeBatch, so their stable IDs are frozen
	// only in target_json.
	indexedEntityID := target.EntityID
	if operationType == OpCreateEntity || operationType == OpCreateClaim ||
		operationType == OpSetPageEntityBinding {
		indexedEntityID = nil
	}
	indexedPageID := target.PageID
	if operationType == OpCreatePage || operationType == OpSetPageEntityBinding ||
		operationType == OpLinkPageTranslation ||
		isCollectionOperation(operationType) {
		// The preallocated Page does not exist until Apply commits.
		indexedPageID = nil
	}
	return indexedEntityID, indexedPageID
}

func operationParams(proposalID uuid.UUID, op *OperationV1) AddOperationParams {
	base, _ := json.Marshal(op.Base)
	target, _ := json.Marshal(op.Target)
	evidence, _ := json.Marshal(op.Evidence)
	risk, _ := json.Marshal(op.Risk)
	indexedEntityID, indexedPageID := indexedOperationTargets(op.OperationType, &op.Target)
	return AddOperationParams{
		ProposalID: proposalID, SchemaVersion: op.SchemaVersion, OperationType: op.OperationType,
		TargetPageID: indexedPageID, TargetBlockID: op.Target.BlockID,
		TargetNodeID: op.Target.NodeID, TargetEntityID: indexedEntityID,
		TargetClaimID: op.Target.ClaimID, ExpectedHash: op.ExpectedHash,
		Target: target, Base: base, Evidence: evidence, Risk: risk, Payload: op.Payload,
	}
}
