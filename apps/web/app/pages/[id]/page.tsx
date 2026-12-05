"use client";

import { Suspense } from "react";
import { useParams, useSearchParams } from "next/navigation";
import useSWR from "swr";

import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { PageView } from "@/components/page-view";
import { fetchPageById } from "@/lib/reading";

function PageByIdContent() {
  const params = useParams<{ id?: string }>();
  const searchParams = useSearchParams();
  const id = typeof params.id === "string" ? params.id : "";
  const language = searchParams.get("language") ?? undefined;

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["reading-id", id] : null,
    ([, pageId]) => fetchPageById(pageId),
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
  if (result.kind === "gone") {
    return (
      <div className="mx-auto w-full max-w-3xl px-4 py-16 text-center">
        <h1 className="text-2xl font-semibold">页面已删除</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          该页面已被删除。
        </p>
      </div>
    );
  }

  return <PageView data={result.data} language={language} />;
}

export default function PageByIdPage() {
  return (
    <Suspense fallback={<PageLoadingState />}>
      <PageByIdContent />
    </Suspense>
  );
}
