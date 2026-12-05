"use client";

import { Suspense, useMemo } from "react";
import { useParams, useSearchParams } from "next/navigation";
import useSWR from "swr";

import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { PageView } from "@/components/page-view";
import { fetchPageByTitle } from "@/lib/reading";

function WikiTitleContent() {
  const params = useParams<{ title?: string[] | string }>();
  const searchParams = useSearchParams();
  const language = searchParams.get("language") ?? undefined;

  const decoded = useMemo(() => {
    const raw = params.title;
    const segments = Array.isArray(raw) ? raw : raw ? [raw] : [];
    if (segments.length === 0) return { ok: false as const, title: "" };
    try {
      const title = segments.map((segment) => decodeURIComponent(segment)).join("/");
      return title ? { ok: true as const, title } : { ok: false as const, title: "" };
    } catch {
      return { ok: false as const, title: "" };
    }
  }, [params.title]);

  const { data: result, error, isLoading, mutate } = useSWR(
    decoded.ok ? ["reading-title", decoded.title] : null,
    ([, title]) => fetchPageByTitle(title),
  );

  if (!decoded.ok) {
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
          「{decoded.title}」已被删除。
        </p>
      </div>
    );
  }

  return <PageView data={result.data} language={language} />;
}

export default function WikiTitlePage() {
  return (
    <Suspense fallback={<PageLoadingState />}>
      <WikiTitleContent />
    </Suspense>
  );
}
