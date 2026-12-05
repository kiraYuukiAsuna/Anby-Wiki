import { assetsApi } from "@/lib/api";
import { parseAssetReference, prepareAuthenticatedAssetHtml } from "./asset-html";

export { prepareAuthenticatedAssetHtml };

/**
 * Hydrates all deferred private asset elements inside `container` using the
 * authenticated Bearer API client (`blob:` object URLs). Returns a cleanup
 * function that aborts pending work and revokes all created object URLs.
 */
export function hydrateAuthenticatedAssets(container: HTMLElement): () => void {
  const controller = new AbortController();
  const objectUrls: string[] = [];
  const blobPromises = new Map<string, Promise<string | null>>();

  const loadObjectUrl = (revisionId: string): Promise<string | null> => {
    const existing = blobPromises.get(revisionId);
    if (existing) return existing;
    const promise = assetsApi()
      .getAssetRevisionContent(
        { revisionId },
        { signal: controller.signal },
      )
      .then((blob) => {
        if (controller.signal.aborted) return null;
        const objectUrl = URL.createObjectURL(blob);
        objectUrls.push(objectUrl);
        return objectUrl;
      })
      .catch(() => null);
    blobPromises.set(revisionId, promise);
    return promise;
  };

  const applyAttr = (
    element: Element,
    dataAttr: string,
    targetAttr: "src" | "poster" | "href",
  ) => {
    const raw = element.getAttribute(dataAttr);
    if (!raw) return;
    const parsed = parseAssetReference(raw);
    if (!parsed) return;
    void loadObjectUrl(parsed.revisionId).then((objectUrl) => {
      if (!objectUrl || controller.signal.aborted) return;
      element.setAttribute(targetAttr, `${objectUrl}${parsed.fragment}`);
    });
  };

  container
    .querySelectorAll("[data-anby-asset-src]")
    .forEach((el) => applyAttr(el, "data-anby-asset-src", "src"));
  container
    .querySelectorAll("[data-anby-asset-poster]")
    .forEach((el) => applyAttr(el, "data-anby-asset-poster", "poster"));
  container
    .querySelectorAll("[data-anby-asset-href]")
    .forEach((el) => applyAttr(el, "data-anby-asset-href", "href"));

  return () => {
    controller.abort();
    for (const url of objectUrls) {
      URL.revokeObjectURL(url);
    }
  };
}
