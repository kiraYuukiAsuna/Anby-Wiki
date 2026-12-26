package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/anby/wiki/backend/internal/evidence"
)

const (
	visionPDFParserVersion   = "5"
	maxAdvancedPDFPages      = 500
	maxVisionPageImageBytes  = 16 << 20
	maxVisionNativeTextRunes = 24000
	visionRenderEdge         = 4000
	visionPageWorkers        = 3
)

type visionPDFAdapter struct {
	generator StructuredGenerator
}

func (*visionPDFAdapter) Name() string    { return "anby-vision-pdf" }
func (*visionPDFAdapter) Version() string { return visionPDFParserVersion }
func (*visionPDFAdapter) Supports(mimeType string) bool {
	return mimeType == "application/pdf"
}

type pageAnalysis struct {
	SchemaVersion       int           `json:"schema_version"`
	Page                int           `json:"page"`
	SectionPath         []string      `json:"section_path"`
	Elements            []pageElement `json:"elements"`
	Warnings            []string      `json:"warnings"`
	QualityScore        float64       `json:"quality_score"`
	RenderWidth         int32         `json:"-"`
	RenderHeight        int32         `json:"-"`
	PromptVersion       int           `json:"-"`
	LayoutPromptVersion int           `json:"-"`
	Provider            string        `json:"-"`
	Model               string        `json:"-"`
}

type pageElement struct {
	Kind           string                `json:"kind"`
	Title          string                `json:"title"`
	Text           string                `json:"text"`
	Summary        string                `json:"summary"`
	SectionPath    []string              `json:"section_path"`
	Region         *normalizedRegion     `json:"region"`
	StructuredData json.RawMessage       `json:"structured_data"`
	Confidence     float64               `json:"confidence"`
	SourceRegion   *evidence.ImageRegion `json:"-"`
	ImageData      []byte                `json:"-"`
	ImageMIMEType  string                `json:"-"`
}

type normalizedRegion struct {
	X      int32 `json:"x"`
	Y      int32 `json:"y"`
	Width  int32 `json:"width"`
	Height int32 `json:"height"`
}

type renderedVisionPage struct {
	Data     []byte
	Width    int32
	Height   int32
	Rotation int
}

func (a *visionPDFAdapter) Parse(
	ctx context.Context,
	request ParseRequest,
) (*adapterResult, error) {
	if a.generator == nil {
		return nil, ErrAdvancedParserUnavailable
	}
	if !bytes.HasPrefix(bytes.TrimSpace(request.Content), []byte("%PDF-")) {
		return nil, ErrParseFailed
	}
	pdfInfoPath, err := exec.LookPath("pdfinfo")
	if err != nil {
		return nil, ErrPDFRasterizerUnavailable
	}
	rasterizerPath, err := exec.LookPath("pdftoppm")
	if err != nil {
		return nil, ErrPDFRasterizerUnavailable
	}
	textPath, err := exec.LookPath("pdftotext")
	if err != nil {
		return nil, ErrPDFExtractorUnavailable
	}
	pageCount, err := pdfPageCount(ctx, pdfInfoPath, request.Content)
	if err != nil {
		return nil, err
	}
	if pageCount > maxAdvancedPDFPages {
		return nil, ErrPDFPageLimitExceeded
	}
	rotations, err := pdfPageRotations(ctx, pdfInfoPath, request.Content, pageCount)
	if err != nil {
		return nil, err
	}
	nativePages, err := extractNativePDFPages(ctx, textPath, request.Content, pageCount)
	if err != nil {
		return nil, err
	}
	analyses, err := a.analyzePages(
		ctx, request, rasterizerPath, nativePages, rotations, pageCount,
	)
	if err != nil {
		return nil, err
	}

	blocks := make([]TextBlock, 0, pageCount*2)
	warnings := make([]string, 0)
	nativeTextPresent := false
	promptVersion := 0
	layoutPromptVersion := 0
	effectiveProvider := ""
	effectiveModel := ""
	for pageIndex := range analyses {
		pageNumber := pageIndex + 1
		nativeText := strings.TrimSpace(nativePages[pageIndex])
		nativeTextPresent = nativeTextPresent || nativeText != ""
		analysis := analyses[pageIndex]
		if pageIndex == 0 {
			layoutPromptVersion = analysis.LayoutPromptVersion
			effectiveProvider = analysis.Provider
			effectiveModel = analysis.Model
		} else if layoutPromptVersion != analysis.LayoutPromptVersion ||
			effectiveProvider != analysis.Provider ||
			effectiveModel != analysis.Model {
			return nil, ErrVisionPageAnalysisFailed
		}
		if analysis.PromptVersion > 0 {
			if promptVersion > 0 && promptVersion != analysis.PromptVersion {
				return nil, ErrVisionPageAnalysisFailed
			}
			promptVersion = analysis.PromptVersion
		}
		pageBlocks := groundedPageBlocks(&analysis, nativeText)
		for _, warning := range analysis.Warnings {
			warnings = append(warnings, fmt.Sprintf("page %d: %s", pageNumber, warning))
		}
		if len(analysis.Elements) > 0 && analysis.QualityScore < 0.6 {
			warnings = append(
				warnings,
				fmt.Sprintf("page %d: visual analysis quality %.2f", pageNumber, analysis.QualityScore),
			)
		}
		blocks = append(blocks, pageBlocks...)
	}
	if len(blocks) == 0 {
		return nil, ErrVisionPageAnalysisFailed
	}
	track := evidence.ParseTrackVision
	if nativeTextPresent {
		track = evidence.ParseTrackHybrid
	}
	prompts := []ParsePrompt{{Key: DocumentPageLayoutPromptKey, Version: layoutPromptVersion}}
	if promptVersion > 0 {
		prompts = append(prompts, ParsePrompt{Key: DocumentRegionAnalysisPromptKey, Version: promptVersion})
	}
	return &adapterResult{
		Track: track,
		Metadata: ParseMetadata{
			PageCount:     pageCount,
			Provider:      effectiveProvider,
			Model:         effectiveModel,
			PromptKey:     DocumentPageLayoutPromptKey,
			PromptVersion: layoutPromptVersion,
			Prompts:       prompts,
			Warnings:      warnings,
		},
		Blocks: blocks,
	}, nil
}

