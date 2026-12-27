"use client";

import Link from "next/link";
import {
  Copy,
  KeyRound,
  LoaderCircle,
  Mail,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import useSWR, { useSWRConfig } from "swr";
import { z } from "zod";
import {
  CreateOAuthClientRequestAllowedGrantsEnum,
  CreateOAuthClientRequestAllowedScopesEnum,
  CreateOAuthClientRequestClientTypeEnum,
  SystemMailConfigTlsModeEnum,
  UpdateOAuthClientRequestStatusEnum,
  type OAuthClient,
  type OAuthClientWithSecret,
  type SystemAccount,
  type SystemMailConfig,
  type SystemSettings,
} from "../../../../contracts/generated/typescript";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { adminApi, getBaseUrl, readApiError } from "@/lib/api";
import { AUTH_SESSION_KEY, useSession } from "@/lib/auth";
import { SECURITY_ACTION_LABELS } from "@/lib/account-security";
import { OAUTH_WEB_CLIENT_ID } from "@/lib/oauth-tokens";
import { workspaceAccessNotice } from "@/lib/workspace-access";

const mailSchema = z.object({
  enabled: z.boolean(),
  host: z.string().trim().min(1, "请输入 SMTP 主机").max(253),
  port: z.number().int().min(1).max(65535),
  tlsMode: z.enum(["tls", "starttls", "loopback"]),
  username: z.string().trim().max(254),
  fromEmail: z.string().trim().email("请输入有效发件邮箱"),
  fromName: z.string().trim().max(128),
  publicUrl: z.url("请输入站点完整地址"),
});

type DurationUnit = "minutes" | "hours" | "days";

function splitDuration(seconds: number): { value: number; unit: DurationUnit } {
  if (seconds % 86400 === 0 && seconds >= 86400) {
    return { value: seconds / 86400, unit: "days" };
  }
  if (seconds % 3600 === 0 && seconds >= 3600) {
    return { value: seconds / 3600, unit: "hours" };
  }
  return { value: Math.max(1, Math.round(seconds / 60)), unit: "minutes" };
}

function toSeconds(value: number, unit: DurationUnit): number {
  if (!Number.isFinite(value) || value <= 0) return 0;
  if (unit === "days") return Math.round(value * 86400);
  if (unit === "hours") return Math.round(value * 3600);
  return Math.round(value * 60);
}

function formatDurationSummary(seconds: number): string {
  const { value, unit } = splitDuration(seconds);
  const label = unit === "days" ? "天" : unit === "hours" ? "小时" : "分钟";
  return `${value} ${label}（${seconds} 秒）`;
}

function MailSettings({
  configuration,
  mfaEnabled,
  onSaved,
}: {
  configuration: SystemMailConfig;
  mfaEnabled: boolean;
  onSaved: (value: SystemMailConfig) => Promise<void>;
}) {
  const [form, setForm] = useState(configuration);
  const [smtpPassword, setSMTPPassword] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [testEmail, setTestEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const setField = <K extends keyof SystemMailConfig>(
    key: K,
    value: SystemMailConfig[K],
  ) => setForm((current) => ({ ...current, [key]: value }));

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const parsed = mailSchema.safeParse(form);
    if (!parsed.success) {
      toast.error(parsed.error.issues[0]?.message ?? "请检查邮件配置");
      return;
    }
    if (!password || (mfaEnabled && !code.trim())) {
      toast.error("请填写当前密码和二次验证码");
      return;
    }
    setBusy(true);
    try {
      const value = await adminApi().updateSystemMail({
        updateSystemMailRequest: {
          _configuration: {
            ...parsed.data,
            passwordConfigured: configuration.passwordConfigured,
          },
          smtpPassword,
          password,
          code: code.trim(),
        },
      });
      setSMTPPassword("");
      setPassword("");
      setCode("");
      await onSaved(value);
      toast.success("邮件配置已保存");
    } catch (error) {
      toast.error(await readApiError(error, "保存邮件配置失败，请稍后重试"));
    } finally {
      setBusy(false);
    }
  };

  const test = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const parsed = z
      .string()
      .trim()
      .email("请输入有效收件邮箱")
      .max(254)
      .safeParse(testEmail);
    if (!parsed.success) {
      toast.error(parsed.error.issues[0]?.message);
      return;
    }
    setBusy(true);
    try {
      await adminApi().testSystemMail({
        testSystemMailRequest: { email: parsed.data },
      });
      toast.success("测试邮件已发送，请检查收件箱");
    } catch (error) {
      toast.error(await readApiError(error, "发送测试邮件失败，请稍后重试"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="mt-7 min-w-0 rounded-2xl border bg-card p-5 sm:p-7">
      <h2 className="flex items-center gap-2 text-xl font-semibold">
        <Mail className="size-5" />
        邮件发送
      </h2>
      <form onSubmit={submit} className="mt-6 grid min-w-0 gap-5 sm:grid-cols-2">
        <label className="flex items-center gap-2 text-sm sm:col-span-2">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(event) => setField("enabled", event.target.checked)}
          />
          启用邮件发送
        </label>
        <div>
          <Label htmlFor="smtp-host">SMTP 主机</Label>
          <Input
            id="smtp-host"
            className="mt-2"
            value={form.host}
            onChange={(event) => setField("host", event.target.value)}
            placeholder="smtp.example.com"
            required
          />
        </div>
        <div>
          <Label htmlFor="smtp-port">端口</Label>
          <Input
            id="smtp-port"
            className="mt-2"
            type="number"
            min={1}
            max={65535}
            value={form.port}
            onChange={(event) => setField("port", Number(event.target.value))}
            required
          />
        </div>
        <div>
          <Label htmlFor="smtp-tls">传输加密</Label>
          <select
            id="smtp-tls"
            className="mt-2 h-9 w-full rounded-md border bg-background px-3 text-sm"
            value={form.tlsMode}
            onChange={(event) =>
              setField("tlsMode", event.target.value as SystemMailConfigTlsModeEnum)
            }
          >
            <option value="starttls">STARTTLS（通常使用 587）</option>
            <option value="tls">TLS（通常使用 465）</option>
            <option value="loopback">仅本机测试</option>
          </select>
        </div>
        <div>
          <Label htmlFor="smtp-user">SMTP 用户名</Label>
          <Input
            id="smtp-user"
            className="mt-2"
            autoComplete="off"
            value={form.username}
            onChange={(event) => setField("username", event.target.value)}
          />
        </div>
        <div>
          <Label htmlFor="smtp-password">SMTP 密码或授权码</Label>
          <Input
            id="smtp-password"
            className="mt-2"
            type="password"
            autoComplete="new-password"
            value={smtpPassword}
            onChange={(event) => setSMTPPassword(event.target.value)}
            placeholder={configuration.passwordConfigured ? "已配置，留空保留" : "尚未配置"}
          />
        </div>
        <div>
          <Label htmlFor="smtp-from">发件邮箱</Label>
          <Input
            id="smtp-from"
            className="mt-2"
            type="email"
            value={form.fromEmail}
            onChange={(event) => setField("fromEmail", event.target.value)}
            required
          />
        </div>
        <div>
          <Label htmlFor="smtp-name">发件人名称</Label>
          <Input
            id="smtp-name"
            className="mt-2"
            value={form.fromName}
            onChange={(event) => setField("fromName", event.target.value)}
          />
        </div>
        <div>
          <Label htmlFor="smtp-site">站点 HTTPS 地址</Label>
          <Input
            id="smtp-site"
            className="mt-2"
            type="url"
            value={form.publicUrl}
            onChange={(event) => setField("publicUrl", event.target.value)}
            placeholder="https://wiki.example.com"
            required
          />
        </div>
        <div className="border-t pt-5 sm:col-span-2">
          <h3 className="font-medium">确认身份</h3>
          <p className="mt-1 text-sm text-muted-foreground">
            保存配置需要重新验证。每个验证码只能使用一次。
          </p>
        </div>
        <div>
          <Label htmlFor="system-password">当前账号密码</Label>
          <Input
            id="system-password"
            className="mt-2"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </div>
        {mfaEnabled && (
          <div>
            <Label htmlFor="system-code">验证码或恢复码</Label>
            <Input
              id="system-code"
              className="mt-2"
              autoComplete="one-time-code"
              value={code}
              onChange={(event) => setCode(event.target.value)}
            />
          </div>
        )}
        <div className="flex flex-wrap gap-3 sm:col-span-2">
          <Button type="submit" disabled={busy}>
            {busy ? "处理中…" : "保存邮件配置"}
          </Button>
        </div>
      </form>
      <form onSubmit={test} className="mt-6 space-y-4 border-t pt-5">
        <div>
          <Label htmlFor="smtp-test-email">测试收件邮箱</Label>
          <Input
            id="smtp-test-email"
            className="mt-2"
            type="email"
            autoComplete="email"
            value={testEmail}
            onChange={(event) => setTestEmail(event.target.value)}
            placeholder="填写接收测试邮件的邮箱"
            maxLength={254}
            required
          />
        </div>
        <p className="text-xs text-muted-foreground">
          使用已保存的配置发送测试邮件。
        </p>
        <Button
          type="submit"
          variant="outline"
          disabled={busy || !configuration.updatedAt}
        >
          {busy ? "处理中…" : "发送测试邮件"}
        </Button>
      </form>
    </section>
  );
}

function RuntimeSettings({
  settings,
  mfaEnabled,
  onSaved,
}: {
  settings: SystemSettings;
  mfaEnabled: boolean;
  onSaved: (value: SystemSettings) => Promise<void>;
}) {
  const initialAccess = splitDuration(settings.accessTokenTtlSeconds);
  const initialRefresh = splitDuration(settings.refreshTokenTtlSeconds);

  const [registrationEnabled, setRegistrationEnabled] = useState(
    settings.registrationEnabled,
  );
  const [accessValue, setAccessValue] = useState(String(initialAccess.value));
  const [accessUnit, setAccessUnit] = useState<DurationUnit>(initialAccess.unit);
  const [refreshValue, setRefreshValue] = useState(String(initialRefresh.value));
  const [refreshUnit, setRefreshUnit] = useState<DurationUnit>(initialRefresh.unit);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);

  const accessTokenTtlSeconds = toSeconds(Number(accessValue), accessUnit);
  const refreshTokenTtlSeconds = toSeconds(Number(refreshValue), refreshUnit);
  const unchanged =
    registrationEnabled === settings.registrationEnabled &&
    accessTokenTtlSeconds === settings.accessTokenTtlSeconds &&
    refreshTokenTtlSeconds === settings.refreshTokenTtlSeconds;

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy) return;
    if (accessTokenTtlSeconds < 300 || accessTokenTtlSeconds > 604800) {
      toast.error("Access Token 有效期须在 5 分钟至 7 天之间");
      return;
    }
    if (refreshTokenTtlSeconds < 3600 || refreshTokenTtlSeconds > 31536000) {
      toast.error("Refresh Token 有效期须在 1 小时至 365 天之间");
      return;
    }
    if (refreshTokenTtlSeconds < accessTokenTtlSeconds) {
      toast.error("Refresh Token 有效期不得短于 Access Token 有效期");
      return;
    }
    if (!password || (mfaEnabled && !code.trim())) {
      toast.error("请填写当前密码和二次验证码");
      return;
    }
    setBusy(true);
    try {
      const value = await adminApi().updateSystemSettings({
        updateSystemSettingsRequest: {
          registrationEnabled,
          accessTokenTtlSeconds,
          refreshTokenTtlSeconds,
          password,
          code: code.trim(),
        },
      });
      setPassword("");
      setCode("");
      await onSaved(value);
      toast.success("运行与 OAuth 2.0 令牌有效期设置已保存");
    } catch (error) {
      toast.error(await readApiError(error, "保存运行设置失败，请稍后重试"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="mt-7 min-w-0 rounded-2xl border bg-card p-5 sm:p-7">
      <h2 className="flex items-center gap-2 text-xl font-semibold">
        <ShieldCheck className="size-5" />
        运行与 OAuth 2.0 令牌设置
      </h2>
      <p className="mt-2 text-sm text-muted-foreground">
        控制公开注册开关以及全站 OAuth 2.0 JWT Access Token / Refresh Token 有效期。新签发与刷新后的令牌立即生效。
      </p>
      <form onSubmit={submit} className="mt-6 grid min-w-0 gap-5 sm:grid-cols-2">
        <label className="flex items-center gap-2 text-sm sm:col-span-2">
          <input
            type="checkbox"
            checked={registrationEnabled}
            onChange={(event) => setRegistrationEnabled(event.target.checked)}
          />
          允许公开注册新账号
        </label>
        <div>
          <Label htmlFor="oauth-access-ttl">Access Token 有效期</Label>
          <div className="mt-2 flex gap-2">
            <Input
              id="oauth-access-ttl"
              type="number"
              min={1}
              value={accessValue}
              onChange={(event) => setAccessValue(event.target.value)}
              required
            />
            <select
              aria-label="Access Token 时间单位"
              className="h-9 rounded-md border bg-background px-3 text-sm"
              value={accessUnit}
              onChange={(event) => setAccessUnit(event.target.value as DurationUnit)}
            >
              <option value="minutes">分钟</option>
              <option value="hours">小时</option>
              <option value="days">天</option>
            </select>
          </div>
          <p className="mt-1 text-xs text-muted-foreground">
            当前：{formatDurationSummary(settings.accessTokenTtlSeconds)}（默认 8 小时，范围 5 分钟–7 天）
          </p>
        </div>
        <div>
          <Label htmlFor="oauth-refresh-ttl">Refresh Token 有效期</Label>
          <div className="mt-2 flex gap-2">
            <Input
              id="oauth-refresh-ttl"
              type="number"
              min={1}
              value={refreshValue}
              onChange={(event) => setRefreshValue(event.target.value)}
              required
            />
            <select
              aria-label="Refresh Token 时间单位"
              className="h-9 rounded-md border bg-background px-3 text-sm"
              value={refreshUnit}
              onChange={(event) => setRefreshUnit(event.target.value as DurationUnit)}
            >
              <option value="hours">小时</option>
              <option value="days">天</option>
            </select>
          </div>
          <p className="mt-1 text-xs text-muted-foreground">
            当前：{formatDurationSummary(settings.refreshTokenTtlSeconds)}（默认 7 天，范围 1 小时–365 天）
          </p>
        </div>
        <div className="border-t pt-5 sm:col-span-2">
          <h3 className="font-medium">确认身份</h3>
          <p className="mt-1 text-sm text-muted-foreground">
            保存运行设置需要重新验证。每个验证码只能使用一次。
          </p>
        </div>
        <div>
          <Label htmlFor="settings-password">当前账号密码</Label>
          <Input
            id="settings-password"
            className="mt-2"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </div>
        {mfaEnabled && (
          <div>
            <Label htmlFor="settings-code">验证码或恢复码</Label>
            <Input
              id="settings-code"
              className="mt-2"
              autoComplete="one-time-code"
              value={code}
              onChange={(event) => setCode(event.target.value)}
            />
          </div>
        )}
        <div className="flex flex-wrap gap-3 sm:col-span-2">
          <Button type="submit" disabled={busy || unchanged}>
            {busy ? "处理中…" : "保存运行设置"}
          </Button>
        </div>
      </form>
    </section>
  );
}

function OAuthClientsSection({
  clients,
  mfaEnabled,
  onMutated,
}: {
  clients: OAuthClient[];
  mfaEnabled: boolean;
  onMutated: () => Promise<void>;
}) {
  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<OAuthClient | null>(null);
  const [actionTarget, setActionTarget] = useState<{
    mode: "rotate" | "delete";
    client: OAuthClient;
  } | null>(null);
  const [revealedSecret, setRevealedSecret] = useState<OAuthClientWithSecret | null>(
    null,
  );

  // Create / edit form state
  const [clientId, setClientId] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [clientType, setClientType] = useState<CreateOAuthClientRequestClientTypeEnum>(
    CreateOAuthClientRequestClientTypeEnum.Confidential,
  );
  const [redirectURIsText, setRedirectURIsText] = useState("");
  const [allowWrite, setAllowWrite] = useState(true);
  const [allowRefresh, setAllowRefresh] = useState(true);
  const [status, setStatus] = useState<UpdateOAuthClientRequestStatusEnum>(
    UpdateOAuthClientRequestStatusEnum.Active,
  );
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);

  const origin = typeof window !== "undefined" ? window.location.origin : getBaseUrl();

  const openCreate = () => {
    setClientId("");
    setName("");
    setDescription("");
    setClientType(CreateOAuthClientRequestClientTypeEnum.Confidential);
    setRedirectURIsText("");
    setAllowWrite(true);
    setAllowRefresh(true);
    setPassword("");
    setCode("");
    setCreateOpen(true);
  };

  const openEdit = (client: OAuthClient) => {
    setEditing(client);
    setName(client.name);
    setDescription(client.description);
    setRedirectURIsText(client.redirectUris.join("\n"));
    setAllowWrite(client.allowedScopes.includes("wiki:write"));
    setAllowRefresh(client.allowedGrants.includes("refresh_token"));
    setStatus(
      client.status === "disabled"
        ? UpdateOAuthClientRequestStatusEnum.Disabled
        : UpdateOAuthClientRequestStatusEnum.Active,
    );
    setPassword("");
    setCode("");
  };

  const parseRedirects = (raw: string) =>
    raw
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);

  const handleCreate = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const redirects = parseRedirects(redirectURIsText);
    if (!name.trim() || redirects.length === 0) {
      toast.error("请填写客户端名称与至少一个回调地址");
      return;
    }
    if (!password || (mfaEnabled && !code.trim())) {
      toast.error("请填写当前密码和二次验证码");
      return;
    }
    setBusy(true);
    try {
      const scopes: CreateOAuthClientRequestAllowedScopesEnum[] = allowWrite
        ? [
            CreateOAuthClientRequestAllowedScopesEnum.WikiRead,
            CreateOAuthClientRequestAllowedScopesEnum.WikiWrite,
          ]
        : [CreateOAuthClientRequestAllowedScopesEnum.WikiRead];
      const grants: CreateOAuthClientRequestAllowedGrantsEnum[] = allowRefresh
        ? [
            CreateOAuthClientRequestAllowedGrantsEnum.AuthorizationCode,
            CreateOAuthClientRequestAllowedGrantsEnum.RefreshToken,
          ]
        : [CreateOAuthClientRequestAllowedGrantsEnum.AuthorizationCode];
      const created = await adminApi().createOAuthClient({
        createOAuthClientRequest: {
          clientId: clientId.trim() || undefined,
          name: name.trim(),
          description: description.trim(),
          clientType,
          redirectUris: redirects,
          allowedScopes: scopes,
          allowedGrants: grants,
          password,
          code: code.trim(),
        },
      });
      setCreateOpen(false);
      if (created.clientSecret) {
        setRevealedSecret(created);
      }
      await onMutated();
      toast.success("OAuth 2.0 客户端已创建");
    } catch (error) {
      toast.error(await readApiError(error, "创建 OAuth 客户端失败"));
    } finally {
      setBusy(false);
    }
  };

  const handleUpdate = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!editing || busy) return;
    const redirects = parseRedirects(redirectURIsText);
    if (!name.trim() || redirects.length === 0) {
      toast.error("请填写客户端名称与至少一个回调地址");
      return;
    }
    if (!password || (mfaEnabled && !code.trim())) {
      toast.error("请填写当前密码和二次验证码");
      return;
    }
    setBusy(true);
    try {
      const scopes = allowWrite
        ? [
            CreateOAuthClientRequestAllowedScopesEnum.WikiRead,
            CreateOAuthClientRequestAllowedScopesEnum.WikiWrite,
          ]
        : [CreateOAuthClientRequestAllowedScopesEnum.WikiRead];
      const grants = allowRefresh
        ? [
            CreateOAuthClientRequestAllowedGrantsEnum.AuthorizationCode,
            CreateOAuthClientRequestAllowedGrantsEnum.RefreshToken,
          ]
        : [CreateOAuthClientRequestAllowedGrantsEnum.AuthorizationCode];
      await adminApi().updateOAuthClient({
        clientId: editing.clientId,
        updateOAuthClientRequest: {
          name: name.trim(),
          description: description.trim(),
          redirectUris: redirects,
          allowedScopes: scopes,
          allowedGrants: grants,
          status,
          password,
          code: code.trim(),
        },
      });
      setEditing(null);
      await onMutated();
      toast.success("OAuth 客户端配置已更新");
    } catch (error) {
      toast.error(await readApiError(error, "更新 OAuth 客户端失败"));
    } finally {
      setBusy(false);
    }
  };

  const handleConfirmAction = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!actionTarget || busy) return;
    if (!password || (mfaEnabled && !code.trim())) {
      toast.error("请填写当前密码和二次验证码");
      return;
    }
    setBusy(true);
    try {
      if (actionTarget.mode === "rotate") {
        const rotated = await adminApi().rotateOAuthClientSecret({
          clientId: actionTarget.client.clientId,
          oAuthClientReauthRequest: { password, code: code.trim() },
        });
        setActionTarget(null);
        setRevealedSecret(rotated);
        await onMutated();
        toast.success("客户端密钥已轮换");
      } else {
        await adminApi().deleteOAuthClient({
          clientId: actionTarget.client.clientId,
          oAuthClientReauthRequest: { password, code: code.trim() },
        });
        setActionTarget(null);
        await onMutated();
        toast.success("OAuth 客户端已删除并吊销其令牌");
      }
    } catch (error) {
      const fallback =
        actionTarget.mode === "rotate"
          ? "轮换客户端密钥失败，请稍后重试"
          : "删除 OAuth 客户端失败，请稍后重试";
      toast.error(await readApiError(error, fallback));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="mt-7 min-w-0 rounded-2xl border bg-card p-5 sm:p-7">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-xl font-semibold">
            <KeyRound className="size-5" />
            OAuth 2.0 客户端与端点
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            管理标准 OAuth 2.0 第三方应用与内置客户端（支持 Authorization Code + PKCE S256、JWT Access Token 与 Refresh Token 轮换）。
          </p>
        </div>
        <Button type="button" size="sm" onClick={openCreate}>
          <Plus className="size-4" aria-hidden />
          注册新客户端
        </Button>
      </div>

      <div className="mt-5 grid gap-2 rounded-xl border bg-muted/30 p-4 text-xs sm:grid-cols-2">
        {[
          ["Discovery 元数据", `${origin}/.well-known/oauth-authorization-server`],
          ["JWKS 公钥集", `${origin}/.well-known/jwks.json`],
          ["授权端点", `${origin}/oauth/authorize`],
          ["令牌端点", `${origin}/oauth/token`],
          ["吊销端点", `${origin}/oauth/revoke`],
          ["自省端点", `${origin}/oauth/introspect`],
        ].map(([label, url]) => (
          <div key={label} className="min-w-0">
            <span className="text-muted-foreground">{label}：</span>
            <code className="break-all font-mono">{url}</code>
          </div>
        ))}
      </div>

      <ul className="mt-5 divide-y">
        {clients.map((client) => (
          <li
            key={client.clientId}
            className="flex min-w-0 flex-wrap items-start justify-between gap-4 py-4"
          >
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <p className="font-medium">{client.name}</p>
                <code className="rounded bg-muted px-1.5 py-0.5 text-xs">
                  {client.clientId}
                </code>
                <span className="rounded-full border px-2 py-0.5 text-[11px]">
                  {client.isFirstParty
                    ? "内置第一方"
                    : client.clientType === "confidential"
                      ? "机密客户端"
                      : "公开客户端"}
                </span>
                {client.status === "disabled" ? (
                  <span className="rounded-full bg-rose-100 px-2 py-0.5 text-[11px] text-rose-800">
                    已停用
                  </span>
                ) : null}
              </div>
              {client.description ? (
                <p className="mt-1 text-xs text-muted-foreground">
                  {client.description}
                </p>
              ) : null}
              <p className="mt-1 text-xs text-muted-foreground">
                权限范围：{client.allowedScopes.join(" ")} · 授权模式：
                {client.allowedGrants.join(", ")}
                {client.secretPrefix ? ` · 密钥前缀：${client.secretPrefix}…` : ""}
              </p>
              {client.redirectUris.length > 0 ? (
                <p className="mt-1 break-all font-mono text-[11px] text-muted-foreground">
                  回调地址：{client.redirectUris.join(" , ")}
                </p>
              ) : null}
            </div>
            {!client.isFirstParty ? (
              <div className="flex flex-wrap gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => openEdit(client)}
                >
                  编辑
                </Button>
                {client.clientType === "confidential" ? (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setPassword("");
                      setCode("");
                      setActionTarget({ mode: "rotate", client });
                    }}
                  >
                    <RefreshCw className="size-3.5" aria-hidden />
                    轮换密钥
                  </Button>
                ) : null}
                <Button
                  size="sm"
                  variant="destructive"
                  onClick={() => {
                    setPassword("");
                    setCode("");
                    setActionTarget({ mode: "delete", client });
                  }}
                >
                  <Trash2 className="size-3.5" aria-hidden />
                  删除
                </Button>
              </div>
            ) : null}
          </li>
        ))}
      </ul>

      {/* Create Dialog */}
      <Dialog
        open={createOpen}
        onOpenChange={(open) => {
          if (!open && !busy) setCreateOpen(false);
        }}
      >
        <DialogContent showCloseButton={!busy} className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>注册 OAuth 2.0 客户端</DialogTitle>
            <DialogDescription>
              第三方客户端强制使用 Authorization Code + PKCE (S256)，仅允许申请 wiki:read / wiki:write 权限范围。
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={handleCreate}>
            <div>
              <Label htmlFor="oauth-new-name">客户端名称</Label>
              <Input
                id="oauth-new-name"
                className="mt-1.5"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如：内部知识同步助手"
                required
              />
            </div>
            <div>
              <Label htmlFor="oauth-new-id">Client ID（可选，留空自动生成）</Label>
              <Input
                id="oauth-new-id"
                className="mt-1.5"
                value={clientId}
                onChange={(e) => setClientId(e.target.value)}
                placeholder="3–64 位小写字母、数字、下划线或连字符"
              />
            </div>
            <div>
              <Label htmlFor="oauth-new-desc">描述（可选）</Label>
              <Input
                id="oauth-new-desc"
                className="mt-1.5"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="oauth-new-type">客户端类型</Label>
              <select
                id="oauth-new-type"
                className="mt-1.5 h-9 w-full rounded-md border bg-background px-3 text-sm"
                value={clientType}
                onChange={(e) =>
                  setClientType(
                    e.target.value as CreateOAuthClientRequestClientTypeEnum,
                  )
                }
              >
                <option value="confidential">机密客户端（带 client_secret，适合后端服务）</option>
                <option value="public">公开客户端（仅 PKCE，适合原生应用/CLI/SPA）</option>
              </select>
            </div>
            <div>
              <Label htmlFor="oauth-new-redirects">回调地址（每行一个，HTTPS 或本机回环 HTTP）</Label>
              <textarea
                id="oauth-new-redirects"
                className="mt-1.5 min-h-20 w-full rounded-md border bg-background p-2.5 font-mono text-xs"
                value={redirectURIsText}
                onChange={(e) => setRedirectURIsText(e.target.value)}
                placeholder={"https://app.example.com/oauth/callback\nhttp://127.0.0.1/callback"}
                required
              />
            </div>
            <div className="flex flex-wrap gap-4 text-sm">
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={allowWrite}
                  onChange={(e) => setAllowWrite(e.target.checked)}
                />
                允许 wiki:write（默认含 wiki:read）
              </label>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={allowRefresh}
                  onChange={(e) => setAllowRefresh(e.target.checked)}
                />
                允许 refresh_token 续期
              </label>
            </div>
            <div className="border-t pt-3">
              <Label htmlFor="oauth-create-password">当前管理员密码</Label>
              <Input
                id="oauth-create-password"
                type="password"
                autoComplete="current-password"
                className="mt-1.5"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
            </div>
            {mfaEnabled && (
              <div>
                <Label htmlFor="oauth-create-code">验证码或恢复码</Label>
                <Input
                  id="oauth-create-code"
                  autoComplete="one-time-code"
                  className="mt-1.5"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  required
                />
              </div>
            )}
            <Button type="submit" className="w-full" disabled={busy}>
              {busy ? "创建中…" : "确认注册客户端"}
            </Button>
          </form>
        </DialogContent>
      </Dialog>

      {/* Edit Dialog */}
      <Dialog
        open={Boolean(editing)}
        onOpenChange={(open) => {
          if (!open && !busy) setEditing(null);
        }}
      >
        <DialogContent showCloseButton={!busy} className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>编辑客户端：{editing?.clientId}</DialogTitle>
            <DialogDescription>
              停用客户端会立即吊销其已签发的全部 Access Token 与 Refresh Token。
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={handleUpdate}>
            <div>
              <Label htmlFor="oauth-edit-name">名称</Label>
              <Input
                id="oauth-edit-name"
                className="mt-1.5"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
              />
            </div>
            <div>
              <Label htmlFor="oauth-edit-desc">描述</Label>
              <Input
                id="oauth-edit-desc"
                className="mt-1.5"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="oauth-edit-status">状态</Label>
              <select
                id="oauth-edit-status"
                className="mt-1.5 h-9 w-full rounded-md border bg-background px-3 text-sm"
                value={status}
                onChange={(e) =>
                  setStatus(e.target.value as UpdateOAuthClientRequestStatusEnum)
                }
              >
                <option value="active">启用</option>
                <option value="disabled">停用（立即吊销已签发令牌）</option>
              </select>
            </div>
            <div>
              <Label htmlFor="oauth-edit-redirects">回调地址（每行一个）</Label>
              <textarea
                id="oauth-edit-redirects"
                className="mt-1.5 min-h-20 w-full rounded-md border bg-background p-2.5 font-mono text-xs"
                value={redirectURIsText}
                onChange={(e) => setRedirectURIsText(e.target.value)}
                required
              />
            </div>
            <div className="flex flex-wrap gap-4 text-sm">
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={allowWrite}
                  onChange={(e) => setAllowWrite(e.target.checked)}
                />
                允许 wiki:write
              </label>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={allowRefresh}
                  onChange={(e) => setAllowRefresh(e.target.checked)}
                />
                允许 refresh_token
              </label>
            </div>
            <div className="border-t pt-3">
              <Label htmlFor="oauth-edit-password">当前管理员密码</Label>
              <Input
                id="oauth-edit-password"
                type="password"
                autoComplete="current-password"
                className="mt-1.5"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
            </div>
            {mfaEnabled && (
              <div>
                <Label htmlFor="oauth-edit-code">验证码或恢复码</Label>
                <Input
                  id="oauth-edit-code"
                  autoComplete="one-time-code"
                  className="mt-1.5"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  required
                />
              </div>
            )}
            <Button type="submit" className="w-full" disabled={busy}>
              {busy ? "保存中…" : "确认保存"}
            </Button>
          </form>
        </DialogContent>
      </Dialog>

      {/* Rotate / Delete Confirm Dialog */}
      <Dialog
        open={Boolean(actionTarget)}
        onOpenChange={(open) => {
          if (!open && !busy) setActionTarget(null);
        }}
      >
        <DialogContent showCloseButton={!busy}>
          <DialogHeader>
            <DialogTitle>
              {actionTarget?.mode === "rotate"
                ? `轮换密钥：${actionTarget.client.clientId}`
                : `删除客户端：${actionTarget?.client.clientId}`}
            </DialogTitle>
            <DialogDescription>
              {actionTarget?.mode === "rotate"
                ? "旧密钥将立即失效，新密钥仅显示一次。"
                : "删除后该客户端的全部授权、Access Token 与 Refresh Token 将立即失效。"}
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={handleConfirmAction}>
            <div>
              <Label htmlFor="oauth-action-password">当前密码</Label>
              <Input
                id="oauth-action-password"
                type="password"
                autoComplete="current-password"
                className="mt-1.5"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
            </div>
            {mfaEnabled && (
              <div>
                <Label htmlFor="oauth-action-code">验证码或恢复码</Label>
                <Input
                  id="oauth-action-code"
                  autoComplete="one-time-code"
                  className="mt-1.5"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  required
                />
              </div>
            )}
            <Button
              type="submit"
              variant={actionTarget?.mode === "delete" ? "destructive" : "default"}
              className="w-full"
              disabled={busy}
            >
              {busy ? "处理中…" : "确认执行"}
            </Button>
          </form>
        </DialogContent>
      </Dialog>

      {/* One-time Client Secret Reveal Dialog */}
      <Dialog
        open={Boolean(revealedSecret)}
        onOpenChange={(open) => {
          if (!open) setRevealedSecret(null);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>请妥善保存客户端密钥</DialogTitle>
            <DialogDescription>
              客户端密钥（Client Secret）仅展示这一次，服务端仅保存其 SHA-256 哈希。
            </DialogDescription>
          </DialogHeader>
          {revealedSecret ? (
            <div className="space-y-3 text-sm">
              <div>
                <p className="text-xs text-muted-foreground">Client ID</p>
                <code className="mt-1 block break-all rounded border bg-muted p-2 text-xs">
                  {revealedSecret.client.clientId}
                </code>
              </div>
              {revealedSecret.clientSecret ? (
                <div>
                  <p className="text-xs text-muted-foreground">Client Secret</p>
                  <code className="mt-1 block break-all rounded border bg-muted p-2 text-xs">
                    {revealedSecret.clientSecret}
                  </code>
                </div>
              ) : null}
              <div className="flex gap-2">
                {revealedSecret.clientSecret ? (
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() =>
                      void navigator.clipboard
                        .writeText(revealedSecret.clientSecret!)
                        .then(() => toast.success("Client Secret 已复制"))
                        .catch(() => toast.error("复制失败，请手动复制"))
                    }
                  >
                    <Copy className="size-4" aria-hidden />
                    复制密钥
                  </Button>
                ) : null}
                <Button type="button" onClick={() => setRevealedSecret(null)}>
                  我已保存
                </Button>
              </div>
            </div>
          ) : null}
        </DialogContent>
      </Dialog>
    </section>
  );
}

