"use client";

import {
  AlertTriangle,
  Ban,
  CheckCircle2,
  CircleDashed,
  CircleX,
  FilePlus2,
  FilePenLine,
  Gauge,
  Link2,
  LoaderCircle,
  MinusCircle,
  RotateCcw,
  ShieldCheck,
  SkipForward,
} from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import useSWR from "swr";
import useSWRMutation from "swr/mutation";
import { z } from "zod";

import {
  ResponseError,
  type ImportAICallDiagnostic,
  type ImportPlannedBlock,
  type ImportPlanningInput,
} from "../../../../contracts/generated/typescript";

import {
  ImportPageTargetPicker,
  type ImportPageTarget,
} from "@/components/imports/import-job-form";
import { ImportFailureNotice } from "@/components/imports/import-failure-notice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { importsApi } from "@/lib/api";
import { isUnauthorized, LOGIN_PATH, useSession } from "@/lib/auth";
import { clientUUID } from "@/lib/client-uuid";
import { importRequestError } from "@/lib/import-error";
import { cn } from "@/lib/utils";

const STAGES = ["fetch", "parse", "extract", "plan", "match", "compose", "review"] as const;
const AI_CALL_PAGE_SIZE = 10;
const RUN_PAGE_SIZE = 5;
const PLAN_ROUTE_PAGE_SIZE = 6;
const PLAN_VERSION_PAGE_SIZE = 10;
const LABELS: Record<string, string> = {
  fetch: "获取与安全扫描", parse: "解析资料", extract: "提取事实",
  plan: "规划页面", match: "实体与事实匹配", compose: "生成修改建议", review: "进入审核",
};

const ROUTE_META = {
  create: { label: "创建页面", icon: FilePlus2, className: "text-emerald-700 bg-emerald-50 dark:bg-emerald-950/40 dark:text-emerald-300" },
  update: { label: "更新页面", icon: FilePenLine, className: "text-sky-700 bg-sky-50 dark:bg-sky-950/40 dark:text-sky-300" },
  link: { label: "建立页面关联", icon: Link2, className: "text-violet-700 bg-violet-50 dark:bg-violet-950/40 dark:text-violet-300" },
  ignore: { label: "忽略", icon: MinusCircle, className: "text-muted-foreground bg-muted" },
} as const;

const STAGE_STATUS_META = {
  pending: {
    label: "等待处理",
    icon: CircleDashed,
    className: "bg-muted text-muted-foreground ring-border",
  },
  running: {
    label: "处理中",
    icon: LoaderCircle,
    className: "bg-sky-50 text-sky-700 ring-sky-200 dark:bg-sky-950/50 dark:text-sky-300 dark:ring-sky-800",
  },
  succeeded: {
    label: "已完成",
    icon: CheckCircle2,
    className: "bg-emerald-50 text-emerald-700 ring-emerald-200 dark:bg-emerald-950/50 dark:text-emerald-300 dark:ring-emerald-800",
  },
  failed: {
    label: "失败",
    icon: CircleX,
    className: "bg-rose-50 text-rose-700 ring-rose-200 dark:bg-rose-950/50 dark:text-rose-300 dark:ring-rose-800",
  },
  skipped: {
    label: "已跳过",
    icon: SkipForward,
    className: "bg-slate-100 text-slate-600 ring-slate-200 dark:bg-slate-800 dark:text-slate-300 dark:ring-slate-700",
  },
  cancelled: {
    label: "已取消",
    icon: Ban,
    className: "bg-amber-50 text-amber-700 ring-amber-200 dark:bg-amber-950/50 dark:text-amber-300 dark:ring-amber-800",
  },
} as const;

function plannedBlockPreview(block: ImportPlannedBlock): string {
  if (block.text) return block.text;
  if (block.expression) return block.expression;
  if (block.items?.length) return block.items.join("；");
  if (block.rows?.length) {
    return block.rows.map((row) => row.join(" | ")).join("\n");
  }
  if (block.caption) return block.caption;
  return block.type;
}

function StageStatusIcon({ status }: { status: keyof typeof STAGE_STATUS_META }) {
  const meta = STAGE_STATUS_META[status];
  const Icon = meta.icon;

  return (
    <span
      className={cn(
        "inline-flex size-7 shrink-0 items-center justify-center rounded-full ring-1 ring-inset",
        meta.className,
      )}
      title={meta.label}
    >
      <Icon
        className={cn(
          "size-3.5",
          status === "running" && "motion-safe:animate-spin",
        )}
        aria-hidden
      />
      <span className="sr-only">{meta.label}</span>
    </span>
  );
}
const JOB_STATUS_LABEL = {
  queued: "排队中",
  running: "处理中",
  action_required: "等待你的确认",
  succeeded: "已完成",
  failed: "失败",
  cancelled: "已取消",
} as const;

