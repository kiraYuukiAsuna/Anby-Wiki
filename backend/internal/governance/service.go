package governance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	authdomain "github.com/anby/wiki/backend/internal/auth"
	"github.com/anby/wiki/backend/internal/platform/db"
	"github.com/anby/wiki/backend/internal/platform/id"
)

type Service struct {
	repo *Repository
	txm  *db.TxManager
	ids  *id.Generator
}

const (
	DefaultProposalPageSize = 20
	MaxProposalPageSize     = 100
)

func NewService(repo *Repository, txm *db.TxManager, ids *id.Generator) *Service {
	return &Service{repo: repo, txm: txm, ids: ids}
}

// ListOwnedProposals 返回当前 Actor 创建的全部提案，供工作台恢复历史任务。
func (s *Service) ListOwnedProposals(
	ctx context.Context,
	wikiID, actorID uuid.UUID,
	status, targetType, cursor string,
	limit int,
) (*ProposalPage, error) {
	if wikiID == uuid.Nil || actorID == uuid.Nil {
		return nil, ErrInvalidActor
	}
	if err := s.checkProposalActor(ctx, nil, actorID); err != nil {
		return nil, err
	}
	status = strings.TrimSpace(status)
	if status != "" && !validProposalStatus(status) {
		return nil, ErrInvalidProposalStatus
	}
	targetType = strings.TrimSpace(targetType)
	if targetType != "" && !validTargets[targetType] {
		return nil, ErrInvalidProposal
	}
	if limit <= 0 {
		limit = DefaultProposalPageSize
	}
	if limit > MaxProposalPageSize {
		limit = MaxProposalPageSize
	}
	return s.repo.ListOwnedProposals(
		ctx, wikiID, actorID, status, targetType, cursor, limit,
	)
}

// ListPendingApplyProposals returns approved proposals for one Wiki after the
// caller has passed ActionApply authorization. It is a read-only work queue;
// applying an item still goes exclusively through ApplyService.Apply.
func (s *Service) ListPendingApplyProposals(
	ctx context.Context, wikiID uuid.UUID, cursor string, limit int,
) (*ProposalPage, error) {
	if wikiID == uuid.Nil {
		return nil, ErrInvalidProposal
	}
	if limit <= 0 {
		limit = DefaultProposalPageSize
	}
	if limit > MaxProposalPageSize {
		limit = MaxProposalPageSize
	}
	return s.repo.ListPendingApplyProposals(ctx, wikiID, cursor, limit)
}

func validProposalStatus(status string) bool {
	switch status {
	case ProposalDraft, ProposalSubmitted, ProposalInReview, ProposalApproved,
		ProposalRejected, ProposalConflicted, ProposalApplying, ProposalApplied,
		ProposalFailed, ProposalRolledBack:
		return true
	default:
		return false
	}
}

// CreateProposal 允许 active human/bot/ai/import/system 创建提案；anonymous 不允许。
// 此入口只写治理草稿，不触碰 Revision、Claim 或 Projection。
func (s *Service) CreateProposal(ctx context.Context, in CreateProposalParams) (*Proposal, error) {
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.WikiID == uuid.Nil || !validTargets[in.TargetType] ||
		in.CreatedBy == uuid.Nil || in.IdempotencyKey == "" ||
		len(in.IdempotencyKey) > 200 {
		return nil, ErrInvalidProposal
	}
	if in.BaseStateVersion != nil && *in.BaseStateVersion < 0 {
		return nil, ErrInvalidProposal
	}
	if in.RiskLevel == "" {
		in.RiskLevel = RiskLow
	}
	if !validRiskLevels[in.RiskLevel] {
		return nil, ErrInvalidProposal
	}
	if err := s.checkProposalActorInWiki(
		ctx, nil, in.CreatedBy, in.WikiID,
	); err != nil {
		return nil, err
	}

	var result *Proposal
	err := s.txm.InTx(ctx, func(tx pgx.Tx) error {
		if err := s.checkProposalActorInWiki(ctx, tx, in.CreatedBy, in.WikiID); err != nil {
			return err
		}
		if err := s.validateProposalScope(ctx, tx, in); err != nil {
			return err
		}
		proposalID, err := s.ids.New()
		if err != nil {
			return err
		}
		candidate := &Proposal{
			ID: proposalID, WikiID: in.WikiID, ImportJobID: in.ImportJobID,
			TargetType: in.TargetType,
			TargetID:   in.TargetID, BaseRevisionID: in.BaseRevisionID,
			BaseStateVersion: in.BaseStateVersion, Status: ProposalDraft,
			RiskLevel: in.RiskLevel, CreatedBy: in.CreatedBy, IdempotencyKey: in.IdempotencyKey,
		}
		inserted, err := s.repo.InsertProposal(ctx, tx, candidate)
		if err != nil {
			return err
		}
		if !inserted {
			existing, err := s.repo.GetProposalByIdempotency(ctx, tx, in.CreatedBy, in.IdempotencyKey)
			if err != nil {
				return err
			}
			if !sameProposalRequest(existing, in) {
				return ErrIdempotencyMismatch
			}
			result = existing
			return nil
		}
		result, err = s.repo.GetProposal(ctx, tx, proposalID)
		return err
	})
	return result, err
}

