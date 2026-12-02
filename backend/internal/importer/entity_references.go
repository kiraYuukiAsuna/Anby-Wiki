package importer

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/knowledge"
	"github.com/anby/wiki/backend/internal/page"
)

type entityReferenceTarget struct {
	EntityID uuid.UUID
	Label    string
}

type pageReferenceTarget struct {
	PageID   uuid.UUID
	EntityID uuid.UUID
	Label    string
}

type primaryEntityTarget struct {
	entityReferenceTarget
	Evidence []CandidateEvidence
}

type inlineCompileContext struct {
	sourcePageID  uuid.UUID
	pageTargets   []pageReferenceTarget
	entityTargets []entityReferenceTarget
	usedPages     map[uuid.UUID]bool
	usedEntities  map[uuid.UUID]bool
}

func newInlineCompileContext(
	sourcePageID uuid.UUID,
	pageTargets []pageReferenceTarget,
	entityTargets []entityReferenceTarget,
	existingPages map[uuid.UUID]bool,
	existingEntities map[uuid.UUID]bool,
) *inlineCompileContext {
	usedPages := map[uuid.UUID]bool{}
	for id, ok := range existingPages {
		if ok {
			usedPages[id] = true
		}
	}
	usedEntities := map[uuid.UUID]bool{}
	for id, ok := range existingEntities {
		if ok {
			usedEntities[id] = true
		}
	}
	return &inlineCompileContext{
		sourcePageID:  sourcePageID,
		pageTargets:   pageTargets,
		entityTargets: entityTargets,
		usedPages:     usedPages,
		usedEntities:  usedEntities,
	}
}

func entityReferencesForCompose(params ComposeParams) []entityReferenceTarget {
	resolved := resolvedEntityMap(params.Resolutions)
	byLabel := map[string]entityReferenceTarget{}
	ambiguous := map[string]bool{}
	register := func(entityID uuid.UUID, rawLabel string) {
		label := strings.TrimSpace(rawLabel)
		key := normalizedIdentityText(label)
		if entityID == uuid.Nil || key == "" || utf8.RuneCountInString(label) < 2 {
			return
		}
		if existing, ok := byLabel[key]; ok {
			if existing.EntityID != entityID {
				ambiguous[key] = true
			}
			return
		}
		byLabel[key] = entityReferenceTarget{EntityID: entityID, Label: label}
	}
	if params.Candidates != nil {
		for _, candidate := range params.Candidates.Entities {
			entityID := resolved[candidate.CandidateID]
			if entityID == uuid.Nil {
				continue
			}
			for _, rawLabel := range append([]string{candidate.Label}, candidate.Aliases...) {
				register(entityID, rawLabel)
			}
		}
	}
	return sortedEntityReferenceTargets(byLabel, ambiguous)
}

func sortedEntityReferenceTargets(
	byLabel map[string]entityReferenceTarget,
	ambiguous map[string]bool,
) []entityReferenceTarget {
	result := make([]entityReferenceTarget, 0, len(byLabel))
	for key, target := range byLabel {
		if !ambiguous[key] {
			result = append(result, target)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		left, right := utf8.RuneCountInString(result[i].Label), utf8.RuneCountInString(result[j].Label)
		if left != right {
			return left > right
		}
		return result[i].Label < result[j].Label
	})
	return result
}

func resolvedEntityMap(resolutions []EntityResolution) map[uuid.UUID]uuid.UUID {
	resolved := make(map[uuid.UUID]uuid.UUID, len(resolutions))
	for _, resolution := range resolutions {
		switch resolution.Outcome {
		case EntityMatched:
			if resolution.EntityID != nil && *resolution.EntityID != uuid.Nil {
				resolved[resolution.CandidateID] = *resolution.EntityID
			}
		case EntityNewReview:
			if resolution.PlannedEntityID != nil && *resolution.PlannedEntityID != uuid.Nil {
				resolved[resolution.CandidateID] = *resolution.PlannedEntityID
			}
		}
	}
	return resolved
}

