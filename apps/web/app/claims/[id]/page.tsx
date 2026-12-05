"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import useSWR from "swr";

import { ClaimVerificationControl } from "@/components/knowledge/claim-verification-control";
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
import {
  CLAIM_ORIGIN_LABELS,
  CLAIM_RANK_LABELS,
  CLAIM_STATUS_LABELS,
  CLAIM_SUPPORT_LABELS,
  CLAIM_VERIFICATION_LABELS,
} from "@/lib/display-labels";
import { fetchClaimDetail } from "@/lib/knowledge";

function displayValue(value: unknown): string {
  if (typeof value === "string" || typeof value === "number") return String(value);
  return JSON.stringify(value, null, 2);
}

export default function ClaimDetailPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["claim-detail", id] : null,
    ([, claimId]) => fetchClaimDetail(claimId),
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

  return (
    <DetailShell
      eyebrow="事实"
      title={detail.property.name}
      status={`${CLAIM_STATUS_LABELS[detail.status]} · ${CLAIM_VERIFICATION_LABELS[detail.verificationStatus]}`}
    >
      <DetailSection title="事实">
        <DetailRows
          rows={[
            {
              label: "所属实体",
              value: (
                <Link
                  href={`/entities/${detail.subjectEntityId}`}
                  className="text-blue-600 hover:underline"
                >
                  查看实体
                </Link>
              ),
            },
            {
              label: "属性",
              value: detail.property.name,
            },
            {
              label: "值",
              value: (
                <span className="whitespace-pre-wrap">
                  {displayValue(detail.value)}
                </span>
              ),
            },
            { label: "优先级", value: CLAIM_RANK_LABELS[detail.rank] },
            { label: "来源类型", value: CLAIM_ORIGIN_LABELS[detail.originType] },
            {
              label: "后续事实",
              value: detail.supersededBy ? (
                <Link
                  href={`/claims/${detail.supersededBy}`}
                  className="text-blue-600 hover:underline"
                >
                  查看后续事实
                </Link>
              ) : (
                "—"
              ),
            },
          ]}
        />
      </DetailSection>

      <DetailSection title="核验状态">
        <ClaimVerificationControl initialDetail={detail} />
      </DetailSection>

      <DetailSection title={`证据 (${detail.sources.length})`}>
        {detail.sources.length ? (
          <ul className="divide-y divide-border">
            {detail.sources.map((source, index) => (
              <li key={source.citationId} className="py-3 first:pt-0 last:pb-0">
                <Link
                  href={`/citations/${source.citationId}`}
                  className="font-medium text-blue-600 hover:underline"
                >
                  引文 {index + 1}
                </Link>
                <p className="mt-1 text-xs text-muted-foreground">
                  {CLAIM_SUPPORT_LABELS[source.supportType]}
                </p>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted-foreground">
            这条事实还没有引用证据。
          </p>
        )}
      </DetailSection>

      <DetailSection
        title={`页面引用 (${usages.totalPageCount} 个页面 · ${usages.totalUsageCount} 处)`}
      >
        <ReferenceUsagePanel
          kind="claim"
          targetId={detail.id}
          initialPage={usages}
        />
      </DetailSection>
    </DetailShell>
  );
}
