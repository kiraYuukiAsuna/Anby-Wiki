package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const OutboxEventTranslationRequested = "page.translation_requested"

var ErrInvalidTranslation = errors.New("page: 仅支持已发布的中文或英文页面翻译")

type Translation struct {
	SourcePageID     uuid.UUID  `json:"source_page_id"`
	SourceRevisionID uuid.UUID  `json:"source_revision_id"`
	TargetLanguage   string     `json:"target_language"`
	TargetPageID     *uuid.UUID `json:"target_page_id"`
	RequestedBy      uuid.UUID  `json:"-"`
	EventID          uuid.UUID  `json:"-"`
	Status           string     `json:"status"`
}

func NormalizeLanguage(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "zh" || strings.HasPrefix(language, "zh-") || language == "chinese" || language == "中文" || language == "简体中文" {
		return "zh-Hans"
	}
	if language == "en" || strings.HasPrefix(language, "en-") || language == "english" {
		return "en"
	}
	return ""
}

func (s *Service) Translation(ctx context.Context, pageID uuid.UUID) (*Translation, error) {
	t, err := s.translation(ctx, nil, pageID)
	if err != nil || t == nil {
		return t, err
	}
	missing, err := s.translationPartnerDeleted(ctx, nil, t, pageID)
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, nil
	}
	return t, nil
}
func (s *Service) translation(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) (*Translation, error) {
	var t Translation
	var eventID *uuid.UUID
	err := s.repo.q(tx).QueryRow(ctx, `SELECT t.source_page_id,t.source_revision_id,t.target_language,t.target_page_id,t.requested_by,t.event_id,CASE WHEN e.status='dead' AND t.status='pending' THEN 'failed' ELSE t.status END
 FROM page_translation t LEFT JOIN outbox_event e ON e.id=t.event_id WHERE t.source_page_id=$1 OR t.target_page_id=$1`, pageID).Scan(
		&t.SourcePageID, &t.SourceRevisionID, &t.TargetLanguage, &t.TargetPageID, &t.RequestedBy, &eventID, &t.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if eventID != nil {
		t.EventID = *eventID
	}
	return &t, err
}

func (s *Service) translationPartnerDeleted(ctx context.Context, tx pgx.Tx, t *Translation, pageID uuid.UUID) (bool, error) {
	if t.TargetPageID == nil {
		return false, nil
	}
	other := t.SourcePageID
	if other == pageID {
		other = *t.TargetPageID
	}
	p, err := s.repo.GetPageByID(ctx, tx, other)
	if err != nil {
		return false, err
	}
	return p.DeletedAt != nil, nil
}

// CancelBatchTranslationsInTx runs after rollback has locked/restored the affected pages.
// Removing the active request also invalidates a model result already in flight.
func (s *Service) CancelBatchTranslationsInTx(ctx context.Context, tx pgx.Tx, batchID uuid.UUID) error {
	_, err := tx.Exec(ctx, `DELETE FROM page_translation t USING revision r
 WHERE t.source_revision_id=r.id AND r.change_batch_id=$1 AND t.target_page_id IS NULL`, batchID)
	return err
}

func (s *Service) RequestTranslation(ctx context.Context, pageID, actorID uuid.UUID) (*Translation, error) {
	var result *Translation
	err := s.txm.InTx(ctx, func(tx pgx.Tx) error {
		p, err := s.repo.GetPageByIDForUpdate(ctx, tx, pageID)
		if err != nil {
			return err
		}
		if err = s.repo.CheckWriteActor(ctx, tx, actorID); err != nil {
			return err
		}
		result, err = s.requestTranslationInTx(ctx, tx, p, actorID)
		return err
	})
	return result, err
}

func (s *Service) requestTranslationInTx(ctx context.Context, tx pgx.Tx, p *Page, actorID uuid.UUID) (*Translation, error) {
	language := NormalizeLanguage(p.Language)
	if language == "" || p.CurrentRevisionID == nil || p.DeletedAt != nil {
		return nil, ErrInvalidTranslation
	}
	existing, err := s.translation(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		missing, err := s.translationPartnerDeleted(ctx, tx, existing, p.ID)
		if err != nil {
			return nil, err
		}
		if missing {
			if _, err := tx.Exec(ctx, `DELETE FROM page_translation WHERE source_page_id=$1`, existing.SourcePageID); err != nil {
				return nil, err
			}
			existing = nil
		}
	}
	if existing != nil && (existing.Status != "failed" || existing.SourcePageID != p.ID) {
		return existing, nil
	}
	target := "en"
	if language == "en" {
		target = "zh-Hans"
	}
	eventID, err := s.ids.New()
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{"schema_version": 1, "page_id": p.ID, "source_revision_id": p.CurrentRevisionID, "target_language": target})
	if err = s.repo.InsertOutboxEvent(ctx, tx, &OutboxEvent{ID: eventID, AggregateType: AggregateTypePage, AggregateID: p.ID, EventType: OutboxEventTranslationRequested, Payload: payload}); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO page_translation(source_page_id,source_revision_id,target_language,requested_by,event_id,status)
 VALUES($1,$2,$3,$4,$5,'pending') ON CONFLICT(source_page_id) DO UPDATE SET source_revision_id=$2,requested_by=$4,event_id=$5,status='pending'`, p.ID, *p.CurrentRevisionID, target, actorID, eventID)
	if err != nil {
		return nil, err
	}
	return s.translation(ctx, tx, p.ID)
}

// CompleteTranslation publishes and links the new page in one transaction. Retries cannot overwrite an existing translation.
func (s *Service) CompleteTranslation(ctx context.Context, t Translation, title string, document json.RawMessage, authorize func(context.Context, pgx.Tx, *Page, string) error) error {
	return s.txm.InTx(ctx, func(tx pgx.Tx) error {
		source, err := s.repo.GetPageByIDForUpdate(ctx, tx, t.SourcePageID)
		if err != nil {
			return err
		}
		current, err := s.translation(ctx, tx, source.ID)
		if err != nil {
			return err
		}
		if t.EventID == uuid.Nil || current == nil || current.EventID != t.EventID ||
			current.TargetPageID != nil || current.Status != "pending" {
			return nil
		}
		if source.DeletedAt != nil {
			return ErrPageNotFound
		}
		normalized, _, err := normalizePair(title)
		if err != nil {
			return err
		}
		if err = authorize(ctx, tx, source, normalized); err != nil {
			return err
		}
		target, err := s.CreatePageInTx(ctx, tx, CreatePageParams{WikiID: source.WikiID, NamespaceID: source.NamespaceID, Title: title, Language: t.TargetLanguage, ContentModel: source.ContentModel, ActorID: t.RequestedBy}, nil)
		if err != nil {
			return err
		}
		if _, err = s.PublishInTx(ctx, tx, PublishParams{PageID: target.ID, ActorID: t.RequestedBy, AST: document, Summary: "Translated from revision " + t.SourceRevisionID.String()}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE page_translation SET target_page_id=$2,status='done' WHERE source_page_id=$1`, source.ID, target.ID)
		return err
	})
}

