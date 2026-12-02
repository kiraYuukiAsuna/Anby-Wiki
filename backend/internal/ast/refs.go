// 知识引用（EntityReference / ClaimReference / CitationReference，M4-T06）的
// 行内节点构造器：纯函数，供 M5 Patch Engine 与 AI 使用。
package ast

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// NewEntityRefNode 构造 entity_reference 行内节点（设计 §5.3）。
func NewEntityRefNode(entityID, displayText string) (*InlineNode, error) {
	if err := checkRefID("entity_id", entityID); err != nil {
		return nil, err
	}
	if err := checkRefDisplayText(displayText); err != nil {
		return nil, err
	}
	return &InlineNode{Type: InlineEntityReference, EntityID: entityID, DisplayText: displayText}, nil
}

// NewClaimRefNode 构造 claim_reference 行内节点（设计 §5.4）。
// display_text 是渲染兜底文本（v1 渲染 display_text；实时取值属 M9）。
func NewClaimRefNode(claimID, displayText string) (*InlineNode, error) {
	if err := checkRefID("claim_id", claimID); err != nil {
		return nil, err
	}
	if err := checkRefDisplayText(displayText); err != nil {
		return nil, err
	}
	return &InlineNode{Type: InlineClaimReference, ClaimID: claimID, DisplayText: displayText}, nil
}

// NewCitationRefNode 构造 citation_reference 行内节点（设计 §5.5）。
// displayText 可空（渲染层 title 回退为 citation 短 id）。
func NewCitationRefNode(citationID, displayText string) (*InlineNode, error) {
	if err := checkRefID("citation_id", citationID); err != nil {
		return nil, err
	}
	return &InlineNode{Type: InlineCitationReference, CitationID: citationID, DisplayText: displayText}, nil
}

func checkRefID(field, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("ast: %s 不是合法 UUID %q: %w", field, id, err)
	}
	return nil
}

func checkRefDisplayText(displayText string) error {
	if strings.TrimSpace(displayText) == "" {
		return fmt.Errorf("ast: display_text 不能为空")
	}
	return nil
}
