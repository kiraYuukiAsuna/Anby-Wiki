import Link from "next/link";
import type { Proposal } from "../../../../contracts/generated/typescript";

import { compactId } from "@/lib/display-id";
import { PROPOSAL_STATUS_LABELS, PROPOSAL_TARGET_LABELS, RISK_LABELS } from "@/lib/display-labels";

const OPERATION_LABEL: Record<string, string> = {
  create_page: "创建页面", insert_block: "追加内容块", replace_block: "更新内容块",
  create_entity: "创建实体", merge_entity: "合并实体", create_claim: "创建事实",
  supersede_claim: "更新事实", add_claim_source: "补充事实来源",
  link_page_translation: "关联双语译文",
  add_collection_membership: "加入专题", remove_collection_membership: "移出专题",
};

function pageTarget(operation: Proposal["operations"][number]["operation"]) {
  return operation.target.pageId;
}

function operationTitle(operation: Proposal["operations"][number]["operation"]) {
  if (operation.operationType === "create_page") return operation.payload.title;
  return OPERATION_LABEL[operation.operationType] ?? operation.operationType;
}

function operationSummary(operation: Proposal["operations"][number]["operation"]) {
  if (operation.operationType === "create_page") return `生成初始页面内容 · ${operation.payload.summary ?? "无编辑摘要"}`;
  if (operation.operationType === "insert_block") return "在现有页面末尾追加有来源依据的内容块";
  if (operation.operationType === "replace_block") return `替换已有内容块 ${operation.target.blockId ?? ""}`;
  if (operation.operationType === "create_entity") return `创建 ${operation.payload.typeKey} 实体`;
  if (operation.operationType === "create_claim" || operation.operationType === "supersede_claim") return `属性 ${operation.payload.propertyKey}`;
  if (operation.operationType === "link_page_translation") return `关联目标译文页面 ${operation.payload.targetPageId}`;
  if (operation.operationType === "add_collection_membership" || operation.operationType === "remove_collection_membership") return Array.from(operation.risk.reasons).join("；");
  return null;
}

const RISK_STYLES: Record<string, string> = {
  low: "bg-green-500/10 text-green-700", medium: "bg-amber-500/10 text-amber-700",
  high: "bg-orange-500/10 text-orange-700", critical: "bg-red-500/10 text-red-700",
};

