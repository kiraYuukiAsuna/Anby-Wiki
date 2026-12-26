package importer

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ast"
)

func rankedEntityCandidates(candidates *Candidates, limit int) []EntityCandidate {
	if candidates == nil || limit <= 0 {
		return nil
	}
	result := append([]EntityCandidate(nil), candidates.Entities...)
	sort.SliceStable(result, func(i, j int) bool {
		if len(result[i].Evidence) != len(result[j].Evidence) {
			return len(result[i].Evidence) > len(result[j].Evidence)
		}
		if result[i].Confidence != result[j].Confidence {
			return result[i].Confidence > result[j].Confidence
		}
		return normalizedIdentityText(result[i].Label) < normalizedIdentityText(result[j].Label)
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result
}

// normalizeCandidatesForUse repairs cross-batch identity drift without
// mutating the immutable extraction row. Models commonly emit an abbreviated
// person or organization in one source window and its full name in another;
// treating those spellings as independent Entities creates duplicate graph
// nodes and can also duplicate Claims that refer to them.
func normalizeCandidatesForUse(input *Candidates) *Candidates {
	if input == nil {
		return nil
	}
	result := &Candidates{
		SchemaVersion: input.SchemaVersion, SourceVersionID: input.SourceVersionID,
		Entities: []EntityCandidate{}, Claims: []ClaimCandidate{},
		QualityScore: input.QualityScore, PromptInjectionDetected: input.PromptInjectionDetected,
	}
	prepared := make([]EntityCandidate, 0, len(input.Entities))
	for _, raw := range input.Entities {
		if raw.CandidateID == uuid.Nil || strings.TrimSpace(raw.TypeKey) == "" || strings.TrimSpace(raw.Label) == "" {
			continue
		}
		candidate := raw
		candidate.Description = strings.TrimSpace(candidate.Description)
		candidate.Aliases = expandParentheticalAliases(candidate.Label, mergeAliases(nil, candidate.Aliases))
		candidate.Evidence = mergeCandidateEvidence(nil, candidate.Evidence)
		prepared = append(prepared, candidate)
	}
	remappedIDs := make(map[uuid.UUID]uuid.UUID, len(prepared))
	for _, candidate := range prepared {
		if index, ok := matchingEntityCandidate(result.Entities, candidate, prepared); ok {
			canonicalID := result.Entities[index].CandidateID
			remappedIDs[candidate.CandidateID] = canonicalID
			mergeEntityCandidate(&result.Entities[index], candidate)
			continue
		}
		remappedIDs[candidate.CandidateID] = candidate.CandidateID
		result.Entities = append(result.Entities, candidate)
	}

	types := make(map[uuid.UUID]string, len(result.Entities))
	entities := make(map[uuid.UUID]EntityCandidate, len(result.Entities))
	for _, candidate := range result.Entities {
		types[candidate.CandidateID] = normalizedPlanText(candidate.TypeKey)
		entities[candidate.CandidateID] = candidate
	}
	claimKeys := map[string]bool{}
	for _, raw := range input.Claims {
		candidate := raw
		if !remapClaimCandidate(&candidate, remappedIDs) || claimCandidateSelfReferential(candidate) ||
			!claimCandidateTypeSafe(candidate, types) || !claimCandidateRelationExplicit(candidate, entities) {
			continue
		}
		candidate.Evidence = mergeCandidateEvidence(nil, candidate.Evidence)
		key, err := normalizedClaimKey(candidate)
		if err != nil || claimKeys[key] {
			continue
		}
		claimKeys[key] = true
		result.Claims = append(result.Claims, candidate)
	}
	return result
}

// claimCandidateRelationExplicit applies conservative evidence guards to
// semantic relations that models commonly infer from nearby work mentions.
// Page prose is retained when a Claim is dropped, so requiring an explicit
// directional phrase improves graph precision without losing source content.
func claimCandidateRelationExplicit(candidate ClaimCandidate, entities map[uuid.UUID]EntityCandidate) bool {
	if candidate.PropertyKey != "instance_of" &&
		candidate.PropertyKey != "updates" &&
		candidate.PropertyKey != "obsoletes" {
		return true
	}
	if candidate.Subject.CandidateID != nil {
		valueID, referencesCandidate, valid := claimValueCandidateReference(candidate.Value)
		subject, subjectFound := entities[*candidate.Subject.CandidateID]
		value, valueFound := entities[valueID]
		if !valid || !referencesCandidate || !subjectFound || !valueFound {
			return false
		}
		for _, item := range candidate.Evidence {
			if candidate.PropertyKey == "instance_of" &&
				evidenceExplicitlyClassifies(item.Quotation, subject, value) {
				return true
			}
			if candidate.PropertyKey != "instance_of" &&
				claimEvidenceExplicitlyRelatesWorks(
					item, subject, value, candidate.PropertyKey, entities,
				) {
				return true
			}
		}
		return false
	}
	if candidate.PropertyKey != "instance_of" {
		return false
	}
	for _, item := range candidate.Evidence {
		text := " " + strings.ToLower(strings.Join(strings.Fields(item.Quotation), " ")) + " "
		for _, marker := range []string{
			" is a ", " is an ", " is the ", " are a ", " are an ",
			" type of ", " kind of ", " class of ", " instance of ",
			"是一种", "是一个", "是一类", "属于一种", "属于一类", "为一种",
		} {
			if strings.Contains(text, marker) {
				return true
			}
		}
	}
	return false
}

func claimEvidenceExplicitlyRelatesWorks(
	evidence CandidateEvidence,
	subject EntityCandidate,
	value EntityCandidate,
	property string,
	entities map[uuid.UUID]EntityCandidate,
) bool {
	if evidenceExplicitlyRelatesWorks(evidence.Quotation, subject, value, property) {
		return true
	}
	if !pronounEvidenceExplicitlyRelatesValue(evidence.Quotation, value, property) {
		return false
	}

	const maximumSubjectDistance = 240
	subjectEnd := -1
	for _, item := range subject.Evidence {
		if item.ChunkID != evidence.ChunkID || item.CharEnd > evidence.CharStart ||
			evidence.CharStart-item.CharEnd > maximumSubjectDistance ||
			!evidenceNamesEntity(item.Quotation, subject) {
			continue
		}
		subjectEnd = max(subjectEnd, item.CharEnd)
	}
	if subjectEnd < 0 {
		return false
	}
	for _, other := range entities {
		if other.CandidateID == subject.CandidateID || other.CandidateID == value.CandidateID ||
			normalizedPlanText(other.TypeKey) != "work" {
			continue
		}
		for _, item := range other.Evidence {
			if item.ChunkID == evidence.ChunkID && item.CharEnd > subjectEnd &&
				item.CharStart < evidence.CharStart {
				return false
			}
		}
	}
	return true
}

func pronounEvidenceExplicitlyRelatesValue(
	quotation string,
	value EntityCandidate,
	property string,
) bool {
	text := normalizedIdentityText(quotation)
	for valueName := range entityCandidateNames(value) {
		patterns := []string{"it updates " + valueName}
		if property == "obsoletes" {
			patterns = []string{
				"it obsoletes " + valueName,
				"it supersedes " + valueName,
				"it replaces " + valueName,
			}
		}
		patterns = append(patterns, "it updates and obsoletes "+valueName)
		for _, pattern := range patterns {
			if text == pattern || strings.HasPrefix(text, pattern+" ") {
				return true
			}
		}
	}
	return false
}

func evidenceNamesEntity(quotation string, entity EntityCandidate) bool {
	text := " " + normalizedIdentityText(quotation) + " "
	for name := range entityCandidateNames(entity) {
		if strings.Contains(text, " "+name+" ") {
			return true
		}
	}
	return false
}

func evidenceExplicitlyRelatesWorks(
	quotation string,
	subject EntityCandidate,
	value EntityCandidate,
	property string,
) bool {
	markers := []string{"updates"}
	if property == "obsoletes" {
		markers = []string{"obsoletes", "supersedes", "replaces"}
	}
	text := " " + normalizedIdentityText(quotation) + " "
	for subjectName := range entityCandidateNames(subject) {
		for valueName := range entityCandidateNames(value) {
			for _, marker := range markers {
				if strings.Contains(
					text,
					" "+subjectName+" "+marker+" "+valueName+" ",
				) || strings.Contains(
					text,
					" "+subjectName+" updates and obsoletes "+valueName+" ",
				) {
					return true
				}
			}
		}
	}
	compact := strings.ReplaceAll(text, " ", "")
	for subjectName := range entityCandidateNames(subject) {
		for valueName := range entityCandidateNames(value) {
			subjectName = strings.ReplaceAll(subjectName, " ", "")
			valueName = strings.ReplaceAll(valueName, " ", "")
			markers := []string{"更新", "修订"}
			if property == "obsoletes" {
				markers = []string{"废止", "取代", "替代"}
			}
			for _, marker := range markers {
				if strings.Contains(
					compact,
					subjectName+marker+valueName,
				) {
					return true
				}
			}
		}
	}
	return false
}

func evidenceExplicitlyClassifies(quotation string, subject, value EntityCandidate) bool {
	text := " " + normalizedIdentityText(quotation) + " "
	for subjectName := range entityCandidateNames(subject) {
		for valueName := range entityCandidateNames(value) {
			for _, marker := range []string{
				" is a type of ", " is a kind of ", " is an instance of ",
				" is a ", " is an ", " is the ", " are a ", " are an ",
			} {
				if strings.Contains(text, " "+subjectName+marker+valueName+" ") {
					return true
				}
			}
			compact := strings.ReplaceAll(text, " ", "")
			for _, marker := range []string{"是一种", "是一个", "是一类", "属于一种", "属于一类", "为一种"} {
				if strings.Contains(compact, strings.ReplaceAll(subjectName, " ", "")+
					marker+strings.ReplaceAll(valueName, " ", "")) {
					return true
				}
			}
		}
	}
	return false
}

func claimCandidateSelfReferential(candidate ClaimCandidate) bool {
	var value struct {
		EntityCandidateID *uuid.UUID `json:"entity_candidate_id"`
		EntityID          *uuid.UUID `json:"entity_id"`
	}
	if json.Unmarshal(candidate.Value, &value) != nil {
		return false
	}
	if candidate.Subject.CandidateID != nil && value.EntityCandidateID != nil {
		return *candidate.Subject.CandidateID == *value.EntityCandidateID
	}
	if candidate.Subject.EntityID != nil && value.EntityID != nil {
		return *candidate.Subject.EntityID == *value.EntityID
	}
	return false
}

func matchingEntityCandidate(existing []EntityCandidate, incoming EntityCandidate, all []EntityCandidate) (int, bool) {
	matches := make([]int, 0, 2)
	for index := range existing {
		if entityCandidatesEquivalent(existing[index], incoming) ||
			personAbbreviationMergeAllowed(existing[index], incoming, all) {
			matches = append(matches, index)
		}
	}
	// An abbreviated name is merged only when it has one unambiguous typed
	// destination. "M. Jones" must not collapse two distinct full names.
	return func() (int, bool) {
		if len(matches) != 1 {
			return 0, false
		}
		return matches[0], true
	}()
}

func entityCandidatesEquivalent(left, right EntityCandidate) bool {
	if normalizedPlanText(left.TypeKey) != normalizedPlanText(right.TypeKey) {
		return false
	}
	leftNames, rightNames := entityCandidateNames(left), entityCandidateNames(right)
	for name := range leftNames {
		if rightNames[name] {
			return true
		}
	}
	return false
}

func entityCandidateNames(candidate EntityCandidate) map[string]bool {
	result := map[string]bool{}
	for _, value := range append([]string{candidate.Label}, candidate.Aliases...) {
		if key := normalizedIdentityText(value); key != "" {
			result[key] = true
		}
	}
	return result
}

func normalizedIdentityText(value string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(value)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' && r != '#'
	})
	return strings.Join(parts, " ")
}