func (c *ProposalComposer) enrichComposeReferences(
	ctx context.Context,
	params ComposeParams,
	plan *ImportPlan,
	createPageIDs map[string]uuid.UUID,
	baseEntities []entityReferenceTarget,
) ([]pageReferenceTarget, []entityReferenceTarget) {
	entities := append([]entityReferenceTarget(nil), baseEntities...)
	prose := actionablePlanProse(plan)

	// Match incidental prose-mentioned entities against existing active Wiki
	// entities without writing hollow 0-claim entities or blocking on ambiguity.
	if c != nil && c.knowledge != nil && params.AllCandidates != nil && prose != "" {
		resolved := resolvedEntityMap(params.Resolutions)
		byLabel := map[string]entityReferenceTarget{}
		ambiguous := map[string]bool{}
		for _, item := range entities {
			byLabel[normalizedIdentityText(item.Label)] = item
		}
		checked := 0
		for _, candidate := range params.AllCandidates.Entities {
			if checked >= 24 {
				break
			}
			if resolved[candidate.CandidateID] != uuid.Nil || len(candidate.Evidence) == 0 ||
				candidate.Confidence < 0.75 || !proseMentionsEntityCandidate(prose, candidate) {
				continue
			}
			checked++
			found, err := c.knowledge.SearchEntities(ctx, knowledge.SearchParams{
				WikiID: params.WikiID, Query: candidate.Label, TypeKey: candidate.TypeKey, Limit: 5,
			})
			if err != nil || len(found) == 0 || !found[0].Exact {
				continue
			}
			if len(found) > 1 && found[1].Exact && found[0].Entity.ID != found[1].Entity.ID {
				continue
			}
			matchedID := found[0].Entity.ID
			for _, rawLabel := range append([]string{candidate.Label}, candidate.Aliases...) {
				label := strings.TrimSpace(rawLabel)
				key := normalizedIdentityText(label)
				if key == "" || utf8.RuneCountInString(label) < 2 {
					continue
				}
				if existing, ok := byLabel[key]; ok {
					if existing.EntityID != matchedID {
						ambiguous[key] = true
					}
					continue
				}
				byLabel[key] = entityReferenceTarget{EntityID: matchedID, Label: label}
			}
		}
		entities = sortedEntityReferenceTargets(byLabel, ambiguous)
	}

	pageByLabel := map[string]pageReferenceTarget{}
	ambiguousPages := map[string]bool{}
	registerPage := func(pageID, entityID uuid.UUID, rawLabel string) {
		label := strings.TrimSpace(rawLabel)
		key := normalizedIdentityText(label)
		if pageID == uuid.Nil || key == "" || utf8.RuneCountInString(label) < 2 {
			return
		}
		if existing, ok := pageByLabel[key]; ok {
			if existing.PageID != pageID {
				ambiguousPages[key] = true
			}
			return
		}
		pageByLabel[key] = pageReferenceTarget{PageID: pageID, EntityID: entityID, Label: label}
	}
	registerPageWithBase := func(pageID, entityID uuid.UUID, title string) {
		registerPage(pageID, entityID, title)
		if base, inner, ok := splitParentheticalAlias(title); ok {
			if utf8.RuneCountInString(base) >= 3 {
				registerPage(pageID, entityID, base)
			}
			if !isDisambiguationQualifier(inner) && utf8.RuneCountInString(inner) >= 3 {
				registerPage(pageID, entityID, inner)
			}
		}
	}

	if plan != nil {
		for _, route := range plan.Routes {
			switch route.Action {
			case RouteCreate:
				if id := createPageIDs[normalizedPlanText(route.Title)]; id != uuid.Nil {
					var primaryID uuid.UUID
					if primary := primaryEntityForRoute(params, route); primary != nil {
						primaryID = primary.EntityID
					}
					registerPageWithBase(id, primaryID, route.Title)
				}
			case RouteUpdate, RouteLink:
				if route.PageID != nil && *route.PageID != uuid.Nil {
					var primaryID uuid.UUID
					if primary := primaryEntityForRoute(params, route); primary != nil {
						primaryID = primary.EntityID
					}
					registerPageWithBase(*route.PageID, primaryID, route.Title)
				}
			}
		}
	}

	// Resolve primary articles already bound to matched Wiki entities.
	lang := "zh-Hans"
	if plan != nil {
		lang = importPlanLanguage(plan.Profile.Language)
	}
	if c != nil && c.knowledge != nil {
		seenEntity := map[uuid.UUID]uuid.UUID{}
		for _, target := range entities {
			if pageID, checked := seenEntity[target.EntityID]; checked {
				if pageID != uuid.Nil {
					registerPage(pageID, target.EntityID, target.Label)
				}
				continue
			}
			seenEntity[target.EntityID] = uuid.Nil
			articles, err := c.knowledge.ResolveEntityArticles(ctx, knowledge.EntityArticlesParams{
				WikiID: params.WikiID, EntityID: target.EntityID, Language: lang,
			})
			if err != nil || articles == nil || len(articles.Items) == 0 {
				continue
			}
			for _, item := range articles.Items {
				if item.Namespace != "main" || item.PageID == uuid.Nil {
					continue
				}
				seenEntity[target.EntityID] = item.PageID
				registerPageWithBase(item.PageID, target.EntityID, item.DisplayTitle)
				registerPage(item.PageID, target.EntityID, target.Label)
				break
			}
		}
	}

	// Resolve exact existing Wiki titles and page aliases mentioned in prose.
	if c != nil && c.pages != nil && prose != "" {
		terms := make([]string, 0, 32)
		seenTerms := map[string]bool{}
		addTerm := func(raw string) {
			trimmed := strings.TrimSpace(raw)
			key := normalizedIdentityText(trimmed)
			if key == "" || utf8.RuneCountInString(trimmed) < 2 || seenTerms[key] || len(terms) >= 36 {
				return
			}
			if _, already := pageByLabel[key]; already {
				return
			}
			seenTerms[key] = true
			terms = append(terms, trimmed)
		}
		if plan != nil {
			for _, subject := range plan.Profile.Subjects {
				addTerm(subject.Title)
				if base, _, ok := splitParentheticalAlias(subject.Title); ok {
					addTerm(base)
				}
			}
		}
		sourcePool := params.AllCandidates
		if sourcePool == nil {
			sourcePool = params.Candidates
		}
		if sourcePool != nil {
			for _, candidate := range sourcePool.Entities {
				if !proseMentionsEntityCandidate(prose, candidate) {
					continue
				}
				addTerm(candidate.Label)
				for _, alias := range candidate.Aliases {
					addTerm(alias)
				}
			}
		}
		for _, term := range terms {
			resolved, err := c.pages.ResolveTitle(ctx, params.WikiID, "main", term)
			if errors.Is(err, page.ErrPageNotFound) || err != nil || resolved == nil ||
				resolved.Page.ID == uuid.Nil || resolved.Page.DeletedAt != nil ||
				resolved.Page.CurrentRevisionID == nil {
				continue
			}
			registerPageWithBase(resolved.Page.ID, uuid.Nil, resolved.Page.DisplayTitle)
			registerPage(resolved.Page.ID, uuid.Nil, term)
		}
	}

	pages := make([]pageReferenceTarget, 0, len(pageByLabel))
	for key, target := range pageByLabel {
		if !ambiguousPages[key] {
			pages = append(pages, target)
		}
	}
	sort.Slice(pages, func(i, j int) bool {
		left, right := utf8.RuneCountInString(pages[i].Label), utf8.RuneCountInString(pages[j].Label)
		if left != right {
			return left > right
		}
		return pages[i].Label < pages[j].Label
	})
	return pages, entities
}