func sameProposalRequest(p *Proposal, in CreateProposalParams) bool {
	return p.WikiID == in.WikiID &&
		p.TargetType == in.TargetType && equalUUID(p.ImportJobID, in.ImportJobID) &&
		equalUUID(p.TargetID, in.TargetID) && equalUUID(p.BaseRevisionID, in.BaseRevisionID) &&
		reflect.DeepEqual(p.BaseStateVersion, in.BaseStateVersion) &&
		// risk_level is replaced by the policy evaluator at Submit. Once frozen,
		// compare the immutable request identity rather than that derived field.
		(p.Status != ProposalDraft || p.RiskLevel == in.RiskLevel)
}

func equalUUID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// AddOperation 在 Proposal 行锁内分配严格连续的 1-based sequence。
func (s *Service) AddOperation(ctx context.Context, in AddOperationParams) (*OperationRecord, error) {
	return s.addOperation(ctx, in, nil)
}

// AddOperationAs 是面向 HTTP 的 Actor 绑定入口。后台管道在创建自己的
// Proposal 后使用 AddOperation；用户请求必须证明自己是 Proposal 创建者。
func (s *Service) AddOperationAs(
	ctx context.Context,
	in AddOperationParams,
	actorID uuid.UUID,
) (*OperationRecord, error) {
	if actorID == uuid.Nil {
		return nil, ErrInvalidActor
	}
	return s.addOperation(ctx, in, &actorID)
}

func (s *Service) addOperation(
	ctx context.Context,
	in AddOperationParams,
	actorID *uuid.UUID,
) (*OperationRecord, error) {
	operations, err := s.addOperations(ctx, []AddOperationParams{in}, actorID, false)
	if err != nil {
		return nil, err
	}
	return &operations[0], nil
}

// addOperations freezes a set of ordered operations in one transaction. This
// is required for composite import Proposals: a crash must never leave a draft
// containing only the leading CreateEntity operations.
func (s *Service) addOperations(
	ctx context.Context,
	inputs []AddOperationParams,
	actorID *uuid.UUID,
	requireEmpty bool,
) ([]OperationRecord, error) {
	if len(inputs) == 0 {
		return nil, ErrInvalidOperation
	}
	proposalID := inputs[0].ProposalID
	targetWikiIDs := make([]*uuid.UUID, len(inputs))
	for i := range inputs {
		in := &inputs[i]
		if in.ProposalID == uuid.Nil || in.ProposalID != proposalID || strings.TrimSpace(in.OperationType) == "" {
			return nil, ErrInvalidOperation
		}
		if in.SchemaVersion == 0 {
			in.SchemaVersion = 1
		}
		if in.SchemaVersion != 1 || !isJSONObject(in.Payload) {
			return nil, ErrInvalidOperation
		}
		if len(in.Evidence) == 0 {
			in.Evidence = json.RawMessage(`[]`)
		}
		if len(in.Base) == 0 {
			in.Base = json.RawMessage(`{}`)
		}
		if len(in.Target) == 0 {
			in.Target = json.RawMessage(`{}`)
		}
		if len(in.Risk) == 0 {
			in.Risk = json.RawMessage(`{"level":"low","reasons":[]}`)
		}
		if !isJSONObject(in.Base) || !isJSONObject(in.Target) || !isJSONArray(in.Evidence) || !isJSONObject(in.Risk) {
			return nil, ErrInvalidOperation
		}
		var target OperationTarget
		if err := json.Unmarshal(in.Target, &target); err != nil {
			return nil, ErrInvalidOperation
		}
		targetWikiIDs[i] = target.WikiID
	}
	return s.addValidatedOperations(ctx, inputs, targetWikiIDs, actorID, requireEmpty)
}

