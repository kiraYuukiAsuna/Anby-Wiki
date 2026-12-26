// Command api 是 HTTP API 入口，只负责装配，不含业务逻辑。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/anby/wiki/backend/internal/ai"
	"github.com/anby/wiki/backend/internal/aiconfig"
	authdomain "github.com/anby/wiki/backend/internal/auth"
	"github.com/anby/wiki/backend/internal/collaboration"
	"github.com/anby/wiki/backend/internal/collection"
	"github.com/anby/wiki/backend/internal/component"
	"github.com/anby/wiki/backend/internal/dataset"
	"github.com/anby/wiki/backend/internal/evidence"
	"github.com/anby/wiki/backend/internal/governance"
	"github.com/anby/wiki/backend/internal/importer"
	"github.com/anby/wiki/backend/internal/knowledge"
	"github.com/anby/wiki/backend/internal/linkhealth"
	"github.com/anby/wiki/backend/internal/page"
	"github.com/anby/wiki/backend/internal/pageaction"
	"github.com/anby/wiki/backend/internal/platform/config"
	"github.com/anby/wiki/backend/internal/platform/db"
	"github.com/anby/wiki/backend/internal/platform/id"
	"github.com/anby/wiki/backend/internal/platform/logging"
	"github.com/anby/wiki/backend/internal/platform/observability"
	"github.com/anby/wiki/backend/internal/platform/ratelimit"
	"github.com/anby/wiki/backend/internal/platform/storage"
	"github.com/anby/wiki/backend/internal/projection"
	wikisearch "github.com/anby/wiki/backend/internal/search"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// 版本信息，由构建期 -ldflags 注入。
var version = "dev"

const serviceName = "wiki-api"