export function KnowledgeProposalDetail({ proposal }: { proposal: Proposal }) {
  const isWikiImport = proposal.targetType === "wiki" && proposal.importJobId;
  const collectionOperations = proposal.operations.filter((record) => record.operation.target.collectionId);
  const pageOperations = proposal.operations.filter((record) => pageTarget(record.operation) && !record.operation.target.collectionId);
  const knowledgeOperations = proposal.operations.length - pageOperations.length - collectionOperations.length;
  const plannedPages = new Set(proposal.operations.filter((record) => record.operation.operationType === "create_page").map((record) => pageTarget(record.operation)));
  const affectedPages = new Set(proposal.operations.map((record) => pageTarget(record.operation)).filter(Boolean)).size;
  return (
    <div className="flex flex-col gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="text-xs font-medium tracking-widest text-muted-foreground uppercase">{isWikiImport ? "资料导入" : "知识修改建议"}</p>
          <h1 className="mt-1 text-2xl font-bold tracking-tight">{isWikiImport ? "导入修改" : "修改建议"} {compactId(proposal.id)}</h1>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{proposal.id}</p>
        </div>
        <div className="flex gap-2 text-xs">
          <span className="rounded-full bg-muted px-2.5 py-1">{PROPOSAL_STATUS_LABELS[proposal.status]}</span>
          <span className={`rounded-full px-2.5 py-1 ${RISK_STYLES[proposal.riskLevel] ?? "bg-muted"}`}>{RISK_LABELS[proposal.riskLevel]}</span>
        </div>
      </header>
      <dl className="grid min-w-0 gap-3 rounded-lg border border-border p-4 text-sm sm:grid-cols-3 [&_dd]:break-all">
        <div><dt className="text-xs text-muted-foreground">来源导入任务</dt><dd className="mt-1 font-mono text-xs">{proposal.importJobId ?? "—"}</dd></div>
        <div><dt className="text-xs text-muted-foreground">目标</dt><dd className="mt-1">{PROPOSAL_TARGET_LABELS[proposal.targetType]} · {proposal.targetId ?? "新对象"}</dd></div>
        <div><dt className="text-xs text-muted-foreground">风险依据</dt><dd className="mt-1">{proposal.riskReasons.join("；") || "—"}</dd></div>
        <div><dt className="text-xs text-muted-foreground">提交身份</dt><dd className="mt-1 font-mono text-xs">{proposal.createdBy}</dd></div>
        {proposal.importInitiatedBy ? <div><dt className="text-xs text-muted-foreground">导入发起人</dt><dd className="mt-1 font-mono text-xs">{proposal.importInitiatedBy}</dd></div> : null}
      </dl>
      {isWikiImport ? (
        <section className="grid gap-3 sm:grid-cols-4">
          <div className="rounded-lg border border-border p-4"><p className="text-2xl font-semibold">{affectedPages}</p><p className="mt-1 text-xs text-muted-foreground">涉及页面</p></div>
          <div className="rounded-lg border border-border p-4"><p className="text-2xl font-semibold">{pageOperations.length}</p><p className="mt-1 text-xs text-muted-foreground">页面操作</p></div>
          <div className="rounded-lg border border-border p-4"><p className="text-2xl font-semibold">{knowledgeOperations}</p><p className="mt-1 text-xs text-muted-foreground">实体与事实操作</p></div>
          <div className="rounded-lg border border-border p-4"><p className="text-2xl font-semibold">{collectionOperations.length}</p><p className="mt-1 text-xs text-muted-foreground">专题归属操作</p></div>
          <p className="sm:col-span-4 rounded-lg bg-muted/60 p-3 text-sm text-muted-foreground">审核通过后，可将本批修改一并生效。任一项冲突或失败，整批修改都不会生效。</p>
        </section>
      ) : null}
      <section>
        <h2 className="mb-3 text-lg font-semibold">
          修改内容与依据 · {proposal.operations.length} 项
        </h2>
        <ol className="space-y-3">
          {proposal.operations.map((record) => (
            <li key={record.id} className="rounded-lg border border-border p-4">
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium">#{record.sequence} {operationTitle(record.operation)}</span>
                <span className="rounded-full bg-muted px-2 py-0.5 text-xs">{RISK_LABELS[record.operation.risk.level]}</span>
              </div>
              {pageTarget(record.operation) ? (
                <p className="mt-2 text-xs text-muted-foreground">
                  {plannedPages.has(pageTarget(record.operation)) ? "计划新页面：" : "目标页面："}
                  {plannedPages.has(pageTarget(record.operation)) ? (
                    <span className="font-mono">{pageTarget(record.operation)}</span>
                  ) : (
                    <Link className="font-mono underline" href={`/pages/${pageTarget(record.operation)}`}>{pageTarget(record.operation)}</Link>
                  )}
                </p>
              ) : null}
              {record.operation.target.collectionId ? (
                <p className="mt-2 text-xs text-muted-foreground">
                  目标专题：<Link className="font-mono underline" href={`/collections/${record.operation.target.collectionId}`}>{record.operation.target.collectionId}</Link>
                </p>
              ) : null}
              {operationSummary(record.operation) ? <p className="mt-2 text-sm text-muted-foreground">{operationSummary(record.operation)}</p> : null}
              <details className="mt-3">
                <summary className="cursor-pointer text-xs text-muted-foreground">查看修改操作 JSON</summary>
                <pre className="mt-2 overflow-auto rounded-lg bg-muted p-3 text-xs">{JSON.stringify(record.operation.payload, null, 2)}</pre>
              </details>
              <ul className="mt-3 space-y-1 text-xs text-muted-foreground">
                {record.operation.evidence.map((item, index) => (
                  <li key={`${item.citationId ?? item.sourceChunkId ?? index}`}>
                    {item.citationId ? <Link className="underline" href={`/citations/${item.citationId}`}>引文 {item.citationId}</Link> : null}
                    {item.sourceChunkId ? <span> · 来源片段 {item.sourceChunkId}</span> : null}
                    {item.note ? <span> · {item.note}</span> : null}
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ol>
      </section>
    </div>
  );
}
