"use client";

import { useParams } from "next/navigation";
import useSWR from "swr";

import {
  ResponseError,
  type AssetRevision,
} from "../../../../../../contracts/generated/typescript";

import { AssetRevisionDetail } from "@/components/assets/asset-revision-detail";
import {
  PageErrorState,
  PageLoadingState,
  PageNotFoundState,
} from "@/components/page-state";
import { assetsApi } from "@/lib/api";

type FetchAssetResult =
  | { kind: "ok"; data: AssetRevision }
  | { kind: "not_found" };

async function fetchAssetRevision(id: string): Promise<FetchAssetResult> {
  try {
    const data = await assetsApi().getAssetRevision({ revisionId: id });
    return { kind: "ok", data };
  } catch (error) {
    if (error instanceof ResponseError && error.response.status === 404) {
      return { kind: "not_found" };
    }
    throw error;
  }
}

export default function AssetRevisionPage() {
  const params = useParams<{ id?: string }>();
  const id = typeof params.id === "string" ? params.id : "";

  const { data: result, error, isLoading, mutate } = useSWR(
    id ? ["asset-revision", id] : null,
    ([, revisionId]) => fetchAssetRevision(revisionId),
  );

  if (!id) {
    return <PageNotFoundState />;
  }
  if (isLoading && !result) {
    return <PageLoadingState />;
  }
  if (error) {
    return <PageErrorState onRetry={() => void mutate()} />;
  }
  if (!result || result.kind === "not_found") {
    return <PageNotFoundState />;
  }

  return <AssetRevisionDetail revision={result.data} />;
}