func personAbbreviationMergeAllowed(left, right EntityCandidate, all []EntityCandidate) bool {
	if normalizedPlanText(left.TypeKey) != "person" ||
		normalizedPlanText(right.TypeKey) != "person" {
		return false
	}
	if !personCandidatesCompatible(left, right) {
		return false
	}
	if personCandidateHasAbbreviatedName(left) == personCandidateHasAbbreviatedName(right) {
		return false
	}
	abbreviated := left
	full := right
	if personCandidateHasAbbreviatedName(right) {
		abbreviated, full = right, left
	}
	if !personCandidateHasFullCompatibleName(full, abbreviated) {
		return false
	}
	compatibleFullCandidates := map[uuid.UUID]bool{}
	for _, candidate := range all {
		if normalizedPlanText(candidate.TypeKey) != "person" ||
			!personCandidateHasFullCompatibleName(candidate, abbreviated) {
			continue
		}
		compatibleFullCandidates[candidate.CandidateID] = true
	}
	return len(compatibleFullCandidates) == 1
}

func personCandidatesCompatible(left, right EntityCandidate) bool {
	for _, leftName := range entityPersonNames(left) {
		for _, rightName := range entityPersonNames(right) {
			if personNamesCompatible(leftName, rightName) {
				return true
			}
		}
	}
	return false
}

