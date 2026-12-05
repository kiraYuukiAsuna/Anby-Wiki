export const WIKI_CONTEXT_STORAGE_KEY = "anby:wiki:id";
export const WIKI_CONTEXT_HEADER = "X-Wiki-ID";

export function selectedWikiIDFromDocument(): string | undefined {
  if (typeof window === "undefined") return undefined;
  try {
    const value = window.localStorage.getItem(WIKI_CONTEXT_STORAGE_KEY)?.trim();
    return value || undefined;
  } catch {
    return undefined;
  }
}

export function persistSelectedWikiID(wikiID: string) {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(WIKI_CONTEXT_STORAGE_KEY, wikiID);
  } catch {
    // Ignore storage errors.
  }
}

export function clearSelectedWikiID() {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(WIKI_CONTEXT_STORAGE_KEY);
  } catch {
    // Ignore storage errors.
  }
}
