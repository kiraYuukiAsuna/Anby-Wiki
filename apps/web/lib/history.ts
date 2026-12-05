/**
 * 历史路径数据获取（OAuth 2.0 Bearer 客户端读取封装）。
 */
import {
  type ConfigurationParameters,
  ResponseError,
  type DocumentDiff,
  type RevisionDetail,
  type RevisionListPage,
} from "../../../contracts/generated/typescript";
import { historyApi } from "./api";

/** 历史列表每页大小（服务端首屏与客户端翻页共用）。 */
export const HISTORY_PAGE_SIZE = 20;

/** 读取结果：命中或 404（页面/Revision 不存在，或 Revision 不属于该页面）。 */
export type FetchHistoryResult<T> =
  | { kind: "ok"; data: T }
  | { kind: "not_found" };

async function fetchHistory<T>(
  request: () => Promise<T>,
): Promise<FetchHistoryResult<T>> {
  try {
    return { kind: "ok", data: await request() };
  } catch (error) {
    if (error instanceof ResponseError && error.response.status === 404) {
      return { kind: "not_found" };
    }
    throw error;
  }
}

/** 读取 Revision 历史第一页（created_at DESC, id DESC）。 */
export async function fetchRevisionList(
  id: string,
  options: ConfigurationParameters = {},
): Promise<FetchHistoryResult<RevisionListPage>> {
  const api = historyApi(options);
  return fetchHistory(() =>
    api.listRevisions({ id, pageSize: HISTORY_PAGE_SIZE }),
  );
}

/** 读取单版详情（Revision 元信息 + canonical AST）。 */
export async function fetchRevisionDetail(
  id: string,
  rid: string,
  options: ConfigurationParameters = {},
  includeRender = false,
): Promise<FetchHistoryResult<RevisionDetail>> {
  const api = historyApi(options);
  return fetchHistory(() => api.getRevision({ id, rid, includeRender }));
}

/** 读取两版结构 Diff（from=base，to=current）。 */
export async function fetchRevisionDiff(
  id: string,
  from: string,
  to: string,
  options: ConfigurationParameters = {},
): Promise<FetchHistoryResult<DocumentDiff>> {
  const api = historyApi(options);
  return fetchHistory(() => api.diffRevisions({ id, from, to }));
}
