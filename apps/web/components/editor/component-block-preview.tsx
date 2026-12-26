"use client";

import { useEffect, useMemo, useRef } from "react";
import useSWR from "swr";
import { Button } from "@/components/ui/button";
import { componentsApi } from "@/lib/api";
import { prepareAuthenticatedAssetHtml } from "@/lib/asset-html";
import { useSession } from "@/lib/auth";
import type { Block } from "@/lib/ast/schema";
import { hydrateAuthenticatedAssets } from "@/lib/hydrate-asset-elements";

export function ComponentBlockPreview({ block }: { block: Extract<Block, { type: "component" }> }) {
  const { session } = useSession();
  const containerRef = useRef<HTMLDivElement>(null);
  const scope = [session?.actorId, session?.wikiId];
  const preview = useSWR(session ? ["editor:component-preview", ...scope, block.component_id, block.component_version, block.entity_id, block.display_config] : null,
    () => componentsApi().previewWikiComponentVersion({ id: block.component_id, version: block.component_version, previewWikiComponentRequest: { entityId: block.entity_id, props: block.display_config } }),
    { revalidateOnFocus: false, shouldRetryOnError: false });
  const preparedHtml = useMemo(
    () => (preview.data ? prepareAuthenticatedAssetHtml(preview.data.html) : ""),
    [preview.data],
  );
  useEffect(() => {
    const el = containerRef.current;
    if (!el || !preparedHtml) return;
    return hydrateAuthenticatedAssets(el);
  }, [preparedHtml]);
  return preview.error ? <div className="text-sm text-muted-foreground">暂时无法预览，原配置已保留。<Button type="button" variant="ghost" size="sm" onClick={() => void preview.mutate()}>重试预览</Button></div>
      : preview.data ? <div ref={containerRef} className="wiki-rendered wiki-component-preview" onClickCapture={event => { if ((event.target as Element).closest("a,button")) { event.preventDefault(); event.stopPropagation(); } }}
          // Fixed server renderers escape user values, as in ComponentConfigure.
          dangerouslySetInnerHTML={{ __html: preparedHtml }} />
      : <p role="status" className="text-sm text-muted-foreground">正在加载组件预览…</p>;
}
