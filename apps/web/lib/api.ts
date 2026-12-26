/**
 * API 客户端唯一入口。
 *
 * 客户端由 `npm run gen:client` 从 contracts/openapi/openapi.yaml 生成
 * （产物：contracts/generated/typescript，禁止手改）。
 * 页面与组件禁止手写 fetch URL 或 DTO 类型，一律经由本模块导出的客户端访问后端；
 * 所有鉴权统一走 OAuth 2.0 `Authorization: Bearer` 与自动单飞刷新，不使用认证 Cookie。
 */
import { toast } from "sonner";
import {
  AccountApi,
  AdminApi,
  AssetsApi,
  AuthApi,
  CollectionsApi,
  ComponentsApi,
  Configuration,
  GovernanceApi,
  HistoryApi,
  ImportsApi,
  KnowledgeApi,
  PagesApi,
  ProjectionApi,
  ReadingApi,
  ResponseError,
  SearchApi,
  SourcesApi,
  WikiApi,
  type ConfigurationParameters,
  type Middleware,
} from "../../../contracts/generated/typescript";
import { v4 as uuidv4 } from "uuid";
import {
  clearStoredTokens,
  ensureValidAccessToken,
  readStoredTokens,
} from "@/lib/oauth-tokens";
import {
  selectedWikiIDFromDocument,
  WIKI_CONTEXT_HEADER,
} from "@/lib/wiki-context";

/**
 * 后端 API 基础地址。
 */
export function getBaseUrl(): string {
  if (typeof window === "undefined") {
    return (
      process.env.API_BASE_URL ??
      process.env.NEXT_PUBLIC_API_BASE_URL ??
      "http://localhost:8080"
    );
  }
  return process.env.NEXT_PUBLIC_API_BASE_URL ?? window.location.origin;
}

/** 生成请求 ID，用于全链路追踪（trace/log 关联）。 */
export function makeRequestId(): string {
  return uuidv4();
}

export interface ApiErrorBody {
  code?: string;
  message?: string;
  error?: string;
  error_description?: string;
  request_id?: string;
  details?: Record<string, unknown>;
}

/** 从生成的 ResponseError 克隆并读取 JSON 错误载荷；非 ResponseError 或非 JSON 返回 null。 */
export async function readApiErrorBody(
  error: unknown,
): Promise<ApiErrorBody | null> {
  if (!(error instanceof ResponseError)) return null;
  try {
    const body: unknown = await error.response.clone().json();
    return body !== null && typeof body === "object" && !Array.isArray(body)
      ? (body as ApiErrorBody)
      : null;
  } catch {
    return null;
  }
}

/** 从生成的 ResponseError 中提取服务端契约错误描述；缺失或非 JSON 时回退到 fallback。 */
export async function readApiError(
  error: unknown,
  fallback: string,
): Promise<string> {
  const body = await readApiErrorBody(error);
  const message =
    typeof body?.message === "string"
      ? body.message.trim()
      : typeof body?.error_description === "string"
        ? body.error_description.trim()
        : "";
  return message || fallback;
}

const rateLimitDeadlines = new WeakMap<Response, number>();

/** 响应到达时记录的恢复时刻，供页面稳定显示。 */
export function rateLimitRetryAt(response: Response): number | undefined {
  return rateLimitDeadlines.get(response);
}

/** Retry-After 支持秒数和 HTTP 日期；缺失时等待一个默认限流窗口。 */
export function retryAfterSeconds(response: Response): number {
  const recorded = rateLimitRetryAt(response);
  if (recorded !== undefined) {
    return Math.max(1, Math.ceil((recorded - Date.now()) / 1000));
  }
  const value = response.headers.get("Retry-After")?.trim();
  if (value && /^\d+$/.test(value)) {
    return Math.max(1, Number(value));
  }
  const deadline = value ? Date.parse(value) : NaN;
  return Number.isFinite(deadline)
    ? Math.max(1, Math.ceil((deadline - Date.now()) / 1000))
    : 60;
}

const PUBLIC_UNAUTHENTICATED_PATHS = [
  "/api/v1/auth/login",
  "/api/v1/auth/register",
  "/api/v1/auth/mfa/verify",
  "/api/v1/auth/forgot-password",
  "/api/v1/auth/reset-password",
  "/api/v1/auth/verify-email",
  "/oauth/token",
  "/oauth/revoke",
  "/.well-known/",
];

function isPublicAuthPath(rawUrl: string): boolean {
  try {
    const pathname = new URL(rawUrl, "http://localhost").pathname;
    return PUBLIC_UNAUTHENTICATED_PATHS.some((prefix) =>
      pathname.startsWith(prefix),
    );
  } catch {
    return false;
  }
}