func primaryEntityForRoute(
	params ComposeParams,
	route PageRoute,
) *primaryEntityTarget {
	if params.Candidates == nil {
		return nil
	}
	resolved := resolvedEntityMap(params.Resolutions)
	wanted := normalizedIdentityText(route.Title)
	bestScore := 0
	var best *primaryEntityTarget
	ambiguous := false
	for _, candidate := range params.Candidates.Entities {
		entityID := resolved[candidate.CandidateID]
		if entityID == uuid.Nil {
			continue
		}
		score := primaryEntityLabelScore(wanted, candidate.Label)
		for _, alias := range candidate.Aliases {
			aliasScore := primaryEntityLabelScore(wanted, alias) - 5
			if aliasScore > score {
				score = aliasScore
			}
		}
		if score <= 0 {
			continue
		}
		target := &primaryEntityTarget{
			entityReferenceTarget: entityReferenceTarget{
				EntityID: entityID, Label: strings.TrimSpace(candidate.Label),
			},
			Evidence: candidate.Evidence,
		}
		switch {
		case score > bestScore:
			best, bestScore, ambiguous = target, score, false
		case score == bestScore && best != nil && best.EntityID != entityID:
			ambiguous = true
		}
	}
	if bestScore < 70 || ambiguous {
		return nil
	}
	return best
}

