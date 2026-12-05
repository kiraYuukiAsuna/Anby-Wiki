"use client";

import { ShieldCheck } from "lucide-react";
import { useParams } from "next/navigation";
import useSWR from "swr";

import { KnowledgeProposalDetail } from "@/components/governance/knowledge-proposal-detail";
import { ProposalActions } from "@/components/governance/proposal-actions";
import { ProposalPreview } from "@/components/governance/proposal-preview";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { Button } from "@/components/ui/button";
import { WorkspaceLink } from "@/components/workspace-link";
import { fetchProposalWorkspace } from "@/lib/governance";

export default function ProposalPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["proposal-workspace", id] : null,
    ([, proposalId]) => fetchProposalWorkspace(proposalId),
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
  if (result.kind === "forbidden") {
    return (
      <div className="mx-auto w-full max-w-6xl px-5 py-10 lg:px-8 lg:py-12">
        <header className="mb-8 border-b pb-6">
          <h1 className="text-3xl font-semibold">修改建议详情</h1>
        </header>
        <div className="rounded-3xl border border-amber-200 bg-amber-50/65 p-8">
          <ShieldCheck className="size-7 text-amber-700" aria-hidden />
          <h2 className="mt-4 text-lg font-semibold text-amber-950">
            没有查看此修改建议的权限
          </h2>
          <p className="mt-2 text-sm leading-6 text-amber-900/70">
            请切换到有权限的账号，或联系 Wiki 管理员。
          </p>
        </div>
      </div>
    );
  }

  return (
    <div className="mx-auto w-full max-w-6xl px-4 py-8">
      <div className="mb-4 flex justify-end">
        <Button variant="outline" size="sm" asChild>
          <WorkspaceLink href="/governance/review">返回待审核列表</WorkspaceLink>
        </Button>
      </div>
      <ProposalActions proposal={result.proposal} />
      {result.preview ? (
        <ProposalPreview proposal={result.proposal} preview={result.preview} />
      ) : (
        <KnowledgeProposalDetail proposal={result.proposal} />
      )}
    </div>
  );
}