func personCandidateHasFullCompatibleName(candidate, abbreviated EntityCandidate) bool {
	for _, fullName := range entityPersonNames(candidate) {
		if !personNameHasFullGiven(fullName) {
			continue
		}
		for _, shortName := range entityPersonNames(abbreviated) {
			if personNameHasAbbreviatedGiven(shortName) &&
				personNamesCompatible(fullName, shortName) {
				return true
			}
		}
	}
	return false
}

func personCandidateHasAbbreviatedName(candidate EntityCandidate) bool {
	for _, name := range entityPersonNames(candidate) {
		if personNameHasAbbreviatedGiven(name) {
			return true
		}
	}
	return false
}

func entityPersonNames(candidate EntityCandidate) []string {
	values := append([]string{candidate.Label}, candidate.Aliases...)
	result := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		key := normalizedIdentityText(value)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, value)
	}
	return result
}

func personNameHasAbbreviatedGiven(name string) bool {
	parts := strings.Fields(normalizedIdentityText(name))
	return len(parts) >= 2 && utf8.RuneCountInString(parts[0]) == 1
}

func personNameHasFullGiven(name string) bool {
	parts := strings.Fields(normalizedIdentityText(name))
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts[:len(parts)-1] {
		if utf8.RuneCountInString(part) > 1 {
			return true
		}
	}
	return false
}

