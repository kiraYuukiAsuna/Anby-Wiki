package importer

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/google/uuid"
)

type sourceBlockHint struct {
	BlockType       string            `json:"block_type"`
	Text            string            `json:"text,omitempty"`
	Level           int               `json:"level,omitempty"`
	IsToggleable    bool              `json:"is_toggleable,omitempty"`
	Checked         *bool             `json:"checked,omitempty"`
	Kind            string            `json:"kind,omitempty"`
	Icon            string            `json:"icon,omitempty"`
	Color           string            `json:"color,omitempty"`
	Language        string            `json:"language,omitempty"`
	Caption         string            `json:"caption,omitempty"`
	Expression      string            `json:"expression,omitempty"`
	Items           []string          `json:"items,omitempty"`
	Rows            [][]string        `json:"rows,omitempty"`
	HasColumnHeader bool              `json:"has_column_header,omitempty"`
	HasRowHeader    bool              `json:"has_row_header,omitempty"`
	Children        []sourceBlockHint `json:"children,omitempty"`
}

func sourceBlockHintJSON(hint sourceBlockHint) json.RawMessage {
	raw, _ := json.Marshal(hint)
	return raw
}

type chunkRouteOwners struct {
	actionableIndexes []int
	chunkOrder        map[uuid.UUID]int
	chunkOwners       map[uuid.UUID][]int
	chunks            []evidence.SourceChunk
	routes            []PageRoute
}

func newChunkRouteOwners(plan *ImportPlan, chunks []evidence.SourceChunk) *chunkRouteOwners {
	if plan == nil || actionablePageRouteCount(plan.Routes) == 0 {
		return nil
	}
	actionableIndexes := make([]int, 0, len(plan.Routes))
	chunkOwners := map[uuid.UUID][]int{}
	for index := range plan.Routes {
		route := &plan.Routes[index]
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		actionableIndexes = append(actionableIndexes, index)
		seen := map[uuid.UUID]bool{}
		for _, block := range route.Blocks {
			for _, item := range plannedBlockEvidence(block) {
				if item.ChunkID != uuid.Nil && !seen[item.ChunkID] {
					seen[item.ChunkID] = true
					chunkOwners[item.ChunkID] = append(chunkOwners[item.ChunkID], index)
				}
			}
		}
	}
	if len(actionableIndexes) == 0 {
		return nil
	}
	chunkOrder := make(map[uuid.UUID]int, len(chunks))
	for index := range chunks {
		chunkOrder[chunks[index].ID] = index
	}
	return &chunkRouteOwners{
		actionableIndexes: actionableIndexes,
		chunkOrder:        chunkOrder,
		chunkOwners:       chunkOwners,
		chunks:            chunks,
		routes:            plan.Routes,
	}
}

func (r *chunkRouteOwners) resolveChunkID(chunkID uuid.UUID) (int, bool) {
	if len(r.actionableIndexes) == 1 {
		return r.actionableIndexes[0], true
	}
	if owners := r.chunkOwners[chunkID]; len(owners) == 1 {
		return owners[0], true
	} else if len(owners) > 1 {
		return 0, false
	}
	chunkIdx, ok := r.chunkOrder[chunkID]
	if !ok {
		return 0, false
	}
	return r.resolveIndex(chunkIdx)
}

func (r *chunkRouteOwners) resolveIndex(chunkIdx int) (int, bool) {
	if len(r.actionableIndexes) == 1 {
		return r.actionableIndexes[0], true
	}
	if owners := r.chunkOwners[r.chunks[chunkIdx].ID]; len(owners) == 1 {
		return owners[0], true
	} else if len(owners) > 1 {
		return 0, false
	}
	if sectionOwner, ok := uniqueChunkSectionRouteOwner(r.chunks[chunkIdx], r.routes, r.actionableIndexes); ok {
		return sectionOwner, true
	}
	prevOwner, prevDist, nextOwner := -1, 0, -1
	for i := chunkIdx - 1; i >= 0; i-- {
		if owners := r.chunkOwners[r.chunks[i].ID]; len(owners) == 1 {
			prevOwner, prevDist = owners[0], chunkIdx-i
			break
		} else if len(owners) > 1 {
			break
		}
	}
	for i := chunkIdx + 1; i < len(r.chunks); i++ {
		if owners := r.chunkOwners[r.chunks[i].ID]; len(owners) == 1 {
			nextOwner = owners[0]
			break
		} else if len(owners) > 1 {
			break
		}
	}
	if prevOwner >= 0 && (nextOwner < 0 || nextOwner == prevOwner || prevDist == 1) {
		return prevOwner, true
	}
	if nextOwner >= 0 && prevOwner < 0 {
		return nextOwner, true
	}
	return 0, false
}