func main() {
	// 配置缺失不阻止启动：/readyz 降级报告 not_configured。
	cfg, cfgErr := config.Load()
	logger := logging.New(os.Stdout, cfg.LogLevel)
	if cfgErr != nil {
		if cfg.Env == "production" {
			logger.Error("production 配置无效，拒绝启动", slog.Any("error", cfgErr))
			os.Exit(1)
		}
		logger.Warn("配置不完整，就绪检查将降级", slog.Any("error", cfgErr))
	}
	uploadTemp, cleanupUploadTemp, err := prepareUploadTemp(os.TempDir())
	if err != nil {
		logger.Error("初始化上传临时目录失败", slog.Any("error", err))
		os.Exit(1)
	}
	defer cleanupUploadTemp()
	for _, envKey := range []string{"TMPDIR", "TMP", "TEMP"} {
		if err := os.Setenv(envKey, uploadTemp); err != nil {
			logger.Error("设置上传临时目录失败", slog.Any("error", err))
			os.Exit(1)
		}
	}
	metrics := observability.NewMetrics(serviceName)
	shutdownTracing, err := observability.InitTracing(context.Background(), observability.TracingConfig{
		Enabled: cfg.OTelEnabled, Endpoint: cfg.OTLPEndpoint, Insecure: cfg.OTLPInsecure,
		SampleRatio: cfg.OTelSampleRate, Service: serviceName, Version: version, Environment: cfg.Env,
	})
	if err != nil {
		logger.Error("初始化 tracing 失败", slog.Any("error", err))
		os.Exit(1)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracing(shutdownCtx); err != nil {
			logger.Warn("关闭 tracing 失败", slog.Any("error", err))
		}
	}()

	trustedProxies := ratelimit.TrustedProxySet(cfg.TrustedProxyIPs)
	allowDevActorHeader := cfg.AuthDevHeaderEnabled && cfg.Env != "production"
	deps := Deps{
		Service:             serviceName,
		Version:             version,
		Environment:         cfg.Env,
		AllowDevActorHeader: allowDevActorHeader,
		Metrics:             metrics,
		Checks: map[string]CheckFunc{
			"postgres": nil,
			"redis":    redisCheck(cfg.RedisURL),
		},
	}

	// Redis-backed limiter. The API is the only rate-limiting layer now that
	// no reverse proxy fronts it, so this is configured before serving.
	if cfg.RateLimitEnabled && strings.TrimSpace(cfg.RedisURL) != "" {
		redisOptions, redisErr := redis.ParseURL(cfg.RedisURL)
		if redisErr != nil {
			logger.Error("REDIS_URL 无法解析，限流未启用", slog.Any("error", redisErr))
			if cfg.Env == "production" {
				os.Exit(1)
			}
		} else {
			redisClient := redis.NewClient(redisOptions)
			defer func() {
				if err := redisClient.Close(); err != nil {
					logger.Warn("关闭 Redis 连接失败", slog.Any("error", err))
				}
			}()
			deps.RateLimiter = ratelimit.New(redisClient, time.Minute)
			deps.RateLimitConfig = RateLimitConfig{
				GeneralPerMinute: cfg.RateLimitGeneralPerMinute,
				AuthPerMinute:    cfg.RateLimitAuthPerMinute,
				UploadPerMinute:  cfg.RateLimitUploadPerMinute,
				TrustedProxies:   trustedProxies,
			}
		}
	} else if cfg.Env == "production" && !cfg.RateLimitEnabled {
		logger.Warn("production 未启用限流，API 暴露在请求洪峰下")
	}

	// 读写 API 需要数据库：连接并装配领域服务；Wiki 由认证请求决定。
	// 未配置 DATABASE_URL 时降级为仅探针端点（与 /readyz 的 not_configured 语义一致）。
	var writeAPI *WriteAPI
	var readAPI *ReadAPI
	var historyAPI *HistoryAPI
	var projectionAPI *ProjectionAPI
	var searchAPI *SearchAPI
	var knowledgeReadAPI *KnowledgeReadAPI
	var governanceAPI *GovernanceAPI
	var importAPI *ImportAPI
	var authAPI *AuthAPI
	var collaborationAPI *CollaborationAPI
	var collectionAPI *CollectionAPI
	var assetAPI *AssetAPI
	var datasetAPI *DatasetAPI
	var componentAPI *ComponentAPI
	var sourceAPI *SourceAPI
	var aiConfigAPI *AIConfigAPI
	var pool *pgxpool.Pool
	if cfg.DatabaseURL != "" {
		var err error
		pool, err = db.Connect(context.Background(), cfg.DatabaseURL)
		if err != nil {
			logger.Error("连接数据库失败，无法装配 API", slog.Any("error", err))
			os.Exit(1)
		}
		defer pool.Close()
		deps.Checks["postgres"] = func(ctx context.Context) error {
			return db.Ping(ctx, pool)
		}
		searchBackend, backendErr := configuredSearchBackend(context.Background(), pool, cfg)
		if backendErr != nil {
			logger.Error("装配搜索后端失败", slog.Any("error", backendErr))
			os.Exit(1)
		}
		writeAPI, readAPI, historyAPI, projectionAPI, searchAPI, knowledgeReadAPI, governanceAPI, err = assembleAPIs(pool, searchBackend)
		if err != nil {
			logger.Error("装配 API 失败", slog.Any("error", err))
			os.Exit(1)
		}
		writeAPI.pages.WithPublishObserver(metrics)
		var objectStore storage.Store
		if cfg.S3Endpoint != "" && cfg.S3Bucket != "" &&
			cfg.S3AccessKey != "" && cfg.S3SecretKey != "" {
			objectStore = storage.NewS3Store(storage.S3Config{
				Endpoint: cfg.S3Endpoint, Region: cfg.S3Region,
				Bucket: cfg.S3Bucket, AccessKey: cfg.S3AccessKey,
				SecretKey: cfg.S3SecretKey,
			})
			writeAPI.pages.WithSnapshotStorage(page.SnapshotStorageConfig{
				Store: objectStore, Environment: cfg.Env,
				MaxBytes:  cfg.RevisionArchiveMaxBytes,
				Retention: cfg.RevisionArchiveRetention,
				BatchSize: cfg.RevisionArchiveBatchSize,
			})
		}
		governanceAPI.WithRevisionStorage(writeAPI.pages)
		authorization := governance.NewAuthorizationService(pool)
		importRepo := importer.NewRepository(pool)
		importAPI = NewImportAPI(importer.NewService(importRepo, db.NewTxManager(pool), id.NewGenerator())).
			WithAuthorization(authorization)
		authService := authdomain.NewService(pool, db.NewTxManager(pool), id.NewGenerator())
		if err := authService.ConfigureSecurity(cfg.AIConfigMasterKey); err != nil {
			logger.Error("初始化账号安全加密失败")
			os.Exit(1)
		}
		if cfg.Env == "production" {
			authService.RequireEncryptedKeys()
		}
		deps.Authenticator = authdomain.NewAuthenticator(
			authService, allowDevActorHeader,
		)
		authAPI = NewAuthAPI(
			authService, cfg.AuthRegistrationEnabled,
		).WithTrustedProxies(trustedProxies)
		collaborationService := collaboration.NewService(
			pool, db.NewTxManager(pool), id.NewGenerator(),
		)
		collaborationHub := collaboration.NewHub()
		if strings.TrimSpace(cfg.RedisURL) != "" {
			options, err := redis.ParseURL(cfg.RedisURL)
			if err != nil {
				logger.Error("协作 Redis 配置无效", slog.Any("error", err))
				os.Exit(1)
			}
			client := redis.NewClient(options)
			defer client.Close()
			collaborationHub, err = collaboration.NewRedisHub(context.Background(), client)
			if err != nil {
				logger.Error("初始化协作广播失败", slog.Any("error", err))
				os.Exit(1)
			}
		}
		defer collaborationHub.Close()
		collaborationAPI = NewCollaborationAPI(
			collaborationService,
			authorization,
			collaborationHub,
			cfg.CollaborationOriginPatterns,
		).WithAuthService(authService)
		collectionAPI = NewCollectionAPI(
			collection.NewService(
				collection.NewRepository(pool), page.NewRepository(pool),
				db.NewTxManager(pool), id.NewGenerator(),
			),
		).WithAuthorization(authorization)
		datasetAPI = NewDatasetAPI(
			dataset.NewService(
				dataset.NewRepository(pool), page.NewRepository(pool),
				db.NewTxManager(pool), id.NewGenerator(),
			),
		).WithAuthorization(authorization)
		componentAPI = NewComponentAPI(
			component.NewService(
				component.NewRepository(pool), page.NewRepository(pool),
				db.NewTxManager(pool), id.NewGenerator(),
				component.NewKnowledgeRegistry(pool),
			),
		).WithAuthorization(authorization)
		sourceAPI = NewSourceAPI(evidence.NewService(
			evidence.NewRepository(pool), page.NewRepository(pool), nil, cfg.Env,
			db.NewTxManager(pool), id.NewGenerator(),
		)).WithLinkPreview(linkhealth.NewHTTPProber(nil, nil)).WithAuthorization(authorization)
		if strings.TrimSpace(cfg.AIConfigMasterKey) != "" && strings.TrimSpace(cfg.AIKernelInternalToken) != "" {
			aiConfigService, aiConfigErr := aiconfig.NewService(
				aiconfig.NewRepository(pool), db.NewTxManager(pool), id.NewGenerator(),
				governance.NewAuthorizationService(pool), cfg.AIConfigMasterKey,
			)
			if aiConfigErr != nil {
				logger.Error("装配 AI 配置服务失败", slog.Any("error", aiConfigErr))
				os.Exit(1)
			}
			kernelProvider, kernelErr := ai.NewSemanticKernelProvider(
				cfg.AIKernelURL, cfg.AIKernelInternalToken,
				ai.SemanticKernelConfigResolverFunc(func(ctx context.Context) (*ai.SemanticKernelConfig, error) {
					wikiID, ok := ai.WikiIDFromContext(ctx)
					if !ok {
						return nil, errors.New("ai: Wiki 上下文缺失")
					}
					runtime, err := aiConfigService.Runtime(ctx, wikiID)
					if err != nil {
						return nil, err
					}
					return &ai.SemanticKernelConfig{
						Provider: runtime.Provider, BaseURL: runtime.BaseURL, APIKey: runtime.APIKey,
						Model: runtime.Model, ResponseFormat: runtime.ResponseFormat,
						RequestTimeoutSeconds: runtime.RequestTimeoutSeconds,
						MaxAttempts:           runtime.MaxAttempts,
					}, nil
				}), nil,
			)
			if kernelErr != nil {
				logger.Error("装配 Semantic Kernel 客户端失败", slog.Any("error", kernelErr))
				os.Exit(1)
			}
			aiRepo := ai.NewRepository(pool)
			registry := ai.NewRegistry(aiRepo, db.NewTxManager(pool), id.NewGenerator())
			for _, prompt := range aiConfigProbePrompts() {
				if _, err := registry.EnsureActive(context.Background(), prompt.Key, prompt.Version,
					prompt.System, prompt.User, prompt.OutputSchema); err != nil {
					logger.Error("注册 AI 配置探针失败", slog.Any("error", err))
					os.Exit(1)
				}
			}
			probeGateway := ai.NewGateway(aiRepo, aiRepo, id.NewGenerator(),
				map[string]ai.Provider{aiConfigProbeProvider: kernelProvider},
				ai.GatewayConfig{Timeout: 10 * time.Minute, MaxAttempts: 1, MaxConcurrent: 4})
			aiConfigAPI = NewAIConfigAPI(aiConfigService, probeGateway, governanceAPI.auth)
		}
		governanceAPI.WithWorkingDocumentMerge(
			governance.NewMergeWorkingDocumentService(
				governanceAPI.repo,
				governance.NewPagePatchEngine(),
				governanceAPI.apply.Conflicts(),
				collaborationService,
				db.NewTxManager(pool),
				id.NewGenerator(),
			).WithAuthorization(governance.NewAuthorizationService(pool)),
			collaborationHub,
		)
		governanceAPI.WithConflictResolution(
			governance.NewConflictResolutionService(
				governanceAPI.repo, db.NewTxManager(pool), id.NewGenerator(),
			).WithAuthorization(governance.NewAuthorizationService(pool)),
		)
		if objectStore != nil {
			pageRepo := page.NewRepository(pool)
			evidenceService := evidence.NewService(evidence.NewRepository(pool), pageRepo, objectStore,
				cfg.Env, db.NewTxManager(pool), id.NewGenerator())
			importAPI.WithUploads(evidenceService, cfg.ImportUploadMaxConcurrency)
			assetAPI = NewAssetAPI(evidenceService).WithAuthorization(authorization)
		}
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.APIPort),
		Handler:           NewRouter(logger, deps, writeAPI, readAPI, historyAPI, projectionAPI, searchAPI, knowledgeReadAPI, governanceAPI, importAPI, authAPI, collaborationAPI, collectionAPI, assetAPI, datasetAPI, componentAPI, sourceAPI, aiConfigAPI),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// 监听 SIGINT/SIGTERM 触发优雅退出。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("api 启动",
			slog.String("addr", srv.Addr),
			slog.String("env", cfg.Env),
			slog.String("version", version),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http 服务异常退出", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("收到退出信号，开始优雅退出")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("优雅退出失败", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("api 已退出")
}

