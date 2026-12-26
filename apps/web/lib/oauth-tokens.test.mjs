import assert from "node:assert/strict";
import { afterEach, beforeEach, test } from "node:test";
import {
  clearStoredTokens, ensureValidAccessToken, readStoredTokens, saveOAuthTokensFromResponse,
} from "./oauth-tokens.ts";

const originalFetch = globalThis.fetch;
const login = (name) => saveOAuthTokensFromResponse({
  accessToken: name, expiresIn: 600, refreshToken: name + "-refresh", refreshExpiresIn: 3600,
});

beforeEach(() => {
  const values = new Map();
  globalThis.window = {
    localStorage: {
      getItem: (key) => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: (key) => values.delete(key),
    },
    dispatchEvent: () => true,
  };
});

afterEach(() => {
  delete globalThis.window;
  globalThis.fetch = originalFetch;
});

test("a new grant cannot inherit another login's refresh token", () => {
  login("first");
  saveOAuthTokensFromResponse({ accessToken: "second", expiresIn: 300 });
  assert.equal(readStoredTokens()?.refreshToken, undefined);
});

for (const status of [200, 401]) {
  for (const next of ["logout", "login"]) {
    test(`a late ${status} refresh cannot undo ${next}`, async () => {
      login("first");
      const started = Promise.withResolvers();
      const response = Promise.withResolvers();
      globalThis.fetch = () => {
        started.resolve();
        return response.promise;
      };
      const refresh = ensureValidAccessToken("https://example.invalid", true);
      await started.promise;
      if (next === "logout") clearStoredTokens();
      else login("second");
      response.resolve(Response.json({
        access_token: "late", expires_in: 600, refresh_token: "rotated", refresh_expires_in: 3600,
      }, { status }));
      assert.equal(await refresh, null);
      assert.equal(readStoredTokens()?.accessToken, next === "logout" ? undefined : "second");
    });
  }
}

test("concurrent requests share a refresh and persist the rotated grant", async () => {
  login("first");
  let calls = 0;
  globalThis.fetch = async () => {
    calls++;
    return Response.json({
      access_token: "next", expires_in: 600, refresh_token: "rotated", refresh_expires_in: 3600,
    });
  };
  const refresh = () => ensureValidAccessToken("https://example.invalid", true);
  assert.deepEqual(await Promise.all([refresh(), refresh()]), ["next", "next"]);
  assert.equal(calls, 1);
  assert.equal(readStoredTokens()?.refreshToken, "rotated");
});

test("waiting on cross-tab lock reuses same-session rotated access token", async () => {
  login("first");
  const sessionId = readStoredTokens()?.sessionId;
  assert.ok(sessionId);
  const originalNavigator = globalThis.navigator;
  let fetchCalled = false;
  globalThis.fetch = async () => {
    fetchCalled = true;
    throw new Error("should not call fetch after sibling tab rotated token");
  };
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: {
      locks: {
        request: async (_name, callback) => {
          saveOAuthTokensFromResponse({
            accessToken: "rotated-access",
            expiresIn: 600,
            refreshToken: "rotated-refresh",
            refreshExpiresIn: 3600,
            sessionId,
          });
          return callback();
        },
      },
    },
  });
  try {
    const token = await ensureValidAccessToken("https://example.invalid", true);
    assert.equal(token, "rotated-access");
    assert.equal(fetchCalled, false);
  } finally {
    Object.defineProperty(globalThis, "navigator", {
      configurable: true,
      value: originalNavigator,
    });
  }
});