func (s *Service) FailTranslation(ctx context.Context, pageID, eventID uuid.UUID) error {
	if eventID == uuid.Nil {
		return nil
	}
	_, err := s.repo.pool.Exec(ctx, `UPDATE page_translation SET status='failed' WHERE source_page_id=$1 AND event_id=$2 AND target_page_id IS NULL`, pageID, eventID)
	return err
}

// LinkTranslationParams 描述受治理建立中英双语页面直连关系的入参。
type LinkTranslationParams struct {
	WikiID        uuid.UUID
	SourcePageID  uuid.UUID
	TargetPageID  uuid.UUID
	ActorID       uuid.UUID
	ChangeBatchID *uuid.UUID
}

// LinkTranslationInTx 在领域事务内将两篇同 Wiki、已发布且语言相反（en ↔ zh-Hans）的页面
// 写入 page_translation 直连绑定（status='done'，event_id=NULL），并记录审计事件供整批回滚。
func (s *Service) LinkTranslationInTx(ctx context.Context, tx pgx.Tx, params LinkTranslationParams) (*Translation, error) {
	if params.WikiID == uuid.Nil || params.SourcePageID == uuid.Nil ||
		params.TargetPageID == uuid.Nil || params.SourcePageID == params.TargetPageID {
		return nil, ErrInvalidTranslation
	}
	if err := s.repo.CheckWriteActor(ctx, tx, params.ActorID); err != nil {
		return nil, err
	}
	firstID, secondID := params.SourcePageID, params.TargetPageID
	if firstID.String() > secondID.String() {
		firstID, secondID = secondID, firstID
	}
	first, err := s.repo.GetPageByIDForUpdate(ctx, tx, firstID)
	if err != nil {
		return nil, err
	}
	second, err := s.repo.GetPageByIDForUpdate(ctx, tx, secondID)
	if err != nil {
		return nil, err
	}
	source, target := first, second
	if source.ID != params.SourcePageID {
		source, target = second, first
	}
	if source.WikiID != params.WikiID || target.WikiID != params.WikiID ||
		source.DeletedAt != nil || target.DeletedAt != nil {
		return nil, ErrInvalidTranslation
	}
	if source.CurrentRevisionID == nil || target.CurrentRevisionID == nil {
		return nil, ErrInvalidTranslation
	}
	sourceLang := NormalizeLanguage(source.Language)
	targetLang := NormalizeLanguage(target.Language)
	if sourceLang == "" || targetLang == "" || sourceLang == targetLang {
		return nil, ErrInvalidTranslation
	}

	if err := s.prepareTranslationSlotInTx(ctx, tx, source.ID, true); err != nil {
		return nil, err
	}
	if err := s.prepareTranslationSlotInTx(ctx, tx, target.ID, false); err != nil {
		return nil, err
	}

	_, err = tx.Exec(ctx, `INSERT INTO page_translation(source_page_id,source_revision_id,target_language,target_page_id,requested_by,event_id,status)
 VALUES($1,$2,$3,$4,$5,NULL,'done')
 ON CONFLICT(source_page_id) DO UPDATE SET source_revision_id=$2,target_language=$3,target_page_id=$4,requested_by=$5,event_id=NULL,status='done'`,
		source.ID, *source.CurrentRevisionID, targetLang, target.ID, params.ActorID)
	if err != nil {
		return nil, err
	}

	auditID, err := s.ids.New()
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{
		"source_page_id":     source.ID.String(),
		"target_page_id":     target.ID.String(),
		"source_revision_id": source.CurrentRevisionID.String(),
		"target_language":    targetLang,
	})
	if err := s.repo.InsertAuditEvent(ctx, tx, &AuditEvent{
		ID:            auditID,
		ActorID:       params.ActorID,
		EventType:     EventTypePageTranslationLinked,
		AggregateType: AggregateTypePage,
		AggregateID:   source.ID,
		ChangeBatchID: params.ChangeBatchID,
		Payload:       payload,
	}); err != nil {
		return nil, err
	}
	return s.translation(ctx, tx, source.ID)
}

