package importer

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anby/wiki/backend/internal/ast"
)

type inlineSegmentKind int

const (
	inlineSegmentPlain inlineSegmentKind = iota
	inlineSegmentBold
	inlineSegmentCode
	inlineSegmentMath
)

type inlineSegment struct {
	kind inlineSegmentKind
	text string
}

// parseFormattedInlineSegments converts lightweight inline code, math, and bold
// markers produced by the planner into typed AST inline segments while keeping
// unmatched punctuation and currency amounts as literal text.
func parseFormattedInlineSegments(input string) []inlineSegment {
	if input == "" {
		return nil
	}
	segments := make([]inlineSegment, 0, 4)
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() == 0 {
			return
		}
		segments = append(segments, inlineSegment{kind: inlineSegmentPlain, text: plain.String()})
		plain.Reset()
	}

	i := 0
	for i < len(input) {
		switch {
		case input[i] == '`':
			if inner, next, ok := scanInlineCodeSpan(input, i); ok {
				flushPlain()
				segments = append(segments, inlineSegment{kind: inlineSegmentCode, text: inner})
				i = next
				continue
			}
		case strings.HasPrefix(input[i:], "**"):
			if inner, next, ok := scanInlineBoldSpan(input, i); ok {
				flushPlain()
				segments = append(segments, inlineSegment{kind: inlineSegmentBold, text: inner})
				i = next
				continue
			}
		case input[i] == '$':
			if inner, next, ok := scanInlineMathSpan(input, i); ok {
				flushPlain()
				segments = append(segments, inlineSegment{kind: inlineSegmentMath, text: inner})
				i = next
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(input[i:])
		plain.WriteRune(r)
		i += size
	}
	flushPlain()
	return segments
}

func scanInlineCodeSpan(input string, start int) (string, int, bool) {
	if start+1 >= len(input) || input[start+1] == '`' {
		return "", 0, false
	}
	end := strings.IndexByte(input[start+1:], '`')
	if end <= 0 {
		return "", 0, false
	}
	closeIdx := start + 1 + end
	if closeIdx+1 < len(input) && input[closeIdx+1] == '`' {
		return "", 0, false
	}
	inner := input[start+1 : closeIdx]
	if strings.TrimSpace(inner) == "" || strings.ContainsAny(inner, "\r\n") {
		return "", 0, false
	}
	return inner, closeIdx + 1, true
}

func scanInlineBoldSpan(input string, start int) (string, int, bool) {
	if start+4 > len(input) || strings.HasPrefix(input[start:], "***") {
		return "", 0, false
	}
	rest := input[start+2:]
	end := strings.Index(rest, "**")
	if end <= 0 {
		return "", 0, false
	}
	inner := rest[:end]
	if strings.ContainsAny(inner, "\r\n") || strings.TrimSpace(inner) == "" {
		return "", 0, false
	}
	first, _ := utf8.DecodeRuneInString(inner)
	last, _ := utf8.DecodeLastRuneInString(inner)
	if unicode.IsSpace(first) || unicode.IsSpace(last) {
		return "", 0, false
	}
	return inner, start + 2 + end + 2, true
}

func scanInlineMathSpan(input string, start int) (string, int, bool) {
	if start+2 >= len(input) || input[start+1] == '$' {
		return "", 0, false
	}
	if start > 0 {
		prev, _ := utf8.DecodeLastRuneInString(input[:start])
		if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
			return "", 0, false
		}
	}
	rest := input[start+1:]
	end := strings.IndexByte(rest, '$')
	if end <= 0 || end > 200 {
		return "", 0, false
	}
	closeIdx := start + 1 + end
	if closeIdx+1 < len(input) {
		next, _ := utf8.DecodeRuneInString(input[closeIdx+1:])
		if next == '$' || unicode.IsDigit(next) || unicode.IsLetter(next) {
			return "", 0, false
		}
	}
	inner := rest[:end]
	if strings.ContainsAny(inner, "\r\n") || strings.TrimSpace(inner) == "" {
		return "", 0, false
	}
	first, _ := utf8.DecodeRuneInString(inner)
	last, _ := utf8.DecodeLastRuneInString(inner)
	if unicode.IsSpace(first) || unicode.IsSpace(last) || unicode.IsDigit(first) {
		return "", 0, false
	}
	if !looksLikeInlineMath(inner) {
		return "", 0, false
	}
	return inner, closeIdx + 1, true
}

func looksLikeInlineMath(expr string) bool {
	if strings.ContainsAny(expr, "=+-*/^_\\<>(){}[]≤≥≠≈∈∉∑∏∫√∞±×÷") {
		return true
	}
	runes := []rune(expr)
	if len(runes) >= 1 && len(runes) <= 4 {
		allMathVars := true
		for _, r := range runes {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				allMathVars = false
				break
			}
		}
		if allMathVars {
			return true
		}
	}
	return false
}

func inlineNodesForHeading(text string) []*ast.InlineNode {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return []*ast.InlineNode{}
	}
	segments := parseFormattedInlineSegments(trimmed)
	nodes := make([]*ast.InlineNode, 0, max(1, len(segments)))
	for _, seg := range segments {
		switch seg.kind {
		case inlineSegmentCode:
			nodes = append(nodes, &ast.InlineNode{Type: ast.InlineCode, Text: seg.text})
		case inlineSegmentMath:
			nodes = append(nodes, &ast.InlineNode{Type: ast.InlineMath, Expression: seg.text})
		default:
			// Strip redundant bold markers on headings because headings already carry
			// typographic weight.
			nodes = appendMarkedTextNode(nodes, seg.text, nil)
		}
	}
	if len(nodes) == 0 {
		return []*ast.InlineNode{{Type: ast.InlineText, Text: trimmed}}
	}
	return nodes
}
