"use client";

import { ArrowLeft, Wrench } from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import useSWR from "swr";

import { BacklinksPanel } from "@/components/page-tools/backlinks-panel";
import { BlockRedirectManager } from "@/components/page-tools/block-redirect-manager";
import { PageEntityBindingManager } from "@/components/page-tools/page-entity-binding-manager";
import { PageRedirectManager } from "@/components/page-tools/page-redirect-manager";
import { PageShareManager } from "@/components/page-tools/page-share-manager";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { Button } from "@/components/ui/button";
import { fetchPageById } from "@/lib/reading";

export default function PageToolsPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: pageResult, error, isLoading, mutate } = useSWR(
    id ? ["page-tools", id] : null,
    ([, pageId]) => fetchPageById(pageId),
  );

  if (!id) {
    return <PageNotFoundState />;
  }
  if (isLoading && !pageResult) {
    return <PageLoadingState />;
  }
  if (error) {
    return <PageErrorState onRetry={() => void mutate()} />;
  }
  if (!pageResult || pageResult.kind !== "ok") {
    return <PageNotFoundState />;
  }

  const { page, redirect } = pageResult.data;
  const managedPage = redirect
    ? { id: redirect.fromPageId, displayTitle: redirect.fromTitle }
    : page;

  return (
    <div className="mx-auto w-full max-w-7xl px-5 py-10 lg:px-8 lg:py-12">
      <header className="mb-8 flex flex-wrap items-center justify-between gap-4 border-b border-border/75 pb-6">
        <div className="flex items-center gap-3">
          <span className="flex size-11 items-center justify-center rounded-2xl bg-cyan-100 text-cyan-800">
            <Wrench className="size-5" aria-hidden />
          </span>
          <h1 className="text-3xl font-semibold">
            页面工具：{managedPage.displayTitle}
          </h1>
        </div>
        <Button asChild variant="outline">
          <Link href={`/pages/${managedPage.id}`}>
            <ArrowLeft aria-hidden />
            返回阅读
          </Link>
        </Button>
      </header>
      <div className="space-y-6">
        <PageShareManager
          pageId={managedPage.id}
          pageTitle={managedPage.displayTitle}
        />
        <BacklinksPanel pageId={managedPage.id} />
        <PageEntityBindingManager
          pageId={managedPage.id}
          pageLanguage={page.language}
        />
        <PageRedirectManager
          pageId={managedPage.id}
          pageTitle={managedPage.displayTitle}
        />
        <BlockRedirectManager
          pageId={managedPage.id}
          pageTitle={managedPage.displayTitle}
        />
      </div>
    </div>
  );
}