const QUALITY_DIMENSIONS = [
  ["fidelity", "原文保真"],
  ["grounding", "证据支撑"],
  ["structure", "文章结构"],
  ["concision", "去重精炼"],
  ["routing", "页面匹配"],
] as const;

const AI_STATUS_META = {
  succeeded: { label: "成功", className: "bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300" },
  failed: { label: "失败", className: "bg-rose-50 text-rose-700 dark:bg-rose-950/50 dark:text-rose-300" },
  timeout: { label: "超时", className: "bg-amber-50 text-amber-700 dark:bg-amber-950/50 dark:text-amber-300" },
  invalid_output: { label: "结构非法", className: "bg-violet-50 text-violet-700 dark:bg-violet-950/50 dark:text-violet-300" },
} as const;

const NUMBER_FORMATTER = new Intl.NumberFormat("zh-CN");

function formatLatency(ms: number): string {
  if (ms >= 1000) {
    return `${NUMBER_FORMATTER.format(Number((ms / 1000).toFixed(ms >= 10000 ? 0 : 1)))} 秒`;
  }
  return `${NUMBER_FORMATTER.format(ms)} ms`;
}

function summarizeAICalls(calls: ImportAICallDiagnostic[]) {
  let totalLatencyMS = 0;
  let inputTokens = 0;
  let outputTokens = 0;
  let problemCalls = 0;
  let slowest: ImportAICallDiagnostic | undefined;
  for (const call of calls) {
    totalLatencyMS += call.latencyMs;
    inputTokens += call.inputTokens;
    outputTokens += call.outputTokens;
    if (call.status !== "succeeded") problemCalls += 1;
    if (!slowest || call.latencyMs > slowest.latencyMs) slowest = call;
  }
  return { totalLatencyMS, inputTokens, outputTokens, problemCalls, slowest };
}

function localPageCount(total: number, pageSize: number) {
  return Math.max(1, Math.ceil(total / pageSize));
}

function LocalPagination({
  label,
  page,
  pageCount,
  pageSize,
  total,
  unit,
  onChange,
}: {
  label: string;
  page: number;
  pageCount: number;
  pageSize: number;
  total: number;
  unit: string;
  onChange: (page: number) => void;
}) {
  return <div className="mt-3 flex flex-wrap items-center justify-between gap-3 border-t border-border pt-3">
    <p role="status" className="text-xs text-muted-foreground">
      共 {total} {unit} · 第 {page} / {pageCount} 页 · 每页 {pageSize} {unit}
    </p>
    <nav aria-label={`${label}分页`} className="flex gap-2">
      <Button
        type="button"
        size="sm"
        variant="outline"
        disabled={page <= 1}
        onClick={() => onChange(Math.max(1, page - 1))}
      >
        上一页
      </Button>
      <Button
        type="button"
        size="sm"
        variant="outline"
        disabled={page >= pageCount}
        onClick={() => onChange(Math.min(pageCount, page + 1))}
      >
        下一页
      </Button>
    </nav>
  </div>;
}

type RouteMode = "auto" | "force_create" | "force_update";

