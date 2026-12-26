package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/anby/wiki/backend/internal/platform/id"
)

const usageRecordTimeout = 5 * time.Second
const maxImageInputBytes = 16 << 20

type PromptResolver interface {
	ActivePrompt(ctx context.Context, key string) (*Prompt, error)
}

type UsageRecorder interface {
	InsertUsage(ctx context.Context, usage *Usage) error
}

type GatewayConfig struct {
	Timeout       time.Duration
	MaxAttempts   int
	RetryBase     time.Duration
	MaxConcurrent int
}

type Gateway struct {
	prompts   PromptResolver
	usage     UsageRecorder
	ids       *id.Generator
	providers map[string]Provider
	config    GatewayConfig
	limit     chan struct{}
}

func NewGateway(prompts PromptResolver, usage UsageRecorder, ids *id.Generator, providers map[string]Provider, cfg GatewayConfig) *Gateway {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.RetryBase <= 0 {
		cfg.RetryBase = 100 * time.Millisecond
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 4
	}
	return &Gateway{prompts: prompts, usage: usage, ids: ids, providers: providers,
		config: cfg, limit: make(chan struct{}, cfg.MaxConcurrent)}
}

func (g *Gateway) Generate(ctx context.Context, request Request) (*Result, error) {
	ctx, span := otel.Tracer("github.com/anby/wiki/backend/ai").Start(ctx, "ai.generate")
	defer span.End()
	span.SetAttributes(
		attribute.String("ai.provider", request.Provider),
		attribute.String("ai.model", request.Model),
	)
	provider := g.providers[request.Provider]
	if provider == nil {
		span.SetStatus(codes.Error, "provider_not_registered")
		return nil, fmt.Errorf("%w: provider=%s", ErrProvider, request.Provider)
	}
	prompt, err := g.prompts.ActivePrompt(ctx, request.PromptKey)
	if err != nil {
		return nil, err
	}
	system, err := renderPrompt(prompt.System, request.Variables)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPrompt, err)
	}
	user, err := renderPrompt(prompt.User, request.Variables)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPrompt, err)
	}
	if err := validateImageInputs(request.Images); err != nil {
		return nil, err
	}

	select {
	case g.limit <- struct{}{}:
		defer func() { <-g.limit }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	started := time.Now()
	status, errorCode := UsageFailed, "provider_error"
	var response *ProviderResponse
	var callErr error
	attempts := 0
	var physical []ProviderAttempt
	var auditErr error
retryLoop:
	for attempts < g.config.MaxAttempts {
		if ctx.Err() != nil {
			callErr = ctx.Err()
			break
		}
		attempts++
		callStarted := time.Now()
		callCtx, cancel := context.WithTimeout(ctx, g.config.Timeout)
		response, callErr = provider.Generate(callCtx, ProviderRequest{
			Model: request.Model, SystemPrompt: system, UserPrompt: user,
			JSONSchema: prompt.OutputSchema, Images: request.Images,
		})
		deadline := errors.Is(callCtx.Err(), context.DeadlineExceeded)
		cancel()
		if response != nil && response.Attempts != nil {
			physical = append(physical, response.Attempts...)
		} else {
			a := ProviderAttempt{Provider: request.Provider, Model: request.Model,
				Status: UsageFailed, ErrorCode: "provider_error", LatencyMS: time.Since(callStarted).Milliseconds()}
			if response != nil {
				a.InputTokens, a.OutputTokens = response.InputTokens, response.OutputTokens
				a.UsageReported = callErr == nil
				if response.Provider != "" {
					a.Provider = response.Provider
				}
				if response.Model != "" {
					a.Model = response.Model
				}
			}
			if callErr == nil && !deadline {
				a.Status, a.ErrorCode = UsageSucceeded, ""
			} else if deadline || errors.Is(callErr, ErrTimeout) || errors.Is(callErr, context.DeadlineExceeded) {
				a.Status, a.ErrorCode = UsageTimeout, "timeout"
			} else {
				var e *ProviderError
				if errors.As(callErr, &e) {
					a.ErrorCode = e.Code
				}
			}
			physical = append(physical, a)
		}
		if callErr == nil && !deadline {
			break
		}
		if deadline || errors.Is(callErr, ErrTimeout) || errors.Is(callErr, context.DeadlineExceeded) {
			callErr, status, errorCode = ErrTimeout, UsageTimeout, "timeout"
		}
		var providerErr *ProviderError
		// Providers that return physical attempt receipts (e.g. Semantic Kernel)
		// already exhausted their own attempt budget; never multiply retries here.
		retry := errors.As(callErr, &providerErr) && providerErr.Temporary &&
			(response == nil || response.Attempts == nil)
		if !retry || attempts == g.config.MaxAttempts {
			break
		}
		timer := time.NewTimer(g.config.RetryBase * time.Duration(1<<(attempts-1)))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			callErr = ctx.Err()
			break retryLoop
		}
	}

	if callErr == nil {
		if response == nil {
			callErr, status, errorCode = ErrInvalidOutput, UsageInvalidOutput, "schema_validation"
			if len(physical) > 0 {
				physical[len(physical)-1].Status = status
				physical[len(physical)-1].ErrorCode = errorCode
			}
		} else if err := validateStructuredOutput(prompt, response.JSON); err != nil {
			callErr, status, errorCode = err, UsageInvalidOutput, "schema_validation"
			if len(physical) > 0 {
				physical[len(physical)-1].Status = status
				physical[len(physical)-1].ErrorCode = errorCode
			}
		} else {
			status, errorCode = UsageSucceeded, ""
		}
	} else {
		if errors.Is(callErr, ErrInvalidOutput) {
			status, errorCode = UsageInvalidOutput, "schema_validation"
		}
		var providerErr *ProviderError
		if errors.As(callErr, &providerErr) && providerErr.Code != "" {
			errorCode = providerErr.Code
		}
	}
	// Usage is an audit record for the provider call that has already
	// completed. A sibling request may cancel ctx while this record is being
	// written, so retain context values but give the insert its own short
	// lifetime. Otherwise context.Canceled can both lose the audit row and mask
	// the causal model/validation error.
	totalInput, totalOutput := 0, 0
	usageCtx, cancelUsage := context.WithTimeout(context.WithoutCancel(ctx), usageRecordTimeout)
	defer cancelUsage()
	for _, a := range physical {
		if a.ID == uuid.Nil {
			var err error
			a.ID, err = g.ids.New()
			if err != nil {
				return nil, err
			}
		}
		if !a.UsageReported {
			if a.ErrorCode == "" {
				a.ErrorCode = "usage_unreported"
			} else {
				a.ErrorCode += UsageUnreportedSuffix
			}
		}
		u := &Usage{ID: a.ID, ImportJobID: request.ImportJobID, ImportRunID: request.ImportRunID,
			Provider: a.Provider, Model: a.Model, PromptKey: prompt.Key, PromptVersion: prompt.Version,
			AttemptCount: 1, InputTokens: a.InputTokens, OutputTokens: a.OutputTokens,
			Latency: time.Duration(a.LatencyMS) * time.Millisecond, Status: a.Status, ErrorCode: a.ErrorCode}
		usageErr := g.usage.InsertUsage(usageCtx, u)
		auditErr = errors.Join(auditErr, usageErr)
		totalInput += a.InputTokens
		totalOutput += a.OutputTokens
	}
	if auditErr != nil {
		wrappedUsageErr := fmt.Errorf("ai: 记录用量失败: %w", auditErr)
		span.RecordError(wrappedUsageErr)
		span.SetAttributes(attribute.Bool("ai.usage_record_failed", true))
		if callErr == nil {
			span.SetStatus(codes.Error, "usage_record_failed")
			return nil, wrappedUsageErr
		}
		// The provider/validation failure remains the returned cause. The
		// secondary audit-write failure is already attached to the trace and
		// must not change business error classification.
	}
	span.SetAttributes(
		attribute.String("ai.result", status),
		attribute.Int("ai.attempt_count", len(physical)),
		attribute.Int64("ai.latency_ms", time.Since(started).Milliseconds()),
	)
	if callErr != nil {
		span.RecordError(callErr)
		span.SetStatus(codes.Error, errorCode)
		return nil, callErr
	}
	effectiveProvider, effectiveModel := request.Provider, request.Model
	if response.Provider != "" {
		effectiveProvider = response.Provider
	}
	if response.Model != "" {
		effectiveModel = response.Model
	}
	return &Result{JSON: response.JSON, PromptKey: prompt.Key, PromptVersion: prompt.Version,
		Provider: effectiveProvider, Model: effectiveModel, InputTokens: totalInput,
		OutputTokens: totalOutput}, nil
}