/** 为每个请求注入 X-Request-ID、X-Wiki-ID 与 OAuth 2.0 Bearer Token，并在 401 时单飞刷新重试一次。 */
const authAndRequestMiddleware: Middleware = {
  pre: async (context) => {
    const headers = new Headers(context.init.headers);
    headers.set("X-Request-ID", makeRequestId());
    const wikiID = selectedWikiIDFromDocument();
    if (wikiID && !headers.has(WIKI_CONTEXT_HEADER)) {
      headers.set(WIKI_CONTEXT_HEADER, wikiID);
    }
    if (
      typeof window !== "undefined" &&
      !headers.has("Authorization") &&
      !isPublicAuthPath(context.url)
    ) {
      const token = await ensureValidAccessToken(getBaseUrl());
      if (token) {
        headers.set("Authorization", `Bearer ${token}`);
      }
    }
    return {
      url: context.url,
      init: {
        ...context.init,
        headers,
      },
    };
  },
  post: async ({ url, init, response }) => {
    if (response.status === 429) {
      rateLimitDeadlines.set(
        response,
        Date.now() + retryAfterSeconds(response) * 1000,
      );
      if (typeof window !== "undefined") {
        toast.warning("请求过于频繁", {
          id: "api-rate-limit",
          description: `请在 ${retryAfterSeconds(response)} 秒后重试。`,
        });
      }
      return response;
    }
    if (
      response.status === 401 &&
      typeof window !== "undefined" &&
      !isPublicAuthPath(url)
    ) {
      const session = readStoredTokens();
      const sentAuth = new Headers(init.headers).get("Authorization");
      let retryToken: string | null = null;
      if (session?.refreshToken && sentAuth === `Bearer ${session.accessToken}`) {
        retryToken = await ensureValidAccessToken(getBaseUrl(), true);
      } else if (
        session &&
        sentAuth?.startsWith("Bearer ") &&
        sentAuth !== `Bearer ${session.accessToken}` &&
        session.accessExpiresAt > Date.now()
      ) {
        // Another concurrent request already rotated the access token while this
        // request was in flight; retry once with the fresh token.
        retryToken = session.accessToken;
      }
      if (retryToken) {
        const retryHeaders = new Headers(init.headers);
        retryHeaders.set("Authorization", `Bearer ${retryToken}`);
        retryHeaders.set("X-Request-ID", makeRequestId());
        const retryResponse = await fetch(url, {
          ...init,
          headers: retryHeaders,
        });
        if (retryResponse.status === 401 && readStoredTokens()?.accessToken === retryToken) {
          clearStoredTokens();
        }
        return retryResponse;
      }
    }
    return response;
  },
};

function makeConfig(overrides: ConfigurationParameters = {}): Configuration {
  return new Configuration({
    basePath: getBaseUrl(),
    credentials: "omit",
    middleware: [authAndRequestMiddleware],
    ...overrides,
  });
}

/** 本地账号注册、密码/MFA 登录与 OAuth 2.0 授权客户端。 */
export function authApi(overrides: ConfigurationParameters = {}): AuthApi {
  return new AuthApi(makeConfig(overrides));
}

/** 当前登录账号资料、安全设置与模型配置客户端。 */
export function accountApi(overrides: ConfigurationParameters = {}): AccountApi {
  return new AccountApi(makeConfig(overrides));
}

/** 管理员站点运行时配置、邮件与 OAuth 客户端管理。 */
export function adminApi(overrides: ConfigurationParameters = {}): AdminApi {
  return new AdminApi(makeConfig(overrides));
}

/** 媒体资产目录、上传、不可变版本元数据与内容客户端。 */
export function assetsApi(overrides: ConfigurationParameters = {}): AssetsApi {
  return new AssetsApi(makeConfig(overrides));
}

/** 来源目录、版本、分片与 Citation 证据客户端。 */
export function sourcesApi(overrides: ConfigurationParameters = {}): SourcesApi {
  return new SourcesApi(makeConfig(overrides));
}

/** 页面写 API 客户端（创建、改名、发布 Revision、协作票据等）。 */
export function pagesApi(overrides: ConfigurationParameters = {}): PagesApi {
  return new PagesApi(makeConfig(overrides));
}

/** 当前 Wiki 页面阅读客户端。 */
export function readingApi(overrides: ConfigurationParameters = {}): ReadingApi {
  return new ReadingApi(makeConfig(overrides));
}

/** 页面 Revision 历史、结构 Diff 与回滚客户端。 */
export function historyApi(overrides: ConfigurationParameters = {}): HistoryApi {
  return new HistoryApi(makeConfig(overrides));
}

/** 页面与知识/证据关系投影查询客户端。 */
export function projectionApi(
  overrides: ConfigurationParameters = {},
): ProjectionApi {
  return new ProjectionApi(makeConfig(overrides));
}

/** 当前 Wiki 搜索客户端。 */
export function searchApi(overrides: ConfigurationParameters = {}): SearchApi {
  return new SearchApi(makeConfig(overrides));
}

/** Entity、Claim 与 Citation 稳定 ID 详情客户端。 */
export function knowledgeApi(
  overrides: ConfigurationParameters = {},
): KnowledgeApi {
  return new KnowledgeApi(makeConfig(overrides));
}

/** Manual/Rule/Dynamic Collection 客户端。 */
export function collectionsApi(
  overrides: ConfigurationParameters = {},
): CollectionsApi {
  return new CollectionsApi(makeConfig(overrides));
}

/** 信息框组件注册、不可变版本与预览客户端。 */
export function componentsApi(
  overrides: ConfigurationParameters = {},
): ComponentsApi {
  return new ComponentsApi(makeConfig(overrides));
}

/** Proposal、审核、预览、Apply、批量审核与保护策略客户端。 */
export function governanceApi(
  overrides: ConfigurationParameters = {},
): GovernanceApi {
  return new GovernanceApi(makeConfig(overrides));
}

/** Wiki 成员、角色与页面分享客户端。 */
export function wikiApi(overrides: ConfigurationParameters = {}): WikiApi {
  return new WikiApi(makeConfig(overrides));
}

/** AI 来源导入任务客户端。 */
export function importsApi(overrides: ConfigurationParameters = {}): ImportsApi {
  return new ImportsApi(makeConfig(overrides));
}