// assembleAPIs 在连接池上装配领域服务。Wiki 作用域只从已认证请求读取。
func assembleAPIs(pool *pgxpool.Pool, searchBackends ...wikisearch.SearchAdapter) (*WriteAPI, *ReadAPI, *HistoryAPI, *ProjectionAPI, *SearchAPI, *KnowledgeReadAPI, *GovernanceAPI, error) {
	repo := page.NewRepository(pool)
	txm := db.NewTxManager(pool)
	ids := id.NewGenerator()
	svc := page.NewService(repo, txm, ids)
	evidenceRepo := evidence.NewRepository(pool)
	evidenceService := evidence.NewService(evidenceRepo, repo, nil, "development", txm, ids)
	knowledgeRepo := knowledge.NewRepository(pool)
	knowledgeService := knowledge.NewService(knowledgeRepo, repo, txm, ids).
		WithCitationChecker(evidenceRepo)
	factConsistency := knowledge.NewFactConsistencyService(
		knowledgeRepo, txm, ids,
	)
	governanceRepo := governance.NewRepository(pool)
	proposalService := governance.NewService(governanceRepo, txm, ids)
	pagePatch := governance.NewPagePatchEngine()
	knowledgePatch := governance.NewKnowledgePatchEngine(knowledgeService)
	collectionService := collection.NewService(
		collection.NewRepository(pool), repo, txm, ids,
	)
	authorization := governance.NewAuthorizationService(pool)
	aiTrustService := governance.NewAITrustService(
		governanceRepo, authorization, txm, ids,
	)
	conflictService := governance.NewConflictService(governanceRepo, svc, knowledgeService, txm, ids)
	reviewService := governance.NewReviewService(governanceRepo, txm, ids,
		governance.NewRiskEvaluator(knowledgeService)).
		WithAuthorization(authorization).
		WithAITrust(aiTrustService)
	applyService := governance.NewApplyService(governanceRepo, svc, pagePatch, knowledgePatch,
		conflictService, txm, ids).
		WithAuthorization(authorization).
		WithCollections(collectionService)
	rollbackService := governance.NewRollbackService(governanceRepo, svc, knowledgePatch, txm, ids).
		WithAuthorization(authorization).
		WithCollections(collectionService)
	governanceAPI := NewGovernanceAPI(proposalService, governanceRepo,
		governance.NewPreviewService(governanceRepo, svc, pagePatch), reviewService,
		applyService, rollbackService).WithBulkReview(
		governance.NewBulkReviewService(governanceRepo, applyService, txm, ids).
			WithAuthorization(authorization),
	).WithAudit(governance.NewAuditService(
		governanceRepo, authorization, txm, ids,
	)).WithAuthorization(authorization).WithAITrust(aiTrustService).WithProtection(
		governance.NewProtectionService(
			governanceRepo, authorization, txm, ids,
		),
	).WithUserAdmin(
		governance.NewUserAdminService(
			governanceRepo, authorization, txm, ids,
		),
	)
	searchBackend := wikisearch.SearchAdapter(wikisearch.NewPostgresAdapter(pool))
	if len(searchBackends) > 0 && searchBackends[0] != nil {
		searchBackend = searchBackends[0]
	}
	searchAPI := NewSearchAPI(searchBackend)
	searchAPI.WithAuthorization(authorization)
	if _, postgres := searchBackend.(*wikisearch.PostgresAdapter); postgres {
		searchAPI.WithTitleAliasFallback(wikisearch.NewPageAdapter(svc))
	}
	return NewWriteAPI(svc).
			WithAuthorization(authorization).
			WithButtonActions(pageaction.NewService(svc)).
			WithCollaborationPublisher(collaboration.NewPublisher(txm, ids, svc)),
		NewReadAPI(svc, projection.NewQueries(pool)).
			WithAuthorization(authorization).
			WithDynamicRenderer(projection.NewDynamicHTMLRenderer(pool)),
		NewHistoryAPI(svc).WithAuthorization(authorization).
			WithDynamicRenderer(projection.NewDynamicHTMLRenderer(pool)),
		NewProjectionAPI(svc, projection.NewQueries(pool)).
			WithAuthorization(authorization),
		searchAPI,
		NewKnowledgeReadAPI(knowledgeService, evidenceService).
			WithMergeAuthorization(authorization).
			WithFactConsistency(factConsistency).
			WithEntityGraph(projection.NewEntityGraphService(pool)),
		governanceAPI, nil
}

