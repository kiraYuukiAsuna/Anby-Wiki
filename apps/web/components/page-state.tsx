"use client";

import { LoaderCircle } from "lucide-react";
import Link from "next/link";
import { Button } from "@/components/ui/button";

export function PageLoadingState({ label = "正在加载内容…" }: { label?: string }) {
  return (
    <div className="mx-auto flex w-full max-w-3xl items-center justify-center gap-2 px-4 py-16 text-sm text-muted-foreground">
      <LoaderCircle className="size-4 animate-spin" aria-hidden />
      <span>{label}</span>
    </div>
  );
}

export function PageNotFoundState({
  title = "页面不存在",
  description = "该内容不存在，或你当前没有访问权限。",
}: {
  title?: string;
  description?: string;
}) {
  return (
    <div className="mx-auto w-full max-w-3xl px-4 py-16 text-center">
      <h1 className="text-2xl font-semibold">{title}</h1>
      <p className="mt-2 text-sm text-muted-foreground">{description}</p>
      <Button asChild variant="outline" className="mt-5">
        <Link href="/">返回首页</Link>
      </Button>
    </div>
  );
}

export function PageErrorState({
  message = "内容暂时无法加载，请稍后重试。",
  onRetry,
}: {
  message?: string;
  onRetry?: () => void;
}) {
  return (
    <div className="mx-auto w-full max-w-3xl px-4 py-16 text-center">
      <p className="text-sm text-muted-foreground">{message}</p>
      {onRetry ? (
        <Button variant="outline" className="mt-4" onClick={onRetry}>
          重试
        </Button>
      ) : null}
    </div>
  );
}