func personNamesCompatible(left, right string) bool {
	a, b := strings.Fields(normalizedIdentityText(left)), strings.Fields(normalizedIdentityText(right))
	if len(a) < 2 || len(b) < 2 || a[len(a)-1] != b[len(b)-1] {
		return false
	}
	aGiven, bGiven := a[:len(a)-1], b[:len(b)-1]
	if !abbreviatedGivenNames(aGiven) && !abbreviatedGivenNames(bGiven) {
		return false
	}
	limit := min(len(aGiven), len(bGiven))
	for index := 0; index < limit; index++ {
		if firstRune(aGiven[index]) != firstRune(bGiven[index]) {
			return false
		}
		if utf8.RuneCountInString(aGiven[index]) > 1 && utf8.RuneCountInString(bGiven[index]) > 1 &&
			aGiven[index] != bGiven[index] {
			return false
		}
	}
	return limit > 0
}

func abbreviatedGivenNames(values []string) bool {
	for _, value := range values {
		if utf8.RuneCountInString(value) == 1 {
			return true
		}
	}
	return false
}

func firstRune(value string) rune {
	result, _ := utf8.DecodeRuneInString(value)
	return result
}

func mergeEntityCandidate(existing *EntityCandidate, incoming EntityCandidate) {
	if existing == nil {
		return
	}
	aliases := append([]string{}, existing.Aliases...)
	if preferEntityLabel(incoming.TypeKey, incoming.Label, existing.Label) {
		aliases = append(aliases, existing.Label)
		existing.Label = incoming.Label
	} else {
		aliases = append(aliases, incoming.Label)
	}
	aliases = append(aliases, incoming.Aliases...)
	existing.Aliases = mergeAliases(nil, aliases)
	filtered := existing.Aliases[:0]
	for _, alias := range existing.Aliases {
		if !strings.EqualFold(strings.TrimSpace(alias), strings.TrimSpace(existing.Label)) {
			filtered = append(filtered, alias)
		}
	}
	existing.Aliases = filtered
	if utf8.RuneCountInString(strings.TrimSpace(incoming.Description)) >
		utf8.RuneCountInString(strings.TrimSpace(existing.Description)) {
		existing.Description = strings.TrimSpace(incoming.Description)
	}
	existing.Evidence = mergeCandidateEvidence(existing.Evidence, incoming.Evidence)
	existing.Confidence = max(existing.Confidence, incoming.Confidence)
}

