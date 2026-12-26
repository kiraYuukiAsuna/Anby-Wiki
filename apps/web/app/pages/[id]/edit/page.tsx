"use client";

import { useEffect, useMemo } from "react";
import { useParams, useRouter } from "next/navigation";
import useSWR from "swr";

import { EditorSessionView } from "@/components/editor/editor-session-view";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { parseDocument, type Document } from "@/lib/ast/schema";
import { fetchPageById } from "@/lib/reading";

const EMPTY_DOCUMENT: Document = {
  type: "document",
  schema_version: 1,
  children: [],
};

export default function PageEditPage() {
  const params = useParams<{ id?: string }>();
  const router = useRouter();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["edit-page", id] : null,
    ([, pageId]) => fetchPageById(pageId, "full"),
    {
      revalidateOnFocus: false,
      revalidateOnReconnect: false,
    },
  );

  const page = result?.kind === "ok" ? result.data.page : null;
  const content = result?.kind === "ok" ? result.data.content : null;
  const canEdit = result?.kind === "ok" ? result.data.canEdit : true;

  useEffect(() => {
    if (page && !canEdit) {
      router.replace(`/pages/${page.id}`);
    }
  }, [canEdit, page, router]);

  const ast = useMemo(
    () => (content ? parseDocument(content.astJson) : EMPTY_DOCUMENT),
    [content],
  );

  if (!id) {
    return <PageNotFoundState />;
  }
  if (isLoading && !result) {
    return <PageLoadingState label="正在加载编辑器…" />;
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
          该页面已被删除，无法编辑。
        </p>
      </div>
    );
  }
  if (!canEdit || !page) {
    return <PageLoadingState label="正在返回阅读页…" />;
  }

  return (
    <EditorSessionView
      pageId={page.id}
      displayTitle={page.displayTitle}
      baseRevisionId={page.currentRevisionId ?? null}
      initialAst={ast}
    />
  );
}
