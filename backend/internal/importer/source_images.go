package importer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/anby/wiki/backend/internal/ast"
	"github.com/anby/wiki/backend/internal/evidence"
)

const (
	maxImportedSourceImages = 12
	maxImportedImageBytes   = int64(16 << 20)
	minEmbeddedImageEdge    = 32
	warningImageSkipped     = "embedded_image_skipped"
)

type chunkImageMetadata struct {
	ImageSrc        string `json:"image_src"`
	AssetRevisionID string `json:"asset_revision_id"`
	AltText         string `json:"alt_text"`
	Caption         string `json:"caption"`
	Title           string `json:"title"`
	Summary         string `json:"summary"`
	PrimarySource   bool   `json:"primary_source_image"`
}

type sourceImageItem struct {
	ChunkID         uuid.UUID
	Ordinal         int
	SectionPath     []string
	AssetRevisionID uuid.UUID
	AltText         string
	Caption         string
	PrimarySource   bool
}

func (p *Pipeline) materializeParsedImages(
	ctx context.Context,
	request PipelineRequest,
	acquired *AcquiredSource,
	rawAsset *evidence.StoreAssetResult,
	parsed *ParseResult,
) {
	if p == nil || p.evidence == nil || acquired == nil || parsed == nil || len(parsed.Chunks) == 0 {
		return
	}

	if strings.HasPrefix(acquired.MIMEType, "image/") && rawAsset != nil && rawAsset.Revision != nil {
		if bindStandaloneSourceImage(acquired, rawAsset.Revision.ID, parsed) {
			return
		}
	}

	storedCount := 0
	fetchedByURL := map[string]uuid.UUID{}
	stem := sanitizeImageStem(acquired.Filename)
	var baseURL *url.URL
	if strings.TrimSpace(acquired.URL) != "" {
		baseURL, _ = url.Parse(strings.TrimSpace(acquired.URL))
	}

	for index := range parsed.Chunks {
		if storedCount >= maxImportedSourceImages {
			break
		}
		chunk := &parsed.Chunks[index]
		meta := decodeChunkImageMetadata(chunk.Content)

		if crop, ok := parsed.ChunkImages[chunk.Ordinal]; ok && len(crop.Data) > 0 {
			pageNo := int32(1)
			if chunk.Locator.Page != nil && *chunk.Locator.Page > 0 {
				pageNo = *chunk.Locator.Page
			}
			name := fmt.Sprintf("%s-p%d-fig%d%s", stem, pageNo, chunk.Ordinal+1, imageExtForMIME(crop.MIMEType))
			stored, err := p.evidence.StoreAsset(ctx, evidence.StoreAssetParams{
				WikiID:   request.WikiID,
				Name:     name,
				Content:  bytes.NewReader(crop.Data),
				MimeType: crop.MIMEType,
				ActorID:  request.ActorID,
			})
			if err != nil || stored == nil || stored.Revision == nil {
				parsed.Metadata.Warnings = append(parsed.Metadata.Warnings, warningImageSkipped)
				continue
			}
			alt, caption := deriveVisionImageLabels(meta, chunk.TextContent)
			chunk.Content = mergeChunkImageContent(chunk.Content, stored.Revision.ID, alt, caption, false)
			storedCount++
			continue
		}

		if strings.TrimSpace(meta.ImageSrc) == "" {
			continue
		}
		revisionID, fromCache, err := p.resolveExternalChunkImage(
			ctx, request, baseURL, stem, chunk.Ordinal+1, meta.ImageSrc, fetchedByURL,
		)
		if err != nil || revisionID == uuid.Nil {
			parsed.Metadata.Warnings = append(parsed.Metadata.Warnings, warningImageSkipped)
			continue
		}
		alt, caption := deriveExternalImageLabels(meta)
		chunk.Content = mergeChunkImageContent(chunk.Content, revisionID, alt, caption, false)
		if !fromCache {
			storedCount++
		}
	}
}