func ensurePlanStructuredBlocks(plan *ImportPlan, chunks []evidence.SourceChunk) int {
	owners := newChunkRouteOwners(plan, chunks)
	if owners == nil {
		return 0
	}
	actionableIndexes := owners.actionableIndexes
	chunkOrder := owners.chunkOrder

	byRoute := map[int][]PlannedBlock{}
	hintedByRoute := map[int]map[uuid.UUID]bool{}
	totalAdded := 0
	for index := range chunks {
		chunk := &chunks[index]
		var hint sourceBlockHint
		if len(chunk.ContentJSON) == 0 ||
			json.Unmarshal(chunk.ContentJSON, &hint) != nil ||
			strings.TrimSpace(hint.BlockType) == "" {
			continue
		}
		routeIndex, ok := owners.resolveIndex(index)
		if !ok {
			continue
		}
		evidenceItem := CandidateEvidence{
			ChunkID: chunk.ID, Quotation: chunk.TextContent,
			CharStart: 0, CharEnd: utf8.RuneCountInString(chunk.TextContent),
			Page: chunkPage(chunk),
		}
		block, ok := plannedBlockFromSourceHint(hint, evidenceItem, 0)
		if !ok {
			continue
		}
		if hintedByRoute[routeIndex] == nil {
			hintedByRoute[routeIndex] = map[uuid.UUID]bool{}
		}
		hintedByRoute[routeIndex][chunk.ID] = true
		byRoute[routeIndex] = append(byRoute[routeIndex], block)
		totalAdded++
	}
	if totalAdded == 0 {
		return 0
	}

	for _, routeIndex := range actionableIndexes {
		structured := byRoute[routeIndex]
		if len(structured) == 0 {
			continue
		}
		hintedChunks := hintedByRoute[routeIndex]
		blocks := make([]PlannedBlock, 0, len(plan.Routes[routeIndex].Blocks)+len(structured))
		for _, block := range plan.Routes[routeIndex].Blocks {
			overlaps := false
			for _, item := range block.Evidence {
				if hintedChunks[item.ChunkID] {
					overlaps = true
					break
				}
			}
			if !overlaps {
				blocks = append(blocks, block)
			}
		}
		blocks = append(blocks, structured...)
		sort.SliceStable(blocks, func(left, right int) bool {
			leftChunk, leftStart, leftOK := plannedBlockEvidencePosition(
				blocks[left], chunkOrder,
			)
			rightChunk, rightStart, rightOK := plannedBlockEvidencePosition(
				blocks[right], chunkOrder,
			)
			if leftOK != rightOK {
				return leftOK
			}
			if !leftOK {
				return false
			}
			if leftChunk != rightChunk {
				return leftChunk < rightChunk
			}
			return leftStart < rightStart
		})
		plan.Routes[routeIndex].Blocks = refinePlannedBlocks(blocks)
	}
	return totalAdded
}

func plannedBlockFromSourceHint(
	hint sourceBlockHint,
	evidenceItem CandidateEvidence,
	depth int,
) (PlannedBlock, bool) {
	if depth > 6 {
		return PlannedBlock{}, false
	}
	block := PlannedBlock{
		Type: strings.TrimSpace(hint.BlockType), Mode: BlockAppend,
		Text:  normalizePlannedBlockText(hint.BlockType, hint.Text),
		Level: hint.Level, IsToggleable: hint.IsToggleable,
		Checked: hint.Checked, Kind: strings.TrimSpace(hint.Kind),
		Icon: strings.TrimSpace(hint.Icon), Color: strings.TrimSpace(hint.Color),
		Language: strings.TrimSpace(hint.Language), Caption: strings.TrimSpace(hint.Caption),
		Expression: strings.TrimSpace(hint.Expression),
		Items:      append([]string(nil), hint.Items...), Rows: cloneRows(hint.Rows),
		HasColumnHeader: hint.HasColumnHeader, HasRowHeader: hint.HasRowHeader,
		Evidence: []CandidateEvidence{evidenceItem},
		Children: []PlannedBlock{},
	}
	for _, childHint := range hint.Children {
		child, ok := plannedBlockFromSourceHint(childHint, evidenceItem, depth+1)
		if ok {
			block.Children = append(block.Children, child)
		}
	}
	if !validPlannedBlockContent(block) {
		return PlannedBlock{}, false
	}
	return block, true
}

func cloneRows(rows [][]string) [][]string {
	result := make([][]string, len(rows))
	for index := range rows {
		result[index] = append([]string(nil), rows[index]...)
	}
	return result
}

func uniqueChunkSectionRouteOwner(
	chunk evidence.SourceChunk,
	routes []PageRoute,
	actionableIndexes []int,
) (int, bool) {
	var locator struct {
		SectionPath []string `json:"section_path"`
	}
	if len(chunk.LocatorJSON) == 0 || json.Unmarshal(chunk.LocatorJSON, &locator) != nil ||
		len(locator.SectionPath) == 0 {
		return 0, false
	}
	sectionKeys := map[string]bool{}
	for _, part := range locator.SectionPath {
		addPlanIdentityKeys(sectionKeys, part)
	}
	matched := -1
	for _, idx := range actionableIndexes {
		routeKeys := map[string]bool{}
		addPlanIdentityKeys(routeKeys, routes[idx].Title)
		hit := false
		for key := range routeKeys {
			if sectionKeys[key] {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if matched >= 0 && matched != idx {
			return 0, false
		}
		matched = idx
	}
	return matched, matched >= 0
}