func (a *visionPDFAdapter) analyzePages(
	ctx context.Context,
	request ParseRequest,
	rasterizerPath string,
	nativePages []string,
	rotations []int,
	pageCount int,
) ([]pageAnalysis, error) {
	workerCount := min(visionPageWorkers, pageCount)
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	results := make([]pageAnalysis, pageCount)
	var firstErr error
	var errorOnce sync.Once
	var workers sync.WaitGroup

	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for pageIndex := range jobs {
				if workCtx.Err() != nil {
					return
				}
				rendered, err := renderPDFPageForVision(
					workCtx, rasterizerPath, request.Content, pageIndex+1,
				)
				if err == nil {
					rendered.Rotation = rotations[pageIndex]
					results[pageIndex], err = a.analyzePage(
						workCtx, request, rendered, nativePages[pageIndex],
						pageIndex+1, pageCount,
					)
				}
				if err != nil {
					errorOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
			}
		}()
	}
sendLoop:
	for pageIndex := range pageCount {
		select {
		case jobs <- pageIndex:
		case <-workCtx.Done():
			break sendLoop
		}
	}
	close(jobs)
	workers.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (a *visionPDFAdapter) analyzePage(
	ctx context.Context,
	request ParseRequest,
	rendered renderedVisionPage,
	nativeText string,
	page, pageCount int,
) (pageAnalysis, error) {
	analysis, err := analyzeVisionPage(ctx, a.generator, request, rendered, nativeText, page, pageCount)
	if err != nil {
		if ctx.Err() != nil {
			return pageAnalysis{}, ctx.Err()
		}
		// Never include supplier bodies or model output in the returned error.
		return pageAnalysis{}, &visionPageError{page: page, cause: err}
	}
	return analysis, nil
}

func pageAnalysisBlocks(analysis pageAnalysis) []TextBlock {
	page := int32(analysis.Page)
	blocks := make([]TextBlock, 0, len(analysis.Elements))
	for index := range analysis.Elements {
		element := analysis.Elements[index]
		sectionPath := element.SectionPath
		if len(sectionPath) == 0 {
			sectionPath = analysis.SectionPath
		}
		content, _ := json.Marshal(map[string]any{
			"title":           element.Title,
			"summary":         element.Summary,
			"structured_data": json.RawMessage(element.StructuredData),
			"confidence":      element.Confidence,
			"source":          "vision_page",
			"reading_order":   index,
		})
		region := element.SourceRegion
		if region == nil {
			region = normalizedToPixelRegion(element.Region, analysis.RenderWidth, analysis.RenderHeight)
		}
		blocks = append(blocks, TextBlock{
			Kind: element.Kind, Title: element.Title, Text: element.Text,
			Page: &page, PageEnd: &page,
			SectionPath:   append([]string(nil), sectionPath...),
			ImageRegion:   region,
			ImageData:     element.ImageData,
			ImageMIMEType: element.ImageMIMEType,
			Content:       content,
		})
	}
	return blocks
}