func bindStandaloneSourceImage(
	acquired *AcquiredSource,
	rawRevisionID uuid.UUID,
	parsed *ParseResult,
) bool {
	visualIndexes := make([]int, 0)
	totalRunes := 0
	for index := range parsed.Chunks {
		chunk := &parsed.Chunks[index]
		totalRunes += utf8.RuneCountInString(chunk.TextContent)
		if chunk.ChunkType == evidence.SourceChunkTypeFigure || chunk.ChunkType == evidence.SourceChunkTypeChart {
			visualIndexes = append(visualIndexes, index)
		}
	}
	if len(visualIndexes) >= 2 {
		return false
	}
	if len(visualIndexes) == 1 {
		target := &parsed.Chunks[visualIndexes[0]]
		if reg := target.Locator.ImageRegion; reg != nil && reg.ImageWidth > 0 && reg.ImageHeight > 0 {
			areaRatio := float64(reg.Width) * float64(reg.Height) /
				(float64(reg.ImageWidth) * float64(reg.ImageHeight))
			if areaRatio < 0.35 && len(parsed.Chunks) > 1 {
				return false
			}
		}
		meta := decodeChunkImageMetadata(target.Content)
		alt, caption := deriveVisionImageLabels(meta, target.TextContent)
		target.Content = mergeChunkImageContent(target.Content, rawRevisionID, alt, caption, true)
		return true
	}
	if totalRunes >= 600 {
		return false
	}
	target := &parsed.Chunks[0]
	meta := decodeChunkImageMetadata(target.Content)
	alt := strings.TrimSpace(meta.Title)
	if alt == "" {
		alt = humanizeFilenameStem(acquired.Filename)
	}
	caption := strings.TrimSpace(meta.Summary)
	target.Content = mergeChunkImageContent(target.Content, rawRevisionID, alt, caption, true)
	return true
}

func (p *Pipeline) resolveExternalChunkImage(
	ctx context.Context,
	request PipelineRequest,
	baseURL *url.URL,
	stem string,
	index int,
	rawSrc string,
	cache map[string]uuid.UUID,
) (uuid.UUID, bool, error) {
	rawSrc = strings.TrimSpace(rawSrc)
	if strings.HasPrefix(strings.ToLower(rawSrc), "data:") {
		data, mimeType, err := decodeDataURIImage(rawSrc)
		if err != nil {
			return uuid.Nil, false, err
		}
		name := fmt.Sprintf("%s-img%d%s", stem, index, imageExtForMIME(mimeType))
		stored, err := p.evidence.StoreAsset(ctx, evidence.StoreAssetParams{
			WikiID:   request.WikiID,
			Name:     name,
			Content:  bytes.NewReader(data),
			MimeType: mimeType,
			ActorID:  request.ActorID,
		})
		if err != nil || stored == nil || stored.Revision == nil {
			return uuid.Nil, false, fmt.Errorf("store data image: %w", err)
		}
		return stored.Revision.ID, false, nil
	}

	if p.fetcher == nil {
		return uuid.Nil, false, ErrFetchFailed
	}
	parsedURL, err := url.Parse(rawSrc)
	if err != nil {
		return uuid.Nil, false, err
	}
	if !parsedURL.IsAbs() {
		if baseURL == nil {
			return uuid.Nil, false, ErrUnsafeURL
		}
		parsedURL = baseURL.ResolveReference(parsedURL)
	}
	resolved := parsedURL.String()
	if cached, ok := cache[resolved]; ok {
		return cached, true, nil
	}
	data, mimeType, filename, err := p.fetcher.fetchEmbeddedImage(ctx, parsedURL, index)
	if err != nil {
		return uuid.Nil, false, err
	}
	if filename == "" {
		filename = fmt.Sprintf("%s-img%d%s", stem, index, imageExtForMIME(mimeType))
	}
	stored, err := p.evidence.StoreAsset(ctx, evidence.StoreAssetParams{
		WikiID:   request.WikiID,
		Name:     filename,
		Content:  bytes.NewReader(data),
		MimeType: mimeType,
		ActorID:  request.ActorID,
	})
	if err != nil || stored == nil || stored.Revision == nil {
		return uuid.Nil, false, fmt.Errorf("store fetched image: %w", err)
	}
	cache[resolved] = stored.Revision.ID
	return stored.Revision.ID, false, nil
}

