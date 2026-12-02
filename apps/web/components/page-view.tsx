// 阅读页内容视图：/wiki/[...title] 与 /pages/[id] 共用。
// 渲染重定向/别名提示条、正文 AST、目录与 Revision 信息条；
// 标题行右侧的「编辑」入口由当前请求的页面编辑权限控制。
import Link from "next/link";
import { preferredPageVariant } from "@/lib/reading-language";
import { redirect as navigate } from "next/navigation";
import { PageLanguageSwitcher } from "@/components/page-language-switcher";
import {
  ArrowRight,
  ArrowUpRight,
  CircleHelp,
  ExternalLink,
  Hash,
  MoveRight,
  Pencil,
  Wrench,
} from "lucide-react";

import { AstDocument } from "@/components/ast";
import { ArticleEndMatter } from "@/components/article-end-matter";
import { ConceptArticleLinks } from "@/components/concept-article-links";
import { LazySectionDocument } from "@/components/lazy-section-document";
import { PageGraphButton } from "@/components/page-graph-button";
import { PageButtonRuntime } from "@/components/page-button-runtime";
import { PageShareLinkDialog } from "@/components/page-share-link-dialog";
import { RenamePageButton } from "@/components/rename-page-button";
import { RedirectPageButton } from "@/components/redirect-page-button";
import { RedirectSectionFocus } from "@/components/redirect-section-focus";
import { RevisionInfo } from "@/components/revision-info";
import { ServerRenderedDocument } from "@/components/server-rendered-document";
import { StableAnchorResolver } from "@/components/stable-anchor-resolver";
import { TableOfContents, TocSidebar } from "@/components/toc";
import { Button } from "@/components/ui/button";
import { accountApi, readingApi, collectionsApi, projectionApi } from "@/lib/api";
import { parseDocument } from "@/lib/ast/schema";
import { extractToc } from "@/lib/ast/toc";
import { serverApiOptions } from "@/lib/server-api";
import type {
  DocumentOutline,
  PageCollectionList,
  PageReferenceList,
  PageWithContent,
  RelatedPageList,
} from "../../../contracts/generated/typescript";

function fulfilled<T>(result: PromiseSettledResult<T>): T | undefined {
  return result.status === "fulfilled" ? result.value : undefined;
}

function withoutExplicitPageLinks(
  related: RelatedPageList | undefined,
): RelatedPageList | undefined {
  if (!related?.ready) return related;

  return {
    ...related,
    items: related.items.filter(
      (item) => !item.reasons.some((reason) => reason.type === "page_link"),
    ),
  };
}

