"use client";

import Link from "next/link";
import { Suspense } from "react";
import { useParams, useSearchParams } from "next/navigation";
import useSWR from "swr";

import { RevisionComparison } from "@/components/history/revision-comparison";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { Button } from "@/components/ui/button";
import { fetchRevisionDetail, fetchRevisionDiff } from "@/lib/history";
import { fetchPageById } from "@/lib/reading";

function PageDiffContent() {
  const params = useParams<{ id?: string }>();
  const searchParams = useSearchParams();
  const id = typeof params.id === "string" ? params.id : "";
  const from = searchParams.get("from") ?? "";
  const to = searchParams.get("to") ?? "";

  const {
    data: pageResult,
    error: pageError,
    isLoading: pageLoading,
    mutate: mutatePage,
  } = useSWR(id ? ["diff-page", id] : null, ([, pageId]) => fetchPageById(pageId));

  const {
    data: diffBundle,
    error: diffError,
    isLoading: diffLoading,
    mutate: mutateDiff,
  } = useSWR(
    id && from && to && pageResult?.kind === "ok"
      ? ["page-diff", id, from, to]
      : null,
    async ([, pageId, fromId, toId]) => {
      const [diffResult, beforeResult, afterResult] = await Promise.all([
        fetchRevisionDiff(pageId, fromId, toId),
        fetchRevisionDetail(pageId, fromId, {}, true),
        fetchRevisionDetail(pageId, toId, {}, true),
      ]);
      return { diffResult, beforeResult, afterResult };
    },
  );

  if (!id) {
    return <PageNotFoundState />;
  }
  if (pageLoading && !pageResult) {
    return <PageLoadingState />;
  }
  if (pageError) {
    return <PageErrorState onRetry={() => void mutatePage()} />;
  }
  if (!pageResult || pageResult.kind !== "ok") {
    return <PageNotFoundState />;
  }

  const { page } = pageResult.data;

  if (!from || !to) {
    return (
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-4 px-4 py-8">
        <h1 className="text-2xl font-bold tracking-tight">
          版本对比：{page.displayTitle}
        </h1>
        <p className="rounded-lg border border-dashed border-border p-6 text-center text-sm text-muted-foreground">
          未指定对比版本。请前往
          <Link
            href={`/pages/${page.id}/history`}
            className="mx-1 text-blue-600 hover:underline"
          >
            历史版本
          </Link>
          选择两个版本进行对比。
        </p>
      </div>
    );
  }

  if (diffLoading && !diffBundle) {
    return <PageLoadingState label="正在对比版本差异…" />;
  }
  if (diffError) {
    return <PageErrorState onRetry={() => void mutateDiff()} />;
  }
  if (
    !diffBundle ||
    diffBundle.diffResult.kind === "not_found" ||
    diffBundle.beforeResult.kind === "not_found" ||
    diffBundle.afterResult.kind === "not_found"
  ) {
    return <PageNotFoundState />;
  }

  return (
    <div className="mx-auto flex w-full max-w-[1600px] flex-col gap-6 px-4 py-8">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">
            版本对比：{page.displayTitle}
          </h1>
        </div>
        <Button variant="outline" size="sm" asChild>
          <Link href={`/pages/${page.id}/history`}>返回历史</Link>
        </Button>
      </header>
      <RevisionComparison
        key={`${from}:${to}`}
        pageId={id}
        diff={diffBundle.diffResult.data}
        before={diffBundle.beforeResult.data}
        after={diffBundle.afterResult.data}
      />
    </div>
  );
}

export default function PageDiffPage() {
  return (
    <Suspense fallback={<PageLoadingState />}>
      <PageDiffContent />
    </Suspense>
  );
}