func (f *Fetcher) fetchEmbeddedImage(
	ctx context.Context,
	target *url.URL,
	index int,
) ([]byte, string, string, error) {
	if f == nil || f.client == nil || target == nil {
		return nil, "", "", ErrFetchFailed
	}
	if err := f.ValidateURL(ctx, target); err != nil {
		return nil, "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", "", ErrFetchFailed
	}
	req.Header.Set("User-Agent", "AnbyWikiImporter/1.0")
	req.Header.Set("Accept", "image/png,image/jpeg,image/webp,image/gif,*/*;q=0.5")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, "", "", ErrFetchFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", "", ErrFetchFailed
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImportedImageBytes+1))
	if err != nil {
		return nil, "", "", ErrFetchFailed
	}
	if int64(len(data)) > maxImportedImageBytes {
		return nil, "", "", ErrSourceTooLarge
	}
	mimeType, err := validateEmbeddedImageBytes(data, normalizedMIME(resp.Header.Get("Content-Type")))
	if err != nil {
		return nil, "", "", err
	}
	base := filepath.Base(resp.Request.URL.Path)
	base = normalizeUploadFilename(base)
	if base == "source" || filepath.Ext(base) == "" {
		base = fmt.Sprintf("embedded-image-%d%s", index, imageExtForMIME(mimeType))
	}
	return data, mimeType, base, nil
}

func decodeDataURIImage(raw string) ([]byte, string, error) {
	comma := strings.IndexByte(raw, ',')
	if comma <= 5 {
		return nil, "", ErrUnsupportedMIME
	}
	header := strings.ToLower(strings.TrimSpace(raw[5:comma]))
	if !strings.HasSuffix(header, ";base64") {
		return nil, "", ErrUnsupportedMIME
	}
	declaredMIME := normalizedMIME(strings.TrimSuffix(header, ";base64"))
	encoded := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, raw[comma+1:])
	padding := 0
	if strings.HasSuffix(encoded, "==") {
		padding = 2
	} else if strings.HasSuffix(encoded, "=") {
		padding = 1
	}
	if int64(base64.StdEncoding.DecodedLen(len(encoded))-padding) > maxImportedImageBytes {
		return nil, "", ErrSourceTooLarge
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, "", ErrParseFailed
	}
	if int64(len(data)) > maxImportedImageBytes {
		return nil, "", ErrSourceTooLarge
	}
	mimeType, err := validateEmbeddedImageBytes(data, declaredMIME)
	if err != nil {
		return nil, "", err
	}
	return data, mimeType, nil
}

func validateEmbeddedImageBytes(data []byte, declaredMIME string) (string, error) {
	if len(data) < 16 {
		return "", ErrUnsupportedMIME
	}
	if err := (SignatureScanner{}).Scan(context.Background(), bytes.NewReader(data)); err != nil {
		return "", err
	}
	detected := detectEmbeddedImageMIME(data)
	if detected == "" {
		return "", ErrUnsupportedMIME
	}
	if declaredMIME != "" && strings.HasPrefix(declaredMIME, "image/") && declaredMIME != detected {
		// Trust verified magic bytes over misconfigured server headers, except SVG/HTML masquerades.
		if declaredMIME == "image/svg+xml" {
			return "", ErrUnsupportedMIME
		}
	}
	width, height, err := decodeEmbeddedImageDimensions(data, detected)
	if err != nil {
		return "", err
	}
	if width < minEmbeddedImageEdge || height < minEmbeddedImageEdge ||
		int64(width) > maxVisionImagePixels/int64(height) {
		return "", ErrUnsupportedMIME
	}
	return detected, nil
}

func detectEmbeddedImageMIME(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))):
		return "image/gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	default:
		return ""
	}
}