func configuredSearchBackend(ctx context.Context, pool *pgxpool.Pool, cfg config.Config) (wikisearch.SearchAdapter, error) {
	adapter, err := wikisearch.NewBackend(pool, wikisearch.BackendConfig{
		Backend: cfg.SearchBackend, MeiliURL: cfg.MeiliURL, MeiliAPIKey: cfg.MeiliAPIKey,
		MeiliIndex: cfg.MeiliIndex, MeiliTimeout: cfg.MeiliTimeout,
		MeiliTaskTimeout: cfg.MeiliTaskTimeout, SemanticEnabled: cfg.SearchSemanticEnabled,
		MeiliEmbedderName: cfg.MeiliEmbedderName, MeiliEmbedderSource: cfg.MeiliEmbedderSource,
		MeiliEmbedderModel: cfg.MeiliEmbedderModel, MeiliEmbedderAPIKey: cfg.MeiliEmbedderAPIKey,
	})
	if err != nil {
		return nil, err
	}
	if meili, ok := adapter.(*wikisearch.MeilisearchAdapter); ok {
		if err := meili.EnsureIndex(ctx); err != nil {
			return nil, err
		}
	}
	return adapter, nil
}

// redisCheck 构造 Redis 就绪检查（TCP 拨号探测，P0 不引入 Redis 客户端）。
func redisCheck(redisURL string) CheckFunc {
	if redisURL == "" {
		return nil
	}
	u, err := url.Parse(redisURL)
	if err != nil || u.Host == "" {
		return nil
	}
	return func(ctx context.Context) error {
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", u.Host)
		if err != nil {
			return fmt.Errorf("redis 不可达: %w", err)
		}
		return conn.Close()
	}
}