func (s *Service) addValidatedOperations(
	ctx context.Context,
	inputs []AddOperationParams,
	targetWikiIDs []*uuid.UUID,
	actorID *uuid.UUID,
	requireEmpty bool,
) ([]OperationRecord, error) {
	proposalID := inputs[0].ProposalID
	result := make([]OperationRecord, 0, len(inputs))
	err := s.txm.InTx(ctx, func(tx pgx.Tx) error {
		p, err := s.repo.GetProposalForUpdate(ctx, tx, proposalID)
		if err != nil {
			return err
		}
		if actorID != nil && p.CreatedBy != *actorID {
			return ErrPermissionDenied
		}
		if err := checkImportAuthor(ctx, tx, p.ImportJobID, p.WikiID, p.CreatedBy); err != nil {
			return err
		}
		if p.Status != ProposalDraft {
			return fmt.Errorf("%w: status=%s", ErrProposalNotDraft, p.Status)
		}
		for index := range targetWikiIDs {
			if targetWikiIDs[index] != nil && *targetWikiIDs[index] != p.WikiID {
				return ErrInvalidOperation
			}
		}
		n, err := s.repo.CountOperations(ctx, tx, proposalID)
		if err != nil {
			return err
		}
		if requireEmpty && n != 0 {
			return ErrOperationSequenceRace
		}
		for index := range inputs {
			in := &inputs[index]
			opID, err := s.ids.New()
			if err != nil {
				return err
			}
			op := OperationRecord{
				ID: opID, ProposalID: proposalID, Sequence: n + index + 1,
				SchemaVersion: in.SchemaVersion, OperationType: strings.TrimSpace(in.OperationType),
				TargetPageID: in.TargetPageID, TargetBlockID: in.TargetBlockID,
				TargetNodeID: in.TargetNodeID, TargetEntityID: in.TargetEntityID,
				TargetClaimID: in.TargetClaimID, ExpectedHash: in.ExpectedHash,
				Target: compactJSON(in.Target), Base: compactJSON(in.Base), Evidence: compactJSON(in.Evidence),
				Risk: compactJSON(in.Risk), Payload: compactJSON(in.Payload),
			}
			if err := s.repo.InsertOperation(ctx, tx, &op); err != nil {
				return err
			}
			result = append(result, op)
		}
		return nil
	})
	return result, err
}

func (s *Service) ListOperations(ctx context.Context, proposalID uuid.UUID) ([]OperationRecord, error) {
	if _, err := s.repo.GetProposal(ctx, nil, proposalID); err != nil {
		return nil, err
	}
	return s.repo.ListOperations(ctx, nil, proposalID)
}

// Transition 执行白名单状态转换；draft 提交前必须至少有一条 Operation。
func (s *Service) Transition(ctx context.Context, proposalID uuid.UUID, to string) (*Proposal, error) {
	var result *Proposal
	err := s.txm.InTx(ctx, func(tx pgx.Tx) error {
		p, err := s.repo.GetProposalForUpdate(ctx, tx, proposalID)
		if err != nil {
			return err
		}
		if !proposalTransitions[p.Status][to] {
			return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, p.Status, to)
		}
		if p.Status == ProposalDraft && to == ProposalSubmitted {
			n, err := s.repo.CountOperations(ctx, tx, proposalID)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrProposalHasNoOps
			}
		}
		if err := s.repo.UpdateProposalStatus(ctx, tx, proposalID, p.Status, to); err != nil {
			return err
		}
		result, err = s.repo.GetProposal(ctx, tx, proposalID)
		return err
	})
	return result, err
}

func (s *Service) checkProposalActor(ctx context.Context, tx pgx.Tx, actorID uuid.UUID) error {
	actorType, status, err := s.repo.GetActor(ctx, tx, actorID)
	if err != nil {
		return err
	}
	if status != "active" {
		return ErrInvalidActor
	}
	if actorType == "anonymous" {
		return ErrActorNotAllowed
	}
	return nil
}