func decodeEmbeddedImageDimensions(data []byte, mimeType string) (int, int, error) {
	if mimeType == "image/webp" {
		return decodeWebPDimensions(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, ErrParseFailed
	}
	return cfg.Width, cfg.Height, nil
}

func decodeWebPDimensions(data []byte) (int, int, error) {
	if len(data) < 30 || !bytes.Equal(data[:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
		return 0, 0, ErrParseFailed
	}
	chunkTag := string(data[12:16])
	switch chunkTag {
	case "VP8 ":
		if data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, ErrParseFailed
		}
		w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
		if w <= 0 || h <= 0 {
			return 0, 0, ErrParseFailed
		}
		return w, h, nil
	case "VP8L":
		if data[20] != 0x2f {
			return 0, 0, ErrParseFailed
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, nil
	case "VP8X":
		w := (int(data[24]) | int(data[25])<<8 | int(data[26])<<16) + 1
		h := (int(data[27]) | int(data[28])<<8 | int(data[29])<<16) + 1
		if w <= 0 || h <= 0 {
			return 0, 0, ErrParseFailed
		}
		return w, h, nil
	default:
		return 0, 0, ErrParseFailed
	}
}

func decodeChunkImageMetadata(raw json.RawMessage) chunkImageMetadata {
	var meta chunkImageMetadata
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &meta)
	}
	return meta
}

func mergeChunkImageContent(
	raw json.RawMessage,
	revisionID uuid.UUID,
	altText, caption string,
	primarySource bool,
) json.RawMessage {
	payload := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &payload)
	}
	delete(payload, "image_src")
	payload["asset_revision_id"] = revisionID.String()
	if strings.TrimSpace(altText) != "" {
		payload["alt_text"] = boundedRunes(altText, 240)
	}
	if strings.TrimSpace(caption) != "" {
		payload["caption"] = boundedRunes(caption, 500)
	}
	if primarySource {
		payload["primary_source_image"] = true
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return raw
	}
	return encoded
}

func deriveVisionImageLabels(meta chunkImageMetadata, chunkText string) (altText, caption string) {
	title := strings.TrimSpace(meta.Title)
	summary := strings.TrimSpace(meta.Summary)
	altText = title
	if altText == "" {
		altText = summary
	}
	if altText == "" {
		firstLine := strings.TrimSpace(strings.SplitN(strings.TrimSpace(chunkText), "\n", 2)[0])
		altText = boundedRunes(firstLine, 120)
	}
	if title != "" && summary != "" && !strings.EqualFold(title, summary) {
		caption = title + "：" + summary
	} else if summary != "" {
		caption = summary
	} else if title != "" {
		caption = title
	}
	return boundedRunes(altText, 240), boundedRunes(caption, 500)
}

func deriveExternalImageLabels(meta chunkImageMetadata) (altText, caption string) {
	altText = strings.TrimSpace(meta.AltText)
	caption = strings.TrimSpace(meta.Caption)
	title := strings.TrimSpace(meta.Title)
	if altText == "" {
		if caption != "" {
			altText = caption
		} else {
			altText = title
		}
	}
	return boundedRunes(altText, 240), boundedRunes(caption, 500)
}

func imageExtForMIME(mimeType string) string {
	switch mimeType {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

func sanitizeImageStem(filename string) string {
	stem := humanizeFilenameStem(filename)
	stem = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-' || r == '_':
			return r
		case r == ' ':
			return '-'
		default:
			return -1
		}
	}, stem)
	stem = strings.Trim(stem, "-_")
	if stem == "" {
		return "import"
	}
	return boundedRunes(stem, 48)
}

func humanizeFilenameStem(filename string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	ext := filepath.Ext(base)
	stem := strings.TrimSpace(strings.TrimSuffix(base, ext))
	if stem == "" || stem == "." || stem == string(filepath.Separator) {
		return "Image"
	}
	return stem
}

// ---- Composer image weaving ----

func (c *ProposalComposer) loadComposeChunks(
	ctx context.Context,
	params ComposeParams,
) []evidence.SourceChunk {
	if len(params.Chunks) > 0 {
		return params.Chunks
	}
	if c == nil || c.evidence == nil || params.WikiID == uuid.Nil || params.SourceVersionID == uuid.Nil {
		return nil
	}
	content, err := c.evidence.LoadSourceVersionContent(ctx, params.WikiID, params.SourceVersionID)
	if err != nil || content == nil {
		return nil
	}
	return content.Chunks
}