function SystemPagination({
  label,
  page,
  pageSize,
  total,
  disabled,
  onChange,
}: {
  label: string;
  page: number;
  pageSize: number;
  total: number;
  disabled: boolean;
  onChange: (page: number) => void;
}) {
  const pages = Math.max(1, Math.ceil(total / pageSize));
  return (
    <div className="mt-4 flex flex-wrap items-center justify-between gap-3 border-t pt-4">
      <p role="status" className="text-xs text-muted-foreground">
        共 {total} 条 · 第 {page} / {pages} 页 · 每页 {pageSize} 条
      </p>
      <nav aria-label={`${label}分页`} className="flex gap-2">
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={disabled || page <= 1}
          onClick={() => onChange(page - 1)}
        >
          上一页
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={disabled || page >= pages}
          onClick={() => onChange(page + 1)}
        >
          下一页
        </Button>
      </nav>
    </div>
  );
}

export function SystemConsole() {
  const { session } = useSession();
  const { mutate } = useSWRConfig();
  const permitted =
    Boolean(session?.systemAdmin) &&
    session?.method === "oauth2" &&
    session?.clientId === OAUTH_WEB_CLIENT_ID;
  const accountVisible = !workspaceAccessNotice("/account", session);
  const mail = useSWR(
    permitted ? ["system:mail", session?.actorId] : null,
    () => adminApi().getSystemMail(),
    { revalidateOnFocus: false },
  );
  const settings = useSWR(
    permitted ? ["system:settings", session?.actorId] : null,
    () => adminApi().getSystemSettings(),
    { revalidateOnFocus: false },
  );
  const oauthClients = useSWR(
    permitted ? ["system:oauth-clients", session?.actorId] : null,
    () => adminApi().listOAuthClients(),
    { revalidateOnFocus: false },
  );
  const [target, setTarget] = useState<SystemAccount | null>(null);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [search, setSearch] = useState("");
  const [accountsPage, setAccountsPage] = useState(1);
  const [eventsPage, setEventsPage] = useState(1);
  const accounts = useSWR(
    permitted
      ? ["system:accounts", session?.actorId, search, accountsPage, eventsPage]
      : null,
    () =>
      adminApi().getSystemAccounts({ search, accountsPage, eventsPage }),
    { revalidateOnFocus: false, keepPreviousData: true },
  );
  const mfaEnabled = accounts.data?.mfaEnabled ?? false;

  const changeAdmin = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!target || busy || (target.systemAdmin && target.systemAdminProtected))
      return;
    if (!password || (mfaEnabled && !code.trim())) {
      toast.error("请填写身份验证信息");
      return;
    }
    setBusy(true);
    try {
      const revokingSelf =
        target.systemAdmin && target.actorId === session?.actorId;
      await adminApi().setSystemAdministrator({
        setSystemAdministratorRequest: {
          actorId: target.actorId,
          grant: !target.systemAdmin,
          password,
          code: code.trim(),
        },
      });
      setTarget(null);
      setPassword("");
      setCode("");
      await mutate(AUTH_SESSION_KEY);
      if (!revokingSelf) await accounts.mutate();
      toast.success("系统管理员权限已更新");
    } catch (error) {
      toast.error(await readApiError(error, "更新系统管理员权限失败，请稍后重试"));
    } finally {
      setBusy(false);
    }
  };

  if (!permitted)
    return (
      <div className="mt-7 rounded-2xl border p-6">
        <ShieldCheck className="size-6" />
        <h2 className="mt-3 font-semibold">需要系统管理员权限</h2>
        <p className="mt-2 text-sm text-muted-foreground">
          请联系运维人员开通系统管理权限。
        </p>
        {accountVisible ? (
          <Button className="mt-4" variant="outline" asChild>
            <Link href="/account">返回个人中心</Link>
          </Button>
        ) : null}
      </div>
    );
  if (
    settings.isLoading ||
    mail.isLoading ||
    oauthClients.isLoading ||
    (accounts.isLoading && !accounts.data)
  )
    return (
      <p className="mt-7 flex items-center gap-2 text-sm">
        <LoaderCircle className="size-4 animate-spin" />
        正在读取系统配置…
      </p>
    );
  if (
    settings.error ||
    mail.error ||
    oauthClients.error ||
    accounts.error ||
    !settings.data ||
    !mail.data ||
    !oauthClients.data ||
    !accounts.data
  )
    return (
      <div className="mt-7 rounded-2xl border p-6">
        <p>系统配置暂不可用。</p>
        <Button
          className="mt-3"
          onClick={() => {
            void settings.mutate();
            void mail.mutate();
            void oauthClients.mutate();
            void accounts.mutate();
          }}
        >
          重试
        </Button>
      </div>
    );
  const items = accounts.data.accounts;

  return (
    <>
      <RuntimeSettings
        key={settings.data.updatedAt?.toISOString() ?? "initial"}
        settings={settings.data}
        mfaEnabled={mfaEnabled}
        onSaved={async (value) => {
          await settings.mutate(value, { revalidate: false });
          await accounts.mutate();
        }}
      />
      <OAuthClientsSection
        clients={oauthClients.data.items}
        mfaEnabled={mfaEnabled}
        onMutated={async () => {
          await oauthClients.mutate();
          await accounts.mutate();
        }}
      />
      <MailSettings
        key={mail.data.updatedAt?.toISOString() ?? "initial"}
        configuration={mail.data}
        mfaEnabled={mfaEnabled}
        onSaved={async (value) => {
          await mail.mutate(value, { revalidate: false });
          await accounts.mutate();
        }}
      />
      <section
        aria-label="账号与系统权限"
        aria-busy={accounts.isValidating}
        className="mt-6 min-w-0 rounded-2xl border bg-card p-5 sm:p-7"
      >
        <h2 className="text-xl font-semibold">账号与系统权限</h2>
        <p className="mt-2 text-sm text-muted-foreground">
          系统管理员可以管理全站设置和查看安全记录，但访问私人 Wiki 的内容仍需相应的成员权限。
        </p>
        <Input
          className="mt-5 max-w-md"
          aria-label="搜索账号"
          placeholder="按用户名或邮箱搜索"
          maxLength={254}
          value={search}
          onChange={(event) => {
            setSearch(event.target.value);
            setAccountsPage(1);
          }}
        />
        {accounts.isValidating && (
          <p className="mt-3 text-xs text-muted-foreground">正在更新列表…</p>
        )}
        <ul className="mt-4 divide-y">
          {items.map((account) => (
            <li
              key={account.actorId}
              className="flex min-w-0 flex-wrap items-center justify-between gap-3 py-4"
            >
              <div className="min-w-0">
                <p className="break-all font-medium">
                  @{account.username}
                  {account.systemAdmin && (
                    <span className="ml-2 text-xs text-primary">
                      {account.systemAdminProtected ? "初始管理员" : "系统管理员"}
                    </span>
                  )}
                </p>
                <p className="mt-1 break-all text-sm text-muted-foreground">
                  {account.email} · {account.emailVerified ? "邮箱已验证" : "邮箱未验证"} ·{" "}
                  {account.mfaEnabled ? "已启用二次验证" : "未启用二次验证"}
                </p>
              </div>
              <Button
                size="sm"
                variant="outline"
                disabled={
                  busy ||
                  accounts.isValidating ||
                  account.status !== "active" ||
                  (account.systemAdmin && account.systemAdminProtected)
                }
                onClick={() => {
                  setPassword("");
                  setCode("");
                  setTarget(account);
                }}
              >
                {account.systemAdmin
                  ? account.systemAdminProtected
                    ? "不可撤销"
                    : "撤销系统权限"
                  : "授予系统权限"}
              </Button>
            </li>
          ))}
        </ul>
        {items.length === 0 && (
          <p className="mt-4 text-sm text-muted-foreground">没有匹配的账号。</p>
        )}
        <SystemPagination
          label="账号"
          page={accounts.data.accountsPage}
          pageSize={accounts.data.pageSize}
          total={accounts.data.accountsTotal}
          disabled={busy || accounts.isValidating}
          onChange={setAccountsPage}
        />
      </section>
      <section
        aria-label="安全审计"
        aria-busy={accounts.isValidating}
        className="mt-6 min-w-0 rounded-2xl border bg-card p-5 sm:p-7"
      >
        <h2 className="text-xl font-semibold">安全审计</h2>
        <ul className="mt-4 divide-y">
          {accounts.data.events.map((event) => (
            <li key={event.id} className="min-w-0 py-3 text-sm">
              <div className="flex flex-wrap justify-between gap-2">
                <span>{SECURITY_ACTION_LABELS[event.action] ?? event.action}</span>
                <time className="text-muted-foreground">
                  {event.createdAt.toLocaleString()}
                </time>
              </div>
              <p className="mt-1 break-all text-xs text-muted-foreground">
                操作账号：{event.actorUsername ?? event.actorId ?? "已删除"}
                {event.targetActorId !== event.actorId &&
                  ` · 目标：${event.targetUsername ?? event.targetActorId ?? "已删除"}`}
              </p>
            </li>
          ))}
        </ul>
        {accounts.data.events.length === 0 && (
          <p className="mt-4 text-sm text-muted-foreground">暂无安全审计记录。</p>
        )}
        <SystemPagination
          label="安全审计"
          page={accounts.data.eventsPage}
          pageSize={accounts.data.pageSize}
          total={accounts.data.eventsTotal}
          disabled={busy || accounts.isValidating}
          onChange={setEventsPage}
        />
      </section>
      <Dialog
        open={!!target}
        onOpenChange={(open) => {
          if (!open && !busy) setTarget(null);
        }}
      >
        <DialogContent showCloseButton={!busy}>
          <DialogHeader>
            <DialogTitle>
              {target?.systemAdmin ? "撤销" : "授予"}系统管理员权限
            </DialogTitle>
            <DialogDescription>
              目标账号：@{target?.username}。初始管理员权限不可撤销，系统须保留至少一名有效管理员。
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={changeAdmin}>
            <div>
              <Label htmlFor="grant-password">当前密码</Label>
              <Input
                id="grant-password"
                className="mt-2"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                required
              />
            </div>
            {mfaEnabled && (
              <div>
                <Label htmlFor="grant-code">验证码或恢复码</Label>
                <Input
                  id="grant-code"
                  className="mt-2"
                  autoComplete="one-time-code"
                  value={code}
                  onChange={(event) => setCode(event.target.value)}
                  required
                />
              </div>
            )}
            <Button className="w-full" disabled={busy} type="submit">
              {busy ? "处理中…" : "确认权限变更"}
            </Button>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
