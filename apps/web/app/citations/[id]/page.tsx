"use client";

import { useParams } from "next/navigation";
import useSWR from "swr";

import {
  DetailRows,
  DetailSection,
  DetailShell,
} from "@/components/knowledge/detail-shell";
import { ReferenceUsagePanel } from "@/components/knowledge/reference-usage-panel";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { SOURCE_TYPE_LABELS } from "@/lib/display-labels";
import { safeHttpUrl } from "@/lib/http-url";
import { fetchCitationDetail } from "@/lib/knowledge";
import type {
  ExternalResourceSummary,
  SourceChunk,
} from "../../../../../contracts/generated/typescript";

export default function CitationDetailPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["citation-detail", id] : null,
    ([, citationId]) => fetchCitationDetail(citationId),
  );

  if (!id) {
    return <PageNotFoundState />;
  }
  if (isLoading && !result) {
    return <PageLoadingState />;
  }
  if (error) {
    return <PageErrorState onRetry={() => void mutate()} />;
  }
  if (!result || result.kind === "not_found") {
    return <PageNotFoundState />;
  }

  const { detail, usages } = result;
  const chunk = detail.sourceChunk as SourceChunk | null;
  const resource = detail.externalResource as ExternalResourceSummary | null;
  const resourceUrl = resource?.canonicalUrl ?? resource?.normalizedUrl;
  const safeResourceUrl = safeHttpUrl(resourceUrl);

  return (
    <DetailShell eyebrow="引文" title={detail.source.title} status="引用证据">
      <DetailSection title="引用定位">
        <DetailRows
          rows={[
            { label: "引文", value: detail.quotation ?? "—" },
            {
              label: "原文位置",
              value: detail.locator ? JSON.stringify(detail.locator) : "—",
            },
          ]}
        />
      </DetailSection>

      <DetailSection title="来源">
        <DetailRows
          rows={[
            { label: "标题", value: detail.source.title },
            {
              label: "类型",
              value: SOURCE_TYPE_LABELS[detail.source.sourceType] ?? "其他",
            },
            { label: "作者", value: detail.source.author ?? "—" },
            { label: "发布者", value: detail.source.publisher ?? "—" },
            {
              label: "外部资源",
              value: safeResourceUrl ? (
                <a
                  href={safeResourceUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-blue-600 hover:underline"
                >
                  {safeResourceUrl}
                </a>
              ) : resourceUrl ? (
                <span data-unsafe-external-link="">{resourceUrl}</span>
              ) : (
                "—"
              ),
            },
          ]}
        />
      </DetailSection>

      {chunk ? (
        <DetailSection title={`来源片段 #${chunk.ordinal}`}>
          <p className="mb-3 text-xs text-muted-foreground">
            定位：{JSON.stringify(chunk.locator)}
          </p>
          <blockquote className="border-l-4 border-border pl-4 text-sm leading-7">
            {chunk.textContent}
          </blockquote>
        </DetailSection>
      ) : null}

      <DetailSection
        title={`页面引用 (${usages.totalPageCount} 个页面 · ${usages.totalUsageCount} 处)`}
      >
        <ReferenceUsagePanel
          kind="citation"
          targetId={detail.id}
          initialPage={usages}
        />
      </DetailSection>
    </DetailShell>
  );
}