func (s *Service) prepareTranslationSlotInTx(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, allowReplacePending bool) error {
	existing, err := s.translation(ctx, tx, pageID)
	if err != nil || existing == nil {
		return err
	}
	missing, err := s.translationPartnerDeleted(ctx, tx, existing, pageID)
	if err != nil {
		return err
	}
	if missing {
		_, err = tx.Exec(ctx, `DELETE FROM page_translation WHERE source_page_id=$1`, existing.SourcePageID)
		return err
	}
	if existing.TargetPageID != nil {
		return fmt.Errorf("%w: page=%s", ErrTranslationConflict, pageID)
	}
	if existing.SourcePageID == pageID && (existing.Status == "failed" || (allowReplacePending && existing.Status == "pending")) {
		if !allowReplacePending {
			_, err = tx.Exec(ctx, `DELETE FROM page_translation WHERE source_page_id=$1 AND target_page_id IS NULL`, pageID)
			return err
		}
		return nil
	}
	return fmt.Errorf("%w: page=%s status=%s", ErrTranslationConflict, pageID, existing.Status)
}

// RollbackLinkedTranslationInTx 撤销由目标 ChangeBatch 写入的直连双语译文绑定。
func (s *Service) RollbackLinkedTranslationInTx(
	ctx context.Context,
	tx pgx.Tx,
	sourcePageID, targetPageID, actorID, changeBatchID uuid.UUID,
) error {
	if err := s.repo.CheckWriteActor(ctx, tx, actorID); err != nil {
		return err
	}
	source, err := s.repo.GetPageByIDForUpdate(ctx, tx, sourcePageID)
	if err != nil {
		return err
	}
	if source.DeletedAt != nil {
		return fmt.Errorf("%w: page=%s 已删除", ErrPageLifecycleStale, sourcePageID)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM page_translation
 WHERE source_page_id=$1 AND target_page_id=$2 AND status='done' AND event_id IS NULL`,
		sourcePageID, targetPageID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: page=%s 译文关联状态已变化", ErrPageLifecycleStale, sourcePageID)
	}
	auditID, err := s.ids.New()
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"source_page_id": sourcePageID.String(),
		"target_page_id": targetPageID.String(),
	})
	return s.repo.InsertAuditEvent(ctx, tx, &AuditEvent{
		ID:            auditID,
		ActorID:       actorID,
		EventType:     EventTypePageTranslationUnlinked,
		AggregateType: AggregateTypePage,
		AggregateID:   sourcePageID,
		ChangeBatchID: &changeBatchID,
		Payload:       payload,
	})
}