func primaryEntityLabelScore(wanted, rawLabel string) int {
	label := normalizedIdentityText(rawLabel)
	if wanted == "" || label == "" {
		return 0
	}
	if label == wanted {
		return 100
	}
	shorter, longer := len([]rune(label)), len([]rune(wanted))
	if shorter > longer {
		shorter, longer = longer, shorter
	}
	// A contained name is useful for titles such as "Microsoft Semantic
	// Kernel", but short/generic fragments ("AI", "Wiki") must never become
	// an authoritative primary binding merely because they occur in the title.
	if shorter >= 3 && shorter*100 >= longer*55 &&
		(strings.Contains(wanted, label) || strings.Contains(label, wanted)) {
		return 75
	}
	return 0
}

func inlineNodesWithEntityReferences(text string, targets []entityReferenceTarget) ([]*ast.InlineNode, error) {
	ctx := newInlineCompileContext(uuid.Nil, nil, targets, nil, nil)
	return inlineNodesWithCompileContext(text, ctx)
}

func inlineNodesWithCompileContext(text string, ctx *inlineCompileContext) ([]*ast.InlineNode, error) {
	if text == "" {
		return []*ast.InlineNode{}, nil
	}
	if strings.TrimSpace(text) == "" {
		return []*ast.InlineNode{{Type: ast.InlineText, Text: text}}, nil
	}
	segments := parseFormattedInlineSegments(text)
	result := make([]*ast.InlineNode, 0, max(4, len(segments)))
	for _, seg := range segments {
		switch seg.kind {
		case inlineSegmentCode:
			result = append(result, &ast.InlineNode{Type: ast.InlineCode, Text: seg.text})
		case inlineSegmentMath:
			result = append(result, &ast.InlineNode{Type: ast.InlineMath, Expression: seg.text})
		case inlineSegmentBold:
			nodes, err := weaveReferencesIntoText(seg.text, []ast.Mark{ast.MarkBold}, ctx)
			if err != nil {
				return nil, err
			}
			result = append(result, nodes...)
		default:
			nodes, err := weaveReferencesIntoText(seg.text, nil, ctx)
			if err != nil {
				return nil, err
			}
			result = append(result, nodes...)
		}
	}
	if len(result) == 0 {
		return []*ast.InlineNode{{Type: ast.InlineText, Text: text}}, nil
	}
	return result, nil
}

