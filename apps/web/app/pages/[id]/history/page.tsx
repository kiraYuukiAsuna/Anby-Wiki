"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import useSWR from "swr";

import { RevisionList } from "@/components/history/revision-list";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { Button } from "@/components/ui/button";
import { fetchRevisionList } from "@/lib/history";
import { fetchPageById } from "@/lib/reading";

export default function PageHistoryPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data, error, isLoading, mutate } = useSWR(
    id ? ["page-history", id] : null,
    async ([, pageId]) => {
      const [pageResult, listResult] = await Promise.all([
        fetchPageById(pageId),
        fetchRevisionList(pageId),
      ]);
      return { pageResult, listResult };
    },
  );

  if (!id) {
    return <PageNotFoundState />;
  }
  if (isLoading && !data) {
    return <PageLoadingState />;
  }
  if (error) {
    return <PageErrorState onRetry={() => void mutate()} />;
  }
  if (!data || data.pageResult.kind !== "ok" || data.listResult.kind === "not_found") {
    return <PageNotFoundState />;
  }

  const { page } = data.pageResult.data;

  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-4 py-8">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-bold tracking-tight">
          历史版本：{page.displayTitle}
        </h1>
        <Button variant="outline" size="sm" asChild>
          <Link href={`/pages/${page.id}`}>返回阅读</Link>
        </Button>
      </header>
      <RevisionList
        pageId={page.id}
        currentRevisionId={page.currentRevisionId ?? null}
        initialPage={data.listResult.data}
      />
    </div>
  );
}