func validateImageInputs(images []ImageInput) error {
	if len(images) > 4 {
		return fmt.Errorf("%w: image input 超过 4 个", ErrInvalidPrompt)
	}
	for index := range images {
		image := images[index]
		if (image.MediaType != "image/jpeg" && image.MediaType != "image/png") ||
			len(image.Data) == 0 || len(image.Data) > maxImageInputBytes {
			return fmt.Errorf("%w: image input %d 非法", ErrInvalidPrompt, index)
		}
	}
	return nil
}

var compiledOutputSchemas sync.Map

func compiledSchemaFor(raw []byte) (*jsonschema.Schema, error) {
	key := sha256.Sum256(raw)
	if cached, ok := compiledOutputSchemas.Load(key); ok {
		return cached.(*jsonschema.Schema), nil
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: Prompt Schema 无效: %v", ErrInvalidOutput, err)
	}
	compiler := jsonschema.NewCompiler()
	url := fmt.Sprintf("https://anby.wiki/prompts/%x/output.schema.json", key)
	if err := compiler.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	schema, err := compiler.Compile(url)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	actual, _ := compiledOutputSchemas.LoadOrStore(key, schema)
	return actual.(*jsonschema.Schema), nil
}

func validateStructuredOutput(prompt *Prompt, output []byte) error {
	schema, err := compiledSchemaFor(prompt.OutputSchema)
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(output))
	if err != nil {
		return fmt.Errorf("%w: 非法 JSON", ErrInvalidOutput)
	}
	if err := schema.Validate(instance); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	return nil
}
