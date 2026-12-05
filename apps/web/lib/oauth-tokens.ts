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
}

export interface OAuthTokenPayload {
  accessToken?: string;
  expiresIn?: number;
  refreshToken?: string;
  refreshExpiresIn?: number;
  scope?: string;
  clientId?: string;
}

let inflightRefresh: Promise<string | null> | null = null;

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
          : OAUTH_WEB_CLIENT_ID,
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
  if (!payload.accessToken) return false;
  const now = Date.now();
  const expiresInMs =
    typeof payload.expiresIn === "number" && payload.expiresIn > 0
      ? payload.expiresIn * 1000
      : 8 * 3600 * 1000;
  const refreshExpiresInMs =
    typeof payload.refreshExpiresIn === "number" && payload.refreshExpiresIn > 0
      ? payload.refreshExpiresIn * 1000
      : undefined;
  const previous = readStoredTokens();
  saveStoredTokens({
    accessToken: payload.accessToken,
    accessExpiresAt: now + expiresInMs,
    refreshToken: payload.refreshToken ?? previous?.refreshToken,
    refreshExpiresAt: refreshExpiresInMs
      ? now + refreshExpiresInMs
      : payload.refreshToken
        ? now + 7 * 24 * 3600 * 1000
        : previous?.refreshExpiresAt,
    scope: payload.scope ?? previous?.scope,
    clientId: payload.clientId ?? previous?.clientId ?? OAUTH_WEB_CLIENT_ID,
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
): Promise<string | null> {
  const run = async (): Promise<string | null> => {
    const latest = readStoredTokens();
    if (!latest) return null;
    // Another tab may already have rotated the token while we waited for the lock.
    if (
      latest.refreshToken &&
      latest.refreshToken !== expectedRefreshToken &&
      latest.accessExpiresAt - Date.now() > PROACTIVE_REFRESH_MARGIN_MS
    ) {
      return latest.accessToken;
    }
    if (!latest.refreshToken) {
      if (latest.accessExpiresAt > Date.now()) {
        return latest.accessToken;
      }
      clearStoredTokens();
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
        client_id: latest.clientId || OAUTH_WEB_CLIENT_ID,
        refresh_token: latest.refreshToken,
      }),
    });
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
    if (!body.access_token) {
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
  if (!inflightRefresh) {
    inflightRefresh = performLockedRefresh(baseUrl, current.refreshToken)
      .catch(() => (current.accessExpiresAt > Date.now() ? current.accessToken : null))
      .finally(() => {
        inflightRefresh = null;
      });
  }
  return inflightRefresh;
}
