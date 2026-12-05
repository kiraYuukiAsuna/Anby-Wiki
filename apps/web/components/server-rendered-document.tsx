"use client";

import { useEffect, useMemo, useRef } from "react";
import {
  hydrateAuthenticatedAssets,
  prepareAuthenticatedAssetHtml,
} from "@/lib/hydrate-asset-elements";

/**
 * Reads the server's versioned RenderedPage projection.
 *
 * The HTML is not arbitrary page input: backend/internal/render escapes every
 * AST value and only permits in-process component renderers. Private asset
 * links are hydrated client-side via OAuth 2.0 Bearer blob URLs so no auth
 * cookies are needed.
 */
export function ServerRenderedDocument({
  html,
  rendererVersion,
}: {
  html: string;
  rendererVersion: string;
}) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const preparedHtml = useMemo(
    () => prepareAuthenticatedAssetHtml(html),
    [html],
  );

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    return hydrateAuthenticatedAssets(container);
  }, [preparedHtml]);

  return (
    <div
      ref={containerRef}
      className="wiki-rendered"
      data-rendered-document=""
      data-renderer-version={rendererVersion}
      dangerouslySetInnerHTML={{ __html: preparedHtml }}
    />
  );
}
