const ASSET_CONTENT_PATH =
  /\/api\/v1\/assets\/revisions\/([0-9a-fA-F-]+)\/content(#[^"'\s>]*)?/;

const ASSET_ATTR_PATTERN =
  /\b(src|poster|href)="(\/api\/v1\/assets\/revisions\/[0-9a-fA-F-]+\/content(?:#[^"]*)?)"/g;

/**
 * Rewrites private `/api/v1/assets/revisions/{id}/content` attributes in
 * server-rendered HTML into deferred data attributes so the browser never
 * fires unauthenticated cookie-less requests before Bearer hydration runs.
 */
export function prepareAuthenticatedAssetHtml(html: string): string {
  if (!html || !html.includes("/api/v1/assets/revisions/")) {
    return html;
  }
  return html.replace(ASSET_ATTR_PATTERN, (_match, attr: string, url: string) => {
    return `data-anby-asset-${attr}="${url}"`;
  });
}

export function parseAssetReference(
  raw: string,
): { revisionId: string; fragment: string } | null {
  const match = ASSET_CONTENT_PATH.exec(raw);
  if (!match?.[1]) return null;
  return { revisionId: match[1], fragment: match[2] ?? "" };
}