func (s *Service) checkProposalActorInWiki(
	ctx context.Context,
	tx pgx.Tx,
	actorID, wikiID uuid.UUID,
) error {
	var actorType, status string
	var actorWikiID *uuid.UUID
	err := s.repo.q(tx).QueryRow(ctx, `SELECT actor_type,status,wiki_id
		FROM actor WHERE id=$1`, actorID).
		Scan(&actorType, &status, &actorWikiID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidActor
	}
	if err != nil {
		return err
	}
	if status != "active" {
		return ErrInvalidActor
	}
	if actorType == "anonymous" {
		return ErrActorNotAllowed
	}
	if (actorType == "human" || actorType == "ai" || actorType == "import") &&
		(actorWikiID == nil || *actorWikiID != wikiID) {
		return ErrActorNotAllowed
	}
	return nil
}

func (s *Service) validateProposalScope(
	ctx context.Context,
	tx pgx.Tx,
	in CreateProposalParams,
) error {
	if in.ImportJobID != nil {
		if err := checkImportAuthor(ctx, tx, in.ImportJobID, in.WikiID, in.CreatedBy); err != nil {
			return err
		}
	}
	if in.BaseRevisionID != nil {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM revision r JOIN page p ON p.id=r.page_id
			WHERE r.id=$1 AND p.wiki_id=$2
		)`, *in.BaseRevisionID, in.WikiID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrInvalidProposal
		}
	}
	if in.TargetID == nil {
		return nil
	}
	var exists bool
	var err error
	switch in.TargetType {
	case TargetWiki:
		exists = *in.TargetID == in.WikiID
	case TargetPage:
		err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM page WHERE id=$1 AND wiki_id=$2
		)`, *in.TargetID, in.WikiID).Scan(&exists)
	case TargetEntity:
		err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM entity WHERE id=$1 AND wiki_id=$2
		)`, *in.TargetID, in.WikiID).Scan(&exists)
	case TargetClaim:
		err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM claim c JOIN entity e ON e.id=c.subject_entity_id
			WHERE c.id=$1 AND e.wiki_id=$2
		)`, *in.TargetID, in.WikiID).Scan(&exists)
	case TargetCollection:
		err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM collection WHERE id=$1 AND wiki_id=$2
		)`, *in.TargetID, in.WikiID).Scan(&exists)
	case TargetExternalResource:
		err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM external_resource WHERE id=$1
		)`, *in.TargetID).Scan(&exists)
	default:
		return ErrInvalidProposal
	}
	if err != nil {
		return err
	}
	if !exists {
		return ErrInvalidProposal
	}
	return nil
}

func checkImportAuthor(ctx context.Context, tx pgx.Tx, jobID *uuid.UUID, wikiID, authorID uuid.UUID) error {
	if jobID == nil {
		return nil
	}
	var initiatorID, boundID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT initiated_by,COALESCE((config_json->>'author_actor_id')::uuid,initiated_by)
		FROM import_job WHERE id=$1 AND wiki_id=$2`, *jobID, wikiID).Scan(&initiatorID, &boundID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidProposal
	}
	if err != nil {
		return err
	}
	if boundID != authorID {
		return ErrPermissionDenied
	}
	if authorID != initiatorID {
		if err := authdomain.CheckMachineActorBinding(ctx, tx, authorID, initiatorID, wikiID); err != nil {
			if errors.Is(err, authdomain.ErrUnauthenticated) || errors.Is(err, authdomain.ErrMachineActorForbidden) {
				return fmt.Errorf("%w: %w", ErrPermissionDenied, ErrImportAuthorUnavailable)
			}
			return err
		}
	}
	return nil
}

func isJSONObject(raw json.RawMessage) bool {
	var v map[string]json.RawMessage
	return json.Unmarshal(raw, &v) == nil && v != nil
}

func isJSONArray(raw json.RawMessage) bool {
	var v []json.RawMessage
	return json.Unmarshal(raw, &v) == nil && v != nil
}

func compactJSON(raw json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

// IsNotFound 给 API 层统一映射 404。
func IsNotFound(err error) bool { return errors.Is(err, ErrProposalNotFound) }
