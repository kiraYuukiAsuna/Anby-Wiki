/**
 * API 客户端唯一入口。
 *
 * 客户端由 `npm run gen:client` 从 contracts/openapi/openapi.yaml 生成
 * （产物：contracts/generated/typescript，禁止手改）。
 * 页面与组件禁止手写 fetch URL 或 DTO 类型，一律经由本模块导出的客户端访问后端；
 * 远端数据缓存统一走 SWR。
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
import { clientUUID } from "@/lib/client-uuid";
import {
  selectedWikiIDFromDocument,
  WIKI_CONTEXT_HEADER,
} from "@/lib/wiki-context";

/**
 * 后端 API 基础地址，本地开发默认指向 Go API 服务。
 *
 * 配置优先级（服务端）：API_BASE_URL > NEXT_PUBLIC_API_BASE_URL > 默认值。
 * 原因：NEXT_PUBLIC_* 变量在客户端构建期内联，无法支持运行时配置；
 * 服务端组件（SSR）允许读取运行时环境变量，因此部署时如需不改构建产物
 * 就切换后端地址，应设置 API_BASE_URL（仅服务端可见，不会泄漏到客户端）。
 * 客户端组件（SWR 等）只能使用构建期内联的 NEXT_PUBLIC_API_BASE_URL。
 */
export function getBaseUrl(): string {
  if (typeof window === "undefined") {
    return (
      process.env.API_BASE_URL ??
      process.env.NEXT_PUBLIC_API_BASE_URL ??
      "http://localhost:8080"
    );
  }
  // 浏览器默认走当前 Next.js origin；next.config.ts 将 /api 代理到 Go API。
  // 开发与生产均由 Next.js 同源转发 /api，浏览器不依赖跨域放行。
  return process.env.NEXT_PUBLIC_API_BASE_URL ?? window.location.origin;
}

/** 生成请求 ID，用于全链路追踪（trace/log 关联）。 */
export function makeRequestId(): string {
  return clientUUID();
}

export interface ApiErrorBody {
  code?: string;
  message?: string;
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
    typeof body?.message === "string" ? body.message.trim() : "";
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

/** 为每个请求注入请求 ID 和当前 Wiki 上下文。 */
const requestIdMiddleware: Middleware = {
  pre: async (context) => {
    const headers = new Headers(context.init.headers);
    headers.set("X-Request-ID", makeRequestId());
    const wikiID = selectedWikiIDFromDocument();
    if (wikiID) {
      headers.set(WIKI_CONTEXT_HEADER, wikiID);
    }
    return {
      url: context.url,
      init: {
        ...context.init,
        headers,
      },
    };
  },
  post: async ({ response }) => {
    if (response.status === 429) {
      rateLimitDeadlines.set(response, Date.now() + retryAfterSeconds(response) * 1000);
      if (typeof window !== "undefined") {
        toast.warning("请求过于频繁", {
          id: "api-rate-limit",
          description: `请在 ${retryAfterSeconds(response)} 秒后重试。`,
        });
      }
    }
    return response;
  },
};

function makeConfig(overrides: ConfigurationParameters = {}): Configuration {
  return new Configuration({
    basePath: getBaseUrl(),
    credentials: "same-origin",
    middleware: [requestIdMiddleware],
    ...overrides,
  });
}

/** 本地账号注册、密码登录与服务端 session 客户端。 */
export function authApi(overrides: ConfigurationParameters = {}): AuthApi {
  return new AuthApi(makeConfig(overrides));
}

/** 当前登录账号资料与模型配置客户端。 */
export function accountApi(overrides: ConfigurationParameters = {}): AccountApi {
  return new AccountApi(makeConfig(overrides));
}

/** 管理员站点运行时配置客户端。 */
export function adminApi(overrides: ConfigurationParameters = {}): AdminApi {
  return new AdminApi(makeConfig(overrides));
}

/** 媒体资产目录、上传、不可变版本元数据与内容客户端。 */
export function assetsApi(overrides: ConfigurationParameters = {}): AssetsApi {
  return new AssetsApi(makeConfig(overrides));
}

/** 来源目录、不可变版本、分片与 Citation 证据客户端。 */
export function sourcesApi(
  overrides: ConfigurationParameters = {},
): SourcesApi {
  return new SourcesApi(makeConfig(overrides));
}

/** 页面写 API 客户端（创建/改名/发布 Revision）。 */
export function pagesApi(overrides: ConfigurationParameters = {}): PagesApi {
  return new PagesApi(makeConfig(overrides));
}

/** 当前登录 Wiki 的页面阅读 API 客户端。 */
export function readingApi(overrides: ConfigurationParameters = {}): ReadingApi {
  return new ReadingApi(makeConfig(overrides));
}

/** 当前登录 Wiki 的 Revision 列表、详情、结构 Diff 与回滚客户端。 */
export function historyApi(overrides: ConfigurationParameters = {}): HistoryApi {
  return new HistoryApi(makeConfig(overrides));
}

/** 当前登录 Wiki 的反向链接与文档目录投影客户端。 */
export function projectionApi(overrides: ConfigurationParameters = {}): ProjectionApi {
  return new ProjectionApi(makeConfig(overrides));
}

/** 当前登录 Wiki 的页面搜索客户端。 */
export function searchApi(overrides: ConfigurationParameters = {}): SearchApi {
  return new SearchApi(makeConfig(overrides));
}

/** 当前登录 Wiki 的 Knowledge 客户端；Entity 合并需要管理员权限。 */
export function knowledgeApi(
  overrides: ConfigurationParameters = {},
): KnowledgeApi {
  return new KnowledgeApi(makeConfig(overrides));
}

/** 当前登录 Wiki 的 Manual/Rule Collection 与物化成员客户端。 */
export function collectionsApi(
  overrides: ConfigurationParameters = {},
): CollectionsApi {
  return new CollectionsApi(makeConfig(overrides));
}

/** 信息框组件注册、版本生命周期与可信服务端预览客户端。 */
export function componentsApi(
  overrides: ConfigurationParameters = {},
): ComponentsApi {
  return new ComponentsApi(makeConfig(overrides));
}

/** Proposal、Preview、Review、Apply 与 ChangeBatch 回滚客户端。 */
export function governanceApi(
  overrides: ConfigurationParameters = {},
): GovernanceApi {
  return new GovernanceApi(makeConfig(overrides));
}

/** 当前 Wiki 的成员、协作者与角色客户端。 */
export function wikiApi(overrides: ConfigurationParameters = {}): WikiApi {
  return new WikiApi(makeConfig(overrides));
}

/** AI 来源导入任务、阶段进度、取消与重试客户端。 */
export function importsApi(
  overrides: ConfigurationParameters = {},
): ImportsApi {
  return new ImportsApi(makeConfig(overrides));
}