func normalizedToPixelRegion(
	region *normalizedRegion,
	imageWidth, imageHeight int32,
) *evidence.ImageRegion {
	if region == nil || imageWidth <= 0 || imageHeight <= 0 {
		return nil
	}
	if region.X < 0 || region.Y < 0 || region.X >= 1000 || region.Y >= 1000 ||
		region.Width <= 0 || region.Height <= 0 {
		return nil
	}
	x := min(region.X, 999)
	y := min(region.Y, 999)
	width := min(region.Width, 1000-x)
	height := min(region.Height, 1000-y)
	if width <= 0 || height <= 0 {
		return nil
	}
	left, top := x*imageWidth/1000, y*imageHeight/1000
	return &evidence.ImageRegion{
		X:          left,
		Y:          top,
		Width:      ((x+width)*imageWidth+999)/1000 - left,
		Height:     ((y+height)*imageHeight+999)/1000 - top,
		ImageWidth: imageWidth, ImageHeight: imageHeight,
		Unit: evidence.ImageRegionUnitPixel,
	}
}

func extractNativePDFPages(
	ctx context.Context,
	textPath string,
	content []byte,
	pageCount int,
) ([]string, error) {
	command := exec.CommandContext(ctx, textPath, "-enc", "UTF-8", "-eol", "unix", "-", "-")
	command.Env = sanitizedPopplerEnv()
	command.Stdin = bytes.NewReader(content)
	command.Stderr = io.Discard
	output, err := readBoundedCommandOutput(
		ctx, command, maxPDFTextBytes, ErrPDFTextTooLarge,
	)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == ErrPDFTextTooLarge {
			return nil, err
		}
		return nil, ErrParseFailed
	}
	if !utf8.Valid(output) {
		return nil, ErrParseFailed
	}
	rawPages := strings.Split(string(output), "\f")
	pages := make([]string, pageCount)
	for index := 0; index < pageCount && index < len(rawPages); index++ {
		pages[index] = strings.TrimSpace(rawPages[index])
	}
	return pages, nil
}

func renderPDFPageForVision(
	ctx context.Context,
	rasterizerPath string,
	content []byte,
	pageNumber int,
) (renderedVisionPage, error) {
	tempDirectory, err := os.MkdirTemp("", "anby-wiki-pdf-vision-*")
	if err != nil {
		return renderedVisionPage{}, ErrParseFailed
	}
	defer os.RemoveAll(tempDirectory)

	outputRoot := filepath.Join(tempDirectory, "page")
	page := strconv.Itoa(pageNumber)
	command := exec.CommandContext(
		ctx,
		rasterizerPath,
		"-f", page,
		"-l", page,
		"-singlefile",
		"-scale-to", strconv.Itoa(visionRenderEdge),
		"-png",
		"-",
		outputRoot,
	)
	command.Env = sanitizedPopplerEnv()
	command.Stdin = bytes.NewReader(content)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return renderedVisionPage{}, ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return renderedVisionPage{}, ErrPDFRasterizerUnavailable
		}
		return renderedVisionPage{}, ErrParseFailed
	}
	outputPath := outputRoot + ".png"
	info, err := os.Stat(outputPath)
	if err != nil || info.Size() <= 0 {
		return renderedVisionPage{}, ErrParseFailed
	}
	rawPNG, err := os.ReadFile(outputPath)
	if err != nil {
		return renderedVisionPage{}, ErrParseFailed
	}
	config, err := png.DecodeConfig(bytes.NewReader(rawPNG))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return renderedVisionPage{}, ErrParseFailed
	}
	if int64(config.Width) > maxVisionImagePixels/int64(config.Height) {
		return renderedVisionPage{}, ErrOCRImageTooLarge
	}
	decoded, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		return renderedVisionPage{}, ErrParseFailed
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, decoded, &jpeg.Options{Quality: 85}); err != nil {
		return renderedVisionPage{}, ErrParseFailed
	}
	data := encoded.Bytes()
	if len(data) <= 0 {
		return renderedVisionPage{}, ErrParseFailed
	}
	if int64(len(data)) > maxVisionPageImageBytes {
		return renderedVisionPage{}, ErrOCRImageTooLarge
	}
	return renderedVisionPage{
		Data: data, Width: int32(config.Width), Height: int32(config.Height),
	}, nil
}

func trimRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