func extractSourceImageItems(chunks []evidence.SourceChunk) []sourceImageItem {
	items := make([]sourceImageItem, 0)
	for index := range chunks {
		chunk := &chunks[index]
		if len(chunk.ContentJSON) == 0 {
			continue
		}
		meta := decodeChunkImageMetadata(chunk.ContentJSON)
		if strings.TrimSpace(meta.AssetRevisionID) == "" {
			continue
		}
		revisionID, err := uuid.Parse(strings.TrimSpace(meta.AssetRevisionID))
		if err != nil || revisionID == uuid.Nil {
			continue
		}
		var locator evidence.Locator
		if len(chunk.LocatorJSON) > 0 {
			_ = json.Unmarshal(chunk.LocatorJSON, &locator)
		}
		items = append(items, sourceImageItem{
			ChunkID:         chunk.ID,
			Ordinal:         chunk.Ordinal,
			SectionPath:     locator.SectionPath,
			AssetRevisionID: revisionID,
			AltText:         strings.TrimSpace(meta.AltText),
			Caption:         strings.TrimSpace(meta.Caption),
			PrimarySource:   meta.PrimarySource,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Ordinal < items[j].Ordinal
	})
	return items
}

func assignRouteSourceImages(
	plan *ImportPlan,
	chunks []evidence.SourceChunk,
) map[int][]sourceImageItem {
	items := extractSourceImageItems(chunks)
	if len(items) == 0 || plan == nil {
		return nil
	}
	owners := newChunkRouteOwners(plan, chunks)
	result := map[int][]sourceImageItem{}
	seenPerRoute := map[int]map[uuid.UUID]bool{}

	for _, item := range items {
		routeIndex, ok := bestCitingRouteForChunk(plan.Routes, item.ChunkID)
		if !ok && owners != nil {
			routeIndex, ok = owners.resolveChunkID(item.ChunkID)
		}
		if !ok {
			continue
		}
		if seenPerRoute[routeIndex] == nil {
			seenPerRoute[routeIndex] = map[uuid.UUID]bool{}
		}
		if seenPerRoute[routeIndex][item.AssetRevisionID] {
			continue
		}
		seenPerRoute[routeIndex][item.AssetRevisionID] = true
		result[routeIndex] = append(result[routeIndex], item)
	}
	return result
}

func bestCitingRouteForChunk(routes []PageRoute, chunkID uuid.UUID) (int, bool) {
	bestRoute, bestHits := -1, 0
	for index := range routes {
		route := &routes[index]
		if route.Action != RouteCreate && route.Action != RouteUpdate {
			continue
		}
		hits := 0
		for _, block := range route.Blocks {
			for _, ev := range plannedBlockEvidence(block) {
				if ev.ChunkID == chunkID {
					hits++
				}
			}
		}
		if hits > bestHits {
			bestRoute, bestHits = index, hits
		}
	}
	return bestRoute, bestHits > 0
}

func mapRouteImagesByAfterBlock(
	route PageRoute,
	images []sourceImageItem,
	chunks []evidence.SourceChunk,
) map[int][]sourceImageItem {
	if len(images) == 0 {
		return nil
	}
	chunkOrdinal := make(map[uuid.UUID]int, len(chunks))
	for index := range chunks {
		chunkOrdinal[chunks[index].ID] = chunks[index].Ordinal
	}

	firstNonHeadingCiting := map[uuid.UUID]int{}
	firstHeadingCiting := map[uuid.UUID]int{}
	blockMinOrdinal := make([]int, len(route.Blocks))
	firstParagraphIdx := -1
	headingByTitle := map[string]int{}

	for blockIdx, block := range route.Blocks {
		if firstParagraphIdx < 0 && block.Type == string(ast.BlockParagraph) {
			firstParagraphIdx = blockIdx
		}
		if block.Type == string(ast.BlockHeading) {
			key := normalizedPlanText(block.Text)
			if key != "" {
				if _, exists := headingByTitle[key]; !exists {
					headingByTitle[key] = blockIdx
				}
			}
		}
		minOrd := -1
		for _, ev := range plannedBlockEvidence(block) {
			if ord, ok := chunkOrdinal[ev.ChunkID]; ok {
				if minOrd < 0 || ord < minOrd {
					minOrd = ord
				}
			}
			if block.Type == string(ast.BlockHeading) {
				if _, exists := firstHeadingCiting[ev.ChunkID]; !exists {
					firstHeadingCiting[ev.ChunkID] = blockIdx
				}
			} else {
				if _, exists := firstNonHeadingCiting[ev.ChunkID]; !exists {
					firstNonHeadingCiting[ev.ChunkID] = blockIdx
				}
			}
		}
		blockMinOrdinal[blockIdx] = minOrd
	}

	defaultLeadSlot := firstParagraphIdx
	if defaultLeadSlot < 0 {
		defaultLeadSlot = len(route.Blocks) - 1
	}

	bySlot := map[int][]sourceImageItem{}
	for _, item := range images {
		if item.PrimarySource {
			bySlot[defaultLeadSlot] = append(bySlot[defaultLeadSlot], item)
			continue
		}
		if idx, ok := firstNonHeadingCiting[item.ChunkID]; ok {
			bySlot[idx] = append(bySlot[idx], item)
			continue
		}
		if idx, ok := firstHeadingCiting[item.ChunkID]; ok {
			slot := idx
			if idx+1 < len(route.Blocks) && route.Blocks[idx+1].Type == string(ast.BlockParagraph) {
				slot = idx + 1
			}
			bySlot[slot] = append(bySlot[slot], item)
			continue
		}

		slot := -2
		if len(item.SectionPath) > 0 {
			sectionTitle := normalizedPlanText(item.SectionPath[len(item.SectionPath)-1])
			if headingIdx, ok := headingByTitle[sectionTitle]; ok {
				slot = headingIdx
				for scan := headingIdx + 1; scan < len(route.Blocks); scan++ {
					if route.Blocks[scan].Type == string(ast.BlockHeading) &&
						route.Blocks[scan].Level <= route.Blocks[headingIdx].Level {
						break
					}
					if blockMinOrdinal[scan] >= 0 && blockMinOrdinal[scan] <= item.Ordinal {
						slot = scan
					}
				}
				if slot == headingIdx && headingIdx+1 < len(route.Blocks) &&
					route.Blocks[headingIdx+1].Type == string(ast.BlockParagraph) {
					slot = headingIdx + 1
				}
			}
		}
		if slot == -2 {
			for blockIdx, minOrd := range blockMinOrdinal {
				if minOrd >= 0 && minOrd <= item.Ordinal {
					slot = blockIdx
				}
			}
		}
		if slot < 0 {
			slot = defaultLeadSlot
		}
		bySlot[slot] = append(bySlot[slot], item)
	}
	return bySlot
}

func (c *ProposalComposer) newSourceImageBlock(
	item sourceImageItem,
	routeTitle string,
	language string,
) (*ast.Block, error) {
	blockID, err := c.ids.NewString()
	if err != nil {
		return nil, err
	}
	altText := strings.TrimSpace(item.AltText)
	if altText == "" {
		altText = strings.TrimSpace(item.Caption)
	}
	if altText == "" {
		prefix := strings.TrimSpace(routeTitle)
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(language)), "en") {
			if prefix != "" {
				altText = prefix + " illustration"
			} else {
				altText = "Illustration"
			}
		} else {
			if prefix != "" {
				altText = prefix + "插图"
			} else {
				altText = "插图"
			}
		}
	}
	altText = boundedRunes(altText, 240)
	caption := boundedRunes(strings.TrimSpace(item.Caption), 500)
	block := &ast.Block{
		ID:              blockID,
		Type:            ast.BlockImage,
		AssetRevisionID: item.AssetRevisionID.String(),
		AltText:         altText,
		Caption:         caption,
	}
	if err := validateCompiledBlock(block); err != nil {
		return nil, err
	}
	return block, nil
}

func existingImageAssetRevisions(document *ast.Document) map[uuid.UUID]bool {
	result := map[uuid.UUID]bool{}
	if document == nil {
		return result
	}
	_ = ast.Walk(document, func(node ast.WalkNode) bool {
		if node.Block != nil && node.Block.Type == ast.BlockImage && node.Block.AssetRevisionID != "" {
			if parsed, err := uuid.Parse(node.Block.AssetRevisionID); err == nil {
				result[parsed] = true
			}
		}
		return true
	})
	return result
}
