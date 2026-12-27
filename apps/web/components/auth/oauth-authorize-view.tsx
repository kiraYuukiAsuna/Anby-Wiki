"use client";

import { Check, Copy, KeyRound, LoaderCircle, ShieldCheck } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { toast } from "sonner";
import useSWR from "swr";
import {
  DecideOAuthAuthorizeRequest,
  InspectOAuthAuthorizeResponseTypeEnum,
  OAuthAuthorizeDecisionRequestCodeChallengeMethodEnum,
  OAuthAuthorizeDecisionRequestDecisionEnum,
  OAuthAuthorizeDecisionRequestResponseTypeEnum,
  type OAuthAuthorizeResult,
} from "../../../../contracts/generated/typescript";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { authApi, readApiError } from "@/lib/api";
import { useSession } from "@/lib/auth";

const SCOPE_DESCRIPTIONS: Record<string, string> = {
  "wiki:read": "读取你的 Wiki 页面、修订历史、搜索结果、知识图谱与媒体资源",
  "wiki:write": "创建与编辑页面、参与实时协作、提交修改提案与上传媒体文件",
  "account:manage": "读取与管理个人账号资料、安全设置与登录设备",
  "cli:manage": "管理 CLI 授权与受管机器 Actor",
  "admin:manage": "访问系统管理台设置（仅当账号具备系统管理员权限时有效）",
};