func weaveReferencesIntoText(
	text string,
	marks []ast.Mark,
	ctx *inlineCompileContext,
) ([]*ast.InlineNode, error) {
	if text == "" {
		return nil, nil
	}
	if ctx == nil || (len(ctx.pageTargets) == 0 && len(ctx.entityTargets) == 0) || strings.TrimSpace(text) == "" {
		return appendMarkedTextNode(nil, text, marks), nil
	}
	runes := []rune(text)
	result := make([]*ast.InlineNode, 0, 4)
	start := 0
	for start < len(runes) {
		matchStart, matchEnd, pageMatch, entityMatch, isPage, found := nextInlineReference(runes, start, ctx)
		if !found {
			result = appendMarkedTextNode(result, string(runes[start:]), marks)
			break
		}
		result = appendMarkedTextNode(result, string(runes[start:matchStart]), marks)
		displayText := string(runes[matchStart:matchEnd])
		if isPage {
			result = append(result, &ast.InlineNode{
				Type:         ast.InlinePageReference,
				TargetPageID: pageMatch.PageID.String(),
				DisplayText:  displayText,
			})
			ctx.usedPages[pageMatch.PageID] = true
			if pageMatch.EntityID != uuid.Nil {
				ctx.usedEntities[pageMatch.EntityID] = true
			}
		} else {
			node, err := ast.NewEntityRefNode(entityMatch.EntityID.String(), displayText)
			if err != nil {
				return nil, err
			}
			result = append(result, node)
			ctx.usedEntities[entityMatch.EntityID] = true
		}
		start = matchEnd
	}
	return result, nil
}

func nextInlineReference(
	text []rune,
	start int,
	ctx *inlineCompileContext,
) (int, int, pageReferenceTarget, entityReferenceTarget, bool, bool) {
	bestStart, bestEnd := len(text)+1, 0
	var bestPage pageReferenceTarget
	var bestEntity entityReferenceTarget
	bestIsPage := false

	for _, target := range ctx.pageTargets {
		if target.PageID == uuid.Nil || target.PageID == ctx.sourcePageID || ctx.usedPages[target.PageID] {
			continue
		}
		label := []rune(target.Label)
		if len(label) == 0 || start+len(label) > len(text) {
			continue
		}
		for index := start; index+len(label) <= len(text); index++ {
			if !runesEqualFold(text[index:index+len(label)], label) ||
				!entityReferenceBoundary(text, index, index+len(label)) {
				continue
			}
			end := index + len(label)
			if index < bestStart || (index == bestStart && end-index > bestEnd-bestStart) {
				bestStart, bestEnd, bestPage, bestIsPage = index, end, target, true
			}
			break
		}
	}

	for _, target := range ctx.entityTargets {
		if target.EntityID == uuid.Nil || ctx.usedEntities[target.EntityID] {
			continue
		}
		label := []rune(target.Label)
		if len(label) == 0 || start+len(label) > len(text) {
			continue
		}
		for index := start; index+len(label) <= len(text); index++ {
			if !runesEqualFold(text[index:index+len(label)], label) ||
				!entityReferenceBoundary(text, index, index+len(label)) {
				continue
			}
			end := index + len(label)
			// At the exact same span, prefer a resolved page_reference over an
			// entity_reference so readers can navigate directly and backlinks form.
			if index < bestStart || (index == bestStart && end-index > bestEnd-bestStart) {
				bestStart, bestEnd, bestEntity, bestIsPage = index, end, target, false
			}
			break
		}
	}

	return bestStart, bestEnd, bestPage, bestEntity, bestIsPage, bestStart <= len(text)
}

func runesEqualFold(left, right []rune) bool {
	return len(left) == len(right) && strings.EqualFold(string(left), string(right))
}

func entityReferenceBoundary(text []rune, start, end int) bool {
	if start > 0 && isWordRune(text[start-1]) && isWordRune(text[start]) {
		return false
	}
	if end < len(text) && isWordRune(text[end-1]) && isWordRune(text[end]) {
		return false
	}
	return true
}

func isWordRune(value rune) bool {
	return (unicode.IsLetter(value) || unicode.IsDigit(value) || value == '_') &&
		!unicode.In(value, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func appendTextNode(nodes []*ast.InlineNode, value string) []*ast.InlineNode {
	return appendMarkedTextNode(nodes, value, nil)
}

func appendMarkedTextNode(nodes []*ast.InlineNode, value string, marks []ast.Mark) []*ast.InlineNode {
	if value == "" {
		return nodes
	}
	node := &ast.InlineNode{Type: ast.InlineText, Text: value}
	if len(marks) > 0 {
		node.Marks = append([]ast.Mark(nil), marks...)
	}
	return append(nodes, node)
}
