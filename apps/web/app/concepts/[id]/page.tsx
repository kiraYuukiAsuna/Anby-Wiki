"use client";

import { BookOpen } from "lucide-react";
import Link from "next/link";
import { Suspense, useEffect } from "react";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import useSWR from "swr";
import { z } from "zod";

import {
  ResponseError,
  type EntityArticleResolution,
} from "../../../../../contracts/generated/typescript";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { knowledgeApi } from "@/lib/api";

type FetchConceptResult =
  | { kind: "ok"; data: EntityArticleResolution }
  | { kind: "not_found" };

async function fetchConceptArticles(
  id: string,
  language?: string,
): Promise<FetchConceptResult> {
  try {
    const data = await knowledgeApi().resolveEntityArticles({ id, language });
    return { kind: "ok", data };
  } catch (error) {
    if (error instanceof ResponseError && error.response.status === 404) {
      return { kind: "not_found" };
    }
    throw error;
  }
}

function ConceptArticlesContent() {
  const params = useParams<{ id?: string }>();
  const searchParams = useSearchParams();
  const router = useRouter();
  const id = typeof params.id === "string" ? params.id : "";
  const validId = z.uuid().safeParse(id).success;
  const language = searchParams.get("language") ?? undefined;

  const { data: result, error, isLoading, mutate } = useSWR(
    validId ? ["concept-articles", id, language ?? ""] : null,
    ([, entityId, lang]) => fetchConceptArticles(entityId, lang || undefined),
  );

  const singlePageId =
    result?.kind === "ok" && result.data.items.length === 1
      ? result.data.items[0].pageId
      : null;

  useEffect(() => {
    if (singlePageId) {
      router.replace(`/pages/${singlePageId}`);
    }
  }, [router, singlePageId]);

  if (!validId) {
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
  if (singlePageId) {
    return <PageLoadingState label="正在前往条目…" />;
  }

  const resolved = result.data;

  return (
    <main className="mx-auto w-full max-w-2xl px-4 py-10">
      <h1 className="text-2xl font-semibold tracking-tight">
        {resolved.items.length ? "选择要阅读的条目" : "暂无可阅读条目"}
      </h1>
      {resolved.items.length ? (
        <nav aria-label="概念条目" className="mt-6 space-y-2">
          {resolved.items.map((item) => (
            <Link
              key={item.pageId}
              href={`/pages/${item.pageId}`}
              className="flex gap-3 rounded-xl border p-4 transition-colors hover:bg-accent"
            >
              <BookOpen
                aria-hidden
                className="mt-0.5 size-5 shrink-0 text-muted-foreground"
              />
              <span className="min-w-0">
                <span className="block break-words font-medium">
                  {item.displayTitle}
                </span>
                <span className="mt-1 block text-xs text-muted-foreground">
                  {item.namespace} · {item.language}
                </span>
              </span>
            </Link>
          ))}
        </nav>
      ) : (
        <p className="mt-3 text-sm text-muted-foreground">
          这个概念目前没有你可以阅读的已发布条目。
        </p>
      )}
      <Link
        href={`/entities/${resolved.entityId}`}
        className="mt-6 inline-block text-sm text-primary hover:underline"
      >
        查看概念信息
      </Link>
    </main>
  );
}

export default function ConceptArticlesPage() {
  return (
    <Suspense fallback={<PageLoadingState />}>
      <ConceptArticlesContent />
    </Suspense>
  );
}
