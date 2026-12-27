"use client";

import { Copy, Eye, LoaderCircle, Plus } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { z } from "zod";

import type {
  WikiComponent,
  WikiComponentVersion,
} from "../../../../contracts/generated/typescript";
import {
  ComponentEntityPicker,
  ComponentPropsForm,
} from "@/components/components/component-forms";
import { Button } from "@/components/ui/button";
import {
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { componentsApi } from "@/lib/api";
import { prepareAuthenticatedAssetHtml } from "@/lib/asset-html";
import { hydrateAuthenticatedAssets } from "@/lib/hydrate-asset-elements";
import {
  COMPONENT_RENDERERS,
  componentDefaultProps,
  parseComponentObject,
} from "@/lib/components";

export interface ComponentSelection {
  componentId: string;
  componentVersion: number;
  entityId: string;
  displayConfig: Record<string, unknown>;
}

export function ComponentConfigure({
  component,
  version,
  initialEntityId = "",
  initialLanguage,
  initialDisplayConfig,
  submitLabel = "插入组件",
  onClose,
  onInsert,
}: {
  component: WikiComponent;
  version: WikiComponentVersion;
  initialEntityId?: string;
  initialLanguage?: string;
  initialDisplayConfig?: Record<string, unknown>;
  submitLabel?: string;
  onClose: () => void;
  onInsert?: (selection: ComponentSelection) => void | boolean;
}) {
  const [source, setSource] = useState(() => {
    if (initialDisplayConfig) return JSON.stringify(initialDisplayConfig, null, 2);
    const defaults = componentDefaultProps(
      version.propsSchema,
      version.rendererRef,
    );
    if (
      initialLanguage &&
      defaults.language === undefined &&
      version.rendererRef === COMPONENT_RENDERERS.BuiltinEntityClaimInfobox
    )
      defaults.language = initialLanguage;
    return JSON.stringify(defaults, null, 2);
  });
  const [entityId, setEntityId] = useState(initialEntityId);
  const [preview, setPreview] = useState<{
    html: string;
    source: string;
    entityId: string;
  } | null>(null);
  const [loading, setLoading] = useState(false);
  const request = useRef(0);
  const previewContainerRef = useRef<HTMLDivElement>(null);
  const preparedPreviewHtml = useMemo(
    () => (preview ? prepareAuthenticatedAssetHtml(preview.html) : ""),
    [preview],
  );
  useEffect(() => () => { request.current++; }, []);
  useEffect(() => {
    const el = previewContainerRef.current;
    if (!el || !preparedPreviewHtml) return;
    return hydrateAuthenticatedAssets(el);
  }, [preparedPreviewHtml]);
  const dynamic =
    version.rendererRef === COMPONENT_RENDERERS.BuiltinEntityClaimInfobox;
  const selection = (): ComponentSelection | null => {
    const displayConfig = parseComponentObject(source);
    if (!displayConfig) {
      toast.error("显示配置格式不正确，请填写 JSON 对象。");
      return null;
    }
    if (!z.uuid().safeParse(entityId).success) {
      toast.error("请选择关联实体");
      return null;
    }
    return {
      componentId: component.id,
      componentVersion: version.version,
      entityId,
      displayConfig,
    };
  };
  const runPreview = async () => {
    const props = parseComponentObject(source);
    if (!props || (dynamic && !z.uuid().safeParse(entityId).success)) {
      toast.error(
        dynamic ? "请选择实体并填写有效配置" : "显示配置格式不正确，请填写 JSON 对象。",
      );
      return false;
    }
    const pending = ++request.current;
    setLoading(true);
    try {
      const result = await componentsApi().previewWikiComponentVersion({
        id: component.id,
        version: version.version,
        previewWikiComponentRequest: { props, entityId: entityId || undefined },
      });
      if (pending !== request.current) return false;
      setPreview({ html: result.html, source, entityId });
      return true;
    } catch {
      if (pending !== request.current) return false;
      setPreview(null);
      toast.error("组件预览失败", {
        description: "请检查字段配置及实体是否仍然可用。",
      });
      return false;
    } finally {
      if (pending === request.current) setLoading(false);
    }
  };
  const currentPreview =
    preview?.source === source && preview.entityId === entityId;
  return (
    <>
      {!onInsert && <DialogHeader>
        <DialogTitle>
          预览 {component.name} · v{version.version}
        </DialogTitle>
        <DialogDescription className="sr-only">
          {dynamic
            ? "选择实体和要显示的属性，预览已发布的内容。"
            : "填写资料卡后可预览效果。插入页面时需要选择关联的实体。"}
        </DialogDescription>
      </DialogHeader>}
      <div className="grid max-h-[65vh] min-w-0 gap-5 overflow-y-auto lg:grid-cols-2">
        <fieldset disabled={loading} className="min-w-0 space-y-4">
          <ComponentEntityPicker value={entityId} onChange={setEntityId} />
          <ComponentPropsForm
            schema={version.propsSchema}
            renderer={version.rendererRef}
            source={source}
            onChange={setSource}
          />
        </fieldset>
        <div className="min-w-0 rounded-xl border bg-muted/20 p-4 lg:self-start">
          <p className="mb-3 text-xs font-medium text-muted-foreground">
            预览
            {preview && !currentPreview ? " · 配置已修改，请重新预览" : ""}
          </p>
          {preview ? (
            <div
              ref={previewContainerRef}
              className="wiki-rendered wiki-component-preview"
              // Fixed server renderers escape all user values.
              dangerouslySetInnerHTML={{ __html: preparedPreviewHtml }}
            />
          ) : (
            <p className="py-16 text-center text-xs leading-5 text-muted-foreground">
              尚未预览
            </p>
          )}
        </div>
      </div>
      <DialogFooter className="flex-wrap">
        <Button type="button" variant="outline" onClick={() => { request.current++; onClose(); }}>
          {onInsert ? "取消" : "关闭"}
        </Button>
        <Button
          type="button"
          variant="outline"
          disabled={loading}
          onClick={() => void runPreview()}
        >
          {loading ? (
            <LoaderCircle className="animate-spin" aria-hidden />
          ) : (
            <Eye aria-hidden />
          )}
          运行预览
        </Button>
        {version.status === "published" ? (
          <Button
            type="button"
            disabled={loading || !entityId || (!onInsert && !currentPreview)}
            onClick={async () => {
              const value = selection();
              if (!value) return;
              if (onInsert) {
                if (!currentPreview && !await runPreview()) return;
                if (onInsert(value) !== false) onClose();
              } else {
                try {
                  await navigator.clipboard.writeText(
                    JSON.stringify(
                      {
                        type: "component",
                        component_id: value.componentId,
                        component_version: value.componentVersion,
                        entity_id: value.entityId,
                        display_config: value.displayConfig,
                      },
                      null,
                      2,
                    ),
                  );
                  toast.success("组件区块配置已复制");
                } catch {
                  toast.error("复制失败，请手动复制");
                }
              }
            }}
          >
            {onInsert ? <Plus aria-hidden /> : <Copy aria-hidden />}
            {onInsert ? submitLabel : "复制区块配置"}
          </Button>
        ) : null}
      </DialogFooter>
    </>
  );
}