func preferEntityLabel(typeKey, incoming, existing string) bool {
	if base, _, ok := splitParentheticalAlias(existing); ok &&
		normalizedIdentityText(incoming) == normalizedIdentityText(base) {
		return true
	}
	typeKey = normalizedPlanText(typeKey)
	if typeKey == "person" {
		existingParts := strings.Fields(normalizedIdentityText(existing))
		incomingParts := strings.Fields(normalizedIdentityText(incoming))
		if len(existingParts) < 2 || len(incomingParts) < 2 {
			return false
		}
		return personLabelInformation(incomingParts[:len(incomingParts)-1]) >
			personLabelInformation(existingParts[:len(existingParts)-1])
	}
	if typeKey == "organization" {
		return looksLikeAcronym(existing) && !looksLikeAcronym(incoming)
	}
	return false
}

func personLabelInformation(givenNames []string) int {
	score := 0
	for _, value := range givenNames {
		length := utf8.RuneCountInString(value)
		if length > 1 {
			score += length
		}
	}
	return score
}

func looksLikeAcronym(value string) bool {
	letters, lower := 0, false
	for _, r := range strings.TrimSpace(value) {
		if !unicode.IsLetter(r) {
			continue
		}
		letters++
		lower = lower || unicode.IsLower(r)
	}
	return letters >= 2 && letters <= 12 && !lower
}

func remapClaimCandidate(candidate *ClaimCandidate, remapped map[uuid.UUID]uuid.UUID) bool {
	if candidate == nil || candidate.CandidateID == uuid.Nil {
		return false
	}
	if candidate.Subject.CandidateID != nil {
		mapped, ok := remapped[*candidate.Subject.CandidateID]
		if !ok {
			return false
		}
		candidate.Subject.CandidateID = &mapped
	}
	valueID, referencesCandidate, valid := claimValueCandidateReference(candidate.Value)
	if !valid {
		return false
	}
	if referencesCandidate {
		mapped, ok := remapped[valueID]
		if !ok {
			return false
		}
		candidate.Value, _ = json.Marshal(map[string]uuid.UUID{"entity_candidate_id": mapped})
	}
	return true
}

// claimCandidateTypeSafe is a deterministic backstop for relation direction.
// It deliberately drops an unsupported relation instead of guessing a repair;
// exact evidence proves the words, but not that a model chose the right
// subject/property/value semantics.
func claimCandidateTypeSafe(candidate ClaimCandidate, types map[uuid.UUID]string) bool {
	subjectType := ""
	if candidate.Subject.CandidateID != nil {
		subjectType = types[*candidate.Subject.CandidateID]
		if subjectType == "" {
			return false
		}
	}
	valueType := ""
	if valueID, referencesCandidate, valid := claimValueCandidateReference(candidate.Value); !valid {
		return false
	} else if referencesCandidate {
		valueType = types[valueID]
		if valueType == "" {
			return false
		}
	}
	// Existing authoritative Entity IDs are checked by the classifier and
	// knowledge service. Apply every constraint for which the candidate type is
	// known, without guessing the missing side.
	switch normalizedPlanText(candidate.PropertyKey) {
	case "author":
		return (subjectType == "" || subjectType == "work") &&
			(valueType == "" || oneOf(valueType, "person", "organization"))
	case "developer":
		return (subjectType == "" || oneOf(subjectType, "software", "product")) &&
			(valueType == "" || oneOf(valueType, "person", "organization"))
	case "manufacturer":
		return (subjectType == "" || subjectType == "product") &&
			(valueType == "" || valueType == "organization")
	case "voice_actor":
		return (subjectType == "" || subjectType == "character") &&
			(valueType == "" || valueType == "person")
	case "located_in":
		return (subjectType == "" || oneOf(subjectType, "place", "organization", "event")) &&
			(valueType == "" || valueType == "place")
	case "part_of":
		// A work can belong to a work/series, but an issuing or publishing
		// organization is not its container. Keep this deterministic guard even
		// when a provider ignores the prompt's issued_by instruction.
		if subjectType == "work" && valueType == "organization" {
			return false
		}
		return (subjectType == "" || oneOf(subjectType, "organization", "place", "work", "event", "product", "concept", "software", "species")) &&
			(valueType == "" || oneOf(valueType, "organization", "place", "work", "event", "product", "concept", "software"))
	case "issued_by":
		return (subjectType == "" || subjectType == "work") &&
			(valueType == "" || valueType == "organization")
	case "updates", "obsoletes":
		return (subjectType == "" || subjectType == "work") &&
			(valueType == "" || valueType == "work")
	case "document_identifier", "document_category", "document_status":
		return subjectType == "" || subjectType == "work"
	case "instance_of":
		return valueType == "" || oneOf(valueType, "concept", "species")
	case "release_date":
		return subjectType == "" || oneOf(subjectType, "work", "product", "software")
	case "affiliated_with":
		return (subjectType == "" || oneOf(subjectType, "person", "character", "organization")) &&
			(valueType == "" || valueType == "organization")
	case "founder":
		return (subjectType == "" || oneOf(subjectType, "organization", "product", "event")) &&
			(valueType == "" || oneOf(valueType, "person", "organization"))
	case "creator":
		return (subjectType == "" || oneOf(subjectType, "character", "concept", "software", "product", "work")) &&
			(valueType == "" || oneOf(valueType, "person", "organization"))
	case "inception_date":
		return subjectType == "" || oneOf(subjectType, "organization", "event", "place", "concept")
	case "role_or_occupation":
		return (subjectType == "" || oneOf(subjectType, "person", "character")) &&
			validShortStringClaimValue(candidate.Value)
	case "programming_language":
		return (subjectType == "" || subjectType == "software") &&
			validShortStringClaimValue(candidate.Value)
	case "license", "version", "platform":
		return (subjectType == "" || oneOf(subjectType, "software", "work", "product")) &&
			validShortStringClaimValue(candidate.Value)
	case "depends_on":
		return (subjectType == "" || oneOf(subjectType, "software", "product", "work", "concept")) &&
			(valueType == "" || oneOf(valueType, "software", "product", "work", "concept"))
	case "participant":
		return (subjectType == "" || subjectType == "event") &&
			(valueType == "" || oneOf(valueType, "person", "organization", "character"))
	case "official_url":
		return (subjectType == "" || oneOf(subjectType, "organization", "software", "product", "work", "event")) &&
			validHTTPURLClaimValue(candidate.Value)
	default:
		return true
	}
}

