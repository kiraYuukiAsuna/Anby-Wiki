"use client";

import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { useSWRConfig } from "swr";
import {
  ResponseError,
  type Proposal,
  type ProposalPreview,
} from "../../../../contracts/generated/typescript";

import { Button } from "@/components/ui/button";
import { governanceApi, readApiError } from "@/lib/api";
import { useSession } from "@/lib/auth";
import { parseDocument } from "@/lib/ast/schema";
import {
  CollaborationClient,
  type CollaborationStatus,
} from "@/lib/collaboration/client";
import { v4 as uuidv4 } from "uuid";
import { applyPageProposalOperations } from "@/lib/governance-page-patch";

export function MergeToWorkingDocument({
  proposal,
  preview,
}: {
  proposal: Proposal;
  preview: ProposalPreview;
}) {
  const { mutate } = useSWRConfig();
  const { session } = useSession();
  const actorId = session?.actorId;
  const clientRef = useRef<CollaborationClient | null>(null);
  const [status, setStatus] = useState<CollaborationStatus>("connecting");
  const [merging, setMerging] = useState(false);
  const enabled =
    proposal.status === "approved" &&
    proposal.targetType === "page" &&
    Boolean(proposal.targetId);

  useEffect(() => {
    if (!enabled || !proposal.targetId || !actorId) return;
    const initialAst = parseDocument(preview.current.ast);
    const client = new CollaborationClient({
      pageId: proposal.targetId,
      actorId,
      initialAst,
      readOnly: true,
      onAst: () => undefined,
      onStatus: setStatus,
    });
    clientRef.current = client;
    client.connect();
    return () => {
      clientRef.current = null;
      client.close();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, proposal.id, proposal.targetId, actorId]);

  if (!enabled) return null;

  const merge = async () => {
    const client = clientRef.current;
    const documentId = client?.getDocumentId();
    if (!client || status !== "online" || !documentId) {
      toast.warning("工作副本尚未同步完成");
      return;
    }
    setMerging(true);
    try {
      const current = client.hasWorkingState()
        ? client.getAst()
        : parseDocument(preview.current.ast);
      const merged = applyPageProposalOperations(
        current,
        proposal.operations,
        proposal.conflicts,
      );
      const prepared = client.prepareAstUpdate(merged);
      await governanceApi().mergeProposalToWorkingDocument({
        id: proposal.id,
        mergeProposalToWorkingDocumentRequest: {
          workingDocumentId: documentId,
          expectedSequence: prepared.expectedSequence,
          clientId: client.getClientId(),
          clientUpdateId: uuidv4(),
          currentAst: current as unknown as Record<string, unknown>,
          mergedAst: merged as unknown as Record<string, unknown>,
          updateBase64: bytesToBase64(prepared.update),
        },
      });
      toast.success("修改建议已合并到工作副本", {
        description: "内容已合入草稿，尚未发布。请在编辑器中检查后发布。",
      });
      await mutate(["proposal-workspace", proposal.id]);
    } catch (error) {
      if (error instanceof ResponseError && error.response.status === 409) {
        client.refresh();
      }
      toast.error("合并到工作副本失败", {
        description: await readApiError(
          error,
          error instanceof Error ? error.message : "工作副本可能已变化，请刷新后重试。",
        ),
      });
    } finally {
      setMerging(false);
    }
  };

  return (
    <section className="rounded-lg border border-border p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="font-semibold">协作工作副本</h2>
          <p className="text-sm text-muted-foreground">
            {statusLabel(status)}。合并不会直接发布版本。
          </p>
        </div>
        <Button
          type="button"
          onClick={() => void merge()}
          disabled={status !== "online" || merging}
        >
          {merging ? "合并中…" : "合并到工作副本"}
        </Button>
      </div>
    </section>
  );
}

function statusLabel(status: CollaborationStatus): string {
  switch (status) {
    case "connecting":
      return "正在连接";
    case "syncing":
      return "正在恢复工作副本";
    case "online":
      return "工作副本已同步";
    case "offline":
      return "连接已断开";
    case "forbidden":
      return "无编辑权限";
    case "closed":
      return "连接已关闭";
  }
}

function bytesToBase64(value: Uint8Array): string {
  let binary = "";
  for (const byte of value) binary += String.fromCharCode(byte);
  return window.btoa(binary);
}