export async function PageView({ data, language }: { data: PageWithContent; language?: string }) {
  const { page } = data;
  // 生成客户端把 nullable content 标为非空类型，运行时仍可能为 null（未发布）。
  const content = data.content ?? null;
  const sectioned = content?.deliveryMode === "sections";
  let parsedDocument: ReturnType<typeof parseDocument> | null | undefined;
  const getDocument = () => {
    if (parsedDocument !== undefined) return parsedDocument;
    parsedDocument =
      content && !sectioned && content.astJson
        ? parseDocument(content.astJson)
        : null;
    return parsedDocument;
  };
  const redirect = data.redirect ?? null;
  const redirectSourceId = redirect?.fromPageId ?? page.id;
  const redirectSourceTitle = redirect?.fromTitle ?? page.displayTitle;
  const terminalRedirect = redirect?.resolved === false;
  const sectionTarget =
    redirect?.target.kind === "page_section"
      ? redirect.target.anchorBlockId
      : undefined;
  const apiOptions = await serverApiOptions();
  const [translationsResult, profileResult] = await Promise.allSettled([
    readingApi(apiOptions).listPageTranslations({ id: page.id }),
    accountApi(apiOptions).getAccountProfile(),
  ]);
  const translations = translationsResult.status === "fulfilled" ? translationsResult.value : undefined;
  const preferredLanguage = language ?? (profileResult.status === "fulfilled" ? profileResult.value.defaultLanguage : undefined);
  const preferred = preferredPageVariant(translations?.items ?? [], page.id, preferredLanguage, redirect?.fromPageId);
  if (preferred) {
    navigate(`/pages/${preferred.pageId}?language=${encodeURIComponent(preferred.language)}`);
  }
  const projections = projectionApi(apiOptions);
  const collectionsClient = collectionsApi(apiOptions);

  const [outlineResult, referencesResult, relatedResult, collectionsResult] =
    await Promise.allSettled([
      projections.getPageOutline({ id: page.id }),
      projections.getPageReferences({ id: page.id }),
      projections.getRelatedPages({ id: page.id }),
      collectionsClient.listPageCollections({ id: page.id }),
    ]);
  const outline = fulfilled<DocumentOutline>(outlineResult);
  const projectedToc = (outline?.items ?? []).map((item) => ({
    id: item.headingBlockId,
    level: item.level,
    text: item.title,
    positionKey: item.positionKey,
  }));
  const toc = terminalRedirect
    ? []
    : projectedToc.length > 0
      ? projectedToc
      : (() => {
          const doc = getDocument();
          return doc ? extractToc(doc) : [];
        })();
  const contentRevisionId = content?.revision.id;
  const rawReferences = fulfilled<PageReferenceList>(referencesResult);
  const references =
    contentRevisionId &&
    rawReferences &&
    rawReferences.revisionId === contentRevisionId
      ? rawReferences
      : undefined;
  const rawRelated = fulfilled<RelatedPageList>(relatedResult);
  const related = withoutExplicitPageLinks(
    contentRevisionId &&
      rawRelated &&
      rawRelated.revisionId === contentRevisionId
      ? rawRelated
      : undefined,
  );
  const collections =
    fulfilled<PageCollectionList>(collectionsResult)?.items ?? [];
  let nextTopLevelNumber =
    toc.reduce((largest, entry) => {
      const first = Number.parseInt(entry.positionKey?.split(".")[0] ?? "", 10);
      return Number.isFinite(first) ? Math.max(largest, first) : largest;
    }, 0) + 1;
  if (related?.ready && related.items.length > 0) {
    toc.push({
      id: "related-topics",
      level: 2,
      text: "相关主题",
      positionKey: String(nextTopLevelNumber),
    });
    nextTopLevelNumber++;
  }
  if (collections.length > 0) {
    toc.push({
      id: "related-outlines",
      level: 2,
      text: "相关目录",
      positionKey: String(nextTopLevelNumber),
    });
    nextTopLevelNumber++;
  }
  const showReferences = Boolean(
    references && (!references.ready || references.items.length > 0),
  );
  if (showReferences) {
    toc.push({
      id: "references",
      level: 2,
      text: "参考文献",
      positionKey: String(nextTopLevelNumber),
    });
  }

  const renderServerHtml = Boolean(
    !terminalRedirect && !sectioned && content?.astJson && content.html,
  );
  const fallbackDocument =
    !terminalRedirect && !sectioned && !renderServerHtml ? getDocument() : null;

  return (
    <div className="mx-auto flex w-full max-w-5xl gap-8 px-4 py-8">
      <PageButtonRuntime pageId={page.id} />
      <StableAnchorResolver pageId={page.id} />
      <RedirectSectionFocus blockId={sectionTarget} />
      <article className="min-w-0 max-w-3xl flex-1">
        {redirect?.resolved ? (
          <p
            role="status"
            className="mb-4 flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2 text-sm text-muted-foreground"
          >
            {sectionTarget ? (
              <Hash className="size-4 shrink-0" aria-hidden />
            ) : (
              <ArrowRight className="size-4 shrink-0" aria-hidden />
            )}
            重定向自 <span className="font-medium">{redirect.fromTitle}</span>
            {sectionTarget ? "，已跳转到指定章节" : null}
            {redirect.hops > 1 ? `（${redirect.hops} 跳）` : null}
          </p>
        ) : null}
        {data.viaAlias && !redirect ? (
          <p
            role="status"
            className="mb-4 flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2 text-sm text-muted-foreground"
          >
            <MoveRight className="size-4 shrink-0" aria-hidden />
            已移动至 <span className="font-medium">{page.displayTitle}</span>
          </p>
        ) : null}

        {translations ? <PageLanguageSwitcher pageId={page.id} language={page.language} canTranslate={data.canEdit && Boolean(content)} initial={translations} /> : null}
        <div className="mb-6 flex min-w-0 flex-col gap-3">
          <div role="group" aria-label="页面操作" className="-mx-1 flex items-center justify-end-safe gap-2 overflow-x-auto px-1 py-1">
            <PageGraphButton pageId={page.id} pageTitle={page.displayTitle} canEdit={data.canEdit} />
            <Button variant="outline" size="sm" asChild className="gap-1">
              <Link href={`/pages/${redirectSourceId}/tools`}>
                <Wrench aria-hidden className="size-3.5" />
                工具
              </Link>
            </Button>
            <PageShareLinkDialog
              pageId={redirectSourceId}
              pageTitle={redirectSourceTitle}
            />
            <RedirectPageButton
              sourcePageId={redirectSourceId}
              sourceTitle={redirectSourceTitle}
            />
            <RenamePageButton
              pageId={page.id}
              currentTitle={page.displayTitle}
            />
            {data.canEdit ? (
              <Button variant="outline" size="sm" asChild className="gap-1">
                <Link href={`/pages/${page.id}/edit`}>
                  <Pencil aria-hidden className="size-3.5" />
                  编辑
                </Link>
              </Button>
            ) : null}
          </div>
          <h1 className="min-w-0 break-words text-3xl font-bold tracking-tight">
            {page.displayTitle}
          </h1>
        </div>

        {terminalRedirect && redirect ? (
          <div className="mb-6 rounded-2xl border border-violet-200 bg-gradient-to-br from-violet-50 to-background p-5">
            <div className="flex items-start gap-3">
              <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-violet-100 text-violet-700">
                {redirect.target.kind === "interwiki" ? (
                  <ExternalLink className="size-4" aria-hidden />
                ) : (
                  <CircleHelp className="size-4" aria-hidden />
                )}
              </span>
              <div className="min-w-0">
                <p className="text-xs font-semibold tracking-[0.15em] text-violet-700 uppercase">
                  {redirect.target.kind === "interwiki"
                    ? "外部 Wiki 重定向"
                    : "待创建页面重定向"}
                </p>
                <h2 className="mt-1 text-lg font-semibold">
                  {redirect.target.kind === "interwiki"
                    ? redirect.target.targetTitle
                    : `${redirect.target.namespace ?? "?"}:${
                        redirect.target.targetTitle ?? "?"
                      }`}
                </h2>
                <p className="mt-2 text-sm leading-6 text-muted-foreground">
                  {redirect.target.kind === "interwiki"
                    ? "即将离开本站，请确认下方地址后继续。"
                    : "目标页面尚未创建。创建后，这个链接会自动指向该页面。"}
                </p>
                {redirect.target.externalUrl ? (
                  <a
                    href={redirect.target.externalUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="mt-4 inline-flex items-center gap-1.5 text-sm font-semibold text-violet-800 hover:underline"
                  >
                    前往外部 Wiki
                    <ArrowUpRight className="size-4" aria-hidden />
                  </a>
                ) : (
                  <Button asChild variant="outline" size="sm" className="mt-4">
                    <Link
                      href={`/explore?q=${encodeURIComponent(
                        redirect.target.targetTitle ?? "",
                      )}`}
                    >
                      搜索相近页面
                      <ArrowUpRight aria-hidden />
                    </Link>
                  </Button>
                )}
              </div>
            </div>
          </div>
        ) : null}

        {!terminalRedirect ? <TableOfContents entries={toc} /> : null}

        <ConceptArticleLinks key={page.id} wikiId={page.wikiId} language={page.language}>
          {sectioned && content && !terminalRedirect ? (
            <LazySectionDocument
              pageId={page.id}
              revisionId={content.revision.id}
              initialBlockId={sectionTarget}
            />
          ) : renderServerHtml && content?.html ? (
            <ServerRenderedDocument
              html={content.html}
              rendererVersion={content.rendererVersion}
            />
          ) : fallbackDocument ? (
            <AstDocument document={fallbackDocument} />
          ) : !terminalRedirect ? (
            <p className="rounded-lg border border-dashed border-border p-6 text-center text-sm text-muted-foreground">
              本页面已创建，但尚未发布任何内容。
            </p>
          ) : null}
        </ConceptArticleLinks>

        {!terminalRedirect ? (
          <ArticleEndMatter
            references={references}
            related={related}
            collections={collections}
          />
        ) : null}

        {content && !terminalRedirect ? (
          <RevisionInfo revision={content.revision} pageId={page.id} />
        ) : null}
      </article>
      <TocSidebar entries={terminalRedirect ? [] : toc} />
    </div>
  );
}