func validShortStringClaimValue(raw json.RawMessage) bool {
	var value struct {
		String *string `json:"string"`
	}
	if json.Unmarshal(raw, &value) != nil || value.String == nil {
		return false
	}
	trimmed := strings.TrimSpace(*value.String)
	return trimmed != "" && utf8.RuneCountInString(trimmed) <= 200
}

func validHTTPURLClaimValue(raw json.RawMessage) bool {
	var value struct {
		String *string `json:"string"`
	}
	if json.Unmarshal(raw, &value) != nil || value.String == nil {
		return false
	}
	trimmed := strings.TrimSpace(*value.String)
	lower := strings.ToLower(trimmed)
	return (strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")) &&
		!strings.ContainsAny(trimmed, " \t\r\n") && len(trimmed) <= 2048
}

func expandParentheticalAliases(label string, aliases []string) []string {
	base, inner, ok := splitParentheticalAlias(label)
	if !ok {
		return aliases
	}
	extra := []string{base}
	if !isDisambiguationQualifier(inner) {
		extra = append(extra, inner)
	}
	merged := mergeAliases(aliases, extra)
	filtered := merged[:0]
	for _, alias := range merged {
		if !strings.EqualFold(strings.TrimSpace(alias), strings.TrimSpace(label)) {
			filtered = append(filtered, alias)
		}
	}
	return filtered
}

func splitParentheticalAlias(label string) (string, string, bool) {
	trimmed := strings.TrimSpace(label)
	pairs := [][2]string{{"(", ")"}, {"（", "）"}}
	for _, pair := range pairs {
		if !strings.HasSuffix(trimmed, pair[1]) {
			continue
		}
		openIdx := strings.LastIndex(trimmed, pair[0])
		if openIdx <= 0 {
			continue
		}
		base := strings.TrimSpace(trimmed[:openIdx])
		inner := strings.TrimSpace(trimmed[openIdx+len(pair[0]) : len(trimmed)-len(pair[1])])
		if utf8.RuneCountInString(base) < 2 || utf8.RuneCountInString(inner) < 2 ||
			utf8.RuneCountInString(inner) > 80 || strings.ContainsAny(inner, "()（）") {
			continue
		}
		return base, inner, true
	}
	return "", "", false
}

func isDisambiguationQualifier(value string) bool {
	key := normalizedIdentityText(value)
	if key == "" {
		return true
	}
	switch key {
	case "person", "organization", "place", "work", "character", "event", "product",
		"concept", "species", "software", "topic", "other", "disambiguation",
		"optional", "draft", "deprecated", "experimental",
		"人物", "组织", "地点", "作品", "角色", "事件", "产品", "概念", "物种", "软件", "消歧义":
		return true
	}
	allDigitsOrPunct := true
	for _, r := range strings.TrimSpace(value) {
		if !unicode.IsDigit(r) && r != '-' && r != '/' && r != '.' && !unicode.IsSpace(r) {
			allDigitsOrPunct = false
			break
		}
	}
	return allDigitsOrPunct
}

func oneOf(value string, candidates ...string) bool {
	for _, candidate := range candidates {
		if value == candidate {
			return true
		}
	}
	return false
}

// selectCandidatesForPlan prevents an extraction batch from turning every
// bibliographic mention into an authoritative graph write. Actionable page
// routes choose the graph seeds. A routed article may also retain explicitly
// mentioned, evidence-backed candidates so the composed page can render entity
// references for named concepts, works, products, organizations, software, and
// places that are part of the article body. Valid Claims may then pull in their
// dependent value Entity. The source profile is a discovery aid, not write
// authority: otherwise incidental authors and cited works become disconnected
// Entities even when the article body never mentions them.
func selectCandidatesForPlan(candidates *Candidates, plan *ImportPlan) *Candidates {
	if candidates == nil {
		return nil
	}
	result := &Candidates{
		SchemaVersion: candidates.SchemaVersion, SourceVersionID: candidates.SourceVersionID,
		Entities: []EntityCandidate{}, Claims: []ClaimCandidate{},
		QualityScore: candidates.QualityScore, PromptInjectionDetected: candidates.PromptInjectionDetected,
	}
	if plan == nil {
		return result
	}
	selected := map[uuid.UUID]bool{}
	ambiguousLabels := map[string]bool{}
	labelCounts := map[string]int{}
	for _, candidate := range candidates.Entities {
		if key := normalizedIdentityText(candidate.Label); key != "" {
			labelCounts[key]++
			if labelCounts[key] > 1 {
				ambiguousLabels[key] = true
			}
		}
	}
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate && route.Action != RouteLink {
			continue
		}
		title := normalizedIdentityText(route.Title)
		exact := make([]uuid.UUID, 0, 1)
		for _, candidate := range candidates.Entities {
			if normalizedIdentityText(candidate.Label) == title {
				exact = append(exact, candidate.CandidateID)
			}
		}
		exactMatched := false
		if len(exact) == 1 {
			selected[exact[0]] = true
			exactMatched = true
		} else if len(exact) > 1 {
			continue
		}
		if !exactMatched {
			wanted := map[string]bool{}
			addPlanIdentityKeys(wanted, route.Title)
			for _, candidate := range candidates.Entities {
				for name := range entityCandidateNames(candidate) {
					if wanted[name] {
						selected[candidate.CandidateID] = true
						break
					}
				}
			}
		}
		for _, candidate := range rankedEntityCandidates(candidates, 64) {
			if len(selected) >= 32 {
				break
			}
			if selected[candidate.CandidateID] || !routeMentionsEntityCandidate(route, candidate) {
				continue
			}
			selected[candidate.CandidateID] = true
		}
	}

	// Retain verified co-subjects and Claim-bearing entities that are explicitly
	// discussed in drafted page prose, while still excluding profile-only or
	// bibliographic names that never entered any actionable page body.
	bodyProse := actionablePlanProse(plan)
	if bodyProse != "" {
		subjectKeys := map[string]bool{}
		for _, subject := range plan.Profile.Subjects {
			addPlanIdentityKeys(subjectKeys, subject.Title)
		}
		claimParticipants := map[uuid.UUID]bool{}
		for _, claim := range candidates.Claims {
			if len(claim.Evidence) == 0 {
				continue
			}
			if claim.Subject.CandidateID != nil {
				claimParticipants[*claim.Subject.CandidateID] = true
			}
		}
		for _, candidate := range candidates.Entities {
			if selected[candidate.CandidateID] || len(candidate.Evidence) == 0 ||
				candidate.Confidence < 0.70 || ambiguousLabels[normalizedIdentityText(candidate.Label)] {
				continue
			}
			inSubjects := false
			for name := range entityCandidateNames(candidate) {
				if subjectKeys[name] {
					inSubjects = true
					break
				}
			}
			if !inSubjects && (!claimParticipants[candidate.CandidateID] || candidate.Confidence < 0.75) {
				continue
			}
			if proseMentionsEntityCandidate(bodyProse, candidate) {
				selected[candidate.CandidateID] = true
			}
		}
	}

	byID := make(map[uuid.UUID]EntityCandidate, len(candidates.Entities))
	for _, candidate := range candidates.Entities {
		byID[candidate.CandidateID] = candidate
	}
	// Two passes allow secondary prose-grounded entities to pull in their valid
	// Entity-valued Claims without unbounded graph expansion.
	for pass := 0; pass < 2; pass++ {
		added := false
		for _, candidate := range candidates.Claims {
			if candidate.Subject.CandidateID != nil && !selected[*candidate.Subject.CandidateID] {
				continue
			}
			if candidate.Subject.CandidateID == nil && candidate.Subject.EntityID == nil {
				continue
			}
			if valueID, referencesCandidate, valid := claimValueCandidateReference(candidate.Value); !valid {
				continue
			} else if referencesCandidate {
				if _, ok := byID[valueID]; !ok {
					continue
				}
				if !selected[valueID] {
					selected[valueID] = true
					added = true
				}
			}
		}
		if !added {
			break
		}
	}
	for _, candidate := range candidates.Claims {
		if candidate.Subject.CandidateID != nil && !selected[*candidate.Subject.CandidateID] {
			continue
		}
		if candidate.Subject.CandidateID == nil && candidate.Subject.EntityID == nil {
			continue
		}
		if valueID, referencesCandidate, valid := claimValueCandidateReference(candidate.Value); !valid {
			continue
		} else if referencesCandidate {
			if _, ok := byID[valueID]; !ok {
				continue
			}
		}
		result.Claims = append(result.Claims, candidate)
	}
	for _, candidate := range candidates.Entities {
		if selected[candidate.CandidateID] {
			result.Entities = append(result.Entities, candidate)
		}
	}
	return result
}

