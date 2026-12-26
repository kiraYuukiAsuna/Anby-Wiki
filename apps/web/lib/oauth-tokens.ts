export const OAUTH_TOKENS_STORAGE_KEY = "anby:oauth:tokens";
export const OAUTH_TOKENS_CHANGED_EVENT = "anby:oauth:changed";
export const OAUTH_WEB_CLIENT_ID = "anby-web";

const PROACTIVE_REFRESH_MARGIN_MS = 60_000;

export interface StoredOAuthTokens {
  accessToken: string;
  accessExpiresAt: number;
  refreshToken?: string;
  refreshExpiresAt?: number;
  scope?: string;
  clientId?: string;
  sessionId?: string;
}

export interface OAuthTokenPayload {
  accessToken?: string;
  expiresIn?: number;
  refreshToken?: string;
  refreshExpiresIn?: number;
  scope?: string;
  clientId?: string;
  sessionId?: string;
}

function generateSessionId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

let inflightRefresh: { token: string; result: Promise<string | null> } | null = null;

function notifyTokensChanged() {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new Event(OAUTH_TOKENS_CHANGED_EVENT));
}

export function readStoredTokens(): StoredOAuthTokens | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(OAUTH_TOKENS_STORAGE_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return null;
    const record = parsed as Record<string, unknown>;
    if (
      typeof record.accessToken !== "string" ||
      !record.accessToken ||
      typeof record.accessExpiresAt !== "number"
    ) {
      return null;
    }
    return {
      accessToken: record.accessToken,
      accessExpiresAt: record.accessExpiresAt,
      refreshToken:
        typeof record.refreshToken === "string" && record.refreshToken
          ? record.refreshToken
          : undefined,
      refreshExpiresAt:
        typeof record.refreshExpiresAt === "number"
          ? record.refreshExpiresAt
          : undefined,
      scope: typeof record.scope === "string" ? record.scope : undefined,
      clientId:
        typeof record.clientId === "string" && record.clientId
          ? record.clientId
          : undefined,
      sessionId:
        typeof record.sessionId === "string" && record.sessionId
          ? record.sessionId
          : undefined,
    };
  } catch {
    return null;
  }
}

export function saveStoredTokens(tokens: StoredOAuthTokens): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(
      OAUTH_TOKENS_STORAGE_KEY,
      JSON.stringify(tokens),
    );
  } catch {
    // Storage quota or restricted browser context.
  }
  notifyTokensChanged();
}

export function saveOAuthTokensFromResponse(payload: OAuthTokenPayload): boolean {
  if (!payload.accessToken || !payload.expiresIn || payload.expiresIn <= 0) return false;
  const now = Date.now();
  const refresh = payload.refreshToken && payload.refreshExpiresIn && payload.refreshExpiresIn > 0
    ? { refreshToken: payload.refreshToken, refreshExpiresAt: now + payload.refreshExpiresIn * 1000 }
    : {};
  saveStoredTokens({
    accessToken: payload.accessToken,
    accessExpiresAt: now + payload.expiresIn * 1000,
    ...refresh,
    scope: payload.scope,
    clientId: payload.clientId ?? OAUTH_WEB_CLIENT_ID,
    sessionId: payload.sessionId ?? generateSessionId(),
  });
  return true;
}

export function clearStoredTokens(): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(OAUTH_TOKENS_STORAGE_KEY);
  } catch {
    // Ignore storage errors.
  }
  notifyTokensChanged();
}

export function hasStoredSession(): boolean {
  const tokens = readStoredTokens();
  if (!tokens) return false;
  const now = Date.now();
  if (tokens.accessExpiresAt > now) return true;
  if (
    tokens.refreshToken &&
    (!tokens.refreshExpiresAt || tokens.refreshExpiresAt > now)
  ) {
    return true;
  }
  return false;
}

async function performLockedRefresh(
  baseUrl: string,
  expectedRefreshToken: string,
  expectedSessionId?: string,
): Promise<string | null> {
  const run = async (): Promise<string | null> => {
    const latest = readStoredTokens();
    if (!latest) return null;
    if (latest.refreshToken !== expectedRefreshToken) {
      // Another tab rotated the same grant session while we waited on the lock.
      if (
        expectedSessionId &&
        latest.sessionId === expectedSessionId &&
        latest.accessExpiresAt > Date.now()
      ) {
        return latest.accessToken;
      }
      // A logout or a different account login replaced the grant.
      return null;
    }
    const response = await fetch(`${baseUrl}/oauth/token`, {
      method: "POST",
      credentials: "omit",
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json",
      },
      body: JSON.stringify({
        grant_type: "refresh_token",
        client_id: latest.clientId ?? OAUTH_WEB_CLIENT_ID,
        refresh_token: latest.refreshToken,
      }),
    });
    if (readStoredTokens()?.refreshToken !== expectedRefreshToken) return null;
    if (response.status === 400 || response.status === 401) {
      clearStoredTokens();
      return null;
    }
    if (!response.ok) {
      return latest.accessExpiresAt > Date.now() ? latest.accessToken : null;
    }
    const body = (await response.json()) as {
      access_token?: string;
      expires_in?: number;
      refresh_token?: string;
      refresh_expires_in?: number;
      scope?: string;
      client_id?: string;
    };
    if (readStoredTokens()?.refreshToken !== expectedRefreshToken) return null;
    if (!body.access_token || !body.expires_in || body.expires_in <= 0) {
      clearStoredTokens();
      return null;
    }
    saveOAuthTokensFromResponse({
      accessToken: body.access_token,
      expiresIn: body.expires_in,
      refreshToken: body.refresh_token,
      refreshExpiresIn: body.refresh_expires_in,
      scope: body.scope,
      clientId: body.client_id ?? latest.clientId ?? OAUTH_WEB_CLIENT_ID,
      sessionId: latest.sessionId ?? expectedSessionId,
    });
    return body.access_token;
  };

  if (typeof navigator !== "undefined" && navigator.locks?.request) {
    return navigator.locks.request("anby-oauth-refresh", run);
  }
  return run();
}

export async function ensureValidAccessToken(
  baseUrl: string,
  forceRefresh = false,
): Promise<string | null> {
  if (typeof window === "undefined") return null;
  const current = readStoredTokens();
  if (!current) return null;
  const now = Date.now();
  if (
    !forceRefresh &&
    current.accessExpiresAt - now > PROACTIVE_REFRESH_MARGIN_MS
  ) {
    return current.accessToken;
  }
  if (
    !current.refreshToken ||
    (current.refreshExpiresAt !== undefined && current.refreshExpiresAt <= now)
  ) {
    if (!forceRefresh && current.accessExpiresAt > now) {
      return current.accessToken;
    }
    clearStoredTokens();
    return null;
  }
  const token = current.refreshToken;
  const sessionId = current.sessionId;
  if (inflightRefresh?.token !== token) {
    const result = performLockedRefresh(baseUrl, token, sessionId)
      .catch(() => {
        const latest = readStoredTokens();
        return latest?.refreshToken === token && latest.accessExpiresAt > Date.now()
          ? latest.accessToken
          : null;
      })
      .finally(() => {
        if (inflightRefresh?.result === result) inflightRefresh = null;
      });
    inflightRefresh = { token, result };
  }
  return inflightRefresh.result;
}
