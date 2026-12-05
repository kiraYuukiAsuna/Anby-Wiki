"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import useSWR from "swr";

import { RevisionDetailView } from "@/components/history/revision-detail-view";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { Button } from "@/components/ui/button";
import { fetchRevisionDetail } from "@/lib/history";
import { fetchPageById } from "@/lib/reading";

export default function RevisionDetailPage() {
  const params = useParams<{ id?: string; rid?: string }>();
  const id = typeof params.id === "string" ? params.id : "";
  const rid = typeof params.rid === "string" ? params.rid : "";

  const { data, error, isLoading, mutate } = useSWR(
    id && rid ? ["revision-detail", id, rid] : null,
    async ([, pageId, revisionId]) => {
      const [pageResult, detailResult] = await Promise.all([
        fetchPageById(pageId),
        fetchRevisionDetail(pageId, revisionId, {}, true),
      ]);
      return { pageResult, detailResult };
    },
  );

  if (!id || !rid) {
    return <PageNotFoundState />;
  }
  if (isLoading && !data) {
    return <PageLoadingState />;
  }
  if (error) {
    return <PageErrorState onRetry={() => void mutate()} />;
  }
  if (!data || data.pageResult.kind !== "ok" || data.detailResult.kind === "not_found") {
    return <PageNotFoundState />;
  }

  const { page } = data.pageResult.data;

  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-4 py-8">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-bold tracking-tight">
          历史版本：{page.displayTitle}
        </h1>
        <div className="flex gap-2">
          <Button variant="outline" size="sm" asChild>
            <Link href={`/pages/${page.id}/history`}>返回历史</Link>
          </Button>
          <Button variant="outline" size="sm" asChild>
            <Link href={`/pages/${page.id}`}>返回阅读</Link>
          </Button>
        </div>
      </header>
      <RevisionDetailView
        pageId={page.id}
        detail={data.detailResult.data}
        currentRevisionId={page.currentRevisionId ?? null}
      />
    </div>
  );
}