func actionablePlanProse(plan *ImportPlan) string {
	if plan == nil {
		return ""
	}
	var builder strings.Builder
	for _, route := range plan.Routes {
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		for _, block := range route.Blocks {
			if block.Type == string(ast.BlockHeading) {
				continue
			}
			if text := plannedBlockText(block); text != "" {
				if builder.Len() > 0 {
					builder.WriteByte('\n')
				}
				builder.WriteString(text)
			}
		}
	}
	return builder.String()
}

func proseMentionsEntityCandidate(prose string, candidate EntityCandidate) bool {
	runes := []rune(prose)
	if len(runes) == 0 {
		return false
	}
	for _, rawName := range append([]string{candidate.Label}, candidate.Aliases...) {
		name := strings.TrimSpace(rawName)
		labelRunes := []rune(name)
		if len(labelRunes) < 2 || len(labelRunes) > len(runes) {
			continue
		}
		for idx := 0; idx+len(labelRunes) <= len(runes); idx++ {
			if runesEqualFold(runes[idx:idx+len(labelRunes)], labelRunes) &&
				entityReferenceBoundary(runes, idx, idx+len(labelRunes)) {
				return true
			}
		}
	}
	return false
}

func addPlanIdentityKeys(destination map[string]bool, value string) {
	if destination == nil {
		return
	}
	if key := normalizedIdentityText(value); key != "" {
		destination[key] = true
	}
	depth := 0
	var builder strings.Builder
	for _, r := range value {
		switch r {
		case '(', '（':
			depth++
		case ')', '）':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				builder.WriteRune(r)
			}
		}
	}
	if key := normalizedIdentityText(builder.String()); key != "" {
		destination[key] = true
	}
}

func routeMentionsEntityCandidate(route PageRoute, candidate EntityCandidate) bool {
	if len(candidate.Evidence) == 0 {
		return false
	}
	for name := range entityCandidateNames(candidate) {
		if weakIdentityKey(name) {
			continue
		}
		for _, block := range route.Blocks {
			if planTextContainsIdentity(plannedBlockText(block), name) {
				return true
			}
			for _, item := range block.Evidence {
				if planTextContainsIdentity(item.Quotation, name) {
					return true
				}
			}
		}
	}
	return false
}

func planTextContainsIdentity(value, key string) bool {
	normalized := normalizedIdentityText(value)
	return normalized != "" && strings.Contains(" "+normalized+" ", " "+key+" ")
}

func weakIdentityKey(value string) bool {
	return len([]rune(strings.ReplaceAll(value, " ", ""))) < 3
}