export function OAuthAuthorizeView() {
  const { session } = useSession();
  const searchParams = useSearchParams();
  const clientId = searchParams.get("client_id") ?? "";
  const redirectUri = searchParams.get("redirect_uri") ?? "";
  const responseType = searchParams.get("response_type") ?? "";
  const scope = searchParams.get("scope") ?? "";
  const state = searchParams.get("state") ?? "";
  const codeChallenge = searchParams.get("code_challenge") ?? "";
  const codeChallengeMethod = searchParams.get("code_challenge_method") ?? "";

  const [actorId, setActorId] = useState("");
  const [label, setLabel] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [oobResult, setOobResult] = useState<OAuthAuthorizeResult | null>(null);
  const [copied, setCopied] = useState(false);

  const validBasicParams = Boolean(
    clientId &&
      redirectUri &&
      responseType === "code" &&
      (!codeChallengeMethod || codeChallengeMethod === "S256"),
  );
  const prompt = useSWR(
    session && validBasicParams
      ? [
          "oauth:authorize",
          session.actorId,
          clientId,
          redirectUri,
          responseType,
          scope,
          state,
          codeChallenge,
          codeChallengeMethod,
        ]
      : null,
    () =>
      authApi().inspectOAuthAuthorize({
        clientId,
        redirectUri,
        responseType: InspectOAuthAuthorizeResponseTypeEnum.Code,
        scope: scope || undefined,
        state: state || undefined,
        codeChallenge: codeChallenge || undefined,
        codeChallengeMethod:
          codeChallengeMethod === "S256"
            ? OAuthAuthorizeDecisionRequestCodeChallengeMethodEnum.S256
            : undefined,
      }),
    { revalidateOnFocus: false, shouldRetryOnError: false },
  );

  const decide = async (decision: OAuthAuthorizeDecisionRequestDecisionEnum) => {
    if (submitting || !prompt.data) return;
    setSubmitting(true);
    try {
      const request: DecideOAuthAuthorizeRequest = {
        oAuthAuthorizeDecisionRequest: {
          clientId,
          redirectUri,
          responseType: OAuthAuthorizeDecisionRequestResponseTypeEnum.Code,
          scope: prompt.data.scopes.join(" "),
          state: state || undefined,
          codeChallenge: codeChallenge || undefined,
          codeChallengeMethod:
            codeChallengeMethod === "S256"
              ? OAuthAuthorizeDecisionRequestCodeChallengeMethodEnum.S256
              : OAuthAuthorizeDecisionRequestCodeChallengeMethodEnum.Empty,
          decision,
          actorId: actorId || prompt.data.actorOptions[0]?.actorId || undefined,
          label: label.trim() || undefined,
        },
      };
      const result = await authApi().decideOAuthAuthorize(request);
      if (result.redirectTo) {
        window.location.assign(result.redirectTo);
        return;
      }
      if (result.code) {
        setOobResult(result);
        toast.success("已生成一次性 OAuth 授权码");
        return;
      }
      toast.info("已拒绝本次授权请求");
    } catch (error) {
      toast.error(await readApiError(error, "处理授权请求失败，请稍后重试"));
    } finally {
      setSubmitting(false);
    }
  };

  const copyCode = async () => {
    if (!oobResult?.code) return;
    try {
      await navigator.clipboard.writeText(oobResult.code);
      setCopied(true);
      toast.success("授权码已复制");
    } catch {
      toast.error("复制失败，请手动复制");
    }
  };

  if (!validBasicParams) {
    return (
      <div className="mx-auto w-full max-w-lg px-5 py-12">
        <div className="rounded-2xl border bg-card p-6">
          <h1 className="text-xl font-semibold">OAuth 2.0 授权请求无效</h1>
          <p className="mt-2 text-sm text-muted-foreground">
            授权链接缺少必要参数（client_id、redirect_uri 或 response_type=code）。
          </p>
          <Button asChild variant="outline" className="mt-5">
            <Link href="/">返回首页</Link>
          </Button>
        </div>
      </div>
    );
  }

  if (prompt.isLoading) {
    return (
      <div className="mx-auto flex w-full max-w-lg items-center justify-center gap-2 px-5 py-16 text-sm text-muted-foreground">
        <LoaderCircle className="size-4 animate-spin" aria-hidden />
        正在校验 OAuth 2.0 客户端授权请求…
      </div>
    );
  }

  if (prompt.error || !prompt.data) {
    return (
      <div className="mx-auto w-full max-w-lg px-5 py-12">
        <div className="rounded-2xl border bg-card p-6">
          <h1 className="text-xl font-semibold">无法批准该授权请求</h1>
          <p className="mt-2 text-sm text-muted-foreground">
            客户端未注册、已停用、回调地址不匹配、PKCE 校验不合法，或当前登录凭证不具备授权资格。
          </p>
          <Button asChild variant="outline" className="mt-5">
            <Link href="/">返回首页</Link>
          </Button>
        </div>
      </div>
    );
  }

  if (oobResult?.code) {
    return (
      <div className="mx-auto w-full max-w-lg px-5 py-12">
        <div className="rounded-2xl border bg-card p-6">
          <h1 className="flex items-center gap-2 text-xl font-semibold">
            <KeyRound className="size-5" aria-hidden />
            授权码已生成
          </h1>
          <p className="mt-2 text-sm text-muted-foreground">
            请将以下一次性授权码粘贴回客户端（10 分钟内有效，仅展示一次）：
          </p>
          <div className="mt-4 flex items-center gap-2 rounded-lg border bg-muted/40 p-3">
            <code className="min-w-0 flex-1 break-all font-mono text-xs">
              {oobResult.code}
            </code>
            <Button type="button" size="icon-sm" variant="outline" onClick={() => void copyCode()}>
              {copied ? <Check aria-hidden /> : <Copy aria-hidden />}
            </Button>
          </div>
          <Button asChild variant="outline" className="mt-5">
            <Link href="/">完成并返回首页</Link>
          </Button>
        </div>
      </div>
    );
  }

  const data = prompt.data;
  return (
    <div className="mx-auto w-full max-w-xl px-5 py-10">
      <div className="rounded-2xl border bg-card p-6 sm:p-8">
        <div className="flex items-center gap-2 text-primary">
          <ShieldCheck className="size-5" aria-hidden />
          <span className="text-xs font-semibold uppercase tracking-wide">
            OAuth 2.0 授权确认
          </span>
        </div>
        <h1 className="mt-3 text-2xl font-semibold">
          授权 “{data.client.name}” 访问你的账号？
        </h1>
        {data.client.description ? (
          <p className="mt-2 text-sm text-muted-foreground">{data.client.description}</p>
        ) : null}

        <dl className="mt-5 space-y-2 rounded-xl border bg-muted/30 p-4 text-xs">
          <div className="flex flex-wrap justify-between gap-2">
            <dt className="text-muted-foreground">客户端 ID</dt>
            <dd className="font-mono">{data.client.clientId}</dd>
          </div>
          <div className="flex flex-wrap justify-between gap-2">
            <dt className="text-muted-foreground">回调地址</dt>
            <dd className="break-all font-mono">{data.redirectUri}</dd>
          </div>
          <div className="flex flex-wrap justify-between gap-2">
            <dt className="text-muted-foreground">当前登录账号</dt>
            <dd>{session?.displayName}</dd>
          </div>
        </dl>

        <div className="mt-6">
          <h2 className="text-sm font-semibold">申请的权限范围（Scope）</h2>
          <ul className="mt-3 space-y-2">
            {data.scopes.map((item) => (
              <li key={item} className="rounded-lg border px-3 py-2 text-sm">
                <span className="font-mono text-xs font-semibold text-primary">
                  {item}
                </span>
                <p className="mt-0.5 text-xs text-muted-foreground">
                  {SCOPE_DESCRIPTIONS[item] ?? item}
                </p>
              </li>
            ))}
          </ul>
        </div>

        {data.actorOptions.length > 1 ? (
          <div className="mt-5">
            <Label htmlFor="oauth-actor-select">授权绑定的身份</Label>
            <select
              id="oauth-actor-select"
              className="mt-2 h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm"
              value={actorId || data.actorOptions[0]?.actorId || ""}
              onChange={(event) => setActorId(event.target.value)}
            >
              {data.actorOptions.map((option) => (
                <option key={option.actorId} value={option.actorId}>
                  {option.displayName} · {option.actorType}
                </option>
              ))}
            </select>
          </div>
        ) : null}

        <div className="mt-5">
          <Label htmlFor="oauth-grant-label">授权备注（可选）</Label>
          <Input
            id="oauth-grant-label"
            className="mt-2"
            maxLength={120}
            placeholder={data.client.name}
            value={label}
            onChange={(event) => setLabel(event.target.value)}
          />
        </div>

        <div className="mt-7 flex flex-wrap gap-3">
          <Button
            type="button"
            disabled={submitting}
            onClick={() => void decide(OAuthAuthorizeDecisionRequestDecisionEnum.Approve)}
          >
            {submitting ? "处理中…" : "同意授权"}
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={submitting}
            onClick={() => void decide(OAuthAuthorizeDecisionRequestDecisionEnum.Deny)}
          >
            拒绝
          </Button>
        </div>
      </div>
    </div>
  );
}
