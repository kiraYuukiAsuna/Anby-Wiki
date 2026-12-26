"use client";

import Link from "next/link";
import { Suspense, useMemo } from "react";
import { useParams, useSearchParams } from "next/navigation";
import useSWR from "swr";

import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { PageView } from "@/components/page-view";
import { Button } from "@/components/ui/button";
import { useSession } from "@/lib/auth";
import { fetchPageByTitle } from "@/lib/reading";

function WikiTitleContent() {
  const params = useParams<{ title?: string[] | string }>();
  const searchParams = useSearchParams();
  const { session } = useSession();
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
    decoded.ok ? ["reading-title", session?.wikiId ?? null, decoded.title] : null,
    ([, , title]) => fetchPageByTitle(title),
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
    return (
      <div className="mx-auto w-full max-w-3xl px-4 py-16 text-center">
        <h1 className="text-2xl font-semibold">页面尚未创建</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          当前 Wiki 中还没有名为「{decoded.title}」的页面。
        </p>
        <div className="mt-5 flex justify-center gap-3">
          {session ? (
            <Button asChild>
              <Link href={`/new?title=${encodeURIComponent(decoded.title)}`}>
                创建此页面
              </Link>
            </Button>
          ) : null}
          <Button asChild variant="outline">
            <Link href="/">返回首页</Link>
          </Button>
        </div>
      </div>
    );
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
