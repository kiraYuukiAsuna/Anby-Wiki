"use client";

import { useEffect, useState } from "react";
import useSWR, { SWRConfig, type SWRConfiguration } from "swr";
import {
  ResponseError,
  type AuthSession,
} from "../../../contracts/generated/typescript";

import { authApi, retryAfterSeconds } from "@/lib/api";
import {
  clearStoredTokens,
  hasStoredSession,
  OAUTH_TOKENS_CHANGED_EVENT,
  OAUTH_TOKENS_STORAGE_KEY,
  readStoredTokens,
} from "@/lib/oauth-tokens";

export const AUTH_SESSION_KEY = "auth:session";
/** 站内本地账号登录页。 */
export const LOGIN_PATH = "/login";

export function isUnauthorized(error: unknown): error is ResponseError {
  return error instanceof ResponseError && error.response.status === 401;
}

const sessionErrorRetry: NonNullable<SWRConfiguration["onErrorRetry"]> = (
  error,
  key,
  config,
  revalidate,
  options,
) => {
  if (isUnauthorized(error)) return;
  if (error instanceof ResponseError && error.response.status === 429) {
    setTimeout(
      () => revalidate(options),
      retryAfterSeconds(error.response) * 1000,
    );
    return;
  }
  SWRConfig.defaultValue.onErrorRetry(error, key, config, revalidate, options);
};

export function useSession(): {
  session: AuthSession | undefined;
  isLoading: boolean;
  isAuthenticated: boolean;
  error: unknown;
  mutate: () => Promise<AuthSession | undefined>;
} {
  const [hydrated, setHydrated] = useState(false);
  const [hasTokens, setHasTokens] = useState(false);

  useEffect(() => {
    const sync = () => {
      setHasTokens(hasStoredSession());
      setHydrated(true);
    };
    sync();
    const onStorage = (event: StorageEvent) => {
      if (event.key === null || event.key === OAUTH_TOKENS_STORAGE_KEY) {
        sync();
      }
    };
    window.addEventListener(OAUTH_TOKENS_CHANGED_EVENT, sync);
    window.addEventListener("storage", onStorage);
    return () => {
      window.removeEventListener(OAUTH_TOKENS_CHANGED_EVENT, sync);
      window.removeEventListener("storage", onStorage);
    };
  }, []);

  const { data, error, isLoading, mutate } = useSWR(
    hydrated && hasTokens ? AUTH_SESSION_KEY : null,
    () => {
      const tokenAtStart = readStoredTokens()?.accessToken;
      return authApi()
        .getSession()
        .catch((err: unknown) => {
          if (
            isUnauthorized(err) &&
            (!tokenAtStart || readStoredTokens()?.accessToken === tokenAtStart)
          ) {
            clearStoredTokens();
          }
          throw err;
        });
    },
    {
      shouldRetryOnError: (candidate) => !isUnauthorized(candidate),
      onErrorRetry: sessionErrorRetry,
      revalidateOnFocus: true,
    },
  );

  if (!hydrated) {
    return {
      session: undefined,
      isLoading: true,
      isAuthenticated: false,
      error: undefined,
      mutate: () => mutate(),
    };
  }
  if (!hasTokens) {
    return {
      session: undefined,
      isLoading: false,
      isAuthenticated: false,
      error: undefined,
      mutate: () => mutate(),
    };
  }
  const session = isUnauthorized(error) ? undefined : data;
  return {
    session,
    isLoading,
    isAuthenticated: Boolean(session),
    error: isUnauthorized(error) ? undefined : error,
    mutate: () => mutate(),
  };
}
