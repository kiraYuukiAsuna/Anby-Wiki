"use client";

import Link from "next/link";
import { Network } from "lucide-react";
import { useParams } from "next/navigation";
import useSWR from "swr";

import {
  DetailRows,
  DetailSection,
  DetailShell,
} from "@/components/knowledge/detail-shell";
import { EntityFederationPanel } from "@/components/knowledge/entity-federation-panel";
import { EntityMergePanel } from "@/components/knowledge/entity-merge-panel";
import { EntityMetadataManager } from "@/components/knowledge/entity-metadata-manager";
import { ReferenceUsagePanel } from "@/components/knowledge/reference-usage-panel";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { ENTITY_STATUS_LABELS } from "@/lib/display-labels";
import { fetchEntityDetail } from "@/lib/knowledge";

export default function EntityDetailPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["entity-detail", id] : null,
    ([, entityId]) => fetchEntityDetail(entityId),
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
  const title =
    detail.labels.find((label) => label.isPrimary)?.label ?? detail.canonicalKey;

  return (
    <DetailShell
      eyebrow="实体"
      title={title}
      status={ENTITY_STATUS_LABELS[detail.status]}
    >
      <DetailSection title="实体信息">
        <DetailRows
          rows={[
            { label: "实体标识", value: detail.canonicalKey },
            {
              label: "类型",
              value: `${detail.entityType.name} (${detail.entityType.typeKey})`,
            },
            {
              label: "合并目标",
              value: detail.mergedIntoEntityId ? (
                <Link
                  className="text-blue-600 hover:underline"
                  href={`/entities/${detail.mergedIntoEntityId}`}
                >
                  {detail.mergedIntoEntityId}
                </Link>
              ) : (
                "—"
              ),
            },
          ]}
        />
      </DetailSection>

      <DetailSection title="实体管理">
        <EntityMergePanel
          sourceEntityId={detail.id}
          sourceTitle={title}
          sourceCanonicalKey={detail.canonicalKey}
          entityTypeKey={detail.entityType.typeKey}
          entityTypeName={detail.entityType.name}
          status={detail.status}
          mergedIntoEntityId={detail.mergedIntoEntityId ?? undefined}
          sourceLabelCount={detail.labels.length}
          sourceAliasCount={detail.aliases.length}
          sourcePageCount={usages.totalPageCount}
        />
      </DetailSection>

      <DetailSection title="关系探索">
        <Link
          href={`/explore/graph?entity_id=${detail.id}`}
          className="flex items-center justify-between rounded-xl border bg-card px-4 py-3 text-sm font-medium transition-colors hover:border-primary/30 hover:text-primary"
        >
          <span className="flex items-center gap-2">
            <Network className="size-4" aria-hidden />
            查看这个实体的关系图
          </span>
          <span aria-hidden>→</span>
        </Link>
      </DetailSection>

      <DetailSection title="跨 Wiki 关联">
        <EntityFederationPanel
          entityID={detail.id}
          entityTitle={title}
          status={detail.status}
        />
      </DetailSection>

      <DetailSection title="标签与别名">
        <EntityMetadataManager initialDetail={detail} />
      </DetailSection>

      <DetailSection
        title={`页面提及 (${usages.totalPageCount} 个页面 · ${usages.totalUsageCount} 处)`}
      >
        <ReferenceUsagePanel
          kind="entity"
          targetId={detail.id}
          initialPage={usages}
        />
      </DetailSection>
    </DetailShell>
  );
}
