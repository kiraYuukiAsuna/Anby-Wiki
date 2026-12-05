import assert from "node:assert/strict";
import { test } from "node:test";
import {
  parseAssetReference,
  prepareAuthenticatedAssetHtml,
} from "./asset-html.ts";

const REV_ID = "0198a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a01";

test("prepareAuthenticatedAssetHtml rewrites private asset src, poster, and href attributes", () => {
  const input = [
    `<img src="/api/v1/assets/revisions/${REV_ID}/content" alt="diagram" />`,
    `<video poster="/api/v1/assets/revisions/${REV_ID}/content" src="/api/v1/assets/revisions/${REV_ID}/content"></video>`,
    `<iframe src="/api/v1/assets/revisions/${REV_ID}/content#page=2"></iframe>`,
    `<a href="/api/v1/assets/revisions/${REV_ID}/content" download>下载</a>`,
    `<a href="https://example.com/public">外链</a>`,
  ].join("");

  const output = prepareAuthenticatedAssetHtml(input);
  assert.ok(!output.includes(' src="/api/v1/assets/revisions/'));
  assert.ok(!output.includes(' poster="/api/v1/assets/revisions/'));
  assert.ok(!output.includes(' href="/api/v1/assets/revisions/'));
  assert.ok(output.includes(`data-anby-asset-src="/api/v1/assets/revisions/${REV_ID}/content"`));
  assert.ok(output.includes(`data-anby-asset-poster="/api/v1/assets/revisions/${REV_ID}/content"`));
  assert.ok(output.includes(`data-anby-asset-src="/api/v1/assets/revisions/${REV_ID}/content#page=2"`));
  assert.ok(output.includes(`data-anby-asset-href="/api/v1/assets/revisions/${REV_ID}/content"`));
  assert.ok(output.includes('href="https://example.com/public"'));
});

test("parseAssetReference extracts revision ID and optional PDF fragment", () => {
  assert.deepEqual(
    parseAssetReference(`/api/v1/assets/revisions/${REV_ID}/content#page=3`),
    { revisionId: REV_ID, fragment: "#page=3" },
  );
  assert.equal(parseAssetReference("https://example.com/image.png"), null);
});