function ReplanPanel({
  id,
  planningInput,
  onReplanned,
}: {
  id: string;
  planningInput: ImportPlanningInput;
  onReplanned: () => Promise<void>;
}) {
  const router = useRouter();
  const initialRouteMode = planningInput.routeMode;
  const [title, setTitle] = useState(planningInput.title ?? "");
  const [instructions, setInstructions] = useState(planningInput.instructions ?? "");
  const [routeMode, setRouteMode] = useState<RouteMode>(
    initialRouteMode === "force_create" || initialRouteMode === "force_update"
      ? initialRouteMode
      : "auto",
  );
  const [targetPage, setTargetPage] = useState<ImportPageTarget | null>(
    planningInput.pageId
      ? {
        id: planningInput.pageId,
        displayTitle: planningInput.title?.trim() || planningInput.pageId,
      }
      : null,
  );
  const [submitting, setSubmitting] = useState(false);

  const submit = async () => {
    if (routeMode === "force_create" && !title.trim()) {
      toast.error("新建单页时必须填写页面标题");
      return;
    }
    if (routeMode === "force_update" && !targetPage) {
      toast.error("更新指定页面时必须选择目标页面");
      return;
    }
    const pageId = routeMode === "force_update" ? targetPage?.id : undefined;
    setSubmitting(true);
    try {
      await importsApi().replanImportJob({
        id,
        idempotencyKey: clientUUID(),
        replanImportJobRequest: {
          title: title.trim(),
          instructions: instructions.trim(),
          routeMode,
          pageId,
        },
      });
      await onReplanned();
      toast.success("当前任务已重新排队");
    } catch (replanError) {
      if (isUnauthorized(replanError)) {
        router.push(LOGIN_PATH);
      } else {
        toast.error("重新规划失败", { description: await importRequestError(replanError, "请稍后重试。") });
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <section className="space-y-4 border-t border-border pt-5">
      <div>
        <h3 className="text-sm font-semibold">调整导入意图</h3>
      </div>
      <div className="grid gap-2 sm:grid-cols-3">
        {([
          ["auto", "自动整理"],
          ["force_create", "新建单页"],
          ["force_update", "更新指定页面"],
        ] as const).map(([value, label]) => (
          <button
            key={value}
            type="button"
            aria-pressed={routeMode === value}
            onClick={() => setRouteMode(value)}
            className={cn(
              "rounded-lg border px-3 py-2 text-sm",
              routeMode === value ? "border-primary bg-primary/5 font-medium" : "border-border",
            )}
          >
            {label}
          </button>
        ))}
      </div>
      {routeMode === "force_update" ? (
        <div className="space-y-2">
          <Label>目标页面</Label>
          <ImportPageTargetPicker selected={targetPage} onSelect={setTargetPage} />
        </div>
      ) : null}
      <div className="space-y-2">
        <Label htmlFor="replan-title">{routeMode === "force_create" ? "新页面标题" : "建议标题"}</Label>
        <Input id="replan-title" value={title} maxLength={255} onChange={(event) => setTitle(event.target.value)} />
      </div>
      <div className="space-y-2">
        <Label htmlFor="replan-instructions">导入要求</Label>
        <Textarea id="replan-instructions" value={instructions} maxLength={4000} rows={4}
          onChange={(event) => setInstructions(event.target.value)} />
      </div>
      <Button type="button" variant="outline" disabled={submitting} onClick={() => void submit()}>
        <RotateCcw aria-hidden />
        {submitting ? "正在提交…" : "重新规划"}
      </Button>
    </section>
  );
}

function isSourceOnly(config: object) {
  return "ingestion_mode" in config && config.ingestion_mode === "source_only";
}

export function ImportJobProgress({ id }: { id: string }) {
  const { session } = useSession();
  const router = useRouter();
  const [reviewOpen, setReviewOpen] = useState(false);
  const [reviewReason, setReviewReason] = useState("");
  const [aiCallPage, setAICallPage] = useState(1);
  const [runPage, setRunPage] = useState(1);
  const [planRoutePage, setPlanRoutePage] = useState(1);
  const [planVersionPage, setPlanVersionPage] = useState(1);
  const { data, error, mutate } = useSWR(
    session ? ["import-job", session.actorId, session.wikiId, id] : null,
    () => importsApi().getImportJob({ id }),
    { refreshInterval: (latest) => latest?.job.status === "queued" || latest?.job.status === "running" ? 1500 : 0 },
  );
  const { trigger, isMutating } = useSWRMutation(
    ["import-job-action", session?.actorId, session?.wikiId, id],
    (_key, { arg }: { arg: "cancel" | "retry" | "confirm" }) => {
      if (arg === "cancel") return importsApi().cancelImportJob({ id });
      if (arg === "confirm") {
        if (!data?.job.currentPlanId) {
          throw new Error("missing current plan");
        }
        return importsApi().confirmImportPlan({
          id,
          confirmImportPlanRequest: { planId: data.job.currentPlanId },
        });
      }
      return importsApi().retryImportJob({ id });
    },
  );
  const { trigger: reviewSafety, isMutating: reviewingSafety } = useSWRMutation(
    ["import-safety-review", session?.actorId, session?.wikiId, id],
    (_key, { arg }: { arg: "accept" | "reject" }) => {
      const reason = z.string().trim().min(5).max(1000).parse(reviewReason);
      if (!data?.safetyReview) throw new Error("missing safety review");
      return importsApi().reviewImportSafety({
        id,
        reviewImportSafetyRequest: {
          schemaVersion: 1, extractionId: data.safetyReview.extractionId, decision: arg, reason,
        },
      });
    },
  );
  const submitReview = async (decision: "accept" | "reject") => {
    try {
      await reviewSafety(decision);
      setReviewOpen(false);
      await mutate();
      toast.success(decision === "accept" ? "复核已记录，正在重新规划" : "复核已记录，导入已拒绝");
    } catch (reviewError) {
      if (reviewError instanceof z.ZodError) {
        toast.error("请填写 5–1000 字的复核理由");
      } else {
        toast.error("人工复核失败", { description: await importRequestError(reviewError, "请刷新任务后重试。") });
      }
    }
  };
  const act = async (action: "cancel" | "retry" | "confirm") => {
    try {
      await trigger(action);
      await mutate();
      toast.success(
        action === "cancel"
          ? "任务已取消"
          : action === "confirm"
            ? "计划已确认，正在生成待审核修改建议"
            : "任务已重新排队",
      );
    } catch (actionError) {
      if (isUnauthorized(actionError)) {
        toast.error("请先登录后再操作导入任务");
        router.push(LOGIN_PATH);
      } else {
        toast.error("任务操作失败", { description: await importRequestError(actionError, "请稍后重试。") });
      }
    }
  };

  if (isUnauthorized(error)) {
    return (
      <p className="rounded-lg border border-dashed p-5 text-sm text-muted-foreground">
        请先<Link className="mx-1 underline" href={LOGIN_PATH}>登录</Link>后查看导入任务。
      </p>
    );
  }
  if (error instanceof ResponseError && error.response.status === 403) {
    return <p className="rounded-lg border border-destructive/30 p-5 text-sm text-destructive">当前账号无权读取这个导入任务。</p>;
  }
  if (error) return <p className="rounded-lg border border-destructive/30 p-5 text-sm text-destructive">导入进度读取失败，请刷新重试。</p>;
  if (!data) return <p className="text-sm text-muted-foreground">正在加载导入进度…</p>;
  const latestRun = data.job.status === "queued" ? undefined : data.runs.at(-1);
  const latestByStage = new Map(data.stages
    .filter((stage) => stage.importRunId === latestRun?.id)
    .map((stage) => [stage.stage, stage]));
  const blockedExtraction = data.job.error?.code === "quality_gate" && data.job.error.stage === "extract";
  const safety = data.safetyReview;
  const canSubmitReview = blockedExtraction && !safety?.decision &&
    ["failed", "action_required"].includes(data.job.status) && safety?.canReview;
  const planningInput = data.job.planningInput;
  const sourceOnlyComplete =
    data.job.status === "succeeded" && isSourceOnly(data.job.config);
  const canReplan = !sourceOnlyComplete && !blockedExtraction && Boolean(data.job.sourceVersionId) &&
    !data.job.proposalId && !["queued", "running"].includes(data.job.status);
  const currentPlanVersion = data.plans.find((item) => item.id === data.job.currentPlanId)
    ?? data.plans.at(-1);
  const aiSummary = summarizeAICalls(data.aiCalls);
  const runAttemptByID = new Map(data.runs.map((run) => [run.id, run.attempt]));
  const showAIDiagnostics = data.aiCalls.length > 0 || data.job.status !== "queued";
  const aiCallsDescending = [...data.aiCalls].reverse();
  const aiCallPageCount = localPageCount(aiCallsDescending.length, AI_CALL_PAGE_SIZE);
  const aiCallCurrentPage = Math.min(aiCallPage, aiCallPageCount);
  const visibleAICalls = aiCallsDescending.slice(
    (aiCallCurrentPage - 1) * AI_CALL_PAGE_SIZE,
    aiCallCurrentPage * AI_CALL_PAGE_SIZE,
  );
  const runsDescending = [...data.runs].reverse();
  const runPageCount = localPageCount(runsDescending.length, RUN_PAGE_SIZE);
  const runCurrentPage = Math.min(runPage, runPageCount);
  const visibleRuns = runsDescending.slice(
    (runCurrentPage - 1) * RUN_PAGE_SIZE,
    runCurrentPage * RUN_PAGE_SIZE,
  );
  const planRoutes = data.plan?.routes ?? [];
  const planRoutePageCount = localPageCount(planRoutes.length, PLAN_ROUTE_PAGE_SIZE);
  const planRouteCurrentPage = Math.min(planRoutePage, planRoutePageCount);
  const visiblePlanRoutes = planRoutes.slice(
    (planRouteCurrentPage - 1) * PLAN_ROUTE_PAGE_SIZE,
    planRouteCurrentPage * PLAN_ROUTE_PAGE_SIZE,
  );
  const planVersionsDescending = [...data.plans].reverse();
  const planVersionPageCount = localPageCount(planVersionsDescending.length, PLAN_VERSION_PAGE_SIZE);
  const planVersionCurrentPage = Math.min(planVersionPage, planVersionPageCount);
  const visiblePlanVersions = planVersionsDescending.slice(
    (planVersionCurrentPage - 1) * PLAN_VERSION_PAGE_SIZE,
    planVersionCurrentPage * PLAN_VERSION_PAGE_SIZE,
  );

  return (
    <div className="min-w-0 space-y-6">
      <section className="rounded-xl border border-border p-5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="text-sm font-semibold">{JOB_STATUS_LABEL[data.job.status]} · {data.job.progress}%</p>
            <p className="mt-1 break-all font-mono text-xs text-muted-foreground">{data.job.id}</p>
            <p className="mt-2 break-words text-xs text-muted-foreground">
              提交身份：{data.job.authorDisplayName}
              {data.job.authorActorId !== data.job.initiatedBy ? "（机器人账号，需人工审核）" : "（个人账号）"}
            </p>
            <p className="mt-1 break-all text-xs text-muted-foreground">发起者：{data.job.initiatedBy}</p>
          </div>
          <div className="flex flex-wrap gap-2">
            {(data.job.status === "queued" || data.job.status === "running" || data.job.status === "action_required") &&
              <Button variant="destructive" disabled={isMutating} onClick={() => void act("cancel")}>取消</Button>}
            {(data.job.status === "failed" || data.job.status === "cancelled") && !blockedExtraction &&
              <Button disabled={isMutating} onClick={() => void act("retry")}>{data.job.error?.retryable === false ? "修复后重试" : "重试"}</Button>}
            {canSubmitReview &&
              <Button disabled={reviewingSafety || isMutating} onClick={() => setReviewOpen(true)}>
                <ShieldCheck aria-hidden />人工复核
              </Button>}
            {blockedExtraction &&
              <Button asChild><Link href="/imports">修改来源后重新导入</Link></Button>}
          </div>
        </div>
        <div className="mt-4 h-2 overflow-hidden rounded-full bg-muted" aria-label={`进度 ${data.job.progress}%`}>
          <div className="h-full bg-primary transition-[width]" style={{ width: `${data.job.progress}%` }} />
        </div>
        <ImportFailureNotice error={data.job.error} className="mt-4 border-t border-border pt-4" />
      </section>

      {safety ? (
        <section className="min-w-0 space-y-4 rounded-xl border border-amber-500/40 p-5">
          <div>
            <h2 className="font-semibold">来源安全复核</h2>
            <p className="mt-1 text-sm leading-6 text-muted-foreground">
              {safety.directControl
                ? "检测到要求模型改规则、泄露信息或跳过审核的直接指令，不能确认放行。请拒绝导入或修改来源。"
                : "模型标记了疑似提示注入。角色设定、引用和指令讨论可能误报；请阅读完整来源后判断。"}
            </p>
            <Button asChild variant="outline" className="mt-3">
              <Link href={`/sources/${safety.sourceId}`} target="_blank" rel="noopener noreferrer">查看完整来源</Link>
            </Button>
          </div>
          <ol className="space-y-3">
            {safety.samples.map((sample) => (
              <li key={sample.chunkId} className="min-w-0 rounded-lg bg-muted/60 p-3">
                <p className="mb-2 break-all text-xs text-muted-foreground">
                  {sample.page ? `第 ${sample.page} 页 · ` : ""}片段 {sample.chunkId}
                </p>
                <blockquote className="whitespace-pre-wrap break-words text-sm leading-6 [overflow-wrap:anywhere]">{sample.text}</blockquote>
              </li>
            ))}
          </ol>
          {safety.decision ? (
            <div className="space-y-2 text-sm">
              <p className="font-medium">{safety.decision.decision === "accept" ? "已确认误报并继续" : "已人工拒绝导入"}</p>
              <p className="break-words [overflow-wrap:anywhere]">理由：{safety.decision.reason}</p>
              <p className="break-all text-xs text-muted-foreground">审核人 {safety.decision.reviewedBy} · {safety.decision.reviewedAt.toLocaleString()}</p>
            </div>
          ) : canSubmitReview && reviewOpen ? (
            <div className="space-y-3 border-t border-border pt-4">
              <Label htmlFor="safety-review-reason">复核理由</Label>
              <Textarea id="safety-review-reason" autoFocus value={reviewReason} maxLength={1000}
                onChange={(event) => setReviewReason(event.target.value)}
                placeholder="说明这是角色设定、引用示例，或为何应拒绝此来源（5–1000 字）" />
              <div className="flex flex-wrap gap-2">
                {safety.reviewable ? (
                  <Button disabled={reviewingSafety || isMutating || reviewReason.trim().length < 5}
                    onClick={() => void submitReview("accept")}>确认误报并继续</Button>
                ) : null}
                <Button variant="destructive" disabled={reviewingSafety || isMutating || reviewReason.trim().length < 5}
                  onClick={() => void submitReview("reject")}>拒绝导入</Button>
                <Button variant="outline" disabled={reviewingSafety} onClick={() => setReviewOpen(false)}>收起</Button>
              </div>
            </div>
          ) : canSubmitReview ? (
            <Button disabled={reviewingSafety || isMutating} onClick={() => setReviewOpen(true)}><ShieldCheck aria-hidden />人工复核</Button>
          ) : blockedExtraction && !safety.canReview ? (
            <p className="text-sm text-muted-foreground">只有具备审核者或管理员权限的任务发起者，才能人工复核。</p>
          ) : null}
        </section>
      ) : null}

      {data.job.status === "action_required" && !blockedExtraction ? (
        <section className="rounded-lg border border-primary/40 p-5">
          <div className="flex items-start gap-3">
            {data.job.actionRequired === "quality_gate"
              ? <AlertTriangle className="mt-0.5 size-5 shrink-0 text-amber-600" aria-hidden />
              : <ShieldCheck className="mt-0.5 size-5 shrink-0 text-primary" aria-hidden />}
            <div className="min-w-0 flex-1">
              <h2 className="font-semibold">
                {data.job.actionRequired === "quality_gate" ? "导入计划需要调整" : "计划等待确认"}
              </h2>
              <p className="mt-1 text-sm leading-6 text-muted-foreground">
                {data.job.actionRequired === "quality_gate"
                  ? "请根据下方检查结果调整标题、目标页面或导入要求。计划通过质量检查后才能继续。"
                  : "确认后将按这份计划匹配实体、生成修改建议并提交审核。"}
              </p>
              {data.job.actionRequired === "confirm_plan" ? (
                <Button className="mt-4" disabled={isMutating} onClick={() => void act("confirm")}>
                  <CheckCircle2 aria-hidden />
                  确认并生成修改建议
                </Button>
              ) : null}
            </div>
          </div>
        </section>
      ) : null}

      <ol className="grid gap-3 sm:grid-cols-2">
        {STAGES.map((name) => {
          const stage = latestByStage.get(name);
          const status = stage?.status ??
            (sourceOnlyComplete && name !== "fetch" && name !== "parse"
              ? "skipped"
              : "pending");
          return <li key={name} className="min-w-0 rounded-lg border border-border p-4">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">{LABELS[name]}</span>
              <StageStatusIcon status={status} />
            </div>
            {stage?.finishedAt ? <p className="mt-2 text-xs text-muted-foreground">完成于 {stage.finishedAt.toLocaleString()}</p> : null}
            <ImportFailureNotice error={stage?.error} compact className="mt-3" />
          </li>;
        })}
      </ol>

      {data.runs.length > 0 ? (
        <details className="rounded-lg border border-border p-4">
          <summary className="cursor-pointer text-sm font-medium">
            运行记录（{data.runs.length} 次）
          </summary>
          <ol className="mt-3 divide-y divide-border">
            {visibleRuns.map((run) => (
              <li key={run.id} className="min-w-0 space-y-3 py-3 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span>第 {run.attempt} 次 · {JOB_STATUS_LABEL[run.status]}</span>
                  <time className="text-muted-foreground" dateTime={run.startedAt.toISOString()}>
                    {run.startedAt.toLocaleString()}
                  </time>
                </div>
                <ImportFailureNotice error={run.error} compact />
              </li>
            ))}
          </ol>
          <LocalPagination
            label="运行记录"
            page={runCurrentPage}
            pageCount={runPageCount}
            pageSize={RUN_PAGE_SIZE}
            total={data.runs.length}
            unit="次"
            onChange={setRunPage}
          />
        </details>
      ) : null}

      {showAIDiagnostics ? (
        <details
          className="rounded-lg border border-border p-4"
          open={data.job.status === "running" || data.aiCalls.length > 0}
        >
          <summary className="cursor-pointer text-sm font-medium">
            AI 调用诊断（{data.aiCalls.length} 次）
          </summary>
          {data.aiCalls.length > 0 ? (
            <>
              <dl className="mt-3 grid gap-3 sm:grid-cols-4">
                <div className="rounded-lg bg-muted/35 p-3">
                  <dt className="text-xs text-muted-foreground">累计模型耗时</dt>
                  <dd className="mt-1 font-mono text-sm">{formatLatency(aiSummary.totalLatencyMS)}</dd>
                </div>
                <div className="rounded-lg bg-muted/35 p-3">
                  <dt className="text-xs text-muted-foreground">输入 / 输出 Token</dt>
                  <dd className="mt-1 font-mono text-sm">{NUMBER_FORMATTER.format(aiSummary.inputTokens)} / {NUMBER_FORMATTER.format(aiSummary.outputTokens)}</dd>
                </div>
                <div className="rounded-lg bg-muted/35 p-3">
                  <dt className="text-xs text-muted-foreground">最慢调用</dt>
                  <dd className="mt-1 truncate font-mono text-sm">
                    {aiSummary.slowest ? `${aiSummary.slowest.promptKey} · ${formatLatency(aiSummary.slowest.latencyMs)}` : "—"}
                  </dd>
                </div>
                <div className="rounded-lg bg-muted/35 p-3">
                  <dt className="text-xs text-muted-foreground">异常调用</dt>
                  <dd className="mt-1 font-mono text-sm">{NUMBER_FORMATTER.format(aiSummary.problemCalls)}</dd>
                </div>
              </dl>
              <div className="mt-3 rounded-lg bg-muted/30 p-3 text-xs leading-5 text-muted-foreground">
                <p>
                  输入制品：{data.sourceId ? <Link className="underline" href={`/sources/${data.sourceId}`}>来源版本与分片</Link> : "解析完成后显示来源分片"}；
                  输出制品：{data.plan ? <a className="underline" href="#import-plan-output">页面导入计划</a> : "计划生成后显示"}。
                </p>
                <p className="mt-1">安全边界：不展示渲染 Prompt、来源全文副本、图片、密钥或原始模型 JSON；这里使用持久审计字段定位慢点。</p>
              </div>
              <LocalPagination
                label="AI 调用"
                page={aiCallCurrentPage}
                pageCount={aiCallPageCount}
                pageSize={AI_CALL_PAGE_SIZE}
                total={data.aiCalls.length}
                unit="次"
                onChange={setAICallPage}
              />
              <ol className="mt-3 divide-y divide-border">
                {visibleAICalls.map((call) => {
                  const statusMeta = AI_STATUS_META[call.status];
                  const attempt = call.importRunId ? runAttemptByID.get(call.importRunId) : undefined;
                  return (
                    <li key={call.id} className="min-w-0 py-3 text-xs">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0">
                          <p className="break-all font-medium">{call.promptKey} v{call.promptVersion}</p>
                          <p className="mt-1 break-all text-muted-foreground">
                            {attempt ? `第 ${attempt} 次运行 · ` : ""}{call.provider}/{call.model}
                          </p>
                        </div>
                        <span className={cn("rounded-full px-2 py-1 text-[11px]", statusMeta.className)}>{statusMeta.label}</span>
                      </div>
                      <dl className="mt-3 grid gap-x-3 gap-y-2 sm:grid-cols-[5rem_1fr_5rem_1fr]">
                        <dt className="text-muted-foreground">耗时</dt>
                        <dd className="font-mono">{formatLatency(call.latencyMs)}</dd>
                        <dt className="text-muted-foreground">Token</dt>
                        <dd className="font-mono">{NUMBER_FORMATTER.format(call.inputTokens)} in / {NUMBER_FORMATTER.format(call.outputTokens)} out</dd>
                        <dt className="text-muted-foreground">调用时间</dt>
                        <dd><time dateTime={call.createdAt.toISOString()}>{call.createdAt.toLocaleString()}</time></dd>
                        {call.errorCode ? (
                          <>
                            <dt className="text-muted-foreground">错误码</dt>
                            <dd className="break-all font-mono text-destructive">{call.errorCode}</dd>
                          </>
                        ) : null}
                        <dt className="text-muted-foreground">调用 ID</dt>
                        <dd className="break-all font-mono sm:col-span-3">{call.id}</dd>
                      </dl>
                    </li>
                  );
                })}
              </ol>
            </>
          ) : (
            <p className="mt-3 text-sm text-muted-foreground">
              尚无 AI 调用记录；如果任务仍停在获取或解析阶段，当前慢点不在模型调用。
            </p>
          )}
        </details>
      ) : null}

      {data.plan ? (
        <section id="import-plan-output" className="space-y-4 rounded-xl border border-border p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="font-semibold">页面导入计划</h2>
              <p className="mt-1 text-sm text-muted-foreground">{data.plan.profile.summary || data.plan.profile.title}</p>
            </div>
            <span className="rounded-full bg-muted px-2.5 py-1 text-xs text-muted-foreground">
              {currentPlanVersion ? `v${currentPlanVersion.revision} · ` : ""}
              质量 {Math.round(data.plan.qualityScore * 100)}% · {data.plan.routes.length} 个页面计划
            </span>
          </div>
          {data.plan.quality ? (
            <div className="space-y-3 border-y border-border py-4">
              <div className="flex items-center gap-2 text-sm font-medium">
                <Gauge className="size-4 text-muted-foreground" aria-hidden />
                质量检查
              </div>
              <dl className="grid gap-3 sm:grid-cols-2">
                {QUALITY_DIMENSIONS.map(([key, label]) => {
                  const score = data.plan!.quality![key];
                  return (
                    <div key={key} className="grid grid-cols-[5rem_1fr_3rem] items-center gap-2">
                      <dt className="text-xs text-muted-foreground">{label}</dt>
                      <dd className="h-1.5 overflow-hidden rounded-full bg-muted">
                        <span className="block h-full bg-primary" style={{ width: `${Math.round(score * 100)}%` }} />
                      </dd>
                      <dd className="text-right font-mono text-xs">{Math.round(score * 100)}%</dd>
                    </div>
                  );
                })}
              </dl>
              <p className="text-xs text-muted-foreground">
                综合 {Math.round(data.plan.quality.overall * 100)}%，门槛 {Math.round(data.plan.quality.threshold * 100)}%。
              </p>
            </div>
          ) : null}
          <ol className="grid gap-3 lg:grid-cols-2">
            {visiblePlanRoutes.map((route, index) => {
              const meta = ROUTE_META[route.action];
              const RouteIcon = meta.icon;
              return (
                <li key={`${route.action}:${route.pageId ?? route.title}:${(planRouteCurrentPage - 1) * PLAN_ROUTE_PAGE_SIZE + index}`} className="rounded-lg border border-border p-4">
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <p className="truncate text-sm font-medium">{route.title}</p>
                      <p className="mt-1 text-xs leading-5 text-muted-foreground">{route.reason}</p>
                    </div>
                    <span className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-1 text-[11px] ${meta.className}`}>
                      <RouteIcon className="size-3" aria-hidden />{meta.label}
                    </span>
                  </div>
                  <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                    <span>置信度 {Math.round(route.confidence * 100)}%</span>
                    <span>{route.blocks.length} 个内容块</span>
                    {route.relatedTo.length > 0 ? <span>关联到 {route.relatedTo.join("、")}</span> : null}
                    {route.pageId ? <Link className="underline" href={`/pages/${route.pageId}`}>查看目标页</Link> : null}
                  </div>
                  {(route.collections ?? []).length > 0 ? (
                    <div className="mt-3 space-y-3 border-t border-border pt-3">
                      <p className="text-xs font-medium">建议加入专题 · 随修改建议审核</p>
                      {route.collections?.map((recommendation) => (
                        <div key={recommendation.collectionId} className="min-w-0 text-xs leading-5">
                          <div className="flex flex-wrap items-center gap-x-2">
                            <Link className="break-words font-medium underline" href={`/collections/${recommendation.collectionId}`}>
                              {recommendation.title}
                            </Link>
                            <span className="text-muted-foreground">置信度 {Math.round(recommendation.confidence * 100)}%</span>
                          </div>
                          <p className="mt-1 text-muted-foreground">{recommendation.reason}</p>
                          {recommendation.evidence.map((item, evidenceIndex) => (
                            <blockquote key={`${item.chunkId}:${evidenceIndex}`} className="mt-1 break-words border-l-2 border-border pl-2 text-muted-foreground">
                              {item.quotation}
                            </blockquote>
                          ))}
                        </div>
                      ))}
                    </div>
                  ) : null}
                  {route.blocks.length > 0 ? (
                    <div className="mt-3 space-y-2 border-t border-border pt-3">
                      {route.blocks.slice(0, 3).map((block, blockIndex) => (
                        <div key={`${block.type}:${block.targetBlockId ?? blockIndex}`} className="text-xs leading-5">
                          <p className="line-clamp-3 text-foreground">
                            {plannedBlockPreview(block)}
                          </p>
                          {block.evidence[0] ? (
                            <blockquote className="mt-1 border-l-2 border-border pl-2 text-muted-foreground">
                              {block.evidence[0].quotation}
                            </blockquote>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  ) : null}
                </li>
              );
            })}
          </ol>
          <LocalPagination
            label="页面导入计划路由"
            page={planRouteCurrentPage}
            pageCount={planRoutePageCount}
            pageSize={PLAN_ROUTE_PAGE_SIZE}
            total={data.plan.routes.length}
            unit="条"
            onChange={setPlanRoutePage}
          />
        </section>
      ) : null}

      {data.plans.length > 1 ? (
        <details className="rounded-lg border border-border p-4">
          <summary className="cursor-pointer text-sm font-medium">
            计划版本（{data.plans.length} 个）
          </summary>
          <ol className="mt-3 divide-y divide-border">
            {visiblePlanVersions.map((version) => (
              <li key={version.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-xs">
                <span className="font-medium">v{version.revision}</span>
                <span>质量 {Math.round(version.qualityScore * 100)}%</span>
                {version.id === data.job.currentPlanId ? <span className="text-primary">当前</span> : null}
                {version.id === data.job.confirmedPlanId ? <span className="text-primary">已确认</span> : null}
                <time className="ml-auto text-muted-foreground" dateTime={version.createdAt.toISOString()}>
                  {version.createdAt.toLocaleString()}
                </time>
              </li>
            ))}
          </ol>
          <LocalPagination
            label="计划版本"
            page={planVersionCurrentPage}
            pageCount={planVersionPageCount}
            pageSize={PLAN_VERSION_PAGE_SIZE}
            total={data.plans.length}
            unit="个"
            onChange={setPlanVersionPage}
          />
        </details>
      ) : null}

      {canReplan ? (
        <ReplanPanel
          id={id}
          planningInput={planningInput}
          onReplanned={async () => {
            await mutate();
          }}
        />
      ) : null}

      {data.job.proposalId ? <Button asChild><Link href={`/governance/proposals/${data.job.proposalId}`}>查看待审核修改建议</Link></Button> : null}
    </div>
  );
}
